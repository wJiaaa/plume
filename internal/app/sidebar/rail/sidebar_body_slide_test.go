// sidebar_body_slide_test.go 验证侧栏主体方案 A「轻推淡入」的方向切换、60ms 退场卸载、220ms 收敛、同主体零位移、连点折返、减弱动效瞬切、无重影及抽屉隔离。
package rail

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// slideStubSidebarSpec 为切换动画测试提供带可点击满宽按钮的自定义侧栏页面夹具。
type slideStubSidebarSpec struct {
	pageID      string
	headerText  string
	actionLabel string
	clicked     int
}

func (sb *slideStubSidebarSpec) build(req stateplugins.PageSidebarReq) {
	ui.Column().Key(req.KeyPrefix+"slide-stub-"+sb.pageID).Style(s.Grow(1), s.Width(s.Fill), s.Padding(8, 10), s.Gap(6)).Children(func() {
		ui.Text(sb.headerText).Style(s.FontSize(13), s.TextColor(theme.Peek().Ink))
		btn := ui.ButtonBase().Key(req.KeyPrefix+"slide-stub-btn-"+sb.pageID).Style(
			s.Width(s.Fill), s.Height(32), s.Padding(0, 10), s.Radius(theme.Peek().RBtn), s.Cursor(s.CursorPointer),
		).Label(sb.actionLabel)
		btn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text(sb.actionLabel).Style(s.FontSize(13), s.TextColor(theme.Peek().Ink), s.SingleLine(true))
			})
		})
		btn.OnClick(func() { sb.clicked++ })
	})
}

type slideTestFixture struct {
	app    *state.App
	host   *Host
	pr     *slideStubSidebarSpec
	ops    *slideStubSidebarSpec
	opened string
}

func newSlideTestFixture(t *testing.T, sessionCount int) *slideTestFixture {
	t.Helper()
	pr := &slideStubSidebarSpec{pageID: testSidebarShortcutPullRequests, headerText: "PR 侧栏头部", actionLabel: "PR 侧栏操作"}
	ops := &slideStubSidebarSpec{pageID: testSidebarShortcutHosts, headerText: "运维侧栏头部", actionLabel: "运维侧栏操作"}
	pages := []stateplugins.RailPageSpec{
		{ID: testSidebarShortcutPullRequests, Title: "拉取请求", Tooltip: "拉取请求", Icon: icons.GitPullRequestArrow, Order: 10},
		{ID: testSidebarShortcutHosts, Title: "主机监控", Tooltip: "主机监控", Icon: icons.Server, Order: 20},
		{ID: testSidebarShortcutScheduled, Title: "定时任务", Tooltip: "定时任务", Icon: icons.Clock, Order: 30},
	}
	sidebars := map[string]*slideStubSidebarSpec{
		pr.pageID:  pr,
		ops.pageID: ops,
	}

	sessions := make([]session.Summary, 0, max(1, sessionCount))
	for i := range max(1, sessionCount) {
		sessions = append(sessions, session.Summary{
			ID:        fmt.Sprintf("s%d", i+1),
			Title:     fmt.Sprintf("常规聊天会话 %d", i+1),
			UpdatedAt: int64(1700000000 - i*60),
		})
	}
	fx := &slideTestFixture{pr: pr, ops: ops}
	fx.app = &state.App{SidebarOpen: true, Sessions: sessions}
	fx.app.Prefs.SetSidebarTopNav([]string{state.SidebarTopNavHome, testSidebarShortcutPullRequests, testSidebarShortcutHosts, testSidebarShortcutScheduled})
	fx.app.Prefs.SetSidebarShortcuts([]string{state.SidebarShortcutExtensions})
	fx.host = &Host{
		Sessions: &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }},
		PluginSlotsHost: PluginSlotsHost{
			RailPages: func(locales.Messages) []stateplugins.RailPageSpec { return pages },
			HasRailPageSidebar: func(pageID string) bool {
				_, ok := sidebars[pageID]
				return ok
			},
			BuildRailPageSidebar: func(_ locales.Messages, req stateplugins.PageSidebarReq) {
				if sb, ok := sidebars[req.PageID]; ok {
					sb.build(req)
				}
			},
		},
		OpenSession: func(id string) { fx.opened = id },
	}
	return fx
}

func newPermanentSidebarTester(t *testing.T, a *state.App, h *Host, reduced bool, sidebarW float32) *ui.Tester {
	t.Helper()
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = reduced
	tester := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Current().Root().Style(s.Background(p.WindowBg))
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
				BuildSidebar(a, h, sidebarW, 1, 40)
			})
		})
	}, 920, 560)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()
	return tester
}

func mustFind(t *testing.T, tester *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tester.Find(label)
	if !ok {
		t.Fatalf("未找到控件 %q，当前文本=%q", label, tester.Texts())
	}
	return r
}

