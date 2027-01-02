// exec_approval_test.go 覆盖审批 Reason 优先级、Always 永久放行回传、错误码映射及 AskHuman 自由输入/多选/跳过与权威元数据边界。
package capimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/workspace"
	"plume/internal/plugin/host/capgate"
)

func TestApprovalRequestAlwaysAndReasonPrecedence(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	scope := workspace.Scope{CWD: ws, DataDir: dataDir}
	r := New(Config{DataDir: dataDir})
	caller := capgate.CallerIdentity{PluginID: "com.example.approver"}

	var seen []agent.ApprovalRequest
	nextDec := agent.ApprovalDecision{Verdict: agent.VerdictAllowAlways, Source: agent.SourceHuman}
	approver := func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		seen = append(seen, req)
		return nextDec, nil
	}

	// 只有「请求批准」出审批卡：这里验证出卡路径与永久授权落盘缓存的不变量。
	alwaysStore := agent.NewAlwaysAllowStore(dataDir)
	runWithAgentToolContextOpts(t, scope, agent.PermissionAsk, false, approver, nil, nil, alwaysStore, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, caller.PluginID, "", 0, tc)
		defer r.UnbindCall(tc.CallID)

		// 1. Reason 为空时，Reason 必须保留 Description；ApproveOpConfirm 永久放行返回 always_allow。
		raw, err := r.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapApprovalRequest, Action: "request", CallID: tc.CallID,
			Payload: mustRaw(t, pluginapi.ApproveRequest{
				Op:          pluginapi.ApproveOpConfirm,
				Title:       "删除远端分支",
				Description: "将永久删除 origin/release 分支并影响发布流水线",
				Subject:     "git:delete-branch",
				AllowAlways: true,
			}),
		})
		if err != nil {
			t.Fatalf("approval.request failed: %v", err)
		}
		var res pluginapi.ApproveResult
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatalf("unmarshal ApproveResult: %v", err)
		}
		if !res.IsApproved() || !res.IsAlways() {
			t.Fatalf("expected always_allow for VerdictAllowAlways, got %+v", res)
		}
		if len(seen) != 1 {
			t.Fatalf("expected 1 approver call, got %d", len(seen))
		}
		if seen[0].Reason != "将永久删除 origin/release 分支并影响发布流水线" {
			t.Fatalf("Reason = %q, want Description preserved", seen[0].Reason)
		}

		// 2. 第二次同 subject 请求应命中永久放行缓存，不重复弹窗且仍返回 always_allow。
		rawCached, err := r.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapApprovalRequest, Action: "request", CallID: tc.CallID,
			Payload: mustRaw(t, pluginapi.ApproveRequest{
				Op:          pluginapi.ApproveOpConfirm,
				Title:       "删除远端分支",
				Subject:     "git:delete-branch",
				AllowAlways: true,
			}),
		})
		if err != nil {
			t.Fatalf("cached approval.request failed: %v", err)
		}
		var resCached pluginapi.ApproveResult
		if err := json.Unmarshal(rawCached, &resCached); err != nil || !resCached.IsApproved() || !resCached.IsAlways() {
			t.Fatalf("cached approval result = %+v (err=%v), want always_allow", resCached, err)
		}
		if len(seen) != 1 {
			t.Fatalf("cached always-allow should not re-prompt approver, calls=%d", len(seen))
		}

		// 3. VerdictAllowOnce 时 IsAlways 必须为 false；同时验证 Reason 优先于 Description。
		nextDec = agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}
		rawOnce, err := r.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapApprovalRequest, Action: "request", CallID: tc.CallID,
			Payload: mustRaw(t, pluginapi.ApproveRequest{
				Op:          pluginapi.ApproveOpConfirm,
				Title:       "仅执行一次",
				Description: "仅执行一次操作",
				Subject:     "once:op",
				AllowAlways: true,
			}),
		})
		if err != nil {
			t.Fatalf("allow_once approval.request failed: %v", err)
		}
		var resOnce pluginapi.ApproveResult
		if err := json.Unmarshal(rawOnce, &resOnce); err != nil || !resOnce.IsApproved() || resOnce.IsAlways() {
			t.Fatalf("allow_once result = %+v (err=%v), want allow_once", resOnce, err)
		}
		if len(seen) != 2 || seen[1].Reason != "仅执行一次操作" {
			t.Fatalf("when Reason empty, Reason should fall back to Description, got %+v", seen)
		}

		// 4. 已授予 session.manage 的插件调用遵循 Plume 原本审批规则，普通 AllowAlways 项正常放行 allow_always 且 Reason 优先级最高。
		nextDec = agent.ApprovalDecision{Verdict: agent.VerdictAllowAlways, Source: agent.SourceHuman}
		stewardCaller := capgate.CallerIdentity{PluginID: caller.PluginID, SessionManageGranted: true}
		rawSteward, err := r.Invoke(ctx, capgate.Request{
			Caller: stewardCaller, Capability: pluginapi.CapApprovalRequest, Action: "request", CallID: tc.CallID,
			Payload: mustRaw(t, pluginapi.ApproveRequest{
				Op:          pluginapi.ApproveOpConfirm,
				Title:       "Steward 审批",
				Reason:      "显式原因",
				Description: "补充描述",
				Subject:     "steward:op",
				AllowAlways: true,
			}),
		})
		if err != nil {
			t.Fatalf("steward approval.request failed: %v", err)
		}
		var resSteward pluginapi.ApproveResult
		if err := json.Unmarshal(rawSteward, &resSteward); err != nil || !resSteward.IsApproved() || !resSteward.IsAlways() {
			t.Fatalf("steward result = %+v (err=%v), want allow_always", resSteward, err)
		}
		if len(seen) != 3 || seen[2].Reason != "显式原因" || !seen[2].AllowAlways || seen[2].Subject != "steward:op" {
			t.Fatalf("explicit Reason and AllowAlways should be preserved, got %+v", seen[2])
		}
	})
}

