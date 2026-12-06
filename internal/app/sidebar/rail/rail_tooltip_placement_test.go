package rail

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func saveVerifyShot(t *testing.T, img *image.RGBA, name string) {
	t.Helper()
	dir := os.Getenv("PLUME_VERIFY_SHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", name, err)
	}
}

func hoverAndFindTooltip(t *testing.T, tester *ui.Tester, targetLabel string) (btn, tip ui.AccessInfo) {
	t.Helper()
	btn, ok := tester.Access(targetLabel)
	if !ok {
		t.Fatalf("未找到目标控件 %q", targetLabel)
	}
	tester.Move(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
	for range 8 {
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
	}
	tip, ok = tester.AccessByRole(ui.RoleTooltip, "")
	if !ok {
		t.Fatalf("悬停 %q 后未弹出 Tooltip（btn=%+v）", targetLabel, btn.Bounds)
	}
	return btn, tip
}

func rectsOverlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
}

// TestRailAndTopEdgeTooltipPlacement 复现并锁定左侧活动栏顶部「对话」Tooltip 遮挡 macOS 红绿灯、
// 遮挡相邻图标，以及侧栏顶部「新对话」与顶栏按钮 Tooltip 错位的问题。
func TestRailAndTopEdgeTooltipPlacement(t *testing.T) {
	const topBarH float32 = 40

	reg := stateplugins.NewRegistry()
	stub := &stubRailPagePlugin{
		id: "plume.test-tooltip-rail",
		specs: []stateplugins.RailPageSpec{
			{ID: "scheduled", Title: "定时任务", Tooltip: "管理定时任务", Icon: icons.Clock, Order: 10},
		},
	}
	if err := reg.Register(stub); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })

	a := &state.App{
		SidebarOpen: true,
		RT:          &state.Runtime{Plugins: reg},
	}
	a.Host.Upd.Status = state.UpdateAvailable
	a.Host.Upd.Version = "9.9.9"
	h := &Host{
		Sessions: &sidebarsess.Host{
			HasAnyOverlayOpen: func() bool { return false },
		},
		ToggleCmdK:              func(*ui.Context) {},
		UnreadNotificationCount: func() int { return 0 },
		HasUpdateIndicator:      func() bool { return true },
		EffectiveDarkTarget:     func(*ui.Context) bool { return false },
		HasActiveStudioSkin:     func() bool { return false },
	}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
			BuildRail(a, h, c, p, topBarH)
			ui.Column(c).Width(240).FillHeight().Padding(topBarH, 0, 0, 0).Children(func() {
				(&view{App: a, host: h.orEmpty()}).buildSidebarInner(c, p, "", &a.SidebarScroll)
			})
		})
		BuildTopToolbarForPage(a, h, c, p, 86, topBarH, true, nil)
	}, 640, 520)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// macOS 左上角红绿灯区域（宽约 76px，高 topBarH）。
	trafficLightsRect := ui.Rect{X: 0, Y: 0, W: 76, H: topBarH}

	// 1. 左侧活动栏全部按钮的 Tooltip 均应锚定在按钮右侧，不侵入红绿灯区域，也不遮挡上下相邻按钮。
	m := locales.In("zh-Hans")
	railLabels := []string{
		"对话",
		"插件市场",
		"定时任务",
		m.RailSearch(),
		m.RailNotifications(),
		m.RailUpdateLabel(),
		m.RailThemeToggleLabel(),
		m.SettingsTitle(),
	}
	chatBtn, _ := tester.Access("对话")
	for _, label := range railLabels {
		btn, tip := hoverAndFindTooltip(t, tester, label)
		if tip.Bounds.X < btn.Bounds.X+btn.Bounds.W {
			t.Fatalf("活动栏按钮 %q 的 Tooltip 应位于右侧：btn=%+v tip=%+v", label, btn.Bounds, tip.Bounds)
		}
		if rectsOverlap(tip.Bounds, trafficLightsRect) {
			t.Fatalf("活动栏按钮 %q 的 Tooltip 不得遮挡 macOS 红绿灯区：traffic=%+v tip=%+v", label, trafficLightsRect, tip.Bounds)
		}
		if label == "插件市场" && rectsOverlap(tip.Bounds, chatBtn.Bounds) {
			t.Fatalf("活动栏按钮 %q 的 Tooltip 不得遮挡上方「对话」图标：chat=%+v tip=%+v", label, chatBtn.Bounds, tip.Bounds)
		}
		// 移开指针清理当前 Tooltip，避免跨按钮残留。
		tester.Move(500, 400)
		tester.Advance(50 * time.Millisecond)
		tester.Frame()
	}

	// 2. 顶部工具栏侧栏开关与侧栏顶部「新对话」按钮的 Tooltip 均应位于下方，不侵入顶栏或遮挡上方按钮。
	for _, label := range []string{m.ToolbarCollapseSidebar(kit.ShortcutLabel("B")), m.MenuNewChat()} {
		btn, tip := hoverAndFindTooltip(t, tester, label)
		if tip.Bounds.Y < btn.Bounds.Y+btn.Bounds.H {
			t.Fatalf("顶部边缘控件 %q 的 Tooltip 应位于下方：btn=%+v tip=%+v", label, btn.Bounds, tip.Bounds)
		}
		tester.Move(500, 400)
		tester.Advance(50 * time.Millisecond)
		tester.Frame()
	}
}

