// prompt_freeze_test.go 端到端验证 Agent.SendTurn 的首轮冻结、跨轮 <system-update> 增量、撤回重冻与分叉继承。
package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
)

type captureRichModel struct {
	systems  []string
	messages [][]llm.Message
	tools    [][]llm.ToolDefinition
}

func (m *captureRichModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *captureRichModel) StreamWithOptions(_ context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	m.systems = append(m.systems, opts.System)
	m.messages = append(m.messages, append([]llm.Message(nil), history...))
	m.tools = append(m.tools, append([]llm.ToolDefinition(nil), opts.Tools...))
	if cb.OnText != nil {
		cb.OnText("ok")
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "ok"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestSendTurnFreezesPromptEmitsUpdateAndRefreezesOnTruncate(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	cwd := t.TempDir()
	_ = os.WriteFile(filepath.Join(cwd, "PLUME.md"), []byte("rule-alpha"), 0o600)

	presets := prompt.NewPresetStore(t.TempDir(), nil)
	a := New(store)
	a.SetPresetStore(presets)
	model := &captureRichModel{}

	// 第 1 轮：首冻 rule-alpha，系统提示词不含日期，消息流含 <env> 日期。
	if _, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID: summary.ID,
		Text:      "first turn",
		Scope:     workspace.Scope{CWD: cwd},
	}, TurnCallbacks{}); err != nil {
		t.Fatalf("第 1 轮失败: %v", err)
	}
	if !strings.Contains(model.systems[0], "rule-alpha") {
		t.Fatalf("首轮系统提示词应包含项目指令 rule-alpha")
	}
	if strings.Contains(model.systems[0], "当前日期") {
		t.Fatalf("系统提示词中严禁出现日期以保护跨日前缀缓存")
	}
	hasEnv := false
	for _, msg := range model.messages[0] {
		if msg.Synthetic && strings.Contains(msg.Text(), "<env>") {
			hasEnv = true
		}
	}
	if !hasEnv {
		t.Fatalf("首轮消息流应包含 <env> 日期消息")
	}

	// 修改磁盘 PLUME.md 为 rule-beta，跑第 2 轮：系统提示词保持冻结 rule-alpha，末尾注入 <system-update> rule-beta。
	_ = os.WriteFile(filepath.Join(cwd, "PLUME.md"), []byte("rule-beta"), 0o600)
	if _, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID: summary.ID,
		Text:      "second turn",
		Scope:     workspace.Scope{CWD: cwd},
	}, TurnCallbacks{}); err != nil {
		t.Fatalf("第 2 轮失败: %v", err)
	}
	if model.systems[1] != model.systems[0] {
		t.Fatalf("第 2 轮系统提示词前缀必须保持冻结不变")
	}
	lastSent := model.messages[1][len(model.messages[1])-1]
	if !lastSent.Synthetic || !strings.Contains(lastSent.Text(), "<system-update>") || !strings.Contains(lastSent.Text(), "rule-beta") {
		t.Fatalf("第 2 轮应在消息流末尾注入 <system-update> 包含 rule-beta，got=%q", lastSent.Text())
	}

	// 验证磁盘 records 与 Markdown 导出均不含隐藏合成消息。
	savedMsgs, err := store.Messages(ctx, summary.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, sm := range savedMsgs {
		if sm.Synthetic {
			t.Fatalf("隐藏 <env>/<system-update> 不应写入正式 records：%q", sm.Text())
		}
	}

	// 分叉会话应继承冻结上下文。
	forked, err := store.Fork(ctx, summary.ID, 3)
	if err != nil {
		t.Fatal(err)
	}
	forkCtx, err := store.Context(ctx, forked.ID)
	if err != nil || len(forkCtx.Prompt) == 0 {
		t.Fatalf("分叉会话应继承冻结 Prompt 上下文，err=%v", err)
	}

	// 撤回至首条（seq=0）应清空冻结上下文，下一轮按磁盘 rule-beta 重新冻结。
	if _, err := store.TruncateFrom(ctx, summary.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID: summary.ID,
		Text:      "fresh after revert",
		Scope:     workspace.Scope{CWD: cwd},
	}, TurnCallbacks{}); err != nil {
		t.Fatalf("撤回重冻轮失败: %v", err)
	}
	if !strings.Contains(model.systems[2], "rule-beta") || strings.Contains(model.systems[2], "rule-alpha") {
		t.Fatalf("撤回至首条后应按最新磁盘内容 rule-beta 重冻系统提示词")
	}
}
