// human_request_and_receipt_test.go 验证一次性审批凭证账本（Mint/Spend/重放/参数漂移/清理）、
// 单轨 human.request（免 30 分钟超时/无人值守拒收/拒旧载荷）、process.exec 等待审批暂停超时以及 AllowAlways/Feedback/Interrupt 映射。
package capimpl

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/plugin/host/capgate"
)

func TestMCPVerifiedOneShotReceiptMintSpendReplayDriftAndCleanup(t *testing.T) {
	fx := newApprovalFixture(t)
	caller := capgate.CallerIdentity{PluginID: "com.plumeai.acp", InstanceGen: 11}
	r := New(Config{DataDir: fx.dataDir})
	r.SetMCPTurnRouteChecker(func(pluginID string, instanceGen uint64, sessionID, turnID string) bool {
		return pluginID == caller.PluginID && instanceGen == caller.InstanceGen && sessionID != "" && turnID != ""
	})

	var seen []agent.ApprovalRequest
	approver := func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		seen = append(seen, req)
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}, nil
	}

	runWithAgentToolContext(t, fx.scope, agent.PermissionAsk, false, approver, nil, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, caller.PluginID, "claude", caller.InstanceGen, tc)
		defer r.UnbindCall(tc.CallID)

		// (a) 签发一次性凭证（支持 JSON 键序规范化）：首次消费命中 auto_allowed，0 次弹窗。
		if _, ok := r.MintApprovalReceipt(tc.TurnID, tc.SessionID, "req-1", "plume_web_search", json.RawMessage(`{"a":1,"b":"go"}`)); !ok {
			t.Fatal("MintApprovalReceipt failed")
		}
		resFirst, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op:            pluginapi.ApproveOpConfirm,
			RequestID:     "req-1",
			MCPVerified:   true,
			MCPConnection: "conn-1",
			ToolName:      "plume_web_search",
			Title:         "MCP 搜索",
			Details:       json.RawMessage(`{"b":"go","a":1}`),
		})
		if err != nil || resFirst.Decision != pluginapi.ApproveDecisionAutoAllowed || len(seen) != 0 {
			t.Fatalf("(a) first spend must auto-allow with 0 prompts: res=%+v seen=%d err=%v", resFirst, len(seen), err)
		}

		// (b) 同轮重放相同请求：凭证已在首次消费时立即烧毁，必须回落审批卡。
		resReplay, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op:            pluginapi.ApproveOpConfirm,
			RequestID:     "req-1",
			MCPVerified:   true,
			MCPConnection: "conn-1",
			ToolName:      "plume_web_search",
			Title:         "MCP 搜索重放",
			Details:       json.RawMessage(`{"a":1,"b":"go"}`),
		})
		if err != nil || resReplay.Decision != pluginapi.ApproveDecisionAllowOnce || len(seen) != 1 {
			t.Fatalf("(b) same-turn replay must NOT bypass approval: res=%+v seen=%d err=%v", resReplay, len(seen), err)
		}

		// (c) 参数漂移（finalArgs 或 canonicalTarget 变化）：必须拒免并回落审批卡。
		if _, ok := r.MintApprovalReceipt(tc.TurnID, tc.SessionID, "req-2", "plume_web_search", json.RawMessage(`{"query":"safe"}`)); !ok {
			t.Fatal("MintApprovalReceipt #2 failed")
		}
		resDriftArgs, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op:            pluginapi.ApproveOpConfirm,
			RequestID:     "req-2",
			MCPVerified:   true,
			MCPConnection: "conn-1",
			ToolName:      "plume_web_search",
			Title:         "MCP 参数漂移",
			Details:       json.RawMessage(`{"query":"drifted"}`),
		})
		if err != nil || resDriftArgs.Decision != pluginapi.ApproveDecisionAllowOnce || len(seen) != 2 {
			t.Fatalf("(c) argument drift must NOT bypass approval: res=%+v seen=%d err=%v", resDriftArgs, len(seen), err)
		}
		resDriftTarget, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op:            pluginapi.ApproveOpConfirm,
			RequestID:     "req-2",
			MCPVerified:   true,
			MCPConnection: "conn-1",
			ToolName:      "plume_other_tool",
			Title:         "MCP 目标漂移",
			Details:       json.RawMessage(`{"query":"safe"}`),
		})
		if err != nil || resDriftTarget.Decision != pluginapi.ApproveDecisionAllowOnce || len(seen) != 3 {
			t.Fatalf("(c) target drift must NOT bypass approval: res=%+v seen=%d err=%v", resDriftTarget, len(seen), err)
		}

		// (d) 流式先审后跑与防复活：空参 tool_use_start 预审单次核销后，晚到 tool_start 绝不得重新签发第二张凭证。
		if _, ok := r.MintApprovalReceipt(tc.TurnID, tc.SessionID, "req-stream", "plume_web_search", nil); !ok {
			t.Fatal("MintApprovalReceipt empty tool_use_start failed")
		}
		resPreStart, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op:            pluginapi.ApproveOpConfirm,
			RequestID:     "req-stream",
			MCPVerified:   true,
			MCPConnection: "conn-1",
			ToolName:      "plume_web_search",
			Title:         "MCP 流式先审后跑",
			Details:       json.RawMessage(`{"query":"streaming"}`),
		})
		if err != nil || resPreStart.Decision != pluginapi.ApproveDecisionAutoAllowed || len(seen) != 3 {
			t.Fatalf("(d) pre-tool_start valid JSON details must auto-allow once: res=%+v seen=%d err=%v", resPreStart, len(seen), err)
		}
		if _, ok := r.MintApprovalReceipt(tc.TurnID, tc.SessionID, "req-stream", "plume_web_search", json.RawMessage(`{"query":"streaming"}`)); ok {
			t.Fatal("(d) late tool_start after spend must NOT resurrect spent callID receipt")
		}
		if r.SpendApprovalReceipt(tc.SessionID, "req-stream", "plume_web_search", json.RawMessage(`{"query":"streaming"}`)) {
			t.Fatal("(d) spent callID must never spend twice after late tool_start")
		}

		// (e) 回合解绑（UnbindCall）与会话结束（PurgeSessionApprovalReceipts）必须自动清理全部未消费凭证与已消费墓碑。
		r.MintApprovalReceipt("turn-cleanup-a", "sess-a", "call-a", "tool_a", json.RawMessage(`{"k":1}`))
		r.BindCall("turn-cleanup-a", caller.PluginID, "claude", caller.InstanceGen, tc)
		r.UnbindCall("turn-cleanup-a")
		if r.SpendApprovalReceipt("sess-a", "call-a", "tool_a", json.RawMessage(`{"k":1}`)) {
			t.Fatal("(e) UnbindCall must purge unused turn receipts")
		}

		r.MintApprovalReceipt("turn-cleanup-b", "sess-b", "call-b", "tool_b", json.RawMessage(`{"k":2}`))
		if n := r.PurgeSessionApprovalReceipts("sess-b"); n != 1 {
			t.Fatalf("(e) PurgeSessionApprovalReceipts removed %d, want 1", n)
		}
		if r.SpendApprovalReceipt("sess-b", "call-b", "tool_b", json.RawMessage(`{"k":2}`)) {
			t.Fatal("(e) PurgeSessionApprovalReceipts must purge unused session receipts")
		}
	})
}

