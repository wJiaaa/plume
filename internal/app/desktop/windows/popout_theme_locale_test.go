// popout_theme_locale_test.go 验证独立面板窗与独立会话窗切换明暗与语言 0 重建、置顶钮不毁 Tooltip 与标题响应更新。
package windows

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func TestPanelPopoutZeroRebuildOnThemeLocaleAndPinStable(t *testing.T) {
	a := &state.App{
		CurrentID: "sess-main",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
	}
	a.Prefs.SetReduceMotion("on")

	darkTarget := false
	tabTitleZH := "文件树"
	tabTitleEN := "Files"
	tabIcon := icons.Folder
	bodyMounts := 0
	var bodyEl ui.Element

	h := &Host{Deps: Deps{
		WindowChromeHost: WindowChromeHost{
			ResolvedDarkTarget:  func() bool { return darkTarget },
			EffectiveDarkTarget: func() bool { return darkTarget },
		},
		PanelPopoutMetaHost: PanelPopoutMetaHost{
			PanelTabIcon:         func(statewf.PanelTabRef) *ui.SVG { return tabIcon },
			PanelTabHasGitDialog: func(int) bool { return false },
			PanelTabLabel: func(_ statewf.PanelTabRef, m locales.Messages) string {
				if m.WindowUnpin() == "Unpin" {
					return tabTitleEN
				}
				return tabTitleZH
			},
			BuildSinglePanelTabContent: func(_ *state.WindowScope, _ statewf.PanelTabRef, _ float32) {
				bodyMounts++
				ui.Box().Key("pw-body-probe").Ref(&bodyEl).Style(s.Width(s.Fill), s.Height(s.Fill))
			},
		},
	},
	}

	pw := &PanelPopoutWindow{
		ID:       42,
		WindowID: state.PanelWindowID(42),
		TabRef: statewf.PanelTabRef{
			ID:    1,
			Kind:  string(statewf.PanelFiles),
			Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(42), SessionID: "sess-main"},
		},
		Win: &stubPanelPopoutWin{focused: true},
	}

	tester := ui.NewTester(func() {
		BuildPanelWindowView(a, h, pw)
	}, 720, 560)
	tester.SetLocale("zh-Hans")
	tester.SetDark(false)
	tester.Frame()
	assertReactiveClean(t, tester)

	if bodyMounts != 1 {
		t.Fatalf("面板弹出窗首次挂载 bodyMounts 应为 1，got=%d", bodyMounts)
	}
	firstBody := bodyEl
	if !tester.HasText("文件树") {
		t.Fatalf("中文环境下应显示初始面板标题「文件树」，texts=%q", tester.Texts())
	}

	// 悬停触发置顶 Tooltip 后点击切换：若按钮被 ui.Dynamic 重建，新 nodeID 会丢失 dismissed 状态并在 800ms 后误重弹 Tooltip。
	zhPin := locales.In("zh-Hans").WindowPin()
	zhUnpin := locales.In("zh-Hans").WindowUnpin()
	pinInfoBefore, ok := findAccessByName(tester, zhPin)
	if !ok {
		t.Fatalf("应找到置顶按钮 %q，all=%+v", zhPin, tester.AccessAll())
	}
	tester.MoveTo(pinInfoBefore.Bounds.Center())
	tester.Advance(750 * time.Millisecond)
	tester.Frame()
	if !hasTooltipRole(tester) {
		t.Fatalf("悬停置顶按钮 750ms 后应显示 Tooltip，all=%+v", tester.AccessAll())
	}
	tester.ClickAt(pinInfoBefore.Bounds.Center())
	tester.Frame()
	if !pw.AlwaysOnTop {
		t.Fatal("点击置顶按钮后 pw.AlwaysOnTop 应切换为 true")
	}
	if _, ok := findAccessByName(tester, zhUnpin); !ok {
		t.Fatalf("置顶后按钮标签应实时更新为 %q，all=%+v", zhUnpin, tester.AccessAll())
	}
	// 鼠标仍停留在按钮上推进 800ms：稳定 nodeID 会保留 Tooltip.dismissed，不得重新弹出 Tooltip。
	tester.Advance(800 * time.Millisecond)
	tester.Frame()
	if hasTooltipRole(tester) {
		t.Fatalf("切换置顶态不得销毁重建置顶按钮（点击后停驻 800ms Tooltip 被重建误重弹）")
	}

	// 切换暗色主题与英文语言：主体子树 0 重建、标题与按钮标签实时更新。
	darkTarget = true
	a.Appearance.BumpSkin()
	tester.SetDark(true)
	tester.SetLocale("en")
	tester.Frame()

	if bodyMounts != 1 || bodyEl != firstBody {
		t.Fatalf("面板弹出窗切换明暗与语言不得重建子树：mounts=%d sameEl=%v", bodyMounts, bodyEl == firstBody)
	}
	if !tester.HasText("Files") {
		t.Fatalf("切换英文后标题应实时更新为 Files，texts=%q", tester.Texts())
	}
	if _, ok := findAccessByName(tester, locales.In("en").WindowUnpin()); !ok {
		t.Fatalf("切换英文后置顶按钮标签应更新为 %q", locales.In("en").WindowUnpin())
	}

	// TabMetaRev 变更刷新标签文字与图标而不重建整窗。
	tabTitleEN = "Git Changes"
	tabIcon = icons.GitBranch
	a.PanelSignals().BumpTabMeta()
	tester.Frame()
	if bodyMounts != 1 || !tester.HasText("Git Changes") {
		t.Fatalf("TabMetaRev 更新后应零重建刷新标题：mounts=%d texts=%q", bodyMounts, tester.Texts())
	}
	assertReactiveClean(t, tester)
}

