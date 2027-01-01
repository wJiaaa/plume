// steward_test.go 脱离完整 *shell.app 验证 Steward 运行时认领/停止、横幅同步、
// capext.StewardOps 受控写操作以及隔离视图审批/问答/计划决议与 request_card 归属的人工边界与防提权红线。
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
	"plume/internal/core/session"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capimpl"
)

func TestStewardBoundariesClaimStopAndRequestResolution(t *testing.T) {
	ctx := context.Background()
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
		resolvedID   string
		resolvedDec  agent.ApprovalDecision
		stoppedSID   string
		deliveredMsg string
		deliveredBy  string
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
	steward := NewSteward(StewardDeps{
		App:             app,
		TurnHost:        &turnhost.Host{},
		DataDir:         dataDir,
		StopSession:     func(sid string) { stoppedSID = sid },
		ResolveApproval: resolveApproval,
		DeliverBackgroundBatchToView: func(v *state.SessionView, text string, meta *session.RecordDeliveryMeta) statewf.BackgroundDeliveryResult {
			deliveredMsg = v.Id + ":" + text
			if meta != nil {
				deliveredBy = meta.FromPlugin
			}
			return statewf.BackgroundDeliveryResult{Accepted: true, TurnID: "turn-s1"}
		},
	})

	// 1. 未绑定 pluginRT 时 Claim 返回错误、Stop 清空横幅态。
	if err := steward.Claim("com.example.st"); err == nil {
		t.Fatal("Claim before AttachRuntime must fail")
	}
	app.SetStewardBanner(state.StewardBannerState{Active: true, PluginID: "com.example.st"})
	steward.Stop()
	if app.AgentRuntime.Steward.Active {
		t.Fatal("Stop without pluginRT must clear Steward banner state")
	}

	// 2. AttachRuntime 接入原子 Steward 探针与 SyncBannerFromRuntime，并发读取解绑无竞态且幂等恢复。
	pluginRT := pluginruntime.New(dataDir, rt.Dispatch)
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })
	detach := steward.AttachRuntime(pluginRT)
	if !rt.Ext.HasStewardActiveFn() || rt.Ext.IsStewardActive() {
		t.Fatal("AttachRuntime must bind atomic steward active probe reflecting inactive state")
	}
	stopProbe := make(chan struct{})
	probeDone := make(chan struct{})
	go func() {
		defer close(probeDone)
		for {
			select {
			case <-stopProbe:
				return
			default:
				_ = rt.Ext.IsStewardActive()
			}
		}
	}()
	steward.SyncBannerFromRuntime()
	// 未注册插件认领必须透传底层错误而非静默吞错。
	if err := steward.Claim("com.example.missing"); err == nil {
		t.Fatal("Claim for unregistered plugin must return error")
	}
	steward.Stop()
	detach()
	detach()
	close(stopProbe)
	<-probeDone
	if rt.Ext.HasStewardActiveFn() {
		t.Fatal("detach must restore previous nil steward active probe")
	}
	if err := steward.Claim("com.example.missing"); err == nil {
		t.Fatal("Claim after detach must fail")
	}

	// 3. PostMessage 原样投递正文（不拼接未核实转话前缀）与 StopSession。
	if _, err := steward.PostMessage(ctx, "com.example.st", "s1", "hello", "relay"); err != nil {
		t.Fatalf("PostMessage failed: %v", err)
	}
	if deliveredMsg != "s1:hello" || deliveredBy != "com.example.st" {
		t.Fatalf("PostMessage delivery mismatch: msg=%q by=%q", deliveredMsg, deliveredBy)
	}
	if err := steward.StopSession(ctx, "com.example.st", "s1"); err != nil || stoppedSID != "s1" {
		t.Fatalf("StopSession failed: stopped=%q err=%v", stoppedSID, err)
	}

	assertStewardApprovalDecisions(t, steward, &resolvedID, &resolvedDec)
	assertStewardHumanReplies(t, steward)
}

