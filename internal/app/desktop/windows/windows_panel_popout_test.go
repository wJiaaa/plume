// windows_panel_popout_test.go 验证 L4-03/08/11/13/L3-11：弹出窗 DocWebView 重置、SkinStudio 弹窗、插件浮层/快捷键、独立窗背景层与 ShiftHeld。
package windows

import (
	"context"
	"runtime"
	"testing"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/bridge"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

type stubPopoutPlugin struct {
	overlayBuilt int
	shortcutHit  int
	shortcutSID  string
}

func (p *stubPopoutPlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             "plume.test-popout-browser",
		Version:        "1.0.0",
		DefaultEnabled: true,
		CanDisable:     true,
	}
}
func (p *stubPopoutPlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *stubPopoutPlugin) Deactivate(context.Context) error        { return nil }
func (p *stubPopoutPlugin) InterceptClosePanelTab(int, string, func()) bool {
	return false
}
func (p *stubPopoutPlugin) BuildPanelTabOverlay(locales.Messages) {
	p.overlayBuilt++
}
func (p *stubPopoutPlugin) CmdKEntries(string, locales.Messages) []stateplugins.PluginCmdKEntry {
	return nil
}
func (p *stubPopoutPlugin) SlashCommands(locales.Messages) []commands.Entry { return nil }
func (p *stubPopoutPlugin) HandleGlobalShortcut(sid string) bool {
	mod := ui.Cmd
	if runtime.GOOS != "darwin" {
		mod = ui.Ctrl
	}
	ui.Shortcut(mod, ui.KeyT, func() {
		p.shortcutHit++
		p.shortcutSID = sid
	})
	return false
}

type stubPanelPopoutWin struct {
	focused bool
	closed  bool
}

func (w *stubPanelPopoutWin) Focus()              {}
func (w *stubPanelPopoutWin) IsFocused() bool     { return w.focused }
func (w *stubPanelPopoutWin) Close()              { w.closed = true }
func (w *stubPanelPopoutWin) SetAlwaysOnTop(bool) {}
func (w *stubPanelPopoutWin) Update(fn func()) {
	if fn != nil {
		fn()
	}
}
func (w *stubPanelPopoutWin) Bounds() mygo.Rectangle                { return mygo.Rectangle{} }
func (w *stubPanelPopoutWin) OnClose(func(*mygo.CloseEvent)) func() { return func() {} }
func (w *stubPanelPopoutWin) OnClosed(func()) func()                { return func() {} }

func TestResetPreviewPopoutStateClearsDocWebViewFailed(t *testing.T) {
	st := &state.PreviewPanelState{
		PdfWebViewFailed: true,
		DocWebViewFailed: true,
		TreePopoverOpen:  true,
		NewWebView:       func(mygo.WebViewOptions) (*mygo.WebView, error) { return nil, nil },
	}
	resetPreviewPopoutState(st)
	if st.DocWebViewFailed || st.PdfWebViewFailed || st.NewWebView != nil || st.TreePopoverOpen {
		t.Fatalf("resetPreviewPopoutState 未完整重置状态：%+v", st)
	}
}

