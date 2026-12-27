// group_timeline_test.go 验证群消息流交给宿主渲染：正文走宿主的主对话 Markdown（回复带写出它的成员会话、用户气泡按气泡样式、
// 流式回复按流渲染），正在回复的成员和回复完的消息都交给宿主列出那一轮的工具卡片，挂出与主对话同款的「回到底部」；停在底部时跟随新内容，往上翻后不再拉回，自己发消息时重新贴底。
package bots

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

// hostedRender 记录视图交给宿主渲染的正文与「回到底部」浮钮。
type hostedRender struct {
	md    map[string]pluginsurface.MarkdownSpec
	back  []pluginsurface.BackToBottomSpec
	tools map[string]turnToolsCall
	att   map[string][]string
}

// turnToolsCall 记下一次交给宿主列工具卡片的会话和这一轮的起止时间。
type turnToolsCall struct {
	sid      string
	from, to int64
}

// newHostedEnv 与 newBotsEnv 一样挂载侧栏和页面，只是宿主额外提供 Markdown 与 BackToBottom，并把调用记下来。
func newHostedEnv(t *testing.T, bridge *fakeBridge, host *fakeHost) (*botsEnv, *hostedRender) {
	t.Helper()
	prevNow := nowFunc
	nowFunc = func() time.Time { return testNow }
	t.Cleanup(func() { nowFunc = prevNow })
	rec := &hostedRender{md: map[string]pluginsurface.MarkdownSpec{}, tools: map[string]turnToolsCall{}, att: map[string][]string{}}
	e := &botsEnv{t: t, bridge: bridge, host: host, shown: ui.NewSignal(true), dark: ui.NewSignal(false), motion: ui.NewSignal(false)}
	cache := pluginsurface.NewMemoryViewCache()
	sideView := e.view("bots-sidebar", "ext:plume.bots:bots-sidebar", cache)
	pageView := e.view("bots", "ext:plume.bots:bots", cache)
	native := host.native()
	native.Markdown = func(spec pluginsurface.MarkdownSpec) {
		rec.md[spec.Key] = spec
		text := func() string { return "md:" + spec.Text }
		if spec.Stream != nil {
			text = func() string { return "md:" + spec.Stream() }
		}
		ui.Text(text).Key(spec.Key)
	}
	native.BackToBottom = func(spec pluginsurface.BackToBottomSpec) { rec.back = append(rec.back, spec) }
	native.TurnTools = func(key, sessionID string, from, to int64) { rec.tools[key] = turnToolsCall{sessionID, from, to} }
	native.Attachments = func(key string, paths []string) { rec.att[key] = paths }
	e.tt = ui.NewTester(func() {
		theme.Bind(theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: e.dark.Get(), Accent: theme.AccentBlue, Contrast: 0.6, Reduced: !e.motion.Get()}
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
	return e, rec
}

func TestGroupTimelineRendersThroughHostMarkdown(t *testing.T) {
	const gid = "g000000000001"
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
	at := testNow.Add(-10 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "大家好", At: at},
		{Seq: 2, Author: "b000000000001", Text: "**收到**", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser, StartedAt: at},
	}
	gf.rounds[gid] = []replyRound{{Seq: 1, Goal: "大家好", At: at, Jobs: []replyJob{
		{ID: 1, Round: 1, BotID: "b000000000001", SessionID: "gs-b000000000001", By: authorUser, State: jobDone, StartedAt: at, EndedAt: at + 1000, ReplySeq: 2},
		{ID: 2, Round: 1, BotID: "b000000000002", SessionID: "gs-b000000000002", By: authorUser, State: jobRunning, StartedAt: at + 1500},
	}}}
	bridge.groups = gf
	host.setLive("gs-b000000000002", memberLive{Running: true, Text: "正在写"})
	e, rec := newHostedEnv(t, bridge, host)
	e.click("攻关小组")

	if user := rec.md["bots-msg-"+gid+"-1-md"]; user.Text != "大家好" || !user.Bubble {
		t.Fatalf("用户消息应按气泡样式交给宿主渲染：%+v", user)
	}
	if reply := rec.md["bots-msg-"+gid+"-2-md"]; reply.Text != "**收到**" || reply.Bubble || reply.SessionID != "gs-b000000000001" {
		t.Fatalf("成员回复应带写出它的成员会话交给宿主渲染：%+v", reply)
	}
	live := rec.md["bots-live-"+gid+"-2-md"]
	if live.Stream == nil || live.Done == nil || live.Stream() != "正在写" || live.Done() || live.SessionID != "gs-b000000000002" {
		t.Fatalf("正在回复的正文应按流交给宿主渲染：%+v", live)
	}
	if got := rec.tools["bots-live-"+gid+"-2-tools"]; got != (turnToolsCall{"gs-b000000000002", at + 1500, 0}) {
		t.Fatalf("正在回复的成员应交给宿主按主对话的工具卡片列出这一轮（从开工起）的工具：%v", rec.tools)
	}
	if got := rec.tools["bots-msg-"+gid+"-2-tools"]; got != (turnToolsCall{"gs-b000000000001", at, at + 1000}) {
		t.Fatalf("回复完的消息也应按这次回复的起止时间列出那一轮的工具：%v", rec.tools)
	}
	if _, ok := rec.tools["bots-msg-"+gid+"-1-tools"]; ok {
		t.Fatalf("用户消息不应列工具卡片：%v", rec.tools)
	}
	if !e.tt.HasText("md:**收到**") || !e.tt.HasText("md:正在写") {
		t.Fatalf("消息流应显示宿主渲染的正文，texts=%q", e.tt.Texts())
	}
	if len(rec.back) == 0 || rec.back[len(rec.back)-1].Scroll == nil || rec.back[len(rec.back)-1].Key != "bots-tl-bottom-"+gid {
		t.Fatalf("消息流应挂出宿主的「回到底部」浮钮：%+v", rec.back)
	}
	e.assertClean()
}

// TestGroupTimelineReplyToolsFollowLateSession 回复和回复进度分两次读到：消息先到、写出它的成员会话后到时，回复认出会话后
// 照样交给宿主列出那一轮的工具卡片。
func TestGroupTimelineReplyToolsFollowLateSession(t *testing.T) {
	const gid = "g000000000001"
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
	at := testNow.Add(-10 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "大家好", At: at},
		{Seq: 2, Author: "b000000000001", Text: "收到", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser, StartedAt: at},
	}
	gf.rounds[gid] = []replyRound{{Seq: 1, Goal: "大家好", At: at, Jobs: []replyJob{
		{ID: 1, Round: 1, BotID: "b000000000001", By: authorUser, State: jobRunning, StartedAt: at},
	}}}
	bridge.groups = gf
	e, rec := newHostedEnv(t, bridge, host)
	e.click("攻关小组")
	if got, ok := rec.tools["bots-msg-"+gid+"-2-tools"]; ok {
		t.Fatalf("还不知道写出回复的会话时不应列工具卡片：%+v", got)
	}

	job := &gf.rounds[gid][0].Jobs[0]
	job.SessionID, job.State, job.EndedAt, job.ReplySeq = "gs-b000000000001", jobDone, at+1000, 2
	for _, fn := range bridge.subs {
		if fn != nil {
			fn(topicGroupActivity, json.RawMessage(`{"groupId":"`+gid+`"}`))
		}
	}
	e.settle()
	if got := rec.tools["bots-msg-"+gid+"-2-tools"]; got != (turnToolsCall{"gs-b000000000001", at, at + 1000}) {
		t.Fatalf("认出写出回复的会话后应列出那一轮的工具卡片：%v", rec.tools)
	}
	e.assertClean()
}

