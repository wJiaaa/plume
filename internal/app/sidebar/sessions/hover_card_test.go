// hover_card_test.go 验证侧栏悬停卡的完整交互不变量与极简卡片内容：
// 1. MouseDown 按下瞬间锚点坐标绝不跳变左上角 (0,0)/(9,72)，且触发原地平滑淡出而非硬切或飞闪；
// 2. 卡片处于 Leaving=true 淡出态时按下鼠标绝不反转 Leaving=false 导致幽灵复活；
// 3. 光标离开行 A 并在 160ms 退场窗口内移入行 B，支持 60ms 顺滑接力且行 A 退场定时器到期绝不扼杀行 B；
// 4. 点击收起后短冷却内不立刻回弹，光标微移后恢复正常弹卡；
// 5. 底部会话行首帧估高消除假高度 224 垂直跳动；
// 6. 极简 2-3 行会话卡片内容（中英文标题/更新时间/真实项目名/单行轻量摘要，过滤 chat-* 临时工作区与一切冗余报表）。
package sessions

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
)

func TestHoverCardMouseDownKeepsAnchorAndNoGhostRevival(t *testing.T) {
	now := time.Now().UnixMilli()
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s1", Title: "稳定锚点会话", MessageCount: 2, CreatedAt: now - 5000, UpdatedAt: now - 1000},
		},
		SessionList: NewSessionListState(),
	}
	h := &Host{Deps: Deps{WatchAnyOverlayOpen: func() bool { return false }}}
	rowRect := ui.Rect{X: 12, Y: 260, W: 220, H: 32}

	tester := ui.NewTester(func() {
		btn := ui.ButtonBase().Key("hover-press-row").Style(
			s.Position(s.Absolute), s.Left(rowRect.X), s.Top(rowRect.Y), s.Width(rowRect.W), s.Height(rowRect.H),
		).Label("行按钮")
		btn.OnHover(func(in bool) {
			if in {
				TrackSidebarHoverCard(a, h, statenav.HoverCardSession, "s1", btn.Bounds())
				return
			}
			LeaveSidebarHoverCard(a, h, statenav.HoverCardSession, "s1")
		})
		btn.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 0 {
				PressSidebarHoverCard(a, h, statenav.HoverCardSession, "s1", true, ev.Window)
			}
		})
		btn.OnPress(func(down bool) {
			if down {
				PressSidebarHoverCard(a, h, statenav.HoverCardSession, "s1", false, ui.Point{})
			}
		})
		BuildSidebarHoverCard(a, h, 64)
	}, 960, 640)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 先悬停 420ms 打开卡片，记录稳态锚点与卡片实际渲染坐标。
	pressPt := ui.Point{X: rowRect.X + 24, Y: rowRect.Y + rowRect.H/2}
	tester.MoveTo(pressPt)
	tester.Advance(hoverCardOpenDelay + 40*time.Millisecond)
	tester.Frame()
	if a.SessionList.HoverCard.ShownKind != statenav.HoverCardSession || a.SessionList.HoverCard.ShownID != "s1" {
		t.Fatalf("悬停 420ms 后应展示会话悬停卡：kind=%v id=%q", a.SessionList.HoverCard.ShownKind, a.SessionList.HoverCard.ShownID)
	}
	shownBefore := a.SessionList.HoverCard.ShownRect
	cardBefore, okBefore := tester.Find("稳定锚点会话")
	if !okBefore || shownBefore.Y < 200 || cardBefore.X < rowRect.X+rowRect.W {
		t.Fatalf("稳态卡片应渲染在原行右侧：shown=%+v card=%+v ok=%v", shownBefore, cardBefore, okBefore)
	}

	// 场景 1：MouseDown 按下瞬间卡片进入原地平滑淡出，ShownRect 与卡片真实坐标绝不跳变左上角 (0,0)/(9,72)。
	tester.Press(pressPt, 0)
	tester.Frame()
	afterRect := a.SessionList.HoverCard.ShownRect
	if afterRect != shownBefore {
		t.Fatalf("MouseDown 瞬间 ShownRect 严禁清零或跳变到左上角：before=%+v after=%+v", shownBefore, afterRect)
	}
	if !a.SessionList.HoverCard.Leaving || a.SessionList.HoverCard.LeavingSig == nil || !a.SessionList.HoverCard.LeavingSig.Peek() {
		t.Fatalf("MouseDown 应驱动原地平滑淡出（Leaving=true）：leaving=%v sig=%v", a.SessionList.HoverCard.Leaving, a.SessionList.HoverCard.LeavingSig)
	}
	if cardDuring, okDuring := tester.Find("稳定锚点会话"); okDuring {
		if cardDuring.X < rowRect.X+rowRect.W || cardDuring.Y < 200 {
			t.Fatalf("MouseDown 淡出瞬间卡片飞向左上角：before=%+v during=%+v", cardBefore, cardDuring)
		}
	}
	tester.Release(pressPt)
	tester.Frame()

	// 场景 2：卡片已处于 Leaving=true 淡出态时再次按下鼠标，绝不可把 Leaving 或 LeavingSig 反转成 false 导致幽灵复活。
	if !a.SessionList.HoverCard.Leaving || !a.SessionList.HoverCard.LeavingSig.Peek() {
		t.Fatal("测试前置失败：卡片此时应仍处于 Leaving=true 淡出态")
	}
	tester.Press(pressPt, 0)
	tester.Frame()
	if !a.SessionList.HoverCard.Leaving || !a.SessionList.HoverCard.LeavingSig.Peek() {
		t.Fatalf("淡出态（Leaving=true）按下鼠标绝不可将 Leaving 反转成 false 复活旧卡：leaving=%v sig=%v",
			a.SessionList.HoverCard.Leaving, a.SessionList.HoverCard.LeavingSig.Peek())
	}
	if a.SessionList.HoverCard.ShownRect != shownBefore {
		t.Fatalf("淡出态按下鼠标锚点不得跳变：before=%+v got=%+v", shownBefore, a.SessionList.HoverCard.ShownRect)
	}
	tester.Release(pressPt)
	tester.Frame()

	// 淡出时长结束后卡片干净卸载。
	tester.Advance(hoverCardPressLeaveDuration + 30*time.Millisecond)
	tester.Frame()
	if a.SessionList.HoverCard.ShownKind != statenav.HoverCardNone || tester.HasText("稳定锚点会话") {
		t.Fatalf("淡出计时结束后卡片应卸载：kind=%v texts=%q", a.SessionList.HoverCard.ShownKind, tester.Texts())
	}
	assertCleanSessionSignals(t, tester)
}

