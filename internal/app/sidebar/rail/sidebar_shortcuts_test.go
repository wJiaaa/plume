package rail

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type stubShortcutPlugin struct {
	id    string
	specs []stateplugins.RailPageSpec
}

func (p *stubShortcutPlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{ID: p.id, Version: "1.0.0", DefaultEnabled: true, CanDisable: true}
}
func (p *stubShortcutPlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *stubShortcutPlugin) Deactivate(context.Context) error        { return nil }
func (p *stubShortcutPlugin) RailPages(locales.Messages) []stateplugins.RailPageSpec {
	return p.specs
}
func (p *stubShortcutPlugin) BuildRailPage(theme.Palette, locales.Messages, string, float32, float32) {
}

func newShortcutTestRegistry(t *testing.T) *stateplugins.Registry {
	t.Helper()
	reg := stateplugins.NewRegistry()
	plugs := []*stubShortcutPlugin{
		{id: "plume.scheduled", specs: []stateplugins.RailPageSpec{{ID: "scheduled", Title: "定时任务", Icon: icons.Clock, BadgeCount: 2, Order: 30}}},
		{id: "plume.image", specs: []stateplugins.RailPageSpec{{ID: "gallery", Title: "画廊", Icon: icons.Images, Order: 40}}},
		{id: "plume.pr", specs: []stateplugins.RailPageSpec{{ID: "pull-requests", Title: "拉取请求", Icon: icons.GitPullRequestArrow, BadgeCount: 3, Order: 25}}},
		{id: "plume.ssh", specs: []stateplugins.RailPageSpec{{ID: "ssh", Title: "SSH 主机", Icon: icons.Server, BadgeCount: 1, Order: 40}}},
	}
	for _, plug := range plugs {
		if err := reg.Register(plug); err != nil {
			t.Fatalf("注册插件 %s 失败: %v", plug.id, err)
		}
		if err := reg.SetEnabled(plug.id, true, func(string) stateplugins.HostContext { return nil }); err != nil {
			t.Fatalf("启用插件 %s 失败: %v", plug.id, err)
		}
	}
	return reg
}

