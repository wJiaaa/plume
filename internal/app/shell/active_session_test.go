package shell

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
)

func TestActiveSessionFollowsSplitFocus(t *testing.T) {
	fixture := newSplitE2EHarness(t)
	app := fixture.app
	left := seedTestSession(t, fixture, "左会话", nil)
	right := seedTestSession(t, fixture, "右会话", nil)
	var changes []string
	app.Host.OnSessionChanged = func(sessionID string) {
		if app.RT.CurrentSessionID() != sessionID || app.CurrentID != sessionID || app.ActiveSessionID() != sessionID {
			t.Error("会话变更通知早于运行时或主窗口更新")
		}
		changes = append(changes, sessionID)
	}
	check := func(expected ...string) {
		t.Helper()
		current := expected[len(expected)-1]
		if app.CurrentID != current || app.ActiveSessionID() != current || app.RT.CurrentSessionID() != current || !slices.Equal(changes, expected) {
			t.Fatalf("主窗口、窗格、运行时、插件通知不一致：main=%t pane=%t runtime=%t notifications=%d want=%d",
				app.CurrentID == current, app.ActiveSessionID() == current, app.RT.CurrentSessionID() == current, len(changes), len(expected))
		}
	}
	app.sessions.OpenSession(left.ID)
	waitSessionLoaded(t, fixture, left.ID)
	check(left.ID)
	openSplitViaSidebarMenu(t, fixture, locales.In("zh-Hans"), right.ID)
	check(left.ID, right.ID)
	app.sessions.OpenSession(right.ID)
	app.sessions.ApplyComposerDraft(left.ID, "后台草稿", false, nil)
	fixture.settle()
	check(left.ID, right.ID)
	if app.Composer.Panes.Primary.Composer.Input != "后台草稿" || app.Composer.Panes.Secondary.Composer.Input != "" {
		t.Fatal("定向写入必须只更新左屏")
	}
	app.Composer.Panes.Secondary.Composer.Input = "右屏原文"
	app.panels.git.AppendComposerPrompt("面板提示")
	if app.Composer.Panes.Primary.Composer.Input != "后台草稿" || app.Composer.Panes.Secondary.Composer.Input != "右屏原文\n\n面板提示" {
		t.Fatal("面板提示应追加到当前窗格，不得覆盖另一屏草稿")
	}
	check(left.ID, right.ID)
	bounds := app.Composer.Panes.Primary.PaneRect
	fixture.tester.ClickAt(ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H/2})
	fixture.settle()
	check(left.ID, right.ID, left.ID)
	app.sessions.OpenSession("")
	check(left.ID, right.ID, left.ID, "")
}

func TestLeavePluginRailPageQuietClearsWithoutCallbacks(t *testing.T) {
	fixture := newSplitE2EHarness(t)
	app := fixture.app
	mainWin := app.MainWindow()

	railChanges := 0
	origChange := mainWin.OnRailPageChange
	mainWin.OnRailPageChange = func(pageID string) {
		railChanges++
		if origChange != nil {
			origChange(pageID)
		}
	}
	t.Cleanup(func() { mainWin.OnRailPageChange = origChange })

	const fakePage = "ext:demo.plugin:board"
	mainWin.ActivePluginRailPage = fakePage
	app.SetPanelScope(&state.PanelScope{Key: state.PanelScopeKey(fakePage, "main")})
	app.railPanel.applied = state.PanelScopeKey(fakePage, "main")
	app.SyncStageNav()

	navBefore := app.LayoutSignals().StageNav.Peek()
	app.LeavePluginRailPageQuiet()

	if mainWin.ActivePluginRailPage != "" {
		t.Fatalf("静默退出独立页后 ActivePluginRailPage 应清空，实际=%q", mainWin.ActivePluginRailPage)
	}
	if app.PanelScope() != nil {
		t.Fatalf("静默退出独立页后 PanelScope 应清空，实际=%+v", app.PanelScope())
	}
	if app.railPanel.applied != "" {
		t.Fatalf("静默退出独立页后 railPanel.applied 应复位，实际=%q", app.railPanel.applied)
	}
	if railChanges != 0 {
		t.Fatalf("静默退出独立页不得触发 OnRailPageChange，实际=%d", railChanges)
	}
	if got := app.LayoutSignals().StageNav.Peek(); got != navBefore {
		t.Fatalf("静默退出独立页不得推送 StageNav 信号：before=%+v after=%+v", navBefore, got)
	}
}