func TestSessionPopoutZeroRebuildOnThemeLocaleAndPinStable(t *testing.T) {
	a := &state.App{
		CurrentID: "sess-pop",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
	}
	a.Prefs.SetReduceMotion("on")

	darkTarget := false
	sessTitle := "初始会话标题"
	paneMounts := 0
	var paneEl ui.Element

	h := &Host{Deps: Deps{
		WindowChromeHost: WindowChromeHost{
			ResolvedDarkTarget:  func() bool { return darkTarget },
			EffectiveDarkTarget: func() bool { return darkTarget },
		},
		SessionPopoutHost: SessionPopoutHost{
			SessionActions: &stubSessionActions{titleByID: func(string) string { return sessTitle }},
			BuildChatPaneFor: func(_ *state.WindowScope, _ *state.PaneScope) {
				paneMounts++
				ui.Box().Key("sw-pane-probe").Ref(&paneEl).Style(s.Grow(1), s.Height(s.Fill))
			},
		},
	},
	}

	sw := &state.SessionPopoutWindow{
		SessionID: "sess-pop",
		Win:       &stubPanelPopoutWin{focused: true},
	}

	tester := ui.NewTester(func() {
		BuildSessionWindowView(a, h, sw)
	}, 780, 640)
	tester.SetLocale("zh-Hans")
	tester.SetDark(false)
	tester.Frame()
	assertReactiveClean(t, tester)

	if paneMounts != 1 {
		t.Fatalf("会话弹出窗首次挂载 paneMounts 应为 1，got=%d", paneMounts)
	}
	firstPane := paneEl
	if !tester.HasText("初始会话标题") {
		t.Fatalf("应渲染初始会话标题，texts=%q", tester.Texts())
	}

	// 置顶按钮切换不得销毁重建 nodeID（点击后停驻 800ms 不得重弹 Tooltip）。
	zhPin := locales.In("zh-Hans").WindowPin()
	zhUnpin := locales.In("zh-Hans").WindowUnpin()
	pinBefore, ok := findAccessByName(tester, zhPin)
	if !ok {
		t.Fatalf("会话弹出窗应找到置顶按钮 %q", zhPin)
	}
	tester.MoveTo(pinBefore.Bounds.Center())
	tester.Advance(750 * time.Millisecond)
	tester.Frame()
	if !hasTooltipRole(tester) {
		t.Fatalf("会话窗悬停置顶按钮 750ms 后应显示 Tooltip")
	}
	tester.ClickAt(pinBefore.Bounds.Center())
	tester.Frame()
	if _, ok := findAccessByName(tester, zhUnpin); !ok {
		t.Fatalf("会话窗切换置顶后按钮标签应更新为 %q", zhUnpin)
	}
	tester.Advance(800 * time.Millisecond)
	tester.Frame()
	if hasTooltipRole(tester) {
		t.Fatalf("会话窗切换置顶不得销毁重建按钮导致 Tooltip 误重弹")
	}

	// 切换明暗与语言：0 重建，按钮文案即时更新。
	darkTarget = true
	a.Appearance.BumpSkin()
	tester.SetDark(true)
	tester.SetLocale("en")
	tester.Frame()
	if paneMounts != 1 || paneEl != firstPane {
		t.Fatalf("会话弹出窗切换明暗与语言不得重建聊天窗格：mounts=%d sameEl=%v", paneMounts, paneEl == firstPane)
	}
	if _, ok := findAccessByName(tester, locales.In("en").WindowOpenInMain()); !ok {
		t.Fatalf("切换英文后停靠回主窗按钮标签应更新为 %q", locales.In("en").WindowOpenInMain())
	}

	// SessionsRev 变更应实时更新会话标题且 0 重建。
	sessTitle = "Renamed Session"
	a.SidebarSignals().BumpSessions()
	tester.Frame()
	if paneMounts != 1 || !tester.HasText("Renamed Session") {
		t.Fatalf("SessionsRev 变更应实时更新标题且零重建：mounts=%d texts=%q", paneMounts, tester.Texts())
	}
	assertReactiveClean(t, tester)
}