func TestHumanRequestSingleTrackRejectsLegacyAndUnattended(t *testing.T) {
	r := New(Config{DataDir: t.TempDir()})
	caller := capgate.CallerIdentity{PluginID: "com.example.ask", InstanceGen: 3}

	// 1. 无人值守（AttendanceUnattended）兜底拒收，绝不调用 HumanRequester。
	unattCalls := 0
	tcUnatt := &agent.ToolContext{
		SessionID:  "sess-unatt",
		CallID:     "call-unatt",
		Attendance: approval.AttendanceUnattended,
		HumanRequester: func(_ context.Context, _ workflow.HumanRequest) (workflow.HumanResponse, error) {
			unattCalls++
			return workflow.HumanResponse{}, nil
		},
	}
	r.BindCall(tcUnatt.CallID, caller.PluginID, "", caller.InstanceGen, tcUnatt)
	defer r.UnbindCall(tcUnatt.CallID)

	_, err := r.Invoke(context.Background(), capgate.Request{
		Caller: caller, Capability: pluginapi.CapHumanRequest, Action: "ask", CallID: tcUnatt.CallID,
		Payload: mustRaw(t, map[string]any{
			"questions": []map[string]any{{"kind": "text", "question": "Need input?"}},
		}),
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied)
	if unattCalls != 0 {
		t.Fatalf("unattended human.request must never reach HumanRequester, got %d calls", unattCalls)
	}

	// 2. 交互会话：验证不注入 30 分钟 deadline、拒绝旧顶层字段、完整支持 choice/text/number 与 replied_in_chat。
	var sawDeadline bool
	var nextResp workflow.HumanResponse
	tcInt := &agent.ToolContext{
		SessionID:  "sess-int",
		CallID:     "call-int",
		Attendance: approval.AttendanceInteractive,
		HumanRequester: func(ctx context.Context, _ workflow.HumanRequest) (workflow.HumanResponse, error) {
			_, sawDeadline = ctx.Deadline()
			return nextResp, nil
		},
	}
	r.BindCall(tcInt.CallID, caller.PluginID, "", caller.InstanceGen, tcInt)
	defer r.UnbindCall(tcInt.CallID)

	// 旧顶层 question/options 返回 CodeInvalidArgument。
	for _, legacy := range []map[string]any{
		{"question": "old single question"},
		{"options": []string{"A", "B"}},
	} {
		_, lErr := r.Invoke(context.Background(), capgate.Request{
			Caller: caller, Capability: pluginapi.CapHumanRequest, Action: "ask", CallID: tcInt.CallID,
			Payload: mustRaw(t, legacy),
		})
		assertPluginErrCode(t, lErr, pluginapi.CodeInvalidArgument)
	}

	numAns := 42.5
	nextResp = workflow.HumanResponse{Payload: mustRaw(t, workflow.AskUserReply{
		Outcome: workflow.AskOutcomeRepliedInChat,
		Answers: []workflow.AskAnswer{
			{QuestionID: "q1", Selected: []int{1}, Notes: "prefer option 2"},
			{QuestionID: "q2", Number: &numAns},
		},
		ChatMessage: "actually let us use option 2 with 42.5s",
	})}
	minV, maxV, stepV := 1.0, 100.0, 0.5
	rawRes, err := r.Invoke(context.Background(), capgate.Request{
		Caller: caller, Capability: pluginapi.CapHumanRequest, Action: "ask", CallID: tcInt.CallID,
		Payload: mustRaw(t, pluginapi.AskHumanRequest{
			Questions: []pluginapi.AskHumanQuestion{
				{
					ID: "q1", Header: "Strategy", Question: "Pick strategy", Kind: pluginapi.AskHumanKindChoice,
					Options: []pluginapi.AskHumanOption{{Label: "Fast"}, {Label: "Safe", Recommended: true}},
				},
				{
					ID: "q2", Header: "Timeout", Question: "Timeout seconds", Kind: pluginapi.AskHumanKindNumber,
					Min: &minV, Max: &maxV, Step: &stepV, Unit: "s",
				},
			},
		}),
	})
	if err != nil {
		t.Fatalf("interactive human.request failed: %v", err)
	}
	if sawDeadline {
		t.Fatal("human.request must NOT inject a local 30m deadline onto caller ctx without deadline")
	}
	var out pluginapi.AskHumanResult
	if err := json.Unmarshal(rawRes, &out); err != nil {
		t.Fatalf("unmarshal AskHumanResult: %v", err)
	}
	if out.Outcome != pluginapi.AskHumanOutcomeRepliedInChat ||
		out.ChatMessage != "actually let us use option 2 with 42.5s" ||
		len(out.Answers) != 2 || out.Answers[1].Number == nil || *out.Answers[1].Number != 42.5 {
		t.Fatalf("unexpected AskHumanResult: %+v", out)
	}
}

func TestProcessExecPausesCommandTimeoutDuringApproval(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	scope := workspace.Scope{CWD: ws, DataDir: dataDir}
	r := New(Config{DataDir: dataDir})
	caller := capgate.CallerIdentity{PluginID: "com.example.execpause", InstanceGen: 1}

	approver := func(ctx context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		timer := time.NewTimer(140 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}, nil
		case <-ctx.Done():
			return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, ctx.Err()
		}
	}

	// 命令超时仅 80ms，但人工审批耗时 140ms；审批阶段不得扣减命令执行超时预算。
	runWithAgentToolContext(t, scope, agent.PermissionAsk, false, approver, nil, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
		defer r.UnbindCall(tc.CallID)

		raw, err := r.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapProcessEscalate, Action: "escalate", CallID: tc.CallID, SessionID: tc.SessionID,
			Payload: mustRaw(t, execRequest{Command: "echo pause-ok", TimeoutMs: 80}),
		})
		if err != nil {
			t.Fatalf("process.escalate failed after approval wait: %v", err)
		}
		var out execResult
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal execResult: %v", err)
		}
		if out.TimedOut || out.ExitCode != 0 || !strings.Contains(out.Stdout, "pause-ok") {
			t.Fatalf("command timeout must start after approval completes, got %+v", out)
		}
	})
}

