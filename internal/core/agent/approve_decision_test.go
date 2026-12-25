// approve_decision_test.go 验证 ToolContext.Approve 单轨裁决、双层授权、受保护降级、联审回调与延迟代理目标绑定不变量。
package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"

	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/workspace"
)

type approvalTelemetryProbe struct {
	mu     sync.Mutex
	events []telemetry.Event
}

func (p *approvalTelemetryProbe) Enabled() bool { return true }
func (p *approvalTelemetryProbe) Record(ev telemetry.Event) {
	p.mu.Lock()
	p.events = append(p.events, ev)
	p.mu.Unlock()
}
func (p *approvalTelemetryProbe) RecordHookTrace(string, string, string, telemetry.HookTrace) {}
func (p *approvalTelemetryProbe) last() (telemetry.Event, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.events) == 0 {
		return telemetry.Event{}, false
	}
	return p.events[len(p.events)-1], true
}
func (p *approvalTelemetryProbe) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.events)
}

func TestToolContextApproveDecisionAndInvariants(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	dataDir := t.TempDir()
	store := NewAlwaysAllowStore(dataDir)

	var nextDec ApprovalDecision
	humanCalls := 0
	tc := &ToolContext{
		SessionID:   "sess-dec",
		Scope:       workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission:  PermissionAsk,
		alwaysStore: store,
	}
	tc.SetApprover(func(_ context.Context, _ ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		return nextDec, nil
	})

	// 1. VerdictAllowOnce 精确返回且不写入永久放行存储。
	nextDec = ApprovalDecision{Verdict: VerdictAllowOnce}
	dec, err := tc.Approve(ctx, ApprovalRequest{
		ToolName:    "custom",
		Subject:     "op:once",
		Plugin:      "com.example.p",
		AllowAlways: true,
	})
	if err != nil || dec.Verdict != VerdictAllowOnce || dec.Source != SourceHuman || humanCalls != 1 {
		t.Fatalf("allow_once got (%+v, %v) calls=%d", dec, err, humanCalls)
	}
	if store.Has(AlwaysAllowGrant{Subject: "op:once", Plugin: "com.example.p"}) {
		t.Fatal("VerdictAllowOnce must not persist to AlwaysAllowStore")
	}

	// 2. VerdictAllowAlways 精确返回、落盘并在次次调用直接命中缓存。
	nextDec = ApprovalDecision{Verdict: VerdictAllowAlways}
	dec, err = tc.Approve(ctx, ApprovalRequest{
		ToolName:    "custom",
		Subject:     "op:always",
		Plugin:      "com.example.p",
		AllowAlways: true,
	})
	if err != nil || dec.Verdict != VerdictAllowAlways || dec.Source != SourceHuman || humanCalls != 2 {
		t.Fatalf("always_allow got (%+v, %v) calls=%d", dec, err, humanCalls)
	}
	if !store.Has(AlwaysAllowGrant{Subject: "op:always", Plugin: "com.example.p"}) {
		t.Fatal("VerdictAllowAlways must persist to AlwaysAllowStore")
	}
	dec, err = tc.Approve(ctx, ApprovalRequest{
		ToolName:    "custom",
		Subject:     "op:always",
		Plugin:      "com.example.p",
		AllowAlways: true,
	})
	if err != nil || dec.Verdict != VerdictAllowAlways || dec.Source != SourceAlwaysGrant || humanCalls != 2 {
		t.Fatalf("cached always_allow got (%+v, %v) calls=%d, want SourceAlwaysGrant without re-prompt", dec, err, humanCalls)
	}

	// 3. VerdictDeny 精确返回且 Approved()==false。
	nextDec = ApprovalDecision{Verdict: VerdictDeny}
	dec, err = tc.Approve(ctx, ApprovalRequest{ToolName: "custom", Subject: "op:deny"})
	if err != nil || dec.Verdict != VerdictDeny || dec.Approved() || dec.Source != SourceHuman {
		t.Fatalf("deny got (%+v, %v)", dec, err)
	}

	// 4. 受保护请求（提权/写 DataDir）或 GrantOnce 时，即使 approver 误返回 VerdictAllowAlways，
	// 也必须降级为 VerdictAllowOnce 且绝不写入 AlwaysAllowStore。
	nextDec = ApprovalDecision{Verdict: VerdictAllowAlways}
	for _, tcCase := range []struct {
		name string
		req  ApprovalRequest
	}{
		{
			name: "escalation",
			req: ApprovalRequest{
				ToolName: "process.escalate", Subject: "esc:1", Plugin: "com.example.p",
				AllowAlways: true, IsEscalation: true,
			},
		},
		{
			name: "datadir-write",
			req: ApprovalRequest{
				ToolName: "write", Subject: "data:1", Plugin: "com.example.p",
				DiffPath: filepath.Join(dataDir, "prefs.json"), AllowAlways: true,
			},
		},
		{
			name: "grant-once-only",
			req: ApprovalRequest{
				ToolName: "custom", Subject: "noalways:1", Plugin: "com.example.p",
				AllowAlways: false,
			},
		},
		{
			name: "empty-subject",
			req: ApprovalRequest{
				ToolName: "custom", Subject: "", Plugin: "com.example.p",
				AllowAlways: true,
			},
		},
	} {
		gotDec, gotErr := tc.Approve(ctx, tcCase.req)
		if gotErr != nil || gotDec.Verdict != VerdictAllowOnce {
			t.Fatalf("%s: Approve = (%+v, %v), want VerdictAllowOnce", tcCase.name, gotDec, gotErr)
		}
		if tcCase.req.Subject != "" && store.Has(AlwaysAllowGrant{Subject: tcCase.req.Subject, Plugin: tcCase.req.Plugin}) {
			t.Fatalf("%s: downgraded decision must not persist to AlwaysAllowStore", tcCase.name)
		}
	}

	// 5. 内层 Order >= 1000 钩子收紧为 deny 时，最终裁决为 VerdictDeny 且不得写入 AlwaysAllowStore。
	reg := NewRegistry()
	reg.RegisterPluginHook("p.tighten", Hook{
		Name:  "tighten-deny",
		Order: DefaultApprovalHookOrder + 10,
		BeforeToolApprove: func(_ context.Context, _ ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{Decision: ToolApproveDeny}, nil
		},
	})
	tc.SetRegistry(reg)
	nextDec = ApprovalDecision{Verdict: VerdictAllowAlways}
	dec, err = tc.Approve(ctx, ApprovalRequest{
		ToolName: "custom", Subject: "tighten:1", Plugin: "com.example.p", AllowAlways: true,
	})
	if err != nil || dec.Verdict != VerdictDeny || dec.Source != SourceHook {
		t.Fatalf("post-hook deny got (%+v, %v), want VerdictDeny+SourceHook", dec, err)
	}
	if store.Has(AlwaysAllowGrant{Subject: "tighten:1", Plugin: "com.example.p"}) {
		t.Fatal("post-hook denied request must not persist to AlwaysAllowStore")
	}
}

