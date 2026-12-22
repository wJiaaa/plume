// group_inline_edit_test.go 补充验收拍档群聊原地编辑的边界、异常与逐帧表现：
// 纯附件清空文字可发、Shift+Enter 换行不发、编辑框内 @ 候选插入与 Esc 顺序、
// 提交失败保留内容及 requestId 幂等、切群编辑态隔离、旧 epoch/gen 迟到回包丢弃、
// 至少 10 帧逐帧检查不闪回不重复不乱滚、减弱动效首帧切换。
package bots

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func newInlineEditEnv(t *testing.T, bridge *fakeBridge, host *fakeHost, reduced *ui.Signal[bool]) *botsEnv {
	t.Helper()
	prevNow := nowFunc
	nowFunc = func() time.Time { return testNow }
	t.Cleanup(func() { nowFunc = prevNow })

	e := &botsEnv{t: t, bridge: bridge, host: host, shown: ui.NewSignal(true), dark: ui.NewSignal(false)}
	cache := pluginsurface.NewMemoryViewCache()
	sideView := e.view("bots-sidebar", "ext:plume.bots:bots-sidebar", cache)
	pageView := e.view("bots", "ext:plume.bots:bots", cache)
	native := host.native()
	native.Markdown = func(spec pluginsurface.MarkdownSpec) {
		ui.Text(func() string { return "md:" + spec.Text }).Key(spec.Key)
	}
	native.Attachments = func(key string, paths []string) {
		ui.Text("att:" + paths[0]).Key(key)
	}
	e.tt = ui.NewTester(func() {
		theme.Bind(theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: e.dark.Get(), Accent: theme.AccentBlue, Contrast: 0.6, Reduced: reduced.Get()}
		}))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(260), s.Height(s.Fill), s.NoShrink(true)).Children(func() {
				BuildSidebar(sideView, native)
			})
			ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
				BuildPage(pageView, native)
			})
		})
	}, 1100, 760)
	e.tt.SetLocale("zh-Hans")
	t.Cleanup(e.tt.Close)
	e.settle()
	return e
}

func editBtnForLastUser(t *testing.T, tt *ui.Tester, m locales.Messages) ui.AccessInfo {
	t.Helper()
	var best ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == m.BotsEditAgain() && info.Bounds.Y >= best.Bounds.Y {
			best = info
		}
	}
	if best.Bounds.W == 0 {
		t.Fatal("找不到最后一条用户消息的铅笔按钮")
	}
	return best
}

