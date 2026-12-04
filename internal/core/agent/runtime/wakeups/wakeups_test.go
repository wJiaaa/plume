package wakeups

import (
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
	mgr := NewManagerWithClock(func(ev FireEvent) {
		firedMu.Lock()
		fired = append(fired, ev)
		firedMu.Unlock()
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