func TestSidebarShortcutsIdleCleanLongPressRightClickStablePickerAndDrag(t *testing.T) {
	reg := newShortcutTestRegistry(t)
	openNewCount := 0
	a := &state.App{
		SidebarOpen: true,
		RT:          &state.Runtime{Plugins: reg},
	}
	h := &Host{
		Sessions:    &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }},
		OpenSession: func(string) { openNewCount++ },
	}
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

	// 1. 平时悬停快捷区完全零干扰：不出现虚线「+」槽，不露出单行「×」，下方「项目」不抖动。
	projBefore, ok := tester.Find("项目")
	if !ok {
		t.Fatal("未找到「项目」分区标题")
	}
	extRect, ok := tester.Find("插件市场")
	if !ok {
		t.Fatal("未找到「插件市场」行")
	}
	tester.MoveTo(ui.Point{X: extRect.X + 24, Y: extRect.Y + extRect.H/2})
	tester.Advance(500 * time.Millisecond)
	tester.Frame()
	if _, ok := tester.Find("自定义侧栏功能"); ok {
		t.Fatal("普通悬停快捷项时绝不应弹出虚线「+」自定义槽")
	}
	if _, ok := tester.Find("从侧栏移出 插件市场"); ok {
		t.Fatal("普通悬停快捷项时绝不应露出单行移除「×」按钮")
	}
	projHover, _ := tester.Find("项目")
	if math.Abs(float64(projHover.Y-projBefore.Y)) > 0.5 {
		t.Fatalf("普通悬停快捷区不应挤压下方列表导致跳动：before=%v hover=%v", projBefore.Y, projHover.Y)
	}

	// 2. 长按任意快捷行 420ms 触发自定义编辑态与稳锚浮层，且松手不误触发切页。
	galRect, ok := tester.Find("画廊")
	if !ok {
		t.Fatal("未找到「画廊」行")
	}
	gx, gy := galRect.X+24, galRect.Y+galRect.H/2
	tester.MoveTo(ui.Point{X: gx, Y: gy})
	tester.Press(ui.Point{X: gx, Y: gy}, 0)
	tester.Advance(200 * time.Millisecond)
	tester.Frame()
	if a.SessionList.Shortcuts.EditMode || a.SessionList.Shortcuts.PickerOpen {
		t.Fatal("长按仅 200ms 时不应提前进入自定义编辑态")
	}
	tester.Advance(260 * time.Millisecond)
	tester.Frame()
	tester.Release(ui.Point{X: gx, Y: gy})
	tester.Frame()
	if !a.SessionList.Shortcuts.EditMode || !a.SessionList.Shortcuts.PickerOpen {
		t.Fatalf("长按满 420ms 应进入自定义编辑态并打开右侧浮层：edit=%v picker=%v", a.SessionList.Shortcuts.EditMode, a.SessionList.Shortcuts.PickerOpen)
	}
	if a.Overlays.ActivePluginRailPage != "" {
		t.Fatalf("长按松手不应误激活画廊独立页，实际=%q", a.Overlays.ActivePluginRailPage)
	}

	// 3. 虚线「+」槽必须位于「新对话」下方、所有快捷项上方；增删多项时，虚线槽与右侧浮层 Y 坐标 0px 漂移！
	newChatRect, ok1 := tester.Find("新对话")
	addAcc0, ok2 := tester.AccessByRole(ui.RoleButton, "自定义侧栏功能")
	extAcc0, ok3 := tester.AccessByRole(ui.RoleButton, "插件市场")
	picker0, ok4 := tester.AccessByRole(ui.RoleDialog, "自定义侧栏功能")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		t.Fatalf("编辑态关键元素缺失：ok=%v/%v/%v/%v", ok1, ok2, ok3, ok4)
	}
	addRect0, extEditRect := addAcc0.Bounds, extAcc0.Bounds
	if !(addRect0.Y >= newChatRect.Y+newChatRect.H && addRect0.Y+addRect0.H <= extEditRect.Y+1) {
		t.Fatalf("虚线「+」槽应位于「新对话」正下方、所有快捷项正上方：newChat=%+v add=%+v ext=%+v", newChatRect, addRect0, extEditRect)
	}
	for _, clickLabel := range []string{"拉取请求 · 固定到侧栏", "SSH 主机 · 固定到侧栏", "画廊 · 从侧栏移出"} {
		if err := tester.Click(clickLabel); err != nil {
			t.Fatalf("在浮层点击 %q 失败: %v", clickLabel, err)
		}
		tester.Frame()
		addAccNow, _ := tester.AccessByRole(ui.RoleButton, "自定义侧栏功能")
		addNow := addAccNow.Bounds
		pickerNow, okP := tester.AccessByRole(ui.RoleDialog, "自定义侧栏功能")
		if !okP {
			t.Fatalf("点击 %q 后自定义浮层意外关闭", clickLabel)
		}
		if math.Abs(float64(addNow.Y-addRect0.Y)) > 0.5 || math.Abs(float64(pickerNow.Bounds.Y-picker0.Bounds.Y)) > 0.5 {
			t.Fatalf("增删项(%s)时虚线槽与浮层 Y 坐标必须纹丝不动：add0=%v addNow=%v picker0=%v pickerNow=%v",
				clickLabel, addRect0.Y, addNow.Y, picker0.Bounds.Y, pickerNow.Bounds.Y)
		}
	}

	// 4. 点「恢复默认」恢复默认快捷项，Esc 关闭浮层后留在编辑态，点「完成自定义」退出编辑态。
	if err := tester.Click("恢复默认"); err != nil {
		t.Fatalf("点击「恢复默认」失败: %v", err)
	}
	tester.Frame()
	if a.Prefs.HasCustomSidebarShortcuts() {
		t.Fatal("恢复默认后 HasCustomSidebarShortcuts 应为 false")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if a.SessionList.Shortcuts.PickerOpen || !a.SessionList.Shortcuts.EditMode {
		t.Fatalf("按 Esc 关浮层后应保留编辑态便于继续排顺序：picker=%v edit=%v", a.SessionList.Shortcuts.PickerOpen, a.SessionList.Shortcuts.EditMode)
	}
	if err := tester.Click("从侧栏移出 画廊"); err != nil {
		t.Fatalf("编辑态点击行尾移除按钮失败: %v", err)
	}
	tester.Frame()
	if a.Prefs.IsSidebarShortcutPinned("gallery") {
		t.Fatal("编辑态点击「×」应移出画廊")
	}
	if err := tester.Click("完成自定义"); err != nil {
		t.Fatalf("点击「完成」退出编辑态失败: %v", err)
	}
	tester.Frame()
	if a.SessionList.Shortcuts.EditMode {
		t.Fatal("点击「完成」后应退出编辑态")
	}
	if _, ok := tester.Find("自定义侧栏功能"); ok {
		t.Fatal("退出编辑态后顶部虚线槽应收起隐藏")
	}

	// 5. 右键「画廊」弹出上下文菜单，点击「从侧栏移出」；右键「新对话」弹出上下文菜单进入自定义浮层。
	a.Prefs.ResetAllSidebarNav()
	a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
	tester.Frame()
	if err := tester.RightClick("画廊"); err != nil {
		t.Fatalf("右键「画廊」失败: %v", err)
	}
	tester.Frame()
	if a.SessionList.Shortcuts.ContextMenu == nil || !tester.HasText("自定义快捷功能") || !tester.HasText("从侧栏移出") {
		t.Fatalf("右键快捷项应弹出含自定义与移出的上下文菜单，texts=%q", tester.Texts())
	}
	if err := tester.Click("从侧栏移出"); err != nil {
		t.Fatalf("点击右键菜单「从侧栏移出」失败: %v", err)
	}
	tester.Frame()
	if a.Prefs.IsSidebarShortcutPinned("gallery") {
		t.Fatal("点击右键菜单「从侧栏移出」后应移除画廊")
	}

	// 右键「新对话」弹出上下文菜单并点「自定义快捷功能」。
	if err := tester.RightClick("新对话"); err != nil {
		t.Fatalf("右键「新对话」失败: %v", err)
	}
	tester.Frame()
	if err := tester.Click("自定义快捷功能"); err != nil {
		t.Fatalf("点击「新对话」右键菜单「自定义快捷功能」失败: %v", err)
	}
	tester.Frame()
	if !a.SessionList.Shortcuts.EditMode || !a.SessionList.Shortcuts.PickerOpen {
		t.Fatal("经「新对话」右键菜单应进入自定义编辑态并打开浮层")
	}
	if err := tester.Click("完成自定义"); err != nil {
		t.Fatalf("退出编辑态失败: %v", err)
	}
	tester.Frame()

	// 6. 长按「新对话」420ms 同样可进入自定义编辑态，且不误触发新建会话。
	rNew, _ := tester.Find("新对话")
	tester.MoveTo(ui.Point{X: rNew.X + 24, Y: rNew.Y + rNew.H/2})
	tester.Press(ui.Point{X: rNew.X + 24, Y: rNew.Y + rNew.H/2}, 0)
	tester.Advance(450 * time.Millisecond)
	tester.Frame()
	tester.Release(ui.Point{X: rNew.X + 24, Y: rNew.Y + rNew.H/2})
	tester.Frame()
	if !a.SessionList.Shortcuts.EditMode || openNewCount != 0 {
		t.Fatalf("长按「新对话」420ms 应进入自定义编辑态且不误新建会话：edit=%v openNew=%d", a.SessionList.Shortcuts.EditMode, openNewCount)
	}
	a.SessionList.Shortcuts.EditMode = false
	a.SessionList.Shortcuts.PickerOpen = false
	a.Prefs.ResetAllSidebarNav()
	a.Prefs.ToggleSidebarShortcut("pull-requests")
	a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
	tester.Frame()

	// 7. 静息态短按直接切页、再点切回；按住拖动直接重排且不误触发长按或切页。
	if err := tester.Click("定时任务"); err != nil {
		t.Fatalf("短按「定时任务」失败: %v", err)
	}
	tester.Frame()
	if a.Overlays.ActivePluginRailPage != "scheduled" {
		t.Fatalf("短按应打开 scheduled 页，实际=%q", a.Overlays.ActivePluginRailPage)
	}
	if err := tester.Click("定时任务"); err != nil {
		t.Fatalf("再次短按「定时任务」失败: %v", err)
	}
	tester.Frame()
	if a.Overlays.ActivePluginRailPage != "" {
		t.Fatalf("再次短按当前激活项应切回聊天，实际=%q", a.Overlays.ActivePluginRailPage)
	}

	rExt, ok1 := tester.Find("插件市场")
	rPR, ok2 := tester.Find("拉取请求")
	if !ok1 || !ok2 {
		t.Fatalf("未找到拖拽起止项：ok=%v/%v", ok1, ok2)
	}
	tester.MoveTo(ui.Point{X: rExt.X + 24, Y: rExt.Y + rExt.H/2})
	tester.Press(ui.Point{X: rExt.X + 24, Y: rExt.Y + rExt.H/2}, 0)
	tester.MoveTo(ui.Point{X: rExt.X + 24, Y: rPR.Y + rPR.H - 2})
	tester.Frame()
	tester.Release(ui.Point{X: rExt.X + 24, Y: rPR.Y + rPR.H - 2})
	tester.Frame()
	wantReordered := []string{state.SidebarShortcutGallery, "pull-requests", state.SidebarShortcutExtensions}
	if got := a.Prefs.ResolvedSidebarShortcuts(); !slices.Equal(got, wantReordered) {
		t.Fatalf("拖拽重排顺序不匹配：want=%v got=%v", wantReordered, got)
	}
	if a.SessionList.Shortcuts.EditMode || a.AgentRuntime.SidebarNav.IsExtensions() {
		t.Fatal("拖拽重排松手不应误进编辑态或打开插件市场")
	}

	// 8. 插件热停用自动隐藏，热重启后自动恢复。
	if err := reg.SetEnabled("plume.image", false, func(string) stateplugins.HostContext { return nil }); err != nil {
		t.Fatalf("停用画廊失败: %v", err)
	}
	a.Signals.Notify(kit.DomainSidebar, kit.DomainPlugins)
	tester.Frame()
	if _, ok := tester.Find("画廊"); ok {
		t.Fatal("停用插件后快捷项应自动隐藏")
	}
	if err := reg.SetEnabled("plume.image", true, func(string) stateplugins.HostContext { return nil }); err != nil {
		t.Fatalf("重启画廊失败: %v", err)
	}
	a.Signals.Notify(kit.DomainSidebar, kit.DomainPlugins)
	tester.Frame()
	if _, ok := tester.Find("画廊"); !ok {
		t.Fatal("重新启用插件后应自动恢复先前固定项")
	}
	assertCleanRailSignals(t, tester)
}

