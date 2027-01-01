// sidebar_shortcuts_picker_drag_test.go 验证重做后的「自定义侧栏导航」浮层静息极净、同区/跨区拖拽精确落位、唯一入口约束拦截与键盘无障碍。
package rail

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestSidebarCustomizerDragCrossZoneEmptyListPlacementAndKeyboard(t *testing.T) {
	fx := newShortcutTestFixture(
		testRailPageEntry{id: "plume.toponly", specs: []stateplugins.RailPageSpec{{
			ID: "top-only", Title: "仅顶栏页", Icon: icons.Compass,
			NavPlacement: stateplugins.RailNavPlacementTopBar, DefaultNavSlot: stateplugins.RailNavSlotTopBar,
		}}},
		testRailPageEntry{id: "plume.listonly", specs: []stateplugins.RailPageSpec{{
			ID: "list-only", Title: "仅快捷页", Icon: icons.Briefcase,
			NavPlacement: stateplugins.RailNavPlacementShortcutList, DefaultNavSlot: stateplugins.RailNavSlotShortcutList,
		}}},
	)
	a := &state.App{SidebarOpen: true}
	a.Prefs.SetSidebarTopNav([]string{stateprefs.SidebarTopNavHome, testSidebarShortcutPullRequests, testSidebarShortcutHosts, "top-only"})
	a.Prefs.SetSidebarShortcuts([]string{stateprefs.SidebarShortcutExtensions, testSidebarShortcutGallery, "list-only"})
	a.SessionList.Shortcuts.TopNavPickerOpen = true
	h := &Host{Deps: Deps{
		Sessions:        &sidebarsess.Host{Deps: sidebarsess.Deps{WatchAnyOverlayOpen: func() bool { return false }}},
		PluginSlotsHost: fx.pluginSlotsHost(),
	}}
	p := theme.Compute(false, stateprefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.WindowBg))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			renderSidebar(a, h, 248, 1, 40)
		})
		BuildSidebarShortcutsPicker(a, h)
	}, 920, 620)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()
	tester.Frame()

	dragBetween := func(from, to ui.Point) {
		tester.MoveTo(from)
		tester.Press(from, 0)
		tester.MoveTo(ui.Point{X: from.X, Y: from.Y + 8})
		tester.Frame()
		tester.MoveTo(to)
		tester.Frame()
		tester.Release(to)
		tester.Frame()
	}

	// 1. 跨区精确插位：将顶栏「主机监控」拖入快捷列表「插件市场」与「画廊」之间（即「画廊」上半部）。
	opsRow, ok1 := tester.AccessByRole(ui.RoleListItem, "主机监控")
	galRow, ok2 := tester.AccessByRole(ui.RoleListItem, "画廊")
	if !ok1 || !ok2 {
		t.Fatalf("未找到浮层行：ops=%v gal=%v", ok1, ok2)
	}
	dragBetween(
		ui.Point{X: opsRow.Bounds.X + 48, Y: opsRow.Bounds.Y + opsRow.Bounds.H/2},
		ui.Point{X: galRow.Bounds.X + 48, Y: galRow.Bounds.Y + 4},
	)
	if a.Prefs.IsSidebarTopNavPinned(testSidebarShortcutHosts) {
		t.Fatal("跨区拖入快捷列表后主机监控应从顶部导航移除")
	}
	wantList := []string{stateprefs.SidebarShortcutExtensions, testSidebarShortcutHosts, testSidebarShortcutGallery, "list-only"}
	if got := a.Prefs.ResolvedSidebarShortcuts(); !slices.Equal(got, wantList) {
		t.Fatalf("跨区拖入快捷列表精确插位不符：want=%v got=%v", wantList, got)
	}

	// 2. 唯一入口约束拦截：将「仅顶栏页」拖向快捷列表，必须被静默拒绝零变更。
	topOnlyRow, ok3 := tester.AccessByRole(ui.RoleListItem, "仅顶栏页")
	extRow, ok4 := tester.AccessByRole(ui.RoleListItem, "插件市场")
	if !ok3 || !ok4 {
		t.Fatalf("未找到唯一入口行：topOnly=%v ext=%v", ok3, ok4)
	}
	dragBetween(
		ui.Point{X: topOnlyRow.Bounds.X + 48, Y: topOnlyRow.Bounds.Y + topOnlyRow.Bounds.H/2},
		ui.Point{X: extRow.Bounds.X + 48, Y: extRow.Bounds.Y + 4},
	)
	if a.Prefs.IsSidebarShortcutPinned("top-only") {
		t.Fatal("仅顶栏插件拖向快捷列表时必须被唯一入口约束拦截")
	}

	// 3. 拖入未固定区取消固定：将快捷列表「主机监控」拖到未固定功能区「定时任务」上，完成取消固定。
	opsInList, ok5 := tester.AccessByRole(ui.RoleListItem, "主机监控")
	prRect, ok6 := tester.Find("定时任务")
	if !ok5 || !ok6 {
		t.Fatalf("未找到取消固定起止行：ops=%v sched=%v", ok5, ok6)
	}
	dragBetween(
		ui.Point{X: opsInList.Bounds.X + 48, Y: opsInList.Bounds.Y + opsInList.Bounds.H/2},
		ui.Point{X: prRect.X + 24, Y: prRect.Y + prRect.H/2},
	)
	if a.Prefs.IsSidebarShortcutPinned(testSidebarShortcutHosts) || a.Prefs.IsSidebarTopNavPinned(testSidebarShortcutHosts) {
		t.Fatal("拖向未固定区后主机监控应被取消固定")
	}

	// 4. 从未固定区直接拖回顶部导航（放在 home 之上也应被安全钳制到 home 后首位）。
	opsAvail, ok7 := tester.Find("主机监控")
	prTop, ok8 := tester.AccessByRole(ui.RoleListItem, "拉取请求")
	if !ok7 || !ok8 {
		t.Fatalf("未找到未固定区主机监控或顶栏拉取请求：ops=%v pr=%v", ok7, ok8)
	}
	dragBetween(
		ui.Point{X: opsAvail.X + 24, Y: opsAvail.Y + opsAvail.H/2},
		ui.Point{X: prTop.Bounds.X + 48, Y: prTop.Bounds.Y - 12},
	)
	gotTop := a.Prefs.ResolvedSidebarTopNav()
	if len(gotTop) < 3 || gotTop[0] != stateprefs.SidebarTopNavHome || gotTop[1] != testSidebarShortcutHosts {
		t.Fatalf("从未固定区拖到顶栏最上方必须保护 home 置首并紧跟主机监控：got=%v", gotTop)
	}

	// 5. 键盘无障碍调序：点击聚焦快捷列表第二项「画廊」，按 KeyUp 上移至首位。
	gal2, ok9 := tester.AccessByRole(ui.RoleListItem, "画廊")
	if !ok9 {
		t.Fatal("未找到快捷列表「画廊」行")
	}
	ptGal := ui.Point{X: gal2.Bounds.X + 48, Y: gal2.Bounds.Y + gal2.Bounds.H/2}
	tester.MoveTo(ptGal)
	tester.Press(ptGal, 0)
	tester.Release(ptGal)
	tester.Frame()
	tester.Key(0, ui.KeyUp)
	tester.Advance(50 * time.Millisecond)
	tester.Frame()
	if got := a.Prefs.ResolvedSidebarShortcuts(); len(got) < 2 || got[0] != testSidebarShortcutGallery {
		t.Fatalf("键盘 KeyUp 应将「画廊」上移至快捷列表首位：got=%v", got)
	}

	// 6. 空快捷列表拖入：清空快捷列表后将顶栏「主机监控」拖入空快捷列表区，应成功固定进快捷列表。
	a.Prefs.SetSidebarShortcuts([]string{})
	a.SidebarSignals().BumpShortcuts()
	tester.Frame()
	if !tester.HasText("暂无固定快捷项") {
		t.Fatalf("空快捷列表应展示空提示，texts=%q", tester.Texts())
	}
	emptyRect, okEmpty := tester.Find("暂无固定快捷项")
	opsRowEmpty, okOpsE := tester.AccessByRole(ui.RoleListItem, "主机监控")
	if !okEmpty || !okOpsE {
		t.Fatalf("空列表或主机监控行缺失：empty=%v ops=%v", okEmpty, okOpsE)
	}
	dragBetween(
		ui.Point{X: opsRowEmpty.Bounds.X + 48, Y: opsRowEmpty.Bounds.Y + opsRowEmpty.Bounds.H/2},
		ui.Point{X: emptyRect.X + 48, Y: emptyRect.Y + emptyRect.H/2},
	)
	if !a.Prefs.IsSidebarShortcutPinned(testSidebarShortcutHosts) {
		t.Fatal("将条目拖入空快捷列表后应成功固定到快捷列表")
	}

	assertCleanRailSignals(t, tester)
}