// TestRailInteractiveHoverClickAndThemeSnapshots 覆盖浅/深色下悬停弹出右侧 Tooltip、点击切换插件页、
// 悬停底部设置与顶部新对话等真实交互状态，并在设置 PLUME_VERIFY_SHOT_DIR 时导出截图供视觉验收。
func TestRailInteractiveHoverClickAndThemeSnapshots(t *testing.T) {
	const topBarH float32 = 40
	m := locales.In("zh-Hans")

	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		reg := stateplugins.NewRegistry()
		stub := &stubRailPagePlugin{
			id: "plume.test-interactive-rail",
			specs: []stateplugins.RailPageSpec{
				{ID: "pr", Title: "拉取请求", Tooltip: "拉取请求", Icon: icons.GitPullRequestArrow, Order: 10},
				{ID: "scheduled", Title: "定时任务", Tooltip: "定时任务", Icon: icons.Clock, Order: 20},
				{ID: "gallery", Title: "画廊", Tooltip: "画廊", Icon: icons.FileImage, Order: 30},
				{ID: "ssh", Title: "SSH 主机", Tooltip: "SSH 主机", Icon: icons.Server, Order: 40},
			},
		}
		if err := reg.Register(stub); err != nil {
			t.Fatalf("Register failed: %v", err)
		}
		reg.ConfigureEnabled(func(string, bool) bool { return true })

		a := &state.App{
			SidebarOpen: true,
			RT:          &state.Runtime{Plugins: reg},
		}
		h := &Host{
			Sessions:                &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }},
			ToggleCmdK:              func(*ui.Context) {},
			UnreadNotificationCount: func() int { return 1 },
			HasUpdateIndicator:      func() bool { return false },
			EffectiveDarkTarget:     func(*ui.Context) bool { return dark },
			HasActiveStudioSkin:     func() bool { return false },
		}
		p := kit.PlumePalette(dark, state.AccentPresets[0].Color, 0.5)
		p.Reduced = false

		tester := ui.NewTester(func(c *ui.Context) {
			c.Root().Background(p.Shell)
			ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
				BuildRail(a, h, c, p, topBarH)
				ui.Column(c).Width(240).FillHeight().Padding(topBarH, 0, 0, 0).Background(p.SidebarSurface).BorderWidth(1, 1, 0, 1).BorderColor(p.LineFloat).Children(func() {
					(&view{App: a, host: h.orEmpty()}).buildSidebarInner(c, p, "", &a.SidebarScroll)
				})
			})
			// 绘制 macOS 窗口红黄绿控制按钮示意点，直观核验 Tooltip 不再遮挡红绿灯区。
			ui.Row(c).Absolute().Left(14).Top(14).Gap(8).IgnoreInput(true).Children(func() {
				ui.Box(c).Size(12, 12).Radius(6).Background(ui.Hex("#ff5f57"))
				ui.Box(c).Size(12, 12).Radius(6).Background(ui.Hex("#febc2e"))
				ui.Box(c).Size(12, 12).Radius(6).Background(ui.Hex("#28c840"))
			})
			BuildTopToolbarForPage(a, h, c, p, 86, topBarH, true, nil)
		}, 380, 520)
		tester.SetDark(dark)
		tester.SetLocale("zh-Hans")
		tester.Frame()

		// 交互 1：悬停「对话」按钮（原截图 Bug 位置）
		btnChat, tipChat := hoverAndFindTooltip(t, tester, "对话")
		if tipChat.Bounds.X < btnChat.Bounds.X+btnChat.Bounds.W || tipChat.Bounds.Y < topBarH {
			t.Fatalf("%s 悬停对话 Tooltip 位置异常：btn=%+v tip=%+v", mode, btnChat.Bounds, tipChat.Bounds)
		}
		saveVerifyShot(t, tester.Image(), mode+"_hover_chat")

		// 交互 2：点击「定时任务」切换激活态并悬停查看右侧 Tooltip + 指针旋转
		if err := tester.Click("定时任务"); err != nil {
			t.Fatalf("%s 点击定时任务失败：%v", mode, err)
		}
		tester.Frame()
		if a.Overlays.ActivePluginRailPage != "scheduled" {
			t.Fatalf("%s 点击定时任务后未切到 scheduled，实际=%q", mode, a.Overlays.ActivePluginRailPage)
		}
		tester.Move(340, 480)
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
		btnSched, tipSched := hoverAndFindTooltip(t, tester, "定时任务")
		if tipSched.Bounds.X < btnSched.Bounds.X+btnSched.Bounds.W {
			t.Fatalf("%s 定时任务 Tooltip 应位于右侧：btn=%+v tip=%+v", mode, btnSched.Bounds, tipSched.Bounds)
		}
		saveVerifyShot(t, tester.Image(), mode+"_hover_scheduled")

		// 交互 3：悬停底部「设置」齿轮查看右侧 Tooltip + 齿轮旋转微动效
		btnSet, tipSet := hoverAndFindTooltip(t, tester, m.SettingsTitle())
		if tipSet.Bounds.X < btnSet.Bounds.X+btnSet.Bounds.W {
			t.Fatalf("%s 设置 Tooltip 应位于右侧：btn=%+v tip=%+v", mode, btnSet.Bounds, tipSet.Bounds)
		}
		saveVerifyShot(t, tester.Image(), mode+"_hover_settings")

		// 交互 4：悬停侧栏顶部「新对话」查看下方 Tooltip 不遮挡顶栏导航按钮
		btnNew, tipNew := hoverAndFindTooltip(t, tester, m.MenuNewChat())
		if tipNew.Bounds.Y < btnNew.Bounds.Y+btnNew.Bounds.H {
			t.Fatalf("%s 新对话 Tooltip 应位于下方：btn=%+v tip=%+v", mode, btnNew.Bounds, tipNew.Bounds)
		}
		saveVerifyShot(t, tester.Image(), mode+"_hover_newchat")
	}
}