func TestSidebarShortcutsEnterExitCollapseAnimation(t *testing.T) {
	reg := newShortcutTestRegistry(t)
	a := &state.App{
		SidebarOpen: true,
		RT:          &state.Runtime{Plugins: reg},
	}
	h := &Host{
		Sessions: &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }},
	}
	// 非减弱动效：验证新增项自 0 平滑展开、移出项原地平滑收拢，而非硬闪现/硬蒸发。
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = false

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.WindowBg))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			BuildSidebar(a, h, p, 248, 1, 40)
		})
	}, 920, 560)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()
	projIdle, _ := tester.Find("项目")

	// 新增「拉取请求」：100ms 时下方「项目」应处于平滑过渡中间位，400ms 后稳定落位（+32px）。
	a.Prefs.ToggleSidebarShortcut("pull-requests")
	a.Signals.Notify(kit.DomainSidebar)
	tester.Frame()
	tester.Advance(90 * time.Millisecond)
	tester.Frame()
	projMid, _ := tester.Find("项目")
	tester.Advance(350 * time.Millisecond)
	tester.Frame()
	projDone, _ := tester.Find("项目")
	if !(projMid.Y > projIdle.Y+2 && projMid.Y < projDone.Y-2) {
		t.Fatalf("新增快捷项应通过平滑高度过渡推开下方列表：idle=%v mid=%v done=%v", projIdle.Y, projMid.Y, projDone.Y)
	}

	// 移出「画廊」：90ms 时应处于收拢中段（仍在原地保活 LeavingCollapses），400ms 后彻底收拢消失。
	a.Prefs.ToggleSidebarShortcut("gallery")
	a.Signals.Notify(kit.DomainSidebar)
	tester.Frame()
	tester.Advance(90 * time.Millisecond)
	tester.Frame()
	projExitMid, _ := tester.Find("项目")
	if !(projExitMid.Y < projDone.Y-2 && projExitMid.Y > projIdle.Y+2) {
		t.Fatalf("移出快捷项应原地平滑收拢：done=%v exitMid=%v idle=%v", projDone.Y, projExitMid.Y, projIdle.Y)
	}
	tester.Advance(350 * time.Millisecond)
	tester.Frame()
	projExitDone, _ := tester.Find("项目")
	if math.Abs(float64(projExitDone.Y-projIdle.Y)) > 1 {
		t.Fatalf("移出动画结束后应回到原高度：want=%v got=%v", projIdle.Y, projExitDone.Y)
	}
	if len(a.SessionList.Shortcuts.LeavingCollapses) != 0 {
		t.Fatalf("退场动画完成后应清理 LeavingCollapses，剩余=%v", a.SessionList.Shortcuts.LeavingCollapses)
	}
	assertCleanRailSignals(t, tester)
}

