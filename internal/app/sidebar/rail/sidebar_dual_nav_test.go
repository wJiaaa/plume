// sidebar_dual_nav_test.go 回归验证侧栏双自定义导航入口：顶部横向胶囊展开微动效、长按自定义、横向拖拽排序、双入口溢出更多菜单与插件唯一入口位置约束。
package rail

import (
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func newExtendedDualNavRegistry(t *testing.T, extra ...*stubShortcutPlugin) *stateplugins.Registry {
	t.Helper()
	reg := newShortcutTestRegistry(t)
	for _, plug := range extra {
		if err := reg.Register(plug); err != nil {
			t.Fatalf("注册扩展插件 %s 失败: %v", plug.id, err)
		}
		if err := reg.SetEnabled(plug.id, true, func(string) stateplugins.HostContext { return nil }); err != nil {
			t.Fatalf("启用扩展插件 %s 失败: %v", plug.id, err)
		}
	}
	return reg
}

func TestSidebarTopNavCapsuleExpandAnimationAndSwitch(t *testing.T) {
	reg := newShortcutTestRegistry(t)
	a := &state.App{SidebarOpen: true, RT: &state.Runtime{Plugins: reg}}
	h := &Host{Sessions: &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }}}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = false

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.WindowBg))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			BuildSidebar(a, h, p, 248, 1, 40)
		})
		BuildSidebarShortcutsPicker(a, h, p)
	}, 920, 560)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()
	tester.Advance(400 * time.Millisecond)
	tester.Frame()

	// 1. 入口一位于「新对话」正上方；默认聊天态「主页」为完整展开 Pill 胶囊（宽>=74，不截断），未选中项呈 34px 纯图标态。
	homeRect, okHome := tester.Find("主页")
	schedRect, okSched := tester.Find("定时任务")
	newChatRect, okNew := tester.Find("新对话")
	if !okHome || !okSched || !okNew {
		t.Fatalf("顶部胶囊导航关键控件缺失：home=%v sched=%v newChat=%v", okHome, okSched, okNew)
	}
	if homeRect.Y+homeRect.H > newChatRect.Y+1 {
		t.Fatalf("顶部胶囊导航栏必须位于「新对话」正上方：home=%+v newChat=%+v", homeRect, newChatRect)
	}
	if homeRect.W < 66 {
		t.Fatalf("默认聊天态下「主页」胶囊应完整展开（宽>=66），实际=%v", homeRect.W)
	}
	if schedRect.W > 36 {
		t.Fatalf("未选中顶部导航项应收缩为紧凑纯图标（宽<=36），实际=%v", schedRect.W)
	}

	// 2. 点击「定时任务」图标：动画中段两者宽度平滑过渡，稳定后「定时任务」展开成胶囊、「主页」收起为纯图标。
	if err := tester.Click("定时任务"); err != nil {
		t.Fatalf("点击顶部导航「定时任务」失败: %v", err)
	}
	tester.Frame()
	if a.Overlays.ActivePluginRailPage != "scheduled" {
		t.Fatalf("点击顶部导航应切换至 scheduled 页，实际=%q", a.Overlays.ActivePluginRailPage)
	}
	tester.Advance(60 * time.Millisecond)
	tester.Frame()
	homeMid, _ := tester.Find("主页")
	schedMid, _ := tester.Find("定时任务")
	if !(homeMid.W < homeRect.W-1 && schedMid.W > schedRect.W+1) {
		t.Fatalf("胶囊切换应呈现平滑过渡中段：home %v->%v, sched %v->%v", homeRect.W, homeMid.W, schedRect.W, schedMid.W)
	}

	tester.Advance(420 * time.Millisecond)
	tester.Frame()
	homeDone, _ := tester.Find("主页")
	schedDone, _ := tester.Find("定时任务")
	if homeDone.W > 36 || schedDone.W < 92 {
		t.Fatalf("动画稳定后应完成胶囊完整展开切换：homeW=%v schedW=%v", homeDone.W, schedDone.W)
	}

	// 3. 点击「主页」纯图标返回聊天主舞台，胶囊重新切回「主页」。
	if err := tester.Click("主页"); err != nil {
		t.Fatalf("点击「主页」图标返回对话失败: %v", err)
	}
	tester.Advance(420 * time.Millisecond)
	tester.Frame()
	if a.Overlays.ActivePluginRailPage != "" {
		t.Fatalf("点击「主页」应离开插件独立页，实际=%q", a.Overlays.ActivePluginRailPage)
	}
	homeBack, _ := tester.Find("主页")
	if homeBack.W < 60 {
		t.Fatalf("切回对话后「主页」应重新展开成胶囊，实际=%v", homeBack.W)
	}
	assertCleanRailSignals(t, tester)
}

