// sidebar_vertical_drag_test.go 验证分组共享垂直拖拽取消清态与会话子菜单局部宽限计时生命周期。
package sessions

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestGroupRowDragPointerCancelClearsState(t *testing.T) {
	a := &state.App{
		Prefs:       prefs.NewStore(prefs.DefaultPreferences()),
		SessionList: NewSessionListState(),
	}
	a.SessionList.Groups.Items = []session.Group{
		{ID: "g1", Name: "分组甲"},
		{ID: "g2", Name: "分组乙"},
	}
	h := &Host{}
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		groupIDsMemo := ui.NewMemoFunc(func() []string {
			_ = a.SidebarSignals().WatchGroups()
			ids := make([]string, len(a.SessionList.Groups.Items))
			for i, g := range a.SessionList.Groups.Items {
				ids[i] = g.ID
			}
			return ids
		}, slices.Equal)
		ui.Column().Style(s.Width(240)).Children(func() {
			ui.For(groupIDsMemo, func(id string) string { return id }, func(gid string) {
				BuildSidebarGroupBlock(a, h, "grp-cancel-", gid, GroupStickyHooks{}, nil)
			})
		})
	}, 320, 220)
	defer tt.Close()
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	tt.Frame()

	r1, ok := tt.Find(locales.In("zh-Hans").SidebarGroupLabel("分组甲"))
	if !ok {
		t.Fatalf("未找到分组甲，texts=%v", tt.Texts())
	}

	// 启动拖拽越过阈值，然后触发 PointerCancel：拖拽态立即清零且不提交重排。
	start := r1.Center()
	tt.Press(start, 0)
	tt.MoveTo(ui.Point{X: start.X, Y: start.Y + 12})
	tt.Frame()
	if !a.SessionList.Groups.Drag.Active || !a.SessionList.Groups.Drag.Started {
		t.Fatalf("越过阈值后分组拖拽应进入 Started 态：%+v", a.SessionList.Groups.Drag)
	}

	tt.CancelPress()
	tt.Frame()
	if a.SessionList.Groups.Drag.Active || a.SessionList.Groups.Drag.Started {
		t.Fatalf("PointerCancel 后分组拖拽态必须彻底清零防卡死：%+v", a.SessionList.Groups.Drag)
	}
	if a.SessionList.Groups.Items[0].ID != "g1" || a.SessionList.Groups.Items[1].ID != "g2" {
		t.Fatalf("PointerCancel 后不应提交顺序变更：got=[%s, %s]",
			a.SessionList.Groups.Items[0].ID, a.SessionList.Groups.Items[1].ID)
	}

	// 取消后的普通单击仍应正常折叠分组，不被残留抑制态吞掉。
	tt.ClickAt(r1.Center())
	tt.Frame()
	if !IsSectionCollapsed(a, statenav.GroupKeyPrefix+"g1") {
		t.Fatal("PointerCancel 后再次单击分组头应正常切换折叠态")
	}
	assertCleanSessionSignals(t, tt)
}

func TestGroupRowDragMidFlightRemovalRevalidatesIndexOnDrop(t *testing.T) {
	a := &state.App{
		Prefs:       prefs.NewStore(prefs.DefaultPreferences()),
		SessionList: NewSessionListState(),
	}
	a.SessionList.Groups.Items = []session.Group{
		{ID: "g1", Name: "分组一"},
		{ID: "g2", Name: "分组二"},
		{ID: "g3", Name: "分组三"},
		{ID: "g4", Name: "分组四"},
	}
	h := &Host{}
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		groupIDsMemo := ui.NewMemoFunc(func() []string {
			_ = a.SidebarSignals().WatchGroups()
			ids := make([]string, len(a.SessionList.Groups.Items))
			for i, g := range a.SessionList.Groups.Items {
				ids[i] = g.ID
			}
			return ids
		}, slices.Equal)
		ui.Column().Style(s.Width(240)).Children(func() {
			ui.For(groupIDsMemo, func(id string) string { return id }, func(gid string) {
				BuildSidebarGroupBlock(a, h, "grp-reval-", gid, GroupStickyHooks{}, nil)
			})
		})
	}, 320, 300)
	defer tt.Close()
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	tt.Frame()

	m := locales.In("zh-Hans")
	r2, ok2 := tt.Find(m.SidebarGroupLabel("分组二"))
	r3, ok3 := tt.Find(m.SidebarGroupLabel("分组三"))
	if !ok2 || !ok3 {
		t.Fatalf("未找到分组二/三：ok2=%v ok3=%v texts=%v", ok2, ok3, tt.Texts())
	}

	// 1. 按下分组三（初始索引 2）并向上拖到分组二上方。
	start := r3.Center()
	tt.Press(start, 0)
	tt.MoveTo(ui.Point{X: start.X, Y: r2.Y + 2})
	tt.Frame()
	if !a.SessionList.Groups.Drag.Started || a.SessionList.Groups.Drag.ItemID != "g3" {
		t.Fatalf("分组三应进入拖拽 Started 态：%+v", a.SessionList.Groups.Drag)
	}

	// 2. 拖拽中途删除排在前面的分组一，列表变为 [g2, g3, g4]（此时旧 From=2 指向的是相邻的 g4！）。
	a.SessionList.Groups.Items = []session.Group{
		{ID: "g2", Name: "分组二"},
		{ID: "g3", Name: "分组三"},
		{ID: "g4", Name: "分组四"},
	}
	a.SidebarSignals().BumpGroups()
	tt.Frame()

	r2After, ok := tt.Find(m.SidebarGroupLabel("分组二"))
	if !ok {
		t.Fatal("删除 g1 后未找到分组二")
	}
	// 松手落在分组二上半区：必须实时重算源索引移动 g3 到最前，而非用旧 From=2 误移 g4。
	dropPt := ui.Point{X: r2After.Center().X, Y: r2After.Y + 2}
	tt.Release(dropPt)
	tt.Frame()

	gotIDs := make([]string, len(a.SessionList.Groups.Items))
	for i, g := range a.SessionList.Groups.Items {
		gotIDs[i] = g.ID
	}
	wantIDs := []string{"g3", "g2", "g4"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("拖拽途中移除前序项后松手应移动真实被拖项 g3：got=%v want=%v", gotIDs, wantIDs)
	}
	assertCleanSessionSignals(t, tt)
}

