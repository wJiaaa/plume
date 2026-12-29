// tracker_test.go 验证会话计时、审批冻结、审批补建、查看开关与归档恢复的状态转换。
package sessioncards

import (
	"testing"
	"time"
)

func TestTurnTimingAndViewing(t *testing.T) {
	var tracker Tracker
	start := time.Unix(1000, 0)
	check := func(status Status, text string, clearDoneOnView bool) {
		t.Helper()
		want := Decoration{Status: status, PillText: text}
		if got := tracker.DecorationFor("chat", true, clearDoneOnView); got != want {
			t.Fatalf("装饰为 %+v，期望 %+v", got, want)
		}
		if got := tracker.DecorationFor("chat", false, clearDoneOnView); got != (Decoration{Status: status}) {
			t.Fatalf("关闭耗时后仅应保留状态 %d，得到 %+v", status, got)
		}
	}
	tracker.OnTurnStarted("chat", start)
	check(Running, "", true)
	tracker.OnApprovalChanged("chat", true, start.Add(103*time.Second))
	check(WaitingApproval, "01:43", true)
	rev := tracker.rev.Peek()
	tracker.OnTurnStarted("chat", start)
	tracker.OnApprovalChanged("chat", true, start.Add(119*time.Second))
	tracker.OnViewed("chat")
	check(WaitingApproval, "01:43", true)
	if tracker.rev.Peek() != rev {
		t.Fatal("重复审批不应触发刷新")
	}

	tracker.OnApprovalChanged("chat", false, start.Add(120*time.Second))
	check(Running, "", true)
	tracker.OnApprovalChanged("chat", true, start.Add(130*time.Second))
	check(WaitingApproval, "02:10", true)
	tracker.OnTurnFinished("chat", true, start.Add(147*time.Second))
	tracker.OnApprovalChanged("chat", true, start.Add(150*time.Second))
	check(Done, "02:27", true)
	tracker.OnViewed("chat")
	check(DoneViewed, "02:27", false)
	check(0, "", true)
	tracker.OnTurnStarted("chat", start.Add(time.Hour))
	check(Running, "", true)
	tracker.OnTurnFinished("chat", true, start.Add(2*time.Hour+123*time.Second))
	check(Done, "1:02:03", true)
	tracker.OnViewed("chat")
	check(0, "", true)
	check(DoneViewed, "1:02:03", false)
}

func TestApprovalWithoutPriorTurnBackfillsCard(t *testing.T) {
	var tracker Tracker
	at := time.Unix(2000, 0)

	tracker.OnApprovalChanged("", true, at)
	if len(tracker.turns) != 0 {
		t.Fatalf("空 sessionID 不应建立记录，实际=%+v", tracker.turns)
	}

	rev0 := tracker.rev.Peek()
	tracker.OnApprovalChanged("cold", true, at)
	if tracker.rev.Peek() == rev0 {
		t.Fatal("未登记会话补建审批卡片时应递增修订号")
	}
	if got := tracker.DecorationFor("cold", true, true); got != (Decoration{Status: WaitingApproval, PillText: "00:00"}) {
		t.Fatalf("补建审批卡片装饰异常，实际=%+v", got)
	}
	if got := tracker.DecorationFor("cold", false, true); got != (Decoration{Status: WaitingApproval}) {
		t.Fatalf("关闭耗时后补建审批卡片应仅保留状态，实际=%+v", got)
	}
	if !tracker.turns["cold"].start.Equal(at) {
		t.Fatalf("补建审批记录应以 at 为起点，实际=%v", tracker.turns["cold"].start)
	}

	tracker.OnApprovalChanged("cold", false, at.Add(10*time.Second))
	if got := tracker.DecorationFor("cold", true, true); got != (Decoration{Status: Running}) {
		t.Fatalf("解除审批后应转入 Running，实际=%+v", got)
	}
	tracker.OnTurnFinished("cold", true, at.Add(35*time.Second))
	if got := tracker.DecorationFor("cold", true, true); got != (Decoration{Status: Done, PillText: "00:35"}) {
		t.Fatalf("补建记录后续完成时应从 at 累计耗时，实际=%+v", got)
	}

	beforeNow := time.Now().Add(-time.Second)
	tracker.OnApprovalChanged("fallback-now", true, time.Time{})
	cur := tracker.turns["fallback-now"]
	if cur.status != WaitingApproval || cur.start.Before(beforeNow) {
		t.Fatalf("零时间戳补建审批应回退 time.Now()，实际=%+v", cur)
	}
}

