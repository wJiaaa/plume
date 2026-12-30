// plugin_steward_test.go 验证单会话/全局插件代管来源展示、停止隔离、高危审批守卫、代管态隐藏选择卡以及项目记忆后台总结轻提示。
package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/resources"
	"plume/internal/infra/locales"
	"plume/internal/plugin/host/capgate"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/capimpl"
)

func TestSessionStewardUIAndStopIsolation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	first, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "managed first", Steward: "com.example.fixture"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "managed second", Steward: "com.example.fixture"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.store.AppendRecord(ctx, first.ID, session.Record{FromPlugin: "com.example.fixture", Delivery: &session.RecordDeliveryMeta{Kind: "steward", FromPlugin: "com.example.fixture"}, Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "relayed prompt"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.Append(ctx, first.ID, llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{{Type: "tool_use", ID: "answered-question", Name: "ask_user", Input: json.RawMessage(`{"question":"synthetic question"}`)}}}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Append(ctx, first.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "answered-question", Name: "ask_user", Result: "ok", AnsweredBy: "com.example.fixture"}}}); err != nil {
		t.Fatal(err)
	}
	h.app.Sessions, err = h.store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.app.sessions.OpenSession(first.ID)
	h.applyUntil("managed session loaded", func() bool { return !h.app.CurrentView().Loading })
	h.settle()
	if !h.tester.HasText("由 com.example.fixture 转话，来源未经本机用户核实") {
		t.Fatalf("转话未渲染来源 %q", h.tester.Texts())
	}
	if !h.tester.HasText("由 com.example.fixture 代答") {
		t.Fatalf("历史代答注脚缺失 %q", h.tester.Texts())
	}
	if !h.tester.HasText("停止代管") || !h.tester.HasText("com.example.fixture") {
		t.Fatalf("单会话代管标记缺失 %q", h.tester.Texts())
	}
	sessions.StopSessionSteward(&h.app.App, &h.app.sidebar.sessions, first.ID)
	h.applyUntil("single stewardship cleared", func() bool { sum, ok := h.app.FindSession(first.ID); return ok && sum.Steward == "" })
	saved, err := h.store.Get(ctx, first.ID)
	if err != nil || saved.Steward != "" {
		t.Fatalf("停止未落盘 %+v %v", saved, err)
	}
	other, err := h.store.Get(ctx, second.ID)
	if err != nil || other.Steward != "com.example.fixture" {
		t.Fatalf("影响其他会话 %+v %v", other, err)
	}
}