func findAccessByName(tester *ui.Tester, name string) (ui.AccessInfo, bool) {
	for _, info := range tester.AccessAll() {
		if info.Name == name {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func hasTooltipRole(tester *ui.Tester) bool {
	for _, info := range tester.AccessAll() {
		if info.Role == ui.RoleTooltip {
			return true
		}
	}
	return false
}

type titleTrackingPopoutWin struct {
	stubPanelPopoutWin
	titles []string
}

func (w *titleTrackingPopoutWin) SetTitle(title string) {
	w.titles = append(w.titles, title)
}

func TestPopoutWindowOSTitleFollowsLocaleChange(t *testing.T) {
	a := &state.App{
		CurrentID:      "sess-title",
		Prefs:          prefs.NewStore(prefs.DefaultPreferences()),
		SessionWindows: map[string]*state.SessionPopoutWindow{},
	}
	a.Prefs.SetReduceMotion("on")

	panelWin := &titleTrackingPopoutWin{stubPanelPopoutWin: stubPanelPopoutWin{focused: true}}
	sessWin := &titleTrackingPopoutWin{stubPanelPopoutWin: stubPanelPopoutWin{focused: false}}
	pw := &PanelPopoutWindow{
		ID:       77,
		WindowID: state.PanelWindowID(77),
		TabRef: statewf.PanelTabRef{
			ID:    9,
			Kind:  string(statewf.PanelFiles),
			Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(77), SessionID: "sess-title"},
		},
		Win: panelWin,
	}
	a.SessionWindows["sess-title"] = &state.SessionPopoutWindow{
		SessionID: "sess-title",
		Win:       sessWin,
	}

	h := &Host{Deps: Deps{
		SessionPopoutHost: SessionPopoutHost{
			SessionActions: &stubSessionActions{titleByID: func(string) string { return "Demo Session" }},
		},
		PanelPopoutMetaHost: PanelPopoutMetaHost{
			PanelTabIcon:         func(statewf.PanelTabRef) *ui.SVG { return icons.Folder },
			PanelTabHasGitDialog: func(int) bool { return false },
			PanelTabLabel: func(_ statewf.PanelTabRef, m locales.Messages) string {
				return m.MenuProjectFiles()
			},
			BuildSinglePanelTabContent: func(_ *state.WindowScope, _ statewf.PanelTabRef, _ float32) {},
		},
	},
		panelWindows: []*PanelPopoutWindow{pw},
	}

	tt := ui.NewTester(func() {
		BuildPanelWindowView(a, h, pw)
	}, 720, 560)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.SetLocale("en")
	tt.Frame()

	wantEN := locales.In("en").MenuProjectFiles() + " — Plume"
	if len(panelWin.titles) == 0 || panelWin.titles[len(panelWin.titles)-1] != wantEN {
		t.Fatalf("切换英文后独立面板窗 OS 标题应更新为 %q，got=%v", wantEN, panelWin.titles)
	}

	RefreshPopoutWindowTitles(a, h, "zh-Hans")
	wantZH := locales.In("zh-Hans").MenuProjectFiles() + " — Plume"
	if panelWin.titles[len(panelWin.titles)-1] != wantZH {
		t.Fatalf("RefreshPopoutWindowTitles 后独立面板窗 OS 标题应更新为 %q，got=%v", wantZH, panelWin.titles)
	}
	if len(sessWin.titles) == 0 || sessWin.titles[len(sessWin.titles)-1] != "Demo Session — Plume" {
		t.Fatalf("RefreshPopoutWindowTitles 后独立会话窗 OS 标题未更新，got=%v", sessWin.titles)
	}
	assertReactiveClean(t, tt)
}
