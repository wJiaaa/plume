// windows_panel_popout_test.go 验证 L4-03/08/11/13/L3-11：弹出窗 DocWebView 重置、SkinStudio 弹窗、插件浮层/快捷键、独立窗背景层与 ShiftHeld。
package windows

import (
	"context"
	"runtime"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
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
func (p *stubPopoutPlugin) InterceptClosePanelTab(*ui.Context, int, string, func(*ui.Context)) bool {
	return false
}
func (p *stubPopoutPlugin) BuildPanelTabOverlay(*ui.Context, theme.Palette, locales.Messages) {
	p.overlayBuilt++
}
func (p *stubPopoutPlugin) CmdKEntries(string, locales.Messages) []stateplugins.PluginCmdKEntry {
	return nil
}
func (p *stubPopoutPlugin) SlashCommands(locales.Messages) []commands.Entry { return nil }
func (p *stubPopoutPlugin) HandleGlobalShortcut(c *ui.Context, sid string) bool {
	mod := ui.Cmd
	if runtime.GOOS != "darwin" {
		mod = ui.Ctrl
	}
	if c.Shortcut(mod, ui.KeyT) {
		p.shortcutHit++
		p.shortcutSID = sid
		return true
	}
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

func TestPanelPopoutViewMountsSkinDialogsOverlaysAndShortcuts(t *testing.T) {
	reg := stateplugins.NewRegistry()
	plug := &stubPopoutPlugin{}
	if err := reg.Register(plug); err != nil {
		t.Fatal(err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })

	skinDialogsBuilt := 0
	a := &state.App{
		CurrentID: "sess-main",
		AgentRuntime: state.AgentRuntimeState{
			Plugins: reg,
		},
		Bus: state.Bus{
			PanelTabIcon:               func(*state.PanelTab) *ui.SVG { return icons.Palette },
			PanelTabLabelFor:           func(*state.PanelTab, locales.Messages) string { return "换肤工坊" },
			PanelTabHasGitDialog:       func(*state.PanelTab) bool { return false },
			BuildSinglePanelTabContent: func(c *ui.Context, _ *state.PanelTab, _ theme.Palette, _ float32) { ui.Box(c).Fill() },
			BuildSkinStudioDialogs:     func(*ui.Context, theme.Palette) { skinDialogsBuilt++ },
		},
	}

	pw := &state.PanelPopoutWindow{
		Id:             7,
		OwnerSessionID: "sess-pop",
		Tab:            &state.PanelTab{Id: 11, Kind: state.PanelSkinStudio},
		Win:            &stubPanelPopoutWin{focused: true},
	}
	a.PanelWindows = []*state.PanelPopoutWindow{pw}

	v := &view{App: a}
	tester := ui.NewTester(func(c *ui.Context) {
		v.buildPanelWindowView(c, pw)
	}, 720, 560)
	tester.Frame()

	if skinDialogsBuilt == 0 {
		t.Fatal("PanelSkinStudio 弹出窗必须通过 Bus.BuildSkinStudioDialogs 挂载换肤模态框")
	}
	if plug.overlayBuilt == 0 {
		t.Fatal("独立面板弹出窗必须挂接 BuildPanelTabOverlays")
	}

	mod := ui.Cmd
	if runtime.GOOS != "darwin" {
		mod = ui.Ctrl
	}
	tester.Key(mod, ui.KeyT)
	tester.Frame()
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
		Bus: state.Bus{
			SessionTitleByID: func(string) string { return "独立窗会话" },
			BuildBackdropLayer: func(_ *ui.Context, _ theme.Palette, scope string) {
				scopes = append(scopes, scope)
			},
			BuildComposerFor: func(c *ui.Context, _ theme.Palette, _ *state.ChatPane) {
				ui.Box(c.Key("stub-composer")).Height(40).FillWidth()
			},
		},
	}
	sw := &state.SessionPopoutWindow{
		SessionID: "s-pop",
		Win:       &stubPanelPopoutWin{focused: true},
	}
	v := &view{App: a}
	tester := ui.NewTester(func(c *ui.Context) {
		v.buildSessionWindowView(c, sw)
	}, 780, 640)
	tester.Frame()

	if len(scopes) < 2 || scopes[0] != "outer" || scopes[1] != "in_chat" {
		t.Fatalf("独立会话窗应先挂 outer 再挂底层 in_chat 背景层，got=%v", scopes)
	}

	tester.ClickAtWith(ui.Shift, 200, 200)
	tester.Frame()
	if !a.ShiftHeld {
		t.Fatal("独立会话窗按住 Shift 点击后应同步更新 a.ShiftHeld = true")
	}
	tester.ClickAtWith(0, 200, 200)
	tester.Frame()
	if a.ShiftHeld {
		t.Fatal("独立会话窗释放 Shift 后应重置 a.ShiftHeld = false")
	}
}