// TestGroupTimelineLiveFollowsLateSession 成员头一回在项目里干活时，开工那一刻会话还没开：会话开好、群状态刷新后，
// 正在回复的那一行要跟到新会话上，照样流式显示正文、列出这一轮的工具卡片，「等你确认」也认这个会话；操作行不提供「查看过程」或「回复」。
func TestGroupTimelineLiveFollowsLateSession(t *testing.T) {
	const gid = "g000000000001"
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
	at := testNow.Add(-10 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{{Seq: 1, Author: authorUser, Text: "大家好", At: at}}
	gf.rounds[gid] = []replyRound{{Seq: 1, Goal: "大家好", At: at, Jobs: []replyJob{
		{ID: 1, Round: 1, BotID: "b000000000001", By: authorUser, State: jobRunning, StartedAt: at},
	}}}
	bridge.groups = gf
	host.setLive("gs-b000000000001", memberLive{Running: true, Text: "正在写"})
	e, rec := newHostedEnv(t, bridge, host)
	e.click("攻关小组")
	if e.tt.HasText("md:正在写") {
		t.Fatalf("还不知道会话时不应有正文，texts=%q", e.tt.Texts())
	}

	gf.rounds[gid][0].Jobs[0].SessionID = "gs-b000000000001"
	for _, fn := range bridge.subs {
		if fn != nil {
			fn(topicGroupActivity, json.RawMessage(`{"groupId":"`+gid+`"}`))
		}
	}
	e.settle()
	if !e.tt.HasText("md:正在写") {
		t.Fatalf("会话开好后正在回复的那一行应流式显示正文，texts=%q", e.tt.Texts())
	}
	if got := rec.tools["bots-live-"+gid+"-1-tools"]; got != (turnToolsCall{"gs-b000000000001", at, 0}) {
		t.Fatalf("会话开好后应列出这一轮的工具卡片：%v", rec.tools)
	}
	host.setLive("gs-b000000000001", memberLive{Running: true, AwaitingApproval: true})
	e.settle()
	e.clickAccess(ui.RoleButton, locales.In("zh-Hans").BotsStatusAwaiting())
	spec := host.requests["bots-requests-"+gid]
	if spec.Prefer == nil || ui.Untrack(spec.Prefer) != "gs-b000000000001" {
		t.Fatalf("「等你确认」应把后来开好的那个会话的请求排到最前：%+v", host.requests)
	}
	// 这位的请求处理完就回到先来后到：他再来新请求时不再自动插到最前，再点一次才排前。
	host.setLive("gs-b000000000001", memberLive{Running: true})
	e.settle()
	if got := ui.Untrack(spec.Prefer); got != "" {
		t.Fatalf("不再等确认后应回到先来后到，实际仍优先 %q", got)
	}
	host.setLive("gs-b000000000001", memberLive{Running: true, AwaitingApproval: true})
	e.settle()
	if got := ui.Untrack(spec.Prefer); got != "" {
		t.Fatalf("同一位又来新请求时应按先来后到排，实际优先 %q", got)
	}
	e.clickAccess(ui.RoleButton, locales.In("zh-Hans").BotsStatusAwaiting())
	if got := ui.Untrack(host.requests["bots-requests-"+gid].Prefer); got != "gs-b000000000001" {
		t.Fatalf("再点「等你确认」应重新排到最前，实际 %q", got)
	}
	for _, removed := range []string{"查看过程", "回复"} {
		if _, ok := e.tt.AccessByRole(ui.RoleButton, removed); ok {
			t.Fatalf("运行中拍档行不应再出现 %q", removed)
		}
	}
	if len(host.panelTabs) != 0 {
		t.Fatalf("不应再打开拍档会话页签：%+v", host.panelTabs)
	}
	e.assertClean()
}

func TestGroupTimelineUserAttachmentsGoToHost(t *testing.T) {
	const gid = "g000000000001"
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
	at := testNow.Add(-10 * time.Minute).UnixMilli()
	withText := []string{"/work/shot.png", "/work/notes.txt"}
	onlyFiles := []string{"/work/demo.mp4"}
	gf.msgs[gid] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "看看这两份", Attachments: withText, At: at},
		{Seq: 2, Author: authorUser, Attachments: onlyFiles, At: at + 1000},
	}
	bridge.groups = gf
	e, rec := newHostedEnv(t, bridge, host)
	e.click("攻关小组")

	if got := rec.att["bots-msg-"+gid+"-1-att"]; !slices.Equal(got, withText) {
		t.Fatalf("用户消息的附件应交给宿主按主对话气泡的附件样式渲染：%v", rec.att)
	}
	if got := rec.att["bots-msg-"+gid+"-2-att"]; !slices.Equal(got, onlyFiles) {
		t.Fatalf("只发附件的消息也应交给宿主渲染附件：%v", rec.att)
	}
	if _, ok := rec.md["bots-msg-"+gid+"-1-md"]; !ok {
		t.Fatal("带字的消息仍应渲染气泡正文")
	}
	if _, ok := rec.md["bots-msg-"+gid+"-2-md"]; ok {
		t.Fatal("只发附件的消息不应再画一个空气泡")
	}
	e.assertClean()
}

func TestGroupTimelineFollowsUntilUserScrollsUp(t *testing.T) {
	const gid = "g000000000001"
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
	at := testNow.Add(-10 * time.Minute).UnixMilli()
	seq := int64(0)
	add := func(author string) {
		seq++
		gf.msgs[gid] = append(gf.msgs[gid], groupMessage{
			Seq: seq, Author: author, Text: fmt.Sprintf("第 %d 条消息，内容足够长以便撑出滚动", seq), At: at + seq*1000, Round: 1, ReplyTo: 1, By: authorUser,
		})
	}
	add(authorUser)
	for range 30 {
		add("b000000000001")
	}
	bridge.groups = gf
	e, rec := newHostedEnv(t, bridge, host)
	e.click("攻关小组")
	e.settle()
	if len(rec.back) == 0 {
		t.Fatal("消息流应挂出「回到底部」浮钮")
	}
	back := rec.back[len(rec.back)-1]
	st := back.Scroll
	atBottom := func() bool { return st.MaxY() > 0 && st.Y() >= st.MaxY()-1 }
	if !atBottom() {
		t.Fatalf("打开群聊时应停在底部：y=%v max=%v", st.Y(), st.MaxY())
	}

	// 往上翻之后来了新回复：不再拉回底部，只给「回到底部」加提示点。
	st.ScrollTo(0, 0)
	e.settle()
	add("b000000000002")
	bridge.emitActivity(gid)
	e.settle()
	if st.Y() > 1 || !back.Unread() {
		t.Fatalf("往上翻后不应被拉回底部，且应提示有新内容：y=%v unread=%v", st.Y(), back.Unread())
	}

	// 点「回到底部」后恢复跟随，之后的新回复继续贴底。
	back.OnReturn()
	st.ScrollTo(0, st.MaxY())
	e.settle()
	add("b000000000002")
	bridge.emitActivity(gid)
	e.settle()
	if !atBottom() || back.Unread() {
		t.Fatalf("回到底部后应继续跟随新内容并清掉提示点：y=%v max=%v unread=%v", st.Y(), st.MaxY(), back.Unread())
	}

	// 又往上翻了，但自己发了消息：经 220ms 平滑滑行重新贴底。
	st.ScrollTo(0, 0)
	e.settle()
	add(authorUser)
	bridge.emitActivity(gid)
	for range 18 {
		e.tt.Frame()
	}
	if !atBottom() {
		t.Fatalf("自己发消息后应重新贴底：y=%v max=%v", st.Y(), st.MaxY())
	}
	e.assertClean()
}