func mustClick(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	if err := tester.Click(label); err != nil {
		t.Fatalf("点击 %q 失败: %v", label, err)
	}
}

func stepFrame(tester *ui.Tester, d time.Duration) {
	if d > 16*time.Millisecond {
		tester.Advance(d - 16*time.Millisecond)
		return
	}
	if d > 0 {
		tester.Advance(d)
		return
	}
	tester.Frame()
}

// shiftX 返回经视口可能裁切后控件相对静置位的水平位移（向左为负、向右为正）。
func shiftX(cur, rest ui.Rect) float32 {
	if cur.X < rest.X {
		// 左侧被裁切或左移时以右缘差为准，避免左缘被 Clip 夹住。
		return (cur.X + cur.W) - (rest.X + rest.W)
	}
	return cur.X - rest.X
}

// assertNudgedLeft 断言控件处于方案 A 向左轻移范围内（-maxDist <= shift <= -minDist）。
func assertNudgedLeft(t *testing.T, label string, cur, rest ui.Rect, minDist, maxDist float32) {
	t.Helper()
	dx := shiftX(cur, rest)
	if cur.W <= 0 || dx > -minDist || dx < -maxDist {
		t.Fatalf("%s 应处于向左轻推范围 [-%.1f, -%.1f]：dx=%.2f cur=%+v rest=%+v", label, maxDist, minDist, dx, cur, rest)
	}
}

// assertNudgedRight 断言控件处于方案 A 向右轻移范围内（minDist <= shift <= maxDist）。
func assertNudgedRight(t *testing.T, label string, cur, rest ui.Rect, minDist, maxDist float32) {
	t.Helper()
	dx := shiftX(cur, rest)
	if cur.W <= 0 || dx < minDist || dx > maxDist {
		t.Fatalf("%s 应处于向右轻推范围 [%.1f, %.1f]：dx=%.2f cur=%+v rest=%+v", label, minDist, maxDist, dx, cur, rest)
	}
}

func assertRectNear(t *testing.T, label string, got, want ui.Rect, tol float64) {
	t.Helper()
	if math.Abs(float64(got.X-want.X)) > tol || math.Abs(float64(got.Y-want.Y)) > tol || math.Abs(float64(got.W-want.W)) > tol {
		t.Fatalf("%s 坐标应归位/静止：got=%+v want=%+v tol=%.1f", label, got, want, tol)
	}
}

