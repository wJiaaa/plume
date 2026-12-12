// signal_and_overlay_regression_test.go 覆盖内置浏览器两项性能防回退回归：
// 1. OnPageTitleUpdated / 页面局部事件与常规面板刷新不得广播 kit.DomainPlugins，并按活跃标签与可见面板精确收窄 kit.DomainPanel；
// 2. preload_overlay.js 在隐藏态不得运行无限 CSS 动画或常驻 will-change 合成层。
package browser

import (
	"context"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	domain "plume/internal/plugin/builtin/web/browser"
)

type stubBrowserHostContext struct {
	ctx           context.Context
	dataDir       string
	repaintCalls  atomic.Int64
	onRepaintHook func()
}

func (h *stubBrowserHostContext) Context() context.Context            { return h.ctx }
func (h *stubBrowserHostContext) PluginID() string                    { return domain.PluginID }
func (h *stubBrowserHostContext) DataDir() string                     { return h.dataDir }
func (h *stubBrowserHostContext) Store() *session.Store               { return nil }
func (h *stubBrowserHostContext) AgentRegistry() *agent.Registry      { return nil }
func (h *stubBrowserHostContext) Prefs() stateplugins.PluginPrefStore { return nil }
func (h *stubBrowserHostContext) IsPluginEnabled(string) bool         { return true }
func (h *stubBrowserHostContext) Dispatch(fn func()) {
	if fn != nil {
		fn()
	}
}
func (h *stubBrowserHostContext) OpenSession(string, stateplugins.OpenSessionOptions) {}
func (h *stubBrowserHostContext) EmitEvent(stateplugins.SessionEvent)                 {}
func (h *stubBrowserHostContext) PublishEvent(stateplugins.SessionEvent)              {}
func (h *stubBrowserHostContext) Subscribe(func(stateplugins.SessionEvent)) func() {
	return func() {}
}
func (h *stubBrowserHostContext) NotifyToast(string, bool) {}
func (h *stubBrowserHostContext) RequestRepaint() {
	h.repaintCalls.Add(1)
	if h.onRepaintHook != nil {
		h.onRepaintHook()
	}
}
func (h *stubBrowserHostContext) RegisterAgentTool(agent.Tool) {}
func (h *stubBrowserHostContext) RegisterAgentHook(agent.Hook) {}

func newSignalTestPlugin(t *testing.T) (*state.App, *Plugin, *stubBrowserHostContext) {
	t.Helper()
	dir := t.TempDir()
	a := &state.App{
		DataDir:   dir,
		RT:        state.NewRuntime(state.RuntimeOptions{DataDir: dir}),
		CurrentID: "sess-sig-1",
		Prefs:     state.DefaultPreferences(),
		Views:     map[string]*state.SessionView{"sess-sig-1": {Id: "sess-sig-1"}},
	}
	a.RT.BindDispatch(func(fn func()) { fn() })
	t.Cleanup(func() { a.RT.Close(0, nil, nil) })
	a.Prefs.ReduceMotion = "on"
	a.EnsurePanes()

	host := &stubBrowserHostContext{
		ctx:     context.Background(),
		dataDir: dir,
		onRepaintHook: func() {
			a.Signals.Notify(kit.DomainPlugins)
		},
	}
	p := New(a, nil)
	if err := p.Activate(host); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	t.Cleanup(func() { _ = p.Deactivate(context.Background()) })
	return a, p, host
}

