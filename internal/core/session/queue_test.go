// queue_test.go 验证会话队列的待发容量、恢复项隔离与并发写入。
package session

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

func openQueueStore(t *testing.T, path string) *Store {
	t.Helper()
	store, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store
}

func TestQueueCapacityExcludesAccepted(t *testing.T) {
	ctx := t.Context()
	store := openQueueStore(t, filepath.Join(t.TempDir(), "sessions.db"))
	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 64 {
		if _, err := store.Enqueue(ctx, s.ID, QueueItem{Text: "待发"}); err != nil {
			t.Fatalf("第 %d 条入队失败：%v", i+1, err)
		}
	}
	if _, err := store.Enqueue(ctx, s.ID, QueueItem{}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("第 65 条入队错误：%v", err)
	}
	if _, err := store.PushSteered(ctx, s.ID, QueueItem{}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("满队列插话错误：%v", err)
	}
	recovery := QueueItem{AcceptedPendingPersist: true}
	if _, err := store.Enqueue(ctx, s.ID, recovery); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PushSteered(ctx, s.ID, recovery); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.Dequeue(ctx, s.ID); err != nil || !ok {
		t.Fatalf("出队失败：ok=%v err=%v", ok, err)
	}
	item, err := store.PushSteered(ctx, s.ID, QueueItem{Text: "插话"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkQueueItemAccepted(ctx, s.ID, item, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Enqueue(ctx, s.ID, QueueItem{Text: "末条"}); err != nil {
		t.Fatal(err)
	}
	if got, err := store.ListQueue(ctx, s.ID); err != nil || len(got) != 64 || got[63].Text != "末条" {
		t.Fatalf("待发数量或顺序错误：len=%d err=%v", len(got), err)
	}
	if pending, err := store.ListAcceptedPendingSteers(ctx, s.ID); err != nil || len(pending) != 3 {
		t.Fatalf("恢复项错误：len=%d err=%v", len(pending), err)
	}
	other, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Enqueue(ctx, other.ID, QueueItem{}); err != nil {
		t.Fatalf("其他会话不应受限：%v", err)
	}
}

func TestConcurrentQueueCapacity(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "sessions.db")
	a, b := openQueueStore(t, path), openQueueStore(t, path)
	s, err := a.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const attempts = 80
	results := make(chan error, attempts)
	for i := range attempts {
		go func() {
			insert := a.Enqueue
			if i%2 == 0 {
				insert = b.PushSteered
			}
			_, err := insert(ctx, s.ID, QueueItem{})
			results <- err
		}()
	}
	accepted := 0
	for range attempts {
		if err := <-results; err == nil {
			accepted++
		} else if !errors.Is(err, ErrQueueFull) {
			t.Error(err)
		}
	}
	if got, err := a.ListQueue(ctx, s.ID); err != nil || accepted != MaxSessionQueueLen || len(got) != accepted {
		t.Fatalf("并发入队成功 %d 条，落库 %d 条，err=%v", accepted, len(got), err)
	}
}

func TestRestoreQueueItemBypassesCapAndPreservesLaneOrder(t *testing.T) {
	ctx := t.Context()
	store := openQueueStore(t, filepath.Join(t.TempDir(), "sessions.db"))
	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PushSteered(ctx, s.ID, QueueItem{ID: "steer-1", Text: "插话1"}); err != nil {
		t.Fatal(err)
	}
	for i := range MaxSessionQueueLen - 1 {
		if _, err := store.Enqueue(ctx, s.ID, QueueItem{Text: "普通"}); err != nil {
			t.Fatalf("第 %d 条普通入队失败：%v", i+1, err)
		}
	}
	if _, err := store.RestoreQueueItem(ctx, s.ID, QueueItem{ID: "rb-normal", Text: "回滚普通"}); err != nil {
		t.Fatalf("满队列普通回滚不应被上限拦截：%v", err)
	}
	if _, err := store.RestoreQueueItem(ctx, s.ID, QueueItem{ID: "rb-steer", Text: "回滚插话", Steered: true}); err != nil {
		t.Fatalf("满队列插话回滚不应被上限拦截：%v", err)
	}
	got, err := store.ListQueue(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != MaxSessionQueueLen+2 {
		t.Fatalf("队列长度应为 %d，got=%d", MaxSessionQueueLen+2, len(got))
	}
	if got[0].ID != "steer-1" || got[1].ID != "rb-steer" || got[2].ID != "rb-normal" {
		t.Fatalf("回滚后车道顺序错误：前3项=%q,%q,%q", got[0].ID, got[1].ID, got[2].ID)
	}
}

func TestSameQueuedMessageChecksIdentityMetadataAndIgnoresSteered(t *testing.T) {
	base := QueueItem{
		ID:          "q-1",
		CreatedAt:   1000,
		Text:        "hello",
		DisplayText: "hello",
		Origin:      "subagent",
		ChildID:     "child-1",
		FromPlugin:  "com.example.collab",
		Delivery: &RecordDeliveryMeta{
			FromPlugin:    "com.example.collab",
			Kind:          "report",
			SourceSession: "child-1",
			Status:        "done",
			Details:       json.RawMessage(`{"k":1}`),
		},
		OutcomeReply: &RecordOutcomeReply{CardID: "card-1", OptionID: "opt-a"},
	}

	// Steered 变化不影响身份相等。
	steered := base
	steered.Steered = true
	if !base.SameQueuedMessage(steered) || !steered.SameQueuedMessage(base) {
		t.Fatal("SameQueuedMessage 应排除 Steered 差异")
	}

	diffCases := []struct {
		name   string
		mutate func(*QueueItem)
	}{
		{"origin", func(q *QueueItem) { q.Origin = "user" }},
		{"childId", func(q *QueueItem) { q.ChildID = "child-2" }},
		{"fromPlugin", func(q *QueueItem) { q.FromPlugin = "com.example.other" }},
		{"delivery_nil", func(q *QueueItem) { q.Delivery = nil }},
		{"delivery_details", func(q *QueueItem) {
			cp := *q.Delivery
			cp.Details = json.RawMessage(`{"k":2}`)
			q.Delivery = &cp
		}},
		{"outcomeReply_nil", func(q *QueueItem) { q.OutcomeReply = nil }},
		{"outcomeReply_opt", func(q *QueueItem) {
			cp := *q.OutcomeReply
			cp.OptionID = "opt-b"
			q.OutcomeReply = &cp
		}},
	}
	for _, tc := range diffCases {
		t.Run(tc.name, func(t *testing.T) {
			other := base
			tc.mutate(&other)
			if base.SameQueuedMessage(other) {
				t.Fatalf("字段 %s 不同时 SameQueuedMessage 必须返回 false", tc.name)
			}
		})
	}
}
