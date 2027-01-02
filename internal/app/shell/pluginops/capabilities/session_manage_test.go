// session_manage_test.go 脱离完整 *shell.app 验证 capext.SessionManageOps 受控响应操作、
// 隔离视图审批/问答/计划决议、request_card 归属的人工边界、防提权红线与 Desktop.SendSession 归档会话拦截。
package capabilities

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capimpl"
)

func TestSessionManageBoundariesAndRequestResolution(t *testing.T) {
	dataDir := t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })

	app := &state.App{
		RT:       rt,
		DataDir:  dataDir,
		Views:    map[string]*state.SessionView{},
		Sessions: []session.Summary{{ID: "s1"}},
	}
	app.AgentRuntime.Workflow.EnsureInit()

	var (
		resolvedID  string
		resolvedDec agent.ApprovalDecision
	)
	resolveApproval := func(id string, dec agent.ApprovalDecision) {
		resolvedID = id
		resolvedDec = dec
		if pa, ok := app.AgentRuntime.RemoveApprovalByID(id); ok {
			pa.SettleOnce.Do(func() { pa.Answering = true })
			if pa.RespCh != nil {
				pa.RespCh <- dec
			}
		}
	}
	steward := NewSessionManageHost(SessionManageDeps{
		App:             app,
		TurnHost:        &turnhost.Host{},
		DataDir:         dataDir,
		ResolveApproval: resolveApproval,
	})

	assertSessionManageApprovalDecisions(t, steward, &resolvedID, &resolvedDec)
	assertSessionManageHumanReplies(t, steward)
}

