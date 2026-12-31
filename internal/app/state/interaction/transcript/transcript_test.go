// transcript_test.go 覆盖对话流消息缓冲、流式信号、播尾交接门控、视口锚定、划词浮条、工具调用流解析与运行计时单测。
package transcript

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/core/session"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("%s 存在未追踪信号读取：%v", label, got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("%s 存在死监听：%v", label, got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("%s 存在构建期信号写入：%v", label, got)
	}
}

func TestChatMessageStreamBuffersAndMetrics(t *testing.T) {
	var nilMsg *ChatMessage
	nilMsg.AppendText("ignored")
	nilMsg.AppendThinking("ignored")
	nilMsg.FinishStreamBuffers()
	nilMsg.ResetStreamBuffers()
	if nilMsg.TextRunes() != 0 || nilMsg.ThinkingRunes() != 0 || nilMsg.HasNonSpaceText() || nilMsg.HasNonSpaceThinking() {
		t.Fatal("nil ChatMessage 必须返回零指标")
	}
	if nilMsg.SpokenText() != "" || nilMsg.ReplyChunkReady() || nilMsg.SettledReplyDoc() != nil {
		t.Fatal("nil ChatMessage 的文本与分块辅助方法应安全返回零值")
	}
	CloseThinkingTimer(nilMsg)

	msg := &ChatMessage{Id: 1}
	msg.AppendText("   \t\n")
	if msg.HasNonSpaceText() || msg.TextRunes() != 5 {
		t.Fatalf("纯空白正文指标错误：nonSpace=%v runes=%d", msg.HasNonSpaceText(), msg.TextRunes())
	}

	snapBefore := msg.Text
	chunks := []string{"你好，", "世界！\n", strings.Repeat("stream_chunk ", 400), "🚀✨"}
	var want strings.Builder
	want.WriteString("   \t\n")
	for _, ch := range chunks {
		msg.AppendText(ch)
		want.WriteString(ch)
		if msg.Text != want.String() {
			t.Fatalf("增量拼接结果不一致：gotLen=%d wantLen=%d", len(msg.Text), want.Len())
		}
		if got, exp := msg.TextRunes(), utf8.RuneCountInString(msg.Text); got != exp {
			t.Fatalf("TextRunes 不一致：got=%d want=%d", got, exp)
		}
		if !msg.HasNonSpaceText() {
			t.Fatal("写入非空白后 HasNonSpaceText 应为 true")
		}
	}
	if snapBefore != "   \t\n" {
		t.Fatalf("既有字符串快照不得被后续增量改写：got=%q", snapBefore)
	}

	// 验证 Thinking 独立缓冲与 FinishStreamBuffers 后字数缓存继续命中。
	msg.AppendThinking(strings.Repeat("思考分析 ", 600))
	wantThink := msg.Thinking
	wantThinkRunes := utf8.RuneCountInString(wantThink)
	msg.FinishStreamBuffers()
	if msg.Text != want.String() || msg.Thinking != wantThink {
		t.Fatal("FinishStreamBuffers 不得改变正文或思考内容")
	}
	if msg.TextRunes() != utf8.RuneCountInString(msg.Text) || msg.ThinkingRunes() != wantThinkRunes {
		t.Fatal("FinishStreamBuffers 后字数统计必须保持一致")
	}

	// 验证外部直接覆写 m.Text 时自动重同步缓存，不返回陈旧值。
	msg.Text = "外部覆写ABC"
	if msg.TextRunes() != utf8.RuneCountInString("外部覆写ABC") || !msg.HasNonSpaceText() {
		t.Fatalf("外部覆写 m.Text 后未及时失效缓存：runes=%d nonSpace=%v", msg.TextRunes(), msg.HasNonSpaceText())
	}
	msg.AppendText("+tail")
	if msg.Text != "外部覆写ABC+tail" || msg.TextRunes() != utf8.RuneCountInString("外部覆写ABC+tail") {
		t.Fatalf("外部覆写后再增量追加结果异常：text=%q runes=%d", msg.Text, msg.TextRunes())
	}

	msg.Text = "   "
	if msg.HasNonSpaceText() || msg.TextRunes() != 3 {
		t.Fatalf("外部覆写为空白后指标异常：nonSpace=%v runes=%d", msg.HasNonSpaceText(), msg.TextRunes())
	}

	msg.Text = ""
	msg.Thinking = ""
	msg.ResetStreamBuffers()
	if msg.TextRunes() != 0 || msg.ThinkingRunes() != 0 || msg.HasNonSpaceText() || msg.HasNonSpaceThinking() {
		t.Fatal("ResetStreamBuffers 后应清空全部缓存指标")
	}

	// 验证 CloseThinkingTimer 只固化一次、SpokenText 区分用户/助手、长回复按阈值构建分块文档。
	timerMsg := &ChatMessage{ThinkingStartedAt: time.Now().Add(-50 * time.Millisecond)}
	CloseThinkingTimer(timerMsg)
	firstDur := timerMsg.ThinkingDurationMs
	if firstDur < 1 {
		t.Fatalf("CloseThinkingTimer 应固化正耗时：got=%d", firstDur)
	}
	CloseThinkingTimer(timerMsg)
	if timerMsg.ThinkingDurationMs != firstDur {
		t.Fatalf("CloseThinkingTimer 不得覆盖已固化耗时：got=%d want=%d", timerMsg.ThinkingDurationMs, firstDur)
	}

	userMsg := &ChatMessage{Mine: true, Text: "raw", DisplayText: "display"}
	if userMsg.SpokenText() != "display" {
		t.Fatalf("用户消息 SpokenText 应优先 DisplayText，got=%q", userMsg.SpokenText())
	}

	longDoc := strings.Repeat("## 章节标题\n\n这是足够长的一段测试正文内容，用于触发长回复分块缓存验证。\n\n", 40)
	reply := &ChatMessage{Text: longDoc, Done: true, Streamed: true}
	if reply.ReplyChunkReady() || reply.SettledReplyDoc() != nil {
		t.Fatal("流式回复在 ReplyRevealedOnce=false 前不得切换块级虚拟化")
	}
	reply.ReplyRevealedOnce = true
	doc := reply.SettledReplyDoc()
	if doc == nil || doc.ChunkCount() <= 1 || reply.SettledReplyDoc() != doc {
		t.Fatalf("流式回复播完后应惰性构建并复用多块文档：doc=%v", doc)
	}
}

