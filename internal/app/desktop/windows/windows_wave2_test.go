package windows

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/prefs"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type stubSessionToolbarPlugin struct {
	clickedSID string
}

func (p *stubSessionToolbarPlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             "plume.test-session-toolbar",
		Version:        "1.0.0",
		DefaultEnabled: true,
		CanDisable:     true,
	}
}
func (p *stubSessionToolbarPlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *stubSessionToolbarPlugin) Deactivate(context.Context) error        { return nil }
func (p *stubSessionToolbarPlugin) BuildSessionToolbar(c *ui.Context, pal theme.Palette, _ locales.Messages, sessionID string) {
	btn := ui.ButtonBase(c.Key("stub-toolbar-"+sessionID)).Size(26, 26).Center().Label("插件工具按钮")
	btn.Children(func() {
		ui.Icon(c, icons.Sparkles).Size(13, 13).TextColor(pal.Ink)
	})
	btn.OnClick(func() { p.clickedSID = sessionID })
}

func TestSessionPanelPersistenceIsolatesWidthWithoutTouchingGlobalPref(t *testing.T) {
	dir := t.TempDir()
	pw := prefs.NewWriter(dir, nil)
	t.Cleanup(pw.Close)

	a := &state.App{
		CurrentID:        "s-a",
		PanelOpen:        true,
		ActivePanelTabID: 1,
		PanelTabs:        []*state.PanelTab{{Id: 1, Kind: state.PanelSkinStudio}},
		Prefs: state.Preferences{
			PanelWidth: 420,
		},
		SessionPanels: map[string]*state.SessionPanelState{
			"s-a": {Open: true, Width: 510},
		},
		HostBridgeState: state.HostBridgeState{
			PrefsWriter: pw,
		},
	}
	a.Bus.ResetPanelHeaderTransient = func() {}

	// 1. 持久化会话 A：写入 PanelSessions["s-a"].Width = 510，不改动全局 Prefs.PanelWidth。
	SyncCurrentSessionPanelPersistence(a)
	if a.Prefs.PanelSessions["s-a"].Width != 510 {
		t.Fatalf("会话 A 持久化宽度应为 510，实际=%v", a.Prefs.PanelSessions["s-a"].Width)
	}
	if a.Prefs.PanelWidth != 420 {
		t.Fatalf("持久化会话 A 不得改写全局 Prefs.PanelWidth，实际=%v", a.Prefs.PanelWidth)
	}

	// 2. 切到未拖过的会话 B 再切回 A：模拟重启清空 SessionPanels，从 PanelSessions 恢复。
	a.SessionPanels = map[string]*state.SessionPanelState{}
	a.CurrentID = "s-b"
	RestoreSessionPanelState(a, "s-b")
	if stB := a.SessionPanels["s-b"]; stB != nil && stB.Width != 0 {
		t.Fatalf("未拖过宽度的会话 B 恢复后宽度应为 0（动态 40%%），实际=%v", stB.Width)
	}
	a.CurrentID = "s-a"
	RestoreSessionPanelState(a, "s-a")
	if a.SessionPanels["s-a"] == nil || a.SessionPanels["s-a"].Width != 510 {
		t.Fatalf("恢复会话 A 应严格还原自身宽度 510，实际=%+v", a.SessionPanels["s-a"])
	}
	if a.Prefs.PanelWidth != 420 {
		t.Fatalf("恢复会话面板不得反向污染全局 Prefs.PanelWidth，实际=%v", a.Prefs.PanelWidth)
	}
}

func TestSessionWindowHeaderRendersPluginToolbarSlotAndModeAppearance(t *testing.T) {
	reg := stateplugins.NewRegistry()
	plug := &stubSessionToolbarPlugin{}
	if err := reg.Register(plug); err != nil {
		t.Fatal(err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })

	lightContrast, darkContrast := 0.30, 0.85
	darkTarget := false
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s-pop", Title: "独立窗会话", MessageCount: 1},
		},
		Prefs: state.Preferences{
			LightAccentColor: "#1F9D6B",
			DarkAccentColor:  "#3ECF8E",
			LightUIFont:      "SF Pro Text",
			DarkUIFont:       "JetBrains Sans",
			LightContrast:    &lightContrast,
			DarkContrast:     &darkContrast,
			ReduceMotion:     "on",
		},
		AgentRuntime: state.AgentRuntimeState{Plugins: reg},
	}
	a.Bus.ResolvedDarkTarget = func(*ui.Context) bool { return darkTarget }
	a.Bus.EffectiveDarkTarget = func(*ui.Context) bool { return darkTarget }
	a.Bus.ActiveSkinOverride = func() *theme.SkinOverride { return nil }
	a.Bus.SessionTitleByID = func(string) string { return "独立窗会话" }

	sw := &state.SessionPopoutWindow{SessionID: "s-pop"}
	var lightPal, darkPal theme.Palette
	var lightFont, darkFont string
	tester := ui.NewTester(func(c *ui.Context) {
		pal, font := (&view{App: a}).resolvedWindowPaletteAndFont(c)
		if !darkTarget {
			lightPal, lightFont = pal, font
		} else {
			darkPal, darkFont = pal, font
		}
		BuildSessionWindowView(a, c, sw)
	}, 780, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 1. 独立会话窗口标题栏渲染插件会话工具栏扩展按钮与环境卡片开关。
	if _, ok := tester.Find("插件工具按钮"); !ok {
		t.Fatalf("独立会话窗口标题栏应渲染插件会话工具栏按钮，all=%+v", tester.AccessAll())
	}
	if err := tester.Click("插件工具按钮"); err != nil {
		t.Fatalf("点击插件工具栏按钮失败: %v", err)
	}
	if plug.clickedSID != "s-pop" {
		t.Fatalf("插件会话工具栏按钮应收到当前窗口会话 ID s-pop，实际=%q", plug.clickedSID)
	}
	if _, ok := tester.Find(locales.In("zh-Hans").EnvToggleLabel()); !ok {
		t.Fatalf("独立会话窗口标题栏应保留环境卡片开关，all=%+v", tester.AccessAll())
	}

	// 2. 切换深色模式验证浅/深独立外观访问器（强调色、UI 字体、对比度）均独立生效。
	darkTarget = true
	tester.Frame()
	if lightFont != "SF Pro Text" || darkFont != "JetBrains Sans" {
		t.Fatalf("独立会话窗应分别消费浅/深独立 UI 字体栈：light=%q dark=%q", lightFont, darkFont)
	}
	if lightPal.Accent != ui.Hex("#1F9D6B") || darkPal.Accent != ui.Hex("#3ECF8E") {
		t.Fatalf("独立会话窗应分别消费浅/深独立强调色：light=%v dark=%v", lightPal.Accent, darkPal.Accent)
	}
}