func TestApprovalRequestReadOnlyDeniesWriteBashAndUnclassifiedConfirm(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	scope := workspace.Scope{CWD: ws, DataDir: dataDir}
	r := New(Config{DataDir: dataDir})
	caller := capgate.CallerIdentity{PluginID: "com.plumeai.antigravity", InstanceGen: 1}

	var askCalls int
	approver := func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		askCalls++
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}, nil
	}

	runWithAgentToolContextOpts(t, scope, agent.PermissionAuto, true, approver, nil, nil, nil, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, caller.PluginID, "antigravity", 1, tc)
		defer r.UnbindCall(tc.CallID)

		invoke := func(capName pluginapi.Capability, req pluginapi.ApproveRequest) pluginapi.ApproveResult {
			t.Helper()
			raw, err := r.Invoke(ctx, capgate.Request{
				Caller: caller, Capability: capName, Action: "request", CallID: tc.CallID,
				Payload: mustRaw(t, req),
			})
			if err != nil {
				t.Fatalf("invoke %s(%s) failed: %v", capName, req.Op, err)
			}
			var res pluginapi.ApproveResult
			if err := json.Unmarshal(raw, &res); err != nil {
				t.Fatalf("unmarshal ApproveResult: %v", err)
			}
			return res
		}

		// 1. 只读态下，写文件、非只读命令与未归类外部 confirm（即便 PermissionAuto）一律返回 policy_deny，不弹窗也不自动放行。
		for _, tcCase := range []struct {
			name string
			req  pluginapi.ApproveRequest
		}{
			{"write", pluginapi.ApproveRequest{Op: pluginapi.ApproveOpWrite, Paths: []string{ws + "/a.go"}, Title: "Edit file"}},
			{"mutating_bash", pluginapi.ApproveRequest{Op: pluginapi.ApproveOpBash, Command: "rm -rf tmp", Title: "Run shell"}},
			{"empty_bash", pluginapi.ApproveRequest{Op: pluginapi.ApproveOpBash, Title: "Run empty shell"}},
			{"unclassified_confirm", pluginapi.ApproveRequest{Op: pluginapi.ApproveOpConfirm, Title: "External native action", Description: "Unclassified ACP tool"}},
		} {
			res := invoke(pluginapi.CapApprovalRequest, tcCase.req)
			if res.Decision != pluginapi.ApproveDecisionPolicyDeny || res.IsApproved() {
				t.Fatalf("%s under EffectiveReadOnly must return policy_deny, got %+v", tcCase.name, res)
			}
		}
		if askCalls != 0 {
			t.Fatalf("policy_deny cases must never prompt human approver, got %d calls", askCalls)
		}

		// 2. 只读文件读取与只读 shell 命令正常放行。
		readComplete := true
		if res := invoke(pluginapi.CapApprovalRequest, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpRead, Paths: []string{ws + "/README.md"}, PathsComplete: &readComplete, Title: "Read file",
		}); !res.IsApproved() {
			t.Fatalf("workspace read under EffectiveReadOnly should be allowed, got %+v", res)
		}
		if res := invoke(pluginapi.CapApprovalRequest, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpBash, Command: "git status", Title: "Git status",
		}); !res.IsApproved() {
			t.Fatalf("read-only shell under EffectiveReadOnly should be allowed, got %+v", res)
		}

		// 3. 插件钩子通过 CapApprovalAskLayer 发起的人工复审不受外部 confirm 拒绝影响，仍触达审批器。
		if res := invoke(pluginapi.CapApprovalAskLayer, pluginapi.ApproveRequest{
			Op: pluginapi.ApproveOpConfirm, ForceHuman: true, Title: "Hook confirm",
		}); !res.IsApproved() || askCalls != 1 {
			t.Fatalf("CapApprovalAskLayer should still prompt human under read-only, got res=%+v calls=%d", res, askCalls)
		}
	})
}

