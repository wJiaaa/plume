package session

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/llm"
)

func TestExportMarkdownIncludesDeliveryPeerSubagentAndFiltersInternalSynthetic(t *testing.T) {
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
	// 普通用户消息
	if err := store.Append(ctx, s.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "请帮我跑测试并请评审子代理复核"}},
	}); err != nil {
		t.Fatal(err)
	}
	// 纯内部注入（<env> / <system-update> / 续写指令）：必须继续过滤！
	if err := store.Append(ctx, s.ID, llm.Message{
		Role:      llm.RoleUser,
		Synthetic: true,
		Content:   []llm.Content{{Type: "text", Text: "<env>INTERNAL_ENV_SHOULD_NOT_EXPORT</env>"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, s.ID, llm.Message{
		Role:      llm.RoleUser,
		Synthetic: true,
		MidTurn:   true,
		Content:   []llm.Content{{Type: "text", Text: "INTERNAL_MIDTURN_NUDGE"}},
	}); err != nil {
		t.Fatal(err)
	}
	// 1. 携带 Delivery（子智能体回报）的 Synthetic 记录
	if _, err := store.AppendRecord(ctx, s.ID, Record{
		Origin: "subagent",
		Delivery: &RecordDeliveryMeta{
			Kind:          "subagent_report",
			SourceSession: "sess-reviewer",
			Summary:       "安全评审完成",
			Status:        "done",
		},
		Message: llm.Message{
			Role:      llm.RoleUser,
			Synthetic: true,
			Content:   []llm.Content{{Type: "text", Text: "结论：鉴权边界全部通过\n建议补充 UNC 共享测试"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// 2. 携带 Peer（会话互通来信）的 Synthetic 记录
	if _, err := store.AppendRecord(ctx, s.ID, Record{
		Peer: &RecordPeerMeta{
			Letters: []RecordPeerLetter{
				{
					LetterID:      "let-1",
					FromSessionID: "sess-arch",
					FromLabel:     "架构会话",
				},
			},
		},
		Message: llm.Message{
			Role:      llm.RoleUser,
			Synthetic: true,
			Content:   []llm.Content{{Type: "text", Text: "请同步确认新 API 兼容性"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// 3. 携带后台命令 Delivery 的 Synthetic 记录
	if _, err := store.AppendRecord(ctx, s.ID, Record{
		Origin: "background",
		Delivery: &RecordDeliveryMeta{
			Kind:    "background_job",
			Summary: "后台构建完成",
			Status:  "exited",
		},
		Message: llm.Message{
			Role:      llm.RoleUser,
			Synthetic: true,
			Content:   []llm.Content{{Type: "text", Text: "go test PASS"}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	md, err := store.ExportMarkdown(ctx, s.ID)
	if err != nil {
		t.Fatalf("ExportMarkdown failed: %v", err)
	}
	for _, banned := range []string{"INTERNAL_ENV_SHOULD_NOT_EXPORT", "INTERNAL_MIDTURN_NUDGE"} {
		if strings.Contains(md, banned) {
			t.Fatalf("内部合成注入 %q 不应出现在 Markdown 导出中：\n%s", banned, md)
		}
	}
	for _, want := range []string{
		"安全评审完成",
		"> 结论：鉴权边界全部通过",
		"> 建议补充 UNC 共享测试",
		"架构会话",
		"> 请同步确认新 API 兼容性",
		"后台构建完成",
		"> go test PASS",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("Markdown 导出缺少期望片段 %q，实际输出：\n%s", want, md)
		}
	}
}