func TestPanelPopoutViewMountsOverlaysAndShortcuts(t *testing.T) {
	reg := stateplugins.NewRegistry()
	plug := &stubPopoutPlugin{}
	if err := reg.Register(plug); err != nil {
		t.Fatal(err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })

	a := &state.App{
		CurrentID: "sess-main",
		RT:        &state.Runtime{Ext: &state.ExtensionHub{Plugins: reg}},
	}
	h := &Host{
		PanelPopoutMetaHost: PanelPopoutMetaHost{
			PanelTabIcon:         func(*state.PanelTab) *ui.SVG { return icons.Folder },
			PanelTabLabel:        func(*state.PanelTab, locales.Messages) string { return "项目文件" },
			PanelTabHasGitDialog: func(*state.PanelTab) bool { return false },
			BuildSinglePanelTabContent: func(_ *state.PanelTab, _ float32) {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
			},
		},
	}

	pw := &state.PanelPopoutWindow{
		Id:             7,
		OwnerSessionID: "sess-pop",
		Tab:            &state.PanelTab{Id: 11, Kind: state.PanelFiles},
		Win:            &stubPanelPopoutWin{focused: true},
	}
	a.Panels.PanelWindows = []*state.PanelPopoutWindow{pw}

	v := &view{App: a, host: h}
	tester := ui.NewTester(func() {
		v.buildPanelWindowView(pw)
	}, 720, 560)
	tester.Frame()
	assertReactiveClean(t, tester)

	if plug.overlayBuilt == 0 {
		t.Fatal("独立面板弹出窗必须挂接 BuildPanelTabOverlays")
	}

	mod := ui.Cmd
	if runtime.GOOS != "darwin" {
		mod = ui.Ctrl
	}
	tester.Key(mod, ui.KeyT)
	tester.Frame()
	assertReactiveClean(t, tester)
	if plug.shortcutHit != 1 || plug.shortcutSID != "sess-pop" {
		t.Fatalf("弹出面板窗应派发全局快捷键给插件并传入 OwnerSessionID，got hit=%d sid=%q", plug.shortcutHit, plug.shortcutSID)
	}
}

func TestSessionPopoutViewBackdropAndShiftHeld(t *testing.T) {
	var scopes []string
	a := &state.App{
		CurrentID: "s-pop",
		Views: map[string]*state.SessionView{
			"s-pop": {Id: "s-pop", Messages: []*state.ChatMessage{{Id: 1, Mine: true, Text: "hi", Done: true}}},
		},
	}
	h := &Host{
		WindowChromeHost: WindowChromeHost{
			BuildBackdropLayer: func(scope string) {
				scopes = append(scopes, scope)
			},
		},
		SessionPopoutHost: SessionPopoutHost{
			SessionTitleByID: func(string) string { return "独立窗会话" },
			BuildComposerFor: func(_ *state.ChatPane) {
				ui.Box().Key("stub-composer").Style(s.Height(40), s.Width(s.Fill))
			},
		},
	}
	sw := &state.SessionPopoutWindow{
		SessionID: "s-pop",
		Win:       &stubPanelPopoutWin{focused: true},
	}
	v := &view{App: a, host: h}
	tester := ui.NewTester(func() {
		v.buildSessionWindowView(sw)
	}, 780, 640)
	tester.Frame()
	assertReactiveClean(t, tester)

	if len(scopes) < 2 || scopes[0] != "outer" || scopes[1] != "in_chat" {
		t.Fatalf("独立会话窗应先挂 outer 再挂底层 in_chat 背景层，got=%v", scopes)
	}

	tester.HoldModifiers(ui.Shift)
	tester.ClickAt(ui.Point{X: 200, Y: 200})
	tester.Frame()
	if !a.Overlays.ShiftHeld {
		t.Fatal("独立会话窗按住 Shift 点击后应同步更新 a.Overlays.ShiftHeld = true")
	}
	tester.HoldModifiers(0)
	tester.ClickAt(ui.Point{X: 200, Y: 200})
	tester.Frame()
	if a.Overlays.ShiftHeld {
		t.Fatal("独立会话窗释放 Shift 后应重置 a.Overlays.ShiftHeld = false")
	}
	assertReactiveClean(t, tester)
}

type stubPanelSpecPlugin struct {
	id    string
	specs []stateplugins.PluginPanelSpec
}

func (p *stubPanelSpecPlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{ID: p.id, Version: "1.0.0", DefaultEnabled: true, CanDisable: true}
}
func (p *stubPanelSpecPlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *stubPanelSpecPlugin) Deactivate(context.Context) error        { return nil }
func (p *stubPanelSpecPlugin) PanelSpecs(locales.Messages) []stateplugins.PluginPanelSpec {
	return p.specs
}
func (p *stubPanelSpecPlugin) BuildPanelBody(locales.Messages, stateplugins.PanelBodyReq) {
}
func (p *stubPanelSpecPlugin) CleanupPanelTab(int, string)          {}
func (p *stubPanelSpecPlugin) PanelConsumesEscape(int, string) bool { return false }