func TestSidebarBodySlideDirectionAndStaticChrome(t *testing.T) {
	const sidebarW = float32(248)
	fx := newSlideTestFixture(t, 24)
	tester := newPermanentSidebarTester(t, fx.app, fx.host, false, sidebarW)
	stepFrame(tester, 300*time.Millisecond)

	m := locales.In("zh-Hans")
	homeRest := mustFind(t, tester, "主页")
	newChatRest := mustFind(t, tester, m.MenuNewChat())
	settingsRest := mustFind(t, tester, m.SettingsTitle())
	if math.Abs(float64(newChatRest.X-10)) > 0.5 || math.Abs(float64(newChatRest.Y-86)) > 0.5 {
		t.Fatalf("默认主体「新对话」应与原位置 0px 齐平（X=10, Y=86），实际=%+v", newChatRest)
	}

	// 验证绝对定位面板内的默认会话列表可正常滚轮滚动且可点击。
	firstSess := mustFind(t, tester, "常规聊天会话 1")
	tester.Wheel(ui.Point{X: firstSess.X + firstSess.W/2, Y: firstSess.Y + firstSess.H/2}, 0, 120, false, 0)
	stepFrame(tester, 300*time.Millisecond)
	if fx.app.SidebarScroll == nil || fx.app.SidebarScroll.Y() <= 0 {
		var sy float32
		if fx.app.SidebarScroll != nil {
			sy = fx.app.SidebarScroll.Y()
		}
		t.Fatalf("默认主体内 NativeScroll 应可正常滚动，scrollY=%v", sy)
	}
	mustClick(t, tester, "常规聊天会话 5")
	if fx.opened != "s5" {
		t.Fatalf("默认主体滚动后点击会话应正常打开 s5，实际=%q", fx.opened)
	}

	assertChromeStatic := func(phase string) {
		t.Helper()
		homeNow := mustFind(t, tester, "主页")
		if math.Abs(float64(homeNow.X-homeRest.X)) > 0.5 || math.Abs(float64(homeNow.Y-homeRest.Y)) > 0.5 {
			t.Fatalf("%s 顶部导航胶囊坐标不应移动：rest=%+v now=%+v", phase, homeRest, homeNow)
		}
		assertRectNear(t, phase+" 底部设置栏", mustFind(t, tester, m.SettingsTitle()), settingsRest, 0.5)
	}

	// 1. 向右切：主页(0) -> pr(1)
	mustClick(t, tester, "拉取请求")
	stepFrame(tester, 55*time.Millisecond)
	assertNudgedLeft(t, "主页->PR 退场默认层(55ms)", mustFind(t, tester, m.MenuNewChat()), newChatRest, 2, sidebarSlideExitDist+0.5)
	assertNudgedRight(t, "主页->PR 入场 PR 层(55ms)", mustFind(t, tester, "PR 侧栏操作"), newChatRest, 3, sidebarSlideEnterDist+0.5)
	assertChromeStatic("主页->PR 中段")

	// 超过 60ms（65ms）退场旧层应立即卸载，入场层仍在收尾轻推（< 220ms）。
	stepFrame(tester, 10*time.Millisecond)
	if _, still := tester.Find(m.MenuNewChat()); still {
		t.Fatal("主页->PR 65ms（>60ms）后默认退场层应已卸载")
	}
	assertNudgedRight(t, "主页->PR 入场 PR 层(65ms)", mustFind(t, tester, "PR 侧栏操作"), newChatRest, 0.5, sidebarSlideEnterDist)

	// 超过 220ms（240ms）应完全收敛归位。
	stepFrame(tester, 175*time.Millisecond)
	prRest := mustFind(t, tester, "PR 侧栏操作")
	if math.Abs(float64(prRest.X-10)) > 0.5 || math.Abs(float64(prRest.W-newChatRest.W)) > 0.5 {
		t.Fatalf("PR 收敛后应归位到 X=10 且满宽：got=%+v wantW=%v", prRest, newChatRest.W)
	}
	mustClick(t, tester, "PR 侧栏操作")
	if fx.pr.clicked != 1 {
		t.Fatalf("PR 收敛后点击交互应正常，clicked=%d", fx.pr.clicked)
	}

	// 2. 继续向右切：pr(1) -> ops(2)
	mustClick(t, tester, "主机监控")
	stepFrame(tester, 32*time.Millisecond)
	assertNudgedLeft(t, "PR->运维 退场 PR 层", mustFind(t, tester, "PR 侧栏操作"), prRest, 2, sidebarSlideExitDist+0.5)
	assertNudgedRight(t, "PR->运维 入场运维层", mustFind(t, tester, "运维侧栏操作"), prRest, 3, sidebarSlideEnterDist+0.5)
	assertChromeStatic("PR->运维 中段")

	stepFrame(tester, 33*time.Millisecond)
	if _, still := tester.Find("PR 侧栏操作"); still {
		t.Fatal("PR->运维 65ms 后 PR 退场层应已卸载")
	}
	stepFrame(tester, 175*time.Millisecond)
	opsRest := mustFind(t, tester, "运维侧栏操作")
	if math.Abs(float64(opsRest.X-10)) > 0.5 {
		t.Fatalf("运维页收敛后应归位到 X=10：got=%+v", opsRest)
	}

	// 3. 向左切回：ops(2) -> 主页(0)
	mustClick(t, tester, "主页")
	stepFrame(tester, 32*time.Millisecond)
	assertNudgedRight(t, "运维->主页 退场运维层", mustFind(t, tester, "运维侧栏操作"), opsRest, 2, sidebarSlideExitDist+0.5)
	assertNudgedLeft(t, "运维->主页 入场默认层", mustFind(t, tester, m.MenuNewChat()), newChatRest, 3, sidebarSlideEnterDist+0.5)
	assertChromeStatic("运维->主页 中段")

	stepFrame(tester, 33*time.Millisecond)
	if _, still := tester.Find("运维侧栏操作"); still {
		t.Fatal("运维->主页 65ms 后运维退场层应已卸载")
	}
	stepFrame(tester, 175*time.Millisecond)
	assertRectNear(t, "运维->主页 收敛归位", mustFind(t, tester, m.MenuNewChat()), newChatRest, 0.5)
	assertCleanRailSignals(t, tester)
}

func TestSidebarBodySlideSkipsSameBodyAndTracksNavOrder(t *testing.T) {
	const sidebarW = float32(248)
	fx := newSlideTestFixture(t, 1)
	tester := newPermanentSidebarTester(t, fx.app, fx.host, false, sidebarW)
	stepFrame(tester, 300*time.Millisecond)

	m := locales.In("zh-Hans")
	newChatRest := mustFind(t, tester, m.MenuNewChat())

	// 主页(0) -> 定时任务(3) -> 插件市场(列表) -> 定时任务(3)：同为默认主体，全程零位移。
	for _, target := range []string{"定时任务", "插件市场", "定时任务"} {
		mustClick(t, tester, target)
		for _, step := range []time.Duration{0, 40 * time.Millisecond, 80 * time.Millisecond, 200 * time.Millisecond} {
			stepFrame(tester, step)
			assertRectNear(t, "同主体切换("+target+")新对话静止", mustFind(t, tester, m.MenuNewChat()), newChatRest, 0.5)
		}
	}

	// 停在定时任务(order=3)后点左侧主机监控(order=2)：因 navOrder 已同步为 3，应向左切（运维层从左入，默认向右撤）。
	mustClick(t, tester, "主机监控")
	stepFrame(tester, 55*time.Millisecond)
	assertNudgedRight(t, "定时任务->运维 退场默认层", mustFind(t, tester, m.MenuNewChat()), newChatRest, 2, sidebarSlideExitDist+0.5)
	assertNudgedLeft(t, "定时任务->运维 入场运维层", mustFind(t, tester, "运维侧栏操作"), newChatRest, 3, sidebarSlideEnterDist+0.5)
	assertCleanRailSignals(t, tester)
}

