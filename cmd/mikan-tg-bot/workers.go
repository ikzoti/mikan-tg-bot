package main

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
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
	shards    [workerShards]chan tgate.Update
	handle    func(context.Context, tgate.Update)
	log       *slog.Logger
	wg        sync.WaitGroup
	dropped   atomic.Int64
	lastLogNs atomic.Int64
}

func newUpdatePool(handle func(context.Context, tgate.Update)) *updatePool {
	p := &updatePool{handle: handle}
	for i := range p.shards {
		p.shards[i] = make(chan tgate.Update, workerQueueCap)
	}
	return p
}

func (p *updatePool) withLog(log *slog.Logger) *updatePool {
	p.log = log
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
					p.runOne(ctx, up)
				}
			}
		}()
	}
}

func (p *updatePool) runOne(ctx context.Context, up tgate.Update) {
	uctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil && p.log != nil {
			p.log.Error("update worker recovered from panic", "update_id", up.UpdateID, "panic", r)
		}
	}()
	p.handle(uctx, up)
}

// Submit routes an update to its per-chat shard without blocking the polling loop
// if a single shard overflows under flood.
func (p *updatePool) Submit(ctx context.Context, up tgate.Update) bool {
	if ctx.Err() != nil {
		return false
	}
	idx := chatShard(updateChatID(up))
	select {
	case p.shards[idx] <- up:
		return true
	default:
		n := p.dropped.Add(1)
		if p.log != nil {
			now := time.Now().UnixNano()
			prev := p.lastLogNs.Load()
			if now-prev >= int64(30*time.Second) && p.lastLogNs.CompareAndSwap(prev, now) {
				p.log.Warn("update shard queue full, dropping excess updates", "shard", idx, "dropped_total", n)
			}
		}
		return false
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