func TestOpenSessionFromRailPageCommitsAtomicStageNavBeforeGeometry(t *testing.T) {
	fixture := newSplitE2EHarness(t)
	app := fixture.app
	sessA := seedTestSession(t, fixture, "会话 A", nil)
	sessB := seedTestSession(t, fixture, "会话 B", nil)

	app.sessions.OpenSession(sessA.ID)
	waitSessionLoaded(t, fixture, sessA.ID)

	const railPage = "ext:demo.plugin:workspace"
	app.declareRailPanelScope(railPage, state.PanelScope{Key: "shared", Default: t.TempDir()})
	app.OpenPluginRailPage(railPage)
	fixture.settle()

	mainWin := app.MainWindow()
	railChangeEmpty := 0
	origChange := mainWin.OnRailPageChange
	mainWin.OnRailPageChange = func(pageID string) {
		if pageID == "" {
			railChangeEmpty++
		}
		if origChange != nil {
			origChange(pageID)
		}
	}
	t.Cleanup(func() { mainWin.OnRailPageChange = origChange })

	epochBefore := app.ActivePane().EnsureSessionEpoch().Peek()
	var snaps []statenav.StageNavSnapshot
	var epochAtNavCommit []uint64
	tt := ui.NewTester(func() {
		first := true
		ui.Watch(app.WatchStageNav, func(cur, _ statenav.StageNavSnapshot) {
			if first {
				first = false
				return
			}
			snaps = append(snaps, cur)
			epochAtNavCommit = append(epochAtNavCommit, app.ActivePane().EnsureSessionEpoch().Peek())
		})
	}, 1000, 600)
	t.Cleanup(tt.Close)

	app.sessions.OpenSession(sessB.ID)
	tt.Frame()
	fixture.settle()

	if railChangeEmpty != 0 {
		t.Fatalf("复合切换退出独立页不得触发 OnRailPageChange(\"\")，实际=%d", railChangeEmpty)
	}
	if len(snaps) != 1 {
		t.Fatalf("从插件独立页切到新会话应原子提交 1 次 StageNav，实际=%d: %+v", len(snaps), snaps)
	}
	if snaps[0].RailPageID != "" || snaps[0].CurrentID != sessB.ID || snaps[0].RailPanelScopeKey != "" {
		t.Fatalf("单次 StageNav 快照应直接到达终态 sessB 且清空独立页与作用域，实际=%+v", snaps[0])
	}
	if epochAtNavCommit[0] != epochBefore {
		t.Fatalf("SessionEpoch 须在 StageNav 提交之后（阶段 3）递增：commitEpoch=%d before=%d", epochAtNavCommit[0], epochBefore)
	}
	if got := app.ActivePane().EnsureSessionEpoch().Peek(); got <= epochBefore {
		t.Fatalf("切会话后最终 SessionEpoch 应递增：before=%d after=%d", epochBefore, got)
	}
}

func TestResolveActiveRailPageIDIsPureReadAndReconcileClears(t *testing.T) {
	fixture := newSplitE2EHarness(t)
	app := fixture.app
	mainWin := app.MainWindow()

	const stalePage = "ext:unregistered.plugin:missing"
	mainWin.ActivePluginRailPage = stalePage
	app.SyncStageNav()

	if got := app.actions.ResolveActiveRailPageID(); got != "" {
		t.Fatalf("已注销独立页应解析为空串，实际=%q", got)
	}
	if mainWin.ActivePluginRailPage != stalePage {
		t.Fatalf("ResolveActiveRailPageID 必须为纯读函数，不得改写 ActivePluginRailPage：got=%q", mainWin.ActivePluginRailPage)
	}

	app.actions.ReconcileActiveRailPage()
	if mainWin.ActivePluginRailPage != "" {
		t.Fatalf("ReconcileActiveRailPage 应显式清空已注销独立页，实际=%q", mainWin.ActivePluginRailPage)
	}
	if nav := app.LayoutSignals().StageNav.Peek(); nav.RailPageID != "" {
		t.Fatalf("ReconcileActiveRailPage 后 StageNav.RailPageID 应同步清空，实际=%+v", nav)
	}
}

func TestFocusOtherSplitPaneFromRailPageCommitsSingleStageNav(t *testing.T) {
	fixture := newSplitE2EHarness(t)
	app := fixture.app
	left := seedTestSession(t, fixture, "分屏左", nil)
	right := seedTestSession(t, fixture, "分屏右", nil)

	app.sessions.OpenSession(left.ID)
	waitSessionLoaded(t, fixture, left.ID)
	openSplitViaSidebarMenu(t, fixture, locales.In("zh-Hans"), right.ID)
	// 先把焦点放在左屏，再切去独立页，最后点击右屏会话走 tryFocusOtherSplitPane -> focusPane(right, true)。
	app.sessions.FocusPane(app.Composer.Panes.Primary)
	fixture.settle()

	const railPage = "ext:demo.plugin:gallery"
	app.OpenPluginRailPage(railPage)
	fixture.settle()

	var snaps []statenav.StageNavSnapshot
	tt := ui.NewTester(func() {
		first := true
		ui.Watch(app.WatchStageNav, func(cur, _ statenav.StageNavSnapshot) {
			if first {
				first = false
				return
			}
			snaps = append(snaps, cur)
		})
	}, 1000, 600)
	t.Cleanup(tt.Close)

	app.sessions.OpenSession(right.ID)
	tt.Frame()
	fixture.settle()

	if len(snaps) != 1 {
		t.Fatalf("从独立页切焦至另一分屏窗格应合并为单次 StageNav 提交，实际=%d: %+v", len(snaps), snaps)
	}
	if snaps[0].RailPageID != "" || snaps[0].CurrentID != right.ID || !snaps[0].SplitActive || snaps[0].ActivePaneID != pane.SecondaryID {
		t.Fatalf("切焦后单次 StageNav 终态异常: %+v", snaps[0])
	}
}
