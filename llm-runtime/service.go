package main

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"

	mnemosv1 "github.com/elz7/telegram-llm-userbot/proto/mnemos/v1"
	"go.uber.org/zap"

	llms "github.com/nocturnium/llm-go-sdk/v6"
	"github.com/nocturnium/llm-go-sdk/v6/pkg/providers/llamacpp"
)

type MessageList []Message

type Message struct {
	llms.Message
	Time time.Time
}

type RuntimeService struct {
	mnemosv1.UnimplementedRuntimeServiceServer

	llm   *llamacpp.Client
	db    *sql.DB
	mu    *sync.Mutex
	chats map[int64][]Message
}

func NewRuntimeService(llm *llamacpp.Client, db *sql.DB) *RuntimeService {
	return &RuntimeService{
		llm:   llm,
		db:    db,
		mu:    &sync.Mutex{},
		chats: make(map[int64][]Message),
	}
}

func (s *RuntimeService) Chat(ctx context.Context, req *mnemosv1.ChatRequest) (*mnemosv1.ChatResponse, error) {
	// Create new chat if not exist
	s.mu.Lock()

	chat, ok := s.chats[req.UserId]
	if !ok {
		chat = make([]Message, 0, 3)
		chat = append(chat, NewMessage("system", systemPrompt))

		var summary string

		if err := s.db.QueryRowContext(ctx, `
			SELECT summary
			FROM summaries
			WHERE user_id = ?
		`, req.UserId).Scan(&summary); err == nil {
			chat = append(chat, NewMessage("system",
				fmt.Sprintf("Это резюме по нашему предыдущему диалогу. Учитывай эту информацию\n%s", summary)))
		}
	}

	chat = append(chat, NewMessage("user", req.Message))
	s.chats[req.UserId] = chat

	s.mu.Unlock()

	// Get answer from LLM
	resp, err := s.llm.GenerateContent(ctx, MessageList(chat).Into())
	if err != nil {
		return nil, err
	}

	// Append model answer
	s.mu.Lock()
	chat = append(chat, NewMessage("assistant", resp.Content))

	// Rotate chat
	if len(chat) > MaxChatSize {
		chat = append(chat[:1], chat[len(chat)-(MaxChatSize-1):]...)
	}

	s.mu.Unlock()

	return &mnemosv1.ChatResponse{Message: resp.Content}, nil
}

func (s *RuntimeService) RunChatsCleanup(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(CleanupChatsEvery)
		for {
			select {
			case <-ticker.C:
				s.mu.Lock()
				for id, chat := range s.chats {
					last := chat[len(chat)-1]
					if time.Since(last.Time) >= CleanupChatsEvery {
						delete(s.chats, id)
						messages := append([]Message(nil), chat[1:]...)
						go s.saveChat(ctx, id, messages)
					}
				}
				s.mu.Unlock()
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (s *RuntimeService) saveChat(ctx context.Context, userID int64, chat []Message) {
	var sb strings.Builder
	sb.WriteString("Выдели важные моменты и составь краткое резюме (10-17 слов) по этому диалогу, где я - user, ты - assistant\n")
	for _, m := range chat {
		fmt.Fprintf(&sb, "%s: %s\n", m.Role, m.Content)
	}

	resp, err := s.llm.GenerateContent(ctx, []llms.Message{{Role: "user", Content: sb.String()}})
	if err != nil {
		logger.Error(err.Error())
		return
	}

	_, err = s.db.ExecContext(ctx, `
			INSERT INTO summaries (user_id, summary)
			VALUES (?, ?)
			ON CONFLICT(user_id) DO UPDATE SET
				summary = excluded.summary
	`, userID, resp.Content)

	if err != nil {
		logger.Error(err.Error())
		return
	}

	logger.Info(resp.Content, zap.Int64("user_id", userID))
}

func (arr MessageList) Into() []llms.Message {
	m := make([]llms.Message, 0, len(arr))
	for _, e := range arr {
		m = append(m, llms.Message{Role: e.Role, Content: e.Content})
	}
	return m
}

func NewMessage(role, content string) Message {
	return Message{Role: llms.Role(role), Content: content, Time: time.Now()}
}