func TestSidebarTopNavLongPressRightClickAndHorizontalDrag(t *testing.T) {
	reg := newShortcutTestRegistry(t)
	a := &state.App{SidebarOpen: true, RT: &state.Runtime{Plugins: reg}}
	h := &Host{Sessions: &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }}}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.WindowBg))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			BuildSidebar(a, h, p, 248, 1, 40)
		})
		BuildSidebarShortcutsPicker(a, h, p)
	}, 920, 560)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 1. 长按顶部导航「定时任务」满 420ms 仅进入顶部导航独立编辑态并打开专属「自定义顶部导航」浮层，绝不触发下方快捷列表编辑态！
	rSched, ok := tester.Find("定时任务")
	if !ok {
		t.Fatal("未找到顶部导航「定时任务」")
	}
	sx, sy := rSched.X+rSched.W/2, rSched.Y+rSched.H/2
	tester.MoveTo(ui.Point{X: sx, Y: sy})
	tester.Press(ui.Point{X: sx, Y: sy}, 0)
	tester.Advance(450 * time.Millisecond)
	tester.Frame()
	tester.Release(ui.Point{X: sx, Y: sy})
	tester.Frame()
	if !a.SessionList.Shortcuts.TopNavEditMode || !a.SessionList.Shortcuts.TopNavPickerOpen {
		t.Fatalf("长按顶部导航项应进入独立顶部导航编辑态并打开专属浮层：topEdit=%v topPicker=%v",
			a.SessionList.Shortcuts.TopNavEditMode, a.SessionList.Shortcuts.TopNavPickerOpen)
	}
	if a.SessionList.Shortcuts.EditMode || a.SessionList.Shortcuts.PickerOpen {
		t.Fatalf("编辑顶部导航绝不可牵动下方快捷列表进入编辑态：listEdit=%v listPicker=%v",
			a.SessionList.Shortcuts.EditMode, a.SessionList.Shortcuts.PickerOpen)
	}
	if _, ok := tester.Find("自定义侧栏功能"); ok {
		t.Fatal("编辑顶部导航时下方快捷列表绝不可展开「+ 添加功能」虚线槽")
	}
	if _, ok := tester.Find("从侧栏移出 插件市场"); ok {
		t.Fatal("编辑顶部导航时下方快捷列表绝不可露出行尾「×」")
	}
	if a.Overlays.ActivePluginRailPage != "" {
		t.Fatalf("长按松手不应误切页，实际=%q", a.Overlays.ActivePluginRailPage)
	}

	// 2. 在顶部导航专属浮层内移出与「恢复默认」，再按 Esc 留在顶部导航编辑态点外角「×」移出与「完成顶部导航自定义」退出。
	if err := tester.Click("SSH 主机 · 从顶部导航移出"); err != nil {
		t.Fatalf("浮层内移出 SSH 主机失败: %v", err)
	}
	tester.Frame()
	if a.Prefs.IsSidebarTopNavPinned("ssh") {
		t.Fatal("浮层点击后 ssh 应从顶部导航移除")
	}
	if err := tester.Click("恢复默认"); err != nil {
		t.Fatalf("点击顶部导航恢复默认失败: %v", err)
	}
	tester.Frame()
	if !a.Prefs.IsSidebarTopNavPinned("ssh") {
		t.Fatal("恢复默认后 ssh 应回到顶部导航")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if a.SessionList.Shortcuts.TopNavPickerOpen || !a.SessionList.Shortcuts.TopNavEditMode {
		t.Fatalf("按 Esc 应先关顶部浮层并留在顶部导航编辑态：topPicker=%v topEdit=%v",
			a.SessionList.Shortcuts.TopNavPickerOpen, a.SessionList.Shortcuts.TopNavEditMode)
	}
	if err := tester.Click("从顶部导航移出 SSH 主机"); err != nil {
		t.Fatalf("编辑态点击顶部导航外角移出钮失败: %v", err)
	}
	tester.Frame()
	if a.Prefs.IsSidebarTopNavPinned("ssh") {
		t.Fatal("点击移出钮后 ssh 应从顶部导航移除")
	}
	if err := tester.Click("完成顶部导航自定义"); err != nil {
		t.Fatalf("点击顶部导航原地「完成」按钮失败: %v", err)
	}
	tester.Frame()
	if a.SessionList.Shortcuts.TopNavEditMode {
		t.Fatal("点击「完成」后应退出顶部导航编辑态")
	}
	a.Prefs.ResetAllSidebarNav()
	a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
	tester.Frame()

	// 3. 横向拖拽重排顶部导航非 home 项（「SSH 主机」拖到「定时任务」左侧）。
	rSched2, _ := tester.Find("定时任务")
	rSSH, okSSH := tester.Find("SSH 主机")
	if !okSSH {
		t.Fatal("未找到顶部导航「SSH 主机」")
	}
	tester.MoveTo(ui.Point{X: rSSH.X + rSSH.W/2, Y: rSSH.Y + rSSH.H/2})
	tester.Press(ui.Point{X: rSSH.X + rSSH.W/2, Y: rSSH.Y + rSSH.H/2}, 0)
	tester.MoveTo(ui.Point{X: rSched2.X + 2, Y: rSched2.Y + rSched2.H/2})
	tester.Frame()
	tester.Release(ui.Point{X: rSched2.X + 2, Y: rSched2.Y + rSched2.H/2})
	tester.Frame()
	wantTop := []string{stateprefs.SidebarTopNavHome, "ssh", "scheduled"}
	if got := a.Prefs.ResolvedSidebarTopNav(); !slices.Equal(got, wantTop) {
		t.Fatalf("横向拖拽后顶部导航顺序不符：want=%v got=%v", wantTop, got)
	}

	// 4. 右键顶部导航「SSH 主机」并选择「移至快捷列表」，自动实现跨入口互斥迁移。
	if err := tester.RightClick("SSH 主机"); err != nil {
		t.Fatalf("右键顶部导航「SSH 主机」失败: %v", err)
	}
	tester.Frame()
	if err := tester.Click("移至快捷列表"); err != nil {
		t.Fatalf("点击「移至快捷列表」失败: %v", err)
	}
	tester.Frame()
	if a.Prefs.IsSidebarTopNavPinned("ssh") || !a.Prefs.IsSidebarShortcutPinned("ssh") {
		t.Fatalf("右键迁移后 ssh 应仅在快捷列表：top=%v list=%v", a.Prefs.IsSidebarTopNavPinned("ssh"), a.Prefs.IsSidebarShortcutPinned("ssh"))
	}
	assertCleanRailSignals(t, tester)
}

