package harness

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/scratch"
)

type spyTopOnlyTool struct {
	name    string
	topOnly bool
	onExec  func(tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput
}

func (s spyTopOnlyTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        s.name,
		Description: "test tool " + s.name + " with huge schema marker SHOULD_NOT_APPEAR_IN_OBS",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"secret": map[string]any{"type": "string"}},
		},
	}
}
func (s spyTopOnlyTool) ReadOnly() bool     { return true }
func (s spyTopOnlyTool) TopLevelOnly() bool { return s.topOnly }
func (s spyTopOnlyTool) Execute(_ context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if s.onExec != nil {
		return s.onExec(tc, input)
	}
	return agent.ToolOutput{Content: "ok", Summary: "done"}
}

type observeRichModel struct {
	step          int
	seenToolNames [][]string
}

func (m *observeRichModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *observeRichModel) StreamWithOptions(_ context.Context, _ []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	m.step++
	names := make([]string, 0, len(opts.Tools))
	for _, t := range opts.Tools {
		names = append(names, t.Name)
	}
	m.seenToolNames = append(m.seenToolNames, names)
	if m.step == 1 {
		if cb.OnRetry != nil {
			cb.OnRetry(llm.RetryNotice{
				Track: llm.FailureUpstream, Attempt: 1, MaxAttempts: 3,
				Delay: 250 * time.Millisecond, Reason: "rate limited", Detail: "Bearer retry_secret_token_99999",
			})
		}
		return llm.Message{
			Role:     llm.RoleAssistant,
			Provider: "anthropic",
			Model:    "claude-test",
			Content: []llm.Content{
				{Type: "thinking", Thinking: "reasoning with Bearer think_secret_token_88888", Signature: "sig-must-not-leak"},
				{
					Type:  "tool_use",
					ID:    "call-obs-1",
					Name:  "echo_secret",
					Input: json.RawMessage(`{"secret":"Bearer sk-ant-api03-verysecretvalue1234567890"}`),
				},
			},
			Usage:      &llm.Usage{Input: 120, Output: 40, Total: 160},
			StopReason: llm.StopToolUse,
		}, nil
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Provider:   "anthropic",
		Model:      "claude-test",
		Content:    []llm.Content{{Type: "text", Text: "all done"}},
		Usage:      &llm.Usage{Input: 200, Output: 30, Total: 230},
		StopReason: llm.StopDone,
	}, nil
}

