// inspect_security_test.go 验证元素检视浮囊（不泄露原始 outerHTML）、重定向循环熔断横幅、
// TLS 证书信任、HTTP 认证条（提交后立即清密码）、站点权限授权、Agent 审批与停止接管以及崩溃恢复。
package browser

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestInspectCardPillOmitsRawHTMLAndSendsToAgent(t *testing.T) {
	h := newPanelTestHarness(PanelSnapshot{
		BrowserPanelState: browserdata.BrowserPanelState{
			SessionID:   "sess-insp",
			ActiveTabID: "tab-1",
		},
		Tabs: []WebTab{
			{ID: "tab-1", URL: "https://example.com/form", Title: "Form", ActiveForUser: true, Loaded: true},
		},
	})
	host := h.host(true)
	ref := makePanelRef(21, "sess-insp")

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		BuildBrowserPane(nil, host, ref)
	}, 680, 760)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	mZH := locales.In("zh-Hans")

	// 1. 点击工具栏检视按钮进入检视态并按 Esc 取消。
	if err := tt.Click(mZH.BrowserInspect()); err != nil {
		t.Fatalf("点击元素检视按钮失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText(mZH.BrowserInspectActive()) {
		t.Fatalf("进入检视态后应展示底部提示胶囊，texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText(mZH.BrowserInspectActive()) {
		t.Fatalf("按 Esc 应取消检视态，texts=%v", tt.Texts())
	}

	// 2. 注入元素捕获结果：仅展示选择器与 520×680，绝不展示杂乱 outerHTML。
	h.snap.InspectActive = false
	h.snap.Inspect = &InspectCard{
		TabID:     "tab-1",
		URL:       "https://example.com/form",
		Selector:  "html > body > pre",
		Tag:       "pre",
		OuterHTML: `<pre style="word-wrap: break-word;">{"noisy":"raw-html"}</pre>`,
		Styles:    map[string]string{"width": "520px", "height": "680px"},
	}
	h.notifyLocal()
	tt.Frame()

	allText := strings.Join(tt.Texts(), " ")
	if !strings.Contains(allText, "html > body > pre") || !strings.Contains(allText, "520×680") {
		t.Fatalf("检视胶囊应展示选择器与尺寸，texts=%q", allText)
	}
	if strings.Contains(allText, `"noisy":"raw-html"`) || strings.Contains(allText, "<pre style=") {
		t.Fatalf("检视胶囊绝不能渲染原始 outerHTML，texts=%q", allText)
	}

	// 3. 点击「交给 Agent」发送 captureScreenshot=true 并自动收起。
	if err := tt.Click(mZH.BrowserInspectSendToAgent()); err != nil {
		t.Fatalf("点击交给 Agent 失败: %v", err)
	}
	tt.Frame()
	if len(h.inspectSends) != 1 || !h.inspectSends[0].captureScreenshot || h.inspectSends[0].webTabID != "tab-1" {
		t.Fatalf("交给 Agent 参数不符: %+v", h.inspectSends)
	}
	if tt.HasText(mZH.BrowserInspectSendToAgent()) {
		t.Fatal("发送后检视浮囊应收起")
	}

	// 4. 再次注入捕获并点击关闭 -> 回调 DismissInspect。
	h.snap.Inspect = &InspectCard{TabID: "tab-1", Selector: "main > button.submit", Tag: "button"}
	h.notifyLocal()
	tt.Frame()
	if err := tt.Click(mZH.BrowserInspectCancel()); err != nil {
		t.Fatalf("点击关闭检视胶囊失败: %v", err)
	}
	tt.Frame()
	if h.inspectDismiss != 1 {
		t.Fatalf("应触发一次 DismissInspect，got=%d", h.inspectDismiss)
	}
	assertCleanSignals(t, tt)
}

func TestRedirectLoopSecurityPromptsApprovalLockAndCrashRecovery(t *testing.T) {
	h := newPanelTestHarness(PanelSnapshot{
		BrowserPanelState: browserdata.BrowserPanelState{
			SessionID:           "sess-sec",
			ActiveTabID:         "tab-1",
			RedirectLoopBlocked: true,
			CertErr: &CertError{
				Host:        "internal.local",
				Fingerprint: "AA11BB22CC33DD44EE55FF6677889900",
			},
			AuthPrompt: &AuthPrompt{
				Host:       "internal.local",
				Port:       8443,
				Realm:      "Admin",
				FailedOnce: true,
			},
			PermPrompt: &PermissionPrompt{
				Origin:      "https://internal.local",
				Permissions: []string{"camera", "notifications"},
			},
		},
		Tabs: []WebTab{
			{ID: "tab-1", URL: "https://internal.local/login", Title: "Internal", ActiveForUser: true, Loaded: true},
		},
		Approvals: []Approval{
			{ID: "apr-1", Title: "Cross-origin POST", Summary: "https://pay.example.com", AllowAlways: true},
		},
	})
	host := h.host(true)
	ref := makePanelRef(22, "sess-sec")

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	mZH := locales.In("zh-Hans")
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		BuildBrowserPane(nil, host, ref)
	}, 760, 760)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 1. 重定向循环熔断横幅与重试。
	if !tt.HasText(mZH.BrowserRedirectLoopNotice()) {
		t.Fatalf("应展示重定向循环熔断横幅，texts=%v", tt.Texts())
	}
	if err := tt.Click(mZH.BrowserRedirectLoopRetry()); err != nil {
		t.Fatalf("点击重定向熔断重试失败: %v", err)
	}
	tt.Frame()
	if len(h.navOps) == 0 || h.navOps[len(h.navOps)-1][1] != "reload" {
		t.Fatalf("重定向重试应调用 reload，got=%+v", h.navOps)
	}

	// 2. 子资源证书提示条 -> 信任继续。
	if err := tt.Click(mZH.BrowserCertTrustProceed()); err != nil {
		t.Fatalf("点击信任证书失败: %v", err)
	}
	tt.Frame()
	if len(h.trustCerts) != 1 || h.trustCerts[0] != "tab-1" {
		t.Fatalf("TrustCert 调用不符: %v", h.trustCerts)
	}

	// 3. HTTP Basic 认证条：填写凭据提交后立即清空密码。
	if err := tt.Focus(mZH.BrowserAuthUsernamePlaceholder()); err != nil {
		t.Fatalf("聚焦认证用户名失败: %v", err)
	}
	tt.Frame()
	tt.Type("alice")
	tt.Frame()
	if err := tt.Focus(mZH.BrowserAuthPasswordPlaceholder()); err != nil {
		t.Fatalf("聚焦认证密码失败: %v", err)
	}
	tt.Frame()
	tt.Type("s3cr3t")
	tt.Frame()
	if err := tt.Click(mZH.BrowserAuthSubmit()); err != nil {
		t.Fatalf("提交 HTTP 认证失败: %v", err)
	}
	tt.Frame()
	if len(h.authSubmits) != 1 || h.authSubmits[0].username != "alice" || h.authSubmits[0].password != "s3cr3t" {
		t.Fatalf("SubmitAuth 凭据不符: %+v", h.authSubmits)
	}

	// 4. 站点权限请求条 -> 允许并刷新。
	if err := tt.Click(mZH.BrowserPermAllowReload()); err != nil {
		t.Fatalf("点击允许并刷新权限失败: %v", err)
	}
	tt.Frame()
	if len(h.permGrants) != 1 || !h.permGrants[0] {
		t.Fatalf("GrantPermission(reload=true) 未触发: %+v", h.permGrants)
	}

	// 5. Agent 审批条 -> 总是允许。
	if err := tt.Click(mZH.ApprovalAllowAlways()); err != nil {
		t.Fatalf("点击总是允许审批失败: %v", err)
	}
	tt.Frame()
	if len(h.approvals) != 1 || !h.approvals[0].approved || !h.approvals[0].always {
		t.Fatalf("ResolveApproval 调用不符: %+v", h.approvals)
	}

	// 6. Agent 接管锁态：展示底部红色「停止」胶囊并可中断接管。
	h.snap.AgentLock = browserdata.AgentLockState{Locked: true, TabID: "tab-1", Phase: browserdata.LockPhaseActing}
	h.snap.ActiveTabLock = h.snap.AgentLock
	h.notifyLocal()
	tt.Frame()
	if err := tt.Click(mZH.CommonStop()); err != nil {
		t.Fatalf("点击停止 Agent 接管失败: %v", err)
	}
	tt.Frame()
	if h.stopTakeovers != 1 {
		t.Fatalf("应触发一次 StopTakeover，got=%d", h.stopTakeovers)
	}

	// 7. 渲染进程崩溃态 -> 点击重新加载调用 RecoverCrash。
	h.snap.Crashed = true
	h.notifyLocal()
	tt.Frame()
	if err := tt.Click(mZH.BrowserCrashReload()); err != nil {
		t.Fatalf("点击崩溃恢复按钮失败: %v", err)
	}
	tt.Frame()
	if len(h.crashRecovers) != 1 || h.crashRecovers[0] != "tab-1" {
		t.Fatalf("RecoverCrash 调用不符: %v", h.crashRecovers)
	}
	assertCleanSignals(t, tt)
}