func TestOnPageTitleUpdatedNarrowsSignalsAndDeduplicates(t *testing.T) {
	a, p, host := newSignalTestPlugin(t)

	// 打开右侧浏览器面板并创建两个标签页：tab1 为后台标签，tab2 为当前活跃标签。
	t1Target, err := domain.ResolveTarget("https://example.com/one", domain.PolicyOptions{})
	if err != nil {
		t.Fatalf("ResolveTarget tab1: %v", err)
	}
	t2Target, err := domain.ResolveTarget("https://example.com/two", domain.PolicyOptions{})
	if err != nil {
		t.Fatalf("ResolveTarget tab2: %v", err)
	}
	tab1, _, err := p.mgr.OpenTab(context.Background(), "sess-sig-1", t1Target, true, false)
	if err != nil {
		t.Fatalf("OpenTab tab1: %v", err)
	}
	tab2, _, err := p.mgr.OpenTab(context.Background(), "sess-sig-1", t2Target, true, false)
	if err != nil {
		t.Fatalf("OpenTab tab2: %v", err)
	}
	p.ensurePanelOpen("sess-sig-1")

	panelSig := a.Signals.Signal(kit.DomainPanel)
	pluginsSig := a.Signals.Signal(kit.DomainPlugins)

	activePage := newMyGoPage(p.driver, "sess-sig-1", tab2.ID, nil, t2Target.URL, "Initial Two", domain.PolicyOptions{})
	bgPage := newMyGoPage(p.driver, "sess-sig-1", tab1.ID, nil, t1Target.URL, "Initial One", domain.PolicyOptions{})

	baseNotif := p.uiNotif.Version()
	basePanel := panelSig.Peek()
	basePlugins := pluginsSig.Peek()
	baseHostRepaint := host.repaintCalls.Load()

	// 1. 活跃标签标题实际变化：刷新浏览器内部视图 + kit.DomainPanel，严禁广播 kit.DomainPlugins 或调用 host.RequestRepaint。
	if !activePage.applyTitleUpdate("Docs Home") {
		t.Fatal("expected applyTitleUpdate to report change for new title")
	}
	if activePage.Title() != "Docs Home" {
		t.Fatalf("expected title updated to Docs Home, got %q", activePage.Title())
	}
	if p.uiNotif.Version() <= baseNotif {
		t.Fatalf("expected uiNotif incremented on title change: %d -> %d", baseNotif, p.uiNotif.Version())
	}
	if panelSig.Peek() != basePanel+1 {
		t.Fatalf("expected DomainPanel incremented once for active tab title change: got %d want %d", panelSig.Peek(), basePanel+1)
	}
	if pluginsSig.Peek() != basePlugins || host.repaintCalls.Load() != baseHostRepaint {
		t.Fatalf("OnPageTitleUpdated must not broadcast DomainPlugins or call host.RequestRepaint: plugins %d->%d, hostRepaint %d->%d",
			basePlugins, pluginsSig.Peek(), baseHostRepaint, host.repaintCalls.Load())
	}

	// 2. 相同标题（含空白变体）与空标题必须严格去重，零通知。
	dupNotif := p.uiNotif.Version()
	dupPanel := panelSig.Peek()
	for _, dup := range []string{"Docs Home", "  Docs Home  ", "", "   "} {
		if activePage.applyTitleUpdate(dup) {
			t.Fatalf("expected no-op for duplicate/empty title %q", dup)
		}
	}
	if p.uiNotif.Version() != dupNotif || panelSig.Peek() != dupPanel || pluginsSig.Peek() != basePlugins {
		t.Fatalf("duplicate/empty titles must not trigger any signal: uiNotif %d->%d panel %d->%d plugins %d->%d",
			dupNotif, p.uiNotif.Version(), dupPanel, panelSig.Peek(), basePlugins, pluginsSig.Peek())
	}

	// 3. 后台非活跃标签标题变化：仅刷新内部标签条（uiNotif），不打扰外层面板域或插件域。
	bgNotif := p.uiNotif.Version()
	bgPanel := panelSig.Peek()
	if !bgPage.applyTitleUpdate("Background News") {
		t.Fatal("expected background tab title change recorded")
	}
	if p.uiNotif.Version() <= bgNotif {
		t.Fatalf("expected uiNotif incremented for background tab title: %d -> %d", bgNotif, p.uiNotif.Version())
	}
	if panelSig.Peek() != bgPanel || pluginsSig.Peek() != basePlugins {
		t.Fatalf("background tab title update must not notify DomainPanel or DomainPlugins: panel %d->%d plugins %d->%d",
			bgPanel, panelSig.Peek(), basePlugins, pluginsSig.Peek())
	}

	// 4. 页面局部事件（加载完成/失败/崩溃等）走 notifyUI：只刷 uiNotif，零 DomainPanel/DomainPlugins。
	localNotif := p.uiNotif.Version()
	localPanel := panelSig.Peek()
	activePage.notifyUI()
	if p.uiNotif.Version() != localNotif+1 {
		t.Fatalf("expected local page event to bump uiNotif: %d -> %d", localNotif, p.uiNotif.Version())
	}
	if panelSig.Peek() != localPanel || pluginsSig.Peek() != basePlugins {
		t.Fatalf("local page event must not notify DomainPanel or DomainPlugins: panel %d->%d plugins %d->%d",
			localPanel, panelSig.Peek(), basePlugins, pluginsSig.Peek())
	}

	// 5. 常规面板刷新（bumpPanel / requestRepaint）仅通知 DomainPanel，严禁广播 DomainPlugins。
	beforeBumpPanel := panelSig.Peek()
	p.bumpPanel()
	p.requestRepaint()
	if panelSig.Peek() != beforeBumpPanel+2 {
		t.Fatalf("expected bumpPanel + requestRepaint to bump DomainPanel twice: got %d want %d", panelSig.Peek(), beforeBumpPanel+2)
	}
	if pluginsSig.Peek() != basePlugins || host.repaintCalls.Load() != baseHostRepaint {
		t.Fatalf("routine browser repaint must not broadcast DomainPlugins: plugins %d->%d hostRepaint %d->%d",
			basePlugins, pluginsSig.Peek(), baseHostRepaint, host.repaintCalls.Load())
	}

	// 6. 插件热停用仍必须经 host.RequestRepaint 通知 kit.DomainPlugins，保障插件全局状态同步。
	if err := p.Deactivate(context.Background()); err != nil {
		t.Fatalf("Deactivate failed: %v", err)
	}
	if host.repaintCalls.Load() <= baseHostRepaint || pluginsSig.Peek() <= basePlugins {
		t.Fatalf("Deactivate must still notify DomainPlugins: hostRepaint %d->%d plugins %d->%d",
			baseHostRepaint, host.repaintCalls.Load(), basePlugins, pluginsSig.Peek())
	}
}