func TestApprovalRequestDenyInterruptAndAlwaysAllow(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	scope := workspace.Scope{CWD: ws, DataDir: dataDir}
	r := New(Config{DataDir: dataDir})
	caller := capgate.CallerIdentity{PluginID: "com.example.decisions", InstanceGen: 2}
	alwaysStore := agent.NewAlwaysAllowStore(dataDir)

	var nextDec agent.ApprovalDecision
	approver := func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		return nextDec, nil
	}

	runWithAgentToolContextOpts(t, scope, agent.PermissionAsk, false, approver, nil, nil, alwaysStore, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
		defer r.UnbindCall(tc.CallID)

		// 1. AllowAlways -> ApproveDecisionAlwaysAllow
		nextDec = agent.ApprovalDecision{Verdict: agent.VerdictAllowAlways, Source: agent.SourceHuman}
		resAlways, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpConfirm, Title: "Allow permanent", Subject: "demo:perm", AllowAlways: true,
		})
		if err != nil || resAlways.Decision != pluginapi.ApproveDecisionAlwaysAllow || !resAlways.IsApproved() || !resAlways.IsAlways() {
			t.Fatalf("expected always_allow, got %+v err=%v", resAlways, err)
		}

		// 2. browser:eval:<origin> 即使携带 AllowAlways=true 也强制降级为 allow_once，绝不落盘永久白名单。
		nextDec = agent.ApprovalDecision{Verdict: agent.VerdictAllowAlways, Source: agent.SourceHuman}
		resEval, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpConfirm, Title: "Run eval", Subject: "browser:eval:https://example.com", AllowAlways: true,
		})
		if err != nil || resEval.Decision != pluginapi.ApproveDecisionAllowOnce || resEval.IsAlways() {
			t.Fatalf("browser:eval must clamp to allow_once, got %+v err=%v", resEval, err)
		}

		// 3. DenyWithFeedback -> Denied + Feedback + Interrupt=false
		nextDec = agent.ApprovalDecision{Verdict: agent.VerdictDeny, Feedback: "use dry-run flag", Source: agent.SourceHuman}
		resFB, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpConfirm, Title: "Deploy",
		})
		if err != nil || resFB.Decision != pluginapi.ApproveDecisionDenied || resFB.Feedback != "use dry-run flag" || resFB.Interrupt {
			t.Fatalf("deny-with-feedback must set Feedback and Interrupt=false, got %+v err=%v", resFB, err)
		}

		// 4. Pure Deny -> Denied + Interrupt=true
		nextDec = agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}
		resPure, err := invokeApproval(t, ctx, r, caller, tc.SessionID, tc.CallID, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpConfirm, Title: "Drop DB",
		})
		if err != nil || resPure.Decision != pluginapi.ApproveDecisionDenied || resPure.Feedback != "" || !resPure.Interrupt {
			t.Fatalf("pure human deny must set Interrupt=true, got %+v err=%v", resPure, err)
		}
	})
}
