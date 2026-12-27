// group_timeline_virtual_test.go 验证群聊时间线基于稳定 []uint64 段 ID 的真虚拟 ui.List 渲染、
// 滚出视口再滚回不重播入场动画、活跃回合最小高度聚合与跟底滚动表现。
package bots

import (
	"fmt"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

// mountVirtualTimelineEnv 挂载群聊时间线并统计当前实时在树中的 Markdown 行数量（用于验证真虚拟窗口裁剪）。
func mountVirtualTimelineEnv(t *testing.T, bridge *fakeBridge, host *fakeHost, reduced *ui.Signal[bool]) (*botsEnv, *hostedRender, map[string]bool) {
	t.Helper()
	prevNow := nowFunc
	nowFunc = func() time.Time { return testNow }
	t.Cleanup(func() { nowFunc = prevNow })

	rec := &hostedRender{md: map[string]pluginsurface.MarkdownSpec{}, tools: map[string]turnToolsCall{}, att: map[string][]string{}}
	mounted := map[string]bool{}
	e := &botsEnv{t: t, bridge: bridge, host: host, shown: ui.NewSignal(true), dark: ui.NewSignal(false)}
	cache := pluginsurface.NewMemoryViewCache()
	sideView := e.view("bots-sidebar", "ext:plume.bots:bots-sidebar", cache)
	pageView := e.view("bots", "ext:plume.bots:bots", cache)
	native := host.native()
	native.Markdown = func(spec pluginsurface.MarkdownSpec) {
		rec.md[spec.Key] = spec
		mounted[spec.Key] = true
		ui.OnCleanup(func() { delete(mounted, spec.Key) })
		text := func() string { return "md:" + spec.Text }
		if spec.Stream != nil {
			text = func() string { return "md:" + spec.Stream() }
		}
		ui.Text(text).Key(spec.Key).Style(s.Height(28))
	}
	native.BackToBottom = func(spec pluginsurface.BackToBottomSpec) { rec.back = append(rec.back, spec) }
	native.TurnTools = func(key, sessionID string, from, to int64) { rec.tools[key] = turnToolsCall{sessionID, from, to} }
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
	}, 1100, 680)
	e.tt.SetLocale("zh-Hans")
	t.Cleanup(e.tt.Close)
	e.settle()
	return e, rec, mounted
}

func seedAlternatingLongGroup(gid string, rounds int) (*fakeBridge, *fakeHost, int64) {
	const (
		botA = "b000000000001"
		botB = "b000000000002"
	)
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "长历史虚拟列表群", botA, botB))
	at := testNow.Add(-2 * time.Hour).UnixMilli()
	var seq int64
	for i := 1; i <= rounds; i++ {
		seq++
		gf.msgs[gid] = append(gf.msgs[gid], groupMessage{
			Seq: seq, Author: authorUser, Text: fmt.Sprintf("用户问题-%03d", i), At: at + seq*1000,
		})
		seq++
		botID := botA
		if i%2 == 0 {
			botID = botB
		}
		gf.msgs[gid] = append(gf.msgs[gid], groupMessage{
			Seq: seq, Author: botID, Text: fmt.Sprintf("拍档回复-%03d", i), At: at + seq*1000, Round: seq - 1, ReplyTo: seq - 1, By: authorUser,
		})
	}
	bridge.groups = gf
	return bridge, host, seq
}

