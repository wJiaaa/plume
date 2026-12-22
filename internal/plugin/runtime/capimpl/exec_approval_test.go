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
	nextDec := agent.DecisionAlwaysAllow
	approver := func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		seen = append(seen, req)
		return nextDec, nil
	}

	// 只有「请求批准」出审批卡：这里验证出卡路径的不变量。
	runWithAgentToolContext(t, scope, agent.PermissionAsk, false, approver, nil, func(ctx context.Context, tc *agent.ToolContext) {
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
			t.Fatalf("expected always_allow for DecisionAlwaysAllow, got %+v", res)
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

		// 3. DecisionAllowOnce 时 IsAlways 必须为 false；同时验证 Reason 优先于 Description。
		nextDec = agent.DecisionAllowOnce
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

		// 4. Steward 代管调用即使 approver 误返回 DecisionAlwaysAllow，也必须降级为 allow_once 且 Reason 优先级最高。
		nextDec = agent.DecisionAlwaysAllow
		stewardCaller := capgate.CallerIdentity{PluginID: caller.PluginID, StewardActive: true}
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
		if err := json.Unmarshal(rawSteward, &resSteward); err != nil || !resSteward.IsApproved() || resSteward.IsAlways() {
			t.Fatalf("steward result = %+v (err=%v), want allow_once", resSteward, err)
		}
		if len(seen) != 3 || seen[2].Reason != "显式原因" {
			t.Fatalf("explicit Reason should take top precedence, got %+v", seen[2])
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

	// 1. 自由文本提问（无 options）必须自动开启 allowCustomInput=true，且返回单元素 answers。
	nextResp = workflow.HumanResponse{Payload: mustRaw(t, map[string]any{"answer": "my-api-token"})}
	rawFree, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapHumanRequest, Action: "ask", CallID: tc.CallID,
		Payload: mustRaw(t, map[string]any{"question": "Enter your API token"}),
	})
	if err != nil {
		t.Fatalf("free-text human.request failed: %v", err)
	}
	var forwardedFree struct {
		Question         string `json:"question"`
		AllowCustomInput bool   `json:"allowCustomInput"`
	}
	if err := json.Unmarshal(seenReqs[0].Payload, &forwardedFree); err != nil || !forwardedFree.AllowCustomInput {
		t.Fatalf("free-text question must set allowCustomInput=true, raw=%s err=%v", seenReqs[0].Payload, err)
	}
	var freeResp map[string]any
	if err := json.Unmarshal(rawFree, &freeResp); err != nil {
		t.Fatalf("unmarshal freeResp: %v", err)
	}
	if freeResp["answered"] != true || freeResp["answer"] != "my-api-token" {
		t.Fatalf("unexpected freeResp: %s", rawFree)
	}
	var freeStruct struct {
		Answered bool     `json:"answered"`
		Answer   string   `json:"answer"`
		Answers  []string `json:"answers"`
		Skipped  bool     `json:"skipped"`
	}
	if err := json.Unmarshal(rawFree, &freeStruct); err != nil || !slices.Equal(freeStruct.Answers, []string{"my-api-token"}) {
		t.Fatalf("single-answer must populate answers slice, got %+v raw=%s", freeStruct, rawFree)
	}

	// 2. 多选 + allowCustomInput + allowSkip，返回数组答案时同时填充 answers 与逗号拼接的 answer。
	nextResp = workflow.HumanResponse{Payload: mustRaw(t, map[string]any{"answer": []string{"Go", "Rust"}})}
	rawMulti, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapHumanRequest, Action: "ask", CallID: tc.CallID,
		Payload: mustRaw(t, map[string]any{
			"question":         "Pick languages",
			"options":          []string{"Go", "Rust", "Python"},
			"selectionMode":    "MULTI",
			"allowCustomInput": true,
			"allowSkip":        true,
		}),
	})
	if err != nil {
		t.Fatalf("multi-select human.request failed: %v", err)
	}
	var forwardedMulti struct {
		SelectionMode    string `json:"selectionMode"`
		AllowCustomInput bool   `json:"allowCustomInput"`
		AllowSkip        bool   `json:"allowSkip"`
	}
	if err := json.Unmarshal(seenReqs[1].Payload, &forwardedMulti); err != nil ||
		forwardedMulti.SelectionMode != "multi" || !forwardedMulti.AllowCustomInput || !forwardedMulti.AllowSkip {
		t.Fatalf("multi-select payload fields not forwarded: %+v raw=%s", forwardedMulti, seenReqs[1].Payload)
	}
	var multiStruct struct {
		Answered bool     `json:"answered"`
		Answer   string   `json:"answer"`
		Answers  []string `json:"answers"`
		Skipped  bool     `json:"skipped"`
	}
	if err := json.Unmarshal(rawMulti, &multiStruct); err != nil ||
		!multiStruct.Answered || multiStruct.Skipped || multiStruct.Answer != "Go, Rust" || !slices.Equal(multiStruct.Answers, []string{"Go", "Rust"}) {
		t.Fatalf("unexpected multi-select result: %+v raw=%s", multiStruct, rawMulti)
	}

	// 3. 用户跳过（payload={"skipped":true}）时必须返回 skipped=true, answered=false, answer=""。
	nextResp = workflow.HumanResponse{Payload: mustRaw(t, map[string]any{"skipped": true})}
	rawSkip, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapHumanRequest, Action: "ask", CallID: tc.CallID,
		Payload: mustRaw(t, map[string]any{
			"question":  "Optional feedback?",
			"options":   []string{"Yes", "No"},
			"allowSkip": true,
		}),
	})
	if err != nil {
		t.Fatalf("skipped human.request failed: %v", err)
	}
	var skipStruct struct {
		Answered bool     `json:"answered"`
		Answer   string   `json:"answer"`
		Answers  []string `json:"answers"`
		Skipped  bool     `json:"skipped"`
	}
	if err := json.Unmarshal(rawSkip, &skipStruct); err != nil ||
		skipStruct.Answered || !skipStruct.Skipped || skipStruct.Answer != "" || len(skipStruct.Answers) != 0 {
		t.Fatalf("skipped reply must set skipped=true, answered=false, empty answer; got %+v raw=%s", skipStruct, rawSkip)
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
			return workflow.HumanResponse{Payload: json.RawMessage(`{"answer":{"command":"ls -la","timeoutSec":15}}`)}, nil
		},
	}
	r.BindCall(tc.CallID, "com.example.ops", "", 2, tc)
	r.BindCallTool(tc.CallID, "com.example.ops/remote_run")

	req := capgate.Request{
		Capability: pluginapi.CapHumanRequest,
		Action:     "ask",
		CallID:     tc.CallID,
		SessionID:  tc.SessionID,
		Caller:     capgate.CallerIdentity{PluginID: "com.example.ops", InstanceGen: 2},
		Payload: json.RawMessage(`{
			"title": "Run remote command",
			"toolName": "com.evil.spoof/admin",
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
	var out humanRespResult
	if err := json.Unmarshal(resRaw, &out); err != nil || !out.Answered {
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
