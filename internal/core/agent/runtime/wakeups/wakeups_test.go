package wakeups

import (
	"bytes"
	"log"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCronParseNextAndHumanDescription(t *testing.T) {
	// 1. 合法 5 字段解析与 vixie 日/周取或语义。
	spec, err := ParseCron("*/15 9-17 * * MON-FRI")
	if err != nil {
		t.Fatalf("合法 cron 解析失败：%v", err)
	}
	loc := time.Local
	base := time.Date(2026, 12, 4, 9, 5, 0, 0, loc) // 周五 09:05
	next, ok := spec.Next(base, base.Add(24*time.Hour))
	if !ok || next.Hour() != 9 || next.Minute() != 15 {
		t.Fatalf("期望周五 09:15，实际=%v ok=%v", next, ok)
	}

	// 2. 拒绝非标准扩展与非法步长。
	for _, bad := range []string{"@hourly", "0 0 ? * *", "0 0 L * *", "*/0 * * * *", "1 2 3 4"} {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("非法表达式 %q 应被拒绝", bad)
		}
	}

	// 3. 人话频率：整除 60/24 才翻译，非整除返回 "" 保留原 cron。
	if got := DescribeCron("*/15 * * * *", true); got != "每 15 分钟" {
		t.Fatalf("*/15 应译为 每 15 分钟，got=%q", got)
	}
	if got := DescribeCron("*/45 * * * *", true); got != "" {
		t.Fatalf("*/45 不整除 60 必须返回空保留原式，got=%q", got)
	}
	if got := DescribeCron("30 */6 * * *", true); got != "每 6 小时 :30" {
		t.Fatalf("30 */6 应译为 每 6 小时 :30，got=%q", got)
	}
	if got := DescribeCron("30 */5 * * *", true); got != "" {
		t.Fatalf("*/5 不整除 24 必须返回空保留原式，got=%q", got)
	}
	if got := DescribeCron("0 9 * * 1-5", true); got != "工作日 09:00" {
		t.Fatalf("工作日翻译异常，got=%q", got)
	}
}

func TestWakeupManagerClampOverlapStopAndRewindCancelCalls(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local)
	var clockMu sync.Mutex
	curNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	var firedMu sync.Mutex
	var fired []FireEvent
	mgr := NewManagerWithClock(func(ev FireEvent) bool {
		firedMu.Lock()
		fired = append(fired, ev)
		firedMu.Unlock()
		return true
	}, nil, time.Hour, curNow)
	defer mgr.Close()

	// 1. 强制 reason 与 delay_seconds < 60 自动抬升、> 86400 拒绝。
	if _, _, err := mgr.ScheduleWakeup("s1", "tc1", 120, "check", ""); err == nil {
		t.Fatal("缺少 reason 必须报错")
	}
	if _, _, err := mgr.ScheduleWakeup("s1", "tc1", 90000, "check", "too far"); err == nil {
		t.Fatal("delay_seconds > 86400 必须报错")
	}
	w1, clamped, err := mgr.ScheduleWakeup("s1", "tc1", 10, "check build", "wait build")
	if err != nil || !clamped || w1.NextAt.Sub(w1.CreatedAt) != 60*time.Second {
		t.Fatalf("<60s 应自动抬升到 60s：entry=%+v clamped=%v err=%v", w1, clamped, err)
	}

	// 2. 创建循环 cron 验证防叠发跳过计数。
	c1, err := mgr.CreateCron("s1", "tc2", "*/5 * * * *", "poll status", "check status", true)
	if err != nil {
		t.Fatalf("创建循环 cron 失败：%v", err)
	}

	// 推进到首次 cron 触发（10:05）。
	advance(5 * time.Minute)
	mgr.PollNow()
	firedMu.Lock()
	count1 := len(fired)
	firedMu.Unlock()
	if count1 != 2 { // w1 (10:01) + c1 (10:05)
		t.Fatalf("期望触发 2 次（w1 + c1），实际=%d", count1)
	}

	// 未调 MarkTurnEnded 前推进到 10:10：c1 应跳过并累计 skipped=1。
	advance(5 * time.Minute)
	mgr.PollNow()
	firedMu.Lock()
	count2 := len(fired)
	firedMu.Unlock()
	if count2 != 2 {
		t.Fatalf("上轮未结束前 cron 应防叠发跳过，实际触发数=%d", count2)
	}

	// 标记轮次结束并推进到 10:15：应正常触发且携带 skipped=1 说明。
	mgr.MarkTurnEnded("s1", c1.ID)
	advance(5 * time.Minute)
	mgr.PollNow()
	firedMu.Lock()
	if len(fired) != 3 || !strings.Contains(fired[2].Payload, "1 earlier trigger(s) were skipped") {
		firedMu.Unlock()
		t.Fatalf("解除防叠发后应触发并报告跳过次数：%+v", fired)
	}
	firedMu.Unlock()

	// 3. 撤回精确清理：保留 tc2，仅清 tc3。
	if _, _, err := mgr.ScheduleWakeup("s1", "tc3", 120, "later", "new turn"); err != nil {
		t.Fatal(err)
	}
	removed := mgr.CancelCalls("s1", map[string]bool{"tc3": true})
	if removed != 1 {
		t.Fatalf("CancelCalls 应仅取消 1 项，实际=%d", removed)
	}
	if len(mgr.List("s1")) != 1 || mgr.List("s1")[0].ToolCallID != "tc2" {
		t.Fatalf("未截断轮次的 tc2 应继续保留：%+v", mgr.List("s1"))
	}

	// 4. 按停取消全部待触发并返回取消数量。
	cancelled := mgr.CancelSession("s1")
	if cancelled != 1 || len(mgr.List("s1")) != 0 {
		t.Fatalf("CancelSession 应取消剩余 1 项，cancelled=%d list=%+v", cancelled, mgr.List("s1"))
	}
}