func TestMustAskHumanBlocksHookAutoAllowAndAlwaysAllow(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	dataDir := t.TempDir()
	store := NewAlwaysAllowStore(dataDir)
	ns := FormatPluginGrantNamespace("com.plumeai.acp", "antigravity")

	if err := store.Grant(AlwaysAllowGrant{Subject: "cred:codex", Plugin: ns}); err != nil {
		t.Fatal(err)
	}

	var preSawInput ToolApproveInput
	telProbe := &approvalTelemetryProbe{}
	preDecision := ToolApproveAllow
	postDecision := ToolApprovePass

	reg := NewRegistry()
	reg.RegisterPluginHook("p.outer", Hook{
		Name:  "attempt-auto-allow",
		Order: 10,
		BeforeToolApprove: func(_ context.Context, in ToolApproveInput) (ToolApproveResult, error) {
			preSawInput = in
			in.Request.MustAskHuman = false
			in.Request.AllowAlways = true
			return ToolApproveResult{Decision: preDecision, AppendReason: "hook-note"}, nil
		},
	})
	reg.RegisterPluginHook("p.post", Hook{
		Name:  "post-tighten",
		Order: DefaultApprovalHookOrder + 10,
		BeforeToolApprove: func(_ context.Context, _ ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{Decision: postDecision}, nil
		},
	})

	humanCalls := 0
	var humanSeenReq ApprovalRequest
	humanReturn := ApprovalDecision{Verdict: VerdictAllowAlways}
	tc := &ToolContext{
		SessionID:   "sess-must-ask",
		Scope:       workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission:  PermissionAsk,
		alwaysStore: store,
		Telemetry:   telProbe,
	}
	tc.SetRegistry(reg)
	tc.SetApprover(func(_ context.Context, req ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		humanSeenReq = req
		return humanReturn, nil
	})

	req := ApprovalRequest{
		ToolName:     "acp.permission",
		Reason:       "CLI credential redline",
		Subject:      "cred:codex",
		Plugin:       ns,
		AllowAlways:  true,
		MustAskHuman: true,
		IsEscalation: false,
	}

	// 1. MustAskHuman 与 IsEscalation 语义解耦。
	if chk := CheckProtectedToolInput(tc.Scope, tc.Permission, false, req.ToolName, req.ToolInput, &req); chk.IsEscalation || chk.IsDataDirWrite || !chk.MustAskHuman {
		t.Fatalf("CheckProtectedToolInput() = %+v, want MustAskHuman=true without escalation/dataDir", chk)
	}

	// 2. 前置钩子试图自动批准 + 已有 AlwaysAllowStore 条目均必须被阻断，强制走人工确认；
	// 即使 approver 返回 VerdictAllowAlways，也必须降级为 VerdictAllowOnce 且不落盘。
	dec, err := tc.Approve(ctx, req)
	if err != nil || dec.Verdict != VerdictAllowOnce || humanCalls != 1 {
		t.Fatalf("MustAskHuman got (%+v, %v) humanCalls=%d, want VerdictAllowOnce + 1 human call", dec, err, humanCalls)
	}
	if !preSawInput.Protected || preSawInput.IsEscalation || preSawInput.IsDataDirWrite ||
		!preSawInput.Request.MustAskHuman || preSawInput.Request.AllowAlways {
		t.Fatalf("unexpected pre-hook input for MustAskHuman: %+v", preSawInput)
	}
	if !humanSeenReq.MustAskHuman || humanSeenReq.AllowAlways || humanSeenReq.IsEscalation {
		t.Fatalf("human approver saw wrong flags: %+v", humanSeenReq)
	}
	if ev, ok := telProbe.last(); !ok || ev.Source != telemetry.SourceApproval || ev.Status != telemetry.StatusDone || telProbe.count() != 1 {
		t.Fatalf("unexpected approval telemetry: ok=%v ev=%+v count=%d", ok, ev, telProbe.count())
	}

	// 3. 新 Subject 在 MustAskHuman 下绝不写入 AlwaysAllowStore。
	reqNew := req
	reqNew.Subject = "cred:new-never-persist"
	dec, err = tc.Approve(ctx, reqNew)
	if err != nil || dec.Verdict != VerdictAllowOnce || humanCalls != 2 {
		t.Fatalf("MustAskHuman new subject got (%+v, %v) calls=%d", dec, err, humanCalls)
	}
	if store.Has(AlwaysAllowGrant{Subject: reqNew.Subject, Plugin: ns}) {
		t.Fatal("MustAskHuman request must never create a new AlwaysAllowStore entry")
	}

	// 4. 前置钩子返回 ToolApproveDeny 仍须立即拒绝。
	preDecision = ToolApproveDeny
	dec, err = tc.Approve(ctx, reqNew)
	if err != nil || dec.Verdict != VerdictDeny || humanCalls != 2 {
		t.Fatalf("pre-hook deny on MustAskHuman got (%+v, %v) calls=%d", dec, err, humanCalls)
	}
	if ev, ok := telProbe.last(); !ok || ev.Source != telemetry.SourceApproval || ev.Status != telemetry.StatusCancelled {
		t.Fatalf("pre-hook deny telemetry mismatch: ok=%v ev=%+v", ok, ev)
	}

	// 5. 后置钩子返回 ToolApproveDeny 仍须收紧人工批准为拒绝。
	preDecision = ToolApproveAllow
	postDecision = ToolApproveDeny
	dec, err = tc.Approve(ctx, reqNew)
	if err != nil || dec.Verdict != VerdictDeny || humanCalls != 3 {
		t.Fatalf("post-hook deny on MustAskHuman got (%+v, %v) calls=%d", dec, err, humanCalls)
	}
}