func assertStewardApprovalDecisions(t *testing.T, steward *Steward, resolvedID *string, resolvedDec *agent.ApprovalDecision) {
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

func assertStewardHumanReplies(t *testing.T, steward *Steward) {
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
		t.Fatalf("Steward AnswerHuman(plan) should preserve EnableAuto=true, got %+v err=%v", decodedPlan, err)
	}
	if err := steward.AnswerHuman(ctx, "com.example.st", "s1", "ask-1", json.RawMessage(`"yes"`)); err != nil {
		t.Fatalf("AnswerHuman(question) failed: %v", err)
	}
	askResp := <-askCh
	var decodedAsk workflow.AskUserReply
	if err := json.Unmarshal(askResp.Payload, &decodedAsk); err != nil || len(decodedAsk.Answers) != 1 || decodedAsk.Answers[0].CustomText != "yes" {
		t.Fatalf("AnswerHuman(question) payload mismatch: %+v err=%v", decodedAsk, err)
	}

	// 7. ResolvePluginUIRequest 在 Steward 激活时同样允许 plan allowAuto；无调度器或取消 ctx 仍拒绝。
	app.SetStewardBanner(state.StewardBannerState{Active: true, PluginID: "com.example.st"})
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
	noDispatchSteward := NewSteward(StewardDeps{App: &state.App{RT: asyncRT, DataDir: dataDir}})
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

func TestStewardPostMessageValidationRejectionAndViewLifecycle(t *testing.T) {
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

	app := &state.App{
		RT:      rt,
		DataDir: dataDir,
		Views:   map[string]*state.SessionView{},
	}
	app.InsertSessionSummary(activeSess, 0)
	app.InsertSessionSummary(archivedSess, 1)

	acceptDelivery := true
	var gotMeta *session.RecordDeliveryMeta
	var gotView *state.SessionView
	steward := NewSteward(StewardDeps{
		App:     app,
		DataDir: dataDir,
		DeliverBackgroundBatchToView: func(v *state.SessionView, _ string, meta *session.RecordDeliveryMeta) statewf.BackgroundDeliveryResult {
			gotView = v
			gotMeta = meta
			return statewf.BackgroundDeliveryResult{Accepted: acceptDelivery}
		},
	})

	assertPosted := func(raw any, want bool) {
		t.Helper()
		m, ok := raw.(map[string]any)
		if !ok || m["posted"] != want {
			t.Fatalf("unexpected PostMessage result: got=%#v want posted=%v", raw, want)
		}
	}

	// 1. 空白 sid/text、缺失会话、已归档会话均直接拒绝且不创建视图。
	if res, err := steward.PostMessage(ctx, "com.example.st", "   ", "hello", ""); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("blank sid must fail with os.ErrInvalid, got err=%v", err)
	} else {
		assertPosted(res, false)
	}
	if res, err := steward.PostMessage(ctx, "com.example.st", activeSess.ID, "  \t ", ""); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("blank text must fail with os.ErrInvalid, got err=%v", err)
	} else {
		assertPosted(res, false)
	}
	if res, err := steward.PostMessage(ctx, "com.example.st", "missing-sid", "hello", ""); err == nil {
		t.Fatal("missing session must fail")
	} else {
		assertPosted(res, false)
	}
	if res, err := steward.PostMessage(ctx, "com.example.st", archivedSess.ID, "hello", ""); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("archived session must fail with os.ErrPermission, got=%v", err)
	} else {
		assertPosted(res, false)
	}
	if len(app.Views) != 0 {
		t.Fatalf("rejected invalid targets must not create views: %+v", app.Views)
	}

	// 2. 投递被拒且为临时新建视图：置 Disposed、摘除视图并返回 posted=false + 非空错误。
	acceptDelivery = false
	if res, err := steward.PostMessage(ctx, "com.example.st", activeSess.ID, "rejected", "relay"); err == nil {
		t.Fatal("rejected delivery must return error")
	} else {
		assertPosted(res, false)
	}
	if gotView == nil || !gotView.Disposed || app.Views[activeSess.ID] != nil {
		t.Fatalf("rejected transient view must be disposed and detached: view=%+v inMap=%v", gotView, app.Views[activeSess.ID] != nil)
	}

	// 3. 合法投递成功：保留 Kind="steward" 与 FromPlugin 来源标记。
	acceptDelivery = true
	if res, err := steward.PostMessage(ctx, "com.example.st", activeSess.ID, "ok msg", "relay"); err != nil {
		t.Fatalf("valid PostMessage failed: %v", err)
	} else {
		assertPosted(res, true)
	}
	if gotMeta == nil || gotMeta.Kind != "steward" || gotMeta.FromPlugin != "com.example.st" {
		t.Fatalf("steward delivery metadata mismatch: %+v", gotMeta)
	}
	liveView := app.Views[activeSess.ID]
	if liveView == nil || liveView.Disposed {
		t.Fatalf("accepted delivery must keep live view: %+v", liveView)
	}

	// 4. 已有活视图被拒收时保留原视图；已释放视图直接拒绝。
	acceptDelivery = false
	if res, err := steward.PostMessage(ctx, "com.example.st", activeSess.ID, "reject existing", ""); err == nil {
		t.Fatal("rejected delivery on existing view must fail")
	} else {
		assertPosted(res, false)
	}
	if liveView.Disposed || app.Views[activeSess.ID] != liveView {
		t.Fatalf("rejected delivery must not dispose pre-existing view: disposed=%v same=%v", liveView.Disposed, app.Views[activeSess.ID] == liveView)
	}

	liveView.Disposed = true
	acceptDelivery = true
	if res, err := steward.PostMessage(ctx, "com.example.st", activeSess.ID, "on disposed", ""); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("disposed view must be rejected with os.ErrInvalid, got=%v", err)
	} else {
		assertPosted(res, false)
	}

	// 5. 无调度器或关闭运行时必须拒绝 PostMessage。
	asyncRT := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir})
	t.Cleanup(func() { asyncRT.Close(time.Second, nil, nil) })
	asyncRT.ExpectAsyncDispatch()
	noDispatch := NewSteward(StewardDeps{
		App: &state.App{RT: asyncRT, DataDir: dataDir},
		DeliverBackgroundBatchToView: func(*state.SessionView, string, *session.RecordDeliveryMeta) statewf.BackgroundDeliveryResult {
			return statewf.BackgroundDeliveryResult{Accepted: true}
		},
	})
	shortCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancel()
	if res, err := noDispatch.PostMessage(shortCtx, "com.example.st", "s1", "hello", ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("PostMessage without dispatcher want DeadlineExceeded, got=%v", err)
	} else {
		assertPosted(res, false)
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
	steward := NewSteward(StewardDeps{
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
	st := NewSteward(StewardDeps{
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

func TestStewardPostDeliveryReceipt(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })
	app := &state.App{RT: rt}
	var nextRes statewf.BackgroundDeliveryResult
	s := NewSteward(StewardDeps{
		App: app,
		DeliverBackgroundBatchToView: func(*state.SessionView, string, *session.RecordDeliveryMeta) statewf.BackgroundDeliveryResult {
			return nextRes
		},
	})
	post := func(sid string) map[string]any {
		t.Helper()
		res, err := s.PostMessage(context.Background(), "com.example.st", sid, "hello", "")
		m, ok := res.(map[string]any)
		if err != nil || !ok || m["posted"] != true {
			t.Fatalf("投递失败：%v, %v", res, err)
		}
		return m
	}

	// 1. 直接消费显式立即启动回执，即使视图未设 Cancel 也不反猜。
	nextRes = statewf.BackgroundDeliveryResult{Accepted: true, TurnID: "actual"}
	if got := post("s"); got["turnId"] != "actual" || got["queued"] == true || got["queueItemId"] != nil {
		t.Errorf("启动回执错误：%v", got)
	}

	// 2. 直接消费显式入队回执，即使视图队列为空也不漏报，且严禁把旧回合号混入入队回执。
	nextRes = statewf.BackgroundDeliveryResult{Accepted: true, Queued: true, QueueItemID: "new", TurnID: "ignored"}
	if got := post("idle"); got["queued"] != true || got["queueItemId"] != "new" || got["turnId"] != nil {
		t.Errorf("入队回执错误：%v", got)
	}
}

func TestStewardApprovalSessionAndDeny(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })
	app := &state.App{RT: rt, Sessions: []session.Summary{{ID: "s"}}}
	var resolved agent.ApprovalDecision
	s := NewSteward(StewardDeps{App: app, ResolveApproval: func(_ string, d agent.ApprovalDecision) { resolved = d }})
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

func TestStewardAnswerHumanQuestionPayloads(t *testing.T) {
	ctx := context.Background()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })
	app := &state.App{RT: rt}
	s := NewSteward(StewardDeps{App: app})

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