// TestGroupTimelineVirtualizesLongHistory 验证长群聊历史仅挂载可见区窗口行（而非全量挂载），
// 且上滚与回底时虚拟窗口按需挂载并回收离屏行，无关域刷新不重置滚动位置。
func TestGroupTimelineVirtualizesLongHistory(t *testing.T) {
	const gid = "g000000000020"
	bridge, host, lastSeq := seedAlternatingLongGroup(gid, 60) // 120 个独立消息段
	e, rec, mounted := mountVirtualTimelineEnv(t, bridge, host, ui.NewSignal(true))
	e.click("长历史虚拟列表群")
	e.settle()

	if len(rec.back) == 0 {
		t.Fatal("长群聊应挂出回到底部浮钮")
	}
	st := rec.back[len(rec.back)-1].Scroll
	if st.MaxY() <= 0 || st.Y() < st.MaxY()-1 {
		t.Fatalf("打开长群聊时应默认贴底：y=%.1f maxY=%.1f", st.Y(), st.MaxY())
	}

	firstKey := fmt.Sprintf("bots-msg-%s-1-md", gid)
	lastKey := fmt.Sprintf("bots-msg-%s-%d-md", gid, lastSeq)
	if !mounted[lastKey] {
		t.Fatalf("停在底端时最后一条消息应已挂载，mounted=%d", len(mounted))
	}
	if mounted[firstKey] {
		t.Fatalf("停在底端时首条历史消息不应挂载（未发生虚拟化），mounted=%d", len(mounted))
	}
	if len(mounted) >= 40 {
		t.Fatalf("120 段历史在 680px 视口下仅应挂载可见窗口行（远小于 40），实际挂载 %d 行", len(mounted))
	}

	// 滚到顶部：首条挂载，末条回收，仍保持窗口级挂载规模。
	st.ScrollTo(0, 0)
	e.settle()
	if !mounted[firstKey] {
		t.Fatalf("滚到顶部后首条历史消息应已挂载，mounted=%d", len(mounted))
	}
	if mounted[lastKey] {
		t.Fatalf("滚到顶部后末条消息应已被虚拟列表回收，mounted=%d", len(mounted))
	}
	if len(mounted) >= 40 {
		t.Fatalf("滚到顶部后仍应仅挂载可见窗口行，实际挂载 %d 行", len(mounted))
	}

	// 滚到中间后触发无关域刷新（c.bump 但段 ID 未变）：listIDs memo 应保持稳定且滚动位不漂移。
	midY := st.MaxY() / 2
	st.ScrollTo(0, midY)
	e.settle()
	yBefore := st.Y()
	c := e.workspace().conv(gid)
	c.bump()
	e.settle()
	if math.Abs(float64(st.Y()-yBefore)) > 0.5 {
		t.Fatalf("无关 rev 刷新不应清空行高缓存或引起滚动漂移：before=%.2f after=%.2f", yBefore, st.Y())
	}
	e.assertClean()
}