func TestSidebarShortcutsNarrowWindowAutoClosesDrawer(t *testing.T) {
	reg := newShortcutTestRegistry(t)
	a := &state.App{
		SidebarOpen: true,
		RT:          &state.Runtime{Plugins: reg},
	}
	h := &Host{
		Sessions: &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }},
	}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.WindowBg))
		BuildSidebarDrawer(a, h, p, 40)
	}, 640, 560)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	if err := tester.Click("画廊"); err != nil {
		t.Fatalf("窄窗抽屉点击「画廊」失败: %v", err)
	}
	tester.Frame()
	if a.Overlays.ActivePluginRailPage != "gallery" || a.SidebarOpen {
		t.Fatalf("窄窗抽屉点击快捷功能后应打开页面并自动收起抽屉：page=%q open=%v", a.Overlays.ActivePluginRailPage, a.SidebarOpen)
	}
	assertCleanRailSignals(t, tester)
}

func TestSidebarFooterToolsNotifySkinAndUpdate(t *testing.T) {
	skinHits := 0
	updateHits := 0
	a := &state.App{SidebarOpen: true}
	a.Host.Upd.Status = state.UpdateReady
	a.Host.Upd.Version = "2.5.0"
	h := &Host{
		Sessions:                &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }},
		HasUpdateIndicator:      func() bool { return true },
		OpenSkinStudio:          func() { skinHits++ },
		OpenUpdateDialog:        func() { updateHits++ },
		UnreadNotificationCount: func() int { return 2 },
	}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.WindowBg))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			BuildSidebar(a, h, p, 248, 1, 40)
		})
	}, 360, 560)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	m := locales.In("zh-Hans")
	skinRect, ok := tester.Find(m.SkinStudioTitle())
	if !ok {
		t.Fatal("左下角底栏应包含换肤工坊图标按钮")
	}
	tester.MoveTo(ui.Point{X: skinRect.X + skinRect.W/2, Y: skinRect.Y + skinRect.H/2})
	tester.Frame()
	if !a.SkinStudio.RailHovered {
		t.Fatal("悬停左下角换肤工坊按钮应置位 SkinStudio.RailHovered 以触发快捷换肤浮层")
	}
	if err := tester.Click(m.SkinStudioTitle()); err != nil {
		t.Fatalf("点击左下角换肤工坊按钮失败: %v", err)
	}
	if skinHits != 1 {
		t.Fatalf("点击换肤工坊按钮应触发 OpenSkinStudio，实际=%d", skinHits)
	}

	if err := tester.Click(m.RailNotifications()); err != nil {
		t.Fatalf("点击左下角通知按钮失败: %v", err)
	}
	tester.Frame()
	if !a.Overlays.NotifyMenuOpen {
		t.Fatal("点击左下角通知按钮应打开通知中心浮层")
	}
	if err := tester.Click(m.RailNotifications()); err != nil {
		t.Fatalf("再次点击左下角通知按钮失败: %v", err)
	}
	tester.Frame()
	if a.Overlays.NotifyMenuOpen {
		t.Fatal("再次点击通知按钮应关闭通知中心浮层")
	}

	if err := tester.Click(m.RailUpdateLabel()); err != nil {
		t.Fatalf("点击左下角更新按钮失败: %v", err)
	}
	if updateHits != 1 {
		t.Fatalf("点击左下角更新按钮应打开独立更新弹窗，实际=%d", updateHits)
	}
	assertCleanRailSignals(t, tester)
}