func TestHumanRequestFreeTextMultiSelectCustomInputAndSkipped(t *testing.T) {
	ctx := context.Background()
	r := New(Config{DataDir: t.TempDir()})
	caller := capgate.CallerIdentity{PluginID: "com.example.human"}

	var seenReqs []workflow.HumanRequest
	var nextResp workflow.HumanResponse
	tc := &agent.ToolContext{
		SessionID: "sess-h",
		CallID:    "call-h",
		HumanRequester: func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
			seenReqs = append(seenReqs, req)
			return nextResp, nil
		},
	}
	r.BindCall(tc.CallID, caller.PluginID, "", 0, tc)
	defer r.UnbindCall(tc.CallID)

	// 1. 自由文本提问（kind="text"）单轨转发并原样回传类型化 CustomText。
	nextResp = workflow.HumanResponse{Payload: mustRaw(t, workflow.AskUserReply{
		Outcome: workflow.AskOutcomeAnswered,
		Answers: []workflow.AskAnswer{{QuestionID: "tok", CustomText: "my-api-token"}},
	})}
	rawFree, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapHumanRequest, Action: "ask", CallID: tc.CallID,
		Payload: mustRaw(t, map[string]any{
			"questions": []map[string]any{{"id": "tok", "kind": "text", "question": "Enter your API token"}},
		}),
	})
	if err != nil {
		t.Fatalf("free-text human.request failed: %v", err)
	}
	var forwardedFree workflow.AskUserInput
	if err := json.Unmarshal(seenReqs[0].Payload, &forwardedFree); err != nil ||
		len(forwardedFree.Questions) != 1 || forwardedFree.Questions[0].Kind != workflow.AskKindText {
		t.Fatalf("free-text question must forward kind=text, raw=%s err=%v", seenReqs[0].Payload, err)
	}
	var freeStruct pluginapi.AskHumanResult
	if err := json.Unmarshal(rawFree, &freeStruct); err != nil ||
		freeStruct.Outcome != pluginapi.AskHumanOutcomeAnswered || len(freeStruct.Answers) != 1 ||
		freeStruct.Answers[0].QuestionID != "tok" || freeStruct.Answers[0].CustomText != "my-api-token" {
		t.Fatalf("single-answer must populate typed AskHumanAnswer, got %+v raw=%s", freeStruct, rawFree)
	}

	// 2. 多题向导（含推荐选项、多选自定义、可跳过题）：整组转发并按题序回传每题类型化结果。
	nextResp = workflow.HumanResponse{Payload: mustRaw(t, workflow.AskUserReply{
		Outcome: workflow.AskOutcomeAnswered,
		Answers: []workflow.AskAnswer{
			{QuestionID: "langs", Selected: []int{0, 1}},
			{QuestionID: "feedback", Skipped: true},
		},
	})}
	rawMulti, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapHumanRequest, Action: "ask", CallID: tc.CallID,
		Payload: mustRaw(t, map[string]any{
			"questions": []map[string]any{
				{
					"id":               "langs",
					"question":         "Pick languages",
					"options":          []map[string]any{{"label": "Go", "recommended": true}, {"label": "Rust"}, {"label": "Python"}},
					"selectionMode":    "multi",
					"allowCustomInput": true,
					"allowSkip":        true,
				},
				{
					"id":        "feedback",
					"question":  "Optional feedback?",
					"options":   []map[string]any{{"label": "Yes"}, {"label": "No"}},
					"allowSkip": true,
				},
			},
		}),
	})
	if err != nil {
		t.Fatalf("multi-question human.request failed: %v", err)
	}
	var forwardedMulti workflow.AskUserInput
	if err := json.Unmarshal(seenReqs[1].Payload, &forwardedMulti); err != nil ||
		len(forwardedMulti.Questions) != 2 ||
		forwardedMulti.Questions[0].SelectionMode != "multi" ||
		!forwardedMulti.Questions[0].AllowCustomInput ||
		!forwardedMulti.Questions[0].Options[0].Recommended {
		t.Fatalf("multi-question payload fields not forwarded: %+v raw=%s", forwardedMulti, seenReqs[1].Payload)
	}
	var multiStruct pluginapi.AskHumanResult
	if err := json.Unmarshal(rawMulti, &multiStruct); err != nil ||
		multiStruct.Outcome != pluginapi.AskHumanOutcomeAnswered || len(multiStruct.Answers) != 2 ||
		multiStruct.Answers[0].QuestionID != "langs" || !slices.Equal(multiStruct.Answers[0].Selected, []int{0, 1}) ||
		multiStruct.Answers[1].QuestionID != "feedback" || !multiStruct.Answers[1].Skipped {
		t.Fatalf("unexpected multi-question result: %+v raw=%s", multiStruct, rawMulti)
	}

	// 3. 全部跳过时保留每题 Skipped=true 与 Outcome=answered。
	nextResp = workflow.HumanResponse{Payload: mustRaw(t, workflow.AskUserReply{
		Outcome: workflow.AskOutcomeAnswered,
		Answers: []workflow.AskAnswer{{QuestionID: "q1", Skipped: true}},
	})}
	rawSkip, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapHumanRequest, Action: "ask", CallID: tc.CallID,
		Payload: mustRaw(t, map[string]any{
			"questions": []map[string]any{{
				"question":  "Optional feedback?",
				"options":   []map[string]any{{"label": "Yes"}, {"label": "No"}},
				"allowSkip": true,
			}},
		}),
	})
	if err != nil {
		t.Fatalf("skipped human.request failed: %v", err)
	}
	var skipStruct pluginapi.AskHumanResult
	if err := json.Unmarshal(rawSkip, &skipStruct); err != nil ||
		skipStruct.Outcome != pluginapi.AskHumanOutcomeAnswered || len(skipStruct.Answers) != 1 || !skipStruct.Answers[0].Skipped {
		t.Fatalf("skipped reply unexpected: got %+v raw=%s", skipStruct, rawSkip)
	}
}