func assertSessionManageApprovalDecisions(t *testing.T, steward *SessionManageHost, resolvedID *string, resolvedDec *agent.ApprovalDecision) {
	t.Helper()
	app := steward.app
	dataDir := app.DataDir
	ctx := context.Background()
	// 4. RespondApproval 严守提权、must_ask_human、DataDir、always_allow、跨会话与重复答复红线。
	mustAskCh := make(chan agent.ApprovalDecision, 1)
	mustAskPA := &state.PendingApproval{
		Kind:   statewf.RequestKindApproval,
		RespCh: mustAskCh,
		Req: agent.ApprovalRequest{
			ID:           "ap-must",
			SessionID:    "s1",
			ToolName:     "acp.permission",
			AllowAlways:  true,
			MustAskHuman: true,
		},
	}
	escPA := &state.PendingApproval{
		Kind: statewf.RequestKindApproval,
		Req:  agent.ApprovalRequest{ID: "ap-esc", SessionID: "s1", ToolName: "bash", IsEscalation: true},
	}
	dataDirPA := &state.PendingApproval{
		Kind: statewf.RequestKindApproval,
		Req:  agent.ApprovalRequest{ID: "ap-data", SessionID: "s1", ToolName: "write", DiffPath: filepath.Join(dataDir, "preferences.json")},
	}
	normalCh := make(chan agent.ApprovalDecision, 1)
	var answerer string
	normalPA := &state.PendingApproval{
		Kind:   statewf.RequestKindApproval,
		RespCh: normalCh,
		Req: agent.ApprovalRequest{
			ID:             "ap-ok",
			SessionID:      "s1",
			ToolName:       "bash",
			AllowAlways:    true,
			RecordAnswerer: func(pid string) { answerer = pid },
		},
	}
	app.AgentRuntime.ClearApprovals()
	for _, pa := range []*state.PendingApproval{mustAskPA, escPA, dataDirPA, normalPA} {
		app.AgentRuntime.EnqueueApproval(pa)
	}

	for _, id := range []string{"ap-must", "ap-esc", "ap-data"} {
		err := steward.RespondApproval(ctx, "com.example.st", "s1", id, "allow_once")
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("RespondApproval(%s) want os.ErrPermission, got %v", id, err)
		}
		var pe *pluginapi.Error
		if !errors.As(capimpl.MapErr(ctx, err), &pe) || pe.Code != pluginapi.CodePermissionDenied {
			t.Fatalf("RespondApproval(%s) mapped err=%v, want CodePermissionDenied", id, capimpl.MapErr(ctx, err))
		}
	}
	if len(mustAskCh) != 0 {
		t.Fatal("blocked must_ask_human approval must not be settled")
	}
	// 受保护审批（must_ask_human / 提权 / DataDir）禁止 always_allow；非 AllowAlways 普通审批也禁止 always_allow。
	if err := steward.RespondApproval(ctx, "com.example.st", "s1", "ap-must", "always_allow"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("protected approval always_allow must fail with os.ErrPermission, got %v", err)
	}
	onceOnlyPA := &state.PendingApproval{
		Kind: statewf.RequestKindApproval,
		Req:  agent.ApprovalRequest{ID: "ap-once-only", SessionID: "s1", ToolName: "bash", AllowAlways: false},
	}
	app.AgentRuntime.EnqueueApproval(onceOnlyPA)
	if err := steward.RespondApproval(ctx, "com.example.st", "s1", "ap-once-only", "always_allow"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("non-AllowAlways approval always_allow must fail with os.ErrPermission, got %v", err)
	}
	if err := steward.RespondApproval(ctx, "com.example.st", "s-other", "ap-ok", "allow_once"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cross-session RespondApproval must fail with os.ErrNotExist, got %v", err)
	}
	if err := steward.RespondApproval(ctx, "com.example.st", "s1", "ap-ok", "always_allow"); err != nil {
		t.Fatalf("normal RespondApproval(always_allow) failed: %v", err)
	}
	if answerer != "com.example.st" || *resolvedID != "ap-ok" || resolvedDec.Verdict != agent.VerdictAllowAlways || (<-normalCh).Verdict != agent.VerdictAllowAlways {
		t.Fatalf("normal approval settlement mismatch: answerer=%q id=%q dec=%+v", answerer, *resolvedID, *resolvedDec)
	}
	if err := steward.RespondApproval(ctx, "com.example.st", "s1", "ap-ok", "allow_once"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("duplicate RespondApproval must fail with os.ErrNotExist, got %v", err)
	}

	// 5. ResolvePluginApprovalDecision 对 must_ask_human 允许 deny、拦截 allow_once/always_allow。
	if !steward.IsProtectedPluginApproval(mustAskPA) {
		t.Fatal("IsProtectedPluginApproval must flag MustAskHuman")
	}
	if dec, err := steward.ResolvePluginApprovalDecision(mustAskPA, "deny", nil); err != nil || dec.Verdict != agent.VerdictDeny {
		t.Fatalf("deny on MustAskHuman got (%+v, %v), want VerdictDeny", dec, err)
	}
	if _, err := steward.ResolvePluginApprovalDecision(mustAskPA, "allow_once", nil); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("allow_once on MustAskHuman want os.ErrPermission, got %v", err)
	}

}