func TestGroupInlineEditAttachmentShiftEnterMentionAndError(t *testing.T) {
	const (
		gid  = "g000000000001"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "攻关小组", botA, botB))
	at := testNow.Add(-5 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "初始说明", Attachments: []string{"/work/report.pdf"}, At: at},
	}
	bridge.groups = gf
	e := newInlineEditEnv(t, bridge, host, ui.NewSignal(false))
	e.click("攻关小组")
	c := e.workspace().conv(gid)

	// 1. 打开编辑框，验证 Shift+Enter 换行不发送。
	userMd, _ := e.tt.Find("md:初始说明")
	e.tt.MoveTo(userMd.Center())
	e.tt.Frame()
	e.tt.ClickAt(editBtnForLastUser(t, e.tt, m).Bounds.Center())
	e.settle()
	sendCalls := bridge.count(rpcGroupSend)
	e.tt.Key(ui.Shift, ui.KeyEnter)
	e.tt.Type("第二行 ")
	e.settle()
	if bridge.count(rpcGroupSend) != sendCalls {
		t.Fatal("Shift+Enter 应换行而非提交")
	}

	// 2. 编辑框内 @ 候选弹出、方向键/回车插入、Esc 先关菜单再按一次取消编辑。
	e.tt.Type("@")
	e.settle()
	if !e.tt.HasText(m.BotsEveryoneMention()) {
		t.Fatalf("编辑框内输入 @ 应弹出成员候选，texts=%q", e.tt.Texts())
	}
	e.tt.Key(0, ui.KeyDown)
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if c.editDraft.Peek() != "初始说明\n第二行 @小猫 " {
		t.Fatalf("方向键挑选并回车后应插入 @小猫 ，got=%q", c.editDraft.Peek())
	}
	if bridge.count(rpcGroupSend) != sendCalls {
		t.Fatal("候选菜单内回车不得提交编辑")
	}
	e.tt.Type("@")
	e.settle()
	if !e.tt.HasText(m.BotsEveryoneMention()) {
		t.Fatal("再次输入 @ 应打开候选菜单")
	}
	e.tt.Key(0, ui.KeyEscape)
	e.settle()
	if e.tt.HasText(m.BotsEveryoneMention()) {
		t.Fatal("第一次 Esc 应先关闭候选菜单")
	}
	if c.editSeq.Peek() != 1 {
		t.Fatalf("第一次 Esc 不得取消编辑，editSeq=%d", c.editSeq.Peek())
	}
	e.tt.Key(0, ui.KeyEscape)
	e.settle()
	if c.editSeq.Peek() != 0 {
		t.Fatalf("第二次 Esc 应取消编辑，editSeq=%d", c.editSeq.Peek())
	}

	// 3. 提交失败保留编辑内容与原附件并显示错误；同内容重发复用 requestId，改文字生成新 requestId。
	e.tt.MoveTo(userMd.Center())
	e.tt.Frame()
	e.tt.ClickAt(editBtnForLastUser(t, e.tt, m).Bounds.Center())
	e.settle()
	c.editDraft.Set("失败后重试")
	e.settle()
	bridge.errs[rpcGroupSend] = errors.New("网络超时")
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if c.editSeq.Peek() != 1 || c.editDraft.Peek() != "失败后重试" || !slices.Equal(c.editAtts, []string{"/work/report.pdf"}) {
		t.Fatalf("提交失败应保留编辑态、内容与原附件：seq=%d draft=%q atts=%v", c.editSeq.Peek(), c.editDraft.Peek(), c.editAtts)
	}
	if !e.tt.HasText("网络超时") {
		t.Fatalf("提交失败应显示错误文案，texts=%q", e.tt.Texts())
	}
	reqID1 := bridge.lastArgs(rpcGroupSend)["requestId"]
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	reqID2 := bridge.lastArgs(rpcGroupSend)["requestId"]
	if reqID1 == "" || reqID1 != reqID2 {
		t.Fatalf("同一内容失败重发应沿用 requestId：%v vs %v", reqID1, reqID2)
	}
	// 清空文字（纯附件消息）应生成新 requestId 并可成功发送，保留原附件。
	delete(bridge.errs, rpcGroupSend)
	c.editDraft.Set("")
	e.settle()
	e.clickAccess(ui.RoleButton, m.CommonSend())
	args3 := bridge.lastArgs(rpcGroupSend)
	if args3["requestId"] == reqID1 {
		t.Fatalf("文字变化后应生成新 requestId：%v", args3["requestId"])
	}
	if args3["text"] != "" || !slices.Equal(toStringSlice(args3["attachments"]), []string{"/work/report.pdf"}) {
		t.Fatalf("纯附件消息清空文字后应可提交并保留原附件：%v", args3)
	}
	if c.editSeq.Peek() != 0 || !e.tt.HasText("att:/work/report.pdf") {
		t.Fatalf("提交成功后应退出编辑态并保留原附件显示，seq=%d texts=%q", c.editSeq.Peek(), e.tt.Texts())
	}
	e.assertClean()
}

