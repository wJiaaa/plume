package rail

import (
	"context"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	sidebarext "plume/internal/app/sidebar/extensions"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type stubRailPagePlugin struct {
	id    string
	specs []stateplugins.RailPageSpec
}

func (p *stubRailPagePlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             p.id,
		Version:        "1.0.0",
		DefaultEnabled: true,
		CanDisable:     true,
	}
}
func (p *stubRailPagePlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *stubRailPagePlugin) Deactivate(context.Context) error        { return nil }
func (p *stubRailPagePlugin) RailPages(locales.Messages) []stateplugins.RailPageSpec {
	return p.specs
}
func (p *stubRailPagePlugin) BuildRailPage(*ui.Context, theme.Palette, locales.Messages, string, float32, float32) {
}

func colorClose(got color.RGBA, want ui.Color, tol int) bool {
	dr := int(got.R) - int(want.R)
	dg := int(got.G) - int(want.G)
	db := int(got.B) - int(want.B)
	if dr < 0 {
		dr = -dr
	}
	if dg < 0 {
		dg = -dg
	}
	if db < 0 {
		db = -db
	}
	return dr <= tol && dg <= tol && db <= tol
}

func rectHasColor(t *testing.T, tester *ui.Tester, rect ui.Rect, want ui.Color, tol int) bool {
	t.Helper()
	img := tester.Image()
	b := img.Bounds()
	x0 := max(b.Min.X, int(rect.X))
	y0 := max(b.Min.Y, int(rect.Y))
	x1 := min(b.Max.X, int(rect.X+rect.W))
	y1 := min(b.Max.Y, int(rect.Y+rect.H))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if colorClose(img.RGBAAt(x, y), want, tol) {
				return true
			}
		}
	}
	return false
}

func TestRailPluginPagesEmptyContributionNoChange(t *testing.T) {
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	countButtons := func(reg *stateplugins.Registry) int {
		a := &state.App{
			RT: &state.Runtime{Plugins: reg},
		}
		h := &Host{
			ToggleCmdK:              func(*ui.Context) {},
			UnreadNotificationCount: func() int { return 0 },
			HasUpdateIndicator:      func() bool { return false },
			EffectiveDarkTarget:     func(*ui.Context) bool { return false },
			HasActiveStudioSkin:     func() bool { return false },
		}

		tester := ui.NewTester(func(c *ui.Context) {
			c.Root().Background(p.Shell)
			BuildRail(a, h, c, p, 0)
		}, 80, 480)
		tester.SetLocale("zh-Hans")
		tester.Frame()

		if _, ok := tester.Find("对话"); !ok {
			t.Fatal("空贡献下应保留活动栏「对话」入口")
		}
		extLabel := (sidebarext.Labels{}).Resolve().RailExtensions
		if _, ok := tester.Find(extLabel); !ok {
			t.Fatalf("空贡献下应保留活动栏「%s」入口", extLabel)
		}
		n := 0
		for _, info := range tester.AccessAll() {
			if info.Role == ui.RoleButton {
				n++
			}
		}
		return n
	}

	nilCount := countButtons(nil)
	emptyRegCount := countButtons(stateplugins.NewRegistry())
	if nilCount != emptyRegCount || nilCount == 0 {
		t.Fatalf("无 RailPageContributor 时活动栏按钮集合应零变化：nil=%d emptyReg=%d", nilCount, emptyRegCount)
	}
}

