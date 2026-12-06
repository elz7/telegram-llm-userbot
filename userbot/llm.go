package main

import (
	"context"

	mnemosv1 "github.com/elz7/telegram-llm-userbot/proto/mnemos/v1"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type LLM struct {
	conn   *grpc.ClientConn
	client mnemosv1.RuntimeServiceClient
}

func NewLLM(addr string) (*LLM, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}

	return &LLM{conn, mnemosv1.NewRuntimeServiceClient(conn)}, nil
}

func (c *LLM) Close() error {
	return c.conn.Close()
}

func (c *LLM) Chat(ctx context.Context, userID int64, message string) (string, error) {
	r, err := c.client.Chat(ctx, &mnemosv1.ChatRequest{UserId: userID, Message: message})
	if err != nil {
		return "", err
	}
	return r.Message, nil
}