func TestSidebarDualNavOverflowMoreMenus(t *testing.T) {
	extra := []*stubShortcutPlugin{
		{id: "plume.notes", specs: []stateplugins.RailPageSpec{{ID: "notes", Title: "笔记", Icon: icons.FileText, BadgeCount: 2}}},
		{id: "plume.metrics", specs: []stateplugins.RailPageSpec{{ID: "metrics", Title: "监控", Icon: icons.Activity}}},
		{id: "plume.deploy", specs: []stateplugins.RailPageSpec{{ID: "deploy", Title: "部署", Icon: icons.Cloud}}},
		{id: "plume.audit", specs: []stateplugins.RailPageSpec{{ID: "audit", Title: "审计", Icon: icons.Shield}}},
	}
	reg := newExtendedDualNavRegistry(t, extra...)
	a := &state.App{SidebarOpen: true, RT: &state.Runtime{Plugins: reg}}
	// 给顶部导航放 6 项触发横向宽度/数量溢出，同时给快捷列表放 6 项触发纵向数量溢出（>4）。
	a.Prefs.SetSidebarTopNav([]string{stateprefs.SidebarTopNavHome, "scheduled", "ssh", "notes", "metrics", "deploy"})
	a.Prefs.SetSidebarShortcuts([]string{state.SidebarShortcutExtensions, "gallery", "pull-requests", "audit", "extra1"})
	// 把 extra1 换成一个真实存在的注册插件：直接再追加 2 个让快捷列表达 5 项且两入口无交集。
	extra2 := &stubShortcutPlugin{id: "plume.docs", specs: []stateplugins.RailPageSpec{{ID: "docs", Title: "知识库", Icon: icons.BookOpen, BadgeCount: 4}}}
	_ = reg.Register(extra2)
	_ = reg.SetEnabled(extra2.id, true, func(string) stateplugins.HostContext { return nil })
	a.Prefs.SetSidebarTopNav([]string{stateprefs.SidebarTopNavHome, "scheduled", "ssh", "notes", "metrics", "deploy"})
	a.Prefs.SetSidebarShortcuts([]string{state.SidebarShortcutExtensions, "gallery", "pull-requests", "audit", "docs"})

	h := &Host{Sessions: &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }}}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	sidebarW := float32(236)

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.WindowBg))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			BuildSidebar(a, h, p, sidebarW, 1, 40)
		})
		BuildSidebarShortcutsPicker(a, h, p)
	}, 920, 560)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 1. 入口一溢出：末尾应出现「更多顶部导航」图标，且尾部项「部署」隐藏于更多菜单中。
	moreTopRect, okTopMore := tester.Find("更多顶部导航")
	if !okTopMore {
		t.Fatal("入口一超过可见容量时应渲染「更多顶部导航」按钮")
	}
	if moreTopRect.X+moreTopRect.W > sidebarW-6 {
		t.Fatalf("入口一「更多顶部导航」不得溢出侧栏右缘：more=%+v sidebarW=%v", moreTopRect, sidebarW)
	}
	if _, ok := tester.Find("部署"); ok {
		t.Fatal("入口一溢出项「部署」在未打开更多菜单前不应直接露在侧栏")
	}
	if err := tester.Click("更多顶部导航"); err != nil {
		t.Fatalf("点击「更多顶部导航」失败: %v", err)
	}
	tester.Frame()
	if !a.SessionList.Shortcuts.TopMoreOpen || !tester.HasText("部署") {
		t.Fatalf("入口一更多菜单应展开并显示溢出项「部署」：open=%v texts=%q", a.SessionList.Shortcuts.TopMoreOpen, tester.Texts())
	}
	if err := tester.Click("部署"); err != nil {
		t.Fatalf("点击入口一更多菜单中的「部署」失败: %v", err)
	}
	tester.Frame()
	if a.Overlays.ActivePluginRailPage != "deploy" || a.SessionList.Shortcuts.TopMoreOpen {
		t.Fatalf("点击溢出项应切页并关闭更多菜单：page=%q open=%v", a.Overlays.ActivePluginRailPage, a.SessionList.Shortcuts.TopMoreOpen)
	}

	// 2. 入口二溢出（5 项 > 上限 4 项）：第 5 项「知识库」收进「更多快捷功能」行，点击展开菜单并切页。
	if _, ok := tester.Find("知识库"); ok {
		t.Fatal("入口二第 5 项「知识库」在非编辑态应收纳到更多菜单")
	}
	if _, ok := tester.Find("更多快捷功能"); !ok {
		t.Fatal("入口二超过 4 项时底部应渲染「更多快捷功能」入口行")
	}
	if err := tester.Click("更多快捷功能"); err != nil {
		t.Fatalf("点击「更多快捷功能」失败: %v", err)
	}
	tester.Frame()
	if !a.SessionList.Shortcuts.ListMoreOpen || !tester.HasText("知识库") {
		t.Fatalf("入口二更多菜单应展示溢出项「知识库」：open=%v texts=%q", a.SessionList.Shortcuts.ListMoreOpen, tester.Texts())
	}
	if err := tester.Click("知识库"); err != nil {
		t.Fatalf("点击入口二更多菜单中的「知识库」失败: %v", err)
	}
	tester.Frame()
	if a.Overlays.ActivePluginRailPage != "docs" || a.SessionList.Shortcuts.ListMoreOpen {
		t.Fatalf("点击入口二溢出项应打开 docs 页并关闭菜单：page=%q open=%v", a.Overlays.ActivePluginRailPage, a.SessionList.Shortcuts.ListMoreOpen)
	}

	// 3. 进入编辑态时，入口二临时全量展开（5 项全部可见以便拖拽/移除），退出编辑态自动重折叠回 4 项 + 更多。
	a.SessionList.Shortcuts.EditMode = true
	a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
	tester.Frame()
	if _, ok := tester.Find("知识库"); !ok {
		t.Fatal("进入编辑态时入口二应临时展开全部已固定项（含「知识库」）")
	}
	if _, ok := tester.Find("更多快捷功能"); ok {
		t.Fatal("进入编辑态时入口二不应显示「更多快捷功能」占位行")
	}
	a.SessionList.Shortcuts.EditMode = false
	a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
	tester.Frame()
	if _, ok := tester.Find("更多快捷功能"); !ok {
		t.Fatal("退出编辑态后入口二应恢复「更多快捷功能」收纳行")
	}
	assertCleanRailSignals(t, tester)
}

