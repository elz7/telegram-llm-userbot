package main

import (
	"time"

	llms "github.com/nocturnium/llm-go-sdk/v6"
)

type Message struct {
	llms.Message
	Time time.Time
}

type Chat struct {
	bucket  []Message
	maxSize int
}

func NewMessage(role, content string, time time.Time) Message {
	return Message{Role: llms.Role(role), Content: content, Time: time}
}

func NewChat(maxSize int) *Chat {
	if maxSize < 2 {
		panic("Chat: maxSize must be at least 2")
	}
	return &Chat{
		bucket:  make([]Message, 0, maxSize),
		maxSize: maxSize,
	}
}

func (c *Chat) Append(msg Message) {
	if len(c.bucket) >= c.maxSize {
		copy(c.bucket[1:], c.bucket[2:])
		c.bucket[len(c.bucket)-1] = msg
		return
	}

	c.bucket = append(c.bucket, msg)
}

func (c *Chat) Into() []llms.Message {
	m := make([]llms.Message, 0, len(c.bucket))
	for _, e := range c.bucket {
		m = append(m, llms.Message{Role: e.Role, Content: e.Content})
	}
	return m
}

func (c *Chat) Last() *Message {
	return &c.bucket[len(c.bucket)-1]
}

func (c *Chat) CopyWithoutPrompt() []Message {
	return append([]Message{}, c.bucket[1:]...)
}