func TestHoverCardLeaveADoesNotKillRowBAndRelaysSmoothly(t *testing.T) {
	now := time.Now().UnixMilli()
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "sA", Title: "会话甲", MessageCount: 2, CreatedAt: now - 5000, UpdatedAt: now - 2000},
			{ID: "sB", Title: "会话乙", MessageCount: 2, CreatedAt: now - 4000, UpdatedAt: now - 1000},
			{ID: "sC", Title: "会话丙", MessageCount: 2, CreatedAt: now - 3000, UpdatedAt: now - 500},
		},
		SessionList: NewSessionListState(),
	}
	h := &Host{Deps: Deps{WatchAnyOverlayOpen: func() bool { return false }}}
	rectA := ui.Rect{X: 12, Y: 100, W: 220, H: 32}
	rectB := ui.Rect{X: 12, Y: 136, W: 220, H: 32}
	rectC := ui.Rect{X: 12, Y: 172, W: 220, H: 32}

	tester := ui.NewTester(func() {
		mountRow := func(key, label, sid string, rc ui.Rect) {
			row := ui.ButtonBase().Key(key).Style(
				s.Position(s.Absolute), s.Left(rc.X), s.Top(rc.Y), s.Width(rc.W), s.Height(rc.H),
			).Label(label)
			row.OnHover(func(in bool) {
				if in {
					TrackSidebarHoverCard(a, h, statenav.HoverCardSession, sid, row.Bounds())
					return
				}
				LeaveSidebarHoverCard(a, h, statenav.HoverCardSession, sid)
			})
		}
		mountRow("row-a", "行甲", "sA", rectA)
		mountRow("row-b", "行乙", "sB", rectB)
		mountRow("row-c", "行丙", "sC", rectC)
		BuildSidebarHoverCard(a, h, 40)
	}, 960, 640)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 1. 先悬停行 A 并等待卡片展示。
	tester.MoveTo(ui.Point{X: rectA.X + 20, Y: rectA.Y + 16})
	tester.Advance(hoverCardOpenDelay + 30*time.Millisecond)
	tester.Frame()
	if a.SessionList.HoverCard.ShownID != "sA" || !tester.HasText("会话甲") {
		t.Fatalf("悬停行 A 后应展示会话甲：shownID=%q texts=%q", a.SessionList.HoverCard.ShownID, tester.Texts())
	}

	// 2. 离开行 A 后 40ms（退场前半程）移入行 B：经短防抖（60ms）即可无缝接力切到行 B，无需干等 420ms。
	tester.MoveTo(ui.Point{X: 400, Y: 10})
	tester.Frame()
	tester.Advance(40 * time.Millisecond)
	tester.MoveTo(ui.Point{X: rectB.X + 20, Y: rectB.Y + 16})
	tester.Frame()
	tester.Advance(hoverCardRelayDelay + 20*time.Millisecond)
	tester.Frame()
	if a.SessionList.HoverCard.ShownID != "sB" || a.SessionList.HoverCard.Leaving || !tester.HasText("会话乙") {
		t.Fatalf("退场前半程移入行 B 应经短防抖无缝接力切换：shownID=%q leaving=%v texts=%q",
			a.SessionList.HoverCard.ShownID, a.SessionList.HoverCard.Leaving, tester.Texts())
	}

	// 3. 推进越过原 160ms 退场窗，行 B 依然稳态展示，绝不会被旧退场定时误杀。
	tester.Advance(HoverCardLeaveDuration + 40*time.Millisecond)
	tester.Frame()
	if a.SessionList.HoverCard.ShownID != "sB" || !tester.HasText("会话乙") {
		t.Fatalf("推进越过旧退场窗后行 B 必须保持稳态展示：shownID=%q texts=%q", a.SessionList.HoverCard.ShownID, tester.Texts())
	}

	// 4. 离开行 B 后推进至距 160ms 退场结束前瞬间移入行 C：
	//    160ms 退场定时器到期只能卸载旧卡 B，绝不可清空行 C 的 Hover 意图；60ms 到达后行 C 顺利展示！
	tester.MoveTo(ui.Point{X: 400, Y: 10})
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	if a.SessionList.HoverCard.ShownID != "sB" || !a.SessionList.HoverCard.Leaving {
		t.Fatalf("前置校验：此时行 B 应仍在 160ms 退场窗口内，shownID=%q leaving=%v",
			a.SessionList.HoverCard.ShownID, a.SessionList.HoverCard.Leaving)
	}
	// MoveTo(rectC) 在当前时刻挂起行 C 的 60ms 定时并推进一帧（跨越 160ms 使行 B 退场到期卸载）。
	tester.MoveTo(ui.Point{X: rectC.X + 20, Y: rectC.Y + 16})
	if a.SessionList.HoverCard.ShownKind != statenav.HoverCardNone {
		t.Fatalf("此时行 B 退场定时应已到期卸载旧卡，shownKind=%v shownID=%q",
			a.SessionList.HoverCard.ShownKind, a.SessionList.HoverCard.ShownID)
	}
	if a.SessionList.HoverCard.HoverID != "sC" {
		t.Fatalf("行 B 退场定时器到期严禁清空行 C 的悬停意图：hoverID=%q", a.SessionList.HoverCard.HoverID)
	}
	// 再推进 60ms 接力等待，行 C 必须顺滑展示。
	tester.Advance(hoverCardRelayDelay + 10*time.Millisecond)
	tester.Frame()
	if a.SessionList.HoverCard.ShownKind != statenav.HoverCardSession || a.SessionList.HoverCard.ShownID != "sC" || !tester.HasText("会话丙") {
		t.Fatalf("行 B 退场结束后行 C 必须顺滑展示：kind=%v shownID=%q texts=%q",
			a.SessionList.HoverCard.ShownKind, a.SessionList.HoverCard.ShownID, tester.Texts())
	}
	assertCleanSessionSignals(t, tester)
}