func TestGroupTimelineConsecutiveRepliesMerge(t *testing.T) {
	const (
		gid  = "g000000000001"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "攻关小组", botA, botB))
	at := testNow.Add(-10 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "按顺序汇报", At: at},
		{Seq: 2, Author: botA, Text: "A-1", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser},
		{Seq: 3, Author: authorSystem, Notice: "unknown_hidden", At: at + 1500},
		{Seq: 4, Author: botA, Text: "A-2", At: at + 2000, Round: 1, ReplyTo: 1, By: authorUser},
		{Seq: 5, Author: botB, Text: "B-1", At: at + 3000, Round: 1, ReplyTo: 1, By: authorUser},
		{Seq: 6, Author: botA, Text: "A-3", At: at + 4000, Round: 1, ReplyTo: 1, By: authorUser, Status: jobFailed, Reason: failError, Error: "网络中断"},
		{Seq: 7, Author: botA, Text: "A-4-retry-ok", At: at + 5000, Round: 1, ReplyTo: 1, By: authorUser},
		{Seq: 8, Author: authorSystem, Notice: noticeProjectAdded, Project: "/work/proj", At: at + 5500},
		{Seq: 9, Author: botA, Text: "A-5-after-notice", At: at + 6000, Round: 2, ReplyTo: 1, By: authorUser},
		{Seq: 10, Author: authorUser, Text: "再说一句", At: at + 7000},
		{Seq: 11, Author: botA, Text: "A-6-after-user", At: at + 8000, Round: 3, ReplyTo: 10, By: authorUser},
	}
	gf.rounds[gid] = []replyRound{{Seq: 3, Goal: "再说一句", At: at + 7000, Jobs: []replyJob{
		{ID: 10, Round: 3, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobRunning, StartedAt: at + 9000},
		{ID: 11, Round: 3, BotID: botB, SessionID: "gs-b", By: authorUser, State: jobRunning, StartedAt: at + 9500},
	}}}
	bridge.groups = gf
	host.setLive("gs-a", memberLive{Running: true, Text: "A-live", AwaitingApproval: true})
	host.setLive("gs-b", memberLive{Running: true, Text: "B-live", Activity: "正在检查"})
	e, _ := newHostedEnv(t, bridge, host)
	e.tt.Resize(1100, 1400)
	e.click("攻关小组")
	e.settle()

	// 只统计消息流（用户首条消息之后）里的名字，排除左栏侧边栏。
	allTexts := e.tt.Texts()
	start := slices.Index(allTexts, "md:按顺序汇报")
	if start < 0 {
		t.Fatalf("找不到消息流起点，texts=%q", allTexts)
	}
	tlTexts := allTexts[start:]
	countText := func(want string) int {
		n := 0
		for _, txt := range tlTexts {
			if txt == want {
				n++
			}
		}
		return n
	}
	// A 应该只在这 4 组开头显示名字：A-1(2)、A-3(6)、A-5(9)、A-6(11)。
	// A-2(4，跳过不可见系统消息合并)、A-4(7，紧随失败说明合并)、A-live(10，紧随 A-6 合并) 均不重复显示名字。
	nameA := twoBots()[0].Name
	nameB := twoBots()[1].Name
	if got := countText(nameA); got != 4 {
		t.Fatalf("拍档 A 的名字应只显示 4 次，实际 %d，tlTexts=%q", got, tlTexts)
	}
	// B 有 B-1(5) 和运行中 B-live(11)，共 2 次。
	if got := countText(nameB); got != 2 {
		t.Fatalf("拍档 B 的名字应显示 2 次，实际 %d，tlTexts=%q", got, tlTexts)
	}
	// A-live 是运行中续条，仍保留「等你确认」按钮。
	if !e.tt.HasText(locales.In("zh-Hans").BotsStatusAwaiting()) {
		t.Fatalf("运行中续条仍应保留「等你确认」，texts=%q", e.tt.Texts())
	}
	// 失败卡已被紧随的 A-4 重试成功替代，不应再显示「重试」按钮。
	if e.tt.HasText(locales.In("zh-Hans").CommonRetry()) {
		t.Fatalf("紧随重试成功后原失败卡不应再显示重试按钮，texts=%q", e.tt.Texts())
	}
	// 续条与首条正文左边对齐；同人段内不插操作行，段内条间距等于默认正文两段间距（0.86 * 14 = 12.04px）。
	mustFind := func(s string) ui.Rect {
		r, ok := e.tt.Find(s)
		if !ok {
			t.Fatalf("找不到 %q，texts=%q", s, e.tt.Texts())
		}
		return r
	}
	a1 := mustFind("md:A-1")
	a2 := mustFind("md:A-2")
	b1 := mustFind("md:B-1")
	a3 := mustFind("md:A-3")
	a4 := mustFind("md:A-4-retry-ok")
	a5 := mustFind("md:A-5-after-notice")
	a6 := mustFind("md:A-6-after-user")
	aLive := mustFind("md:A-live")
	if a2.X != a1.X || b1.X != a1.X || aLive.X != a6.X {
		t.Fatalf("正文左边未对齐：a1.X=%.1f a2.X=%.1f b1.X=%.1f a6.X=%.1f aLive.X=%.1f", a1.X, a2.X, b1.X, a6.X, aLive.X)
	}
	copyBetween := func(top, limit float32) []ui.Rect {
		var out []ui.Rect
		for _, info := range e.tt.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == locales.In("zh-Hans").CommonCopy() && info.Bounds.Y >= top && info.Bounds.Y < limit {
				out = append(out, info.Bounds)
			}
		}
		return out
	}
	// A-1 与 A-2 之间不应再有操作行；段末只有 A-2 下方一个复制按钮。
	if between := copyBetween(a1.Y+a1.H, a2.Y); len(between) != 0 {
		t.Fatalf("同一段 A-1 与 A-2 之间不应预留操作行：%v", between)
	}
	a2Copies := copyBetween(a2.Y+a2.H, b1.Y)
	if len(a2Copies) != 1 {
		t.Fatalf("第一段末尾应恰好有一个复制按钮：%v", a2Copies)
	}
	sameGap := a2.Y - (a1.Y + a1.H)
	if sameGap < 11.5 || sameGap > 12.6 {
		t.Fatalf("同人段内条间距应等于默认正文两段间距（~12.0px），实际 %.2fpx (a1=%+v a2=%+v)", sameGap, a1, a2)
	}
	// 不同人之间保持不变（操作行底→下段正文顶含 18px 段间距 + 22px 头部行 + 4px 间距 = 44px）。
	diffGap := b1.Y - (a2Copies[0].Y + a2Copies[0].H)
	if diffGap < 43 || diffGap > 45 {
		t.Fatalf("不同人之间间距（含 22px 头部行与 4px 间距）应在 44px 左右，实际 %.1fpx (copy=%+v b1=%+v)", diffGap, a2Copies[0], b1)
	}
	// A-3（淡色失败说明）与 A-4 重试成功合并：中间无复制按钮，A-4 下方恰好一个复制按钮。
	if between := copyBetween(a3.Y+a3.H, a4.Y); len(between) != 0 {
		t.Fatalf("失败说明与重试成功之间不应有操作行：%v", between)
	}
	a4Copies := copyBetween(a4.Y+a4.H, a5.Y)
	if len(a4Copies) != 1 {
		t.Fatalf("失败说明+重试成功段末应恰好有一个复制按钮：%v", a4Copies)
	}
	// A-6 末尾正跟着同一位拍档的运行中回复 A-live，中间不留操作行空隙。
	if between := copyBetween(a6.Y+a6.H, aLive.Y); len(between) != 0 {
		t.Fatalf("紧跟同位拍档运行中回复时不应插操作行空隙：%v", between)
	}
	// 点击 A-1/A-2 段末复制，应拼接整段正文（以空行分隔）。
	e.tt.ClickAt(a2Copies[0].Center())
	e.settle()
	if got := e.tt.Clipboard(); got != "A-1\n\nA-2" {
		t.Fatalf("整段复制应拼接 A-1 和 A-2，实际 %q", got)
	}
	// 点击 A-3/A-4 段末复制，应只拼接正文并跳过淡色失败说明「出错了：网络中断」。
	e.tt.ClickAt(a4Copies[0].Center())
	e.settle()
	if got := e.tt.Clipboard(); got != "A-3\n\nA-4-retry-ok" {
		t.Fatalf("失败说明+重试成功整段复制应跳过淡色说明，实际 %q", got)
	}
	e.assertClean()
}