func TestStreamSignalsBidirectionalAndIsolation(t *testing.T) {
	first := &ChatMessage{Text: "hi"}
	second := &ChatMessage{Text: "unchanged", Done: true}
	first.SyncStream(true)
	if first.Stream != nil {
		t.Fatal("未挂载消息同步应保持零分配")
	}
	stream := first.EnsureStream()
	other := second.EnsureStream()
	if stream != first.EnsureStream() || stream == other {
		t.Fatal("每条消息须稳定持有独立信号")
	}

	textUpdates := 0
	var hasText, hasThinking bool
	tt := ui.NewTester(func() {
		ui.Watch(stream.Text.Get, func(string, string) { textUpdates++ })
		ui.Watch(stream.HasText.Get, func(v, _ bool) { hasText = v })
		ui.Watch(stream.HasThinking.Get, func(v, _ bool) { hasThinking = v })
		ui.Text(stream.Text)
		ui.Text(stream.Thinking)
		ui.Text(other.Text)
	}, 400, 200)
	defer tt.Close()
	tt.Frame()

	if !hasText || hasThinking {
		t.Fatalf("初始门控信号异常：hasText=%v hasThinking=%v", hasText, hasThinking)
	}

	// 写入正文与纯空白思考：HasThinking 按 thinking != "" 立即置位为 true。
	first.Text = "hi!"
	first.Thinking = " "
	first.Done = true
	first.SyncStream(true)
	tt.Frame()
	if stream.Text.Peek() != "hi!" || stream.Thinking.Peek() != " " || !stream.Done.Peek() || stream.Progress.Peek() != 1 {
		t.Fatalf("消息字段应同步到流信号，text=%q thinking=%q done=%v progress=%d",
			stream.Text.Peek(), stream.Thinking.Peek(), stream.Done.Peek(), stream.Progress.Peek())
	}
	if !hasText || !hasThinking {
		t.Fatalf("纯空白思考也应触发 HasThinking=true：hasText=%v hasThinking=%v", hasText, hasThinking)
	}

	// 模拟 OnReset 重试清空文本与思考：HasText/HasThinking 均必须双向回落为 false。
	first.Text = "   \n"
	first.Thinking = ""
	first.Done = false
	first.SyncStream(false)
	tt.Frame()
	if hasText || hasThinking {
		t.Fatalf("OnReset 清空后 HasText/HasThinking 应双向回落为 false：hasText=%v hasThinking=%v", hasText, hasThinking)
	}

	// 重复同步相同内容不触发无关变更，且不影响其他消息信号。
	beforeUpdates := textUpdates
	first.SyncStream(false)
	tt.Frame()
	if textUpdates != beforeUpdates || other.Text.Peek() != "unchanged" || !other.Done.Peek() || other.Progress.Peek() != 0 {
		t.Fatalf("相同内容保持静默且无关消息不变，updates=%d->%d other=%+v", beforeUpdates, textUpdates, other)
	}

	var nilMessage *ChatMessage
	var nilStream *StreamSignals
	if nilMessage.EnsureStream() != nil {
		t.Fatal("空消息应返回空信号组")
	}
	nilMessage.SyncStream(false)
	nilStream.Sync("", "", false, false)
	assertCleanReactive(t, tt, "StreamSignals")
}

