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
