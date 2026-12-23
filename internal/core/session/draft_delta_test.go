// draft_delta_test.go 覆盖 AppendDraftDelta 流式增量持久化、8KB 自动刷盘、崩溃恢复及与 UpdateDraft 混用一致性。
package session

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/llm"
)

func TestAppendDraftDeltaRoundTripAndMixedSnapshot(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "draft-delta.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 失败：%v", err)
	}
	sum, err := st.Create(ctx)
	if err != nil {
		t.Fatalf("Create 失败：%v", err)
	}
	head := DraftHead{Model: "claude-sonnet-4", Provider: "anthropic", Timestamp: 54321}

	if err := st.AppendDraftDelta(ctx, sum.ID, head, "thinking", "步骤一："); err != nil {
		t.Fatalf("AppendDraftDelta thinking 1 失败：%v", err)
	}
	if err := st.AppendDraftDelta(ctx, sum.ID, head, "thinking", "分析调用链。"); err != nil {
		t.Fatalf("AppendDraftDelta thinking 2 失败：%v", err)
	}
	// 超过 DraftBatchChars 应自动刷盘。
	bigChunk := strings.Repeat("正文块-", 2200)
	if err := st.AppendDraftDelta(ctx, sum.ID, head, "text", bigChunk); err != nil {
		t.Fatalf("AppendDraftDelta text 失败：%v", err)
	}
	if st.HasPendingDraft(sum.ID) {
		t.Fatal("单次追加超过 DraftBatchChars 后应已立即刷盘，不应残留 pending")
	}
	// 混用 UpdateDraft 追加尾巴，验证 lastSnap 同步一致。
	if err := st.UpdateDraft(ctx, sum.ID, head, []llm.Content{
		{Type: "thinking", Thinking: "步骤一：分析调用链。"},
		{Type: "text", Text: bigChunk + "收尾。"},
	}); err != nil {
		t.Fatalf("混用 UpdateDraft 失败：%v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close 失败：%v", err)
	}

	reopened, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("重启 Open 失败：%v", err)
	}
	defer func() { _ = reopened.Close() }()

	recs, err := reopened.Records(ctx, sum.ID)
	if err != nil || len(recs) != 1 {
		t.Fatalf("期望恢复 1 条记录，实际 len=%d err=%v", len(recs), err)
	}
	got := recs[0].Message
	if got.ThinkingText() != "步骤一：分析调用链。" {
		t.Fatalf("恢复的思考文本不符：%q", got.ThinkingText())
	}
	if got.Text() != bigChunk+"收尾。" {
		t.Fatalf("恢复的正文长度不符：got=%d want=%d", len(got.Text()), len(bigChunk+"收尾。"))
	}
}