func TestSidebarDualNavPluginPlacementEnforcement(t *testing.T) {
	extra := []*stubShortcutPlugin{
		{id: "plume.toponly", specs: []stateplugins.RailPageSpec{{
			ID: "top-only", Title: "仅顶栏页", Icon: icons.Compass,
			NavPlacement: stateplugins.RailNavPlacementTopBar, DefaultNavSlot: stateplugins.RailNavSlotTopBar,
		}}},
		{id: "plume.listonly", specs: []stateplugins.RailPageSpec{{
			ID: "list-only", Title: "仅快捷页", Icon: icons.Briefcase,
			NavPlacement: stateplugins.RailNavPlacementShortcutList, DefaultNavSlot: stateplugins.RailNavSlotShortcutList,
		}}},
	}
	reg := newExtendedDualNavRegistry(t, extra...)
	a := &state.App{SidebarOpen: true, RT: &state.Runtime{Plugins: reg}}
	h := &Host{Sessions: &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }}}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.WindowBg))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			BuildSidebar(a, h, p, 290, 1, 40)
		})
		BuildSidebarShortcutsPicker(a, h, p)
	}, 920, 560)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 1. 默认态下，锁定唯一入口的插件自动归属对应入口，不串位。
	v := &view{App: a, host: h}
	cat := v.buildShortcutCatalog(locales.In("zh-Hans"))
	topNav, listNav := v.resolveDualNavPinned(cat)
	hasID := func(items []sidebarShortcutItem, id string) bool {
		for _, it := range items {
			if it.ID == id {
				return true
			}
		}
		return false
	}
	if !hasID(topNav, "top-only") || hasID(listNav, "top-only") {
		t.Fatalf("仅顶栏插件必须落入入口一且不出现在入口二：top=%v list=%v", hasID(topNav, "top-only"), hasID(listNav, "top-only"))
	}
	if !hasID(listNav, "list-only") || hasID(topNav, "list-only") {
		t.Fatalf("仅快捷插件必须落入入口二且不出现在入口一：top=%v list=%v", hasID(topNav, "list-only"), hasID(listNav, "list-only"))
	}

	// 2. 即便偏好被手动塞入违规槽位，解析层仍强制执行开发者唯一入口约束。
	a.Prefs.SetSidebarShortcuts([]string{"top-only", "list-only"})
	topNav2, listNav2 := v.resolveDualNavPinned(cat)
	if hasID(listNav2, "top-only") {
		t.Fatal("违反唯一入口约束的 top-only 绝不可出现在入口二")
	}
	a.Prefs.SetSidebarTopNav([]string{stateprefs.SidebarTopNavHome, "list-only"})
	topNav3, _ := v.resolveDualNavPinned(cat)
	if hasID(topNav3, "list-only") {
		t.Fatal("违反唯一入口约束的 list-only 绝不可出现在入口一")
	}
	_ = topNav2

	// 3. 在两套各自独立的自定义浮层中，锁定唯一入口的插件在另一入口中呈禁用态，无法勾选。
	a.Prefs.ResetAllSidebarNav()
	a.SessionList.Shortcuts.TopNavEditMode = true
	a.SessionList.Shortcuts.TopNavPickerOpen = true
	a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
	tester.Frame()
	if _, ok := tester.Find("仅快捷页 · 仅限快捷列表"); !ok {
		t.Fatalf("顶部导航浮层应将 list-only 标注为「仅限快捷列表」，texts=%q", tester.Texts())
	}
	_ = tester.Click("仅快捷页 · 仅限快捷列表")
	tester.Frame()
	if a.Prefs.IsSidebarTopNavPinned("list-only") {
		t.Fatal("禁用态的「仅快捷页」在顶部导航浮层中点击不得生效")
	}

	a.SessionList.Shortcuts.TopNavEditMode = false
	a.SessionList.Shortcuts.TopNavPickerOpen = false
	a.SessionList.Shortcuts.EditMode = true
	a.SessionList.Shortcuts.PickerOpen = true
	a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
	tester.Frame()
	if _, ok := tester.Find("仅顶栏页 · 仅限顶部导航"); !ok {
		t.Fatalf("快捷列表浮层应将 top-only 标注为「仅限顶部导航」，texts=%q", tester.Texts())
	}
	_ = tester.Click("仅顶栏页 · 仅限顶部导航")
	tester.Frame()
	if a.Prefs.IsSidebarShortcutPinned("top-only") {
		t.Fatal("禁用态的「仅顶栏页」在快捷列表浮层中点击不得生效")
	}
	assertCleanRailSignals(t, tester)
}