func TestRailPluginPagesOrderBadgeAndToggle(t *testing.T) {
	reg := stateplugins.NewRegistry()
	stub := &stubRailPagePlugin{
		id: "plume.test-rail-pages",
		specs: []stateplugins.RailPageSpec{
			{ID: "monitor", Title: "监控面板", Tooltip: "查看实时监控", Icon: icons.Layers, BadgeCount: 0, Order: 20},
			{ID: "scheduled", Title: "定时任务", Tooltip: "管理定时任务", Icon: icons.Clock, BadgeCount: 2, Order: 10},
		},
	}
	if err := reg.Register(stub); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })

	a := &state.App{
		RT: &state.Runtime{Plugins: reg},
	}
	h := &Host{
		ToggleCmdK:              func(*ui.Context) {},
		UnreadNotificationCount: func() int { return 0 },
		HasUpdateIndicator:      func() bool { return false },
		EffectiveDarkTarget:     func(*ui.Context) bool { return false },
		HasActiveStudioSkin:     func() bool { return false },
	}

	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		BuildRail(a, h, c, p, 0)
	}, 80, 480)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 1. 按 Order 排序渲染，且携带各自 Tooltip。
	schedRect, ok := tester.Find("定时任务")
	if !ok {
		t.Fatal("应渲染插件活动栏入口「定时任务」")
	}
	monRect, ok := tester.Find("监控面板")
	if !ok {
		t.Fatal("应渲染插件活动栏入口「监控面板」")
	}
	if !(schedRect.Y < monRect.Y) {
		t.Fatalf("插件活动栏按钮应按 Order 升序排列：scheduled.Y=%v monitor.Y=%v", schedRect.Y, monRect.Y)
	}
	if acc, ok := tester.Access("定时任务"); !ok || acc.Description != "管理定时任务" {
		t.Fatalf("插件活动栏入口应挂接 Tooltip 描述，got=%+v ok=%v", acc, ok)
	}

	// 2. BadgeCount > 0 在右上角渲染红色未读点，BadgeCount == 0 不渲染红点。
	badgeZone := func(r ui.Rect) ui.Rect {
		return ui.Rect{X: r.X + r.W/2, Y: r.Y, W: r.W / 2, H: r.H / 2}
	}
	if !rectHasColor(t, tester, badgeZone(schedRect), p.Danger, 28) {
		t.Fatalf("BadgeCount=2 时「定时任务」右上角应渲染红色未读点徽标")
	}
	if rectHasColor(t, tester, badgeZone(monRect), p.Danger, 28) {
		t.Fatalf("BadgeCount=0 时「监控面板」不应渲染未读红点")
	}

	// 清零 BadgeCount 后红点消失。
	stub.specs[1].BadgeCount = 0
	tester.Frame()
	if rectHasColor(t, tester, badgeZone(schedRect), p.Danger, 28) {
		t.Fatalf("BadgeCount 清零后「定时任务」红点应消失")
	}

	// 3. 点击打开插件页，再次点击同入口切回聊天。
	if err := tester.Click("定时任务"); err != nil {
		t.Fatalf("点击「定时任务」失败: %v", err)
	}
	tester.Frame()
	if a.Overlays.ActivePluginRailPage != "scheduled" {
		t.Fatalf("首次点击应打开 scheduled 插件页，实际=%q", a.Overlays.ActivePluginRailPage)
	}
	if !rectHasColor(t, tester, schedRect, p.CardHover, 12) {
		t.Fatalf("激活态插件活动栏按钮应呈现 CardHover 高亮底色")
	}

	if err := tester.Click("定时任务"); err != nil {
		t.Fatalf("再次点击「定时任务」失败: %v", err)
	}
	tester.Frame()
	if a.Overlays.ActivePluginRailPage != "" {
		t.Fatalf("再次点击已激活插件页入口应切回聊天，实际=%q", a.Overlays.ActivePluginRailPage)
	}

	// 4. 在扩展中心页点击插件页入口应打开插件页并同步收起扩展中心页。
	a.AgentRuntime.SidebarNav.SwitchTo(stateext.PageExtensions)
	tester.Frame()
	if err := tester.Click("定时任务"); err != nil {
		t.Fatalf("从扩展页点击「定时任务」失败: %v", err)
	}
	tester.Frame()
	if a.Overlays.ActivePluginRailPage != "scheduled" || a.AgentRuntime.SidebarNav.IsExtensions() {
		t.Fatalf("打开插件页应同步离开扩展中心页：active=%q ext=%v", a.Overlays.ActivePluginRailPage, a.AgentRuntime.SidebarNav.IsExtensions())
	}

	// 5. 在插件页点击「插件市场」入口应清空 ActivePluginRailPage 并进入扩展页。
	extLabel := (sidebarext.Labels{}).Resolve().RailExtensions
	if err := tester.Click(extLabel); err != nil {
		t.Fatalf("点击「%s」失败: %v", extLabel, err)
	}
	tester.Frame()
	if a.Overlays.ActivePluginRailPage != "" || !a.AgentRuntime.SidebarNav.IsExtensions() {
		t.Fatalf("点击「扩展」应清空插件页并进入扩展页：active=%q ext=%v", a.Overlays.ActivePluginRailPage, a.AgentRuntime.SidebarNav.IsExtensions())
	}

	// 6. 打开插件页后点击「对话」入口应清空 ActivePluginRailPage 回到聊天。
	a.OpenPluginRailPage("monitor")
	tester.Frame()
	if err := tester.Click("对话"); err != nil {
		t.Fatalf("点击「对话」失败: %v", err)
	}
	tester.Frame()
	if a.Overlays.ActivePluginRailPage != "" || !a.AgentRuntime.SidebarNav.IsChats() {
		t.Fatalf("点击「对话」应清空插件页并留在对话页：active=%q page=%q", a.Overlays.ActivePluginRailPage, a.AgentRuntime.SidebarNav.Page())
	}

	// 7. 设置页打开时点击原激活插件页入口，应收起设置页并停留在插件页而非误关。
	a.OpenPluginRailPage("scheduled")
	a.Settings.SettingsOpen = true
	tester.Frame()
	if err := tester.Click("定时任务"); err != nil {
		t.Fatalf("设置页开启时点击「定时任务」失败: %v", err)
	}
	tester.Frame()
	if a.Settings.SettingsOpen || a.Overlays.ActivePluginRailPage != "scheduled" {
		t.Fatalf("设置页开启时点击插件入口应关闭设置并展示该插件页：settings=%v active=%q", a.Settings.SettingsOpen, a.Overlays.ActivePluginRailPage)
	}
}
