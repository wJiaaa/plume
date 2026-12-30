// windows_browser_multiwindow_test.go 验证多浏览器独立弹出窗的顶栏「新建浏览器窗口」按钮、
// 内联网页标签右键「移至新窗口」菜单以及多弹出窗并排打开的阶梯坐标错位。
package windows

import (
	"testing"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func TestPopoutBrowserHeaderNewWindowButtonAndInlineTabMoveContextMenu(t *testing.T) {
	a := &state.App{
		CurrentID: "sess-br",
		Prefs:     prefs.NewStore(prefs.Preferences{ReduceMotion: "on"}),
	}
	newWindowClicks := 0
	movedID := ""
	closedID := ""
	inlineTabs := []stateplugins.PanelInlineTab(nil)

	pw := &PanelPopoutWindow{
		ID:       3,
		WindowID: state.PanelWindowID(3),
		TabRef: statewf.PanelTabRef{
			ID:    21,
			Kind:  string(statewf.PanelBrowser),
			Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(3), SessionID: "sess-br"},
		},
		Win: &stubPanelPopoutWin{focused: true},
	}
	h := &Host{Deps: Deps{
		PanelPopoutMetaHost: PanelPopoutMetaHost{
			PanelTabIcon:         func(statewf.PanelTabRef) *ui.SVG { return icons.Globe },
			PanelTabLabel:        func(statewf.PanelTabRef, locales.Messages) string { return "浏览器" },
			PanelTabHasGitDialog: func(int) bool { return false },
			PanelTabMeta: func(int, string, locales.Messages) (stateplugins.PanelTabMeta, bool) {
				return stateplugins.PanelTabMeta{
					Title:       "浏览器",
					InlineTabs:  inlineTabs,
					OnNewWindow: func() { newWindowClicks++ },
				}, true
			},
			BuildSinglePanelTabContent: func(_ *state.WindowScope, _ statewf.PanelTabRef, _ float32) {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
			},
		},
	},
		panelWindows: []*PanelPopoutWindow{pw},
	}

	m := locales.In("zh-Hans")
	tester := ui.NewTester(func() {
		BuildPanelWindowView(a, h, pw)
	}, 760, 540)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	assertReactiveClean(t, tester)

	// 1. 0 标签（起始页态）弹出窗顶栏必须展示「新建浏览器窗口」按钮并触发 OnNewWindow。
	if err := tester.Click(m.BrowserNewWindow()); err != nil {
		t.Fatalf("0 标签弹出窗顶栏未找到或无法点击「新建浏览器窗口」：%v", err)
	}
	tester.Frame()
	assertReactiveClean(t, tester)
	if newWindowClicks != 1 {
		t.Fatalf("点击 0 标签弹出窗「新建浏览器窗口」应触发 OnNewWindow，got=%d", newWindowClicks)
	}

	// 2. 切为多标签内联态：顶栏同样保留「新建浏览器窗口」按钮，且右键内联标签可唤出「移至新窗口」与「关闭标签页」。
	inlineTabs = []stateplugins.PanelInlineTab{
		{
			ID:       "tab-a",
			Title:    "Docs Page",
			Active:   true,
			Closable: true,
			OnMoveToNewWindow: func() {
				movedID = "tab-a"
			},
			OnClose: func() {
				closedID = "tab-a"
			},
		},
		{
			ID:       "tab-b",
			Title:    "Guide Page",
			Closable: true,
			OnMoveToNewWindow: func() {
				movedID = "tab-b"
			},
			OnClose: func() {
				closedID = "tab-b"
			},
		},
	}
	a.PanelSignals().BumpTabMeta()
	tester.Frame()
	assertReactiveClean(t, tester)

	if err := tester.Click(m.BrowserNewWindow()); err != nil {
		t.Fatalf("多标签弹出窗顶栏未找到或无法点击「新建浏览器窗口」：%v", err)
	}
	tester.Frame()
	if newWindowClicks != 2 {
		t.Fatalf("点击多标签弹出窗「新建浏览器窗口」应触发 OnNewWindow，got=%d", newWindowClicks)
	}

	node, ok := tester.Find("Docs Page")
	if !ok {
		t.Fatalf("未找到内联网页标签 Docs Page，all=%+v", tester.AccessAll())
	}
	tester.RightClickAt(ui.Point{
		X: node.X + node.W/2,
		Y: node.Y + node.H/2,
	})
	tester.Frame()
	assertReactiveClean(t, tester)

	if err := tester.Click(m.BrowserMoveTabToNewWindow()); err != nil {
		t.Fatalf("右键内联标签后未出现或无法点击「移至新窗口」：%v", err)
	}
	tester.Frame()
	assertReactiveClean(t, tester)
	if movedID != "tab-a" || closedID != "" {
		t.Fatalf("点击「移至新窗口」应仅触发 tab-a 的 OnMoveToNewWindow：moved=%q closed=%q", movedID, closedID)
	}
}

func TestPopoutMultipleBrowserWindowsStaggeredBounds(t *testing.T) {
	var createdOpts []mygo.WindowOptions
	a := &state.App{
		CurrentID: "sess-stagger",
		Host: state.HostBridgeState{
			MainWindowBounds: func() mygo.Rectangle {
				return mygo.Rectangle{X: 100, Y: 80, Width: 1200, Height: 800}
			},
			NewPopoutWindow: func(opts mygo.WindowOptions) state.PopoutWindow {
				createdOpts = append(createdOpts, opts)
				return &hookablePanelPopoutWin{}
			},
		},
	}
	h := &Host{Deps: Deps{
		PanelPopoutMetaHost: PanelPopoutMetaHost{
			DetachPanelTab: func(tabID int, winID string) (statewf.PanelTabRef, bool) {
				return statewf.PanelTabRef{
					ID:    tabID,
					Kind:  string(statewf.PanelBrowser),
					Owner: statewf.PanelOwnerKey{WindowID: winID, SessionID: "sess-stagger"},
				}, true
			},
			PanelTabLabel: func(statewf.PanelTabRef, locales.Messages) string { return "浏览器" },
		},
	},
	}

	PopoutPanelTab(a, h, 101)
	PopoutPanelTab(a, h, 102)
	if len(h.panelWindows) != 2 || len(createdOpts) != 2 {
		t.Fatalf("应同时创建 2 个并排独立弹出窗：wins=%d opts=%d", len(h.panelWindows), len(createdOpts))
	}
	if createdOpts[1].X-createdOpts[0].X != 32 || createdOpts[1].Y-createdOpts[0].Y != 32 {
		t.Fatalf("第 2 个弹出窗坐标应相对第 1 个错开 (+32, +32)：w1=(%d,%d) w2=(%d,%d)",
			createdOpts[0].X, createdOpts[0].Y, createdOpts[1].X, createdOpts[1].Y)
	}
}
