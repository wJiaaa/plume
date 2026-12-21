// group_edit_again_test.go 验收拍档群聊用户消息的「重新编辑」按钮与原地编辑主流程：
// 每条用户消息都有 30×30 铅笔按钮而拍档消息没有；非最后一条禁用提示 ChatEditDisabledNotLast，
// 回合进行中最后一条禁用提示 ChatEditDisabledRunning，空闲最后一条可点提示 BotsEditAgain；
// 悬停显隐逐帧不挪位、减弱动效首帧切换；点击原地展开编辑框（聚焦、光标在末尾、原附件保留、
// 末尾 @ 提及不误弹菜单、底部草稿与附件不受影响）；Esc/× 取消、空白禁发、Enter 提交替换旧后缀。
package bots

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func hasTooltipText(tt *ui.Tester, want string) bool {
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleTooltip && info.Name == want {
			return true
		}
	}
	return tt.HasText(want)
}

func TestGroupTimelineEditAgain(t *testing.T) {
	const (
		gid  = "g000000000001"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	m := locales.In("zh-Hans")
	prevNow := nowFunc
	nowFunc = func() time.Time { return testNow }
	t.Cleanup(func() { nowFunc = prevNow })

	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "攻关小组", botA, botB))
	at := testNow.Add(-5 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "@小狐 帮我排查登录问题", Attachments: []string{"/work/old.txt"}, At: at},
		{Seq: 2, Author: botA, Text: "FIRST-REPLY", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser},
		{Seq: 3, Author: authorUser, Text: "@小猫", Attachments: []string{"/work/log.txt"}, At: at + 2000},
		{Seq: 4, Author: botB, Text: "SECOND-REPLY", At: at + 3000, Round: 2, ReplyTo: 3, By: authorUser},
	}
	gf.rounds[gid] = []replyRound{
		{Seq: 1, Goal: "@小狐 帮我排查登录问题", At: at, Jobs: []replyJob{
			{ID: 1, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobDone, StartedAt: at, EndedAt: at + 1000, ReplySeq: 2},
		}},
		{Seq: 2, Goal: "@小猫", At: at + 2000, Jobs: []replyJob{
			{ID: 2, Round: 2, BotID: botB, SessionID: "gs-b", By: authorUser, State: jobDone, StartedAt: at + 2000, EndedAt: at + 3000, ReplySeq: 4},
		}},
	}
	bridge.groups = gf

	reduced := ui.NewSignal(false)
	cache := pluginsurface.NewMemoryViewCache()
	e := &botsEnv{t: t, bridge: bridge, host: host, shown: ui.NewSignal(true), dark: ui.NewSignal(false)}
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
			return theme.Target{Dark: false, Accent: theme.AccentBlue, Contrast: 0.6, Reduced: reduced.Get()}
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
	e.click("攻关小组")
	e.settle()

	// 1. 两条用户消息都有 30×30 铅笔按钮，拍档消息没有。
	user1Md, ok := e.tt.Find("md:@小狐 帮我排查登录问题")
	if !ok {
		t.Fatal("找不到第一条用户消息")
	}
	reply1Md, _ := e.tt.Find("md:FIRST-REPLY")
	user2Md, _ := e.tt.Find("md:@小猫")
	reply2Md, _ := e.tt.Find("md:SECOND-REPLY")
	findEdits := func() (ui.AccessInfo, ui.AccessInfo) {
		var edits []ui.AccessInfo
		for _, info := range e.tt.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == m.BotsEditAgain() {
				edits = append(edits, info)
			}
		}
		if len(edits) != 2 {
			t.Fatalf("应有 2 个「重新编辑」按钮（拍档消息没有），实际 %d 个：%+v", len(edits), edits)
		}
		for _, btn := range edits {
			if btn.Bounds.W != 30 || btn.Bounds.H != 30 {
				t.Fatalf("「重新编辑」按钮应为 30×30，实际 %+v", btn.Bounds)
			}
			if btn.Bounds.Y > reply1Md.Y && btn.Bounds.Y < user2Md.Y {
				t.Fatalf("第一条拍档消息操作行不应出现「重新编辑」：%+v", btn.Bounds)
			}
			if btn.Bounds.Y > reply2Md.Y {
				t.Fatalf("第二条拍档消息操作行不应出现「重新编辑」：%+v", btn.Bounds)
			}
		}
		if edits[0].Bounds.Y > edits[1].Bounds.Y {
			return edits[1], edits[0]
		}
		return edits[0], edits[1]
	}
	edit1Info, edit2Info := findEdits()
	if !edit1Info.Disabled {
		t.Fatal("非最后一条用户消息的铅笔按钮应禁用")
	}
	if edit2Info.Disabled {
		t.Fatal("空闲态最后一条用户消息的铅笔按钮应可点")
	}
	edit1, edit2 := edit1Info.Bounds, edit2Info.Bounds

	// 2. 悬停第一条用户消息 10 帧逐帧检查淡入单调且下方消息不挪位，并验证禁用提示。
	imgInk := func(rect ui.Rect) int {
		img := e.tt.Image()
		ref := img.At(int(rect.X-80), int(rect.Y+rect.H/2))
		rr, rg, rb, _ := ref.RGBA()
		absInt := func(v int) int {
			if v < 0 {
				return -v
			}
			return v
		}
		n := 0
		for y := int(rect.Y); y < int(rect.Y+rect.H); y++ {
			for x := int(rect.X); x < int(rect.X+rect.W); x++ {
				cr, cg, cb, _ := img.At(x, y).RGBA()
				n += max(absInt(int(cr>>8)-int(rr>>8)), absInt(int(cg>>8)-int(rg>>8)), absInt(int(cb>>8)-int(rb>>8)))
			}
		}
		return n
	}
	if ink := imgInk(edit1); ink != 0 {
		t.Fatalf("未悬停时第一条用户消息的「重新编辑」应隐藏，ink=%d", ink)
	}
	e.tt.MoveTo(user1Md.Center())
	prev := 0
	for range 10 {
		e.tt.Advance(16 * time.Millisecond)
		e.tt.Frame()
		ink := imgInk(edit1)
		if ink < prev {
			t.Fatalf("悬停淡入期间透明度应单调上升：%d→%d", prev, ink)
		}
		if cur, _ := e.tt.Find("md:FIRST-REPLY"); cur.Y != reply1Md.Y {
			t.Fatalf("悬停出现操作行时下方回复不应挪位：%.1f→%.1f", reply1Md.Y, cur.Y)
		}
		if cur, _ := e.tt.Find("md:@小猫"); cur.Y != user2Md.Y {
			t.Fatalf("悬停出现操作行时下方消息不应挪位：%.1f→%.1f", user2Md.Y, cur.Y)
		}
		prev = ink
	}
	if prev == 0 {
		t.Fatal("悬停后「重新编辑」按钮应可见")
	}
	e.tt.MoveTo(edit1.Center())
	e.tt.Advance(800 * time.Millisecond)
	e.tt.Frame()
	if !hasTooltipText(e.tt, m.ChatEditDisabledNotLast()) {
		t.Fatalf("非最后一条用户消息禁用提示应为 %q，texts=%q", m.ChatEditDisabledNotLast(), e.tt.Texts())
	}

	// 3. 减弱动效时移出首帧即隐藏、悬停首帧即显示。
	reduced.Set(true)
	e.tt.MoveTo(ui.Point{X: 10, Y: 10})
	e.tt.Frame()
	if ink := imgInk(edit1); ink != 0 {
		t.Fatalf("减少动效移出首帧应直接隐藏，ink=%d", ink)
	}
	e.tt.MoveTo(user1Md.Center())
	e.tt.Frame()
	if ink := imgInk(edit1); ink == 0 {
		t.Fatal("减少动效悬停首帧应直接显示")
	}

	// 4. 回合进行中时最后一条用户消息铅笔禁用且提示 ChatEditDisabledRunning。
	c := e.workspace().conv(gid)
	c.active = true
	c.bump()
	e.settle()
	_, edit2Running := findEdits()
	if !edit2Running.Disabled {
		t.Fatal("回合进行中最后一条用户消息的铅笔按钮应禁用")
	}
	e.tt.MoveTo(user2Md.Center())
	e.tt.Frame()
	e.tt.MoveTo(edit2Running.Bounds.Center())
	e.tt.Advance(800 * time.Millisecond)
	e.tt.Frame()
	if !hasTooltipText(e.tt, m.ChatEditDisabledRunning()) {
		t.Fatalf("回合进行中禁用提示应为 %q，texts=%q", m.ChatEditDisabledRunning(), e.tt.Texts())
	}
	// 点击被禁用的按钮不应进入编辑态。
	e.tt.ClickAt(edit2Running.Bounds.Center())
	e.settle()
	if c.editSeq.Peek() != 0 {
		t.Fatalf("回合进行中点击铅笔不应进入编辑态，editSeq=%d", c.editSeq.Peek())
	}

	// 恢复空闲后，最后一条用户消息可点且提示 BotsEditAgain。
	c.active = false
	c.bump()
	e.settle()
	e.tt.MoveTo(ui.Point{X: 10, Y: 10})
	e.tt.Frame()
	_, edit2Idle := findEdits()
	if edit2Idle.Disabled {
		t.Fatal("空闲后最后一条用户消息铅笔应恢复可点")
	}
	e.tt.MoveTo(user2Md.Center())
	e.tt.Frame()
	e.tt.MoveTo(edit2Idle.Bounds.Center())
	e.tt.Advance(800 * time.Millisecond)
	e.tt.Frame()
	if !hasTooltipText(e.tt, m.BotsEditAgain()) {
		t.Fatalf("空闲可点铅笔提示应为 %q，texts=%q", m.BotsEditAgain(), e.tt.Texts())
	}

	// 5. 底部已有草稿与附件时点击最后一条用户消息铅笔：原地展开、聚焦、光标在末尾、原附件保留、
	//    末尾 @小猫 不误弹 @ 候选菜单、底部草稿与附件完全不受影响。
	c.draft.Set("底部未发草稿")
	c.atts.Set([]string{"/work/draft.md"})
	e.settle()
	e.tt.ClickAt(edit2.Center())
	e.settle()
	if c.editSeq.Peek() != 3 {
		t.Fatalf("应原地编辑最后一条用户消息 seq=3，got=%d", c.editSeq.Peek())
	}
	if c.editDraft.Peek() != "@小猫" {
		t.Fatalf("editDraft 应为原消息文字，got=%q", c.editDraft.Peek())
	}
	if !slices.Equal(c.editAtts, []string{"/work/log.txt"}) || !e.tt.HasText("att:/work/log.txt") {
		t.Fatalf("原地编辑态应保留并展示原附件，editAtts=%v texts=%q", c.editAtts, e.tt.Texts())
	}
	if c.draft.Peek() != "底部未发草稿" || !slices.Equal(c.atts.Peek(), []string{"/work/draft.md"}) {
		t.Fatalf("原地编辑不得影响底部草稿与附件：draft=%q atts=%v", c.draft.Peek(), c.atts.Peek())
	}
	if !e.tt.Focused(m.ChatEditMessageLabel()) {
		t.Fatal("原地编辑展开后焦点应落在编辑输入框")
	}
	if e.tt.HasText(m.BotsEveryoneMention()) {
		t.Fatal("原消息末尾为 @小猫 时不应误弹 @ 候选菜单")
	}

	// 6. Esc 与 × 取消编辑。
	e.tt.Key(0, ui.KeyEscape)
	e.settle()
	if c.editSeq.Peek() != 0 {
		t.Fatalf("Esc 应取消编辑，editSeq=%d", c.editSeq.Peek())
	}
	e.tt.MoveTo(user2Md.Center())
	e.tt.Frame()
	e.tt.ClickAt(edit2.Center())
	e.settle()
	if c.editSeq.Peek() != 3 {
		t.Fatalf("再次点击铅笔应重新展开编辑，editSeq=%d", c.editSeq.Peek())
	}
	e.clickAccess(ui.RoleButton, m.CommonCancel())
	if c.editSeq.Peek() != 0 {
		t.Fatalf("点击 × 应取消编辑，editSeq=%d", c.editSeq.Peek())
	}

	// 7. 清空文字且无附件时不可发送；本条消息有原附件，再测空白提交拦截与修改后 Enter 替换旧后缀。
	e.tt.MoveTo(user2Md.Center())
	e.tt.Frame()
	e.tt.ClickAt(edit2.Center())
	e.settle()
	// 继续输入应追加在 @小猫 末尾。
	e.tt.Type(" 再看一眼")
	e.settle()
	if got := c.editDraft.Peek(); got != "@小猫 再看一眼" {
		t.Fatalf("光标应在原文末尾追加输入，got=%q", got)
	}
	// 清空草稿和临时测试无附件空白不能发。
	origAtts := c.editAtts
	c.editAtts = nil
	c.editDraft.Set("   ")
	e.settle()
	sendCalls := bridge.count(rpcGroupSend)
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if bridge.count(rpcGroupSend) != sendCalls {
		t.Fatal("无附件且为空白文字时 Enter 不得提交编辑")
	}
	// 还原原附件和修改文字后 Enter 提交。
	c.editAtts = origAtts
	c.editDraft.Set("@小猫 再看一眼")
	e.settle()
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if args := bridge.lastArgs(rpcGroupSend); args["text"] != "@小猫 再看一眼" || args["editSeq"] != float64(3) || args["requestId"] == "" {
		t.Fatalf("提交编辑参数不对：%v", args)
	} else if !slices.Equal(toStringSlice(args["attachments"]), []string{"/work/log.txt"}) {
		t.Fatalf("提交编辑应显式带回原附件：%v", args["attachments"])
	}
	if c.editSeq.Peek() != 0 {
		t.Fatalf("提交成功后应退出编辑态，editSeq=%d", c.editSeq.Peek())
	}
	if e.tt.HasText("md:SECOND-REPLY") || slices.Contains(e.tt.Texts(), "md:@小猫") {
		t.Fatalf("提交替换后旧消息与旧回复应移除，texts=%q", e.tt.Texts())
	}
	if !e.tt.HasText("md:FIRST-REPLY") || !e.tt.HasText("md:@小猫 再看一眼") {
		t.Fatalf("早轮应保留且新消息应显示，texts=%q", e.tt.Texts())
	}
	if c.draft.Peek() != "底部未发草稿" || !slices.Equal(c.atts.Peek(), []string{"/work/draft.md"}) {
		t.Fatalf("提交编辑后底部草稿与附件仍应原封不动：draft=%q atts=%v", c.draft.Peek(), c.atts.Peek())
	}
	e.assertClean()
}

func toStringSlice(v any) []string {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