func TestSidebarCustomizerCrossZoneDropExpandsRealSidebarRowNonReduced(t *testing.T) {
	fx := newShortcutTestFixture()
	// 模拟启动首帧插件尚未挂载，随后异步加载挂载（复刻真机启动路径）。
	fx.setEnabled("com.example.ops", false)
	fx.setEnabled("plume.image", false)
	fx.setEnabled("com.plumeai.scheduled", false)
	fx.setEnabled("plume.pr", false)

	a := &state.App{SidebarOpen: true}
	a.Prefs.SetSidebarTopNav([]string{stateprefs.SidebarTopNavHome, testSidebarShortcutPullRequests, testSidebarShortcutHosts})
	a.Prefs.SetSidebarShortcuts([]string{stateprefs.SidebarShortcutExtensions, testSidebarShortcutGallery})
	h := &Host{Deps: Deps{
		Sessions:        &sidebarsess.Host{Deps: sidebarsess.Deps{WatchAnyOverlayOpen: func() bool { return false }}},
		PluginSlotsHost: fx.pluginSlotsHost(),
	}}
	p := theme.Compute(false, stateprefs.AccentPresets[0].Color, 0.5)
	p.Reduced = false

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.WindowBg))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			renderSidebar(a, h, 248, 1, 40)
		})
		BuildSidebarShortcutsPicker(a, h)
	}, 920, 620)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 插件异步挂载完成
	fx.setEnabled("com.example.ops", true)
	fx.setEnabled("plume.image", true)
	fx.setEnabled("com.plumeai.scheduled", true)
	fx.setEnabled("plume.pr", true)
	a.PluginsSignals().BumpCatalog()
	a.SidebarSignals().BumpShortcuts()
	tester.Frame()
	tester.Advance(400 * time.Millisecond)
	tester.Frame()

	galBefore, okBefore := tester.Find("画廊")
	if !okBefore || galBefore.X >= 248 {
		t.Fatalf("左侧侧栏初始应显示画廊：ok=%v rect=%+v", okBefore, galBefore)
	}

	// 打开浮层并将顶栏「主机监控」跨区拖至快捷列表「画廊」上方
	a.SessionList.Shortcuts.TopNavPickerOpen = true
	a.SidebarSignals().BumpShortcuts()
	tester.Frame()
	tester.Frame()

	opsRow, ok1 := tester.AccessByRole(ui.RoleListItem, "主机监控")
	galRow, ok2 := tester.AccessByRole(ui.RoleListItem, "画廊")
	if !ok1 || !ok2 {
		t.Fatalf("浮层内行缺失：ops=%v gal=%v", ok1, ok2)
	}
	from := ui.Point{X: opsRow.Bounds.X + 48, Y: opsRow.Bounds.Y + opsRow.Bounds.H/2}
	to := ui.Point{X: galRow.Bounds.X + 48, Y: galRow.Bounds.Y + 4}
	tester.MoveTo(from)
	tester.Press(from, 0)
	tester.MoveTo(ui.Point{X: from.X, Y: from.Y + 10})
	tester.Frame()
	tester.MoveTo(to)
	tester.Frame()
	tester.Release(to)
	tester.Frame()
	tester.Advance(450 * time.Millisecond)
	tester.Frame()

	// 验证左侧真实侧栏（X < 248）出现约 30px 高的「主机监控」行，且「画廊」真实下移约 32px。
	var sidebarOps ui.Rect
	foundSidebarOps := false
	for _, acc := range tester.AccessAll() {
		if acc.Name == "主机监控" && acc.Bounds.X < 248 && acc.Bounds.Y > 90 && acc.Bounds.H >= 20 {
			sidebarOps = acc.Bounds
			foundSidebarOps = true
			break
		}
	}
	var sidebarGal ui.Rect
	for _, acc := range tester.AccessAll() {
		if acc.Name == "画廊" && acc.Bounds.X < 248 && acc.Bounds.Y > 90 && acc.Bounds.H >= 20 {
			sidebarGal = acc.Bounds
			break
		}
	}
	if !foundSidebarOps {
		t.Fatalf("跨区拖入快捷列表后，左侧真实侧栏（X<248）必须可见约 30px 高的「主机监控」行！orderTrack=%v, sidebarGal=%+v (before=%+v)",
			h.ViewState().OrderTrack(), sidebarGal, galBefore)
	}
	if sidebarGal.Y < galBefore.Y+24 {
		t.Fatalf("插入主机监控后左侧侧栏「画廊」必须真实下移约 32px：before=%+v after=%+v ops=%+v", galBefore, sidebarGal, sidebarOps)
	}
}
