package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"mikanbot/internal/tgate"
)

func TestUpdatePoolPreservesPerChatOrderAndParallelizesAcrossChats(t *testing.T) {
	var (
		mu       sync.Mutex
		order    []int64
		chat2Ran = make(chan struct{})
		release1 = make(chan struct{})
	)
	pool := newUpdatePool(func(_ context.Context, up tgate.Update) {
		if up.Message.Chat.ID == 1 && up.UpdateID == 1 {
			<-release1
		}
		mu.Lock()
		order = append(order, up.UpdateID)
		mu.Unlock()
		if up.Message.Chat.ID == 2 {
			close(chat2Ran)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool.Start(ctx)

	pool.Submit(ctx, tgate.Update{UpdateID: 1, Message: &tgate.Message{Chat: tgate.Chat{ID: 1, Type: "private"}}})
	pool.Submit(ctx, tgate.Update{UpdateID: 2, Message: &tgate.Message{Chat: tgate.Chat{ID: 1, Type: "private"}}})
	pool.Submit(ctx, tgate.Update{UpdateID: 3, Message: &tgate.Message{Chat: tgate.Chat{ID: 2, Type: "private"}}})

	// Chat 2 must complete even while Chat 1 is blocked!
	select {
	case <-chat2Ran:
	case <-time.After(time.Second):
		t.Fatal("chat 2 was blocked by slow chat 1")
	}

	close(release1)
	pool.Stop()

	// Within chat 1, update 1 MUST precede update 2.
	pos := map[int64]int{}
	for i, id := range order {
		pos[id] = i
	}
	if len(order) != 3 || pos[1] > pos[2] {
		t.Fatalf("unexpected order: %v", order)
	}
}

func TestUpdatePoolRecoversPanicAndDropsOverflowWithoutBlocking(t *testing.T) {
	ranAfterPanic := make(chan struct{})
	pool := newUpdatePool(func(_ context.Context, up tgate.Update) {
		if up.UpdateID == 10 {
			panic("simulated handler crash")
		}
		if up.UpdateID == 11 {
			close(ranAfterPanic)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool.Start(ctx)

	pool.Submit(ctx, tgate.Update{UpdateID: 10, Message: &tgate.Message{Chat: tgate.Chat{ID: 7, Type: "private"}}})
	pool.Submit(ctx, tgate.Update{UpdateID: 11, Message: &tgate.Message{Chat: tgate.Chat{ID: 7, Type: "private"}}})

	select {
	case <-ranAfterPanic:
	case <-time.After(time.Second):
		t.Fatal("worker did not continue after panic recovery")
	}
	pool.Stop()

	// Overflow test: a blocked shard must not block Submit().
	block := make(chan struct{})
	pool2 := newUpdatePool(func(_ context.Context, up tgate.Update) {
		if up.Message.Chat.ID == 1 {
			<-block
		}
	})
	pool2.Start(ctx)
	dropped := 0
	for i := range workerQueueCap + 20 {
		if !pool2.Submit(ctx, tgate.Update{UpdateID: int64(i + 1), Message: &tgate.Message{Chat: tgate.Chat{ID: 1, Type: "private"}}}) {
			dropped++
		}
	}
	if dropped == 0 {
		t.Fatal("expected excess updates on saturated shard to be dropped non-blockingly")
	}
	close(block)
	pool2.Stop()
}