func TestViewedDoneCardReactsToClearDonePreference(t *testing.T) {
	var tracker Tracker
	start := time.Unix(3000, 0)
	tracker.OnTurnStarted("s-done", start)
	tracker.OnTurnFinished("s-done", true, start.Add(75*time.Second))

	if got := tracker.DecorationFor("s-done", true, true); got != (Decoration{Status: Done, PillText: "01:15"}) {
		t.Fatalf("未查看完成态在 clearDoneOnView=true 时仍应显示，实际=%+v", got)
	}

	tracker.OnViewed("s-done")
	revAfterView := tracker.rev.Peek()
	tracker.OnViewed("s-done")
	if tracker.rev.Peek() != revAfterView {
		t.Fatal("重复查看同一已完成会话不应重复刷新")
	}

	if got := tracker.DecorationFor("s-done", true, true); got != (Decoration{}) {
		t.Fatalf("clearDoneOnView=true 时已查看绿卡应隐藏，实际=%+v", got)
	}
	if got := tracker.DecorationFor("s-done", true, false); got != (Decoration{Status: DoneViewed, PillText: "01:15"}) {
		t.Fatalf("切回 clearDoneOnView=false 时已查看绿卡应立即恢复，实际=%+v", got)
	}
	if got := tracker.DecorationFor("s-done", true, true); got != (Decoration{}) {
		t.Fatalf("再次切回 clearDoneOnView=true 时已查看绿卡应再次隐藏，实际=%+v", got)
	}
}

func TestArchiveRestoreRemovalAndDisable(t *testing.T) {
	var tracker Tracker
	start := time.Unix(1000, 0)
	for _, id := range []string{"deleted", "archived-done", "archived-run", "cancelled", "running", "waiting", "done"} {
		tracker.OnTurnStarted(id, start)
	}
	tracker.OnTurnFinished("archived-done", true, start.Add(62*time.Second))

	revBeforeMiss := tracker.rev.Peek()
	tracker.OnArchived("unknown", true)
	if tracker.rev.Peek() != revBeforeMiss {
		t.Fatal("归档未知会话不应递增修订号")
	}

	revBeforeArch := tracker.rev.Peek()
	tracker.OnArchived("archived-done", true)
	if tracker.rev.Peek() == revBeforeArch {
		t.Fatal("归档已有卡片时应递增修订号")
	}
	if got := tracker.DecorationFor("archived-done", true, false); got != (Decoration{}) {
		t.Fatalf("归档后应隐藏卡片，实际=%+v", got)
	}
	revAfterArch := tracker.rev.Peek()
	tracker.OnArchived("archived-done", true)
	if tracker.rev.Peek() != revAfterArch {
		t.Fatal("重复归档同一会话不应重复递增修订号")
	}
	tracker.OnArchived("archived-done", false)
	if tracker.rev.Peek() == revAfterArch {
		t.Fatal("取消归档恢复卡片时应递增修订号")
	}
	if got := tracker.DecorationFor("archived-done", true, true); got != (Decoration{Status: Done, PillText: "01:02"}) {
		t.Fatalf("取消归档后应无缝恢复原完成卡片与耗时，实际=%+v", got)
	}

	tracker.OnArchived("archived-run", true)
	tracker.OnTurnFinished("archived-run", true, start.Add(25*time.Second))
	if got := tracker.DecorationFor("archived-run", true, true); got != (Decoration{}) {
		t.Fatalf("归档期间结束的回合在取消归档前应保持隐藏，实际=%+v", got)
	}
	tracker.OnArchived("archived-run", false)
	if got := tracker.DecorationFor("archived-run", true, true); got != (Decoration{Status: Done, PillText: "00:25"}) {
		t.Fatalf("取消归档后应呈现归档期间落地的完成卡片，实际=%+v", got)
	}

	tracker.OnRemoved("deleted")
	tracker.OnTurnFinished("deleted", true, start)
	tracker.OnArchived("deleted", false)
	if got := tracker.DecorationFor("deleted", true, false); got != (Decoration{}) {
		t.Fatalf("永久删除后不应被结束或取消归档恢复，实际=%+v", got)
	}

	tracker.OnTurnFinished("cancelled", false, start)
	tracker.OnApprovalChanged("waiting", true, start.Add(-time.Second))
	tracker.OnTurnFinished("done", true, start.Add(45*time.Second))
	if len(tracker.turns) != 5 ||
		tracker.DecorationFor("waiting", true, true).PillText != "00:00" ||
		tracker.DecorationFor("done", true, true).PillText != "00:45" ||
		tracker.DecorationFor("running", true, true).Status != Running {
		t.Fatalf("会话清理或耗时错误 %+v", tracker.turns)
	}

	tracker.OnDisabled()
	tracker.OnTurnFinished("waiting", true, start)
	if len(tracker.turns) != 0 {
		t.Fatalf("停用后不应残留卡片 %+v", tracker.turns)
	}
}
