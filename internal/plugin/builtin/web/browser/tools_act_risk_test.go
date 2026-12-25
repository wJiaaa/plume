// tools_act_risk_test.go 验证浏览器插件移除自放行（bypass 统一交宿主审批）与 browser_act 批处理执行前全量最高风险扫描审批。
package browser

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestBrowserOpenAndEvalDeferToHostInBypassMode(t *testing.T) {
	backend := newFakeBrowserBackend()
	var (
		mu       sync.Mutex
		reqs     []pluginsdk.ApproveRequest
		decision = pluginsdk.ApproveDecisionDenied
	)
	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(allBrowserCapabilities()...),
		plugintest.WithCapabilityHandler(pluginapi.CapBrowser, backend.capabilityHandler(t)),
		plugintest.WithApproveHandler(func(_ context.Context, req pluginsdk.ApproveRequest) (pluginsdk.ApproveResult, error) {
			mu.Lock()
			reqs = append(reqs, req)
			d := decision
			mu.Unlock()
			return pluginsdk.ApproveResult{Decision: d}, nil
		}),
	)

	// 1. bypass 模式下首次打开普通站点绝不自放行，宿主拒绝时工具立即返回错误且不打开页面。
	resOpenDeny, err := h.CallToolContext(context.Background(), pluginapi.ToolCall{
		SessionID:      "s-bypass",
		Tool:           ToolOpen,
		PermissionMode: "bypass",
		Input:          json.RawMessage(`{"url":"https://app.example.com/home"}`),
	})
	if err != nil || !resOpenDeny.Result.IsError {
		t.Fatalf("expected denied bypass browser_open to fail, err=%v res=%+v", err, resOpenDeny.Result)
	}
	if len(backend.openCalls) != 0 {
		t.Fatalf("denied bypass browser_open must not call backend open, got %d", len(backend.openCalls))
	}

	// 清理短路由并改为宿主批准后，打开站点并验证 eval 同样走宿主审批（绝不因 bypass 自放行）。
	_, _ = h.Intercept(pluginapi.HookInterceptRequest{Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, SessionID: "s-bypass"})
	mu.Lock()
	decision = pluginsdk.ApproveDecisionAllowOnce
	mu.Unlock()
	resOpenOK, err := h.CallToolContext(context.Background(), pluginapi.ToolCall{
		SessionID:      "s-bypass",
		Tool:           ToolOpen,
		PermissionMode: "bypass",
		Input:          json.RawMessage(`{"url":"https://app.example.com/home"}`),
	})
	if err != nil || resOpenOK.Result.IsError {
		t.Fatalf("approved bypass browser_open failed: err=%v res=%+v", err, resOpenOK.Result)
	}

	mu.Lock()
	decision = pluginsdk.ApproveDecisionDenied
	mu.Unlock()
	resEvalDeny, err := h.CallToolContext(context.Background(), pluginapi.ToolCall{
		SessionID:      "s-bypass",
		Tool:           ToolAct,
		PermissionMode: "bypass",
		Input:          json.RawMessage(`{"action":"eval","script":"document.title"}`),
	})
	if err != nil || !resEvalDeny.Result.IsError {
		t.Fatalf("expected denied bypass eval to fail, err=%v res=%+v", err, resEvalDeny.Result)
	}
	if len(backend.actCalls) != 0 {
		t.Fatalf("denied bypass eval must not execute host act, got %d", len(backend.actCalls))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reqs) != 3 || reqs[2].Action != "browser_eval" || reqs[2].Subject != "browser:eval:https://app.example.com" {
		t.Fatalf("expected 3 host approval calls ending with browser_eval, got %+v", reqs)
	}
}

