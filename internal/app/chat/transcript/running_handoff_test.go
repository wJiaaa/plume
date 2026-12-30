// running_handoff_test.go 验证等待态运行指示行切至首段流式正文时零高度下坠、零空帧闪烁与平滑淡出。
package transcript

import (
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/tokens/theme"
)

func countVisiblePixelsDark(tt *ui.Tester, rect ui.Rect) int {
	img := tt.Image()
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(rect.X))))
	y0 := max(b.Min.Y, int(math.Floor(float64(rect.Y))))
	x1 := min(b.Max.X, int(math.Ceil(float64(rect.X+rect.W))))
	y1 := min(b.Max.Y, int(math.Ceil(float64(rect.Y+rect.H))))
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			off := img.PixOffset(x, y)
			if img.Pix[off] > 28 || img.Pix[off+1] > 28 || img.Pix[off+2] > 28 {
				n++
			}
		}
	}
	return n
}

func findRoleTextRectContaining(tt *ui.Tester, substr string) (ui.Rect, bool) {
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleText && strings.Contains(acc.Name, substr) && acc.Bounds.W > 0 && acc.Bounds.H > 0 {
			return acc.Bounds, true
		}
	}
	return ui.Rect{}, false
}

// TestWaitingIndicatorToReplyAlignedAndSmoothHandoff 验证：
// 1. 紧跟 ItemUser 的等待态 ItemTail 与首段 ItemReply 共享 TopGap=12，切换时纵向位置零下坠；
// 2. 切到流式正文首帧（0ms）不存在空屏闪烁，旧指示行在 160ms 内平滑淡出并彻底卸载；
// 3. 完整切换期间零 Untracked / OwnedWrites / StaticEffects 违规。
func TestWaitingIndicatorToReplyAlignedAndSmoothHandoff(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := &state.App{
		CurrentID: "sess-handoff-align",
	}
	a.ReplaceModels([]pane.ComposerModel{{
		Id: "deepseek/deepseek-reasoner", ModelID: "deepseek-reasoner", Name: "DeepSeek Reasoner",
		Provider: "DeepSeek", SupportsThinking: true,
	}})
	a.SetModelIdx(0)
	user := &statetranscript.ChatMessage{Id: 1, Seq: 0, Mine: true, Text: "卧槽", Done: true, CreatedAt: now}
	reply := &statetranscript.ChatMessage{Id: 2, Seq: 1, Mine: false, Done: false, CreatedAt: now, StartedAt: now, ModelID: "deepseek-reasoner"}
	sv := &state.SessionView{Id: "sess-handoff-align", Messages: []*statetranscript.ChatMessage{user, reply}, Cancel: func() {}}
	a.Views = map[string]*state.SessionView{sv.Id: sv}
	p := theme.Compute(true, s.Hex("#339cff"), 0)

	// 先核对条目层 TopGap：等待态 ItemTail 紧跟 ItemUser 时必须为 12，与 ItemReply 一致。
	waitingItems := BuildTranscriptItems(sv.Messages, true, false)
	if len(waitingItems) != 2 || waitingItems[0].Kind != statetranscript.ItemUser || waitingItems[1].Kind != statetranscript.ItemTail {
		t.Fatalf("等待态应为 [ItemUser, ItemTail]，got=%+v", waitingItems)
	}
	if waitingItems[1].TopGap != tailAfterUserTopGap {
		t.Fatalf("紧跟用户消息的等待态 ItemTail.TopGap 应为 %.0f，got=%.1f", tailAfterUserTopGap, waitingItems[1].TopGap)
	}

	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildTranscript(a, &Host{}, sv)
		})
	}, 720, 320)
	tt.SetLocale("zh-Hans")

	// 推进后台思考流（ShowThinking=false），让指示器稳定显示短语、token 数与速率。
	for range 6 {
		reply.Thinking += "正在分析两个智能体的回复要点与事实交叉印证，准备组织最终回答。"
		reply.SyncStream(true)
		a.ViewSignal(sv.Id, sv).BumpMessages()
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
	}

	waitRowRect, okWaitRow := findAccessRectContaining(tt, "tokens")
	if !okWaitRow {
		t.Fatalf("等待态应展示 token 读数，实际 texts=%q", tt.Texts())
	}
	waitTextRect, okWaitText := findRoleTextRectContaining(tt, "tokens")
	if !okWaitText {
		t.Fatalf("等待态未找到 token RoleText，实际 texts=%q", tt.Texts())
	}
	waitBrandRect, okBrand := findAccessRectContaining(tt, "DeepSeek")
	if !okBrand {
		t.Fatalf("等待态应展示模型徽标，实际 texts=%q", tt.Texts())
	}

	// 记录等待态指示器所在水平条带的像素量。
	bandRect := ui.Rect{X: waitBrandRect.X - 4, Y: waitBrandRect.Y - 4, W: 460, H: 36}
	inkWaiting := countVisiblePixelsDark(tt, bandRect)
	if inkWaiting < 80 {
		t.Fatalf("等待态指示器可见像素过少：ink=%d band=%+v", inkWaiting, bandRect)
	}

	// 收到模型正文首段，触发 ItemTail -> ItemReply 切换。
	reply.Text = "哈哈，两个智能体确实把活儿干出来了，而且凑巧互相拆穿了对方："
	reply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()

	// 帧 0（0ms）：交接浮层在原位满亮承接，绝不出现空屏闪断，同时通过 AccessHidden 立即退出无障碍树。
	inkFrame0 := countVisiblePixelsDark(tt, bandRect)
	if inkFrame0 < inkWaiting*7/10 {
		t.Fatalf("切正文首帧发生空屏闪断：waiting=%d frame0=%d band=%+v texts=%q", inkWaiting, inkFrame0, bandRect, tt.Texts())
	}
	if _, found := findAccessRectContaining(tt, "tokens"); found {
		t.Fatalf("切正文首帧离场浮层应通过 AccessHidden 退出无障碍树，实际 access=%+v", tt.AccessAll())
	}

	// 推进过渡中间帧（48ms、96ms、144ms）与收尾帧（200ms、450ms）。
	for _, step := range []time.Duration{
		48 * time.Millisecond,
		48 * time.Millisecond,
		48 * time.Millisecond,
		56 * time.Millisecond,
		250 * time.Millisecond,
	} {
		tt.Advance(step)
	}

	// 200ms+ 后交接浮层应已彻底卸载，不残留旧运行读数。
	if tt.HasText("tokens") || tt.HasText("tok/s") {
		t.Fatalf("过渡完成后交接浮层应已卸载，实际 texts=%q", tt.Texts())
	}
	proseRowRect, okProseRow := findAccessRectContaining(tt, "哈哈，两个智能体")
	if !okProseRow {
		t.Fatalf("正文首行未渲染，实际 texts=%q", tt.Texts())
	}
	proseTextRect, okProseText := findRoleTextRectContaining(tt, "哈哈，两个智能体")
	if !okProseText {
		t.Fatalf("正文首行未找到 RoleText，实际 texts=%q", tt.Texts())
	}

	// 核对纵向对齐：等待态行与正文行顶边精确重合（TopGap 均为 12），且文本视觉位置不再下坠 6pt。
	if diff := math.Abs(float64(proseRowRect.Y - waitRowRect.Y)); diff > 0.5 {
		t.Fatalf("等待行与正文行顶边未对齐：waitRow=%+v proseRow=%+v diff=%.2f", waitRowRect, proseRowRect, diff)
	}
	waitTextCenterY := waitTextRect.Y + waitTextRect.H/2
	proseTextCenterY := proseTextRect.Y + proseTextRect.H/2
	if diff := math.Abs(float64(proseTextCenterY - waitTextCenterY)); diff > 4.0 {
		t.Fatalf("等待指示器切正文后文本垂直中心偏移过大：waitText=%+v(center=%.1f) proseText=%+v(center=%.1f) diff=%.1f",
			waitTextRect, waitTextCenterY, proseTextRect, proseTextCenterY, diff)
	}

	assertTranscriptCleanReactive(t, tt)
}