func dumpEditMotionShot(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("PLUME_DUMP_EDIT_MOTION_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建动效截图目录失败: %v", err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatalf("创建动效截图失败: %v", err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatalf("编码动效截图失败: %v", err)
	}
}

func TestSidebarShortcutEditSlotSmoothMotionNoTearOrOverlap(t *testing.T) {
	reg := newShortcutTestRegistry(t)
	a := &state.App{SidebarOpen: true, RT: &state.Runtime{Plugins: reg}}
	h := &Host{Sessions: &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }}}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = false

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.WindowBg))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			BuildSidebar(a, h, p, 248, 1, 40)
		})
		BuildSidebarShortcutsPicker(a, h, p)
	}, 420, 420)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()
	tester.Advance(400 * time.Millisecond)
	tester.Frame()

	extIdle, ok := tester.Find("插件市场")
	if !ok {
		t.Fatal("未找到静息态「插件市场」行")
	}
	dumpEditMotionShot(t, tester, "00_idle")

	// 1. 进入编辑态：验证平滑展开中段（45ms / 90ms / 150ms）下方行逐帧下移，无滞后跳变，且最终稳定推开 35px。
	a.SessionList.Shortcuts.EditMode = true
	a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
	tester.Frame()
	tester.Advance(45 * time.Millisecond)
	tester.Frame()
	extOpen45, _ := tester.Find("插件市场")
	dumpEditMotionShot(t, tester, "01_open_45ms")

	tester.Advance(45 * time.Millisecond)
	tester.Frame()
	extOpen90, _ := tester.Find("插件市场")
	dumpEditMotionShot(t, tester, "02_open_90ms")

	tester.Advance(60 * time.Millisecond)
	tester.Frame()
	dumpEditMotionShot(t, tester, "03_open_150ms")

	tester.Advance(260 * time.Millisecond)
	tester.Frame()
	extOpenFull, _ := tester.Find("插件市场")
	dumpEditMotionShot(t, tester, "04_open_done")

	if !(extOpen45.Y > extIdle.Y+2 && extOpen90.Y > extOpen45.Y+2 && extOpenFull.Y > extOpen90.Y+1) {
		t.Fatalf("展开过程下方行应平滑逐帧下移：idle=%v 45ms=%v 90ms=%v done=%v", extIdle.Y, extOpen45.Y, extOpen90.Y, extOpenFull.Y)
	}
	if math.Abs(float64((extOpenFull.Y-extIdle.Y)-shortcutEditSlotHeight)) > 1.5 {
		t.Fatalf("完全展开高度应等于固定编辑槽高度 %.1f，实际=%.2f", shortcutEditSlotHeight, extOpenFull.Y-extIdle.Y)
	}

	// 2. 点击「完成」且光标停留在原位：验证前半程快淡出（120ms 处虚线槽已彻底淡出无穿模残影），260ms 稳落原位。
	doneRect, okDone := tester.Find("完成自定义")
	if !okDone {
		t.Fatal("展开后未找到「完成自定义」按钮")
	}
	if err := tester.Click("完成自定义"); err != nil {
		t.Fatalf("点击「完成自定义」失败: %v", err)
	}
	// MyGo 1.0 中 Click/MoveTo 各自推进 16ms 帧时钟，MoveTo 后恰好处于收起 32ms 临界阻尼前段。
	tester.MoveTo(ui.Point{X: doneRect.X + doneRect.W/2, Y: doneRect.Y + doneRect.H/2})
	extClose35, _ := tester.Find("插件市场")
	dumpEditMotionShot(t, tester, "05_close_35ms")
	if _, visibleAt35 := tester.Find("自定义侧栏功能"); !visibleAt35 {
		t.Fatalf("收起 35ms 临界阻尼前段编辑槽应仍在柔和上滑收回，不应瞬间凭空蒸发留白缝（openFull=%v close35=%v idle=%v texts=%q）", extOpenFull.Y, extClose35.Y, extIdle.Y, tester.Texts())
	}

	tester.Advance(32 * time.Millisecond)
	extClose80, _ := tester.Find("插件市场")
	dumpEditMotionShot(t, tester, "06_close_80ms")

	tester.Advance(64 * time.Millisecond)
	dumpEditMotionShot(t, tester, "07_close_160ms")
	if _, stillVisible := tester.Find("自定义侧栏功能"); stillVisible {
		t.Fatal("收起至 160ms 末段时编辑槽应已优雅淡隐，不残留半透明破框")
	}

	tester.Advance(180 * time.Millisecond)
	extCloseDone, _ := tester.Find("插件市场")
	dumpEditMotionShot(t, tester, "08_close_done")

	if !(extClose35.Y < extOpenFull.Y-2 && extClose80.Y < extClose35.Y-1) {
		t.Fatalf("收起过程下方行应平滑逐帧回位：full=%v 35ms=%v 80ms=%v done=%v", extOpenFull.Y, extClose35.Y, extClose80.Y, extCloseDone.Y)
	}
	if math.Abs(float64(extCloseDone.Y-extIdle.Y)) > 0.5 {
		t.Fatalf("收起结束后下方行应精准回到初始高度：want=%v got=%v", extIdle.Y, extCloseDone.Y)
	}
	assertCleanRailSignals(t, tester)
}