// TestGroupTimelineScrollOutAndBackDoesNotReplayEntrance 验证新发消息经 arrivedSeq 记录后，
// 即使活跃回合仍在运行（anc.seq 仍等于该消息序号）时滚出虚拟视口卸载再滚回重新挂载，也绝不重播入场弹出动画；
// 同时验证并发插话滚回不重播 RevealEntrance、活跃回合保留最小高度以及流式结束后自动解包保持跟底。
func TestGroupTimelineScrollOutAndBackDoesNotReplayEntrance(t *testing.T) {
	const (
		gid  = "g000000000021"
		botA = "b000000000001"
	)
	bridge, host, lastSeq := seedAlternatingLongGroup(gid, 50) // 100 个独立历史段
	reduced := ui.NewSignal(false)
	e, rec, mounted := mountVirtualTimelineEnv(t, bridge, host, reduced)
	e.click("长历史虚拟列表群")
	e.settle()

	c := e.workspace().conv(gid)
	anc := c.ensureAnchor()
	st := rec.back[len(rec.back)-1].Scroll

	// 1. 发送一条新用户消息并开启本轮成员回复：触发活跃回合最小高度聚合与 220ms 滑行，同时历史段仍保持虚拟化。
	newSeq := lastSeq + 1
	turnAt := testNow.UnixMilli()
	bridge.groups.msgs[gid] = append(bridge.groups.msgs[gid], groupMessage{
		Seq: newSeq, Author: authorUser, Text: "新发送的锚定消息", At: turnAt,
	})
	bridge.groups.rounds[gid] = append(bridge.groups.rounds[gid], replyRound{
		Seq: newSeq, Goal: "新发送的锚定消息", At: turnAt,
		Jobs: []replyJob{{
			ID: 99, Round: newSeq, BotID: botA, SessionID: "gs-live-anchor",
			By: authorUser, State: jobRunning, StartedAt: turnAt + 50,
		}},
	})
	bridge.groups.active[gid] = true
	host.setLive("gs-live-anchor", memberLive{Running: true, Text: "正在流式回复中"})
	bridge.emitActivity(gid)
	e.tt.Frame()
	wantMin := layout.ComputeTurnAnchorTargetSpace(anc.viewH(), composerGap)
	if math.Abs(float64(anc.minHeight.Peek()-wantMin)) > 0.5 {
		t.Fatalf("新发消息应为活跃回合保留最小高度 %.2f，实际 %.2f", wantMin, anc.minHeight.Peek())
	}
	firstKey := fmt.Sprintf("bots-msg-%s-1-md", gid)
	if mounted[firstKey] {
		t.Fatalf("活跃回合锚定期间，顶部历史段仍应保持虚拟化未挂载（mounted=%d）", len(mounted))
	}

	// 推进超过 220ms 滑行 + 450ms 微弹，确认入场动画已完成并记录 arrivedSeq。
	for range 45 {
		e.tt.Advance(16 * time.Millisecond)
		e.tt.Frame()
	}
	if anc.seq != newSeq || anc.arrivedSeq < newSeq {
		t.Fatalf("活跃回合入场完成后应保持 seq=%d 且 arrivedSeq>=%d，实际 seq=%d arrivedSeq=%d",
			newSeq, newSeq, anc.seq, anc.arrivedSeq)
	}
	if st.MaxY()-st.Y() > 2 {
		t.Fatalf("滑行结束后应停在底端跟底状态：y=%.2f maxY=%.2f", st.Y(), st.MaxY())
	}

	// 2. 在成员仍流式回复期间发送并发插话（liveInsert），首次挂载消费一次 RevealEntrance。
	liveSeq := newSeq + 1
	bridge.groups.msgs[gid] = append(bridge.groups.msgs[gid], groupMessage{
		Seq: liveSeq, Author: authorUser, Text: "回复途中的并发插话", At: turnAt + 1000,
	})
	bridge.emitActivity(gid)
	for range 20 {
		e.tt.Advance(16 * time.Millisecond)
		e.tt.Frame()
	}
	if !anc.isLiveInsert(liveSeq) || anc.consumeLiveInsertReveal(liveSeq) {
		t.Fatal("并发插话首次挂载后应已被标记并消费 RevealEntrance，不得重复触发")
	}

	// 3. 在活跃回合仍在线时滚到顶部：因为 live=true，anc.seq 仍保持 newSeq，同时底部锚定行被虚拟列表卸载。
	newKey := fmt.Sprintf("bots-msg-%s-%d-md", gid, newSeq)
	liveKey := fmt.Sprintf("bots-msg-%s-%d-md", gid, liveSeq)
	e.tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -240)
	e.settle()
	st.ScrollTo(0, 0)
	e.settle()
	if anc.seq != newSeq {
		t.Fatalf("流式回复未结束前上滚不应拆除活跃回合身份：want seq=%d got %d", newSeq, anc.seq)
	}
	if mounted[newKey] || mounted[liveKey] {
		t.Fatalf("滚到顶部后底部活跃回合消息应已滚出虚拟视口被卸载：new=%v live=%v", mounted[newKey], mounted[liveKey])
	}

	// 4. 滚回底端重新挂载（此时 anc.seq 仍等于 newSeq）：靠 arrivedSeq 与 liveInsertShown 防重播，首帧立即可见且零微弹位移。
	st.ScrollTo(0, math.MaxFloat32)
	e.tt.Frame()
	if !mounted[newKey] || !mounted[liveKey] {
		t.Fatalf("滚回底端后活跃回合消息应重新挂载：new=%v live=%v", mounted[newKey], mounted[liveKey])
	}
	r0, ok := e.tt.Find("md:新发送的锚定消息")
	if !ok {
		t.Fatalf("滚回底端首帧应立即显示新发消息，texts=%q", e.tt.Texts())
	}
	liveR0, ok := e.tt.Find("md:回复途中的并发插话")
	if !ok {
		t.Fatalf("滚回底端首帧应立即显示并发插话，texts=%q", e.tt.Texts())
	}
	// 连续推进 10 帧验证没有任何微弹或 RevealEntrance 高度重播。
	for i := 1; i <= 10; i++ {
		e.tt.Advance(16 * time.Millisecond)
		e.tt.Frame()
		ri, ok := e.tt.Find("md:新发送的锚定消息")
		if !ok {
			t.Fatalf("滚回后第 %d 帧消息丢失", i)
		}
		if math.Abs(float64(ri.Y-r0.Y)) > 0.5 || math.Abs(float64(ri.X-r0.X)) > 0.5 {
			t.Fatalf("滚回后第 %d 帧不应重播入场位移动画：frame0=(%.2f,%.2f) frame%d=(%.2f,%.2f)",
				i, r0.X, r0.Y, i, ri.X, ri.Y)
		}
		lri, ok := e.tt.Find("md:回复途中的并发插话")
		if !ok || math.Abs(float64(lri.Y-liveR0.Y)) > 0.5 {
			t.Fatalf("滚回后第 %d 帧并发插话不应重播高度展开动画：frame0=%.2f frame%d=%.2f", i, liveR0.Y, i, lri.Y)
		}
	}

	// 5. 流式回复收尾后，活跃回合因已冻结清零最小高应自动解包为普通虚拟行，且回底后后续新消息继续跟底。
	replySeq := liveSeq + 1
	bridge.groups.msgs[gid] = append(bridge.groups.msgs[gid], groupMessage{
		Seq: replySeq, Author: botA, Text: "流式回复已完成", At: turnAt + 2000,
		Round: newSeq, ReplyTo: newSeq, By: authorUser, StartedAt: turnAt + 50,
	})
	bridge.groups.rounds[gid][len(bridge.groups.rounds[gid])-1].Jobs[0].State = jobDone
	bridge.groups.rounds[gid][len(bridge.groups.rounds[gid])-1].Jobs[0].ReplySeq = replySeq
	bridge.groups.active[gid] = false
	host.setLive("gs-live-anchor", memberLive{})
	bridge.emitActivity(gid)
	e.settle()
	if anc.seq != 0 {
		t.Fatalf("流式收尾且最小高已清零后应自动解包活跃回合：got seq=%d minH=%.2f", anc.seq, anc.minHeight.Peek())
	}
	back := rec.back[len(rec.back)-1]
	back.OnReturn()
	st.ScrollTo(0, math.MaxFloat32)
	e.settle()
	followSeq := replySeq + 1
	bridge.groups.msgs[gid] = append(bridge.groups.msgs[gid], groupMessage{
		Seq: followSeq, Author: botA, Text: "解包后的跟底新消息", At: turnAt + 3000,
		Round: newSeq, ReplyTo: newSeq, By: authorUser,
	})
	bridge.emitActivity(gid)
	e.settle()
	if st.MaxY()-st.Y() > 2 || back.Unread() {
		t.Fatalf("解包后应保持跟底滚动且无未读红点：y=%.2f maxY=%.2f unread=%v", st.Y(), st.MaxY(), back.Unread())
	}
	e.assertClean()
}