// TestWaitingHandoffHoldsThroughDeferredStreamPrefix 验证模型首帧仅吐出裸 Markdown 块标记（如未闭合代码围栏）
// 被 CompleteStreamTail 暂缓隐藏时，交接浮层保持满亮与 28pt 行高零空屏，待可见正文释出后再平滑淡出。
func TestWaitingHandoffHoldsThroughDeferredStreamPrefix(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := &state.App{CurrentID: "sess-handoff-deferred"}
	user := &statetranscript.ChatMessage{Id: 1, Seq: 0, Mine: true, Text: "give me code", Done: true, CreatedAt: now}
	reply := &statetranscript.ChatMessage{Id: 2, Seq: 1, Mine: false, Done: false, CreatedAt: now, StartedAt: now}
	sv := &state.SessionView{Id: "sess-handoff-deferred", Messages: []*statetranscript.ChatMessage{user, reply}, Cancel: func() {}}
	a.Views = map[string]*state.SessionView{sv.Id: sv}
	p := theme.Compute(true, s.Hex("#339cff"), 0)

	tt := ui.NewTester(func() {
		c := ui.Current()
		a.BindWindowMotion(c)
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildTranscript(a, &Host{}, sv)
		})
	}, 680, 260)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Advance(200 * time.Millisecond)

	waitBrandRect, okBrand := findAccessRectContaining(tt, "Plume")
	if !okBrand {
		t.Fatalf("等待态应展示默认徽标，实际 texts=%q", tt.Texts())
	}
	bandRect := ui.Rect{X: waitBrandRect.X - 4, Y: waitBrandRect.Y - 4, W: 360, H: 36}
	inkWaiting := countVisiblePixelsDark(tt, bandRect)
	if inkWaiting < 60 {
		t.Fatalf("等待态可见像素过少：ink=%d band=%+v", inkWaiting, bandRect)
	}

	// 到达裸标题前缀 "###"：CompleteStreamTail 暂缓显示为空，此时交接浮层在视觉上应继续托住不空屏。
	reply.Text = "###"
	reply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	tt.Advance(240 * time.Millisecond)
	if inkHold := countVisiblePixelsDark(tt, bandRect); inkHold < inkWaiting*7/10 {
		t.Fatalf("裸 Markdown 前缀暂缓期间交接浮层不应提前消失导致空屏：waiting=%d hold=%d band=%+v", inkWaiting, inkHold, bandRect)
	}

	// 补齐可见标题文字，220ms 后浮层完成淡出并卸载，正文正常显示。
	reply.Text = "### 结论说明"
	reply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	tt.Advance(220 * time.Millisecond)
	if tt.HasText("Thinking…") {
		t.Fatalf("可见正文出现满 220ms 后交接浮层应已卸载，实际 texts=%q", tt.Texts())
	}
	if !tt.HasText("结论说明") {
		t.Fatalf("可见正文应正常显示，实际 texts=%q", tt.Texts())
	}
	assertTranscriptCleanReactive(t, tt)
}