func TestSidebarShortcutAddRemoveAndExitToMoreNoWhiteFogOrBounce(t *testing.T) {
	reg := newShortcutTestRegistry(t)
	a := &state.App{SidebarOpen: true, RT: &state.Runtime{Plugins: reg}}
	a.AgentRuntime.SidebarNav.SwitchTo("extensions")
	a.Prefs.SetSidebarShortcuts([]string{state.SidebarShortcutExtensions, "scheduled", "pull-requests", "gallery"})
	h := &Host{Sessions: &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }}}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = false

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.WindowBg))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			BuildSidebar(a, h, p, 248, 1, 40)
		})
		BuildSidebarShortcutsPicker(a, h, p)
	}, 420, 480)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()
	a.SessionList.Shortcuts.EditMode = true
	a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
	tester.Frame()
	tester.Advance(350 * time.Millisecond)
	tester.Frame()

	// 1. 编辑态新增第 5 项「SSH 主机」：验证中段帧单调平滑展开，且整片行区零纯白渐变膏药遮罩（lum 绝不高于侧栏灰底+2）。
	projBeforeAdd, _ := tester.Find("项目")
	a.Prefs.ToggleSidebarShortcut("ssh")
	a.Signals.Notify(kit.DomainSidebar)
	tester.Frame()
	bgR, _, _, _ := tester.Image().At(150, 450).RGBA()
	bgLum := int(bgR >> 8)
	for _, step := range []struct {
		ms   int
		name string
	}{{45, "10_add_45ms"}, {45, "11_add_90ms"}, {70, "12_add_160ms"}} {
		tester.Advance(time.Duration(step.ms) * time.Millisecond)
		tester.Frame()
		dumpEditMotionShot(t, tester, step.name)
		img := tester.Image()
		// 扫描快捷列表区（x=12..236, y=155..335），确认不存在亮于背景的纯白膏药条。
		for y := 155; y < 335; y++ {
			for x := 12; x < 236; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				lum := int((r>>8 + g>>8 + b>>8) / 3)
				if lum > bgLum+2 {
					t.Fatalf("%s 检测到异常纯白遮罩像素 (%d,%d) lum=%d > bgLum=%d+2", step.name, x, y, lum, bgLum)
				}
			}
		}
	}
	tester.Advance(200 * time.Millisecond)
	tester.Frame()
	projAfterAdd, _ := tester.Find("项目")
	if projAfterAdd.Y <= projBeforeAdd.Y+28 {
		t.Fatalf("新增第 5 项后「项目」应平稳下移约 32px：before=%v after=%v", projBeforeAdd.Y, projAfterAdd.Y)
	}

	// 2. 点击「完成」退出编辑态（第 5 项 SSH 主机收敛为「••• 更多 1」）：验证「项目」全程单调向上，0px 逆向暴跌抽搐！
	if err := tester.Click("完成自定义"); err != nil {
		t.Fatalf("点击「完成自定义」失败: %v", err)
	}
	tester.Frame()
	prevY := projAfterAdd.Y
	for _, step := range []struct {
		ms   int
		name string
	}{{25, "20_exit5_25ms"}, {30, "21_exit5_55ms"}, {35, "22_exit5_90ms"}, {45, "23_exit5_135ms"}, {65, "24_exit5_200ms"}, {120, "25_exit5_done"}} {
		tester.Advance(time.Duration(step.ms) * time.Millisecond)
		tester.Frame()
		dumpEditMotionShot(t, tester, step.name)
		projNow, ok := tester.Find("项目")
		if !ok {
			t.Fatalf("%s 未找到「项目」", step.name)
		}
		if projNow.Y > prevY+0.5 {
			t.Fatalf("%s 退出编辑态切换「更多」时「项目」发生逆向暴跌抽搐：prevY=%v nowY=%v", step.name, prevY, projNow.Y)
		}
		prevY = projNow.Y
	}
	if _, ok := tester.Find("更多快捷功能"); !ok {
		t.Fatal("退出编辑态后 5 项应平稳收敛展示「更多快捷功能」行")
	}
	assertCleanRailSignals(t, tester)
}