// TestGroupTimelineActionRows 验收群聊操作行：拍档回复下方靠左只留「复制」，
// 按无障碍名字找不到「查看过程」「回复」；最新一段与旧段一样悬停/聚焦淡入（位置始终占位，减少动效首帧切换），用户纯附件消息也有时间和复制且无分叉/编辑/撤回。
func TestGroupTimelineActionRows(t *testing.T) {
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
		{Seq: 1, Author: authorUser, Attachments: []string{"/work/截图.png"}, At: at},
		{Seq: 2, Author: botA, Text: "OLD-REPLY", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser},
		{Seq: 3, Author: botB, Text: "LATEST-REPLY", At: at + 2000, Round: 1, ReplyTo: 1, By: authorUser},
	}
	gf.rounds[gid] = []replyRound{{Seq: 1, Goal: "", At: at, Jobs: []replyJob{
		{ID: 1, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobDone, StartedAt: at, EndedAt: at + 1000, ReplySeq: 2},
		{ID: 2, Round: 1, BotID: botB, SessionID: "gs-b", By: authorUser, State: jobDone, StartedAt: at + 1000, EndedAt: at + 2000, ReplySeq: 3},
	}}}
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

	// 1. 不加分叉、编辑、撤回，且拍档操作行已移除「查看过程」「回复」。
	for _, forbidden := range []string{m.ChatForkHere(), m.ChatEditResendLabel(), m.ChatRevertEditLabel(), "查看过程", "回复"} {
		if e.tt.HasText(forbidden) {
			t.Fatalf("群聊不应包含 %q", forbidden)
		}
		if _, ok := e.tt.AccessByRole(ui.RoleButton, forbidden); ok {
			t.Fatalf("群聊不应包含无障碍按钮 %q", forbidden)
		}
	}
	// 2. 拍档操作行只有「复制」，尺寸 30×30；最新一段同样占位在正文下方，未悬停时隐藏，悬停时淡入可见且不推动下方输入框（排除输入框的附件/发送按钮）。
	latestMd, ok := e.tt.Find("md:LATEST-REPLY")
	if !ok {
		t.Fatal("missing LATEST-REPLY")
	}
	var cRect ui.Rect
	for _, info := range e.tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == m.CommonCopy() && info.Bounds.Y >= latestMd.Y+latestMd.H && info.Bounds.Y >= cRect.Y {
			cRect = info.Bounds
		}
	}
	if cRect.W != 30 || cRect.H != 30 {
		t.Fatalf("操作按钮应为 30×30：copy=%+v", cRect)
	}
	if cRect.Y < latestMd.Y+latestMd.H || cRect.Y > latestMd.Y+latestMd.H+40 {
		t.Fatalf("最新回复操作行应紧贴正文下方：md=%+v copy=%+v", latestMd, cRect)
	}
	var latestBtns []ui.AccessInfo
	for _, info := range e.tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Bounds.Y >= latestMd.Y+latestMd.H && info.Bounds.Y < cRect.Y+cRect.H+8 {
			latestBtns = append(latestBtns, info)
		}
	}
	if len(latestBtns) != 1 || latestBtns[0].Name != m.CommonCopy() {
		t.Fatalf("最新回复操作行应只有「复制」一个按钮，实际 %+v", latestBtns)
	}
	if cRect.X != latestMd.X-8 {
		t.Fatalf("操作行应相对正文左移 8px：copy.X=%.1f md.X=%.1f", cRect.X, latestMd.X)
	}

	// 简易本地色差统计避免依赖 shell 包辅助。
	imgInk := func(rect ui.Rect) int {
		img := e.tt.Image()
		ref := img.At(int(rect.X-12), int(rect.Y+rect.H/2))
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

	inputBefore, ok := e.tt.AccessByRole(ui.RoleTextField, m.BotsGroupPlaceholder("攻关小组"))
	if !ok {
		t.Fatal("找不到群输入框")
	}
	if ink := imgInk(cRect); ink != 0 {
		t.Fatalf("最新一段回复未悬停时应隐藏操作行，ink=%d", ink)
	}
	e.tt.MoveTo(latestMd.Center())
	prevLatest := 0
	for range 10 {
		e.tt.Advance(16 * time.Millisecond)
		e.tt.Frame()
		ink := imgInk(cRect)
		if ink < prevLatest {
			t.Fatalf("悬停最新一段回复透明度应单调上升：%d→%d", prevLatest, ink)
		}
		if cur, ok := e.tt.AccessByRole(ui.RoleTextField, m.BotsGroupPlaceholder("攻关小组")); !ok || cur.Bounds.Y != inputBefore.Bounds.Y {
			t.Fatalf("悬停最新一段淡入期间下方输入框不应挪动：%.1f→%.1f", inputBefore.Bounds.Y, cur.Bounds.Y)
		}
		prevLatest = ink
	}
	if prevLatest == 0 {
		t.Fatal("悬停最新一段回复后「复制」应可见")
	}
	e.tt.MoveTo(ui.Point{X: 10, Y: 10})
	for range 12 {
		e.tt.Advance(16 * time.Millisecond)
		e.tt.Frame()
	}
	if ink := imgInk(cRect); ink != 0 {
		t.Fatalf("移出最新一段回复后操作行应淡出隐藏，ink=%d", ink)
	}
	// 键盘聚焦到最新一段的「复制」按钮时保持可见，失焦后隐藏。
	if err := e.tt.Focus(m.BotsGroupPlaceholder("攻关小组")); err != nil {
		t.Fatalf("聚焦群输入框失败：%v", err)
	}
	e.tt.Key(ui.Shift, ui.KeyTab)
	for range 12 {
		e.tt.Advance(16 * time.Millisecond)
		e.tt.Frame()
	}
	if ink := imgInk(cRect); ink == 0 {
		t.Fatalf("键盘聚焦最新一段「复制」按钮后操作行应可见（copyFocused=%v inputFocused=%v）", e.tt.Focused(m.CommonCopy()), e.tt.Focused(m.BotsGroupPlaceholder("攻关小组")))
	}
	if err := e.tt.Focus(m.BotsGroupPlaceholder("攻关小组")); err != nil {
		t.Fatal(err)
	}
	for range 12 {
		e.tt.Advance(16 * time.Millisecond)
		e.tt.Frame()
	}
	if ink := imgInk(cRect); ink != 0 {
		t.Fatalf("键盘失焦后最新一段操作行应隐藏，ink=%d", ink)
	}

	// 3. 旧回复默认不可见，悬停时透明度单调淡入，下方正文 Y 恒定。
	oldMd, _ := e.tt.Find("md:OLD-REPLY")
	var oldCopy ui.Rect
	for _, info := range e.tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == m.CommonCopy() && info.Bounds.Y > oldMd.Y && info.Bounds.Y < latestMd.Y {
			oldCopy = info.Bounds
		}
	}
	if oldCopy.W == 0 {
		t.Fatal("找不到旧回复的复制按钮位置")
	}
	if ink := imgInk(oldCopy); ink != 0 {
		t.Fatalf("旧回复默认应隐藏操作行，ink=%d", ink)
	}
	e.tt.MoveTo(oldMd.Center())
	prev := 0
	for range 10 {
		e.tt.Advance(16 * time.Millisecond)
		e.tt.Frame()
		ink := imgInk(oldCopy)
		if ink < prev {
			t.Fatalf("悬停旧回复透明度应单调上升：%d→%d", prev, ink)
		}
		if cur, _ := e.tt.Find("md:LATEST-REPLY"); cur.Y != latestMd.Y {
			t.Fatalf("悬停淡入期间下方正文不应挪动：%.1f→%.1f", latestMd.Y, cur.Y)
		}
		prev = ink
	}
	if prev == 0 {
		t.Fatal("悬停旧回复后操作行应可见")
	}

	// 4. 减少动效时移出鼠标首帧即隐藏。
	reduced.Set(true)
	e.tt.MoveTo(ui.Point{X: 10, Y: 10})
	e.tt.Frame()
	if ink := imgInk(oldCopy); ink != 0 {
		t.Fatalf("减少动效移出首帧应立即隐藏，ink=%d", ink)
	}

	// 5. 用户纯附件消息：左侧空白区不误触发悬停，悬停附件出现时间和复制，点击复制得到附件名。
	attRect, ok := e.tt.Find("att:/work/截图.png")
	if !ok {
		t.Fatal("找不到纯附件节点")
	}
	var userCopy ui.Rect
	for _, info := range e.tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == m.CommonCopy() && info.Bounds.Y > attRect.Y && info.Bounds.Y < oldMd.Y {
			userCopy = info.Bounds
		}
	}
	if userCopy.W == 0 {
		t.Fatal("纯附件用户消息下方应有复制按钮")
	}
	e.tt.MoveTo(ui.Point{X: attRect.X - 180, Y: attRect.Y + 4})
	e.tt.Frame()
	if ink := imgInk(userCopy); ink != 0 {
		t.Fatalf("纯附件消息左侧空白区不应触发操作行，ink=%d", ink)
	}
	e.tt.MoveTo(attRect.Center())
	e.tt.Frame()
	if ink := imgInk(userCopy); ink == 0 {
		t.Fatal("悬停纯附件消息时应显示操作行")
	}
	e.tt.ClickAt(userCopy.Center())
	e.settle()
	if got := e.tt.Clipboard(); got != "截图.png" {
		t.Fatalf("纯附件消息复制内容应为附件文件名，实际 %q", got)
	}
	e.assertClean()
}