func TestOnPageTitleUpdatedRefreshesPopoutWindowWithoutDomainPlugins(t *testing.T) {
	a, p, host := newSignalTestPlugin(t)

	target, err := domain.ResolveTarget("https://example.com/popout", domain.PolicyOptions{})
	if err != nil {
		t.Fatalf("ResolveTarget: %v", err)
	}
	tab, _, err := p.mgr.OpenTab(context.Background(), "sess-sig-1", target, true, false)
	if err != nil {
		t.Fatalf("OpenTab: %v", err)
	}
	page := newMyGoPage(p.driver, "sess-sig-1", tab.ID, nil, target.URL, "Initial", domain.PolicyOptions{})

	panelSig := a.Signals.Signal(kit.DomainPanel)
	pluginsSig := a.Signals.Signal(kit.DomainPlugins)

	// 1. 主窗面板关闭且无弹出窗时，标题变更只更新内部状态，不触发 DomainPanel 或 DomainPlugins。
	a.Panels.PanelOpen = false
	basePanel := panelSig.Peek()
	basePlugins := pluginsSig.Peek()
	if !page.applyTitleUpdate("Hidden Title") {
		t.Fatal("expected title update while panel closed")
	}
	if panelSig.Peek() != basePanel || pluginsSig.Peek() != basePlugins {
		t.Fatalf("closed panel without popout should not notify DomainPanel/DomainPlugins: panel %d->%d plugins %d->%d",
			basePanel, panelSig.Peek(), basePlugins, pluginsSig.Peek())
	}

	// 2. 存在同会话独立弹出窗时，激活标签标题变更必须触发 DomainPanel 刷新弹出窗标题，且仍不触发 DomainPlugins。
	a.Panels.PanelWindows = []*state.PanelPopoutWindow{{
		Id:             9,
		OwnerSessionID: "sess-sig-1",
		Tab: &state.PanelTab{
			Id:    9,
			Kind:  state.PanelTabKind(domain.PanelKind),
			Title: "Old Popout",
		},
	}}
	if !page.applyTitleUpdate("Live Popout Title") {
		t.Fatal("expected title update for popout window")
	}
	if panelSig.Peek() != basePanel+1 {
		t.Fatalf("expected popout active tab title change to notify DomainPanel: got %d want %d", panelSig.Peek(), basePanel+1)
	}
	if pluginsSig.Peek() != basePlugins || host.repaintCalls.Load() != 0 {
		t.Fatalf("popout title update must not notify DomainPlugins: plugins %d->%d hostRepaint=%d",
			basePlugins, pluginsSig.Peek(), host.repaintCalls.Load())
	}
}