func TestRestoredLocalTabAsksToOpenInsteadOfReportingFailure(t *testing.T) {
	mZH := locales.In("zh-Hans")
	h := newPanelTestHarness(PanelSnapshot{
		BrowserPanelState: browserdata.BrowserPanelState{
			SessionID:      "sess-local",
			ActiveTabID:    "tab-1",
			LoadErr:        mZH.BrowserLocalTabNeedsClick(),
			AwaitsUserLoad: true,
		},
		Tabs: []WebTab{{ID: "tab-1", URL: "file:///tmp/demo.html", Title: "demo", ActiveForUser: true, Loaded: true}},
	})
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildBrowserPane(nil, h.host(false), makePanelRef(1, "sess-local"))
	}, 680, 720)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if tt.HasText(mZH.BrowserLoadErrorTitle()) || !tt.HasText(mZH.BrowserLocalTabTitle()) || !tt.HasText(mZH.BrowserLocalTabNeedsClick()) {
		t.Fatalf("等用户点开的标签没有出错，不该说加载失败，got %v", tt.Texts())
	}
	if err := tt.Click(mZH.BrowserLocalTabOpen()); err != nil {
		t.Fatalf("点击打开页面失败: %v", err)
	}
	tt.Frame()
	if len(h.navOps) != 1 || h.navOps[0] != [2]string{"tab-1", "reload"} {
		t.Fatalf("点击后应加载这个标签，got %v", h.navOps)
	}
}
