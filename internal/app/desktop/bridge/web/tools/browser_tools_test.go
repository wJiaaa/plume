// browser_tools_test.go 验证 browser_act 批处理最高风险前置门控、凭据脱敏、短路保护与恢复、
// 只读模式边界、browser_tabs/viewport、模块热开关与原生斜杠命令。
package tools

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/core/agent"
)

func TestBrowserActBatchHighestRiskGateBeforeStepOne(t *testing.T) {
	h := newTestHarness(t)
	allowNavDenyRisk := newRecordingApprover(func(_ int, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		if req.ToolName == ToolBrowserOpen {
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}, nil
		}
		return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, nil
	})
	tc := h.toolCtx("s-batch", agent.PermissionAuto, false, allowNavDenyRisk)

	openOut := h.tool(t, ToolBrowserOpen).Execute(context.Background(), tc, mustJSON(t, map[string]any{
		"url": "https://app.example.com/form",
	}))
	if openOut.IsError {
		t.Fatalf("open failed: %s", openOut.Content)
	}
	var openMeta struct {
		TabID string `json:"tabId"`
	}
	if err := json.Unmarshal(openOut.Details, &openMeta); err != nil {
		t.Fatalf("decode open details: %v", err)
	}
	page := h.drv.LastBrowserPage(openMeta.TabID)
	if page == nil {
		t.Fatalf("expected fake page for tab %s", openMeta.TabID)
	}

	actTool := h.tool(t, ToolBrowserAct)

	// 1. 第 3 步含 eval：必须在第 1 步执行前按最高风险 eval 审批；被拒后底层页面 0 步执行。
	evalBatch := mustJSON(t, map[string]any{
		"tabId": openMeta.TabID,
		"steps": []map[string]any{
			{"action": "scroll", "dy": 200},
			{"action": "click", "selector": "#next"},
			{"action": "eval", "script": "document.title"},
		},
	})
	evalDenied := actTool.Execute(context.Background(), tc, evalBatch)
	if !evalDenied.IsError || evalDenied.Status != "denied" {
		t.Fatalf("eval batch should be denied before step 1, got %+v", evalDenied)
	}
	if got := page.RecordedActs(); len(got) != 0 {
		t.Fatalf("denied eval batch executed %d leading steps before approval: %+v", len(got), got)
	}
	reqs := allowNavDenyRisk.Requests()
	if len(reqs) != 2 || reqs[1].Subject != "browser:eval:https://app.example.com" || !reqs[1].MustAskHuman || reqs[1].AllowAlways {
		t.Fatalf("eval batch approval mismatch: %+v", reqs)
	}

	// 2. 第 2 步含密码输入：必须在第 1 步前审批，且审批文本绝不可泄露密码明文。
	h.tk.OnTurnStarted("s-batch")
	const secretVal = "TopSecret-Password-999!"
	passBatch := mustJSON(t, map[string]any{
		"tabId": openMeta.TabID,
		"steps": []map[string]any{
			{"action": "scroll", "dy": 100},
			{"action": "type", "selector": "input[name=password]", "text": secretVal},
		},
	})
	passDenied := actTool.Execute(context.Background(), tc, passBatch)
	if !passDenied.IsError || passDenied.Status != "denied" {
		t.Fatalf("password batch should be denied, got %+v", passDenied)
	}
	if got := page.RecordedActs(); len(got) != 0 {
		t.Fatalf("denied password batch executed leading steps: %+v", got)
	}
	passReq := allowNavDenyRisk.Requests()[2]
	joined := passReq.Title + "\n" + passReq.Summary + "\n" + passReq.Reason + "\n" + passReq.Detail
	if strings.Contains(joined, secretVal) {
		t.Fatalf("sensitive approval request leaked password text: %s", joined)
	}

	// 3. 审批放行后顺序执行全量步骤并按 read=true 回读快照。
	h.tk.OnTurnStarted("s-batch")
	allowAll := newRecordingApprover(nil)
	tcOK := h.toolCtx("s-batch", agent.PermissionAuto, false, allowAll)
	okOut := actTool.Execute(context.Background(), tcOK, mustJSON(t, map[string]any{
		"tabId": openMeta.TabID,
		"read":  true,
		"steps": []map[string]any{
			{"action": "scroll", "dy": 80},
			{"action": "eval", "script": "1+1"},
		},
	}))
	if okOut.IsError {
		t.Fatalf("approved batch failed: %s", okOut.Content)
	}
	if got := page.RecordedActs(); len(got) != 2 || got[0].Action != "scroll" || got[1].Action != "eval" {
		t.Fatalf("unexpected executed steps: %+v", got)
	}
}