func TestSidebarShortcutsPickerMinimalSingleLineStyle(t *testing.T) {
	reg := newShortcutTestRegistry(t)
	a := &state.App{
		SidebarOpen: true,
		RT:          &state.Runtime{Plugins: reg},
	}
	a.SessionList.Shortcuts.EditMode = true
	a.SessionList.Shortcuts.PickerOpen = true
	h := &Host{
		Sessions: &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }},
	}

	for _, dark := range []bool{false, true} {
		p := kit.PlumePalette(dark, state.AccentPresets[0].Color, 0.5)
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
		tester.Frame()

		picker, ok := tester.AccessByRole(ui.RoleDialog, "自定义侧栏功能")
		if !ok {
			t.Fatalf("dark=%v 未找到自定义侧栏浮层", dark)
		}
		if picker.Bounds.W > 232 {
			t.Fatalf("dark=%v 自定义侧栏浮层应为紧凑菜单宽度（<=232），实际=%v", dark, picker.Bounds.W)
		}
		for _, forbidden := range []string{"3/5", "技能、连接器与插件市场", "拖拽左侧条目可排序"} {
			if tester.HasText(forbidden) {
				t.Fatalf("dark=%v 自定义侧栏浮层不应显示冗余文案 %q，texts=%q", dark, forbidden, tester.Texts())
			}
		}

		rowRect, ok := tester.Find("拉取请求 · 固定到侧栏")
		if !ok {
			t.Fatalf("dark=%v 未找到未固定项「拉取请求」", dark)
		}
		if rowRect.H > 36 {
			t.Fatalf("dark=%v 自定义侧栏条目应为紧凑单行（<=36px），实际=%v", dark, rowRect.H)
		}

		// 验证无浅蓝图标底托：单行图标区及整张浮层不应出现明显饱和蓝色像素。
		img := tester.Image()
		bluePixels := 0
		for y := int(picker.Bounds.Y) + 2; y < int(picker.Bounds.Y+picker.Bounds.H)-2; y++ {
			for x := int(picker.Bounds.X) + 2; x < int(picker.Bounds.X+picker.Bounds.W)-2; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				r8, g8, b8 := int(r>>8), int(g>>8), int(b>>8)
				if b8-r8 > 32 && b8-g8 > 14 {
					bluePixels++
				}
			}
		}
		if bluePixels > 0 {
			t.Fatalf("dark=%v 自定义侧栏浮层不应残留蓝色底托块装饰，检测到蓝色像素=%d", dark, bluePixels)
		}

		// 验证悬停背景高亮反馈与点击切换状态。
		sampleX, sampleY := int(rowRect.X+rowRect.W-30), int(rowRect.Y+rowRect.H/2)
		beforeR, beforeG, beforeB, _ := img.At(sampleX, sampleY).RGBA()
		tester.MoveTo(ui.Point{X: rowRect.X + rowRect.W/2, Y: rowRect.Y + rowRect.H/2})
		tester.Frame()
		tester.Advance(220 * time.Millisecond)
		tester.Frame()
		hoverImg := tester.Image()
		afterR, afterG, afterB, _ := hoverImg.At(sampleX, sampleY).RGBA()
		if beforeR == afterR && beforeG == afterG && beforeB == afterB {
			t.Fatalf("dark=%v 悬停自定义侧栏条目应呈现背景高亮反馈", dark)
		}
		// 悬停停留触发 Tooltip 时应显示在浮层右侧，不遮挡菜单内上下条目。
		tester.Advance(600 * time.Millisecond)
		tester.Frame()
		if tip, ok := tester.AccessByRole(ui.RoleTooltip, ""); ok && tip.Bounds.X < picker.Bounds.X+picker.Bounds.W-2 {
			t.Fatalf("dark=%v 自定义侧栏条目 Tooltip 应锚定在浮层右侧避免遮挡相邻行：picker=%+v tip=%+v", dark, picker.Bounds, tip.Bounds)
		}
		if err := tester.Click("拉取请求 · 固定到侧栏"); err != nil {
			t.Fatalf("dark=%v 点击固定拉取请求失败: %v", dark, err)
		}
		tester.Frame()
		if !a.Prefs.IsSidebarShortcutPinned("pull-requests") {
			t.Fatalf("dark=%v 点击后应将拉取请求固定到侧栏", dark)
		}
		assertCleanRailSignals(t, tester)
		a.Prefs.ResetSidebarShortcuts()
	}
}