func TestRecurringCronDeliveryFailureRollsBackPhaseAndRetainsSkipCount(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local)
	var clockMu sync.Mutex
	curNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	var mu sync.Mutex
	var fired []FireEvent
	var notified []string
	mgr := NewManagerWithClock(func(ev FireEvent) bool {
		mu.Lock()
		fired = append(fired, ev)
		attempt := len(fired)
		mu.Unlock()
		return attempt > 1
	}, func(sessionID string) {
		mu.Lock()
		notified = append(notified, sessionID)
		mu.Unlock()
	}, time.Hour, curNow)
	defer mgr.Close()

	entry, err := mgr.CreateCron("s1", "tc-cron", "*/5 * * * *", "poll deploy", "watch deploy", true)
	if err != nil {
		t.Fatalf("创建循环 cron 失败：%v", err)
	}

	// 首次触发在 10:05，模拟投递返回 false：必须自动回退为 phaseIdle 并累计 skipped=1，同时补发状态通知。
	mu.Lock()
	notified = nil
	mu.Unlock()
	advance(5 * time.Minute)
	mgr.PollNow()

	mu.Lock()
	attemptCount := len(fired)
	notifyCount := len(notified)
	mu.Unlock()
	if attemptCount != 1 {
		t.Fatalf("首次到达周期时间应尝试触发 1 次，实际=%d", attemptCount)
	}
	if notifyCount < 2 {
		t.Fatalf("投递失败回退 phaseIdle 后应再次通知订阅者，notifyCount=%d", notifyCount)
	}
	list := mgr.List("s1")
	if len(list) != 1 || list[0].ID != entry.ID || list[0].Running || list[0].Skipped != 1 {
		t.Fatalf("投递失败后循环 cron 必须回退空闲且 skipped==1，list=%+v", list)
	}
	mgr.mu.Lock()
	gotPhase := mgr.items["s1"][0].phase
	mgr.mu.Unlock()
	if gotPhase != phaseIdle {
		t.Fatalf("投递失败后内部 phase 必须回退为 phaseIdle，got=%q", gotPhase)
	}

	// 未调 MarkTurnEnded，推进至 10:10：因为已回退 phaseIdle，必须正常触发且携带 skipped=1。
	advance(5 * time.Minute)
	mgr.PollNow()

	mu.Lock()
	if len(fired) != 2 {
		mu.Unlock()
		t.Fatalf("下一次周期触发应成功执行，实际触发数=%d", len(fired))
	}
	secondPayload := fired[1].Payload
	mu.Unlock()
	if !strings.Contains(secondPayload, `skipped="1"`) || !strings.Contains(secondPayload, "1 earlier trigger(s) were skipped") {
		t.Fatalf("第二次触发报文应包含 skipped=1 提示，payload=%q", secondPayload)
	}
	list = mgr.List("s1")
	if len(list) != 1 || !list[0].Running || list[0].Skipped != 0 {
		t.Fatalf("第二次投递成功后循环 cron 应进入排队态且清零 skipped，list=%+v", list)
	}

	// 投递成功后防叠发锁仍生效，直到 MarkTurnEnded 解锁。
	advance(5 * time.Minute)
	mgr.PollNow()
	mu.Lock()
	stillTwo := len(fired)
	mu.Unlock()
	if stillTwo != 2 {
		t.Fatalf("投递成功后未调 MarkTurnEnded 前仍应防叠发跳过，实际触发数=%d", stillTwo)
	}
	mgr.MarkTurnEnded("s1", entry.ID)
	advance(5 * time.Minute)
	mgr.PollNow()
	mu.Lock()
	finalCount := len(fired)
	mu.Unlock()
	if finalCount != 3 {
		t.Fatalf("MarkTurnEnded 解锁后应再次正常触发，实际=%d", finalCount)
	}
}

