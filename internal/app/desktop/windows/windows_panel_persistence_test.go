package windows

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/overlays"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/prefs"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func assertReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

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
func (p *stubSessionToolbarPlugin) BuildSessionToolbar(_ locales.Messages, sessionID string) {
	btn := ui.ButtonBase().Key("stub-toolbar-"+sessionID).Style(
		s.Width(26), s.Height(26), s.Align(s.Center), s.Justify(s.Center),
	).Label("插件工具按钮")
	btn.Children(func() {
		ui.Icon(icons.Sparkles).Style(s.Width(13), s.Height(13), s.TextColor(theme.Color(func(cur theme.Palette) s.Color { return cur.Ink })))
	})
	btn.OnClick(func() { p.clickedSID = sessionID })
}

func TestSessionPanelPersistenceIsolatesWidthWithoutTouchingGlobalPref(t *testing.T) {
	dir := t.TempDir()
	pw := prefs.NewWriter(dir, nil)
	t.Cleanup(pw.Close)

	a := &state.App{
		CurrentID: "s-a",
		Prefs: state.Preferences{
			PanelWidth: 420,
		},
		Panels: state.PanelHostState{
			PanelOpen:        true,
			ActivePanelTabID: 1,
			PanelTabs:        []*state.PanelTab{{Id: 1, Kind: state.PanelGit, Git: &state.GitPanelState{Cwd: dir}}},
			SessionPanels: map[string]*state.SessionPanelState{
				"s-a": {Open: true, Width: 510},
			},
		},
		RT: &state.Runtime{
			Data: &state.DataHub{PrefsWriter: pw},
		},
	}
	h := &Host{
		PanelPopoutMetaHost: PanelPopoutMetaHost{
			ResetPanelHeaderTransient: func() {},
		},
	}

	// 1. 持久化会话 A：写入 PanelSessions["s-a"].Width = 510，不改动全局 Prefs.PanelWidth。
	SyncCurrentSessionPanelPersistence(a)
	if a.Prefs.PanelSessions["s-a"].Width != 510 {
		t.Fatalf("会话 A 持久化宽度应为 510，实际=%v", a.Prefs.PanelSessions["s-a"].Width)
	}
	if a.Prefs.PanelWidth != 420 {
		t.Fatalf("持久化会话 A 不得改写全局 Prefs.PanelWidth，实际=%v", a.Prefs.PanelWidth)
	}

	// 2. 切到未拖过的会话 B 再切回 A：模拟重启清空 SessionPanels，从 PanelSessions 恢复。
	a.Panels.SessionPanels = map[string]*state.SessionPanelState{}
	a.CurrentID = "s-b"
	RestoreSessionPanelState(a, h, "s-b")
	if stB := a.Panels.SessionPanels["s-b"]; stB != nil && stB.Width != 0 {
		t.Fatalf("未拖过宽度的会话 B 恢复后宽度应为 0（动态 40%%），实际=%v", stB.Width)
	}
	a.CurrentID = "s-a"
	RestoreSessionPanelState(a, h, "s-a")
	if a.Panels.SessionPanels["s-a"] == nil || a.Panels.SessionPanels["s-a"].Width != 510 {
		t.Fatalf("恢复会话 A 应严格还原自身宽度 510，实际=%+v", a.Panels.SessionPanels["s-a"])
	}
	if a.Prefs.PanelWidth != 420 {
		t.Fatalf("恢复会话面板不得反向污染全局 Prefs.PanelWidth，实际=%v", a.Prefs.PanelWidth)
	}

	// 3. 旧版持久化残留的 skin-studio 面板标签应静默忽略，不产生损坏标签也不强行展开空面板。
	a.Prefs.PanelSessions["s-legacy"] = state.SavedPanelState{
		Open: true,
		Tabs: []state.SavedPanelTab{{Kind: "skin-studio"}},
	}
	a.CurrentID = "s-legacy"
	RestoreSessionPanelState(a, h, "s-legacy")
	if a.Panels.PanelOpen || len(a.Panels.PanelTabs) != 0 {
		t.Fatalf("旧版 skin-studio 面板记录应被安全跳过，实际 open=%v tabs=%d", a.Panels.PanelOpen, len(a.Panels.PanelTabs))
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
		RT: &state.Runtime{Ext: &state.ExtensionHub{Plugins: reg}},
	}
	h := &Host{
		WindowChromeHost: WindowChromeHost{
			ResolvedDarkTarget:  func() bool { return darkTarget },
			EffectiveDarkTarget: func() bool { return darkTarget },
			ActiveSkinOverride:  func() *theme.SkinOverride { return nil },
		},
		SessionPopoutHost: SessionPopoutHost{
			SessionTitleByID: func(string) string { return "独立窗会话" },
		},
	}

	sw := &state.SessionPopoutWindow{SessionID: "s-pop"}
	a.Panels.SessionWindows = map[string]*state.SessionPopoutWindow{"s-pop": sw}
	v := &view{App: a, host: h}
	lightPal, lightFont := v.resolvedWindowPaletteAndFont()

	tester := ui.NewTester(func() {
		BuildSessionWindowView(a, h, sw)
	}, 780, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	assertReactiveClean(t, tester)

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
	a.Signals.Notify(kit.DomainTheme)
	tester.Frame()
	assertReactiveClean(t, tester)
	darkPal, darkFont := v.resolvedWindowPaletteAndFont()
	if lightFont != "SF Pro Text" || darkFont != "JetBrains Sans" {
		t.Fatalf("独立会话窗应分别消费浅/深独立 UI 字体栈：light=%q dark=%q", lightFont, darkFont)
	}
	if lightPal.Accent != s.Hex("#1F9D6B") || darkPal.Accent != s.Hex("#3ECF8E") {
		t.Fatalf("独立会话窗应分别消费浅/深独立强调色：light=%v dark=%v", lightPal.Accent, darkPal.Accent)
	}
}

func TestPanelPopoutWindowOwnsMarkdownImageLightboxAndCleansUpOnClose(t *testing.T) {
	docDir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			img.Set(x, y, color.RGBA{R: 60, G: 140, B: 230, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(docDir, "diagram.png")
	if err := os.WriteFile(imgPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	a := &state.App{
		Prefs: state.Preferences{ReduceMotion: "on"},
	}
	pw := &state.PanelPopoutWindow{
		Id:             7,
		OwnerSessionID: "s1",
		Tab: &state.PanelTab{
			Id:      11,
			Kind:    state.PanelPreview,
			Preview: &state.PreviewPanelState{Path: filepath.Join(docDir, "README.md")},
		},
	}
	a.Panels.PanelWindows = []*state.PanelPopoutWindow{pw}

	h := &Host{
		PanelPopoutMetaHost: PanelPopoutMetaHost{
			PanelTabIcon:         func(*state.PanelTab) *ui.SVG { return icons.FileText },
			PanelTabLabel:        func(*state.PanelTab, locales.Messages) string { return "README.md" },
			PanelTabHasGitDialog: func(*state.PanelTab) bool { return false },
			CleanupPanelTab:      func(*state.PanelTab) {},
			BuildSinglePanelTabContent: func(_ *state.PanelTab, _ float32) {
				btn := ui.ButtonBase().Key("preview-md-img").Style(s.Width(80), s.Height(40)).Label("预览图")
				btn.OnClick(func() {
					overlays.OpenSingleMarkdownImageLightbox(a, docDir, imgPath, "预览图")
				})
			},
		},
	}

	tester := ui.NewTester(func() {
		BuildPanelWindowView(a, h, pw)
	}, 720, 560)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	assertReactiveClean(t, tester)

	// 1. 在独立面板窗内点击预览图：灯箱必须归属该面板窗的 popout:panel:7，且主窗 IsPopoutPaneID 为 true 避免落到主窗。
	if err := tester.Click("预览图"); err != nil {
		t.Fatalf("点击独立面板窗内图片失败：%v", err)
	}
	tester.Frame()
	assertReactiveClean(t, tester)
	if a.Overlays.Lightbox.Active == nil {
		t.Fatal("独立面板窗点击图片应打开灯箱")
	}
	if a.Overlays.Lightbox.Active.PaneID != "popout:panel:7" {
		t.Fatalf("独立面板窗灯箱 PaneID 归属错误：got=%q want=%q", a.Overlays.Lightbox.Active.PaneID, "popout:panel:7")
	}
	if !a.IsPopoutPaneID(a.Overlays.Lightbox.Active.PaneID) {
		t.Fatalf("面板独立窗灯箱 PaneID 应被主窗识别为独立窗以防错渲染到主窗：%q", a.Overlays.Lightbox.Active.PaneID)
	}
	if _, ok := tester.Find(locales.In("zh-Hans").LightboxCloseLabel()); !ok {
		t.Fatalf("独立面板窗内应实际挂载灯箱关闭按钮，all=%+v", tester.AccessAll())
	}

	// 2. 关闭独立面板窗时应顺带清理归属该窗的灯箱。
	ClosePanelWindow(a, h, pw, true)
	if a.Overlays.Lightbox.Active != nil {
		t.Fatalf("关闭独立面板窗后不应残留归属该窗的灯箱：got=%+v", a.Overlays.Lightbox.Active)
	}
}