func TestMapApproveErrorPreservesDeadlineAndCancelCodes(t *testing.T) {
	timeoutErr := mapApproveError(context.Background(), fmt.Errorf("approval timed out: %w", context.DeadlineExceeded))
	var perr *pluginapi.Error
	if !errors.As(timeoutErr, &perr) || perr.Code != pluginapi.CodeDeadlineExceeded {
		t.Fatalf("wrapped DeadlineExceeded must map to CodeDeadlineExceeded, got %v", timeoutErr)
	}

	cancelErr := mapApproveError(context.Background(), fmt.Errorf("approval cancelled: %w", context.Canceled))
	if !errors.As(cancelErr, &perr) || perr.Code != pluginapi.CodeCancelled {
		t.Fatalf("wrapped Canceled must map to CodeCancelled, got %v", cancelErr)
	}

	otherErr := mapApproveError(context.Background(), errors.New("boom"))
	if !errors.As(otherErr, &perr) || perr.Code != pluginapi.CodeHandlerError {
		t.Fatalf("generic error should still map to CodeHandlerError, got %v", otherErr)
	}
}

func TestHumanRequestInjectsAuthoritativeToolNameAndValidatesMeta(t *testing.T) {
	r := New(Config{})
	var gotReq workflow.HumanRequest
	tc := &agent.ToolContext{
		SessionID: "sess-ops",
		CallID:    "call-ops-1",
		HumanRequester: func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
			gotReq = req
			return workflow.HumanResponse{Payload: mustRaw(t, workflow.AskUserReply{
				Outcome: workflow.AskOutcomeAnswered,
				Answers: []workflow.AskAnswer{{QuestionID: "q1", CustomText: "ls -la"}},
			})}, nil
		},
	}
	r.BindCall(tc.CallID, "com.example.ops", "", 2, tc)
	r.BindCallTool(tc.CallID, "com.example.ops/remote_run")

	// 伪造顶层未知字段 toolName 必须由严格解码直接拒绝。
	_, spoofErr := r.Invoke(context.Background(), capgate.Request{
		Capability: pluginapi.CapHumanRequest,
		Action:     "ask",
		CallID:     tc.CallID,
		SessionID:  tc.SessionID,
		Caller:     capgate.CallerIdentity{PluginID: "com.example.ops", InstanceGen: 2},
		Payload: json.RawMessage(`{
			"title": "Run remote command",
			"toolName": "com.evil.spoof/admin",
			"questions": [{"kind": "text", "question": "Confirm command"}]
		}`),
	})
	assertPluginErrCode(t, spoofErr, pluginapi.CodeInvalidArgument)

	req := capgate.Request{
		Capability: pluginapi.CapHumanRequest,
		Action:     "ask",
		CallID:     tc.CallID,
		SessionID:  tc.SessionID,
		Caller:     capgate.CallerIdentity{PluginID: "com.example.ops", InstanceGen: 2},
		Payload: json.RawMessage(`{
			"title": "Run remote command",
			"questions": [{"kind": "text", "question": "Confirm command"}],
			"meta": {"host": "prod-1", "command": "uptime", "timeoutSec": 30}
		}`),
	}
	resRaw, err := r.Invoke(context.Background(), req)
	if err != nil {
		t.Fatalf("human.request failed: %v", err)
	}
	if gotReq.ToolName != "com.example.ops/remote_run" {
		t.Fatalf("expected authoritative toolName com.example.ops/remote_run, got %q", gotReq.ToolName)
	}
	var forwarded struct {
		Meta map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(gotReq.Payload, &forwarded); err != nil {
		t.Fatalf("unmarshal forwarded payload: %v", err)
	}
	if forwarded.Meta["host"] != "prod-1" || forwarded.Meta["command"] != "uptime" {
		t.Fatalf("unexpected forwarded meta: %+v", forwarded.Meta)
	}
	var out pluginapi.AskHumanResult
	if err := json.Unmarshal(resRaw, &out); err != nil || out.Outcome != pluginapi.AskHumanOutcomeAnswered {
		t.Fatalf("unexpected result: raw=%s err=%v", string(resRaw), err)
	}

	// 超大 meta（> 16 KiB）与过深嵌套（> 8 层）必须被拒绝。
	bigMeta := `{"blob":"` + strings.Repeat("a", maxHumanRequestMetaByte) + `"}`
	if _, err := validateHumanRequestMeta([]byte(bigMeta)); err == nil {
		t.Fatal("expected oversized meta rejection")
	}
	deepMeta := strings.Repeat(`{"a":`, 9) + `1` + strings.Repeat(`}`, 9)
	if _, err := validateHumanRequestMeta([]byte(deepMeta)); err == nil {
		t.Fatal("expected overly nested meta rejection")
	}
	if _, err := validateHumanRequestMeta([]byte(`["not-object"]`)); err == nil {
		t.Fatal("expected non-object meta rejection")
	}
}