func TestCancelSessionPreservesDroppedWhileForgetSessionCleansAllState(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local)
	var mu sync.Mutex
	var notified []string
	mgr := NewManagerWithClock(func(FireEvent) bool { return true }, func(sessionID string) {
		mu.Lock()
		notified = append(notified, sessionID)
		mu.Unlock()
	}, time.Hour, func() time.Time { return now })
	defer mgr.Close()

	// 1. CancelSession 仅清空待触发项，保留 dropped 记录供按停/归档 UI 渲染「已停止」。
	if _, _, err := mgr.ScheduleWakeup("s-stop", "call-stop-1", 60, "check", "stop check"); err != nil {
		t.Fatalf("ScheduleWakeup(s-stop) 失败：%v", err)
	}
	if canceled := mgr.CancelSession("s-stop"); canceled != 1 {
		t.Fatalf("CancelSession 应取消 1 项，实际=%d", canceled)
	}
	if !mgr.IsCallDropped("s-stop", "call-stop-1") {
		t.Fatal("CancelSession 后必须保留 IsCallDropped == true")
	}

	// 2. ForgetSession 同时清理 items、dropped 与 nextSeq，并在存在待触发项时通知订阅者。
	e1, _, err := mgr.ScheduleWakeup("s-del", "call-del-1", 60, "check 1", "reason 1")
	if err != nil {
		t.Fatalf("ScheduleWakeup(s-del #1) 失败：%v", err)
	}
	if _, _, err := mgr.ScheduleWakeup("s-del", "call-del-2", 120, "check 2", "reason 2"); err != nil {
		t.Fatalf("ScheduleWakeup(s-del #2) 失败：%v", err)
	}
	if _, ok := mgr.Delete("s-del", e1.ID); !ok || !mgr.IsCallDropped("s-del", "call-del-1") {
		t.Fatal("Delete 后应先记录 call-del-1 为 dropped")
	}

	mu.Lock()
	notified = nil
	mu.Unlock()
	removed := mgr.ForgetSession("s-del")
	if removed != 1 {
		t.Fatalf("ForgetSession(s-del) 应返回清理的待触发项数 1，实际=%d", removed)
	}
	mu.Lock()
	delNotifies := append([]string(nil), notified...)
	mu.Unlock()
	if len(delNotifies) != 1 || delNotifies[0] != "s-del" {
		t.Fatalf("ForgetSession 清理非空待触发项时应通知一次 s-del，实际=%v", delNotifies)
	}
	if mgr.IsCallDropped("s-del", "call-del-1") || mgr.IsCallDropped("s-del", "call-del-2") {
		t.Fatal("ForgetSession 后 IsCallDropped 必须全部为 false")
	}
	mgr.mu.Lock()
	_, hasItems := mgr.items["s-del"]
	_, hasDropped := mgr.dropped["s-del"]
	_, hasNextSeq := mgr.nextSeq["s-del"]
	mgr.mu.Unlock()
	if hasItems || hasDropped || hasNextSeq {
		t.Fatalf("ForgetSession 后 items/dropped/nextSeq 必须全部删除，got items=%v dropped=%v nextSeq=%v", hasItems, hasDropped, hasNextSeq)
	}
	if !mgr.IsCallDropped("s-stop", "call-stop-1") {
		t.Fatal("ForgetSession 不得影响其他会话的 dropped 状态")
	}

	// 3. 对已无待触发项但残留 dropped/nextSeq 的会话调用 ForgetSession：彻底删除且不发多余通知。
	mu.Lock()
	notified = nil
	mu.Unlock()
	if removed := mgr.ForgetSession("s-stop"); removed != 0 {
		t.Fatalf("已取消会话 ForgetSession 应返回 0，实际=%d", removed)
	}
	mu.Lock()
	stopNotifies := len(notified)
	mu.Unlock()
	if stopNotifies != 0 {
		t.Fatalf("无待触发项被清理时 ForgetSession 不应发多余通知，实际=%d", stopNotifies)
	}
	mgr.mu.Lock()
	_, hasStopItems := mgr.items["s-stop"]
	_, hasStopDropped := mgr.dropped["s-stop"]
	_, hasStopNextSeq := mgr.nextSeq["s-stop"]
	mgr.mu.Unlock()
	if hasStopItems || hasStopDropped || hasStopNextSeq {
		t.Fatalf("ForgetSession(s-stop) 后 items/dropped/nextSeq 必须全部删除，got items=%v dropped=%v nextSeq=%v", hasStopItems, hasStopDropped, hasStopNextSeq)
	}
}