func TestGroupInlineEditSwitchGroupIsolation(t *testing.T) {
	const (
		g1   = "g000000000001"
		g2   = "g000000000002"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(g1, "一号群", botA, botB), seedGroup(g2, "二号群", botA, botB))
	at := testNow.Add(-5 * time.Minute).UnixMilli()
	gf.msgs[g1] = []groupMessage{{Seq: 1, Author: authorUser, Text: "群一原文", At: at}}
	gf.msgs[g2] = []groupMessage{{Seq: 1, Author: authorUser, Text: "群二原文", At: at}}
	bridge.groups = gf
	e := newInlineEditEnv(t, bridge, host, ui.NewSignal(false))

	e.click("一号群")
	c1 := e.workspace().conv(g1)
	c1.draft.Set("群一底部草稿")
	md1, _ := e.tt.Find("md:群一原文")
	e.tt.MoveTo(md1.Center())
	e.tt.Frame()
	e.tt.ClickAt(editBtnForLastUser(t, e.tt, m).Bounds.Center())
	e.settle()
	e.tt.Type("-改")
	e.settle()

	e.click("二号群")
	c2 := e.workspace().conv(g2)
	c2.draft.Set("群二底部草稿")
	if c2.editSeq.Peek() != 0 {
		t.Fatalf("切到二号群时不应串入一号群编辑态，editSeq=%d", c2.editSeq.Peek())
	}
	e.click("一号群")
	if c1.editSeq.Peek() != 1 || c1.editDraft.Peek() != "群一原文-改" || c1.draft.Peek() != "群一底部草稿" {
		t.Fatalf("切回一号群应保留编辑态与草稿：editSeq=%d editDraft=%q draft=%q", c1.editSeq.Peek(), c1.editDraft.Peek(), c1.draft.Peek())
	}
	if c2.draft.Peek() != "群二底部草稿" {
		t.Fatalf("二号群底部草稿应保留，got=%q", c2.draft.Peek())
	}
	e.assertClean()
}

