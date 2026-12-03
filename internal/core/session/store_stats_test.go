// store_stats_test.go 验证 Store.Stats 的轮次/步数、主回复缓存用量与按模型聚合逻辑。
package session

import (
	"context"
	"path/filepath"
	"testing"

	"plume/internal/core/llm"
)

func TestStoreStatsByModelAndReply(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	created, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "你好"}}},
		{
			Role:     llm.RoleAssistant,
			Provider: "anthropic",
			Model:    "claude-sonnet-4-5",
			Content:  []llm.Content{{Type: "text", Text: "步一"}},
			Usage:    &llm.Usage{Input: 1000, Output: 200, CacheRead: 3000, CacheWrite: 500},
		},
		{
			Role:     llm.RoleAssistant,
			Provider: "anthropic",
			Model:    "claude-sonnet-4-5",
			Content:  []llm.Content{{Type: "text", Text: "步二"}},
			Usage:    &llm.Usage{Input: 400, Output: 100, CacheRead: 1000, CacheWrite: 0},
		},
		{
			Role:    llm.RoleAssistant,
			Model:   "openai/gpt-5",
			Content: []llm.Content{{Type: "text", Text: "步三"}},
			Usage:   &llm.Usage{Input: 600, Output: 300, CacheRead: 200, CacheWrite: 100},
		},
	}
	for _, m := range msgs {
		if err := store.Append(ctx, created.ID, m); err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.Stats(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Turns != 1 || got.Steps != 3 || got.MessageCount != 4 {
		t.Fatalf("轮次/步数统计不对：got=%+v", got)
	}
	if got.Input != 2000 || got.Output != 600 || got.CacheRead != 4200 || got.CacheWrite != 600 {
		t.Fatalf("总 token 汇总不对：got=%+v", got)
	}
	if got.Reply.Input != 2000 || got.Reply.CacheRead != 4200 || got.Reply.CacheWrite != 600 {
		t.Fatalf("主回复用量不对：got=%+v", got.Reply)
	}
	sonnet := got.ByModel["anthropic/claude-sonnet-4-5"]
	if sonnet.Input != 1400 || sonnet.Output != 300 || sonnet.CacheRead != 4000 || sonnet.CacheWrite != 500 {
		t.Fatalf("anthropic/claude-sonnet-4-5 按模型汇总不对：got=%+v", sonnet)
	}
	gpt := got.ByModel["openai/gpt-5"]
	if gpt.Input != 600 || gpt.Output != 300 || gpt.CacheRead != 200 || gpt.CacheWrite != 100 {
		t.Fatalf("openai/gpt-5 按模型汇总不对：got=%+v", gpt)
	}
}