func TestSessionStewardGateAndTrustedPersistence(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	runtime := pluginruntime.New(h.app.DataDir, nil)
	t.Cleanup(func() {
		if err := runtime.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	backend := capabilities.NewBackend(capabilities.BackendDeps{
		RT:       h.app.RT,
		PluginRT: runtime,
		Store:    h.store,
		DataDir:  h.app.DataDir,
	})
	desktop := capabilities.NewDesktop(backend, capabilities.DesktopDeps{
		App:            &h.app.App,
		Steward:        h.app.steward,
		SendToSession:  h.app.turns.SendToSession,
		StopSession:    h.app.turns.StopSession,
		ReloadSessions: h.app.sessions.ReloadSessions,
	})
	unregCap, err := capabilities.Bind(capabilities.BindOptions{
		Backend: backend,
		Desktop: desktop,
		Steward: h.app.steward,
		ExtraDeps: func(deps *capext.Deps) error {
			h.app.nativeCollab.SetStoreOverride(h.store)
			deps.WorktreeCoord = h.app.worktreeCoord
			deps.StopSessionSync = h.app.nativeCollab.StopSessionExpectedTurnSync
			deps.CollabSubsessionOps = h.app.collab.SubsessionOps()
			deps.PeerSessionOps = h.app.collab.PeerOps()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("capabilities.Bind failed: %v", err)
	}
	t.Cleanup(unregCap)
	caller := capgate.CallerIdentity{PluginID: "com.example.fixture", Manage: pluginapi.StewardManageSessions, Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsSubsession}, {Name: pluginapi.CapSessionManage}}}
	gate := capgate.NewGate(runtime.CapRouter(), capgate.QuotaConfig{})
	gate.SetSessionSteward(func(ctx context.Context, pid, sid string) bool {
		summary, err := h.store.Get(ctx, sid)
		return err == nil && summary.Steward == pid
	})
	invoke := func(request capgate.Request) (json.RawMessage, error) {
		type outcome struct {
			data json.RawMessage
			err  error
		}
		done := make(chan outcome, 1)
		go func() { data, err := gate.Invoke(ctx, request); done <- outcome{data: data, err: err} }()
		var result outcome
		h.applyUntil("capability completed", func() bool {
			select {
			case result = <-done:
				return true
			default:
				return false
			}
		})
		return result.data, result.err
	}
	raw, err := invoke(capgate.Request{Caller: caller, Capability: pluginapi.CapSessionsSubsession, Action: "launch", Payload: json.RawMessage(`{"Title":"trusted managed","Steward":"com.example.forged"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	summary, err := h.store.Get(ctx, result.SessionID)
	if err != nil || summary.Steward != caller.PluginID {
		t.Fatalf("可信归属未落盘 %+v %v %s", summary, err, raw)
	}
	decisions := make(chan agent.ApprovalDecision, 1)
	answerer := ""
	h.app.AgentRuntime.ClearApprovals()
	h.app.AgentRuntime.EnqueueApproval(&state.PendingApproval{Kind: statewf.RequestKindApproval, Req: agent.ApprovalRequest{ID: "approval-1", SessionID: summary.ID, ToolName: "bash", RecordAnswerer: func(pid string) { answerer = pid }}, RespCh: decisions})
	request := capgate.Request{Caller: caller, Capability: pluginapi.CapSessionManage, Action: "respond", SessionID: summary.ID, Payload: json.RawMessage(`{"approvalId":"approval-1","decision":"allow_once"}`)}
	if _, err := invoke(request); err != nil {
		t.Fatal(err)
	}
	if answerer != caller.PluginID {
		t.Fatalf("审批缺失代答来源 %q", answerer)
	}
	other := request
	other.Caller.PluginID = "com.example.other"
	if _, err := invoke(other); err == nil {
		t.Fatal("跨插件代答被放行")
	}
	if _, err := h.store.StopSteward(ctx, summary.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := invoke(request); err == nil {
		t.Fatal("停止单会话代管后仍可代答")
	}
}

func TestHostPlanServiceUsesStoredPlanAndOpensPanel(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	summary, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "plan fixture"})
	if err != nil {
		t.Fatal(err)
	}
	details, _ := json.Marshal(workflow.PlanDetails{PlanID: "plan-fixture", Title: "Stored fixture plan", Plan: "# Stored fixture plan\n\n- Verify host service", Status: "approved"})
	if err := h.store.Append(ctx, summary.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", Name: "submit_plan", ToolUseID: "plan-call", Details: details}}}); err != nil {
		t.Fatal(err)
	}
	rt := pluginruntime.New(h.app.DataDir, h.app.RT.Dispatch)
	t.Cleanup(func() {
		if err := rt.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	backend := capabilities.NewBackend(capabilities.BackendDeps{
		RT:       h.app.RT,
		PluginRT: rt,
		Store:    h.store,
		DataDir:  h.app.DataDir,
	})
	desktop := capabilities.NewDesktop(backend, capabilities.DesktopDeps{
		App:     &h.app.App,
		Steward: h.app.steward,
		OpenPlanPanel: func(sid, reqID, title, filePath, md string) {
			turnhost.OpenPlanPanel(&h.app.App, h.app.panelCtrl, &h.app.panels.plan, sid, reqID, title, filePath, md)
		},
	})
	unregCap, err := capabilities.Bind(capabilities.BindOptions{
		Backend: backend,
		Desktop: desktop,
		Steward: h.app.steward,
	})
	if err != nil {
		t.Fatalf("capabilities.Bind failed: %v", err)
	}
	t.Cleanup(unregCap)
	if err := rt.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "plume.plan-probe",
			Version:         "1.0.0",
			DisplayName:     "Plan Probe",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapSessionsRead, Reason: "open stored session plan"},
			},
			Inject: []string{"plume.plan"},
		},
		RunStream: func(runCtx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: "plume.plan-probe", Version: "1.0.0"})
			_ = srv.OnUIMount(func(context.Context, pluginapi.UIMountRequest, *pluginsdk.Host) error {
				return nil
			})
			_ = srv.OnUIRPC(func(rpcCtx context.Context, req pluginapi.UIRPCRequest, host *pluginsdk.Host) (pluginapi.UIRPCResponse, error) {
				resp, callErr := host.CallService(rpcCtx, pluginapi.ServiceCallRequest{
					Service:   "plume.plan",
					Method:    "open",
					SessionID: req.SessionID,
					Payload:   json.RawMessage(`{}`),
				})
				if callErr != nil {
					return pluginapi.UIRPCResponse{}, callErr
				}
				return pluginapi.UIRPCResponse{Result: resp.Data}, nil
			})
			return srv.RunStream(runCtx, r, w)
		},
	}); err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		raw json.RawMessage
		err error
	}
	result := make(chan outcome, 1)
	go func() {
		_, instGen, mountErr := rt.MountUI(ctx, "plume.plan-probe", pluginapi.UIMountRequest{
			SurfaceID: "probe",
			SlotID:    "probe",
			Kind:      pluginapi.UISlotPanel,
			SessionID: summary.ID,
			MountSeq:  1,
		})
		if mountErr != nil {
			result <- outcome{err: mountErr}
			return
		}
		resp, callErr := rt.InvokeUIRPC(ctx, "plume.plan-probe", instGen, 1, pluginapi.UIRPCRequest{
			SurfaceID: "probe",
			SessionID: summary.ID,
			Method:    "open_plan",
		})
		result <- outcome{raw: resp.Result, err: callErr}
	}()
	var out outcome
	h.applyUntil("host plan opened", func() bool {
		select {
		case out = <-result:
			return true
		default:
			return false
		}
	})
	if out.err != nil {
		t.Fatal(out.err)
	}
	var response struct {
		Opened bool
		Plan   *workflow.UnifiedPlan
	}
	if err := json.Unmarshal(out.raw, &response); err != nil || !response.Opened || response.Plan == nil || response.Plan.Title != "Stored fixture plan" {
		t.Fatalf("计划响应错误 %s %v", out.raw, err)
	}
	snap := h.app.panelCtrl.LayoutSnapshot(summary.ID)
	var found bool
	for _, ref := range snap.Tabs {
		if ref.Kind == string(statewf.PanelPlan) && ref.Owner.SessionID == summary.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("计划面板未打开 open=%v tabs=%+v", snap.Open, snap.Tabs)
	}
}

func TestSessionAndGlobalStewardStopIndependently(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	summary, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "dual stewardship", Steward: "com.example.session"})
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions, err = h.store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.app.sessions.OpenSession(summary.ID)
	h.applyUntil("dual session loaded", func() bool { return !h.app.CurrentView().Loading })
	h.app.SetStewardBanner(state.StewardBannerState{Active: true, PluginID: "com.example.global", DisplayName: "Global fixture", RelayNotice: "global stewardship fixture"})
	stoppedGlobal := 0
	h.app.chat.transcript.StopSteward = func() {
		stoppedGlobal++
		h.app.SetStewardBanner(state.StewardBannerState{})
		h.notifyAll()
	}
	h.notifyAll()
	h.settle()
	if !h.tester.HasText("global stewardship fixture") || !h.tester.HasText("此会话由 com.example.session 代管") {
		t.Fatalf("双态来源缺失 %q", h.tester.Texts())
	}
	if err := h.tester.Click("停止代管"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	saved, err := h.store.Get(ctx, summary.ID)
	if err != nil || saved.Steward != "com.example.session" || stoppedGlobal != 1 {
		t.Fatalf("全局停止影响单会话 %+v %v global=%d", saved, err, stoppedGlobal)
	}
	h.app.SetStewardBanner(state.StewardBannerState{Active: true, PluginID: "com.example.global", DisplayName: "Global fixture", RelayNotice: "global stewardship fixture"})
	h.notifyAll()
	h.settle()
	if err := h.tester.Click("此会话由 com.example.session 代管"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("single state cleared", func() bool { saved, _ := h.store.Get(ctx, summary.ID); return saved.Steward == "" })
	if !h.app.AgentRuntime.Steward.Active || stoppedGlobal != 1 {
		t.Fatalf("单会话停止影响全局 %+v calls=%d", h.app.AgentRuntime.Steward, stoppedGlobal)
	}
}

func TestProtectedApprovalAndStewardBlockMustAskHuman(t *testing.T) {
	h := newHarness(t)
	h.app.RT.BindDispatch(func(fn func()) { fn() })
	steward := h.app.steward
	ctx := context.Background()

	mustAskCh := make(chan agent.ApprovalDecision, 1)
	mustAskPA := &state.PendingApproval{
		Kind: statewf.RequestKindApproval,
		Req: agent.ApprovalRequest{
			ID:           "req-must-ask-1",
			SessionID:    "s1",
			ToolName:     "acp.permission",
			Title:        "外部 CLI 凭据红线",
			AllowAlways:  true,
			MustAskHuman: true,
			IsEscalation: false,
		},
		RespCh: mustAskCh,
	}
	h.app.AgentRuntime.ClearApprovals()
	h.app.AgentRuntime.EnqueueApproval(mustAskPA)

	err := steward.RespondApproval(ctx, "com.plume.steward", "s1", "req-must-ask-1", "allow_once")
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("Steward 代答 MustAskHuman 应返回 os.ErrPermission，got=%v", err)
	}
	var pe *pluginapi.Error
	if !errors.As(capimpl.MapErr(ctx, err), &pe) || pe.Code != pluginapi.CodePermissionDenied {
		t.Fatalf("Steward 拦截错误应映射为 CodePermissionDenied，got=%v", capimpl.MapErr(ctx, err))
	}
	if len(mustAskCh) != 0 || len(h.app.AgentRuntime.Approvals()) != 1 {
		t.Fatalf("被拦截的 MustAskHuman 审批绝不可被结算：respLen=%d pending=%d", len(mustAskCh), len(h.app.AgentRuntime.Approvals()))
	}

	if !h.app.steward.IsProtectedPluginApproval(mustAskPA) {
		t.Fatal("IsProtectedPluginApproval 必须拦截 MustAskHuman=true 的非提权审批")
	}
	for _, dec := range []string{"allow_once", "always_allow"} {
		if _, rErr := h.app.steward.ResolvePluginApprovalDecision(mustAskPA, dec, nil); !errors.Is(rErr, os.ErrPermission) {
			t.Fatalf("ResolvePluginApprovalDecision(%q) on MustAskHuman got err=%v, want os.ErrPermission", dec, rErr)
		}
	}
	if got, rErr := h.app.steward.ResolvePluginApprovalDecision(mustAskPA, "deny", nil); rErr != nil || got.Verdict != agent.VerdictDeny {
		t.Fatalf("ResolvePluginApprovalDecision(deny) on MustAskHuman got (%+v, %v), want VerdictDeny", got, rErr)
	}

	normalPA := &state.PendingApproval{
		Kind: statewf.RequestKindApproval,
		Req: agent.ApprovalRequest{
			ID:          "req-normal-2",
			SessionID:   "s1",
			ToolName:    "bash",
			Summary:     "echo ok",
			AllowAlways: true,
		},
	}
	if h.app.steward.IsProtectedPluginApproval(normalPA) {
		t.Fatal("普通非受保护审批不应被 IsProtectedPluginApproval 误拦")
	}
}

type systemPromptCaptureModel struct {
	mu      sync.Mutex
	systems []string
}

func (m *systemPromptCaptureModel) Stream(_ context.Context, _ []llm.Message, onText func(string)) (llm.Message, error) {
	if onText != nil {
		onText("ok")
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "ok"}}, StopReason: llm.StopDone}, nil
}

func (m *systemPromptCaptureModel) StreamWithOptions(_ context.Context, _ []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	m.mu.Lock()
	m.systems = append(m.systems, llm.JoinSystemSegments(opts.System))
	m.mu.Unlock()
	if cb.OnText != nil {
		cb.OnText("ok")
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "ok"}}, StopReason: llm.StopDone}, nil
}

func TestStewardHidesChoicesPromptUIAndSend(t *testing.T) {
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.SetSidebarOpen(false)
	h.tester.Resize(1080, 760)
	ctx := context.Background()

	// 1. 提示词层：代管会话不注入 ChoicesPrompt。
	capModel := &systemPromptCaptureModel{}
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model { return capModel }
	sPrompt, err := h.store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.app.ReplaceSessionList(append(h.app.Sessions, session.Summary{ID: sPrompt.ID, Steward: "plume.steward-demo"}))
	h.app.sessions.OpenSession(sPrompt.ID)
	h.applyUntil("加载代管会话", func() bool { return h.app.Views[sPrompt.ID] != nil && !h.app.Views[sPrompt.ID].Loading })
	h.app.turns.SendMessageToViewWithDelivery(h.app.Views[sPrompt.ID], false, "帮我看看状态", nil, nil, commands.DeliveryDefault, false)
	h.applyUntil("等待代管轮次完成", func() bool {
		capModel.mu.Lock()
		n := len(capModel.systems)
		capModel.mu.Unlock()
		return n >= 1 && h.app.Views[sPrompt.ID].Cancel == nil
	})
	capModel.mu.Lock()
	sysText := capModel.systems[0]
	capModel.mu.Unlock()
	if strings.Contains(sysText, workflow.ChoicesPrompt) {
		t.Fatalf("插件代管会话不应向模型注入 ChoicesPrompt")
	}

	// 2. UI 渲染层 + 发送防御层：普通会话显示选择卡，开启单会话/全局代管立即隐藏，停代管恢复。
	choicesMD := "请选一种方案：\n\n```choices\n{\"summary\":\"已准备好两种发布方案\",\"question\":\"本次采用哪种发布方式？\",\"options\":[{\"label\":\"蓝绿发布\",\"send\":\"用蓝绿发布\",\"recommended\":true},{\"label\":\"灰度发布\",\"send\":\"用灰度发布\"}]}\n```\n"
	sUI := seedTestSession(t, h, "代管隐藏选择卡", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "怎么发布"}}, Timestamp: time.Now().UnixMilli() - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: choicesMD}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli() - 1000},
	})
	h.app.sessions.OpenSession(sUI.ID)
	h.applyUntil("加载选择卡会话", func() bool {
		v := h.app.Views[sUI.ID]
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	h.settle()
	initialJoined := strings.Join(h.tester.Texts(), "\n")
	if !strings.Contains(initialJoined, "蓝绿发布") || strings.Contains(initialJoined, "复制代码") {
		t.Fatalf("非代管会话应正常渲染交互选择卡而非普通代码块，texts=%q", h.tester.Texts())
	}

	// 开启单会话代管：立即隐藏选择卡且不回退暴露 JSON 文本。
	foundUI := h.app.PatchSessionSummary(sUI.ID, func(s *session.Summary) {
		s.Steward = "plume.steward-demo"
	})
	if !foundUI {
		h.app.ReplaceSessionList(append(h.app.Sessions, session.Summary{ID: sUI.ID, Steward: "plume.steward-demo"}))
	}
	h.app.PluginsSignals().BumpSteward()
	h.app.BumpChatBanner()
	h.app.SessionSignal(sUI.ID).BumpMeta()
	h.settle()
	joined := strings.Join(h.tester.Texts(), "\n")
	if strings.Contains(joined, "蓝绿发布") || strings.Contains(joined, `"summary":"已准备好两种发布方案"`) {
		t.Fatalf("单会话代管下应隐藏选择卡且不暴露原始 JSON，texts=%q", h.tester.Texts())
	}

	// 发送防御：全局/单会话代管期间 SendChoiceCardMessageFor 拒绝发送。
	sent := false
	h.app.SetStewardBanner(state.StewardBannerState{Active: true, PluginID: "plume.steward-demo", DisplayName: "Steward"})
	turnhost.SendChoiceCardMessageFor(&h.app.App, &turnhost.Host{
		SendMessageToViewWithDelivery: func(*state.SessionView, bool, string, []pane.PendingAttachment, []pane.DraftQuote, commands.Delivery, bool) bool {
			sent = true
			return true
		},
	}, sUI.ID, sUI.ID+":seq:1:idx:2", "用蓝绿发布", nil)
	if sent {
		t.Fatal("插件代管状态下 SendChoiceCardMessageFor 必须拦截发送")
	}

	// 停止全部代管后响应式恢复显示选择卡。
	h.app.SetStewardBanner(state.StewardBannerState{})
	h.app.PatchSessionSummary(sUI.ID, func(s *session.Summary) {
		s.Steward = ""
	})
	h.app.PluginsSignals().BumpSteward()
	h.app.BumpChatBanner()
	h.app.SessionSignal(sUI.ID).BumpMeta()
	h.settle()
	if !strings.Contains(strings.Join(h.tester.Texts(), "\n"), "蓝绿发布") {
		t.Fatalf("解除代管后选择卡应自动恢复渲染，texts=%q", h.tester.Texts())
	}
}

func TestMemorySummaryHintShowsInLatestSessionAndOpensPreview(t *testing.T) {
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.SetSidebarOpen(false)
	h.tester.Resize(1080, 760)

	s1 := seedTestSession(t, h, "最近会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "讨论架构"}}, Timestamp: time.Now().UnixMilli() - 3000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "好的"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli() - 2000},
	})
	s2 := seedTestSession(t, h, "其他会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "另一件事"}}, Timestamp: time.Now().UnixMilli() - 1000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "收到"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli() - 500},
	})

	memPath := filepath.Join(t.TempDir(), "MEMORY.md")
	if err := os.WriteFile(memPath, []byte("# Project Memory\n\n- 关键架构决策"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 当前停留在 s2，后台总结完成后向 s1 挂载轻提示。
	h.app.sessions.OpenSession(s2.ID)
	h.applyUntil("加载 s2", func() bool { return h.app.Views[s2.ID] != nil && !h.app.Views[s2.ID].Loading })
	h.app.AgentRuntime.MemoryPreview.SetSessionHint(s1.ID, stateext.MemoryUpdateHint{
		SummaryPath:     memPath,
		FileName:        "MEMORY.md",
		SummarizedCount: 2,
		WrittenAt:       time.Now().UnixMilli(),
	})
	h.app.BumpChatBanner()
	h.settle()
	wantText := locales.MemoryUpdatedBanner("MEMORY.md")
	if strings.Contains(strings.Join(h.tester.Texts(), "\n"), wantText) {
		t.Fatalf("非最近会话 s2 不应显示记忆更新轻提示，texts=%q", h.tester.Texts())
	}

	// 切回最近会话 s1：顶部展示轻提示，点击「查看」打开记忆预览弹窗。
	h.app.sessions.OpenSession(s1.ID)
	h.applyUntil("加载 s1", func() bool { return h.app.Views[s1.ID] != nil && !h.app.Views[s1.ID].Loading })
	h.settle()
	if !strings.Contains(strings.Join(h.tester.Texts(), "\n"), wantText) {
		t.Fatalf("最近会话 s1 应展示项目记忆更新轻提示 %q，texts=%q", wantText, h.tester.Texts())
	}
	if err := h.tester.Click(locales.MemoryUpdatedViewAction()); err != nil {
		t.Fatalf("点击记忆轻提示查看按钮失败：%v，texts=%q", err, h.tester.Texts())
	}
	h.settle()
	if !h.app.AgentRuntime.MemoryPreview.Open || !strings.Contains(h.app.AgentRuntime.MemoryPreview.Content, "关键架构决策") {
		t.Fatalf("点击查看应打开记忆文件预览：open=%v content=%q", h.app.AgentRuntime.MemoryPreview.Open, h.app.AgentRuntime.MemoryPreview.Content)
	}

	// 删除会话同步清理残留轻提示。
	h.app.sessions.CleanupDeletedSessions([]string{s1.ID}, nil)
	if _, exists := h.app.AgentRuntime.MemoryPreview.SessionHint(s1.ID); exists {
		t.Fatal("删除会话后必须清理其记忆更新轻提示")
	}

	// 验证 session:// 资源列表过滤隐藏独立子会话（standalone）。
	hiddenStandalone, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{Owner: "plume.subagents"})
	if err != nil {
		t.Fatal(err)
	}
	if h.app.RT.Ext.ExtBundle == nil {
		turnhost.InitExtensionsRuntime(&h.app.App, &h.app.turnHost, nil)
	}
	resList, err := h.app.RT.Agent.ResourceRouter().Resolve(context.Background(), "session://", resources.Scope{SessionID: s2.ID})
	if err != nil {
		t.Fatalf("列举 session:// 失败：%v", err)
	}
	if strings.Contains(resList.Content, hiddenStandalone.ID) {
		t.Fatalf("session:// 资源列表不应暴露隐藏独立子会话：%s", resList.Content)
	}
}

// TestStewardLiveObservationPreservesApprovalGuardrails 验证在 session.live 观察流下，
// Steward 的三项后端硬红线保持完整：禁止 always_allow、禁止放行 MustAskHuman/提权、且 observe="all" 绝不放大管理权限。
func TestStewardLiveObservationPreservesApprovalGuardrails(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)

	pluginRT := pluginruntime.New(h.app.DataDir, h.app.RT.Dispatch)
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })
	h.app.pluginRT.Store(pluginRT)

	unwire, err := h.app.wirePluginRuntimeV2(pluginRT, h.store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 failed: %v", err)
	}
	t.Cleanup(unwire)

	managed, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:   "steward-live-managed",
		Steward: "plume.steward-live",
	})
	if err != nil {
		t.Fatal(err)
	}
	unmanaged, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title: "steward-live-unmanaged",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions, err = h.store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}

	liveCh := make(chan pluginapi.SessionLiveFrame, 64)
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "plume.steward-live",
			Version:         "1.0.0",
			DisplayName:     "Steward Live Probe",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Observe:         pluginapi.StewardObserveAll,
			Manage:          pluginapi.StewardManageSessions,
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapSessionObserveAll},
				{Name: pluginapi.CapSessionManage},
			},
		},
		RunStream: makeShellObserverStream(liveCh, nil, nil),
	}); err != nil {
		t.Fatalf("register steward live plugin: %v", err)
	}

	h.applyUntil("steward live observer ready", func() bool {
		return pluginRT.HasReadyLiveObservers()
	})

	normalCh := make(chan agent.ApprovalDecision, 1)
	mustAskCh := make(chan agent.ApprovalDecision, 1)
	escCh := make(chan agent.ApprovalDecision, 1)
	otherCh := make(chan agent.ApprovalDecision, 1)
	attachTestSessionView(&h.app.App, managed.ID, &state.SessionView{Id: managed.ID, Cancel: func() {}})
	h.app.AgentRuntime.ClearApprovals()
	for _, pa := range []*state.PendingApproval{
		{
			Kind:   statewf.RequestKindApproval,
			Req:    agent.ApprovalRequest{ID: "ap-normal", SessionID: managed.ID, ToolName: "bash", AllowAlways: true},
			RespCh: normalCh,
		},
		{
			Kind:   statewf.RequestKindApproval,
			Req:    agent.ApprovalRequest{ID: "ap-must-ask", SessionID: managed.ID, ToolName: "acp.permission", MustAskHuman: true, AllowAlways: true},
			RespCh: mustAskCh,
		},
		{
			Kind:   statewf.RequestKindApproval,
			Req:    agent.ApprovalRequest{ID: "ap-esc", SessionID: managed.ID, ToolName: "bash", IsEscalation: true, AllowAlways: true},
			RespCh: escCh,
		},
		{
			Kind:   statewf.RequestKindApproval,
			Req:    agent.ApprovalRequest{ID: "ap-unmanaged", SessionID: unmanaged.ID, ToolName: "bash", AllowAlways: true},
			RespCh: otherCh,
		},
	} {
		h.app.AgentRuntime.EnqueueApproval(pa)
	}
	h.app.SidebarSignals().BumpSessions()

	// 1. 确认 Steward 通过 session.live 收到待审批信号。
	var gotManagedWaiting bool
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !gotManagedWaiting {
		h.settle()
		select {
		case f := <-liveCh:
			if f.SessionID == managed.ID && f.WaitingCount == 3 && f.Phase == pluginapi.LivePhaseWaitingApproval {
				gotManagedWaiting = true
			}
		case <-time.After(10 * time.Millisecond):
		}
	}
	if !gotManagedWaiting {
		t.Fatal("steward did not receive session.live waiting_approval frame")
	}

	// 2. 即使收到 session.live，硬红线仍全面生效：
	//    (a) always_allow 被阻断；(b) MustAskHuman 与 IsEscalation 被阻断；(c) observe="all" 不能审批非代管会话。
	gate := capgate.NewGate(pluginRT.CapRouter(), capgate.QuotaConfig{})
	gate.SetSessionSteward(func(gctx context.Context, pid, sid string) bool {
		sum, gerr := h.store.Get(gctx, sid)
		return gerr == nil && sum.Steward == pid
	})
	invoke := func(req capgate.Request) error {
		done := make(chan error, 1)
		go func() {
			_, gerr := gate.Invoke(ctx, req)
			done <- gerr
		}()
		var gerr error
		h.applyUntil("steward capability completed", func() bool {
			select {
			case gerr = <-done:
				return true
			default:
				return false
			}
		})
		return gerr
	}
	caller := capgate.CallerIdentity{
		PluginID: "plume.steward-live",
		Observe:  pluginapi.StewardObserveAll,
		Manage:   pluginapi.StewardManageSessions,
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapSessionObserveAll},
			{Name: pluginapi.CapSessionManage},
		},
	}
	if err := invoke(capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapSessionManage,
		Action:     "respond",
		SessionID:  managed.ID,
		Payload:    json.RawMessage(`{"approvalId":"ap-normal","decision":"always_allow"}`),
	}); err == nil {
		t.Fatal("Steward always_allow must be rejected under session.live")
	}
	if err := invoke(capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapSessionManage,
		Action:     "respond",
		SessionID:  managed.ID,
		Payload:    json.RawMessage(`{"approvalId":"ap-must-ask","decision":"allow_once"}`),
	}); err == nil {
		t.Fatal("Steward MustAskHuman approval must be rejected under session.live")
	}
	if err := invoke(capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapSessionManage,
		Action:     "respond",
		SessionID:  managed.ID,
		Payload:    json.RawMessage(`{"approvalId":"ap-esc","decision":"allow_once"}`),
	}); err == nil {
		t.Fatal("Steward IsEscalation approval must be rejected under session.live")
	}
	if err := invoke(capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapSessionManage,
		Action:     "respond",
		SessionID:  unmanaged.ID,
		Payload:    json.RawMessage(`{"approvalId":"ap-unmanaged","decision":"allow_once"}`),
	}); err == nil {
		t.Fatal("observe=all steward must not manage or approve unmanaged sessions")
	}
	if len(normalCh) != 0 || len(mustAskCh) != 0 || len(escCh) != 0 || len(otherCh) != 0 {
		t.Fatalf("blocked approvals must remain unsettled: normal=%d mustAsk=%d esc=%d other=%d",
			len(normalCh), len(mustAskCh), len(escCh), len(otherCh))
	}
}