func TestSidebarBodySlideRapidInterruptAndTurnaround(t *testing.T) {
	const sidebarW = float32(248)
	fx := newSlideTestFixture(t, 1)
	tester := newPermanentSidebarTester(t, fx.app, fx.host, false, sidebarW)
	stepFrame(tester, 300*time.Millisecond)

	m := locales.In("zh-Hans")
	newChatRest := mustFind(t, tester, m.MenuNewChat())

	// 1. 三页连点打断：主页(0) -> pr(1) -> [90ms，已淡入可见] -> ops(2)
	mustClick(t, tester, "拉取请求")
	stepFrame(tester, 90*time.Millisecond)
	prMid := mustFind(t, tester, "PR 侧栏操作")
	if prMid.X <= newChatRest.X+1 {
		t.Fatalf("中段 PR 应在右侧轻推中：rect=%+v", prMid)
	}

	mustClick(t, tester, "主机监控")
	prInterrupt := mustFind(t, tester, "PR 侧栏操作")
	if math.Abs(float64(prInterrupt.X-prMid.X)) > 1.5 {
		t.Fatalf("三页连点打断瞬间 PR 应承接当前中段位置而非闪回 0：mid=%+v interrupt=%+v", prMid, prInterrupt)
	}
	stepFrame(tester, 20*time.Millisecond)
	prOut20, opsIn20 := mustFind(t, tester, "PR 侧栏操作"), mustFind(t, tester, "运维侧栏操作")
	if shiftX(prOut20, newChatRest) >= shiftX(prInterrupt, newChatRest)-2 {
		t.Fatalf("三页连点后 PR 应顺势向左撤出：before=%+v after=%+v", prInterrupt, prOut20)
	}
	assertNudgedRight(t, "连点后运维入场层", opsIn20, newChatRest, 3, sidebarSlideEnterDist+0.5)

	stepFrame(tester, 45*time.Millisecond)
	if _, hasPR := tester.Find("PR 侧栏操作"); hasPR {
		t.Fatal("三页连点 65ms 后 PR 退场层应已卸载")
	}

	stepFrame(tester, 180*time.Millisecond)
	if _, hasDef := tester.Find(m.MenuNewChat()); hasDef {
		t.Fatal("三页连点收敛后不应残留默认层")
	}
	opsDone := mustFind(t, tester, "运维侧栏操作")
	if math.Abs(float64(opsDone.X-10)) > 0.5 || math.Abs(float64(opsDone.W-newChatRest.W)) > 0.5 {
		t.Fatalf("三页连点收敛后运维层应精准归位：got=%+v", opsDone)
	}

	// 2. 快速折返打断（A -> B -> A）：
	// 2a. 20ms 时运维层仍未开始淡入（透明度为 0），折返时直接跳过退场以避免空白超过 2 帧。
	mustClick(t, tester, "主页")
	stepFrame(tester, 260*time.Millisecond)
	mustClick(t, tester, "主机监控")
	stepFrame(tester, 20*time.Millisecond)
	mustClick(t, tester, "主页")
	if _, stillOps := tester.Find("运维侧栏操作"); stillOps {
		t.Fatal("20ms 未淡入前折返应立即跳过不可见退场层")
	}
	stepFrame(tester, 260*time.Millisecond)
	assertRectNear(t, "未淡入折返收敛默认面板归位", mustFind(t, tester, m.MenuNewChat()), newChatRest, 0.5)

	// 2b. 95ms 时运维层已淡入可见，折返时应承接原位顺势向右撤出绝不倒车，且 65ms 后卸载。
	mustClick(t, tester, "主机监控")
	stepFrame(tester, 95*time.Millisecond)
	opsMid2 := mustFind(t, tester, "运维侧栏操作")

	mustClick(t, tester, "主页")
	opsRev0 := mustFind(t, tester, "运维侧栏操作")
	if math.Abs(float64(opsRev0.X-opsMid2.X)) > 1.5 {
		t.Fatalf("折返瞬间运维层应承接原位零跳变：%v -> %v", opsMid2.X, opsRev0.X)
	}

	stepFrame(tester, 20*time.Millisecond)
	opsRev20, defRev20 := mustFind(t, tester, "运维侧栏操作"), mustFind(t, tester, m.MenuNewChat())
	if opsRev20.X <= opsRev0.X+2 {
		t.Fatalf("折返 20ms 退场运维层应顺势继续向右撤出绝不倒车：opsX %v -> %v", opsRev0.X, opsRev20.X)
	}
	assertNudgedLeft(t, "折返 20ms 入场默认层", defRev20, newChatRest, 3, sidebarSlideEnterDist+0.5)

	stepFrame(tester, 45*time.Millisecond)
	if _, stillOps := tester.Find("运维侧栏操作"); stillOps {
		t.Fatal("折返 65ms 后运维退场层应已卸载")
	}
	stepFrame(tester, 180*time.Millisecond)
	assertRectNear(t, "折返收敛默认面板归位", mustFind(t, tester, m.MenuNewChat()), newChatRest, 0.5)
	assertCleanRailSignals(t, tester)
}