func TestHoverCardClickSuppressionAndMoveWakeUp(t *testing.T) {
	now := time.Now().UnixMilli()
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s1", Title: "点击后恢复会话", MessageCount: 2, CreatedAt: now - 5000, UpdatedAt: now - 1000},
		},
		SessionList: NewSessionListState(),
	}
	h := &Host{Deps: Deps{WatchAnyOverlayOpen: func() bool { return false }}}
	rowRect := ui.Rect{X: 12, Y: 120, W: 220, H: 32}

	tester := ui.NewTester(func() {
		btn := ui.ButtonBase().Key("wake-row").Style(
			s.Position(s.Absolute), s.Left(rowRect.X), s.Top(rowRect.Y), s.Width(rowRect.W), s.Height(rowRect.H),
		).Label("唤醒行")
		btn.OnHover(func(in bool) {
			if in {
				TrackSidebarHoverCard(a, h, statenav.HoverCardSession, "s1", btn.Bounds())
				return
			}
			LeaveSidebarHoverCard(a, h, statenav.HoverCardSession, "s1")
		})
		btn.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 0 {
				PressSidebarHoverCard(a, h, statenav.HoverCardSession, "s1", true, ev.Window)
			}
		})
		btn.OnPointerMove(func(x, y float32) {
			b := btn.Bounds()
			MoveSidebarHoverCard(a, h, statenav.HoverCardSession, "s1", b, ui.Point{X: b.X + x, Y: b.Y + y})
		})
		btn.OnClick(func() {
			PressSidebarHoverCard(a, h, statenav.HoverCardSession, "s1", false, ui.Point{})
		})
		BuildSidebarHoverCard(a, h, 40)
	}, 960, 640)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 1. 悬停打开后点击收起。
	pt := ui.Point{X: rowRect.X + 30, Y: rowRect.Y + 16}
	tester.MoveTo(pt)
	tester.Advance(hoverCardOpenDelay + 30*time.Millisecond)
	tester.Frame()
	if !tester.HasText("点击后恢复会话") {
		t.Fatalf("悬停后应展示卡片，texts=%q", tester.Texts())
	}
	tester.ClickAt(pt)
	tester.Advance(hoverCardPressLeaveDuration + 30*time.Millisecond)
	tester.Frame()
	if a.SessionList.HoverCard.ShownKind != statenav.HoverCardNone || tester.HasText("点击后恢复会话") {
		t.Fatalf("点击后悬停卡应平滑收起且不得立刻回弹：kind=%v texts=%q", a.SessionList.HoverCard.ShownKind, tester.Texts())
	}

	// 2. 点击后光标停在原行，过短保护期后轻微移动即可重新唤醒（不必移出再移入）。
	tester.Advance(hoverCardClickCooldown + 20*time.Millisecond)
	tester.MoveTo(ui.Point{X: pt.X + 8, Y: pt.Y})
	tester.Frame()
	tester.Advance(hoverCardOpenDelay + 30*time.Millisecond)
	tester.Frame()
	if a.SessionList.HoverCard.ShownKind != statenav.HoverCardSession || !tester.HasText("点击后恢复会话") {
		t.Fatalf("点击收起后在原行微移光标应能恢复弹出悬停卡：kind=%v texts=%q", a.SessionList.HoverCard.ShownKind, tester.Texts())
	}
	assertCleanSessionSignals(t, tester)
}