func TestReplyRevealGateMountFastTailAndAsyncWaiters(t *testing.T) {
	var nilMsg *ChatMessage
	nilMsg.AcquireLiveRevealMount()
	nilMsg.ReleaseLiveRevealMount(nil)
	nilMsg.SetLiveRevealSettled(true, nil)
	nilMsg.ArmFastTailReveal()
	nilMsg.AddRevealWaiter(func() { t.Fatal("nil 消息不应触发 waiter") })
	nilMsg.FlushReveal()
	nilMsg.NotifyRevealWaiters(nil)
	if nilMsg.NeedsRevealHandoff(false, true) {
		t.Fatal("nil 消息不应需要播尾交接")
	}

	// 1. 首字已到达但首帧尚未挂载：atEndTranscript=true 时需等待首帧挂载。
	msg := &ChatMessage{Id: 10, Text: "流式回复内容", Done: false, Pace: &anim.StreamPace{}}
	if !msg.NeedsRevealHandoff(false, true) {
		t.Fatal("首帧前停底活跃对话流应要求播尾交接")
	}
	if msg.NeedsRevealHandoff(true, true) || msg.NeedsRevealHandoff(false, false) {
		t.Fatal("减弱动效或非停底对话流应直接放行")
	}

	msg.ArmFastTailReveal()
	if !msg.RevealGate.FastTail {
		t.Fatal("ArmFastTailReveal 应置位 FastTail")
	}
	wokeFirst := false
	msg.AddRevealWaiter(func() { wokeFirst = true })
	if wokeFirst {
		t.Fatal("等待首帧挂载期间 waiter 不应提前触发")
	}

	// 2. 挂载后保持等待，直到播完经异步 post 投递唤醒。
	msg.AcquireLiveRevealMount()
	if msg.RevealGate.LiveMounts != 1 || !msg.RevealGate.EverMounted {
		t.Fatalf("AcquireLiveRevealMount 状态异常：mounts=%d ever=%v", msg.RevealGate.LiveMounts, msg.RevealGate.EverMounted)
	}
	var posted []func()
	post := func(fn func()) { posted = append(posted, fn) }

	msg.Pace = nil
	msg.RevealedPrefix = len(msg.Text)
	msg.SetLiveRevealSettled(true, post)
	if wokeFirst {
		t.Fatal("传入异步 post 时等待者不应同步立即执行")
	}
	if len(posted) != 1 {
		t.Fatalf("应向 post 投递 1 个释放闭包，got=%d", len(posted))
	}
	posted[0]()
	if !wokeFirst {
		t.Fatal("执行 post 投递闭包后 waiter 应被触发")
	}
	if msg.NeedsRevealHandoff(false, true) {
		t.Fatal("播完后 NeedsRevealHandoff 应返回 false")
	}

	// 3. 挂载未播完时卸载：LiveMounts 归零通过 post 立即释放等待者。
	msg2 := &ChatMessage{Id: 11, Text: "中途切走会话", Done: false}
	msg2.AcquireLiveRevealMount()
	msg2.AcquireLiveRevealMount()
	wokeUnmount := false
	msg2.AddRevealWaiter(func() { wokeUnmount = true })
	posted = nil
	msg2.ReleaseLiveRevealMount(post)
	if len(posted) != 0 || wokeUnmount || msg2.RevealGate.LiveMounts != 1 {
		t.Fatalf("仍有剩余挂载时不得提前释放：mounts=%d posted=%d", msg2.RevealGate.LiveMounts, len(posted))
	}
	msg2.ReleaseLiveRevealMount(post)
	if msg2.RevealGate.LiveMounts != 0 || len(posted) != 1 {
		t.Fatalf("全部卸载后应经 post 释放：mounts=%d posted=%d", msg2.RevealGate.LiveMounts, len(posted))
	}
	posted[0]()
	if !wokeUnmount {
		t.Fatal("全部卸载并执行 post 后 waiter 应触发")
	}

	// 4. FlushReveal 直接刷满并同步唤醒等待者。
	msg3 := &ChatMessage{Id: 12, Text: "强制切轮内容", Pace: &anim.StreamPace{}}
	msg3.AcquireLiveRevealMount()
	wokeFlush := false
	msg3.AddRevealWaiter(func() { wokeFlush = true })
	msg3.FlushReveal()
	if !wokeFlush || msg3.Pace != nil || msg3.RevealedPrefix != len(msg3.Text) || !msg3.RevealGate.Settled {
		t.Fatalf("FlushReveal 应刷满进度并释放等待者：woke=%v pace=%v revealed=%d settled=%v",
			wokeFlush, msg3.Pace, msg3.RevealedPrefix, msg3.RevealGate.Settled)
	}
}