func TestSidebarBodySlideReducedMotionInstantCut(t *testing.T) {
	const sidebarW = float32(248)
	fx := newSlideTestFixture(t, 1)
	tester := newPermanentSidebarTester(t, fx.app, fx.host, true, sidebarW)

	m := locales.In("zh-Hans")
	newChatRest := mustFind(t, tester, m.MenuNewChat())

	mustClick(t, tester, "拉取请求")
	tester.Frame()
	if _, still := tester.Find(m.MenuNewChat()); still {
		t.Fatal("减弱动效切换后不应残留默认退场层")
	}
	prNow := mustFind(t, tester, "PR 侧栏操作")
	if math.Abs(float64(prNow.X-10)) > 0.5 || math.Abs(float64(prNow.W-newChatRest.W)) > 0.5 {
		t.Fatalf("减弱动效切换后 PR 应即刻满宽归位：got=%+v wantW=%v", prNow, newChatRest.W)
	}

	mustClick(t, tester, "主页")
	tester.Frame()
	if _, still := tester.Find("PR 侧栏操作"); still {
		t.Fatal("减弱动效切回主页后不应残留 PR 退场层")
	}
	assertRectNear(t, "减弱动效切回主页归位", mustFind(t, tester, m.MenuNewChat()), newChatRest, 0.5)
	assertCleanRailSignals(t, tester)
}

func TestSidebarBodySlideDrawerIsolation(t *testing.T) {
	const sidebarW = float32(248)
	fx := newSlideTestFixture(t, 1)
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = false

	permTester := newPermanentSidebarTester(t, fx.app, fx.host, false, sidebarW)
	drawerTester := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Current().Root().Style(s.Background(p.WindowBg))
			BuildSidebarDrawer(fx.app, fx.host, 40)
		})
	}, 520, 560)
	drawerTester.SetLocale("zh-Hans")
	t.Cleanup(func() { drawerTester.SetLocale("") })
	drawerTester.Frame()

	stepFrame(permTester, 300*time.Millisecond)
	stepFrame(drawerTester, 300*time.Millisecond)

	m := locales.In("zh-Hans")
	mustFind(t, permTester, m.MenuNewChat())
	drawerRest := mustFind(t, drawerTester, m.MenuNewChat())

	// 切换至 PR 页：常驻侧栏先推进至收敛，抽屉按自身独立时钟仍停留在 55ms 双层中段，验证零状态串扰。
	fx.app.OpenPluginRailPage(testSidebarShortcutPullRequests)
	fx.app.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
	permTester.Frame()
	drawerTester.Frame()

	stepFrame(permTester, 260*time.Millisecond)
	if _, still := permTester.Find(m.MenuNewChat()); still {
		t.Fatal("常驻侧栏 260ms 后应已收敛")
	}

	stepFrame(drawerTester, 55*time.Millisecond)
	assertNudgedLeft(t, "抽屉向右切退场层", mustFind(t, drawerTester, m.MenuNewChat()), drawerRest, 2, sidebarSlideExitDist+0.5)
	assertNudgedRight(t, "抽屉向右切入场层", mustFind(t, drawerTester, "PR 侧栏操作"), drawerRest, 3, sidebarSlideEnterDist+0.5)

	stepFrame(drawerTester, 65*time.Millisecond)
	if _, still := drawerTester.Find(m.MenuNewChat()); still {
		t.Fatal("抽屉 120ms 后退场层应已卸载")
	}
	stepFrame(drawerTester, 120*time.Millisecond)
	drawerPRDone := mustFind(t, drawerTester, "PR 侧栏操作")
	if math.Abs(float64(drawerPRDone.X-drawerRest.X)) > 0.5 || math.Abs(float64(drawerPRDone.W-drawerRest.W)) > 0.5 {
		t.Fatalf("抽屉收敛后 PR 面板应归位到抽屉左内边距：got=%+v rest=%+v", drawerPRDone, drawerRest)
	}

	// 抽屉切回主页（向左切）：验证独立反向轻推与收敛归位。
	fx.app.LeavePluginRailPage()
	fx.app.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
	drawerTester.Frame()
	stepFrame(drawerTester, 55*time.Millisecond)
	assertNudgedRight(t, "抽屉切回退场 PR 层", mustFind(t, drawerTester, "PR 侧栏操作"), drawerPRDone, 2, sidebarSlideExitDist+0.5)
	assertNudgedLeft(t, "抽屉切回入场默认层", mustFind(t, drawerTester, m.MenuNewChat()), drawerRest, 3, sidebarSlideEnterDist+0.5)

	stepFrame(drawerTester, 65*time.Millisecond)
	if _, still := drawerTester.Find("PR 侧栏操作"); still {
		t.Fatal("抽屉切回 120ms 后 PR 退场层应已卸载")
	}
	stepFrame(drawerTester, 120*time.Millisecond)
	assertRectNear(t, "抽屉切回收敛默认面板归位", mustFind(t, drawerTester, m.MenuNewChat()), drawerRest, 0.5)
	assertCleanRailSignals(t, permTester)
	assertCleanRailSignals(t, drawerTester)
}