func TestBrowserActShortCircuitResetAndReadOnlyMode(t *testing.T) {
	h := newTestHarness(t)
	h.drv.SetActHook(func(_ context.Context, req deskweb.ActRequest) (deskweb.ActOutcome, error) {
		if req.Action == "click" {
			return deskweb.ActOutcome{OK: false, Occluded: true, OccludedBy: "modal", OccludedSelector: ".cookie-banner"}, nil
		}
		return deskweb.ActOutcome{OK: true}, nil
	})
	appr := newRecordingApprover(nil)
	tc := h.toolCtx("s-sc", agent.PermissionAuto, false, appr)
	if out := h.tool(t, ToolBrowserOpen).Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": "https://site.example.com"})); out.IsError {
		t.Fatalf("open failed: %s", out.Content)
	}

	actTool := h.tool(t, ToolBrowserAct)
	// 验证 ReadOnlyForInput 精准区分纯 read 与写动作。
	roAware, ok := actTool.(agent.InputAwareReadOnlyTool)
	if !ok {
		t.Fatalf("browser_act must implement InputAwareReadOnlyTool")
	}
	if !roAware.ReadOnlyForInput(mustJSON(t, map[string]any{"action": "read"})) {
		t.Fatalf("single read step should be read-only")
	}
	if roAware.ReadOnlyForInput(mustJSON(t, map[string]any{"action": "click", "selector": "#ok"})) {
		t.Fatalf("click step should not be read-only")
	}

	// 失败步骤触发同轮短路，后续写动作直接短路；OnTurnStarted 清除后恢复正常。
	failOut := actTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"action": "click", "selector": "#submit"}))
	if !failOut.IsError || !strings.Contains(failOut.Content, "occluded") {
		t.Fatalf("expected occluded click error, got %s", failOut.Content)
	}
	scOut := actTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"action": "scroll", "dy": 50}))
	if !scOut.IsError || !strings.Contains(scOut.Content, "short-circuited") {
		t.Fatalf("expected short-circuit error, got %s", scOut.Content)
	}
	h.tk.OnTurnStarted("s-sc")
	resumedOut := actTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"action": "scroll", "dy": 50}))
	if resumedOut.IsError {
		t.Fatalf("expected scroll to succeed after OnTurnStarted reset, got %s", resumedOut.Content)
	}

	// 只读计划模式：browser_read 与 browser_tabs(list) 放行，browser_open 与 mutating browser_act 被拒绝。
	tcRO := h.toolCtx("s-sc", agent.PermissionAuto, true, appr)
	if out := h.tool(t, ToolBrowserRead).Execute(context.Background(), tcRO, mustJSON(t, map[string]any{})); out.IsError {
		t.Fatalf("browser_read in read-only mode failed: %s", out.Content)
	}
	if out := h.tool(t, ToolBrowserTabs).Execute(context.Background(), tcRO, mustJSON(t, map[string]any{"action": "list"})); out.IsError {
		t.Fatalf("browser_tabs list in read-only mode failed: %s", out.Content)
	}
	if out := h.tool(t, ToolBrowserOpen).Execute(context.Background(), tcRO, mustJSON(t, map[string]any{"url": "https://site.example.com/next"})); !out.IsError || out.Status != "denied" {
		t.Fatalf("browser_open in read-only mode should be denied, got %+v", out)
	}
}