func TestTranscriptViewportAnchorHoldSlackAndUnread(t *testing.T) {
	var nilVP *TranscriptViewport
	nilVP.ClearTurnAnchor()
	nilVP.AnchorSentMessage(1)
	nilVP.TriggerJumpFlash(1)
	nilVP.RecordUnreadIfAway()
	nilVP.ResetToLatest()
	nilVP.HoldTranscript(time.Now(), 40)
	nilVP.ToggleBottomCardViewport(time.Now(), 40)
	nilVP.SetUnreadWhileAway(3)
	if nilVP.IsAtBottom() || nilVP.AtEndLive() || nilVP.WatchUnreadWhileAway() != 0 {
		t.Fatal("nil TranscriptViewport 必须安全返回零值")
	}

	vp := &TranscriptViewport{
		WindowTotalTurns: 10,
		SelQuote:         SelectionQuoteState{ListRect: ui.Rect{W: 400, H: 120}},
	}
	vp.Window.End = 4
	vp.Window.Size = 4
	holdCalled := 0
	vp.OnHold = func() { holdCalled++ }
	var flashMsgID int
	var flashGen uint64
	vp.OnJumpFlash = func(msgID int, gen uint64) {
		flashMsgID = msgID
		flashGen = gen
	}

	// 1. 历史分窗发送消息锚定回合，并测试 JumpFlash 回调。
	vp.AnchorSentMessage(42)
	if !vp.TurnAnchor.PendingScroll || !vp.TurnAnchor.FromHistoryWindow || vp.TurnAnchor.MsgID != 42 || vp.Window.End != 0 {
		t.Fatalf("AnchorSentMessage 状态异常：anchor=%+v window=%+v", vp.TurnAnchor, vp.Window)
	}
	// 推顶滑行期间不得累计离底未读。
	vp.ContentBelowView = 80
	vp.RecordUnreadIfAway()
	if vp.UnreadWhileAway != 0 {
		t.Fatalf("TurnAnchor.PendingScroll 期间不应累加未读：got=%d", vp.UnreadWhileAway)
	}

	vp.TriggerJumpFlash(7)
	if flashMsgID != 7 || flashGen != 1 || vp.JumpFlashMsgID != 7 {
		t.Fatalf("TriggerJumpFlash 回调异常：msg=%d gen=%d", flashMsgID, flashGen)
	}

	// 2. 挂载真实 ui.List 与 ScrollState 验证 WatchUnreadWhileAway、AtEndLive、IsAtBottom 与 Hold/Slack。
	items := func() []TranscriptItem {
		return []TranscriptItem{
			{Kind: ItemUser, Key: "u-1"},
			{Kind: ItemReply, Key: "r-1"},
		}
	}
	var unreadWatched int
	unreadHits := 0
	scroll := ui.NewScrollState()
	vp.ScrollState = scroll

	tt := ui.NewTester(func() {
		ui.Watch(vp.WatchUnreadWhileAway, func(n, _ int) {
			unreadWatched = n
			unreadHits++
		})
		ui.Column().Style(s.Width(s.Px(300)), s.Height(s.Px(200))).Children(func() {
			vp.ListEl = ui.List(items, func(it TranscriptItem) string { return it.Key }, func(it TranscriptItem, _ ui.ListRow) {
				ui.Box().Style(s.Height(25))
			})
			vp.ListEl.Element.Style(s.Width(s.Fill), s.Height(s.Fill))
			vp.ListEl.TrackScroll(scroll)
		})
	}, 320, 220)
	defer tt.Close()
	tt.Frame()

	if !vp.AtEndLive() || !vp.IsAtBottom() {
		t.Fatalf("短列表停底时 AtEndLive 与 IsAtBottom 均应为 true：atEndLive=%v atBottom=%v", vp.AtEndLive(), vp.IsAtBottom())
	}

	// 离底（历史窗或 ContentBelowView>8）应累加未读并通知 WatchUnreadWhileAway。
	vp.ClearTurnAnchor()
	vp.Window.End = 5
	vp.Window.Size = 5
	vp.RecordUnreadIfAway()
	tt.Frame()
	if unreadWatched != 1 || vp.UnreadWhileAway != 1 || unreadHits < 2 {
		t.Fatalf("RecordUnreadIfAway 应唤醒 WatchUnreadWhileAway：watched=%d field=%d hits=%d", unreadWatched, vp.UnreadWhileAway, unreadHits)
	}

	// HoldTranscript 在非底端与有滚动偏移时记录 HoldUntil 与回调；ResetToLatest 归零。
	now := time.Now()
	vp.HoldTranscript(now, 80)
	if !vp.HoldUntil.Equal(now.Add(TranscriptHoldDuration)) || holdCalled != 1 {
		t.Fatalf("HoldTranscript 应设置 HoldUntil 并触发 OnHold：holdUntil=%v calls=%d", vp.HoldUntil, holdCalled)
	}
	vp.ResetToLatest()
	tt.Frame()
	if vp.UnreadWhileAway != 0 || unreadWatched != 0 || vp.Window.End != 0 || vp.Slack != 0 || !vp.PendingScrollToEnd {
		t.Fatalf("ResetToLatest 应重置视口和未读计数：unread=%d/%d win=%+v slack=%v", vp.UnreadWhileAway, unreadWatched, vp.Window, vp.Slack)
	}

	// 贴底时 ToggleBottomCardViewport 清理旧 Hold；离底（存在 Slack）时走 HoldTranscript。
	vp.HoldUntil = now.Add(time.Second)
	vp.ToggleBottomCardViewport(now, 30)
	if !vp.HoldUntil.IsZero() {
		t.Fatal("贴底时 ToggleBottomCardViewport 应清空旧 HoldUntil")
	}
	vp.Slack = 20
	vp.ToggleBottomCardViewport(now, 30)
	if vp.HoldUntil.IsZero() || holdCalled != 2 {
		t.Fatalf("非贴底时 ToggleBottomCardViewport 应回退至 HoldTranscript：holdUntil=%v calls=%d", vp.HoldUntil, holdCalled)
	}

	// 3. 长列表滚到底后收缩：验证 HoldTranscript 补齐 Slack 并按 ListRect.H 上限夹紧。
	longItems := func() []TranscriptItem {
		out := make([]TranscriptItem, 16)
		for i := range out {
			out[i] = TranscriptItem{Kind: ItemReply, Key: "row-" + strings.Repeat("x", i+1)}
		}
		return out
	}
	longVP := &TranscriptViewport{
		ScrollState: ui.NewScrollState(),
		SelQuote:    SelectionQuoteState{ListRect: ui.Rect{W: 300, H: 120}},
	}
	ttLong := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Px(300)), s.Height(s.Px(120))).Children(func() {
			longVP.ListEl = ui.List(longItems, func(it TranscriptItem) string { return it.Key }, func(it TranscriptItem, _ ui.ListRow) {
				ui.Box().Style(s.Height(40))
			}).FollowEnd()
			longVP.ListEl.Element.Style(s.Width(s.Fill), s.Height(s.Fill))
			longVP.ListEl.TrackScroll(longVP.ScrollState)
		})
	}, 320, 140)
	defer ttLong.Close()
	ttLong.Frame()
	longVP.ListEl.ScrollToEnd()
	ttLong.Frame()
	longVP.HoldTranscript(now, 240)
	if longVP.Slack != 120 || !longVP.SlackHoldUntil.Equal(now.Add(TranscriptHoldAnimDuration)) {
		t.Fatalf("贴底收缩应按 ListRect.H 夹紧 Slack 并设置护航窗口：slack=%v until=%v", longVP.Slack, longVP.SlackHoldUntil)
	}
	assertCleanReactive(t, ttLong, "TranscriptViewport.Slack")
	assertCleanReactive(t, tt, "TranscriptViewport")
}