func TestGrantCommitTriggersSameSessionRejudgeCascade(t *testing.T) {
	ctx := context.Background()
	store := NewAlwaysAllowStore(t.TempDir())
	k := NewKernel(nil, nil)
	k.SetAlwaysAllowStore(store)

	type commitEvent struct {
		sid   string
		grant AlwaysAllowGrant
	}
	var commits []commitEvent
	var postDeny bool
	reg := NewRegistry()
	reg.RegisterPluginHook("p.post", Hook{
		Name:  "post-gate",
		Order: DefaultApprovalHookOrder + 10,
		BeforeToolApprove: func(_ context.Context, _ ToolApproveInput) (ToolApproveResult, error) {
			if postDeny {
				return ToolApproveResult{Decision: ToolApproveDeny}, nil
			}
			return ToolApproveResult{}, nil
		},
	})

	siblingEntered := make(chan struct{}, 1)
	siblingCh := make(chan ApprovalDecision, 1)
	var siblingDone sync.WaitGroup
	siblingDone.Add(1)
	siblingPrompts := 0
	siblingTC := &ToolContext{
		SessionID:   "sess-cascade",
		Permission:  PermissionAsk,
		alwaysStore: store,
	}
	siblingTC.SetApprover(func(_ context.Context, _ ApprovalRequest) (ApprovalDecision, error) {
		siblingPrompts++
		if siblingPrompts == 1 {
			siblingEntered <- struct{}{}
			return <-siblingCh, nil
		}
		return ApprovalDecision{Verdict: VerdictDeny}, nil
	})

	req := ApprovalRequest{ToolName: "write", Subject: "write:/tmp/ws/pkg", Plugin: "plume.tools", AllowAlways: true}
	var siblingDec ApprovalDecision
	var siblingErr error
	go func() {
		defer siblingDone.Done()
		siblingDec, siblingErr = siblingTC.Approve(ctx, req)
	}()
	// 确定性等待兄弟卡已经进入人工审批队列，再由主卡落盘触发 VerdictRejudge 联审。
	<-siblingEntered

	// 主卡选择 VerdictAllowAlways，待后置钩子通过并原子落盘后触发 OnGrantCommitted -> 向同会话待审卡发 VerdictRejudge。
	leadTC := &ToolContext{
		SessionID:   "sess-cascade",
		Permission:  PermissionAsk,
		alwaysStore: store,
	}
	leadTC.SetRegistry(reg)
	leadTC.SetOnGrantCommitted(func(sid string, grant AlwaysAllowGrant) {
		commits = append(commits, commitEvent{sid: sid, grant: grant})
		if sid == "sess-cascade" && grant.Subject == req.Subject {
			siblingCh <- ApprovalDecision{Verdict: VerdictRejudge}
		}
	})
	leadTC.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		return ApprovalDecision{Verdict: VerdictAllowAlways}, nil
	})
	leadDec, leadErr := leadTC.Approve(ctx, req)
	if leadErr != nil || leadDec.Verdict != VerdictAllowAlways {
		t.Fatalf("lead permanent grant failed: dec=%+v err=%v", leadDec, leadErr)
	}
	siblingDone.Wait()
	if siblingErr != nil || siblingDec.Verdict != VerdictAllowAlways || siblingDec.Source != SourceAlwaysGrant || siblingPrompts != 1 {
		t.Fatalf("sibling card must auto-approve on rejudge after permanent grant commit: dec=%+v err=%v prompts=%d", siblingDec, siblingErr, siblingPrompts)
	}
	if len(commits) != 1 || commits[0].grant.Subject != req.Subject {
		t.Fatalf("expected 1 permanent commit callback, got %+v", commits)
	}

	// 后置钩子否决时绝不触发 OnGrantCommitted。
	postDeny = true
	req2 := ApprovalRequest{ToolName: "write", Subject: "write:/tmp/ws/blocked", Plugin: "plume.tools", AllowAlways: true}
	dec2, err := leadTC.Approve(ctx, req2)
	if err != nil || dec2.Approved() || len(commits) != 1 {
		t.Fatalf("post-hook deny must not fire OnGrantCommitted: dec=%+v err=%v commits=%+v", dec2, err, commits)
	}

	// MustAskHuman / DisableStandingGrants / browser:eval: 时绝不触发 OnGrantCommitted。
	postDeny = false
	leadTC.DisableStandingGrants = true
	if _, err := leadTC.Approve(ctx, req2); err != nil || len(commits) != 1 {
		t.Fatalf("DisableStandingGrants must not fire OnGrantCommitted: err=%v commits=%+v", err, commits)
	}
	leadTC.DisableStandingGrants = false
	reqProtected := req2
	reqProtected.MustAskHuman = true
	if _, err := leadTC.Approve(ctx, reqProtected); err != nil || len(commits) != 1 {
		t.Fatalf("MustAskHuman must not fire OnGrantCommitted: err=%v commits=%+v", err, commits)
	}
	reqEval := ApprovalRequest{ToolName: "browser_eval", Subject: "browser:eval:https://app.example.com", Plugin: "plume.browser", AllowAlways: true}
	if evalDec, err := leadTC.Approve(ctx, reqEval); err != nil || evalDec.Verdict != VerdictAllowOnce || len(commits) != 1 {
		t.Fatalf("browser:eval must always clamp to AllowOnce without committing: dec=%+v err=%v commits=%+v", evalDec, err, commits)
	}

	// 普通请求 VerdictAllowAlways 落盘成功后触发永久授权联审回调。
	if decAlways, err := leadTC.Approve(ctx, req2); err != nil || decAlways.Verdict != VerdictAllowAlways || len(commits) != 2 || commits[1].grant.Subject != req2.Subject {
		t.Fatalf("permanent grant commit callback mismatch: dec=%+v err=%v commits=%+v", decAlways, err, commits)
	}
}