func TestBrowserTabsViewportHotToggleAndCommands(t *testing.T) {
	var devToolsHits, settingsHits, newBlankHits atomic.Int32
	h := newTestHarness(t, func(opts *Options) {
		opts.OnToggleDevTools = func(string) { devToolsHits.Add(1) }
		opts.OnOpenBrowserSettings = func() { settingsHits.Add(1) }
		opts.OnStartNewBlankTab = func(string) { newBlankHits.Add(1) }
	})
	appr := newRecordingApprover(nil)
	tc := h.toolCtx("s-tabs", agent.PermissionAuto, false, appr)

	openTool := h.tool(t, ToolBrowserOpen)
	if out := openTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": "https://a.example.com"})); out.IsError {
		t.Fatalf("open tab1 failed: %s", out.Content)
	}
	open2 := openTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": "https://b.example.com", "newTab": true}))
	if open2.IsError {
		t.Fatalf("open tab2 failed: %s", open2.Content)
	}
	var tab2Meta struct {
		TabID string `json:"tabId"`
	}
	if err := json.Unmarshal(open2.Details, &tab2Meta); err != nil {
		t.Fatalf("decode tab2 details: %v", err)
	}

	tabsTool := h.tool(t, ToolBrowserTabs)
	listOut := tabsTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"action": "list"}))
	if listOut.IsError || !strings.Contains(listOut.Content, `"count":2`) {
		t.Fatalf("expected 2 tabs in list, got %s", listOut.Content)
	}

	vpOut := h.tool(t, ToolBrowserViewport).Execute(context.Background(), tc, mustJSON(t, map[string]any{
		"tabId": tab2Meta.TabID, "preset": "mobile", "zoom": 1.25,
	}))
	if vpOut.IsError || !strings.Contains(vpOut.Content, `"mobile"`) {
		t.Fatalf("browser_viewport failed: %s", vpOut.Content)
	}

	closeOut := tabsTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"action": "close", "tabId": tab2Meta.TabID}))
	if closeOut.IsError {
		t.Fatalf("browser_tabs close failed: %s", closeOut.Content)
	}

	// 验证 2bA 单轨自定义搜索引擎驱动 /open 查询词解析与斜杠命令派发。
	if _, err := h.svc.BrowserSettings().UpdateChecked(func(cfg *browserdata.BrowserSettings) error {
		_, err := cfg.AddCustomSearchEngine("Kagi", "https://kagi.com/search?q=%s", true)
		return err
	}); err != nil {
		t.Fatalf("update custom search engine: %v", err)
	}
	openRes, err := h.tk.ExecuteBrowserCommand(context.Background(), CommandRequest{
		Name: CmdOpen, Args: "golang generics", SessionID: "s-tabs", CWD: h.cwd,
	})
	if err != nil || !openRes.Handled || !strings.Contains(string(openRes.Data), "kagi.com/search") {
		t.Fatalf("/open search failed: res=%+v err=%v", openRes, err)
	}
	if _, err := h.tk.ExecuteBrowserCommand(context.Background(), CommandRequest{Name: CmdNewTab, SessionID: "s-tabs"}); err != nil {
		t.Fatalf("/new-tab failed: %v", err)
	}
	if _, err := h.tk.ExecuteBrowserCommand(context.Background(), CommandRequest{Name: CmdBrowserDevTools, SessionID: "s-tabs"}); err != nil {
		t.Fatalf("/browser-devtools failed: %v", err)
	}
	if _, err := h.tk.ExecuteBrowserCommand(context.Background(), CommandRequest{Name: CmdBrowserSettings, SessionID: "s-tabs"}); err != nil {
		t.Fatalf("/browser-settings failed: %v", err)
	}
	if newBlankHits.Load() != 1 || devToolsHits.Load() != 1 || settingsHits.Load() != 1 {
		t.Fatalf("slash command callbacks mismatch: blank=%d devtools=%d settings=%d",
			newBlankHits.Load(), devToolsHits.Load(), settingsHits.Load())
	}

	// 热开关关闭浏览器模块后所有 6 个工具均返回不可用。
	h.tk.SetBrowserEnabled(false)
	if h.tk.IsToolEnabled(ToolBrowserOpen) || !h.tk.IsToolEnabled(ToolPreview) {
		t.Fatalf("IsToolEnabled hot toggle mismatch")
	}
	if disOut := openTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": "https://a.example.com"})); !disOut.IsError {
		t.Fatalf("disabled browser_open should fail")
	}
	if BrowserSkillMarkdown() == "" || PreviewGuideText() == "" {
		t.Fatalf("expected non-empty BrowserSkillMarkdown and PreviewGuideText")
	}
}