func TestGroupInlineEditDropsStaleResponses(t *testing.T) {
	const (
		gid  = "g000000000001"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "攻关小组", botA, botB))
	at := testNow.Add(-5 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "早轮", At: at},
		{Seq: 2, Author: botA, Text: "早轮回复", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser},
		{Seq: 3, Author: authorUser, Text: "旧问题", At: at + 2000},
		{Seq: 4, Author: botB, Text: "旧回复-不得复活", At: at + 3000, Round: 2, ReplyTo: 3, By: authorUser},
	}
	gf.rounds[gid] = []replyRound{
		{Seq: 1, Goal: "早轮", At: at, Jobs: []replyJob{{ID: 1, Round: 1, BotID: botA, State: jobDone, ReplySeq: 2}}},
		{Seq: 2, Goal: "旧问题", At: at + 2000, Jobs: []replyJob{{ID: 2, Round: 2, BotID: botB, State: jobDone, ReplySeq: 4}}},
	}
	bridge.groups = gf
	e := newInlineEditEnv(t, bridge, host, ui.NewSignal(false))
	e.click("攻关小组")
	c := e.workspace().conv(gid)

	// 捕获编辑前发出的旧 messages / state 回包，延迟到编辑提交成功后才释放。
	bridge.hold = rpcGroupMessages
	e.workspace().loadMessages(c)
	heldMsgs := bridge.held
	bridge.held = nil
	bridge.hold = rpcGroupState
	e.workspace().loadState(c)
	heldState := bridge.held
	bridge.hold, bridge.held = "", nil

	md3, _ := e.tt.Find("md:旧问题")
	e.tt.MoveTo(md3.Center())
	e.tt.Frame()
	e.tt.ClickAt(editBtnForLastUser(t, e.tt, m).Bounds.Center())
	e.settle()
	c.editDraft.Set("新问题 @小猫 看看")
	e.settle()
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if e.tt.HasText("md:旧回复-不得复活") || !e.tt.HasText("md:新问题 @小猫 看看") {
		t.Fatalf("编辑提交后应立刻折叠旧回复并显示新问题，texts=%q", e.tt.Texts())
	}

	// 释放编辑前发出的旧回包（旧 gen 与旧 epoch），均应被丢弃。
	for _, fn := range heldMsgs {
		fn()
	}
	for _, fn := range heldState {
		fn()
	}
	e.settle()
	if e.tt.HasText("md:旧回复-不得复活") || e.tt.HasText("md:旧问题") {
		t.Fatalf("旧 gen/epoch 的迟到回包不得复活旧消息或旧回复，texts=%q", e.tt.Texts())
	}
	// 再模拟一个旧 epoch 但当前 gen 匹配的回包（服务端旧游标缓存延迟到达）。
	ws := e.workspace()
	bridge.hold = rpcGroupMessages
	ws.loadMessages(c)
	staleCall := bridge.held
	bridge.hold, bridge.held = "", nil
	prevEpoch := c.msgEpoch
	c.msgEpoch = prevEpoch + 1
	for _, fn := range staleCall {
		fn()
	}
	e.settle()
	if e.tt.HasText("md:旧回复-不得复活") {
		t.Fatalf("旧 epoch 回包不得复活旧回复，texts=%q", e.tt.Texts())
	}
	// 还原为服务端真实 epoch 后，带新状态推送补拉仍正确一致。
	c.msgEpoch = prevEpoch
	ws.refreshConv(c)
	e.settle()
	if !e.tt.HasText("md:新问题 @小猫 看看") || e.tt.HasText("md:旧回复-不得复活") {
		t.Fatalf("对账后消息流应与服务端一致，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

func TestGroupInlineEditFrameByFrameAndReduced(t *testing.T) {
	const (
		gid  = "g000000000001"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "攻关小组", botA, botB))
	at := testNow.Add(-20 * time.Minute).UnixMilli()
	seq := int64(0)
	for i := 1; i <= 10; i++ {
		seq++
		gf.msgs[gid] = append(gf.msgs[gid], groupMessage{Seq: seq, Author: authorUser, Text: fmt.Sprintf("历史问题-%d", i), At: at + seq*1000})
		seq++
		gf.msgs[gid] = append(gf.msgs[gid], groupMessage{Seq: seq, Author: botA, Text: fmt.Sprintf("历史回复-%d", i), At: at + seq*1000, Round: seq - 1, ReplyTo: seq - 1, By: authorUser})
	}
	lastUserSeq := seq - 1
	bridge.groups = gf

	reduced := ui.NewSignal(false)
	e := newInlineEditEnv(t, bridge, host, reduced)
	e.click("攻关小组")
	c := e.workspace().conv(gid)

	countText := func(needle string) int {
		n := 0
		for _, txt := range e.tt.Texts() {
			if txt == needle {
				n++
			}
		}
		return n
	}
	stepFrames := func(phase string, check func()) {
		t.Helper()
		for range 10 {
			e.tt.Advance(16 * time.Millisecond)
			e.tt.Frame()
			if check != nil {
				check()
			}
		}
		_ = phase
	}

	// 1. 逐帧展开编辑态。
	lastMd, ok := e.tt.Find("md:历史问题-10")
	if !ok {
		t.Fatal("找不到最后一条用户消息")
	}
	e.tt.MoveTo(lastMd.Center())
	e.tt.Frame()
	e.tt.ClickAt(editBtnForLastUser(t, e.tt, m).Bounds.Center())
	stepFrames("expand", func() {
		if c.editSeq.Peek() != lastUserSeq {
			t.Fatal("展开编辑逐帧期间 editSeq 不应闪回")
		}
		if countText("md:历史问题-10") != 0 {
			t.Fatal("展开编辑期间原气泡应已被编辑框替代")
		}
	})

	// 2. 逐帧取消编辑态。
	e.tt.Key(0, ui.KeyEscape)
	stepFrames("cancel", func() {
		if c.editSeq.Peek() != 0 {
			t.Fatal("取消编辑逐帧期间 editSeq 不应闪回")
		}
		if countText("md:历史问题-10") != 1 {
			t.Fatalf("取消编辑逐帧期间气泡数量应恒为 1，got=%d", countText("md:历史问题-10"))
		}
	})

	// 3. 逐帧提交替换：旧问题和旧回复立即消失，新问题只出现 1 份，且不发生重复、闪回或跳滚。
	lastMd, _ = e.tt.Find("md:历史问题-10")
	e.tt.MoveTo(lastMd.Center())
	e.tt.Frame()
	e.tt.ClickAt(editBtnForLastUser(t, e.tt, m).Bounds.Center())
	e.settle()
	c.editDraft.Set("修订后的问题-10 @小狐 看看")
	e.settle()
	e.tt.Key(0, ui.KeyEnter)
	var prevAnchorY float32 = -1
	stepFrames("submit", func() {
		if countText("md:历史问题-10") != 0 || countText("md:历史回复-10") != 0 {
			t.Fatal("提交替换逐帧期间旧问题或旧回复不得闪回")
		}
		if got := countText("md:修订后的问题-10 @小狐 看看"); got != 1 {
			t.Fatalf("提交替换逐帧期间新问题应只出现 1 份，got=%d", got)
		}
		if anc, ok := e.tt.Find("md:历史问题-9"); ok {
			// 编辑重发对齐主对话 220ms EasePlumeOut 平滑上推至顶部留白处，允许上方消息单调上移，严禁回弹或下坠。
			if prevAnchorY >= 0 && anc.Y > prevAnchorY+0.5 {
				t.Fatalf("提交替换逐帧期间上方消息不应回弹或下坠：%.1f→%.1f", prevAnchorY, anc.Y)
			}
			prevAnchorY = anc.Y
		}
	})
	// 再推进 6 帧确认 220ms 滑行已完全收敛停稳。
	stepFrames("submit-settle", func() {
		if anc, ok := e.tt.Find("md:历史问题-9"); ok {
			if prevAnchorY >= 0 && math.Abs(float64(anc.Y-prevAnchorY)) > 1.0 {
				t.Fatalf("编辑重发滑行结束后上方消息未停稳：%.1f→%.1f", prevAnchorY, anc.Y)
			}
			prevAnchorY = anc.Y
		}
	})

	// 4. 新回复到达并完成本轮任务后，逐帧检查不重复、旧内容不闪回。
	newReplySeq := gf.allocSeq(gid)
	gf.msgs[gid] = append(gf.msgs[gid], groupMessage{
		Seq: newReplySeq, Author: botA, Text: "修订后的新回复-10",
		At: testNow.UnixMilli(), Round: newReplySeq - 1, ReplyTo: newReplySeq - 1, By: authorUser,
	})
	if n := len(gf.rounds[gid]); n > 0 {
		for ji := range gf.rounds[gid][n-1].Jobs {
			gf.rounds[gid][n-1].Jobs[ji].State = jobDone
			gf.rounds[gid][n-1].Jobs[ji].ReplySeq = newReplySeq
		}
	}
	gf.active[gid] = false
	for _, fn := range bridge.subs {
		if fn != nil {
			fn(topicGroupActivity, json.RawMessage(`{"groupId":"`+gid+`"}`))
		}
	}
	stepFrames("new-reply", func() {
		if countText("md:历史回复-10") != 0 {
			t.Fatal("新回复出现期间旧回复不得闪回")
		}
		if got := countText("md:修订后的新回复-10"); got != 1 {
			t.Fatalf("新回复逐帧期间应只出现 1 份，got=%d", got)
		}
	})

	// 5. 减弱动效下展开、取消、提交首帧即正确。
	reduced.Set(true)
	revMd, _ := e.tt.Find("md:修订后的问题-10 @小狐 看看")
	e.tt.MoveTo(revMd.Center())
	e.tt.Frame()
	e.tt.ClickAt(editBtnForLastUser(t, e.tt, m).Bounds.Center())
	e.tt.Frame()
	if !e.tt.Focused(m.ChatEditMessageLabel()) || countText("md:修订后的问题-10 @小狐 看看") != 0 {
		t.Fatal("减弱动效展开编辑首帧应立即切换并聚焦")
	}
	e.tt.Key(0, ui.KeyEscape)
	e.tt.Frame()
	if countText("md:修订后的问题-10 @小狐 看看") != 1 || c.editSeq.Peek() != 0 {
		t.Fatal("减弱动效取消编辑首帧应立即恢复气泡")
	}
	e.tt.MoveTo(revMd.Center())
	e.tt.Frame()
	e.tt.ClickAt(editBtnForLastUser(t, e.tt, m).Bounds.Center())
	e.tt.Frame()
	c.editDraft.Set("终稿-10")
	e.tt.Frame()
	e.tt.Key(0, ui.KeyEnter)
	e.tt.Frame()
	if countText("md:终稿-10") != 1 || countText("md:修订后的新回复-10") != 0 {
		t.Fatal("减弱动效提交编辑首帧应立即替换为终稿且移除旧回复")
	}
	e.assertClean()
}