func TestSelectionQuotePointerKeyboardAndCardRestore(t *testing.T) {
	sq := &SelectionQuoteState{
		ListRect: ui.Rect{X: 10, Y: 20, W: 300, H: 400},
	}
	var tickVal uint64
	tt := ui.NewTester(func() {
		tick := sq.EnsureTick()
		ui.Watch(tick.Get, func(v, _ uint64) { tickVal = v })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	now := time.Now()
	// 1. 列表按下 + 根容器拖拽松手：建立锚点且 ReadyAt 为零。
	if !sq.ObserveListInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, Clicks: 1, X: 30, Y: 50}, 10) {
		t.Fatal("左键按下应被 ObserveListInput 消费")
	}
	sq.ObserveRootInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 130, Y: 70}, now, 10, 20)
	if !sq.HasAnchor || sq.Dismissed || !sq.ReadyAt.IsZero() {
		t.Fatalf("拖拽选区应立即建立锚点：%+v", sq)
	}

	// 2. 点击浮条自身：根容器先收起，随后卡片观察器恢复 PrevSnapshot。
	sq.ObserveRootInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 80, Y: 60}, now, 10, 20)
	if sq.HasAnchor || !sq.Dismissed {
		t.Fatal("根容器按下应先暂收锚点并保存快照")
	}
	sq.ObserveCardInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0})
	if !sq.HasAnchor || sq.Dismissed || !sq.ClickingCard {
		t.Fatalf("ObserveCardInput 应恢复按下前锚点快照：%+v", sq)
	}
	sq.ObserveRootInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 80, Y: 60}, now, 10, 20)
	if sq.ClickingCard {
		t.Fatal("浮条点击松手后 ClickingCard 应清零")
	}

	// 3. 双击原地松手：设置 SelectionDoubleClickWait 延迟就绪。
	sq.ObserveListInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, Clicks: 2, X: 40, Y: 60}, 0)
	sq.ObserveRootInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 50, Y: 80}, now, 0, 20)
	if !sq.HasAnchor || !sq.ReadyAt.Equal(now.Add(SelectionDoubleClickWait)) {
		t.Fatalf("双击松手应进入 SelectionDoubleClickWait 停等窗：readyAt=%v", sq.ReadyAt)
	}

	// 4. 键盘选区与 selectAll 命令、Bump/Reset。
	if !sq.ObserveListInput(ui.InputEvent{Kind: ui.InputKeyDown, Mods: ui.Cmd, Key: ui.KeyA}, 0) || !sq.KeyboardPending {
		t.Fatal("Cmd+A 应标记 KeyboardPending")
	}
	sq.LastQuote = "quoted"
	sq.Bump()
	tt.Frame()
	if tickVal != 1 {
		t.Fatalf("Bump 应推进划词信号版本号至 1，got=%d", tickVal)
	}
	sq.Reset()
	if sq.HasAnchor || sq.Dismissed || sq.LastQuote != "" || sq.KeyboardPending {
		t.Fatalf("Reset 应清空划词与缓存状态：%+v", sq)
	}
	assertCleanReactive(t, tt, "SelectionQuoteState")
}