func TestDockPanelWindowDedupesSingletonPluginPanels(t *testing.T) {
	// R2-L4-01: 停靠收回主窗时，插件非多实例面板 (Multiple == false) 必须同步去重清理主窗已有同类标签；
	// Multiple == true 的插件多实例面板则保留两个标签。
	reg := stateplugins.NewRegistry()
	plug := &stubPanelSpecPlugin{
		id: "plume.test-dock-dedupe",
		specs: []stateplugins.PluginPanelSpec{
			{Kind: "test-singleton-plugin", Title: "Single", Multiple: false},
			{Kind: "test-multi-plugin", Title: "Multi", Multiple: true},
		},
	}
	if err := reg.Register(plug); err != nil {
		t.Fatal(err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })
	if err := reg.ActivateAll(func(string) stateplugins.HostContext { return nil }); err != nil {
		t.Fatal(err)
	}

	var cleaned []int
	a := &state.App{
		CurrentID: "s1",
		RT:        &state.Runtime{Ext: &state.ExtensionHub{Plugins: reg}},
		Panels: state.PanelHostState{
			PanelOpen: true,
		},
	}
	h := &Host{
		WindowChromeHost: WindowChromeHost{
			Bridge: &bridge.Host{
				HasSkinStudioDialog:     func() bool { return false },
				HasMainGitDialog:        func() bool { return false },
				HasSettingsChildOverlay: func() bool { return false },
			},
		},
		SessionPopoutHost: SessionPopoutHost{
			OpenSession: func(string) {},
		},
		PanelPopoutMetaHost: PanelPopoutMetaHost{
			CleanupPanelTab: func(tab *state.PanelTab) {
				if tab != nil {
					cleaned = append(cleaned, tab.Id)
				}
			},
		},
	}

	// 1. Multiple == false：主窗已存在 dupTab(Id=2)，停靠 popTab(Id=1) 必须清理 dupTab，仅保留 popTab。
	popSingle := &state.PanelTab{Id: 1, Kind: "test-singleton-plugin"}
	dupSingle := &state.PanelTab{Id: 2, Kind: "test-singleton-plugin"}
	a.Panels.PanelTabs = []*state.PanelTab{dupSingle}
	pwSingle := &state.PanelPopoutWindow{
		Id:             1,
		OwnerSessionID: "s1",
		Tab:            popSingle,
		Win:            &stubPanelPopoutWin{},
	}
	a.Panels.PanelWindows = []*state.PanelPopoutWindow{pwSingle}

	DockPanelWindow(a, h, pwSingle)
	if len(a.Panels.PanelTabs) != 1 || a.Panels.PanelTabs[0].Id != 1 {
		t.Fatalf("非多实例插件面板停靠后应去重仅保留收回标签：got=%+v", a.Panels.PanelTabs)
	}
	if len(cleaned) != 1 || cleaned[0] != 2 {
		t.Fatalf("非多实例插件面板停靠去重时应清理旧重复标签 Id=2：cleaned=%v", cleaned)
	}

	// 2. Multiple == true：主窗已存在 existingMulti(Id=20)，停靠 popMulti(Id=10) 必须保留两者。
	cleaned = nil
	popMulti := &state.PanelTab{Id: 10, Kind: "test-multi-plugin"}
	existingMulti := &state.PanelTab{Id: 20, Kind: "test-multi-plugin"}
	a.Panels.PanelTabs = []*state.PanelTab{existingMulti}
	pwMulti := &state.PanelPopoutWindow{
		Id:             2,
		OwnerSessionID: "s1",
		Tab:            popMulti,
		Win:            &stubPanelPopoutWin{},
	}
	a.Panels.PanelWindows = []*state.PanelPopoutWindow{pwMulti}

	DockPanelWindow(a, h, pwMulti)
	if len(a.Panels.PanelTabs) != 2 || len(cleaned) != 0 {
		t.Fatalf("多实例插件面板停靠不应去重或清理已有标签：tabs=%d cleaned=%v", len(a.Panels.PanelTabs), cleaned)
	}
}