// TestGroupTimelineUnmountedLiveReplyReleasesQueue 验证长群聊中用户上翻离开底部导致正在放字的流式段被虚拟列表卸载时，
// 异步放行 settled/heightSettled，确保前一位落库后不永久占住 activeSpeakerID 阻塞后续排队成员。
func TestGroupTimelineUnmountedLiveReplyReleasesQueue(t *testing.T) {
	const (
		gid  = "g000000000022"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	bridge, host, lastSeq := seedAlternatingLongGroup(gid, 50)
	e, rec, _ := mountVirtualTimelineEnv(t, bridge, host, ui.NewSignal(false))
	e.click("长历史虚拟列表群")
	e.settle()

	c := e.workspace().conv(gid)
	st := rec.back[len(rec.back)-1].Scroll
	if got := GroupTimelineScroll(gid); got != st {
		t.Fatalf("GroupTimelineScroll 应返回当前挂载的滚动状态：got=%p want=%p", got, st)
	}

	turnSeq := lastSeq + 1
	turnAt := testNow.UnixMilli()
	bridge.groups.msgs[gid] = append(bridge.groups.msgs[gid], groupMessage{
		Seq: turnSeq, Author: authorUser, Text: "上翻卸载放行测试", At: turnAt,
	})
	bridge.groups.rounds[gid] = append(bridge.groups.rounds[gid], replyRound{
		Seq: turnSeq, Goal: "上翻卸载放行测试", At: turnAt,
		Jobs: []replyJob{
			{ID: 201, Round: turnSeq, BotID: botA, SessionID: "gs-unmount-a", By: authorUser, State: jobRunning, StartedAt: turnAt + 50},
			{ID: 202, Round: turnSeq, BotID: botB, SessionID: "gs-unmount-b", By: botA, State: jobQueued, StartedAt: turnAt + 60},
		},
	})
	bridge.groups.active[gid] = true
	host.setLive("gs-unmount-a", memberLive{Running: true, Text: "小狐正在输出中"})
	bridge.emitActivity(gid)
	e.settle()

	segA := c.ensureRows().lookupJob(bridge.groups.rounds[gid][0].Jobs[0])
	if segA == nil || segA.settled == nil {
		t.Fatal("前置失败：未找到流式段 A 的行记录")
	}
	// 模拟真实宿主 Markdown 仍在放字积压（settled=false）。
	segA.settled.Set(false)
	e.tt.Frame()

	// 用户滚到最顶部（离开底部），虚拟列表卸载底部的流式段 A，OnCleanup 应异步放行 settled/heightSettled。
	e.tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -240)
	e.settle()
	st.ScrollTo(0, 0)
	e.settle()
	if !segA.settled.Peek() || (segA.heightSettled != nil && !segA.heightSettled.Peek()) {
		t.Fatalf("上翻卸载后应放行流式段 A 的 settled/heightSettled：settled=%v heightSettled=%v",
			segA.settled.Peek(), segA.heightSettled != nil && segA.heightSettled.Peek())
	}

	// 段 A 后台完成落库且段 B 开跑，段 A 不得继续占住 activeSpeakerID。
	replyASeq := turnSeq + 1
	bridge.groups.msgs[gid] = append(bridge.groups.msgs[gid], groupMessage{
		Seq: replyASeq, Author: botA, Text: "小狐已完成回复", At: turnAt + 1000,
		Round: turnSeq, ReplyTo: turnSeq, By: authorUser, StartedAt: turnAt + 50,
	})
	bridge.groups.rounds[gid][0].Jobs[0].State = jobDone
	bridge.groups.rounds[gid][0].Jobs[0].ReplySeq = replyASeq
	bridge.groups.rounds[gid][0].Jobs[1].State = jobRunning
	host.setLive("gs-unmount-a", memberLive{})
	host.setLive("gs-unmount-b", memberLive{Running: true, Text: "小猫开始接力"})
	bridge.emitActivity(gid)
	e.settle()

	if active := c.activeSpeakerID(e.workspace().deps); active == segA.id {
		t.Fatalf("段 A 落库并已离屏放行后不应继续占住 activeSpeakerID=%d", active)
	}
	segB := c.ensureRows().lookupJob(bridge.groups.rounds[gid][0].Jobs[1])
	if segB == nil {
		t.Fatal("未找到后续排队成员段 B")
	}
	if ui.Untrack(func() bool { return c.isDisplayWaiting(segB.id, e.workspace().deps) }) {
		t.Fatal("段 A 已落库放行后，后续成员段 B 不应继续被挡在「等着接话」")
	}
	e.assertClean()
}