func assertSessionManageHumanReplies(t *testing.T, steward *SessionManageHost) {
	t.Helper()
	app := steward.app
	dataDir := app.DataDir
	ctx := context.Background()
	// 6. AnswerHuman: 计划回复保留 EnableAuto，问答支持结构与裸值，拒绝审批类越权。
	planCh := make(chan workflow.HumanResponse, 1)
	askCh := make(chan workflow.HumanResponse, 1)
	app.AgentRuntime.EnqueueApproval(&state.PendingApproval{Kind: statewf.RequestKindPlan, HumanRespCh: planCh, Req: agent.ApprovalRequest{ID: "plan-1", SessionID: "s1"}})
	app.AgentRuntime.EnqueueApproval(&state.PendingApproval{Kind: statewf.RequestKindQuestion, HumanRespCh: askCh, Req: agent.ApprovalRequest{ID: "ask-1", SessionID: "s1"}})
	if err := steward.AnswerHuman(ctx, "com.example.st", "s1", "ap-must", json.RawMessage(`{"answer":"bypass"}`)); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("AnswerHuman on approval request must fail with os.ErrPermission, got %v", err)
	}
	if err := steward.AnswerHuman(ctx, "com.example.st", "s1", "plan-1", json.RawMessage(`{"action":"approve","enableAuto":true}`)); err != nil {
		t.Fatalf("AnswerHuman(plan) failed: %v", err)
	}
	planResp := <-planCh
	var decodedPlan statewf.PlanReply
	if err := json.Unmarshal(planResp.Payload, &decodedPlan); err != nil || decodedPlan.Action != workflow.PlanDecisionApprove || !decodedPlan.EnableAuto {
		t.Fatalf("AnswerHuman(plan) should preserve EnableAuto=true, got %+v err=%v", decodedPlan, err)
	}
	if err := steward.AnswerHuman(ctx, "com.example.st", "s1", "ask-1", json.RawMessage(`"yes"`)); err != nil {
		t.Fatalf("AnswerHuman(question) failed: %v", err)
	}
	askResp := <-askCh
	var decodedAsk workflow.AskUserReply
	if err := json.Unmarshal(askResp.Payload, &decodedAsk); err != nil || len(decodedAsk.Answers) != 1 || decodedAsk.Answers[0].CustomText != "yes" {
		t.Fatalf("AnswerHuman(question) payload mismatch: %+v err=%v", decodedAsk, err)
	}

	// 7. ResolvePluginUIRequest 允许 plan allowAuto；无调度器或取消 ctx 仍拒绝。
	planCh2 := make(chan workflow.HumanResponse, 1)
	app.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Kind:        statewf.RequestKindPlan,
		HumanRespCh: planCh2,
		Req:         agent.ApprovalRequest{ID: "plan-2", SessionID: "s1"},
	})
	if _, err := steward.ResolvePluginUIRequest(ctx, "p", "surf", "plan-2", "allowAuto", nil); err != nil {
		t.Fatalf("ResolvePluginUIRequest allowAuto while steward active failed: %v", err)
	}
	planResp2 := <-planCh2
	var decodedPlan2 statewf.PlanReply
	if err := json.Unmarshal(planResp2.Payload, &decodedPlan2); err != nil || decodedPlan2.Action != workflow.PlanDecisionApprove || !decodedPlan2.EnableAuto {
		t.Fatalf("ResolvePluginUIRequest allowAuto should set EnableAuto=true, got %+v err=%v", decodedPlan2, err)
	}
	app.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Kind:        statewf.RequestKindPlan,
		HumanRespCh: make(chan workflow.HumanResponse, 1),
		Req:         agent.ApprovalRequest{ID: "plan-3", SessionID: "s1"},
	})
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := steward.ResolvePluginUIRequest(canceledCtx, "p", "surf", "plan-3", "decline", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ResolvePluginUIRequest want context.Canceled, got %v", err)
	}
	// 无可用调度器（ExpectAsyncDispatch 且未绑定 Dispatch 有界超时，或运行时已关闭）必须报错而非成功。
	asyncRT := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir})
	t.Cleanup(func() { asyncRT.Close(time.Second, nil, nil) })
	asyncRT.ExpectAsyncDispatch()
	noDispatchSteward := NewSessionManageHost(SessionManageDeps{App: &state.App{RT: asyncRT, DataDir: dataDir}})
	shortCtx, shortCancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer shortCancel()
	if _, err := noDispatchSteward.ResolvePluginUIRequest(shortCtx, "p", "surf", "plan-3", "decline", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ResolvePluginUIRequest without UI dispatcher want DeadlineExceeded, got %v", err)
	}
	asyncRT.Close(time.Second, nil, nil)
	if _, err := noDispatchSteward.ResolvePluginUIRequest(ctx, "p", "surf", "plan-2", "decline", nil); err == nil {
		t.Fatal("ResolvePluginUIRequest on closed runtime must fail")
	}
}

func TestDesktopSendSessionRejectsArchivedSession(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	activeSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Active"})
	if err != nil {
		t.Fatal(err)
	}
	archivedSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Archived"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetArchived(ctx, archivedSess.ID, true); err != nil {
		t.Fatal(err)
	}

	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })

	app := &state.App{RT: rt, DataDir: dataDir, Views: map[string]*state.SessionView{}}
	app.InsertSessionSummary(activeSess, 0)
	app.InsertSessionSummary(archivedSess, 1)

	backend := NewBackend(BackendDeps{RT: rt, Store: store, DataDir: dataDir})
	var sentSID string
	desktop := NewDesktop(backend, DesktopDeps{
		App: app,
		SendToSession: func(sid, _ string, _ commands.Delivery) (string, error) {
			sentSID = sid
			return "turn-ok", nil
		},
	})

	if _, err := desktop.SendSession(ctx, archivedSess.ID, "hello"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("archived session SendSession want os.ErrPermission, got %v", err)
	}
	if sentSID != "" {
		t.Fatalf("archived session must never invoke SendToSession, got %q", sentSID)
	}
	if turnID, err := desktop.SendSession(ctx, activeSess.ID, "hello"); err != nil || turnID != "turn-ok" || sentSID != activeSess.ID {
		t.Fatalf("active session SendSession failed: turnID=%q sentSID=%q err=%v", turnID, sentSID, err)
	}
}