func TestSidebarBodySlideDoesNotRemountLeavingPane(t *testing.T) {
	const sidebarW = float32(248)
	fx := newSlideTestFixture(t, 2)
	mounts := map[string]int{}
	origBuild := fx.host.BuildRailPageSidebar
	fx.host.BuildRailPageSidebar = func(m locales.Messages, req stateplugins.PageSidebarReq) {
		mounts[req.PageID]++
		origBuild(m, req)
	}

	tester := newPermanentSidebarTester(t, fx.app, fx.host, false, sidebarW)
	stepFrame(tester, 300*time.Millisecond)

	// 1. 进入 PR 后再切回主页：PR 作为退场层滑出时应复用原存活节点，绝不重复挂载第二份子树。
	mustClick(t, tester, "拉取请求")
	stepFrame(tester, 260*time.Millisecond)
	if mounts[testSidebarShortcutPullRequests] != 1 {
		t.Fatalf("首次进入 PR 侧栏应仅挂载 1 次，实际=%d", mounts[testSidebarShortcutPullRequests])
	}

	mustClick(t, tester, "主页")
	stepFrame(tester, 55*time.Millisecond)
	if mounts[testSidebarShortcutPullRequests] != 1 {
		t.Fatalf("离开 PR 侧栏滑出退场时不得重新挂载 PR，实际挂载次数=%d", mounts[testSidebarShortcutPullRequests])
	}
	stepFrame(tester, 220*time.Millisecond)

	// 2. 快速折返（主页 -> 运维 -> [95ms] -> 主页）：运维侧栏仅挂载 1 次，不得因转退场而重挂。
	mustClick(t, tester, "主机监控")
	stepFrame(tester, 95*time.Millisecond)
	mustClick(t, tester, "主页")
	stepFrame(tester, 30*time.Millisecond)
	if mounts[testSidebarShortcutHosts] != 1 {
		t.Fatalf("快速折返时运维侧栏应仅挂载 1 次，实际=%d", mounts[testSidebarShortcutHosts])
	}
	stepFrame(tester, 220*time.Millisecond)
	assertCleanRailSignals(t, tester)
}