func TestSessionOpenInSubmenuLocalLeaveTimerGraceAndCleanup(t *testing.T) {
	a := &state.App{
		SessionList: NewSessionListState(),
		Sessions: []session.Summary{
			{ID: "sess-menu-timer", Title: "子菜单计时会话", MessageCount: 1},
		},
	}
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
		BuildSessionMenu(a, &Host{Deps: Deps{
			OpenSessionWindow: func(string) {},
			OpenSplitSession:  func(string) {},
		}})
	}, 640, 480)
	defer tt.Close()
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	tt.Frame()

	OpenSessionMenuAtPoint(a, "sess-menu-timer", ui.Point{X: 40, Y: 40})
	tt.Frame()

	m := locales.In("zh-Hans")
	openInRect, ok := tt.Find(m.SessionMenuOpenIn())
	if !ok {
		t.Fatalf("未找到「打开方式」项，texts=%v", tt.Texts())
	}
	renameRect, ok := tt.Find(m.SessionMenuRename())
	if !ok {
		t.Fatalf("未找到「重命名」项，texts=%v", tt.Texts())
	}

	// 1. 悬停「打开方式」打开子菜单；离开 80ms（<160ms）后移入子菜单应保持打开。
	tt.MoveTo(openInRect.Center())
	tt.Frame()
	if a.SessionList.Menu == nil || !a.SessionList.Menu.OpenInSubmenu {
		t.Fatal("悬停「打开方式」后应打开子菜单")
	}
	newWinRect, ok := tt.Find(m.SessionMenuNewWindow())
	if !ok {
		t.Fatalf("子菜单应渲染「新窗口」项，texts=%v", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: openInRect.X + openInRect.W + 2, Y: openInRect.Center().Y})
	tt.Advance(80 * time.Millisecond)
	tt.Frame()
	if a.SessionList.Menu == nil || !a.SessionList.Menu.OpenInSubmenu {
		t.Fatal("160ms 宽限期内穿过间隙不应关闭子菜单")
	}
	tt.MoveTo(newWinRect.Center())
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if a.SessionList.Menu == nil || !a.SessionList.Menu.OpenInSubmenu {
		t.Fatal("指针进入子菜单后应取消局部离开定时器并保持打开")
	}

	// 2. 离开子菜单超过 160ms 后自动关闭子菜单，同时保留父菜单。
	tt.MoveTo(renameRect.Center())
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if a.SessionList.Menu == nil || a.SessionList.Menu.OpenInSubmenu {
		t.Fatal("离开子菜单超过 160ms 后应关闭子菜单且保持父菜单打开")
	}

	// 3. 再次打开子菜单并触发离开计时，在计时未到前关闭父菜单：清理应立即取消局部定时器，推进时钟无残留或崩溃。
	tt.MoveTo(openInRect.Center())
	tt.Frame()
	if a.SessionList.Menu == nil || !a.SessionList.Menu.OpenInSubmenu {
		t.Fatal("再次悬停「打开方式」应重新打开子菜单")
	}
	tt.MoveTo(renameRect.Center())
	tt.Frame()
	a.CloseSessionMenu()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if a.SessionList.Menu != nil {
		t.Fatal("父菜单关闭后状态应保持 nil")
	}
	if n := tt.Timers(); n != 0 {
		t.Fatalf("菜单卸载后局部离开定时器必须已彻底清理，残留=%d", n)
	}
	assertCleanSessionSignals(t, tt)
}
