// group_live_text_test.go 防止新一轮回复重播旧回复，或在回复极快时一直停在「回复中」。
package bots

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

func TestRowEntryLiveTextIgnoresPreviousReplyUntilRunning(t *testing.T) {
	e := &rowEntry{}
	if got := e.liveText(memberLive{Text: "上一轮回复"}); got != "" {
		t.Fatalf("会话未开跑时不应显示旧回复，got %q", got)
	}
	if got := e.liveText(memberLive{Running: true}); got != "" {
		t.Fatalf("刚开跑还没出字时应为空，got %q", got)
	}
	if got := e.liveText(memberLive{Running: true, Text: "新"}); got != "新" {
		t.Fatalf("开跑后应显示实时正文，got %q", got)
	}
	if got := e.liveText(memberLive{Text: "新回复"}); got != "新回复" {
		t.Fatalf("本轮刚结束时应保留完整正文，got %q", got)
	}
}

// TestGroupTimelineInstantReplyLeavesRunning 验证回复快到界面没见过流式就整条到达时，仍会放完并离开「回复中」。
func TestGroupTimelineInstantReplyLeavesRunning(t *testing.T) {
	const gid, botA = "g000000000001", "b000000000001"
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "秒回测试", botA, "b000000000002"))
	at := testNow.Add(-2 * time.Minute).UnixMilli()
	gf.msgs[gid] = []groupMessage{{Seq: 1, Author: authorUser, Text: "在吗", At: at}}
	gf.rounds[gid] = []replyRound{{Seq: 1, Goal: "在吗", At: at, Jobs: []replyJob{
		{ID: 1, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobRunning, StartedAt: at + 100},
	}}}
	bridge.groups = gf
	host.setLive("gs-a", memberLive{Text: "上一轮回复"})
	e, rec := newHostedEnv(t, bridge, host)
	e.motion.Set(true)
	m := locales.In("zh-Hans")
	e.click("秒回测试")
	e.settle()
	if e.tt.HasText("md:上一轮回复") || !e.tt.HasText(m.BotsJobRunning()) {
		t.Fatalf("开跑前应显示回复中且不重播旧回复，texts=%q", e.tt.Texts())
	}
	spec := rec.md["bots-live-"+gid+"-1-md"]
	if spec.Done == nil || spec.Settled == nil {
		t.Fatalf("进行中行应挂载流式正文：%v", rec.md)
	}
	if ui.Untrack(spec.Done) {
		t.Fatal("会话还没开跑就算放完，会让整段回复一帧蹦出来")
	}
	spec.Settled.Set(false) // 真实宿主放字期间写 false。

	gf.rounds[gid][0].Jobs[0] = replyJob{ID: 1, Round: 1, BotID: botA, SessionID: "gs-a", By: authorUser, State: jobDone, StartedAt: at + 100, EndedAt: at + 800, ReplySeq: 2}
	host.setLive("gs-a", memberLive{Text: "在的"})
	bridge.emitActivity(gid)
	e.settle()
	if ui.Untrack(spec.Done) {
		t.Fatal("任务已结束但消息还没到就算放完，会让整段回复一帧蹦出来")
	}

	gf.msgs[gid] = append(gf.msgs[gid], groupMessage{Seq: 2, Author: botA, Text: "在的", At: at + 800, By: authorUser, ReplyTo: 1, Round: 1, StartedAt: at + 100})
	bridge.emitActivity(gid)
	e.settle()
	if !ui.Untrack(spec.Done) {
		t.Fatal("消息已整条到达且轮到显示，应放行放字收尾，否则会一直停在回复中")
	}
	spec.Settled.Set(true)
	for range 60 { // 等正文高度动画走完。
		e.tt.Advance(16 * time.Millisecond)
	}
	e.settle()
	if !e.tt.HasText("md:在的") || e.tt.HasText(m.BotsJobRunning()) {
		t.Fatalf("放完后应显示正文并离开回复中，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}