// TestGroupTimelineSwitchAwayMidStreamDemotesCompletedSegOnReturn 验证流式回复半途切到别的群聊、
// 后台全部写完后再切回并滚到顶段时，旧流式段已释放 settled 并降级为静态渲染，不残留回复中也不重入流式。
func TestGroupTimelineSwitchAwayMidStreamDemotesCompletedSegOnReturn(t *testing.T) {
	const (
		gid1 = "g000000000023"
		gid2 = "g000000000024"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	bridge, host, lastSeq := seedAlternatingLongGroup(gid1, 20)
	bridge.groups.groups = append(bridge.groups.groups, seedGroup(gid2, "临时切换群", botA, botB))
	e, rec, _ := mountVirtualTimelineEnv(t, bridge, host, ui.NewSignal(false))
	e.click("长历史虚拟列表群")
	e.settle()

	c := e.workspace().conv(gid1)
	turnSeq := lastSeq + 1
	turnAt := testNow.UnixMilli()
	bridge.groups.msgs[gid1] = append(bridge.groups.msgs[gid1], groupMessage{
		Seq: turnSeq, Author: authorUser, Text: "切走前发起接力", At: turnAt,
	})
	bridge.groups.rounds[gid1] = append(bridge.groups.rounds[gid1], replyRound{
		Seq: turnSeq, Goal: "切走前发起接力", At: turnAt,
		Jobs: []replyJob{{
			ID: 301, Round: turnSeq, BotID: botA, SessionID: "gs-switch-a",
			By: authorUser, State: jobRunning, StartedAt: turnAt + 50,
		}},
	})
	bridge.groups.active[gid1] = true
	host.setLive("gs-switch-a", memberLive{Running: true, Text: "切走前半截内容"})
	bridge.emitActivity(gid1)
	e.settle()

	segA := c.ensureRows().lookupJob(bridge.groups.rounds[gid1][0].Jobs[0])
	if segA == nil || segA.settled == nil {
		t.Fatal("前置失败：未找到流式段 A")
	}
	segA.settled.Set(false)
	e.tt.Frame()

	// 切到另一个群卸载原群时间线，后台将段 A 写完落库并继续追加长历史将段 A 推离底端。
	e.click("临时切换群")
	e.settle()
	if !segA.settled.Peek() {
		t.Fatal("离开群聊卸载时间线后应释放流式段 A 的 settled")
	}
	replySeq := turnSeq + 1
	bridge.groups.msgs[gid1] = append(bridge.groups.msgs[gid1], groupMessage{
		Seq: replySeq, Author: botA, Text: "切走后后台写完的完整正文", At: turnAt + 1000,
		Round: turnSeq, ReplyTo: turnSeq, By: authorUser, StartedAt: turnAt + 50,
	})
	bridge.groups.rounds[gid1][0].Jobs[0].State = jobDone
	bridge.groups.rounds[gid1][0].Jobs[0].ReplySeq = replySeq
	bridge.groups.active[gid1] = false
	host.setLive("gs-switch-a", memberLive{})
	for i := 1; i <= 15; i++ {
		s := replySeq + int64(i)
		bridge.groups.msgs[gid1] = append(bridge.groups.msgs[gid1], groupMessage{
			Seq: s, Author: botB, Text: fmt.Sprintf("后续新增历史-%02d", i), At: turnAt + 1000 + int64(i)*1000,
			Round: turnSeq, ReplyTo: turnSeq, By: botA,
		})
	}
	bridge.emitActivity(gid1)
	e.settle()

	// 切回原群并滚回段 A，确认转为静态 Markdown（Stream == nil）且正文立即可见。
	e.click("长历史虚拟列表群")
	e.settle()
	st := GroupTimelineScroll(gid1)
	if st == nil {
		t.Fatal("切回后未获取到群聊滚动状态")
	}
	st.ScrollTo(0, st.MaxY()/2)
	e.settle()
	if segA.liveAtMount {
		t.Fatal("切回并挂载已完成旧流式段后应降级为静态渲染态（liveAtMount=false）")
	}
	if spec, ok := rec.md[segA.key+"-md"]; !ok || spec.Stream != nil || spec.Text != "切走后后台写完的完整正文" {
		t.Fatalf("切回后段 A 应走静态 Markdown 渲染完整正文，实际=%+v ok=%v", spec, ok)
	}
	e.assertClean()
}

// TestGroupTimelineStaticHeadFollowupOffscreenReleasesNextSpeaker 验证静态已完成段首后追加同作者流式续条时，
// 上翻离屏卸载仍会释放续条的 settled/heightSettled（不会死锁 activeSpeakerID），且仍在挂载态的项不会被误放行。
func TestGroupTimelineStaticHeadFollowupOffscreenReleasesNextSpeaker(t *testing.T) {
	const (
		gid  = "g000000000025"
		botA = "b000000000001"
		botB = "b000000000002"
	)
	// rounds=50 为偶数，末尾静态已完成消息作者为 botB。
	bridge, host, lastSeq := seedAlternatingLongGroup(gid, 50)
	e, rec, _ := mountVirtualTimelineEnv(t, bridge, host, ui.NewSignal(false))
	e.click("长历史虚拟列表群")
	e.settle()

	c := e.workspace().conv(gid)
	st := rec.back[len(rec.back)-1].Scroll
	headID := c.ensureRows().msgID[lastSeq]
	headEntry, ok := c.rowEntryByID(headID)
	if !ok || headEntry.liveAtMount || headEntry.author != botB {
		t.Fatalf("前置失败：末尾段首应为 botB 静态已完成消息：ok=%v entry=%+v", ok, headEntry)
	}

	// 同作者 botB 向该静态段追加一条流式续条，随后排队 botA 接力。
	turnAt := testNow.UnixMilli()
	bridge.groups.rounds[gid] = append(bridge.groups.rounds[gid], replyRound{
		Seq: lastSeq - 1, Goal: "静态段首续条离屏测试", At: turnAt,
		Jobs: []replyJob{
			{ID: 401, Round: lastSeq - 1, BotID: botB, SessionID: "gs-static-head-b", By: authorUser, State: jobRunning, StartedAt: turnAt + 50},
			{ID: 402, Round: lastSeq - 1, BotID: botA, SessionID: "gs-static-head-a", By: botB, State: jobQueued, StartedAt: turnAt + 60},
		},
	})
	bridge.groups.active[gid] = true
	host.setLive("gs-static-head-b", memberLive{Running: true, Text: "小猫续条正在流式输出"})
	bridge.emitActivity(gid)
	e.settle()

	followB := c.ensureRows().lookupJob(bridge.groups.rounds[gid][0].Jobs[0])
	if followB == nil || followB.settled == nil {
		t.Fatal("前置失败：未找到同作者流式续条记录")
	}
	sg, _, exists := c.segByID(headID)
	if !exists || len(sg.items) < 2 || sg.items[len(sg.items)-1] != followB.id {
		t.Fatalf("续条应合并进静态段首所在同一段：exists=%v seg=%+v followB=%d", exists, sg, followB.id)
	}
	if followB.mountCount <= 0 {
		t.Fatalf("续条可见挂载后 mountCount 应大于 0，got=%d", followB.mountCount)
	}

	// 模拟流式 Markdown 正在放字积压（settled=false）；仍在挂载态时直接调用 releaseUnmountedItems 不得误放行。
	followB.settled.Set(false)
	e.tt.Frame()
	c.releaseUnmountedItems([]uint64{followB.id})
	if followB.settled.Peek() {
		t.Fatal("仍处于挂载态（mountCount>0）的流式续条不应被 releaseUnmountedItems 提前放行")
	}

	// 用户上翻离开底部使静态段首及其流式续条一同滚出虚拟视口，清理回调应放行续条的 settled/heightSettled。
	e.tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -240)
	e.settle()
	st.ScrollTo(0, 0)
	e.settle()
	if followB.mountCount != 0 {
		t.Fatalf("滚出视口后续条 mountCount 应归零，got=%d", followB.mountCount)
	}
	if !followB.settled.Peek() || (followB.heightSettled != nil && !followB.heightSettled.Peek()) {
		t.Fatalf("静态段首上的同作者流式续条离屏后应放行 settled/heightSettled：settled=%v heightSettled=%v",
			followB.settled.Peek(), followB.heightSettled != nil && followB.heightSettled.Peek())
	}

	// 续条后台落库且下一位成员 botA 开始回复，activeSpeakerID 不得被续条死锁。
	replyBSeq := lastSeq + 1
	bridge.groups.msgs[gid] = append(bridge.groups.msgs[gid], groupMessage{
		Seq: replyBSeq, Author: botB, Text: "小猫续条已完成", At: turnAt + 1000,
		Round: lastSeq - 1, ReplyTo: lastSeq - 1, By: authorUser, StartedAt: turnAt + 50,
	})
	bridge.groups.rounds[gid][0].Jobs[0].State = jobDone
	bridge.groups.rounds[gid][0].Jobs[0].ReplySeq = replyBSeq
	bridge.groups.rounds[gid][0].Jobs[1].State = jobRunning
	host.setLive("gs-static-head-b", memberLive{})
	host.setLive("gs-static-head-a", memberLive{Running: true, Text: "小狐顺利接力开始回复"})
	bridge.emitActivity(gid)
	e.settle()

	if active := c.activeSpeakerID(e.workspace().deps); active == followB.id {
		t.Fatalf("续条落库并已离屏放行后不应继续占住 activeSpeakerID=%d", active)
	}
	nextA := c.ensureRows().lookupJob(bridge.groups.rounds[gid][0].Jobs[1])
	if nextA == nil {
		t.Fatal("未找到下一位接力成员 botA 的行记录")
	}
	if ui.Untrack(func() bool { return c.isDisplayWaiting(nextA.id, e.workspace().deps) }) {
		t.Fatal("续条已离屏放行并落库后，下一位成员 botA 不应被死锁在「等着接话」")
	}
	e.assertClean()
}