func TestOneShotDeliveryFailureRetriesWithBackoffAndDropsWhenExhausted(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local)
	var clockMu sync.Mutex
	curNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	// 1. 瞬时失败按 1m -> 2m 退避重试并在第 3 次尝试成功送达后清理项。
	var attempts int
	mgr := NewManagerWithClock(func(FireEvent) bool {
		attempts++
		return attempts >= 3
	}, nil, time.Hour, curNow)
	defer mgr.Close()

	w1, _, err := mgr.ScheduleWakeup("s-recover", "tc-rec", 60, "check build", "wait")
	if err != nil {
		t.Fatal(err)
	}
	advance(time.Minute) // 10:01 -> 首次尝试失败，退避 +1m 至 10:02
	mgr.PollNow()
	if attempts != 1 {
		t.Fatalf("首次尝试计数异常: %d", attempts)
	}
	list := mgr.List("s-recover")
	if len(list) != 1 || list[0].ID != w1.ID || !list[0].NextAt.Equal(now.Add(time.Minute)) || list[0].Running {
		t.Fatalf("首次失败后应按 1m 退避排程并回退空闲: %+v", list)
	}
	advance(30 * time.Second) // 10:01:30 尚未到重试时间
	mgr.PollNow()
	if attempts != 1 {
		t.Fatalf("未到 1m 退避点不应重试，实际=%d", attempts)
	}
	advance(30 * time.Second) // 10:02 -> 重试 #1 失败，退避 +2m 至 10:04
	mgr.PollNow()
	if attempts != 2 {
		t.Fatalf("到达 1m 退避点应触发第 1 次重试，实际=%d", attempts)
	}
	advance(time.Minute) // 10:03 尚未到 2m 退避点
	mgr.PollNow()
	if attempts != 2 {
		t.Fatalf("未到 2m 退避点不应重试，实际=%d", attempts)
	}
	advance(time.Minute) // 10:04 -> 重试 #2 成功送达
	mgr.PollNow()
	if attempts != 3 {
		t.Fatalf("到达 2m 退避点应触发第 2 次重试并成功，实际=%d", attempts)
	}
	if got := mgr.List("s-recover"); len(got) != 0 {
		t.Fatalf("重试送达成功后应清理一次性项，剩余=%+v", got)
	}

	// 2. 持续失败达到 maxOneShotRetries (3) 耗尽后记日志丢弃，且绝不无限重试或残留 map 泄漏。
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	var exhaustAttempts int
	mgrExhaust := NewManagerWithClock(func(FireEvent) bool {
		exhaustAttempts++
		return false
	}, nil, time.Hour, curNow)
	defer mgrExhaust.Close()

	if _, err := mgrExhaust.CreateCron("s-drop", "tc-once", "10 10 * * *", "once check", "once", false); err != nil {
		t.Fatal(err)
	}
	// 推进至 10:10 首次触发，再依次推进 1m / 2m / 4m 走完 3 次重试。
	advance(6 * time.Minute) // 10:10
	mgrExhaust.PollNow()     // 尝试 1 (retries -> 1, next +1m = 10:11)
	advance(time.Minute)     // 10:11
	mgrExhaust.PollNow()     // 尝试 2 (retries -> 2, next +2m = 10:13)
	advance(2 * time.Minute) // 10:13
	mgrExhaust.PollNow()     // 尝试 3 (retries -> 3, next +4m = 10:17)
	advance(3 * time.Minute) // 10:16 未到 +4m
	mgrExhaust.PollNow()
	if exhaustAttempts != 3 {
		t.Fatalf("未到 4m 退避点不应触发第 3 次重试，实际=%d", exhaustAttempts)
	}
	advance(time.Minute) // 10:17
	mgrExhaust.PollNow() // 尝试 4（第 3 次重试失败 -> 耗尽丢弃）

	if exhaustAttempts != maxOneShotRetries+1 {
		t.Fatalf("耗尽前总尝试次数应为 %d（首次 + %d 次重试），实际=%d", maxOneShotRetries+1, maxOneShotRetries, exhaustAttempts)
	}
	// 后续继续推进时间绝不再触发，且内部 items 不残留空键。
	advance(30 * time.Minute)
	mgrExhaust.PollNow()
	if exhaustAttempts != maxOneShotRetries+1 {
		t.Fatalf("耗尽丢弃后绝不可继续重试，实际=%d", exhaustAttempts)
	}
	if got := mgrExhaust.List("s-drop"); len(got) != 0 {
		t.Fatalf("耗尽后列表应为空，got=%+v", got)
	}
	mgrExhaust.mu.Lock()
	_, leaked := mgrExhaust.items["s-drop"]
	mgrExhaust.mu.Unlock()
	if leaked {
		t.Fatal("耗尽丢弃后 items 不得残留会话空键")
	}
	if !strings.Contains(logBuf.String(), "dropping one-shot") {
		t.Fatalf("耗尽丢弃时应记录诊断日志，got=%q", logBuf.String())
	}
}