func TestResolvePluginUIRequestOwnershipAndRestrictedGuard(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	app := &state.App{
		RT:      rt,
		DataDir: dataDir,
		Sessions: []session.Summary{
			{ID: "s-bots", Owner: "dev.example.bots", Restricted: true},
			{ID: "s-ops", Owner: "plume.ops"},
		},
	}
	app.AgentRuntime.EnqueueApproval(&state.PendingApproval{Kind: statewf.RequestKindApproval, Req: agent.ApprovalRequest{ID: "req-bots", SessionID: "s-bots"}})
	app.AgentRuntime.EnqueueApproval(&state.PendingApproval{Kind: statewf.RequestKindApproval, Req: agent.ApprovalRequest{ID: "req-ops", SessionID: "s-ops"}})
	steward := NewSessionManageHost(SessionManageDeps{
		App:             app,
		DataDir:         dataDir,
		ResolveApproval: func(string, agent.ApprovalDecision) {},
	})

	// 1. 即使同插件自身，也不得经外部 Bridge 裁决受限/外部归属会话审批。
	if _, err := steward.ResolvePluginUIRequest(ctx, "dev.example.bots", "ext:dev.example.bots:main", "req-bots", "decline", nil); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("restricted session approval must reject bridge resolution, got %v", err)
	}
	// 2. 跨插件 surface 前缀伪造与空槽位后缀拒绝。
	if _, err := steward.ResolvePluginUIRequest(ctx, "dev.evil", "ext:plume.ops:card", "req-ops", "decline", nil); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("mismatched surface prefix must be rejected, got %v", err)
	}
	if _, err := steward.ResolvePluginUIRequest(ctx, "plume.ops", "ext:plume.ops:", "req-ops", "decline", nil); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("empty surface slot suffix must be rejected, got %v", err)
	}
	// 3. 跨插件裁决 plume.ops 会话拒绝；plume.ops 自身表面允许 decline。
	if _, err := steward.ResolvePluginUIRequest(ctx, "plume.other", "ext:plume.other:card", "req-ops", "decline", nil); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("cross-plugin approval resolution must be rejected, got %v", err)
	}
	if _, err := steward.ResolvePluginUIRequest(ctx, "plume.ops", "ext:plume.ops:card", "req-ops", "decline", nil); err != nil {
		t.Fatalf("owning builtin plugin decline should succeed, got %v", err)
	}
}

