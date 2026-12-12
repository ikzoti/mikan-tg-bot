package main

import (
	"context"
	"sync"
	"time"

	"mikanbot/internal/tgate"
)

const (
	workerShards   = 8
	workerQueueCap = 64
	updateTimeout  = 15 * time.Second
)

// updatePool fans Telegram updates across fixed per-chat shards so one slow or
// flooding user never stalls other users, while preserving strict per-chat order.
type updatePool struct {
	shards [workerShards]chan tgate.Update
	handle func(context.Context, tgate.Update)
	wg     sync.WaitGroup
}

func newUpdatePool(handle func(context.Context, tgate.Update)) *updatePool {
	p := &updatePool{handle: handle}
	for i := range p.shards {
		p.shards[i] = make(chan tgate.Update, workerQueueCap)
	}
	return p
}

func (p *updatePool) Start(ctx context.Context) {
	for i := range p.shards {
		ch := p.shards[i]
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case up, ok := <-ch:
					if !ok {
						return
					}
					uctx, cancel := context.WithTimeout(ctx, updateTimeout)
					p.handle(uctx, up)
					cancel()
				}
			}
		}()
	}
}

func (p *updatePool) Submit(ctx context.Context, up tgate.Update) {
	idx := chatShard(updateChatID(up))
	select {
	case p.shards[idx] <- up:
	case <-ctx.Done():
	}
}

func (p *updatePool) Stop() {
	for i := range p.shards {
		close(p.shards[i])
	}
	p.wg.Wait()
}

func updateChatID(up tgate.Update) int64 {
	switch {
	case up.CallbackQuery != nil && up.CallbackQuery.Message != nil:
		return up.CallbackQuery.Message.Chat.ID
	case up.Message != nil:
		return up.Message.Chat.ID
	case up.PreCheckoutQuery != nil:
		return up.PreCheckoutQuery.From.ID
	default:
		return up.UpdateID
	}
}

func chatShard(chatID int64) int {
	v := chatID % workerShards
	if v < 0 {
		v = -v
	}
	return int(v)
}