// TestWaitingHandoffReduceMotionAndSplicedTailTopGap 验证减弱动效瞬切以及状态胶囊/对话卡前插后尾槽恢复 6pt 间距。
func TestWaitingHandoffReduceMotionAndSplicedTailTopGap(t *testing.T) {
	// 1. spliceTranscriptBeforeTail 与 ensureFooterAfterAgentStatus 后 ItemTail 必须回到 6pt。
	user := &statetranscript.ChatMessage{Id: 1, Seq: 0, Mine: true, Text: "test", Done: true}
	reply := &statetranscript.ChatMessage{Id: 2, Seq: 1, Mine: false, Done: false}
	items := BuildTranscriptItems([]*statetranscript.ChatMessage{user, reply}, true, false)
	spliced := spliceTranscriptBeforeTail(items, statetranscript.TranscriptItem{Kind: statetranscript.ItemConversationCard, Key: "conv-1"})
	if last := spliced[len(spliced)-1]; last.Kind != statetranscript.ItemTail || last.TopGap != tailDefaultTopGap {
		t.Fatalf("对话卡片插在等待尾槽前时，ItemTail.TopGap 应回到 %.0f，got=%+v", tailDefaultTopGap, last)
	}
	withStatus := ensureFooterAfterAgentStatus([]statetranscript.TranscriptItem{
		items[0],
		{Kind: statetranscript.ItemAgentStatus, Key: "st-1", TopGap: 8},
		items[1],
	})
	if last := withStatus[len(withStatus)-1]; last.Kind != statetranscript.ItemTail || last.TopGap != tailDefaultTopGap {
		t.Fatalf("状态胶囊插在等待尾槽前时，ItemTail.TopGap 应回到 %.0f，got=%+v", tailDefaultTopGap, last)
	}

	// 2. ReduceMotion=on 时切正文不挂载淡出浮层，直接瞬切。
	now := time.Unix(1_700_000_000, 0)
	a := &state.App{CurrentID: "sess-handoff-red"}
	a.Prefs.SetReduceMotion("on")
	u2 := &statetranscript.ChatMessage{Id: 11, Seq: 0, Mine: true, Text: "你好", Done: true, CreatedAt: now}
	r2 := &statetranscript.ChatMessage{Id: 12, Seq: 1, Mine: false, Done: false, CreatedAt: now, StartedAt: now}
	sv := &state.SessionView{Id: "sess-handoff-red", Messages: []*statetranscript.ChatMessage{u2, r2}, Cancel: func() {}}
	a.Views = map[string]*state.SessionView{sv.Id: sv}
	p := theme.Compute(true, s.Hex("#339cff"), 0)

	tt := ui.NewTester(func() {
		c := ui.Current()
		a.BindWindowMotion(c)
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildTranscript(a, &Host{}, sv)
		})
	}, 680, 260)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText("Thinking…") {
		t.Fatalf("减弱动效等待态应显示 Thinking…，实际 texts=%q", tt.Texts())
	}

	r2.Text = "收到，立刻处理。"
	r2.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	if tt.HasText("Thinking…") {
		t.Fatalf("ReduceMotion=on 切正文应瞬切不残留交接浮层，实际 texts=%q", tt.Texts())
	}
	if !strings.Contains(strings.Join(tt.Texts(), ""), "收到") {
		t.Fatalf("ReduceMotion=on 切正文首帧应直接展示正文，实际 texts=%q", tt.Texts())
	}
	assertTranscriptCleanReactive(t, tt)
}