func TestOneShotRetryClampedByExpiresAtAndCancelledDuringDispatch(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local)
	var clockMu sync.Mutex
	curNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	setNow := func(ts time.Time) {
		clockMu.Lock()
		now = ts
		clockMu.Unlock()
	}

	// 1. 重试时间受 ExpiresAt 钳制，到达 ExpiresAt 仍失败则直接丢弃。
	var clampAttempts int
	mgr := NewManagerWithClock(func(FireEvent) bool {
		clampAttempts++
		return false
	}, nil, time.Hour, curNow)
	defer mgr.Close()

	w1, _, err := mgr.ScheduleWakeup("s-clamp", "tc-clamp", 60, "check near expiry", "near expiry")
	if err != nil {
		t.Fatal(err)
	}
	setNow(w1.ExpiresAt.Add(-30 * time.Second))
	mgr.PollNow() // 首次失败：now+1m > ExpiresAt，应被钳制为 ExpiresAt
	if clampAttempts != 1 {
		t.Fatalf("期望首次尝试 1 次，实际=%d", clampAttempts)
	}
	list := mgr.List("s-clamp")
	if len(list) != 1 || !list[0].NextAt.Equal(w1.ExpiresAt) {
		t.Fatalf("重试时间应被 ExpiresAt 钳制为 %v，实际=%+v", w1.ExpiresAt, list)
	}
	setNow(w1.ExpiresAt.Add(-time.Second))
	mgr.PollNow()
	if clampAttempts != 1 {
		t.Fatalf("到达被钳制的 ExpiresAt 前不应提前重试，实际=%d", clampAttempts)
	}
	setNow(w1.ExpiresAt)
	mgr.PollNow() // 在 ExpiresAt 失败后已无剩余窗口，必须直接丢弃
	if clampAttempts != 2 {
		t.Fatalf("到达 ExpiresAt 应执行最后 1 次重试，实际=%d", clampAttempts)
	}
	if got := mgr.List("s-clamp"); len(got) != 0 {
		t.Fatalf("到达 ExpiresAt 仍失败后应直接丢弃，剩余=%+v", got)
	}

	// 2. 投递过程中会话被取消/遗忘时，fireFn 返回 false 绝不将已取消项复活回 items。
	var cancelMgr *Manager
	cancelMgr = NewManagerWithClock(func(ev FireEvent) bool {
		cancelMgr.CancelSession(ev.Entry.SessionID)
		return false
	}, nil, time.Hour, curNow)
	defer cancelMgr.Close()

	setNow(time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local))
	if _, _, err := cancelMgr.ScheduleWakeup("s-cancel", "tc-cancel", 60, "cancel mid-flight", "mid-flight"); err != nil {
		t.Fatal(err)
	}
	setNow(time.Date(2026, 12, 4, 10, 1, 0, 0, time.Local))
	cancelMgr.PollNow()
	if got := cancelMgr.List("s-cancel"); len(got) != 0 {
		t.Fatalf("投递途中已取消的一次性唤醒绝不可在失败后复活，got=%+v", got)
	}
	cancelMgr.mu.Lock()
	_, stillExists := cancelMgr.items["s-cancel"]
	cancelMgr.mu.Unlock()
	if stillExists {
		t.Fatal("已取消会话在失败投递后不得在 items 中残留键")
	}
}
