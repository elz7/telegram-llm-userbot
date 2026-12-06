package main

import (
	"context"
	"sync"
	"time"

	"github.com/gotd/td/tg"
)

type BatchHandleFunc func(context.Context, []Event)

type Event struct {
	User    *tg.User
	Message *tg.Message
}

// BatchProcessor нужен если собеседник откровенно флудит, срет стикерами, картинками
// чтобы уменьшить нагрузку на LLM Server
type BatchProcessor struct {
	Events  chan Event
	process BatchHandleFunc

	userMu *sync.RWMutex
	users  map[int64]*userContext
}

func NewBatchProcessor(handle BatchHandleFunc) *BatchProcessor {
	return &BatchProcessor{
		Events:  make(chan Event, 100),
		process: handle,
		userMu:  &sync.RWMutex{},
		users:   make(map[int64]*userContext),
	}
}

// window - промежуток времени, в котором BatchProcessor продолжает копить новые сообщения
func (p *BatchProcessor) Run(ctx context.Context, window time.Duration) {
	mu := &sync.Mutex{}
	timers := make(map[int64]*time.Timer)
	events := make(map[int64][]Event)

	for {
		var e Event
		select {
		case <-ctx.Done():
			return
		case e = <-p.Events:
		}

		userID := e.User.ID

		p.userMu.RLock()
		if old, ok := p.users[userID]; ok {
			old.cancel()
		}
		p.userMu.RUnlock()

		mu.Lock()
		events[userID] = append(events[userID], e)
		if t := timers[userID]; t == nil {
			timers[userID] = time.AfterFunc(window, func() {
				mu.Lock()
				batch := append([]Event(nil), events[userID]...)
				if len(batch) == 0 { // повторный запуск после Reset, уже обработано
					mu.Unlock()
					return
				}
				delete(timers, userID)
				delete(events, userID)
				mu.Unlock()

				child, cancel := context.WithCancel(ctx)
				user := &userContext{child, cancel}

				p.userMu.Lock()
				p.users[userID] = user
				p.userMu.Unlock()

				defer func() {
					cancel()
					p.userMu.Lock()
					delete(p.users, userID)
					p.userMu.Unlock()
				}()

				p.process(child, batch)

			})
		} else {
			t.Reset(window)
		}
		mu.Unlock()
	}
}

type userContext struct {
	ctx    context.Context
	cancel context.CancelFunc
}