func TestResolvePluginUIRequestExternalOwnerAndProtectedGuard(t *testing.T) {
	a := &state.App{
		RT:    state.NewRuntime(state.RuntimeOptions{}),
		Views: map[string]*state.SessionView{},
	}
	defer a.RT.Close(0, nil, nil)
	a.RT.BindDispatch(func(fn func()) { fn() })
	a.AgentRuntime.Workflow.EnsureInit()
	a.ReplaceSessionList([]session.Summary{
		{ID: "sess-ops", Owner: "com.example.ops"},
		{ID: "sess-other", Owner: "com.acme.other"},
	})
	respCh := make(chan workflow.HumanResponse, 1)
	for _, pa := range []*state.PendingApproval{
		{
			Kind:        statewf.RequestKindQuestion,
			HumanRespCh: respCh,
			Req: agent.ApprovalRequest{
				ID:        "req-remote-run",
				SessionID: "sess-ops",
				ToolName:  "com.example.ops/remote_run",
			},
		},
		{
			Kind: statewf.RequestKindApproval,
			Req: agent.ApprovalRequest{
				ID:           "req-ops-esc",
				SessionID:    "sess-ops",
				MustAskHuman: true,
			},
		},
		{
			Kind: statewf.RequestKindQuestion,
			Req: agent.ApprovalRequest{
				ID:        "req-other",
				SessionID: "sess-other",
			},
		},
	} {
		a.AgentRuntime.EnqueueApproval(pa)
	}

	var resolvedAny bool
	st := NewSessionManageHost(SessionManageDeps{
		App: a,
		ResolveApproval: func(string, agent.ApprovalDecision) {
			resolvedAny = true
		},
	})
	ctx := context.Background()

	// 1. 跨插件裁决必须被拒绝。
	if _, err := st.ResolvePluginUIRequest(ctx, "com.evil.plug", "ext:com.evil.plug:card", "req-remote-run", "answer", json.RawMessage(`{"command":"whoami"}`)); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected cross-plugin rejection, got %v", err)
	}
	if _, err := st.ResolvePluginUIRequest(ctx, "com.example.ops", "ext:com.example.ops:card", "req-other", "decline", nil); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected cross-owner rejection, got %v", err)
	}
	// 2. 高敏 MustAskHuman 审批绝不允许经外部 request_card 放行。
	if _, err := st.ResolvePluginUIRequest(ctx, "com.example.ops", "ext:com.example.ops:card", "req-ops-esc", "answer", nil); !errors.Is(err, os.ErrPermission) || resolvedAny {
		t.Fatalf("expected MustAskHuman approval blocked, got err=%v resolvedAny=%v", err, resolvedAny)
	}
	// 3. 归属自身会话的自定义 human.request 可回传编辑后命令载荷。
	if _, err := st.ResolvePluginUIRequest(ctx, "com.example.ops", "ext:com.example.ops:card", "req-remote-run", "answer", json.RawMessage(`{"command":"ls -la","timeoutSec":30}`)); err != nil {
		t.Fatalf("expected owner resolve ok, got %v", err)
	}
	select {
	case resp := <-respCh:
		var reply workflow.AskUserReply
		if err := json.Unmarshal(resp.Payload, &reply); err != nil {
			t.Fatalf("unmarshal reply: %v", err)
		}
		if reply.Outcome != workflow.AskOutcomeAnswered || len(reply.Answers) != 1 {
			t.Fatalf("unexpected reply envelope: %s", string(resp.Payload))
		}
		var edited map[string]any
		if err := json.Unmarshal([]byte(reply.Answers[0].CustomText), &edited); err != nil || edited["command"] != "ls -la" {
			t.Fatalf("unexpected edited command payload: %s", string(resp.Payload))
		}
	default:
		t.Fatal("expected response delivered on HumanRespCh")
	}
}

func TestSessionManageApprovalSessionAndDeny(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })
	app := &state.App{RT: rt, Sessions: []session.Summary{{ID: "s"}}}
	var resolved agent.ApprovalDecision
	s := NewSessionManageHost(SessionManageDeps{App: app, ResolveApproval: func(_ string, d agent.ApprovalDecision) { resolved = d }})
	for _, sid := range []string{"", "  ", "missing"} {
		if s.canPluginResolvePendingRequest("p", &state.PendingApproval{Req: agent.ApprovalRequest{SessionID: sid}}) {
			t.Errorf("错误放行 %q", sid)
		}
	}
	app.AgentRuntime.EnqueueApproval(&state.PendingApproval{Req: agent.ApprovalRequest{ID: "protected", SessionID: "s", MustAskHuman: true}})
	if err := s.RespondApproval(context.Background(), "p", "s", "protected", "deny"); err != nil || resolved.Verdict != agent.VerdictDeny {
		t.Fatalf("受保护审批拒绝失败：%v", err)
	}
}