func TestPreloadOverlayStopsAnimationsWhenHidden(t *testing.T) {
	css := browserPreloadOverlayJS

	// 1. 基础 .plume-thinking-dot 规则严禁挂无限 animation，必须默认 animation: none。
	baseDotRule := regexp.MustCompile(`(?s)(?:^|\n)\s*\.plume-thinking-dot\s*\{([^}]*)\}`)
	m := baseDotRule.FindStringSubmatch(css)
	if len(m) < 2 {
		t.Fatal("expected base .plume-thinking-dot CSS rule in preload_overlay.js")
	}
	if !strings.Contains(m[1], "animation: none") || strings.Contains(m[1], "infinite") {
		t.Fatalf("base .plume-thinking-dot rule must keep animation disabled when hidden, got:\n%s", m[1])
	}

	// 2. plumeDotPulse 无限动画只能挂在 .plume-cursor.visible.thinking .plume-thinking-dot 可见思考态。
	activeDotRule := regexp.MustCompile(`(?s)\.plume-cursor\.visible\.thinking\s+\.plume-thinking-dot\s*\{([^}]*)\}`)
	am := activeDotRule.FindStringSubmatch(css)
	if len(am) < 2 || !strings.Contains(am[1], "plumeDotPulse") || !strings.Contains(am[1], "infinite") {
		t.Fatalf("expected plumeDotPulse animation scoped to .plume-cursor.visible.thinking .plume-thinking-dot")
	}

	// 3. .plume-cursor 隐藏态必须 visibility: hidden 且不常驻 will-change: transform, opacity。
	baseCursorRule := regexp.MustCompile(`(?s)(?:^|\n)\s*\.plume-cursor\s*\{([^}]*)\}`)
	cm := baseCursorRule.FindStringSubmatch(css)
	if len(cm) < 2 {
		t.Fatal("expected base .plume-cursor CSS rule in preload_overlay.js")
	}
	if !strings.Contains(cm[1], "visibility: hidden") || strings.Contains(cm[1], "will-change: transform") {
		t.Fatalf("hidden .plume-cursor must set visibility: hidden and avoid permanent will-change layer, got:\n%s", cm[1])
	}
	visibleCursorRule := regexp.MustCompile(`(?s)\.plume-cursor\.visible\s*\{([^}]*)\}`)
	vcm := visibleCursorRule.FindStringSubmatch(css)
	if len(vcm) < 2 || !strings.Contains(vcm[1], "visibility: visible") {
		t.Fatalf("expected .plume-cursor.visible to restore visibility: visible")
	}

	// 4. prefers-reduced-motion 须覆盖高优先级 .plume-cursor.visible.thinking .plume-thinking-dot。
	if !strings.Contains(css, ".plume-cursor.visible.thinking .plume-thinking-dot { animation: none;") {
		t.Fatal("prefers-reduced-motion must disable animation on .plume-cursor.visible.thinking .plume-thinking-dot")
	}

	// 5. 未挂载遮罩时收到 unlocked 不应懒创建 Shadow DOM，隐藏时应统一调用 stopCursorMotion 清理 rAF/定时器。
	if !strings.Contains(css, "if (!on && !hostEl)") || !strings.Contains(css, "function stopCursorMotion()") {
		t.Fatal("preload_overlay.js must short-circuit unlocked state before DOM creation and clear motion timers on hide")
	}
}
