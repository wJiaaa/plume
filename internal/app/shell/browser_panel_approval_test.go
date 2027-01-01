// browser_panel_approval_test.go 端到端验证浏览器面板横幅审批（wire_panel.go:resolveBrowserPanelApproval）：
// 对云元数据或普通站点点击「允许一次」均绝不回写 BrowserManager 白名单，且再次访问仍强制触发人工审批。
package shell

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	webtools "plume/internal/app/desktop/bridge/web/tools"
	"plume/internal/app/shell/turnhost"
	"plume/internal/core/agent"
)

func TestBrowserPanelApprovalBannerGuardsMetadataAndAllowOnce(t *testing.T) {
	h := newSplitE2EHarness(t)
	drv := newE2EFakeWebDriver(t)
	const (
		metaURL    = "http://169.254.169.254/latest/meta-data/"
		safeOrigin = "https://safe-start.test/home"
		onceTarget = "https://once-target.test/secret"
	)
	drv.setPage(metaURL, "Cloud Meta", "META_TOKEN")
	drv.setPage(safeOrigin, "Safe Start", "SAFE_HOME")
	drv.setPage(onceTarget, "Once Target", "ONCE_SECRET")
	drv.setClickNav("#go-once", onceTarget)

	_, svc := attachWebSurfacesRuntime(t, h, drv)
	sid := seedNamedSession(t, h, "面板横幅审批安全回归").ID
	h.app.sessions.OpenSession(sid)
	waitSessionLoaded(t, h, sid)

	// 1. 真实 browser_open 访问云元数据，通过 BuildApprover 挂起并在面板横幅点「允许一次」唤醒；
	//    完成后 IsOriginApproved 必须为 false，且二次访问必须再次强制弹窗重审。
	reg := h.app.RT.Agent.Registry()
	openTool, ok := reg.Lookup(webtools.ToolBrowserOpen)
	if !ok {
		t.Fatal("agent.Registry 缺少 browser_open")
	}
	approver := turnhost.BuildApprover(turnhost.CallbackDeps{
		App:             &h.app.App,
		SessionID:       sid,
		UpdateAndNotify: func(fn func()) { h.updates <- fn },
	})
	rawMetaInput, _ := json.Marshal(map[string]any{"url": metaURL})

	runOpenWithRealApprover := func() <-chan agent.ToolOutput {
		ch := make(chan agent.ToolOutput, 1)
		go func() {
			tc := &agent.ToolContext{
				SessionID:  sid,
				CallID:     "call-meta-open",
				IsTopLevel: true,
				Permission: agent.PermissionAuto,
			}
			tc.SetApprover(approver)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ch <- openTool.Execute(ctx, tc, rawMetaInput)
		}()
		return ch
	}

	firstCh := runOpenWithRealApprover()
	var metaPending []webtools.PendingApproval
	h.applyUntil("等待云元数据审批横幅与待审卡入队", func() bool {
		metaPending = h.app.nativeWeb.Tools().PendingApprovals(sid)
		return len(metaPending) == 1 && len(h.app.AgentRuntime.Approvals()) == 1
	})
	if metaPending[0].AllowAlways {
		t.Fatal("云元数据审批横幅严禁提供 AllowAlways")
	}
	if err := h.app.panels.browser.ResolveApproval(sid, metaPending[0].ApprovalID, true, false); err != nil {
		t.Fatalf("面板横幅允许一次失败: %v", err)
	}
	select {
	case firstOut := <-firstCh:
		if firstOut.IsError {
			t.Fatalf("人工允许一次云元数据应放行当次打开，got: %s", firstOut.Content)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("面板横幅点击允许一次未唤醒阻塞中的 browser_open 审批")
	}
	if svc.BrowserManager().IsOriginApproved(sid, metaURL) {
		t.Fatal("云元数据点「允许一次」后绝不得写入 BrowserManager.approvedOrigins")
	}

	// 二次访问同一云元数据：必须再次强制弹窗重审，拒绝后阻断。
	secondCh := runOpenWithRealApprover()
	var secondPending []webtools.PendingApproval
	h.applyUntil("等待二次云元数据访问重新触发审批", func() bool {
		secondPending = h.app.nativeWeb.Tools().PendingApprovals(sid)
		return len(secondPending) == 1 && len(h.app.AgentRuntime.Approvals()) == 1
	})
	if err := h.app.panels.browser.ResolveApproval(sid, secondPending[0].ApprovalID, false, false); err != nil {
		t.Fatalf("面板横幅拒绝云元数据失败: %v", err)
	}
	select {
	case secondOut := <-secondCh:
		if !secondOut.IsError || secondOut.Status != "denied" {
			t.Fatalf("二次云元数据访问被拒后应返回 denied，got isErr=%v status=%q content=%s",
				secondOut.IsError, secondOut.Status, secondOut.Content)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("面板横幅拒绝未唤醒二次云元数据审批")
	}
	if svc.BrowserManager().IsOriginApproved(sid, metaURL) {
		t.Fatal("二次访问被拒后 IsOriginApproved 仍必须为 false")
	}

	// 2. 普通跨源拦截横幅点「允许一次」(always=false)：IsOriginApproved 必须为 false，只放行一次重试，之后仍要求重审。
	h.app.nativeWeb.Tools().OnTurnStarted(sid)
	safeTab, err := h.app.nativeWeb.PanelCtrl().OpenURL(context.Background(), sid, "", safeOrigin, "", true)
	if err != nil {
		t.Fatalf("打开起始安全页失败: %v", err)
	}
	actOut := execContractTool(t, h, sid, webtools.ToolBrowserAct, map[string]any{
		"tabId":    safeTab.ID,
		"action":   "click",
		"selector": "#go-once",
	}, nil)
	if !actOut.IsError {
		t.Fatalf("未获批跨源点击应拦截，got: %s", actOut.Content)
	}
	oncePending := h.app.nativeWeb.Tools().PendingApprovals(sid)
	if len(oncePending) == 0 {
		t.Fatal("跨源点击拦截后应产生待审横幅")
	}
	if err := h.app.panels.browser.ResolveApproval(sid, oncePending[0].ApprovalID, true, false); err != nil {
		t.Fatalf("普通跨源横幅点允许一次失败: %v", err)
	}
	if svc.BrowserManager().IsOriginApproved(sid, onceTarget) {
		t.Fatal("普通站点横幅点「允许一次」后绝不得写入 BrowserManager 白名单")
	}

	var reprompts atomic.Int32
	denyApprover := func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		reprompts.Add(1)
		return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, nil
	}
	// 用户点完再让模型重试通常已是下一轮，所以这次放行要能跨轮用掉；用掉之后再访问仍要重审。
	h.app.nativeWeb.Tools().OnTurnStarted(sid)
	retryOut := execContractTool(t, h, sid, webtools.ToolBrowserOpen, map[string]any{"url": onceTarget}, denyApprover)
	if retryOut.IsError || reprompts.Load() != 0 || !strings.Contains(retryOut.Content, "ONCE_SECRET") {
		t.Fatalf("点「允许一次」后的第一次重试应直接放行：isErr=%v reprompts=%d content=%s",
			retryOut.IsError, reprompts.Load(), retryOut.Content)
	}
	if svc.BrowserManager().IsOriginApproved(sid, onceTarget) {
		t.Fatal("用掉「允许一次」后绝不得写入 BrowserManager 白名单")
	}
	reopenOut := execContractTool(t, h, sid, webtools.ToolBrowserOpen, map[string]any{"url": onceTarget}, denyApprover)
	if !reopenOut.IsError || reprompts.Load() != 1 {
		t.Fatalf("「允许一次」用掉以后再次访问必须强制重审：isErr=%v reprompts=%d content=%s",
			reopenOut.IsError, reprompts.Load(), reopenOut.Content)
	}
}