func TestSessionManageAnswerHumanQuestionPayloads(t *testing.T) {
	ctx := context.Background()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })
	app := &state.App{RT: rt}
	s := NewSessionManageHost(SessionManageDeps{App: app})

	// 1. 单题自由文本但非 q1 题号：裸字符串应自动对齐真实 QuestionID，通过 CheckAskReply 校验。
	customIDAsk := workflow.AskUserInput{
		Questions: []workflow.AskQuestion{{ID: "topic", Kind: workflow.AskKindText, Question: "想聊什么？"}},
	}
	ch1 := make(chan workflow.HumanResponse, 1)
	app.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Kind:        statewf.RequestKindQuestion,
		HumanRespCh: ch1,
		AskPayload:  &customIDAsk,
		Req:         agent.ApprovalRequest{ID: "ask-custom-id", SessionID: "s1"},
	})
	if err := s.AnswerHuman(ctx, "com.example.st", "s1", "ask-custom-id", json.RawMessage(`"聊聊架构"`)); err != nil {
		t.Fatalf("AnswerHuman(custom id) failed: %v", err)
	}
	var got1 workflow.AskUserReply
	if err := json.Unmarshal((<-ch1).Payload, &got1); err != nil {
		t.Fatalf("unmarshal reply 1: %v", err)
	}
	if _, _, _, err := workflow.CheckAskReply(customIDAsk, got1); err != nil {
		t.Fatalf("CheckAskReply rejected custom-id scalar answer (%+v): %v", got1, err)
	}

	// 2. 禁自定义输入的单选/多题卡：裸字符串应回落为 replied_in_chat，不被 CheckAskReply 拒绝。
	choiceAsk := workflow.AskUserInput{
		Questions: []workflow.AskQuestion{{
			ID:               "mode",
			Kind:             workflow.AskKindChoice,
			Question:         "选哪一个？",
			AllowCustomInput: false,
			Options:          []workflow.AskOption{{Label: "A"}, {Label: "B"}},
		}},
	}
	ch2 := make(chan workflow.HumanResponse, 1)
	app.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Kind:        statewf.RequestKindQuestion,
		HumanRespCh: ch2,
		AskPayload:  &choiceAsk,
		Req:         agent.ApprovalRequest{ID: "ask-choice", SessionID: "s1"},
	})
	if err := s.AnswerHuman(ctx, "com.example.st", "s1", "ask-choice", json.RawMessage(`"选第二个 B"`)); err != nil {
		t.Fatalf("AnswerHuman(choice) failed: %v", err)
	}
	var got2 workflow.AskUserReply
	if err := json.Unmarshal((<-ch2).Payload, &got2); err != nil {
		t.Fatalf("unmarshal reply 2: %v", err)
	}
	if _, _, _, err := workflow.CheckAskReply(choiceAsk, got2); err != nil {
		t.Fatalf("CheckAskReply rejected choice scalar answer (%+v): %v", got2, err)
	}

	// 3. 空文本回答与空 chatMessage 必须前置拒绝，不提前结算卡片。
	ch3 := make(chan workflow.HumanResponse, 1)
	app.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Kind:        statewf.RequestKindQuestion,
		HumanRespCh: ch3,
		AskPayload:  &customIDAsk,
		Req:         agent.ApprovalRequest{ID: "ask-empty", SessionID: "s1"},
	})
	if err := s.AnswerHuman(ctx, "com.example.st", "s1", "ask-empty", json.RawMessage(`"   "`)); err == nil {
		t.Fatal("AnswerHuman should reject blank scalar answer")
	}
	if err := s.AnswerHuman(ctx, "com.example.st", "s1", "ask-empty", json.RawMessage(`{"outcome":"replied_in_chat","chatMessage":"  "}`)); err == nil {
		t.Fatal("AnswerHuman should reject blank replied_in_chat chatMessage")
	}
	if err := s.AnswerHuman(ctx, "com.example.st", "s1", "ask-empty", json.RawMessage(`{"outcome":"replied_in_chat","chatMessage":"直接回答"}`)); err != nil {
		t.Fatalf("AnswerHuman(replied_in_chat) failed: %v", err)
	}
	var got3 workflow.AskUserReply
	if err := json.Unmarshal((<-ch3).Payload, &got3); err != nil {
		t.Fatalf("unmarshal reply 3: %v", err)
	}
	if _, _, _, err := workflow.CheckAskReply(customIDAsk, got3); err != nil {
		t.Fatalf("CheckAskReply rejected replied_in_chat (%+v): %v", got3, err)
	}
}
