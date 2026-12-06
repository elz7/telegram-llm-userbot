package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gotd/contrib/bbolt"
	"github.com/gotd/contrib/pebble"
	"github.com/gotd/contrib/storage"
	"github.com/gotd/log/logzap"
	"github.com/gotd/td/session"
	"github.com/gotd/td/session/tdesktop"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/query"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"golang.org/x/time/rate"

	"github.com/gotd/contrib/middleware/floodwait"
	"github.com/gotd/contrib/middleware/ratelimit"
	updhook "github.com/gotd/td/telegram/updates/hook"
)

const (
	PathToTelegramData       = "accounts"
	PathToSessionsFolder     = "sessions"
	LLMServerURL             = "http://localhost:8080"
	MaxRetriesToStartAccount = 3
	LogLevel                 = zap.InfoLevel
	MaxDialogSize            = 8
	CleanupDialogsEvery      = 30 * time.Minute
)

var (
	logger *zap.Logger
	llm    *LLM

	populatePeers    []string
	enableLibLogging bool
)

type Account struct {
	tdesktop.Account
	Path  string
	Proxy string
}

func main() {
	var err error

	flag.BoolVar(&enableLibLogging, "enable-lib-logs", false, "Show gotd/td logs")
	flag.Func("populate-peers", "Populate peers (all or comma-separated accounts)", populatePeersFlagHandler)
	flag.Parse()

	logger = createLogger()
	defer logger.Sync()

	llm, err = NewLLM("localhost:50051")
	if err != nil {
		logger.Fatal(err.Error())
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err = run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		logger.Fatal(err.Error())
	}
}

func run(ctx context.Context) error {
	accounts := collectAccounts(PathToTelegramData)
	if len(accounts) == 0 {
		return errors.New("no accounts")
	}

	wg := sync.WaitGroup{}
	for _, account := range accounts {
		wg.Add(1)
		go worker(ctx, &wg, account)
	}

	wg.Wait()

	return ctx.Err()
}

func worker(ctx context.Context, wg *sync.WaitGroup, account Account) {
	defer wg.Done()

	var err error
	var wait = 5 * time.Second

	err = startAccount(ctx, account)
	if err == nil {
		return
	}

	for range MaxRetriesToStartAccount {
		logger.Warn("Failed to start account. Retrying...",
			zap.String("account", account.Path),
			zap.String("error", err.Error()))

		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			err = startAccount(ctx, account)
			if err == nil {
				return
			}
		}
	}

	if err != nil {
		logger.Error("Failed to start account after maximum retries. Other accounts will continue running",
			zap.String("account", account.Path), zap.String("error", err.Error()))
	}
}

func startAccount(ctx context.Context, account Account) error {
	// account session
	sessionStorage, err := createSession(ctx, account.Account)
	if err != nil {
		return err
	}

	// peers and state storages
	sessionDir := filepath.Join(PathToSessionsFolder, fmt.Sprintf("ID%d", account.Authorization.UserID))
	sm, err := NewStorageManager(sessionDir)
	if err != nil {
		return err
	}
	defer sm.Close()
	peerStorage := pebble.NewPeerStorage(sm.PeerDB)
	stateStorage := bbolt.NewStateStorage(sm.StateDB)

	// update dispatcher
	dispatcher := tg.NewUpdateDispatcher()
	updateHandler := storage.UpdateHook(dispatcher, peerStorage)
	updatesRecovery := updates.New(updates.Config{
		Handler: updateHandler,
		Storage: stateStorage,
	})

	// waiter
	waiter := floodwait.NewWaiter()

	// options and client
	options := telegram.Options{
		SessionStorage: sessionStorage,
		UpdateHandler:  updatesRecovery,
		Middlewares: []telegram.Middleware{
			waiter,
			updhook.AffectedHook(updatesRecovery),
			ratelimit.New(rate.Every(100*time.Millisecond), 5),
		},
	}
	if enableLibLogging {
		options.Logger = logzap.New(logger)
	}
	client := telegram.NewClient(telegram.TestAppID, telegram.TestAppHash, options)

	// Bot
	bot := NewBot(client, peerStorage)

	// update handlers
	dispatcher.OnNewMessage(bot.privateMessageHandler(ctx))
	// dispatcher.OnNewChannelMessage(bot.channelMessageHandler(ctx))

	return waiter.Run(ctx, func(ctx context.Context) error {
		return client.Run(ctx, func(ctx context.Context) error {
			self, err := client.Self(ctx)
			if err != nil {
				return err
			}

			if len(populatePeers) > 0 {
				all := populatePeersAll()
				if all || slices.Contains(populatePeers, filepath.Base(account.Path)) {
					logger.Info("Populating peer storage", zap.String("account", account.Path))
					collector := storage.CollectPeers(peerStorage)
					if err := collector.Dialogs(ctx, query.GetDialogs(client.API()).Iter()); err != nil {
						return err
					}
					logger.Info("Done populating peer storage", zap.String("account", account.Path))
				}
			}

			updateAccountPrivacy(ctx, client)

			return updatesRecovery.Run(ctx, client.API(), int64(account.Authorization.UserID), updates.AuthOptions{
				IsBot: false,
				OnStart: func(ctx context.Context) {
					logger.Info("Account started", zap.String("first_name", self.FirstName), zap.String("username", self.Username))
				},
			})
		})
	})
}

func createSession(ctx context.Context, account tdesktop.Account) (session.Storage, error) {
	dir := filepath.Join(PathToSessionsFolder, fmt.Sprintf("ID%d", account.Authorization.UserID))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	storage := &session.FileStorage{Path: filepath.Join(dir, "session.json")}
	loader := session.Loader{Storage: storage}
	data, err := session.TDesktopSession(account)
	if err != nil {
		return nil, err
	}
	if err := loader.Save(ctx, data); err != nil {
		return nil, err
	}
	return storage, nil
}

func createLogger() *zap.Logger {
	enc := zap.NewProductionEncoderConfig()
	enc.TimeKey = ""
	enc.EncodeLevel = zapcore.CapitalColorLevelEncoder
	core := zapcore.NewCore(
		zapcore.NewConsoleEncoder(enc),
		zapcore.AddSync(os.Stdout),
		LogLevel,
	)
	return zap.New(core)
}

func collectAccounts(dir string) []Account {
	accounts := make([]Account, 0)

	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.IsDir() {
			return nil
		}

		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}

		if !filepath.IsLocal(rel) ||
			rel == "." ||
			filepath.Dir(rel) != "." {
			return nil
		}

		logger.Info("Loading account", zap.String("path", path))

		curAccounts, err := tdesktop.Read(path, nil)
		if err != nil {
			return err
		}

		proxy := readAccountsProxyURLs(filepath.Join(path, "proxy.txt"))

		for _, a := range curAccounts {
			accounts = append(accounts, Account{Account: a, Proxy: proxy, Path: path})
		}

		return nil
	})

	return accounts
}

func readAccountsProxyURLs(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	if scanner.Scan() {
		return strings.TrimSpace(scanner.Text())
	}

	return ""
}