func TestHoverCardBottomRowInitialHeightNoLargeJump(t *testing.T) {
	now := time.Now().UnixMilli()
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s-bottom", Title: "底部行定位测试", MessageCount: 2, CreatedAt: now - 5000, UpdatedAt: now - 1000},
		},
		SessionList: NewSessionListState(),
	}
	a.SessionList.HoverCard.StatsCache = map[string]statenav.CachedSessionStats{
		"s-bottom": {
			UpdatedAt: now - 1000,
			Stats:     session.Stats{Turns: 1, Steps: 3, Input: 800, Output: 200},
			Loaded:    true,
		},
	}
	h := &Host{Deps: Deps{WatchAnyOverlayOpen: func() bool { return false }}}
	a.SessionList.HoverCard.ShownKind = statenav.HoverCardSession
	a.SessionList.HoverCard.ShownID = "s-bottom"
	// 窗口高 480，行位于底部 Y=420：若沿用旧假高度 224 会被强顶到 Y=248 再跳回 ~390（跳动 >140px）。
	a.SessionList.HoverCard.ShownRect = ui.Rect{X: 12, Y: 420, W: 220, H: 32}
	a.SidebarSignals().ApplyHoverCard(
		a.SessionList.HoverCard.ShownKind,
		a.SessionList.HoverCard.ShownID,
		a.SessionList.HoverCard.ShownRect,
	)

	tester := ui.NewTester(func() {
		BuildSidebarHoverCard(a, h, 40)
	}, 640, 480)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })

	// 首帧与实测收敛后位置对比。
	tester.Frame()
	firstRect, ok1 := tester.Find("底部行定位测试")
	tester.Advance(240 * time.Millisecond)
	tester.Frame()
	settledRect, ok2 := tester.Find("底部行定位测试")
	if !ok1 || !ok2 {
		t.Fatalf("底部行悬停卡未渲染：ok1=%v ok2=%v texts=%q", ok1, ok2, tester.Texts())
	}
	jump := math.Abs(float64(settledRect.Y - firstRect.Y))
	if jump > 24 {
		t.Fatalf("底部行悬停卡首帧垂直跳动过大（疑似假高度未消除）：firstY=%.1f settledY=%.1f jump=%.1f measuredH=%.1f",
			firstRect.Y, settledRect.Y, jump, a.SessionList.HoverCard.MeasuredH)
	}
	assertCleanSessionSignals(t, tester)
}