func TestTopNavCapsuleLabelWidthStableDuringSpring(t *testing.T) {
	const sidebarW = float32(248)
	fx := newSlideTestFixture(t, 1)
	tester := newPermanentSidebarTester(t, fx.app, fx.host, false, sidebarW)
	stepFrame(tester, 300*time.Millisecond)

	// 稳定在主页后点击「拉取请求」，逐帧推进至胶囊宽处于半展开中段（约 50~62px）：
	// 此时 label-wrap 净宽仍足以露出首字「拉」，但扣去左右 15px 内边距后若允许文本收缩就会退化成「…」。
	mustClick(t, tester, "拉取请求")
	var midRect ui.Rect
	foundMid := false
	for range 12 {
		tester.Advance(12 * time.Millisecond)
		r := mustFind(t, tester, "拉取请求")
		if r.W >= 50 && r.W <= 62 {
			midRect = r
			foundMid = true
			break
		}
	}
	if !foundMid {
		t.Fatalf("未捕获到顶栏胶囊半展开中段（预期宽 50~62px），当前=%+v", mustFind(t, tester, "拉取请求"))
	}

	// 检查首字区域上半部（y 在胶囊高度 28%~50%，高于「…」底线圆点区）是否有明显文字墨迹：
	// 背景参考点取胶囊内部顶缘居中（避开圆角外背景与图标），若文本被压缩成「…」或空，则上半字形区几乎与胶囊底色同色。
	img := tester.Image()
	bg := img.RGBAAt(int(midRect.X+midRect.W/2), int(midRect.Y)+3)
	x0, x1 := int(midRect.X)+29, min(int(midRect.X+midRect.W)-2, int(midRect.X)+44)
	y0, y1 := int(midRect.Y)+8, int(midRect.Y)+15
	inkPixels := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			px := img.RGBAAt(x, y)
			diff := absInt(int(px.R)-int(bg.R)) + absInt(int(px.G)-int(bg.G)) + absInt(int(px.B)-int(bg.B))
			if diff >= 30 {
				inkPixels++
			}
		}
	}
	if inkPixels < 8 {
		t.Fatalf("顶栏胶囊半展开中段(W=%.1f)首字上半区仅检测到 %d 个墨迹像素（疑似被压缩成省略号）", midRect.W, inkPixels)
	}
	stepFrame(tester, 350*time.Millisecond)
	assertCleanRailSignals(t, tester)
}

func regionInkPeak(img *image.RGBA, r ui.Rect, bg color.RGBA) float64 {
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(r.X))))
	x1 := min(b.Max.X, int(math.Ceil(float64(r.X+r.W))))
	y0 := max(b.Min.Y, int(math.Floor(float64(r.Y))))
	y1 := min(b.Max.Y, int(math.Ceil(float64(r.Y+r.H))))
	var peak int
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			px := img.RGBAAt(x, y)
			d := max(absInt(int(px.R)-int(bg.R)), max(absInt(int(px.G)-int(bg.G)), absInt(int(px.B)-int(bg.B))))
			if d > peak {
				peak = d
			}
		}
	}
	return float64(peak)
}

func saveSidebarSwitchStrip(t *testing.T, name string, frames []image.Image) {
	t.Helper()
	if os.Getenv("PLUME_CHROME3_SHOTS") != "1" || len(frames) == 0 {
		return
	}
	dir := filepath.Join("..", "..", "..", "..", "notes", "agy", "shots", "chrome-3")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const gap = 6
	totalW, maxH := 0, 0
	for i, img := range frames {
		b := img.Bounds()
		totalW += b.Dx()
		if i > 0 {
			totalW += gap
		}
		if b.Dy() > maxH {
			maxH = b.Dy()
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, totalW, maxH))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.RGBA{226, 232, 240, 255}}, image.Point{}, draw.Src)
	x := 0
	for _, img := range frames {
		b := img.Bounds()
		draw.Draw(dst, image.Rect(x, 0, x+b.Dx(), b.Dy()), img, b.Min, draw.Src)
		x += b.Dx() + gap
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, dst); err != nil {
		t.Fatal(err)
	}
}

func cropSidebarPane(img image.Image, w, h int) image.Image {
	b := img.Bounds()
	rect := image.Rect(b.Min.X, b.Min.Y, min(b.Max.X, b.Min.X+w), min(b.Max.Y, b.Min.Y+h))
	out := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(out, out.Bounds(), img, rect.Min, draw.Src)
	return out
}

