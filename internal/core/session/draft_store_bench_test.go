package session

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/llm"
)

// BenchmarkDraftStreamingChunks 测量 16 KB 流式回复按 32 字节增量经草稿持久层累计的 CPU 与分配开销。
func BenchmarkDraftStreamingChunks(b *testing.B) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(b.TempDir(), "sessions.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })
	sum, err := store.Create(ctx)
	if err != nil {
		b.Fatal(err)
	}
	full := strings.Repeat("Streaming chunk payload for SQLite draft benchmark.\n", 300)
	head := DraftHead{Model: "bench-model", Provider: "bench"}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var acc strings.Builder
		for pos := 0; pos < len(full); pos += 32 {
			end := min(pos+32, len(full))
			acc.WriteString(full[pos:end])
			_ = store.UpdateDraft(ctx, sum.ID, head, []llm.Content{{Type: "text", Text: acc.String()}})
		}
		_ = store.DropDraft(ctx, sum.ID)
	}
}

// BenchmarkStoreListManySessions 测量 200 个会话（每会话 15 条消息）下 Store.List 的查询与解码耗时。
func BenchmarkStoreListManySessions(b *testing.B) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(b.TempDir(), "sessions.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })

	recs := make([]Record, 15)
	for j := range recs {
		role := llm.RoleUser
		if j%2 == 1 {
			role = llm.RoleAssistant
		}
		recs[j] = Record{Message: llm.Message{
			Role:    role,
			Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("Message body #%d", j)}},
		}}
	}
	for i := range 200 {
		sum, cerr := store.CreateWithOptions(ctx, CreateOptions{Title: fmt.Sprintf("Session %03d", i)})
		if cerr != nil {
			b.Fatal(cerr)
		}
		if _, aerr := store.AppendRecords(ctx, sum.ID, recs); aerr != nil {
			b.Fatal(aerr)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		list, lerr := store.List(ctx)
		if lerr != nil || len(list) != 200 {
			b.Fatalf("unexpected list: len=%d err=%v", len(list), lerr)
		}
	}
}
