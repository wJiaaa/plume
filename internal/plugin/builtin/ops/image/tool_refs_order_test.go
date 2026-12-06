package image

import (
	"context"
	"path/filepath"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestCollectSessionHistoryImages_NewestIsHashOne(t *testing.T) {
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	defer func() { _ = store.Close() }()
	sum, err := store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// 旧消息含两张附件 A、B（同消息内应保序 A -> B），随后工具结果生成新图 C。
	if _, err := store.AppendReturningSeq(context.Background(), sum.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 1000,
		Content: []llm.Content{
			{Type: "image", Path: "upload-A.png", MediaType: "image/png"},
			{Type: "image", Path: "upload-B.png", MediaType: "image/png"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendReturningSeq(context.Background(), sum.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 2000,
		Content: []llm.Content{{
			Type:      "tool_result",
			ToolUseID: "gen-1",
			Name:      "image_generate",
			Images:    []llm.Content{{Type: "image", Path: "gen-C.png", MediaType: "image/png"}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	imgStore, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	tool := &Tool{host: ToolHost{Store: imgStore}}
	tc := &agent.ToolContext{SessionID: sum.ID, Store: store}
	got := tool.collectSessionHistoryImages(context.Background(), tc)
	if len(got) != 3 {
		t.Fatalf("expected 3 images, got %d (%+v)", len(got), got)
	}
	if got[0].Path != "gen-C.png" || got[1].Path != "upload-A.png" || got[2].Path != "upload-B.png" {
		t.Fatalf("unexpected ref order: got [#1=%q #2=%q #3=%q], want [gen-C.png upload-A.png upload-B.png]", got[0].Path, got[1].Path, got[2].Path)
	}
}
