package session

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"plume/internal/core/llm"
)

func TestStoreConcurrentAppendUpdateAndAutoTitle(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	const workers = 6
	const perWorker = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers*perWorker+4)

	for g := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range perWorker {
				msg := llm.Message{
					Role:    llm.RoleUser,
					Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("w%d-m%d", id, i)}},
				}
				if _, err := store.AppendReturningSeq(ctx, s.ID, msg); err != nil {
					errs <- err
				}
			}
		}(g)
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, _, err := store.SetAutoTitle(ctx, s.ID, "并发自动标题"); err != nil {
			errs <- err
		}
	}()
	go func() {
		defer wg.Done()
		if _, err := store.SetPinned(ctx, s.ID, true); err != nil {
			errs <- err
		}
	}()
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("并发写会话库报错：%v", err)
	}
	records, err := store.Records(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != workers*perWorker {
		t.Fatalf("记录总数 = %d, want %d", len(records), workers*perWorker)
	}
}

func TestStoreConcurrentDequeueNoDuplicate(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const total = 20
	for i := range total {
		if _, err := store.Enqueue(ctx, s.ID, QueueItem{Text: fmt.Sprintf("item-%d", i)}); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				item, ok, err := store.Dequeue(ctx, s.ID)
				if err != nil {
					t.Errorf("Dequeue 出错：%v", err)
					return
				}
				if !ok {
					return
				}
				mu.Lock()
				seen[item.ID]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(seen) != total {
		t.Fatalf("弹出唯一条目数 = %d, want %d", len(seen), total)
	}
	for id, count := range seen {
		if count != 1 {
			t.Fatalf("队列条目 %s 被重复弹出 %d 次", id, count)
		}
	}
}