func TestSidebarBodySlideNoGhostOverlapOrLongBlank(t *testing.T) {
	// 1. 状态机全透明度 × 全相位校验：任何时刻较淡层 <= 0.05，任意 16ms 帧相位连续空白 <= 2 帧，>=60ms 旧层卸载。
	for _, startAlpha := range []float32{1, 0.8, 0.5, 0.25, 0.1, 0.05, 0.02, 0} {
		st := &sidebarBodySlideState{
			initialized: true, direction: 1, leavingStartAlpha: startAlpha,
		}
		for ms := time.Duration(0); ms <= sidebarSlideEnterDuration; ms += time.Millisecond {
			showLeaving, _, outAlpha, _, inAlpha := st.evalFrame(ms)
			if min(outAlpha, inAlpha) > 0.05 {
				t.Fatalf("startAlpha=%.2f t=%v 较淡层透明度超过 0.05: out=%.3f in=%.3f", startAlpha, ms, outAlpha, inAlpha)
			}
			if ms >= sidebarSlideExitDuration && (showLeaving || outAlpha > 0) {
				t.Fatalf("startAlpha=%.2f t=%v 旧层应已卸载: show=%v out=%.3f", startAlpha, ms, showLeaving, outAlpha)
			}
		}
		for phase := time.Duration(0); phase < 16*time.Millisecond; phase += time.Millisecond {
			blankRun := 0
			for ms := phase; ms <= sidebarSlideEnterDuration; ms += 16 * time.Millisecond {
				_, _, outAlpha, _, inAlpha := st.evalFrame(ms)
				if max(outAlpha, inAlpha) < 0.05 {
					blankRun++
					if blankRun > 2 {
						t.Fatalf("startAlpha=%.2f phase=%v t=%v 连续空白帧超过 2 帧: blankRun=%d out=%.3f in=%.3f", startAlpha, phase, ms, blankRun, outAlpha, inAlpha)
					}
				} else {
					blankRun = 0
				}
			}
		}
	}

	// 2. 真实渲染逐帧采样：把 PR 侧栏文字放在主页空白带下方，避免两层坐标重合误读对方墨迹，验证真实绘制结果无重影与长空白。
	const sidebarW = float32(248)
	fx := newSlideTestFixture(t, 1)
	fx.host.BuildRailPageSidebar = func(_ locales.Messages, req stateplugins.PageSidebarReq) {
		ui.Column().Key(req.KeyPrefix+"slide-ghost-"+req.PageID).Style(s.Grow(1), s.Width(s.Fill), s.Padding(8, 10)).Children(func() {
			if req.PageID == testSidebarShortcutPullRequests {
				// 合入默认逻辑分组节头后默认侧栏内容更高，将验影文字放到下方空白带以避免误读旧层墨迹。
				ui.Spacer().Style(s.Height(340))
				ui.Text("底部独立验影文字").Style(s.FontSize(13), s.TextColor(theme.Peek().Ink))
				return
			}
			fx.ops.build(req)
		})
	}
	tester := newPermanentSidebarTester(t, fx.app, fx.host, false, sidebarW)
	stepFrame(tester, 300*time.Millisecond)
	m := locales.In("zh-Hans")

	bgImg := tester.Image()
	newChatRest := mustFind(t, tester, m.MenuNewChat())
	bg := bgImg.RGBAAt(int(newChatRest.X+newChatRest.W)-6, int(newChatRest.Y+newChatRest.H/2))
	oldBox := ui.Rect{X: newChatRest.X + 26, Y: newChatRest.Y + 6, W: 70, H: newChatRest.H - 12}
	baseOld := regionInkPeak(bgImg, oldBox, bg)
	if baseOld < 80 {
		t.Fatalf("稳态默认层墨迹对比度过低: %.1f", baseOld)
	}

	mustClick(t, tester, "拉取请求")
	stepFrame(tester, 300*time.Millisecond)
	prImg := tester.Image()
	prRest := mustFind(t, tester, "底部独立验影文字")
	newBox := ui.Rect{X: prRest.X, Y: prRest.Y, W: prRest.W, H: prRest.H}
	baseNew := regionInkPeak(prImg, newBox, bg)
	if baseNew < 80 {
		t.Fatalf("稳态 PR 层墨迹对比度过低: %.1f", baseNew)
	}
	if oldAtNew := regionInkPeak(bgImg, newBox, bg); oldAtNew >= 5 {
		t.Fatalf("稳态主页在验影文字区域存在旧层墨迹 %.1f（需把验影文字移到空白带）", oldAtNew)
	}

	mustClick(t, tester, "主页")
	stepFrame(tester, 300*time.Millisecond)

	mustClick(t, tester, "拉取请求")
	var shots []image.Image
	blankRun := 0
	for i := 0; i < 16; i++ {
		tester.Frame()
		img := tester.Image()
		if i == 0 || i == 1 || i == 2 || i == 3 || i == 4 || i == 5 || i == 6 || i == 10 {
			shots = append(shots, cropSidebarPane(img, 256, 360))
		}
		var oldEst, newEst float64
		if r, ok := tester.Find(m.MenuNewChat()); ok {
			oldEst = regionInkPeak(img, ui.Rect{X: r.X + 26, Y: r.Y + 6, W: 70, H: r.H - 12}, bg) / baseOld
		}
		if r, ok := tester.Find("底部独立验影文字"); ok {
			newEst = regionInkPeak(img, r, bg) / baseNew
		}
		if min(oldEst, newEst) > 0.05 {
			t.Errorf("第 %d 帧出现新旧列表同时可见重影: old=%.2f new=%.2f", i, oldEst, newEst)
		}
		if i >= 4 {
			if _, stillOld := tester.Find(m.MenuNewChat()); stillOld {
				t.Errorf("第 %d 帧(>=64ms)旧层仍未卸载", i)
			}
		}
		if max(oldEst, newEst) < 0.05 {
			blankRun++
			if blankRun > 2 {
				t.Errorf("第 %d 帧连续空白超过 2 帧: blankRun=%d old=%.2f new=%.2f", i, blankRun, oldEst, newEst)
			}
		} else {
			blankRun = 0
		}
	}
	saveSidebarSwitchStrip(t, "1.5-sidebar-page-switch.png", shots)
	assertCleanRailSignals(t, tester)
}