// TestReplyEntranceSpringAfterThinkingWithoutHandoff 验证先展示思考块（清空 tailHandoff）后
// 首段流式正文到达时，经无等待行路径完成阻尼弹簧上浮并保持信号洁净。
func TestReplyEntranceSpringAfterThinkingWithoutHandoff(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := &state.App{CurrentID: "sess-reply-spring-no-handoff"}
	a.Prefs.SetShowThinking(true)
	user := &statetranscript.ChatMessage{Id: 21, Seq: 0, Mine: true, Text: "分析下架构", Done: true, CreatedAt: now}
	reply := &statetranscript.ChatMessage{
		Id: 22, Seq: 1, Mine: false, Done: false,
		CreatedAt: now, StartedAt: now, Thinking: "先整理核心模块边界。",
	}
	sv := &state.SessionView{Id: "sess-reply-spring-no-handoff", Messages: []*statetranscript.ChatMessage{user, reply}, Cancel: func() {}}
	a.Views = map[string]*state.SessionView{sv.Id: sv}
	p := theme.Compute(true, s.Hex("#339cff"), 0)

	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildTranscript(a, &Host{}, sv)
		})
	}, 680, 320)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Advance(100 * time.Millisecond)

	// 思考结束后吐出首段正文（因前置存在 ItemThinking，tailHandoff 已清空，走无等待行弹簧入场分支）。
	reply.Text = "结论很清晰，直接按分层边界接入即可。"
	reply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	for range 30 {
		tt.Advance(45 * time.Millisecond)
	}
	if !strings.Contains(strings.Join(tt.Texts(), ""), "结论很清晰") {
		t.Fatalf("无等待行弹簧入场后应稳定渲染正文，实际 texts=%q", tt.Texts())
	}
	assertTranscriptCleanReactive(t, tt)
}
