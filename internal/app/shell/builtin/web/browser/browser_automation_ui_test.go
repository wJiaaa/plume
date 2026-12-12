// browser_automation_ui_test.go 验证内置浏览器热停用（CanDisable=true）自动收起面板、锁定横幅与工具栏禁用态以及「停止并接管」交互。
package browser

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/tokens/theme"
)

func TestBrowserCanDisableHotToggleAndClosesPanels(t *testing.T) {
	a, p, _ := newTestAppAndPlugin(t)

	if !p.Manifest().CanDisable {
		t.Fatal("expected plume.browser Manifest.CanDisable == true")
	}
	if len(p.AgentTools()) == 0 || len(p.AgentHooks()) == 0 {
		t.Fatal("expected tools and hooks exposed when enabled")
	}

	// 打开浏览器面板并上锁后执行 Deactivate：必须清空面板、释放锁态并下线工具/钩子。
	p.OpenPanelForSession("sess-ui-1")
	if !a.Panels.PanelOpen || a.FindPanelTabByKind(state.PanelTabKind(domain.PanelKind)) == nil {
		t.Fatal("expected browser panel open before Deactivate")
	}
	p.Manager().SetAgentLock("sess-ui-1", "tab-1", "点击登录", 1, 2)

	if err := p.Deactivate(context.Background()); err != nil {
		t.Fatalf("Deactivate failed: %v", err)
	}
	if p.AgentTools() != nil || p.AgentHooks() != nil {
		t.Fatal("expected AgentTools and AgentHooks nil after Deactivate")
	}
	if a.FindPanelTabByKind(state.PanelTabKind(domain.PanelKind)) != nil {
		t.Fatal("expected browser panel tab removed on Deactivate")
	}
	if p.Manager().AgentLock("sess-ui-1").Locked {
		t.Fatal("expected agent lock cleared on Deactivate")
	}

	// 热恢复后工具与面板贡献立即重新生效。
	if err := p.Activate(nil); err != nil {
		t.Fatalf("re-Activate failed: %v", err)
	}
	if len(p.AgentTools()) != 5 {
		t.Fatalf("expected 5 browser tools after re-Activate, got %d", len(p.AgentTools()))
	}
}

func TestBrowserAgentLockBannerDisablesToolbarAndStopsOnTakeover(t *testing.T) {
	dir := t.TempDir()
	a := &state.App{
		DataDir:   dir,
		RT:        state.NewRuntime(state.RuntimeOptions{DataDir: dir}),
		CurrentID: "sess-lock-ui",
		Prefs:     state.DefaultPreferences(),
		Drafts:    map[string]state.SessionDraft{},
		Views:     map[string]*state.SessionView{"sess-lock-ui": {Id: "sess-lock-ui"}},
	}
	t.Cleanup(func() { a.RT.Close(0, nil, nil) })
	a.Prefs.ReduceMotion = "on"
	a.EnsurePanes()

	stoppedSID := ""
	p := New(a, &Host{
		StopSession: func(sid string) { stoppedSID = sid },
	})
	if err := p.Activate(nil); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	t.Cleanup(func() { _ = p.Deactivate(context.Background()) })

	target, err := domain.ResolveTarget("https://example.com/dashboard", domain.PolicyOptions{})
	if err != nil {
		t.Fatalf("ResolveTarget: %v", err)
	}
	info, _, err := p.Manager().OpenTab(context.Background(), "sess-lock-ui", target, false, true)
	if err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	p.Manager().SetAgentLock("sess-lock-ui", info.ID, "点击「提交」", 2, 4)

	mZH := locales.In("zh-Hans")
	palLight := theme.Compute(false, theme.AccentBlue, 0.6)
	palLight.Reduced = true

	tester := ui.NewTester(func() {
		theme.With(palLight, func() {
			p.BuildPanelBody(mZH, stateplugins.PanelBodyReq{
				TabID: 1, Kind: domain.PanelKind, SessionID: "sess-lock-ui", PanelW: 680, PanelH: 760, Shown: true,
			})
		})
	}, 680, 760)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 顶部不再堆叠笨重蓝色横幅；底部正中必须展示极简红色「停止」胶囊按钮。
	allText := strings.Join(tester.Texts(), " ")
	if strings.Contains(allText, mZH.BrowserAgentLockHint()) {
		t.Fatalf("expected top lock banner removed, texts=%q", allText)
	}
	if !tester.HasText(mZH.CommonStop()) {
		t.Fatalf("expected minimal bottom stop pill %q, texts=%q", mZH.CommonStop(), allText)
	}

	// 点击底部「停止」必须立刻解除锁定并触发 StopSession。
	if err := tester.Click(mZH.CommonStop()); err != nil {
		t.Fatalf("click bottom stop pill failed: %v", err)
	}
	tester.Advance(24 * time.Millisecond)
	tester.Frame()

	if stoppedSID != "sess-lock-ui" {
		t.Fatalf("expected StopSession('sess-lock-ui'), got %q", stoppedSID)
	}
	if p.Manager().AgentLock("sess-lock-ui").Locked {
		t.Fatal("expected agent lock released immediately after stop click")
	}
	if tester.HasText(mZH.CommonStop()) {
		t.Fatalf("expected bottom stop pill hidden after unlock, texts=%q", tester.Texts())
	}
	assertCleanBrowserSignals(t, tester)
}

