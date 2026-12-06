package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"time"

	_ "modernc.org/sqlite"

	mnemosv1 "github.com/elz7/telegram-llm-userbot/proto/mnemos/v1"

	"github.com/nocturnium/llm-go-sdk/v6/pkg/providers/llamacpp"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"google.golang.org/grpc"
)

const (
	LogLevel          = zap.InfoLevel
	CleanupChatsEvery = 20 * time.Second
	MaxChatSize       = 8
)

var (
	logger       *zap.Logger
	systemPrompt string

	modelPath            string
	systemPromptPath     string
	chatTemplateFilePath string
)

func createLLMClient() (*llamacpp.Client, error) {
	client, err := llamacpp.New()
	if err != nil {
		return nil, err
	}
	return client, nil
}

func startLLMServer(ctx context.Context, modelPath string) error {
	cmd := exec.CommandContext(ctx, "llama-server",
		"--model", modelPath,

		"--parallel", "1", // Один параллельный запрос
		"--ctx-size", "2048", // Контекст 2048 токенов
		"--batch-size", "512", // Размер batch
		"--ubatch-size", "512", // Размер micro-batch
		"--reasoning", "off", // Размышление
		"--jinja",

		"--host", "127.0.0.1",
		"--port", "8080",
	)

	if len(chatTemplateFilePath) != 0 {
		cmd.Args = append(cmd.Args, "--chat-template-file")
		cmd.Args = append(cmd.Args, chatTemplateFilePath)
	}

	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return err
	}

	go func() {
		_ = cmd.Wait()
	}()

	return nil
}

func run(ctx context.Context) error {
	listen, err := net.Listen("tcp", ":50051")
	if err != nil {
		return err
	}
	defer listen.Close()

	if err := startLLMServer(ctx, modelPath); err != nil {
		return err
	}

	llm, err := createLLMClient()
	if err != nil {
		return err
	}

	db, err := sql.Open("sqlite", "app.db")
	if err != nil {
		return err
	}
	defer db.Close()

	if err := migrateDB(db); err != nil {
		return err
	}

	server := grpc.NewServer()
	app := NewRuntimeService(llm, db)
	mnemosv1.RegisterRuntimeServiceServer(
		server,
		app,
	)
	app.RunChatsCleanup(ctx)

	go func() {
		<-ctx.Done()
		server.GracefulStop()
	}()

	logger.Info("gRPC Server: Listen on 0.0.0.0:50051")
	return server.Serve(listen)
}

func main() {
	flag.StringVar(&systemPromptPath, "s", "system-prompt.txt", "Path to system prompt")
	flag.StringVar(&modelPath, "m", "models/qwen3-4b.gguf", "Path to model")
	flag.StringVar(&chatTemplateFilePath, "t", "", "Chat template file path")
	flag.Parse()

	logger = createLogger()
	defer logger.Sync()

	if err := loadSystemPrompt(systemPromptPath); err != nil {
		logger.Fatal(err.Error())
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err := run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		logger.Fatal(err.Error())
	}
}

func loadSystemPrompt(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}

	content, err := io.ReadAll(file)
	if err != nil {
		return err
	}

	systemPrompt = string(content)
	return nil
}

func createLogger() *zap.Logger {
	cfg := zap.NewProductionEncoderConfig()
	cfg.TimeKey = ""
	cfg.EncodeLevel = zapcore.CapitalColorLevelEncoder

	core := zapcore.NewCore(
		zapcore.NewConsoleEncoder(cfg),
		zapcore.AddSync(os.Stdout),
		LogLevel,
	)

	return zap.New(core)
}