func TestMinimalSessionHoverCardContentAndWorkspaceFilter(t *testing.T) {
	tmpDir := t.TempDir()
	chatRoot := filepath.Join(tmpDir, "Workspaces")
	realProjDir := filepath.Join(tmpDir, "plume-repo")
	chatWSDir := filepath.Join(chatRoot, tempChatWorkspacePrefix+"9f1c2e4a-8b7d-4e3a-9123-abcdef123456")

	now := time.Now()
	nowMs := now.UnixMilli()
	oneDayAgoMs := now.Add(-26 * time.Hour).UnixMilli()

	providers := []llm.ProviderConfig{
		{
			ID:      "custom",
			Name:    "Custom",
			Enabled: true,
			Models: []llm.ProviderModel{
				{
					ModelID: "paid-model",
					Pricing: &llm.ModelPricing{Input: 10.0, Output: 30.0},
				},
			},
		},
	}

	newApp := func(sum session.Summary, stats session.Stats, spend session.SpendSummary, hasSpend bool) *state.App {
		a := &state.App{
			DataDir:     filepath.Join(tmpDir, "data"),
			Sessions:    []session.Summary{sum},
			SessionList: NewSessionListState(),
		}
		a.ReplaceProjects([]project.Project{
			{ID: "proj-1", Name: "Plume 核心仓", Path: realProjDir},
		})
		a.Prefs.SetChatWorkspaceRoot(chatRoot)
		a.SessionList.HoverCard.ShownKind = statenav.HoverCardSession
		a.SessionList.HoverCard.ShownID = sum.ID
		a.SessionList.HoverCard.ShownRect = ui.Rect{X: 10, Y: 80, W: 220, H: 32}
		a.SidebarSignals().ApplyHoverCard(
			a.SessionList.HoverCard.ShownKind,
			a.SessionList.HoverCard.ShownID,
			a.SessionList.HoverCard.ShownRect,
		)
		a.SessionList.HoverCard.StatsCache = map[string]statenav.CachedSessionStats{
			sum.ID: {
				UpdatedAt: sum.UpdatedAt,
				Stats:     stats,
				Spend:     spend,
				HasSpend:  hasSpend,
				Loaded:    true,
			},
		}
		return a
	}

	h := &Host{Deps: Deps{
		WatchAnyOverlayOpen: func() bool { return false },
		AllDisplayProviders: func() []llm.ProviderConfig { return providers },
	}}

	// 子用例 1：绑定真实项目 + 有真实正计费金额 -> 展示完整标题、更新时间、项目名、单行摘要含价格，绝无冗余报表。
	t.Run("real project with positive cost zh and en", func(t *testing.T) {
		sum := session.Summary{
			ID:        "s-real",
			Title:     "重构侧边栏悬停状态机并验证交互",
			ProjectID: "proj-1",
			CWD:       realProjDir,
			CreatedAt: oneDayAgoMs - 60_000,
			UpdatedAt: oneDayAgoMs,
		}
		stats := session.Stats{
			Turns:     1,
			Steps:     28,
			Input:     200_000,
			Output:    65_200,
			CacheRead: 120_000,
		}
		spend := session.SpendSummary{Entries: 2, TotalCost: 0.42}
		a := newApp(sum, stats, spend, true)

		tester := ui.NewTester(func() {
			BuildSidebarHoverCard(a, h, 40)
		}, 640, 480)
		tester.SetLocale("zh-Hans")
		t.Cleanup(func() { tester.SetLocale("") })
		tester.Frame()

		joined := strings.Join(tester.Texts(), " | ")
		if !tester.HasText("重构侧边栏悬停状态机并验证交互") {
			t.Fatalf("应展示完整标题，texts=%q", joined)
		}
		if !tester.HasText("Plume 核心仓") {
			t.Fatalf("绑定真实项目时应展示项目名，texts=%q", joined)
		}
		if !strings.Contains(joined, "1 轮 · 28 步 · 265.2k tokens · $0.42") {
			t.Fatalf("应展示单行极简摘要并轻带正费用，texts=%q", joined)
		}
		for _, forbidden := range []string{"未定价", "主会话缓存命中", "读缓存", "输入", "输出", "主会话", "侧边聊天"} {
			if strings.Contains(joined, forbidden) {
				t.Fatalf("极简卡片严禁出现冗余字段 %q，texts=%q", forbidden, joined)
			}
		}

		// 动态切英文（验证零重建 i18n 契约）。
		tester.SetLocale("en")
		tester.Frame()
		enJoined := strings.Join(tester.Texts(), " | ")
		if !strings.Contains(enJoined, "1 turn · 28 steps · 265.2k tokens · $0.42") {
			t.Fatalf("英文 locale 下应展示精简英文摘要，texts=%q", enJoined)
		}
		assertCleanSessionSignals(t, tester)
	})

	// 子用例 2：散聊 chat-* 临时工作区 + 未定价模型 -> 隐藏项目行不泄露 UUID，绝不显示「未定价」。
	t.Run("temp chat workspace unpriced", func(t *testing.T) {
		sum := session.Summary{
			ID:        "s-temp",
			Title:     "临时随手问答",
			CWD:       chatWSDir,
			CreatedAt: nowMs - 60_000,
			UpdatedAt: nowMs - 10_000,
		}
		stats := session.Stats{
			Turns:     2,
			Steps:     5,
			Input:     1200,
			Output:    300,
			CacheRead: 900,
			ByModel:   map[string]session.Usage{"unknown/unpriced-xyz": {Input: 1200, Output: 300}},
		}
		a := newApp(sum, stats, session.SpendSummary{}, false)

		tester := ui.NewTester(func() {
			BuildSidebarHoverCard(a, h, 40)
		}, 640, 480)
		tester.SetLocale("zh-Hans")
		t.Cleanup(func() { tester.SetLocale("") })
		tester.Frame()

		joined := strings.Join(tester.Texts(), " | ")
		if !tester.HasText("临时随手问答") {
			t.Fatalf("应展示会话标题，texts=%q", joined)
		}
		if !strings.Contains(joined, "2 轮 · 5 步 · 1.5k tokens") {
			t.Fatalf("应展示单行轻量摘要，texts=%q", joined)
		}
		for _, forbidden := range []string{"chat-", "9f1c2e4a", "未定价", "主会话缓存命中", "读缓存", "输入", "输出", "主会话", "侧边聊天", "$0.00"} {
			if strings.Contains(joined, forbidden) {
				t.Fatalf("临时工作区未定价卡片严禁出现 %q，texts=%q", forbidden, joined)
			}
		}
		assertCleanSessionSignals(t, tester)
	})

	// 子用例 3：空统计（新会话无轮步无用量）-> 合理省略摘要行，仅展示清爽标题与时间。
	t.Run("empty stats omits summary line", func(t *testing.T) {
		sum := session.Summary{
			ID:        "s-empty",
			Title:     "刚创建的新对话",
			CWD:       filepath.Join(tmpDir, "legacy-root", "chat-deadbeef-1234"),
			CreatedAt: nowMs - 10_000,
			UpdatedAt: nowMs - 10_000,
		}
		a := newApp(sum, session.Stats{}, session.SpendSummary{}, false)

		tester := ui.NewTester(func() {
			BuildSidebarHoverCard(a, h, 40)
		}, 640, 480)
		tester.SetLocale("zh-Hans")
		t.Cleanup(func() { tester.SetLocale("") })
		tester.Frame()

		joined := strings.Join(tester.Texts(), " | ")
		if !tester.HasText("刚创建的新对话") {
			t.Fatalf("应展示会话标题，texts=%q", joined)
		}
		for _, forbidden := range []string{"chat-", "deadbeef", "0 轮", "tokens", "未定价", "$0.00"} {
			if strings.Contains(joined, forbidden) {
				t.Fatalf("空统计且历史临时路径卡片不应出现 %q，texts=%q", forbidden, joined)
			}
		}
		assertCleanSessionSignals(t, tester)
	})
}