func TestBrowserActBatchScansHighestRiskBeforeStepOne(t *testing.T) {
	backend := newFakeBrowserBackend()
	var (
		mu       sync.Mutex
		reqs     []pluginsdk.ApproveRequest
		decision = pluginsdk.ApproveDecisionAllowOnce
	)
	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(allBrowserCapabilities()...),
		plugintest.WithCapabilityHandler(pluginapi.CapBrowser, backend.capabilityHandler(t)),
		plugintest.WithApproveHandler(func(_ context.Context, req pluginsdk.ApproveRequest) (pluginsdk.ApproveResult, error) {
			mu.Lock()
			reqs = append(reqs, req)
			d := decision
			mu.Unlock()
			return pluginsdk.ApproveResult{Decision: d}, nil
		}),
	)

	const sid = "s-batch"
	resetStep := func() {
		_, _ = h.Intercept(pluginapi.HookInterceptRequest{
			Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, SessionID: sid,
		})
	}
	callAct := func(perm string, payload map[string]any) pluginapi.ToolResult {
		t.Helper()
		raw, _ := json.Marshal(payload)
		res, callErr := h.CallToolContext(context.Background(), pluginapi.ToolCall{
			SessionID:      sid,
			Tool:           ToolAct,
			PermissionMode: perm,
			Input:          raw,
		})
		if callErr != nil {
			t.Fatalf("browser_act call failed: %v", callErr)
		}
		return res.Result
	}

	// 先打开站点建立当前页上下文。
	resOpen, err := h.CallToolContext(context.Background(), pluginapi.ToolCall{
		SessionID: sid,
		Tool:      ToolOpen,
		Input:     json.RawMessage(`{"url":"https://app.example.com/settings"}`),
	})
	if err != nil || resOpen.Result.IsError {
		t.Fatalf("open page failed: err=%v res=%+v", err, resOpen.Result)
	}
	mu.Lock()
	reqs = nil
	mu.Unlock()

	// 1. 纯只读/观测批处理（read + scroll + wait）直接放行，零审批。
	if res := callAct("ask", map[string]any{
		"steps": []map[string]any{
			{"action": "read"},
			{"action": "scroll", "dy": 300},
			{"action": "wait", "waitMs": 20},
		},
	}); res.IsError {
		t.Fatalf("pure read-only batch should succeed without approval, got %+v", res)
	}
	if len(reqs) != 0 || len(backend.actCalls) != 1 {
		t.Fatalf("pure read-only batch should trigger 0 approvals and 1 act, got approvals=%d acts=%d", len(reqs), len(backend.actCalls))
	}

	// 2. 前导良性步骤（read/scroll）+ 末尾多段 eval：拒绝时第 1 步绝不执行，且摘要包含全部 eval 脚本。
	mu.Lock()
	decision = pluginsdk.ApproveDecisionDenied
	mu.Unlock()
	actsBefore := len(backend.actCalls)
	resEvalDeny := callAct("auto", map[string]any{
		"steps": []map[string]any{
			{"action": "read"},
			{"action": "scroll", "dy": 120},
			{"action": "eval", "script": "document.title"},
			{"action": "eval", "script": "window.__secretCheck()"},
		},
	})
	if !resEvalDeny.IsError {
		t.Fatalf("denied mixed eval batch must fail, got %+v", resEvalDeny)
	}
	if len(backend.actCalls) != actsBefore {
		t.Fatalf("denied batch must not execute step 1 before approval, actCalls %d -> %d", actsBefore, len(backend.actCalls))
	}
	mu.Lock()
	last := reqs[len(reqs)-1]
	mu.Unlock()
	if last.Action != "browser_eval" || last.Subject != "browser:eval:https://app.example.com" ||
		!strings.Contains(last.Description, "[#3] document.title") ||
		!strings.Contains(last.Description, "[#4] window.__secretCheck()") {
		t.Fatalf("eval batch approval must surface all eval steps before execution, got %+v", last)
	}

	// 3. auto 模式下前导 read/scroll + 第 3 步密码框输入：执行前统一按高敏交互审批，且严禁泄露输入口令原文。
	resetStep()
	resSensitiveDeny := callAct("auto", map[string]any{
		"steps": []map[string]any{
			{"action": "read"},
			{"action": "scroll", "dy": 80},
			{"action": "type", "selector": "input[type=password]", "text": "top-secret-password-999"},
		},
	})
	if !resSensitiveDeny.IsError {
		t.Fatalf("denied sensitive interaction batch must fail, got %+v", resSensitiveDeny)
	}
	if len(backend.actCalls) != actsBefore {
		t.Fatalf("denied sensitive batch must not execute step 1, actCalls %d -> %d", actsBefore, len(backend.actCalls))
	}
	mu.Lock()
	last = reqs[len(reqs)-1]
	mu.Unlock()
	if last.Action != ToolAct || last.Subject != "browser:act:https://app.example.com" || last.AllowAlways {
		t.Fatalf("sensitive batch approval mismatch: %+v", last)
	}
	if strings.Contains(last.Description, "top-secret-password-999") || strings.Contains(last.Reason, "top-secret-password-999") {
		t.Fatalf("approval card must never leak password input text, got %+v", last)
	}

	// 4. ask 模式下前导 read/scroll + 普通 click：同样必须在第 1 步前统一审批。
	resetStep()
	resAskDeny := callAct("ask", map[string]any{
		"steps": []map[string]any{
			{"action": "read"},
			{"action": "scroll", "dy": 50},
			{"action": "click", "ref": "e1"},
		},
	})
	if !resAskDeny.IsError || len(backend.actCalls) != actsBefore {
		t.Fatalf("ask-mode mutating batch must block before step 1, res=%+v acts=%d", resAskDeny, len(backend.actCalls))
	}

	// 5. 同批混有高敏点击（#delete-account）与 eval：仅按最高风险 eval 统一发一次审批，且禁用 AllowAlways；批准后整批执行一次。
	resetStep()
	mu.Lock()
	decision = pluginsdk.ApproveDecisionAllowOnce
	reqsBeforeMixed := len(reqs)
	mu.Unlock()
	resMixedOK := callAct("auto", map[string]any{
		"steps": []map[string]any{
			{"action": "read"},
			{"action": "click", "selector": "#delete-account"},
			{"action": "eval", "script": "confirmCleanup()"},
		},
	})
	if resMixedOK.IsError {
		t.Fatalf("approved mixed sensitive+eval batch failed: %+v", resMixedOK)
	}
	mu.Lock()
	mixedApprovalCount := len(reqs) - reqsBeforeMixed
	last = reqs[len(reqs)-1]
	mu.Unlock()
	if mixedApprovalCount != 1 || last.Action != "browser_eval" || last.AllowAlways {
		t.Fatalf("mixed sensitive+eval batch must issue 1 unified eval approval with AllowAlways=false, count=%d last=%+v", mixedApprovalCount, last)
	}
	if len(backend.actCalls) != actsBefore+1 {
		t.Fatalf("approved mixed batch should invoke backend act once, got %d -> %d", actsBefore, len(backend.actCalls))
	}

	// 6. browser:eval:<origin> 统一按 GrantOnce 每次确认（AllowAlways=false），前次 eval 批准绝不缓存免除后续 eval 或高敏混合批处理审批。
	resetStep()
	mu.Lock()
	decision = pluginsdk.ApproveDecisionAllowOnce
	reqsBeforeEvalOnce := len(reqs)
	mu.Unlock()
	if res := callAct("auto", map[string]any{"action": "eval", "script": "1+1"}); res.IsError {
		t.Fatalf("once-approved eval failed: %+v", res)
	}
	mu.Lock()
	if len(reqs) != reqsBeforeEvalOnce+1 || reqs[len(reqs)-1].AllowAlways {
		t.Fatalf("eval approval must always request GrantOnce (AllowAlways=false), got %+v", reqs[reqsBeforeEvalOnce:])
	}
	decision = pluginsdk.ApproveDecisionDenied
	reqsBeforeSecond := len(reqs)
	mu.Unlock()
	actsBeforeSecond := len(backend.actCalls)
	resBypassAttempt := callAct("auto", map[string]any{
		"steps": []map[string]any{
			{"action": "read"},
			{"action": "type", "selector": "input[name=api_key]", "text": "sk-secret"},
			{"action": "eval", "script": "2+2"},
		},
	})
	if !resBypassAttempt.IsError || len(backend.actCalls) != actsBeforeSecond {
		t.Fatalf("subsequent eval+sensitive batch must still require approval before step 1, res=%+v acts=%d", resBypassAttempt, len(backend.actCalls))
	}
	mu.Lock()
	if len(reqs) != reqsBeforeSecond+1 || reqs[len(reqs)-1].Action != "browser_eval" || reqs[len(reqs)-1].AllowAlways {
		t.Fatalf("expected fresh GrantOnce eval approval on second call, got %+v", reqs[reqsBeforeSecond:])
	}
	mu.Unlock()
}