func TestBrowserInspectBottomPillOmitsRawHTMLNoise(t *testing.T) {
	_, p, _ := newTestAppAndPlugin(t)
	if err := p.OpenURLInPanel("sess-ui-1", "https://example.com/form", true); err != nil {
		t.Fatal(err)
	}
	p.SetInspectCapture("sess-ui-1", &InspectCapture{
		URL:       "https://example.com/form",
		Selector:  "html > body > pre",
		Tag:       "pre",
		OuterHTML: `<pre style="word-wrap: break-word;">{"noisy":"raw-html"}</pre>`,
		Styles:    map[string]string{"width": "520px", "height": "680px"},
	})

	mZH := locales.In("zh-Hans")
	palLight := theme.Compute(false, theme.AccentBlue, 0.6)
	palLight.Reduced = true

	tester := ui.NewTester(func() {
		theme.With(palLight, func() {
			p.BuildPanelBody(mZH, stateplugins.PanelBodyReq{
				TabID: 1, Kind: domain.PanelKind, SessionID: "sess-ui-1", PanelW: 680, PanelH: 760, Shown: true,
			})
		})
	}, 680, 760)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	allText := strings.Join(tester.Texts(), " ")
	if !strings.Contains(allText, "html > body > pre") || !strings.Contains(allText, "520×680") {
		t.Fatalf("expected clean selector and dimensions in bottom inspect pill, texts=%q", allText)
	}
	if strings.Contains(allText, `"noisy":"raw-html"`) || strings.Contains(allText, "<pre style=") {
		t.Fatalf("inspect pill must not render cluttered raw outerHTML line, texts=%q", allText)
	}
	if !tester.HasText(mZH.BrowserInspectSendToAgent()) {
		t.Fatalf("expected Send to Agent pill button, texts=%q", allText)
	}
	assertCleanBrowserSignals(t, tester)
}

func TestPreloadScriptIncludesOverlayAndVirtualCursorContracts(t *testing.T) {
	script := PreloadScript()
	for _, needle := range []string{
		"__plumeBrowserSetLock",
		"__plumeOverlay",
		"attachShadow",
		"plume-cursor",
		"plume-thinking-dots",
		"plume-cursor-pill",
		"plume-ripple",
		"plume-inspect-box",
		"plume-shield",
		"wait_for",
		"setNativeInputValue",
	} {
		if !strings.Contains(script, needle) {
			t.Fatalf("PreloadScript missing expected contract symbol %q", needle)
		}
	}
	for _, removed := range []string{
		"plume-trail",
		"plume-frame",
	} {
		if strings.Contains(script, removed) {
			t.Fatalf("PreloadScript must not contain removed visual clutter %q", removed)
		}
	}
}