func TestAgentToolContextInjectionAndDiagnosticsObservation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	diagStore, err := diagnostics.Open(filepath.Join(dir, "diagnostics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer diagStore.Close()

	scratchMgr := scratch.NewManager(dir)
	bgMgr := bgjobs.NewManager(scratchMgr, nil, nil)
	defer bgMgr.CloseAll()
	wakeMgr := wakeups.NewManager(nil, nil)
	defer wakeMgr.Close()

	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	var capturedTC agent.ToolContext
	reg := agent.NewRegistry()
	reg.RegisterTool(spyTopOnlyTool{
		name:    "echo_secret",
		topOnly: false,
		onExec: func(tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			capturedTC = *tc
			return agent.ToolOutput{
				Content: "returned token=sk-ant-api03-outputsecret9876543210",
				Summary: "ran with Bearer secret_token_abcdef123456",
			}
		},
	})
	reg.RegisterTool(spyTopOnlyTool{name: "monitor", topOnly: true})

	ag := agent.NewKernel(store, reg)
	ag.SetScratchManager(scratchMgr)
	ag.SetBgJobs(bgMgr)
	ag.SetWakeups(wakeMgr)
	ag.SetDiagnostics(diagStore)

	model := &observeRichModel{}
	_, err = NewDefaultHarness(ag).RunTurn(ctx, model, agent.TurnRequest{
		SessionID:  sess.ID,
		TurnID:     "turn-fixed-1",
		Text:       "check with Authorization: Bearer super_secret_user_token_999",
		Scope:      workspace.Scope{CWD: dir, DataDir: dir},
		ProviderID: "anthropic",
		ModelID:    "claude-test",
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatal(err)
	}

	if capturedTC.SessionID != sess.ID || capturedTC.TurnID != "turn-fixed-1" || !capturedTC.IsTopLevel {
		t.Fatalf("agent.ToolContext 元数据注入异常：%+v", capturedTC)
	}
	if capturedTC.BgJobs != bgMgr || capturedTC.Wakeups != wakeMgr || capturedTC.Diagnostics != diagStore || capturedTC.Scratch != scratchMgr {
		t.Fatalf("agent.ToolContext 运行时管理器未注入：bg=%v wake=%v diag=%v scratch=%v",
			capturedTC.BgJobs != nil, capturedTC.Wakeups != nil, capturedTC.Diagnostics != nil, capturedTC.Scratch != nil)
	}
	if capturedTC.HasTool == nil || !capturedTC.HasTool("monitor") || !capturedTC.HasTool("echo_secret") {
		t.Fatalf("顶层会话 HasTool 判定异常")
	}

	// 主动记录后台送达轨迹并触发一次压缩以验证 SourceCompaction 采集。
	ag.RecordBackgroundDelivery(sess.ID, "job-1", "job finished", "Authorization: Bearer bg_secret_token_123456")
	_, _ = NewDefaultHarness(ag).Compact(ctx, nil, CompactOptions{SessionID: sess.ID, WindowTokens: 16_000, Manual: true, IdleOnly: false, Note: "", LastReqAt: time.Time{}, OnCompaction: nil})

	obsList, err := diagStore.List(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	seenSources := map[diagnostics.Source]int{}
	for _, ob := range obsList {
		seenSources[ob.Source]++
		joined := ob.Summary + "\n" + ob.Detail + "\n" + ob.Input + "\n" + ob.Output
		for _, leak := range []string{
			"sk-ant-api03-verysecretvalue1234567890",
			"sk-ant-api03-outputsecret9876543210",
			"secret_token_abcdef123456",
			"super_secret_user_token_999",
			"bg_secret_token_123456",
			"retry_secret_token_99999",
			"think_secret_token_88888",
			"SHOULD_NOT_APPEAR_IN_OBS",
		} {
			if strings.Contains(joined, leak) {
				t.Fatalf("诊断轨迹泄漏敏感内容或原始工具表（%s）：%+v", leak, ob)
			}
		}
	}
	for _, wantSrc := range []diagnostics.Source{
		diagnostics.SourceLifecycle,
		diagnostics.SourceSystem,
		diagnostics.SourceUser,
		diagnostics.SourceRequest,
		diagnostics.SourceThinking,
		diagnostics.SourceAssistant,
		diagnostics.SourceRetry,
		diagnostics.SourceCompaction,
		diagnostics.SourceToolCall,
		diagnostics.SourceToolResult,
		diagnostics.SourceNotice,
	} {
		if seenSources[wantSrc] == 0 {
			t.Fatalf("诊断轨迹缺少来源 %s，实际分布=%+v", wantSrc, seenSources)
		}
	}
	// 验证 observeModelStep 已走 RecordRequest 将系统提示词、工具表与消息去重落盘至 parts 表，且可按需回读脱敏请求体。
	if partCount := diagStore.CountParts(sess.ID); partCount == 0 {
		t.Fatal("RecordRequest 应将 system/tools/messages 写入 parts 表")
	}
	reqPayload, err := diagStore.ReadRequest(sess.ID, "turn-fixed-1-s1")
	if err != nil || reqPayload == nil || len(reqPayload.SystemPrompt) == 0 || len(reqPayload.Tools) == 0 || len(reqPayload.Messages) == 0 {
		t.Fatalf("ReadRequest 应按需拼回完整请求体，got=%+v err=%v", reqPayload, err)
	}
	if strings.Contains(string(reqPayload.Messages[0]), "super_secret_user_token_999") {
		t.Fatalf("parts 表中请求消息未脱敏：%s", string(reqPayload.Messages[0]))
	}

	// 验证子会话与侧聊独立会话均隐藏 TopLevelOnly 工具。
	for _, tcCase := range []struct {
		name string
		cfg  agent.PromptConfig
	}{
		{name: "subsession", cfg: agent.PromptConfig{IsSubsession: true}},
		{name: "sidechat", cfg: agent.PromptConfig{IsSidechat: true}},
	} {
		t.Run(tcCase.name, func(t *testing.T) {
			subSess, err := store.Create(ctx)
			if err != nil {
				t.Fatal(err)
			}
			m2 := &observeRichModel{}
			_, err = NewDefaultHarness(ag).RunTurn(ctx, m2, agent.TurnRequest{
				SessionID: subSess.ID,
				Text:      "hi",
				Scope:     workspace.Scope{CWD: dir, DataDir: dir},
				Prompt:    tcCase.cfg,
			}, agent.TurnCallbacks{})
			if err != nil {
				t.Fatal(err)
			}
			if len(m2.seenToolNames) == 0 {
				t.Fatal("模型未收到工具列表")
			}
			for _, name := range m2.seenToolNames[0] {
				if name == "monitor" {
					t.Fatalf("%s 不应暴露 TopLevelOnly 工具 monitor：%v", tcCase.name, m2.seenToolNames[0])
				}
			}
		})
	}
}
