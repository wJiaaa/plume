package harness

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/scratch"
)

type recordingTelemetryObserver struct {
	mu      sync.Mutex
	enabled bool
	events  []telemetry.Event
}

func (o *recordingTelemetryObserver) Enabled() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.enabled
}

func (o *recordingTelemetryObserver) SetEnabled(v bool) {
	o.mu.Lock()
	o.enabled = v
	o.mu.Unlock()
}

func (o *recordingTelemetryObserver) Record(ev telemetry.Event) {
	o.mu.Lock()
	o.events = append(o.events, ev)
	o.mu.Unlock()
}

func (o *recordingTelemetryObserver) RecordHookTrace(string, string, string, telemetry.HookTrace) {}

func (o *recordingTelemetryObserver) Snapshot() []telemetry.Event {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]telemetry.Event, len(o.events))
	copy(out, o.events)
	return out
}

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

	obs := &recordingTelemetryObserver{enabled: true}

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
	ag.SetObserver(obs)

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

	if capturedTC.SessionID != sess.ID || capturedTC.TurnID != "turn-fixed-1" || capturedTC.TurnNo != 1 || !capturedTC.IsTopLevel {
		t.Fatalf("agent.ToolContext 元数据注入异常：%+v", capturedTC)
	}
	if capturedTC.AssistantRecordSeq == nil || *capturedTC.AssistantRecordSeq != 1 {
		t.Fatalf("agent.ToolContext 应绑定工具调用所属助手记录序号 1，got=%v", capturedTC.AssistantRecordSeq)
	}
	storedRecs, rErr := store.Records(ctx, sess.ID)
	if rErr != nil || len(storedRecs) < 3 {
		t.Fatalf("expected stored turn records, len=%d err=%v", len(storedRecs), rErr)
	}
	var toolResStartedAt int64
	for _, blk := range storedRecs[2].Message.Content {
		if blk.Type == "tool_result" && blk.ToolUseID == "call-obs-1" {
			toolResStartedAt = blk.StartedAt
		}
	}
	if toolResStartedAt <= 0 {
		t.Fatalf("stored tool_result must record positive StartedAt, got=%d", toolResStartedAt)
	}
	if capturedTC.BgJobs != bgMgr || capturedTC.Wakeups != wakeMgr || capturedTC.Telemetry != obs || capturedTC.Scratch != scratchMgr || capturedTC.EngineID != DefaultHarnessID {
		t.Fatalf("agent.ToolContext 运行时管理器未注入：bg=%v wake=%v tel=%v scratch=%v engine=%q",
			capturedTC.BgJobs != nil, capturedTC.Wakeups != nil, capturedTC.Telemetry != nil, capturedTC.Scratch != nil, capturedTC.EngineID)
	}
	if capturedTC.HasTool == nil || !capturedTC.HasTool("monitor") || !capturedTC.HasTool("echo_secret") {
		t.Fatalf("顶层会话 HasTool 判定异常")
	}

	// 验证单轮内全部遥测事件（含 tool-call、tool-result 与 turn end lifecycle）统一携带正确的 Turn=1 与 EngineID。
	turnEvents := obs.Snapshot()
	if len(turnEvents) == 0 {
		t.Fatal("首轮结束后应采集到遥测事件")
	}
	for i, ob := range turnEvents {
		if ob.Turn != 1 || ob.EngineID != DefaultHarnessID {
			t.Fatalf("第 %d 条回合事件 Turn/EngineID 异常（source=%s summary=%q）：turn=%d engine=%q",
				i, ob.Source, ob.Summary, ob.Turn, ob.EngineID)
		}
	}

	// 主动记录后台送达轨迹并触发一次压缩以验证 SourceCompaction 采集。
	ag.RecordBackgroundDelivery(sess.ID, "job-1", "job finished", "Authorization: Bearer bg_secret_token_123456")
	_, _ = NewDefaultHarness(ag).Compact(ctx, nil, CompactOptions{SessionID: sess.ID, WindowTokens: 16_000, Manual: true, IdleOnly: false, Note: "", LastReqAt: time.Time{}, OnCompaction: nil})

	obsList := obs.Snapshot()
	seenSources := map[telemetry.Source]int{}
	var firstReqEv, firstThinkEv, firstAsstEv *telemetry.Event
	for i := range obsList {
		ob := obsList[i]
		seenSources[ob.Source]++
		if ob.Source == telemetry.SourceRequest && firstReqEv == nil {
			cp := ob
			firstReqEv = &cp
		}
		if ob.Source == telemetry.SourceThinking && firstThinkEv == nil {
			cp := ob
			firstThinkEv = &cp
		}
		if ob.Source == telemetry.SourceAssistant && firstAsstEv == nil {
			cp := ob
			firstAsstEv = &cp
		}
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
				t.Fatalf("遥测轨迹泄漏敏感内容或原始工具表（%s）：%+v", leak, ob)
			}
		}
	}
	for _, wantSrc := range []telemetry.Source{
		telemetry.SourceLifecycle,
		telemetry.SourceSystem,
		telemetry.SourceUser,
		telemetry.SourceRequest,
		telemetry.SourceThinking,
		telemetry.SourceAssistant,
		telemetry.SourceRetry,
		telemetry.SourceCompaction,
		telemetry.SourceToolCall,
		telemetry.SourceToolResult,
		telemetry.SourceNotice,
	} {
		if seenSources[wantSrc] == 0 {
			t.Fatalf("遥测轨迹缺少来源 %s，实际分布=%+v", wantSrc, seenSources)
		}
	}
	if firstReqEv == nil || firstReqEv.Request == nil {
		t.Fatalf("observeModelStep 应上报轻量 RequestMeta，got=%+v", firstReqEv)
	}
	if firstReqEv.EngineID != DefaultHarnessID || firstReqEv.RequestID != "turn-fixed-1-s1" {
		t.Fatalf("RequestMeta 标识异常：engine=%q reqID=%q", firstReqEv.EngineID, firstReqEv.RequestID)
	}
	if firstReqEv.Request.MessageCount == 0 || firstReqEv.Request.ToolCount != 2 || firstReqEv.Request.StopReason != string(llm.StopToolUse) {
		t.Fatalf("RequestMeta 汇总字段异常：%+v", firstReqEv.Request)
	}
	if !slices.Contains(firstReqEv.Request.ToolNames, "echo_secret") || !slices.Contains(firstReqEv.Request.ToolNames, "monitor") {
		t.Fatalf("RequestMeta.ToolNames 应包含工具名列表，got=%v", firstReqEv.Request.ToolNames)
	}
	if firstReqEv.Usage == nil || firstReqEv.Usage.Input != 120 || firstReqEv.Usage.Output != 40 {
		t.Fatalf("RequestMeta.Usage 异常：%+v", firstReqEv.Usage)
	}
	if firstThinkEv == nil || firstThinkEv.RecordSeq == nil || *firstThinkEv.RecordSeq != 1 {
		t.Fatalf("observeModelStep 应向 thinking 透传落盘 RecordSeq=1，got=%+v", firstThinkEv)
	}
	if firstAsstEv == nil || firstAsstEv.RecordSeq == nil || *firstAsstEv.RecordSeq != 3 {
		t.Fatalf("observeModelStep 应向 assistant 透传落盘 RecordSeq=3，got=%+v", firstAsstEv)
	}

	// 验证订阅关闭后（Enabled()==false）零事件上报。
	obs.SetEnabled(false)
	beforeDisabled := len(obs.Snapshot())
	if _, err := NewDefaultHarness(ag).RunTurn(ctx, &observeRichModel{}, agent.TurnRequest{
		SessionID: sess.ID,
		Text:      "no subscriber turn",
		Scope:     workspace.Scope{CWD: dir, DataDir: dir},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatal(err)
	}
	if afterDisabled := len(obs.Snapshot()); afterDisabled != beforeDisabled {
		t.Fatalf("disabled observer must drop all events: before=%d after=%d", beforeDisabled, afterDisabled)
	}

	// 验证子会话与侧聊独立会话均隐藏 TopLevelOnly 工具。
	for _, tcCase := range []struct {
		name string
		cfg  agent.PromptConfig
	}{
		{name: "subsession", cfg: agent.PromptConfig{Control: agent.ControlChild}},
		{name: "sidechat", cfg: agent.PromptConfig{Control: agent.ControlSidechat}},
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
