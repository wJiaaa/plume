// compaction_recovery_test.go 验证 L1 热缓存分叉拒绝模型工具调用/截断残句并安全降级 L2，避免非摘要过渡语污染历史上下文。
package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type l1RejectThenL2Model struct {
	calls int
}

func (m *l1RejectThenL2Model) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *l1RejectThenL2Model) StreamWithOptions(_ context.Context, _ []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.calls++
	// 第 1 次为 L1 热缓存分叉（携带 frozenTools）：模拟模型误发过渡语 + tool_use，必须被 callCompactionModel 拒绝！
	if len(opts.Tools) > 0 {
		return llm.Message{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "text", Text: "我先读取相关文件确认一下"},
				{Type: "tool_use", ID: "bogus-tu", Name: "read", Input: json.RawMessage(`{"path":"a.go"}`)},
			},
			StopReason: llm.StopToolUse,
		}, nil
	}
	// 降级到 L2（不带 Tools）：返回合法 6 节摘要。
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "## Goal\nL2 干净摘要"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestCompactionL1RejectsToolUseAndFallsBackToL2(t *testing.T) {
	store := openGuardTestStore(t)
	ag := New(store)
	ctx := context.Background()
	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := 0; i < 8; i++ {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		_ = store.Append(ctx, s.ID, llm.Message{
			Role:      role,
			Content:   []llm.Content{{Type: "text", Text: strings.Repeat("历史记录正文 ", 300)}},
			Timestamp: now.Add(time.Duration(i) * time.Second).UnixMilli(),
		})
	}
	fpRaw, _ := json.Marshal(prompt.FrozenPrompt{
		Head:     1,
		Sections: []prompt.Section{{ID: "identity", Text: "Plume"}},
		Tools:    []llm.ToolDefinition{{Name: "read", Description: "read file"}},
	})
	_ = store.UpdateContext(ctx, s.ID, func(cur *session.ContextRecord) { cur.Prompt = fpRaw })

	mdl := &l1RejectThenL2Model{}
	// 1. IdleOnly 模式下 L1 试图调用工具必须直接撤回报错，绝不把过渡语当摘要落盘。
	if _, err := ag.CompactSession(ctx, mdl, s.ID, 16_000, false, true, "", now.Add(-30*time.Second), nil); err == nil {
		t.Fatal("IdleOnly 下 L1 返回 tool_use 必须撤回报错")
	}

	// 2. 非 IdleOnly 模式下 L1 被拒后自动降级 L2 生成干净摘要，且不得包含工具过渡语。
	res, err := ag.CompactSession(ctx, mdl, s.ID, 16_000, true, false, "", now.Add(-30*time.Second), nil)
	if err != nil || !res.Compacted || res.Entry.Via != "independent" {
		t.Fatalf("L1 尝试调工具被拒后应降级到 L2 independent，got via=%q compacted=%v err=%v", res.Entry.Via, res.Compacted, err)
	}
	if strings.Contains(res.Entry.Summary, "我先读取相关文件") || !strings.Contains(res.Entry.Summary, "L2 干净摘要") {
		t.Fatalf("压缩摘要绝不能污染工具过渡语，got=%q", res.Entry.Summary)
	}
}
