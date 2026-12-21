// group_edit_again_test.go 验收拍档群聊自己消息的「重新编辑」按钮：每条自己的消息都有铅笔按钮而拍档消息没有，
// 点击后将原文（含 @ 提及与附件）放回输入框、直接覆盖已有草稿、获得焦点且光标在末尾，
// 改完发出新增一条新消息且保留原消息与后续回复；悬停显隐逐帧不挪动其它内容，减少动效首帧切换。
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
		{Seq: 1, Author: authorUser, Text: "@小狐 帮我排查登录问题", Attachments: []string{"/work/log.txt"}, At: at},
		{Seq: 2, Author: botA, Text: "FIRST-REPLY", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser},
		{Seq: 3, Author: authorUser, Text: "@小猫", At: at + 2000},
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

	// 1. 两条自己的消息都有「重新编辑」按钮（30×30），拍档消息上找不到。
	user1Md, ok := e.tt.Find("md:@小狐 帮我排查登录问题")
	if !ok {
		t.Fatal("找不到第一条用户消息")
	}
	reply1Md, _ := e.tt.Find("md:FIRST-REPLY")
	user2Md, _ := e.tt.Find("md:@小猫")
	reply2Md, _ := e.tt.Find("md:SECOND-REPLY")
	var edits []ui.AccessInfo
	for _, info := range e.tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == m.BotsEditAgain() {
			edits = append(edits, info)
		}
	}
	if len(edits) != 2 {
		t.Fatalf("应有 2 个「重新编辑」按钮（每条自己的消息一个，拍档消息没有），实际 %d 个：%+v", len(edits), edits)
	}
	for _, btn := range edits {
		if btn.Bounds.W != 30 || btn.Bounds.H != 30 {
			t.Fatalf("「重新编辑」按钮应与同排按钮同尺寸 30×30，实际 %+v", btn.Bounds)
		}
		if btn.Bounds.Y > reply1Md.Y && btn.Bounds.Y < user2Md.Y {
			t.Fatalf("第一条拍档消息操作行不应出现「重新编辑」：%+v", btn.Bounds)
		}
		if btn.Bounds.Y > reply2Md.Y {
			t.Fatalf("第二条拍档消息操作行不应出现「重新编辑」：%+v", btn.Bounds)
		}
	}
	edit1, edit2 := edits[0].Bounds, edits[1].Bounds
	if edit1.Y > edit2.Y {
		edit1, edit2 = edit2, edit1
	}

	// 2. 悬停第一条用户消息时，操作行淡入过程中其它消息位置逐帧不变。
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

	// 3. 减少动效时移出首帧即隐藏、悬停首帧即显示。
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

	// 4. 已有草稿和附件时，点击第一条（旧消息，非最后一条）的「重新编辑」：
	//    与主对话 RestoreSessionDraft 一致，直接覆盖现有草稿和附件，获得焦点、光标在末尾。
	c := e.workspace().conv(gid)
	c.draft.Set("旧草稿")
	c.atts.Set([]string{"/work/draft.md"})
	e.settle()
	e.tt.ClickAt(edit1.Center())
	e.settle()
	if c.draft.Peek() != "@小狐 帮我排查登录问题" {
		t.Fatalf("点击「重新编辑」应覆盖已有草稿为原文，got=%q", c.draft.Peek())
	}
	if !slices.Equal(c.atts.Peek(), []string{"/work/log.txt"}) {
		t.Fatalf("点击「重新编辑」应覆盖已有附件为原消息附件，got=%v", c.atts.Peek())
	}
	if !e.tt.Focused(m.BotsGroupPlaceholder("攻关小组")) {
		t.Fatal("点击「重新编辑」后焦点应落在群聊输入框")
	}

	// 5. 光标应在末尾：继续输入文字会追加在原文后面；发送后新增一条消息，原消息与后续回复均保留。
	e.tt.Type("，重点看刷新")
	e.settle()
	if got := c.draft.Peek(); got != "@小狐 帮我排查登录问题，重点看刷新" {
		t.Fatalf("光标应在原文末尾追加输入，got=%q", got)
	}
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if args := bridge.lastArgs(rpcGroupSend); args["text"] != "@小狐 帮我排查登录问题，重点看刷新" {
		t.Fatalf("发送参数应为修改后的新消息，got=%v", args)
	}
	if len(gf.msgs[gid]) != 5 || gf.msgs[gid][0].Text != "@小狐 帮我排查登录问题" || gf.msgs[gid][1].Text != "FIRST-REPLY" || gf.msgs[gid][3].Text != "SECOND-REPLY" {
		t.Fatalf("发送后应新增消息且保留全部旧消息与回复，got=%+v", gf.msgs[gid])
	}

	// 6. 原文结尾恰好是「@小猫」时，点击「重新编辑」不应误弹 @ 候选菜单，输入框聚焦且光标在末尾。
	e.tt.MoveTo(user2Md.Center())
	e.tt.Frame()
	e.tt.ClickAt(edit2.Center())
	e.settle()
	if c.draft.Peek() != "@小猫" || !e.tt.Focused(m.BotsGroupPlaceholder("攻关小组")) {
		t.Fatalf("放回末尾为 @ 提及的消息失败：draft=%q focused=%v", c.draft.Peek(), e.tt.Focused(m.BotsGroupPlaceholder("攻关小组")))
	}
	if e.tt.HasText(m.BotsEveryoneMention()) {
		t.Fatal("放回结尾为 @ 提及的原文时不应误弹出 @ 候选菜单")
	}
	e.tt.Type(" 再看一眼")
	e.settle()
	if got := c.draft.Peek(); got != "@小猫 再看一眼" {
		t.Fatalf("放回 @ 提及后光标应在末尾，got=%q", got)
	}
	e.assertClean()
}