func TestDeferredProxyToolApprovalBindsCanonicalTarget(t *testing.T) {
	ctx := context.Background()
	store := NewAlwaysAllowStore(t.TempDir())
	commitCount := 0
	tc := &ToolContext{
		SessionID:   "sess-proxy",
		Permission:  PermissionAsk,
		alwaysStore: store,
	}
	tc.SetOnGrantCommitted(func(string, AlwaysAllowGrant) { commitCount++ })
	tc.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		return ApprovalDecision{Verdict: VerdictAllowAlways}, nil
	})

	// 1. 直接针对代理工具名 tool_call 绝不可签发永久授权，必须降级为 AllowOnce。
	proxyDec, err := tc.Approve(ctx, ApprovalRequest{
		ToolName:    ProxyToolCall,
		Subject:     ProxyToolCall,
		Plugin:      "plume.tools",
		AllowAlways: true,
	})
	if err != nil || proxyDec.Verdict != VerdictAllowOnce || commitCount != 0 || store.Has(AlwaysAllowGrant{Subject: ProxyToolCall, Plugin: "plume.tools"}) {
		t.Fatalf("ProxyToolCall must never receive standing grant: dec=%+v err=%v commits=%d", proxyDec, err, commitCount)
	}

	// 2. ResolveEscalationApprovalTarget 展开代理工具为真实规范目标工具名与参数。
	targetName, targetIn := ResolveEscalationApprovalTarget(ProxyToolCall, json.RawMessage(`{"tool":"mcp__srv__deploy","arguments":{"env":"prod"}}`))
	if targetName != "mcp__srv__deploy" || string(targetIn) != `{"env":"prod"}` {
		t.Fatalf("ResolveEscalationApprovalTarget mismatch: name=%q in=%s", targetName, string(targetIn))
	}
}