func TestToolCallEntryStreamingArgsIDReconcileAndLiveOutput(t *testing.T) {
	// 1. LiveOutput 滑动窗口与多字节 UTF-8 对齐验证。
	tc := &ToolCallEntry{Name: "bash"}
	old := strings.Repeat("旧输出行\n", 4000)
	fresh := "TAIL-MARKER-最新输出行\n" + strings.Repeat("新输出行\n", 800)
	tc.AppendLiveOutput(old)
	tc.AppendLiveOutput(fresh)
	if !strings.Contains(tc.LiveOutput, "TAIL-MARKER") {
		t.Fatalf("超限裁剪后必须保留末尾最新内容，got len=%d", len(tc.LiveOutput))
	}
	if len(tc.LiveOutput) > liveOutputTrimThreshold {
		t.Fatalf("裁剪后长度应回到阈值内，got=%d", len(tc.LiveOutput))
	}
	if tc.LiveOutput[0]&0xC0 == 0x80 {
		t.Fatal("裁剪后首字节仍是 UTF-8 续字节")
	}
	tcUTF8 := &ToolCallEntry{}
	for range 6000 {
		tcUTF8.AppendLiveOutput("中文行内容测试\n")
	}
	if strings.ContainsRune(tcUTF8.LiveOutput, '\uFFFD') || !strings.HasSuffix(tcUTF8.LiveOutput, "中文行内容测试\n") {
		t.Fatal("多字节内容裁剪后不得出现 U+FFFD 乱码且尾部须完整保留")
	}

	// 2. ApplyResolvedIdentity 投影真实工具名与入参并清空旧缓存。
	proxy := &ToolCallEntry{
		Id:           "call-1",
		Name:         "tool_call",
		Input:        json.RawMessage(`{"tool":"com.acme.board/create_card","arguments":{"path":"notes/spec.md"}}`),
		PartialInput: `{"tool":"com.acme.board/create_card"`,
	}
	_ = proxy.EnsureParsedArgs()
	proxy.ApplyResolvedIdentity("com.acme.board/create_card", json.RawMessage(`{"path":"notes/spec.md"}`))
	if proxy.Name != "com.acme.board/create_card" || proxy.PartialInput != "" || proxy.EnsureParsedArgs().Path != "notes/spec.md" {
		t.Fatalf("ApplyResolvedIdentity 未正确投影真实身份或刷新缓存：%+v", proxy)
	}
	proxy.ApplyResolvedIdentity("", nil)
	if proxy.Name != "com.acme.board/create_card" {
		t.Fatal("空 resolvedName 不应清空既有工具名")
	}

	// 3. ReconcileID 保留首次 UI 锚定键。
	proxy.ReconcileID("host-auth-9")
	proxy.ReconcileID("host-auth-10")
	if proxy.Id != "host-auth-10" || proxy.StableKey() != "call-1" {
		t.Fatalf("ReconcileID 应更新 Id 且永久保持首个 StableKey：id=%q stable=%q", proxy.Id, proxy.StableKey())
	}

	// 4. write 流式参数增量提取路径与转义换行计数、SetFinalInput 落定与语义分类。
	w := &ToolCallEntry{Id: "w-1", Name: "write", Pending: true}
	if !w.AppendPartialInput(`{"path":"docs/a.md","content":"line1\n`) {
		t.Fatal("首次读到完整 path 字段时应返回 pathJustFound=true")
	}
	if w.AppendPartialInput(`line2\nline3"}`) {
		t.Fatal("已解析出 path 后不应重复返回 pathJustFound=true")
	}
	if w.StreamedPath != "docs/a.md" || w.StreamedLines != 3 {
		t.Fatalf("流式 write 路径或行数统计错误：path=%q lines=%d", w.StreamedPath, w.StreamedLines)
	}
	if parsed := w.EnsureParsedArgs(); parsed.Path != "docs/a.md" || parsed.Category != "files" {
		t.Fatalf("Pending write EnsureParsedArgs 异常：%+v", parsed)
	}
	finalRaw := json.RawMessage(`{"path":"docs/final.md","content":"ok"}`)
	w.Pending = false
	w.Done = true
	w.SetFinalInput(finalRaw)
	if string(w.EffectiveInput()) != string(finalRaw) || w.EnsureParsedArgs().Path != "docs/final.md" {
		t.Fatalf("SetFinalInput 后应刷新 EffectiveInput 与缓存：path=%q", w.EnsureParsedArgs().Path)
	}

	// 5. IsRealFailure 与 DeltaRev 响应式订阅。
	roBash := &ToolCallEntry{Name: "plume.core/bash", Input: json.RawMessage(`{"command":"git status"}`), Done: true, IsError: true, Status: "failed"}
	if roBash.Category() != "explore" || !roBash.IsRealFailure() {
		t.Fatalf("只读 bash 应归类为 explore 且失败判定为 true：cat=%q fail=%v", roBash.Category(), roBash.IsRealFailure())
	}
	roBash.Status = "denied"
	if roBash.IsRealFailure() {
		t.Fatal("denied 不应判定为真实执行失败")
	}

	var deltaRev uint64
	tt := ui.NewTester(func() {
		ui.Watch(roBash.WatchDeltaRev, func(v, _ uint64) { deltaRev = v })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()
	roBash.BumpDelta()
	tt.Frame()
	if deltaRev != 1 {
		t.Fatalf("BumpDelta 应唤醒 WatchDeltaRev 至 1，got=%d", deltaRev)
	}
	assertCleanReactive(t, tt, "ToolCallEntry.DeltaRev")
}

func TestTurnRunMetricsHumanWaitExclusion(t *testing.T) {
	t0 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	var m TurnRunMetrics

	// 幂等进入人工等待：第二次 BeginHumanWait 不覆盖首次进入时刻。
	m.BeginHumanWait(t0.Add(5 * time.Second))
	m.BeginHumanWait(t0.Add(8 * time.Second))
	if got := m.ActiveElapsed(t0, t0.Add(15*time.Second)); got != 5*time.Second {
		t.Fatalf("进行中的人工等待应被实时扣除：got=%v want=5s", got)
	}

	// 结算第一段等待（10s），恢复后重置静默基准。
	m.EndHumanWait(t0.Add(15 * time.Second))
	if m.HumanWaitTotal != 10*time.Second || !m.ProgressAt.Equal(t0.Add(15*time.Second)) || !m.ProseAt.Equal(t0.Add(15*time.Second)) {
		t.Fatalf("EndHumanWait 结算状态异常：total=%v progress=%v prose=%v", m.HumanWaitTotal, m.ProgressAt, m.ProseAt)
	}
	if got := m.ActiveElapsed(t0, t0.Add(22*time.Second)); got != 12*time.Second {
		t.Fatalf("恢复运行后净耗时应扣除已结算等待：got=%v want=12s", got)
	}
	// 早于起点或未开始时净耗时下限为 0。
	if got := m.ActiveElapsed(time.Time{}, t0); got != 0 {
		t.Fatalf("零起点耗时应为 0，got=%v", got)
	}
}

func TestTranscriptItemEqualValueSemantics(t *testing.T) {
	msgA := &ChatMessage{Id: 1}
	msgB := &ChatMessage{Id: 2}
	callA := &ToolCallEntry{Id: "tc-1"}
	base := TranscriptItem{
		Kind:         ItemToolGroup,
		Key:          "grp-1",
		TopGap:       8,
		Turn:         2,
		Msg:          msgA,
		GroupKey:     "g-1",
		GroupMembers: []ToolGroupMember{{Call: callA, ThinkingMsg: msgA, ThinkingLive: true}},
		TurnMessages: []*ChatMessage{msgA},
		FromModel:    "a",
		ToModel:      "b",
	}
	same := base
	same.GroupMembers = []ToolGroupMember{{Call: callA, ThinkingMsg: msgA, ThinkingLive: true}}
	same.TurnMessages = []*ChatMessage{msgA}
	if !base.Equal(same) {
		t.Fatal("内容一致的 TranscriptItem 应判为相等")
	}

	diffSlice := same
	diffSlice.TurnMessages = []*ChatMessage{msgB}
	if base.Equal(diffSlice) {
		t.Fatal("TurnMessages 变化时应判为不等")
	}

	diffMember := same
	diffMember.GroupMembers = []ToolGroupMember{{Call: callA, ThinkingMsg: msgA, ThinkingLive: false}}
	if base.Equal(diffMember) {
		t.Fatal("GroupMembers 变化时应判为不等")
	}

	left := TranscriptItem{Kind: ItemCompaction, Key: "cmp-a"}
	right := left
	if !left.Equal(right) {
		t.Fatal("两侧压缩快照都为空时应相等")
	}
	left.Compaction = &session.CompactionRun{ID: "a", Status: "running"}
	if left.Equal(right) || right.Equal(left) {
		t.Fatal("仅一侧有压缩快照时应不相等")
	}
	right.Compaction = &session.CompactionRun{ID: "a", Status: "running"}
	if !left.Equal(right) {
		t.Fatal("内容相同的独立压缩快照应相等")
	}
	right.Compaction.Status = "done"
	if left.Equal(right) {
		t.Fatal("压缩状态改变后应不相等")
	}
}

func TestInlineBlocksReportWhatIsUnderneath(t *testing.T) {
	var vp TranscriptViewport
	first, second := ui.Rect{X: 0, Y: 100, W: 200, H: 100}, ui.Rect{}
	drop := vp.TrackInlineBlock(func() ui.Rect { return first })
	vp.TrackInlineBlock(func() ui.Rect { return second })
	for _, tc := range []struct {
		name string
		area ui.Rect
		want bool
	}{
		{"压住一角", ui.Rect{X: 190, Y: 190, W: 50, H: 50}, true},
		{"只挨着边", ui.Rect{X: 200, Y: 100, W: 50, H: 50}, false},
		{"在下方", ui.Rect{X: 0, Y: 201, W: 50, H: 50}, false},
	} {
		if got := vp.InlineBlockUnder(tc.area); got != tc.want {
			t.Errorf("%s：得到 %v", tc.name, got)
		}
	}
	drop()
	drop()
	if vp.InlineBlockUnder(ui.Rect{X: 0, Y: 100, W: 10, H: 10}) {
		t.Fatal("注销后不应再算")
	}
	var none *TranscriptViewport
	none.TrackInlineBlock(func() ui.Rect { return first })()
	none.SetVisibleHeight(10)
	if none.InlineBlockUnder(first) || none.WatchVisibleHeight() != 0 {
		t.Fatal("没有视口时应安全返回")
	}
}