func TestGroupTimelineFixedTurnAndWaitingPile(t *testing.T) {
	const (
		gid  = "g000000000001"
		botA = "b000000000001"
		botB = "b000000000002"
		botC = "b000000000003"
		botD = "b000000000004"
		botE = "b000000000005"
		botF = "b000000000006"
	)
	bots := []botRecord{
		{ID: botA, Name: "小狐", Avatar: "fox", SessionID: "ps-a"},
		{ID: botB, Name: "小猫", Avatar: "cat", SessionID: "ps-b"},
		{ID: botC, Name: "阿明", Avatar: "owl", SessionID: "ps-c"},
		{ID: botD, Name: "阿强", Avatar: "bear", SessionID: "ps-d"},
		{ID: botE, Name: "阿芳", Avatar: "rabbit", SessionID: "ps-e"},
		{ID: botF, Name: "群主", Avatar: "dog", SessionID: "ps-f"},
	}
	bridge, host := newFakeBridge(bots...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "接话测试", botA, botB, botC, botD, botE, botF))
	at := testNow.Add(-5 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{{Seq: 1, Author: authorUser, Text: "轮流说一句", At: at}}
	gf.rounds[gid] = []replyRound{{Seq: 1, Goal: "轮流说一句", At: at, Jobs: []replyJob{
		{ID: 1, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobRunning, StartedAt: at + 100},
		{ID: 2, Round: 1, BotID: botB, SessionID: "gs-b", By: authorUser, State: jobQueued, QueuedAt: at + 200},
		{ID: 3, Round: 1, BotID: botC, SessionID: "gs-c", By: authorUser, State: jobQueued, QueuedAt: at + 300},
		{ID: 4, Round: 1, BotID: botD, SessionID: "gs-d", By: authorUser, State: jobQueued, QueuedAt: at + 400},
		{ID: 5, Round: 1, BotID: botE, SessionID: "gs-e", By: authorUser, State: jobQueued, QueuedAt: at + 450},
		{ID: 6, Round: 1, BotID: botF, SessionID: "gs-f", By: authorUser, State: jobQueued, QueuedAt: at + 500, Merge: true},
	}}}
	bridge.groups = gf
	host.setLive("gs-a", memberLive{Running: true, Text: "第一人正在说话"})
	e, rec := newHostedEnv(t, bridge, host)
	e.tt.Resize(1100, 900)
	e.click("接话测试")
	e.settle()

	m := locales.In("zh-Hans")
	if !e.tt.HasText("小猫、阿明、阿强、阿芳") || !e.tt.HasText(m.BotsWaitingToReply()) || !e.tt.HasText("+1") {
		t.Fatalf("多人排队应折成一行并显示 +1 角标，texts=%q", e.tt.Texts())
	}
	if !e.tt.HasText(m.BotsQueued("群主")) {
		t.Fatalf("合回任务应保留「排队中」，texts=%q", e.tt.Texts())
	}

	// 只留 B、C 排队（2 人），记录 A 和排队行的内容坐标（扣掉滚动量）。
	gf.rounds[gid][0].Jobs = gf.rounds[gid][0].Jobs[:3]
	bridge.emitActivity(gid)
	e.settle()
	scroll := rec.back[len(rec.back)-1].Scroll
	contentY := func(txt string) (ui.Rect, float32) {
		for _, info := range e.tt.AccessAll() {
			if info.Name == txt && info.Bounds.X > 260 {
				return info.Bounds, info.Bounds.Y + scroll.Y()
			}
		}
		r, ok := e.tt.Find(txt)
		if !ok || r.X <= 260 {
			t.Fatalf("时间线里找不到 %q，texts=%q", txt, e.tt.Texts())
		}
		return r, r.Y + scroll.Y()
	}
	_, u1Y0 := contentY("md:轮流说一句")
	_, aY0 := contentY("md:第一人正在说话")
	waitNames0, waitY0 := contentY("小猫、阿明")

	// A 说完写入消息，B 开始说，C 留在下面单独一行等着接话。
	gf.msgs[gid] = append(gf.msgs[gid], groupMessage{Seq: 2, Author: botA, Text: "第一人正在说话", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser, StartedAt: at + 100})
	gf.rounds[gid][0].Jobs = []replyJob{
		{ID: 1, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobDone, StartedAt: at + 100, EndedAt: at + 1000, ReplySeq: 2},
		{ID: 2, Round: 1, BotID: botB, SessionID: "gs-b", By: authorUser, State: jobRunning, StartedAt: at + 1050},
		{ID: 3, Round: 1, BotID: botC, SessionID: "gs-c", By: authorUser, State: jobQueued, QueuedAt: at + 300},
	}
	host.setLive("gs-a", memberLive{})
	host.setLive("gs-b", memberLive{Running: true, Text: "第二人开始接话"})
	bridge.emitActivity(gid)
	e.settle()

	_, u1Y1 := contentY("md:轮流说一句")
	_, aY1 := contentY("md:第一人正在说话")
	bName1, bY1 := contentY("小猫")
	if diff := u1Y1 - u1Y0; diff < -0.5 || diff > 0.5 {
		t.Fatalf("已有用户消息位置发生漂移：%.2f -> %.2f", u1Y0, u1Y1)
	}
	if diff := aY1 - aY0; diff < -0.5 || diff > 0.5 {
		t.Fatalf("第一人消息位置发生漂移：%.2f -> %.2f", aY0, aY1)
	}
	if dx, dy := bName1.X-waitNames0.X, bY1-waitY0; dx < -0.5 || dx > 0.5 || dy < -0.5 || dy > 0.5 {
		t.Fatalf("第二人名字坐标与排队行不一致：wait=(%.2f,%.2f) live=(%.2f,%.2f)", waitNames0.X, waitY0, bName1.X, bY1)
	}
	if !e.tt.HasText(m.BotsJobRunning()) || !e.tt.HasText(m.BotsWaitingToReply()) {
		t.Fatalf("应同时显示 B 回复中 与 C 等着接话，texts=%q", e.tt.Texts())
	}

	// B 说完、C 升为回复中：C 的名字坐标不变（复用同一行节点），状态字换成回复中。
	cName0, cY0 := contentY("阿明")
	gf.msgs[gid] = append(gf.msgs[gid], groupMessage{Seq: 3, Author: botB, Text: "第二人开始接话", At: at + 2000, Round: 1, ReplyTo: 1, By: authorUser, StartedAt: at + 1050})
	gf.rounds[gid][0].Jobs = []replyJob{
		{ID: 1, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobDone, StartedAt: at + 100, EndedAt: at + 1000, ReplySeq: 2},
		{ID: 2, Round: 1, BotID: botB, SessionID: "gs-b", By: authorUser, State: jobDone, StartedAt: at + 1050, EndedAt: at + 2000, ReplySeq: 3},
		{ID: 3, Round: 1, BotID: botC, SessionID: "gs-c", By: authorUser, State: jobRunning, StartedAt: at + 2050},
	}
	host.setLive("gs-b", memberLive{})
	host.setLive("gs-c", memberLive{Running: true, Text: "第三人接话"})
	bridge.emitActivity(gid)
	e.settle()

	cName1, cY1 := contentY("阿明")
	if dx, dy := cName1.X-cName0.X, cY1-cY0; dx < -0.5 || dx > 0.5 || dy < -0.5 || dy > 0.5 {
		t.Fatalf("第三人从排队升为回复中时名字坐标不应变化：wait=(%.2f,%.2f) live=(%.2f,%.2f)", cName0.X, cY0, cName1.X, cY1)
	}
	if e.tt.HasText(m.BotsWaitingToReply()) {
		t.Fatalf("无人排队时不应再显示等着接话，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

// TestGroupTimelineRowIdentityAndArrivalOrders 覆盖三条到达次序（进度先到、消息先到、同时到）、
// 停止/失败无消息收起，以及重启后小数字 job.ID 复用不撞键。
func TestGroupTimelineRowIdentityAndArrivalOrders(t *testing.T) {
	const (
		gid  = "g000000000001"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "身份测试", botA, botB))
	at := testNow.Add(-4 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{{Seq: 1, Author: authorUser, Text: "测试到达次序", At: at}}
	gf.rounds[gid] = []replyRound{{Seq: 1, Goal: "测试到达次序", At: at, Jobs: []replyJob{
		{ID: 1, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobRunning, StartedAt: at + 100},
	}}}
	bridge.groups = gf
	host.setLive("gs-a", memberLive{Running: true, Text: "正在输出的流式正文"})
	e, rec := newHostedEnv(t, bridge, host)
	e.tt.Resize(1100, 900)
	e.click("身份测试")
	e.settle()

	mdKey := "bots-live-" + gid + "-1-md"
	if _, ok := rec.md[mdKey]; !ok {
		t.Fatalf("进行中行应挂载统一 MarkdownSpec：%v", rec.md)
	}
	// 1. 进度先到（state 已 done，但 msgs 尚未到），且 live.Text 已被清空：行必须留着且继续显示最后正文，且内容坐标不变。
	scroll := rec.back[len(rec.back)-1].Scroll
	contentY := func(needle string) float32 {
		r, ok := e.tt.Find(needle)
		if !ok {
			t.Fatalf("找不到 %q，texts=%q", needle, e.tt.Texts())
		}
		return r.Y + scroll.Y()
	}
	nameY0 := contentY("小狐")
	gf.rounds[gid][0].Jobs[0].State = jobDone
	gf.rounds[gid][0].Jobs[0].ReplySeq = 2
	host.setLive("gs-a", memberLive{})
	bridge.emitActivity(gid)
	e.settle()
	if !e.tt.HasText("md:正在输出的流式正文") {
		t.Fatalf("进度先到、消息未到时行不应消失或丢失最后流式正文，texts=%q", e.tt.Texts())
	}
	if _, dup := rec.md["bots-msg-"+gid+"-2-md"]; dup {
		t.Fatalf("消息未到前不应创建第二条 Markdown 节点：%v", rec.md)
	}
	if d := contentY("小狐") - nameY0; d < -1 || d > 1 {
		t.Fatalf("进度先到时小狐头部位置发生漂移：%.2f", d)
	}

	// 2. 正式消息随后到达（相同 author + startedAt）：原地复用同一 MarkdownSpec key，不建第二行。
	gf.msgs[gid] = append(gf.msgs[gid], groupMessage{
		Seq: 2, Author: botA, Text: "正式落定正文", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser, StartedAt: at + 100,
	})
	bridge.emitActivity(gid)
	e.settle()
	if !e.tt.HasText("md:正式落定正文") {
		t.Fatalf("正式消息到达后应原地换成正式正文，texts=%q", e.tt.Texts())
	}
	if _, dup := rec.md["bots-msg-"+gid+"-2-md"]; dup {
		t.Fatalf("原地切换正式消息时不应重建或新增 Markdown 节点：%v", rec.md)
	}
	if d := contentY("小狐") - nameY0; d < -1 || d > 1 {
		t.Fatalf("正式消息接管后小狐头部位置发生漂移：%.2f", d)
	}

	// 3. 消息先到、进度未到：msgs 先出现 (botB, at+2000)，稍后 rounds 再补上同 (botB, at+2000) 任务，绝不出两行且位置不漂移。
	gf.msgs[gid] = append(gf.msgs[gid], groupMessage{
		Seq: 3, Author: botB, Text: "小猫先到的消息", At: at + 3000, Round: 1, ReplyTo: 1, By: authorUser, StartedAt: at + 2000,
	})
	bridge.emitActivity(gid)
	e.settle()
	catY0 := contentY("小猫")
	gf.rounds[gid][0].Jobs = append(gf.rounds[gid][0].Jobs, replyJob{
		ID: 2, Round: 1, BotID: botB, SessionID: "gs-b", By: authorUser, State: jobRunning, StartedAt: at + 2000,
	})
	bridge.emitActivity(gid)
	e.settle()
	count := 0
	for _, txt := range e.tt.Texts() {
		if txt == "md:小猫先到的消息" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("消息先到、进度后到时应只有一行，实际 %d 行，texts=%q", count, e.tt.Texts())
	}
	if d := contentY("小猫") - catY0; d < -1 || d > 1 {
		t.Fatalf("消息先到后进度补齐时小猫头部位置发生漂移：%.2f", d)
	}

	// 3b. 消息与进度同时到达：同样只有一行且位置稳定。
	gf.msgs[gid] = append(gf.msgs[gid], groupMessage{
		Seq: 4, Author: botA, Text: "同时到达的消息", At: at + 3600, Round: 1, ReplyTo: 1, By: authorUser, StartedAt: at + 3200,
	})
	gf.rounds[gid][0].Jobs = append(gf.rounds[gid][0].Jobs, replyJob{
		ID: 4, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobDone, StartedAt: at + 3200, ReplySeq: 4,
	})
	bridge.emitActivity(gid)
	e.settle()
	bothCount := 0
	for _, txt := range e.tt.Texts() {
		if txt == "md:同时到达的消息" {
			bothCount++
		}
	}
	if bothCount != 1 {
		t.Fatalf("消息与进度同时到达时应只有一行，实际 %d 行", bothCount)
	}

	// 4. 停止且确实没有消息的任务必须收掉，不留悬着的行。
	gf.rounds[gid][0].Jobs = append(gf.rounds[gid][0].Jobs, replyJob{
		ID: 3, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobRunning, StartedAt: at + 4000,
	})
	host.setLive("gs-a", memberLive{Running: true, Text: "半途停掉"})
	bridge.emitActivity(gid)
	e.settle()
	if !e.tt.HasText("md:半途停掉") {
		t.Fatalf("运行中任务应可见，texts=%q", e.tt.Texts())
	}
	gf.rounds[gid][0].Jobs[len(gf.rounds[gid][0].Jobs)-1].State = jobStopped
	host.setLive("gs-a", memberLive{})
	bridge.emitActivity(gid)
	e.settle()
	if e.tt.HasText("md:半途停掉") {
		t.Fatalf("停止且无正式消息的回复应收掉，texts=%q", e.tt.Texts())
	}

	// 5. 重启后同 round 同 job.ID=1 但 startedAt 不同时，必须分配新身份，不与旧消息撞键。
	gf.rounds[gid] = append(gf.rounds[gid], replyRound{Seq: 1, Goal: "重启复用ID", At: at + 5000, Jobs: []replyJob{
		{ID: 1, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobRunning, StartedAt: at + 5100},
	}})
	host.setLive("gs-a", memberLive{Running: true, Text: "新轮次复用同ID"})
	bridge.emitActivity(gid)
	e.settle()
	if !e.tt.HasText("md:正式落定正文") || !e.tt.HasText("md:新轮次复用同ID") {
		t.Fatalf("任务 ID 重用时旧消息和新回复必须各自独立存在，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

// TestGroupTimelineJobDoneWithoutReplySeqClears 验证后端写消息失败（完成且 ReplySeq 为 0）时该行立即收掉，不挡住后一位开口。
func TestGroupTimelineJobDoneWithoutReplySeqClears(t *testing.T) {
	const (
		gid  = "g000000000001"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "无序号收尾测试", botA, botB))
	at := testNow.Add(-2 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{{Seq: 1, Author: authorUser, Text: "测试无序号收尾", At: at}}
	gf.rounds[gid] = []replyRound{{Seq: 1, Goal: "测试无序号收尾", At: at, Jobs: []replyJob{
		{ID: 1, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobRunning, StartedAt: at + 100},
		{ID: 2, Round: 1, BotID: botB, SessionID: "gs-b", By: authorUser, State: jobQueued},
	}}}
	bridge.groups = gf
	host.setLive("gs-a", memberLive{Running: true, Text: "未写盘的半截内容"})
	e, _ := newHostedEnv(t, bridge, host)
	m := locales.In("zh-Hans")
	e.tt.Resize(1100, 900)
	e.click("无序号收尾测试")
	e.settle()
	if !e.tt.HasText("md:未写盘的半截内容") || !e.tt.HasText(m.BotsWaitingToReply()) {
		t.Fatalf("初始应看到小狐回复中与小猫等着接话，texts=%q", e.tt.Texts())
	}

	// 小狐完成但 ReplySeq=0（后端写消息失败），小猫切为运行中。
	gf.rounds[gid][0].Jobs = []replyJob{
		{ID: 1, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobDone, StartedAt: at + 100, EndedAt: at + 800, ReplySeq: 0},
		{ID: 2, Round: 1, BotID: botB, SessionID: "gs-b", By: authorUser, State: jobRunning, StartedAt: at + 900},
	}
	host.setLive("gs-a", memberLive{})
	host.setLive("gs-b", memberLive{Running: true, Text: "小猫正常接话"})
	bridge.emitActivity(gid)
	e.settle()
	if e.tt.HasText("md:未写盘的半截内容") {
		t.Fatalf("完成且 ReplySeq 为 0 的行应直接收掉，texts=%q", e.tt.Texts())
	}
	if !e.tt.HasText("md:小猫正常接话") {
		t.Fatalf("前一位收掉后小猫应正常开口显示正文，texts=%q", e.tt.Texts())
	}
	if e.tt.HasText(m.BotsWaitingToReply()) {
		t.Fatalf("小猫应已不再显示等着接话，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

// TestGroupTimelineRetryShowsStatusUntilText 验证续条重试轮到自己且尚未出字时，任一帧都能看到「回复中/当前动作」或正文（断言 i2）。
func TestGroupTimelineRetryShowsStatusUntilText(t *testing.T) {
	const (
		gid  = "g000000000001"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "重试续条测试", botA, botB))
	at := testNow.Add(-2 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "提问", At: at},
		{Seq: 2, Author: botA, Text: "第一次失败", Status: jobFailed, At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser, StartedAt: at + 100},
	}
	gf.rounds[gid] = []replyRound{
		{Seq: 1, Goal: "提问", At: at, Jobs: []replyJob{
			{ID: 1, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobFailed, StartedAt: at + 100, EndedAt: at + 900, ReplySeq: 2},
			{ID: 2, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobRunning, StartedAt: at + 1100},
		}},
	}
	bridge.groups = gf
	host.setLive("gs-a", memberLive{Running: true, Text: ""})
	e, _ := newHostedEnv(t, bridge, host)
	m := locales.In("zh-Hans")
	e.tt.Resize(1100, 900)
	e.click("重试续条测试")
	e.settle()

	// 续条尚无正文时必须显示「回复中」或当前动作；不能两样都没有。
	if !e.tt.HasText(m.BotsJobRunning()) {
		t.Fatalf("断言 i2 失败：续条重试尚未出字时应显示「%s」，texts=%q", m.BotsJobRunning(), e.tt.Texts())
	}
	host.setLive("gs-a", memberLive{Running: true, Text: "重试后的新正文"})
	bridge.emitActivity(gid)
	e.settle()
	if !e.tt.HasText("md:重试后的新正文") {
		t.Fatalf("重试出字后应显示正文，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

// TestGroupTimelineAnchorRefillUnlocksFrozenAndReturn 验证内容填满后上滚再滚回底端以及滑行途中上滚后点「回到底部」，
// 均能解除 frozen、恢复跟随贴底且不误亮未读提示。
func TestGroupTimelineAnchorRefillUnlocksFrozenAndReturn(t *testing.T) {
	const (
		gid  = "g000000000001"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "锚定恢复测试", botA, botB))
	at := testNow.Add(-10 * time.Minute).UnixMilli()
	seq := int64(1)
	for range 14 {
		gf.msgs[gid] = append(gf.msgs[gid], groupMessage{
			Seq: seq, Author: botA, Text: "历史消息 " + strings.Repeat("填充正文。", 6), At: at + seq*1000,
		})
		seq++
	}
	bridge.groups = gf
	e, rec := newHostedEnv(t, bridge, host)
	e.tt.Resize(1100, 720)
	e.click("锚定恢复测试")
	e.settle()
	if len(rec.back) == 0 {
		t.Fatal("没有挂回到底部按钮")
	}
	back := rec.back[len(rec.back)-1]
	st := back.Scroll
	atBottom := func() bool { return st.MaxY()-st.Y() <= 2 }
	add := func(author, text string) {
		gf.msgs[gid] = append(gf.msgs[gid], groupMessage{Seq: seq, Author: author, Text: text, At: at + seq*1000})
		seq++
		bridge.emitActivity(gid)
	}

	// 场景 A：发新消息触发锚定 -> 足够多长回复填满 minHeight -> 上滚离开 -> 再滚回底端 -> 须解除 frozen、恢复跟随且不亮未读。
	add(authorUser, "第一条锚定问题")
	for range 20 {
		e.tt.Frame()
	}
	for range 16 {
		add(botB, "填满留白的长回复 "+strings.Repeat("内容。", 10))
	}
	e.settle()
	e.tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -240)
	e.settle()
	if st.Y() >= st.MaxY()-50 {
		t.Fatalf("场景 A 前提未成立：上滚后应离开底部，y=%.2f max=%.2f", st.Y(), st.MaxY())
	}
	st.ScrollTo(0, st.MaxY())
	e.settle()
	add(botB, "滚回底端后的新回复")
	e.settle()
	if back.Unread() || !atBottom() {
		t.Fatalf("场景 A 失败：填满后上滚再滚回底端应恢复跟随并清未读，unread=%v y=%.2f max=%.2f",
			back.Unread(), st.Y(), st.MaxY())
	}

	// 场景 B：发新消息触发 220ms 滑行 -> 第 2 帧上滚打断 -> 点「回到底部」-> 须解除 frozen、恢复跟随且不亮未读。
	add(authorUser, "第二条锚定问题")
	e.tt.Frame()
	e.tt.Frame()
	e.tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -140)
	e.settle()
	back.OnReturn()
	st.ScrollTo(0, st.MaxY())
	e.settle()
	add(botB, "点回到底部后的新回复")
	e.settle()
	if back.Unread() || !atBottom() {
		t.Fatalf("场景 B 失败：滑行打断后点回到底部应恢复跟随并清未读，unread=%v y=%.2f max=%.2f",
			back.Unread(), st.Y(), st.MaxY())
	}
	e.assertClean()
}

// TestGroupAnchorRefillClearsSeqAndUnlocksFrozen 直接验证填满活跃回合 minHeight 后再上滚不会锁死 frozen。
func TestGroupAnchorRefillClearsSeqAndUnlocksFrozen(t *testing.T) {
	ws := &botsWorkspace{convs: map[string]*groupConv{}}
	c := ws.conv("g1")
	scroll := ui.NewScrollState()
	var listEl *ui.ListElement[uint64, uint64]
	follow := ui.NewSignal(true)
	anc := c.ensureAnchor()
	rows := []uint64{1, 2 | timelineRowAnchorBit}

	tt := ui.NewTester(func() {
		listEl = ui.List(rows, func(id uint64) uint64 { return id }, func(id uint64, _ ui.ListRow) {
			if id&timelineRowAnchorBit != 0 {
				ui.Box().Style(s.Width(400), s.Height(1000))
				return
			}
			ui.Box().Style(s.Width(400), s.Height(400))
		})
		listEl.TrackScroll(scroll).Style(s.Width(400), s.Height(500))
		anc.bind(ui.Current(), listEl, scroll, follow, nil)
	}, 400, 500)
	defer tt.Close()
	tt.Frame()

	// 模拟触发锚定且活跃回合实际内容已填满目标空间（turnContentH=1000 >= targetSpace）。
	anc.setSeq(5)
	anc.bindTurnMetrics(2)
	anc.setTurnRowH(2, 1000)
	anc.setTurnContentH(2, 1000)
	anc.minHeight.Set(layout.ComputeTurnAnchorTargetSpace(500, composerGap))
	anc.syncGlide(testNow)
	// 随后用户上滚再滚回底端：frozen 必须解除，不得卡死 follow。
	anc.onUserScroll(-120)
	anc.syncGlide(testNow.Add(50 * time.Millisecond))
	if anc.frozen || anc.seq != 0 {
		t.Fatalf("填满后上滚再同步不应锁死 frozen：seq=%d frozen=%v minH=%.2f", anc.seq, anc.frozen, anc.minHeight.Peek())
	}
	// 再模拟 frozen=true 且 minHeight=0 的存量状态：syncGlide 必须解除 frozen。
	anc.setSeq(6)
	anc.frozen = true
	anc.minHeight.Set(0)
	anc.syncGlide(testNow.Add(100 * time.Millisecond))
	if anc.frozen || anc.seq != 0 {
		t.Fatalf("frozen 且 minHeight=0 时 syncGlide 应解除 frozen：seq=%d frozen=%v", anc.seq, anc.frozen)
	}
}

// TestGroupAnchorSecondSendDuringGlideKeepsAnchorAndRevealsFirst 验证 220ms 滑行途中（rounds 尚未拉回时）
// 连发第 2 条不会换锚重滑，且立即取消第 1 条气泡的隐身等待（防止下方第 2 条先亮、上方第 1 条后弹）。
func TestGroupAnchorSecondSendDuringGlideKeepsAnchorAndRevealsFirst(t *testing.T) {
	ws := &botsWorkspace{convs: map[string]*groupConv{}}
	c := ws.conv("g1")
	c.msgs = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "历史问题"},
		{Seq: 2, Author: "b1", Text: "历史回复"},
		{Seq: 3, Author: authorUser, Text: "第一条"},
	}
	anc := c.ensureAnchor()
	anc.setSeq(3)
	anc.lastTriggeredSeq = 3
	anc.gliding = true
	anc.skipDelay = false
	anc.glideEndAt = testNow.Add(200 * time.Millisecond)

	c.msgs = append(c.msgs, groupMessage{Seq: 4, Author: authorUser, Text: "滑行途中第二条"})
	ws.notifyNewUserMsgs(c, []groupMessage{c.msgs[len(c.msgs)-1]})

	if anc.seq != 3 {
		t.Fatalf("滑行期连发第 2 条不应换锚重滑：want seq=3 got seq=%d", anc.seq)
	}
	if !anc.isLiveInsert(4) {
		t.Fatal("滑行期连发第 2 条应走 markLiveInsert(4)")
	}
	if anc.waitingForGlide(testNow, testNow) {
		t.Fatal("滑行期连发第 2 条后，第 1 条气泡不应继续处于 alpha=0 等待态（避免显隐倒挂）")
	}
}

// TestGroupAnchorRetargetsViewportMinHeight 验证虚拟列表下活跃回合 minHeight 仅取决于列表视口目标净高，
// 与上方历史行高度解耦，并在视口尺寸变化时实时重算。
func TestGroupAnchorRetargetsViewportMinHeight(t *testing.T) {
	ws := &botsWorkspace{convs: map[string]*groupConv{}}
	c := ws.conv("g-retarget")
	scroll := ui.NewScrollState()
	follow := ui.NewSignal(true)
	listH := ui.NewSignal(float32(610))
	var listEl *ui.ListElement[uint64, uint64]
	anc := c.ensureAnchor()
	rows := []uint64{1, 2 | timelineRowAnchorBit}

	tt := ui.NewTester(func() {
		listEl = ui.List(rows, func(id uint64) uint64 { return id }, func(id uint64, _ ui.ListRow) {
			if id&timelineRowAnchorBit != 0 {
				ui.Box().Style(s.Width(400), s.Height(42))
				return
			}
			ui.Box().Style(s.Width(400), s.Height(700))
		})
		listEl.TrackScroll(scroll).Style(s.Width(400), s.Height(func() s.Length { return s.Px(listH.Get()) }))
		anc.bind(ui.Current(), listEl, scroll, follow, nil)
	}, 400, 800)
	defer tt.Close()
	tt.Frame()

	anc.setSeq(5)
	anc.bindTurnMetrics(2)
	anc.setTurnContentH(2, 42)
	anc.minHeight.Set(200)
	anc.syncGlide(testNow)

	wantMin := layout.ComputeTurnAnchorTargetSpace(610, composerGap)
	if math.Abs(float64(anc.minHeight.Peek()-wantMin)) > 0.5 {
		t.Fatalf("minHeight 应仅按 610px 视口重算为 %.2f（与上方 700px 历史行无关）：got %.2f", wantMin, anc.minHeight.Peek())
	}

	listH.Set(740)
	tt.Frame()
	anc.syncGlide(testNow.Add(32 * time.Millisecond))
	wantResized := layout.ComputeTurnAnchorTargetSpace(740, composerGap)
	if math.Abs(float64(anc.minHeight.Peek()-wantResized)) > 0.5 {
		t.Fatalf("视口增高到 740px 后 minHeight 应同步重算为 %.2f：got %.2f", wantResized, anc.minHeight.Peek())
	}
}
