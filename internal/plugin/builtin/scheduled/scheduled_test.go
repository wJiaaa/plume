// scheduled_test.go 使用可注入假时钟、可控 AfterFunc 与通道信号（零 time.Sleep）验证 L1 定时任务存储与调度器的全部语义及并发安全。
package scheduled

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.RWMutex
	now time.Time
}

func newFakeClock(t time.Time) *fakeClock {
	return &fakeClock{now: t}
}

func (c *fakeClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	c.now = t
	c.mu.Unlock()
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type fakeTimer struct {
	mu      sync.Mutex
	delay   time.Duration
	fn      func()
	stopped bool
	fired   bool
}

func (t *fakeTimer) Stop() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	wasActive := !t.stopped && !t.fired
	t.stopped = true
	return wasActive
}

func (t *fakeTimer) Fire() {
	t.mu.Lock()
	if t.stopped || t.fired {
		t.mu.Unlock()
		return
	}
	t.fired = true
	fn := t.fn
	t.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (t *fakeTimer) Stopped() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stopped
}

type mockHost struct {
	mu          sync.Mutex
	nextSeq     int
	running     map[string]bool
	launched    []string
	launchTasks []Task
	launchErr   error
	stateChange atomic.Int32
}

func newMockHost() *mockHost {
	return &mockHost{running: map[string]bool{}}
}

func (h *mockHost) IsSessionRunning(_ context.Context, sessionID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.running[sessionID]
}

func (h *mockHost) SetSessionRunning(sessionID string, active bool) {
	h.mu.Lock()
	if active {
		h.running[sessionID] = true
	} else {
		delete(h.running, sessionID)
	}
	h.mu.Unlock()
}

func (h *mockHost) LaunchTask(_ context.Context, task Task) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.launchErr != nil {
		return "", h.launchErr
	}
	h.nextSeq++
	sid := fmt.Sprintf("sess-%d", h.nextSeq)
	h.running[sid] = true
	h.launched = append(h.launched, task.ID)
	h.launchTasks = append(h.launchTasks, task)
	return sid, nil
}

func (h *mockHost) OnStateChanged() {
	h.stateChange.Add(1)
}

func (h *mockHost) LaunchedIDs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.launched...)
}

func (h *mockHost) SetLaunchErr(err error) {
	h.mu.Lock()
	h.launchErr = err
	h.mu.Unlock()
}

func TestScheduleValidationAndTimeCalculations(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)

	for _, raw := range []string{"00:00", "09:30", "23:59", " 07:05 "} {
		h, m, norm, err := ParseDailyTime(raw)
		if err != nil {
			t.Fatalf("ParseDailyTime(%q) unexpected error: %v", raw, err)
		}
		if norm != fmt.Sprintf("%02d:%02d", h, m) {
			t.Fatalf("ParseDailyTime(%q) normalized=%q mismatch", raw, norm)
		}
	}
	for _, bad := range []string{"", "9:00", "24:00", "12:60", "-1:00", "ab:cd", "12:30:00", "12-30"} {
		if _, _, _, err := ParseDailyTime(bad); !errors.Is(err, ErrInvalidDailyTime) {
			t.Fatalf("ParseDailyTime(%q) expected ErrInvalidDailyTime, got %v", bad, err)
		}
	}

	cases := []struct {
		name string
		task Task
		want error
	}{
		{"empty name", Task{Prompt: "hi", Kind: ScheduleDaily, DailyTime: "09:00"}, ErrEmptyName},
		{"empty prompt", Task{Name: "t", Kind: ScheduleDaily, DailyTime: "09:00"}, ErrEmptyPrompt},
		{"invalid kind", Task{Name: "t", Prompt: "hi", Kind: "weekly"}, ErrInvalidKind},
		{"bad daily time", Task{Name: "t", Prompt: "hi", Kind: ScheduleDaily, DailyTime: "25:00"}, ErrInvalidDailyTime},
		{"zero interval", Task{Name: "t", Prompt: "hi", Kind: ScheduleInterval, IntervalMinutes: 0}, ErrInvalidInterval},
		{"negative interval", Task{Name: "t", Prompt: "hi", Kind: ScheduleInterval, IntervalMinutes: -5}, ErrInvalidInterval},
	}
	for _, tc := range cases {
		task := tc.task
		if err := ValidateTask(&task); !errors.Is(err, tc.want) {
			t.Fatalf("%s: got err=%v, want %v", tc.name, err, tc.want)
		}
	}

	daily := Task{Name: "日报", Prompt: "总结", Enabled: true, Kind: ScheduleDaily, DailyTime: "09:00"}
	// 1. 08:30 -> 当天 09:00
	t1 := time.Date(2026, 5, 1, 8, 30, 0, 0, loc)
	got1, ok := NextRunAt(daily, t1)
	want1 := time.Date(2026, 5, 1, 9, 0, 0, 0, loc)
	if !ok || !got1.Equal(want1) {
		t.Fatalf("daily before target: got=%v ok=%v want=%v", got1, ok, want1)
	}
	// 2. 09:00 整点 -> 次日 09:00（严格晚于 from）
	got2, ok := NextRunAt(daily, want1)
	want2 := time.Date(2026, 5, 2, 9, 0, 0, 0, loc)
	if !ok || !got2.Equal(want2) {
		t.Fatalf("daily at exact target: got=%v ok=%v want=%v", got2, ok, want2)
	}
	// 3. 跨年边界：12/31 23:30 -> 01/01 09:00
	tDec := time.Date(2026, 12, 31, 23, 30, 0, 0, loc)
	gotDec, ok := NextRunAt(daily, tDec)
	wantJan := time.Date(2027, 1, 1, 9, 0, 0, 0, loc)
	if !ok || !gotDec.Equal(wantJan) {
		t.Fatalf("daily year rollover: got=%v ok=%v want=%v", gotDec, ok, wantJan)
	}

	// 间隔模式：from + N 分钟
	iv := Task{Name: "巡检", Prompt: "检查", Enabled: true, Kind: ScheduleInterval, IntervalMinutes: 15}
	gotIV, ok := NextRunAt(iv, t1)
	if !ok || !gotIV.Equal(t1.Add(15*time.Minute)) {
		t.Fatalf("interval next run: got=%v ok=%v want=%v", gotIV, ok, t1.Add(15*time.Minute))
	}

	// WasMissedSince：新建于 08:00 的 09:00 每日任务在 08:59 未到期，09:00 与 12:00 已到期；停用恒为 false。
	daily.CreatedAt = time.Date(2026, 5, 1, 8, 0, 0, 0, loc).UnixMilli()
	if WasMissedSince(daily, time.Date(2026, 5, 1, 8, 59, 59, 0, loc)) {
		t.Fatal("daily task should not be missed before 09:00")
	}
	if !WasMissedSince(daily, time.Date(2026, 5, 1, 9, 0, 0, 0, loc)) {
		t.Fatal("daily task should be due at 09:00")
	}
	if !WasMissedSince(daily, time.Date(2026, 5, 1, 14, 0, 0, 0, loc)) {
		t.Fatal("daily task should be missed at 14:00")
	}
	disabledDaily := daily
	disabledDaily.Enabled = false
	if WasMissedSince(disabledDaily, time.Date(2026, 5, 2, 12, 0, 0, 0, loc)) {
		t.Fatal("disabled task must never be missed")
	}

	// 新建于 10:00 的 09:00 每日任务当日 10:05 不应误判错过
	lateDaily := daily
	lateDaily.CreatedAt = time.Date(2026, 5, 1, 10, 0, 0, 0, loc).UnixMilli()
	if WasMissedSince(lateDaily, time.Date(2026, 5, 1, 10, 5, 0, 0, loc)) {
		t.Fatal("task created after 09:00 must not catch up same-day past slot")
	}
	if !WasMissedSince(lateDaily, time.Date(2026, 5, 2, 9, 0, 0, 0, loc)) {
		t.Fatal("task created at 10:00 should be due next day 09:00")
	}

	// ScheduledNextRunAt
	iv.LastRunAt = t1.UnixMilli()
	nextIV, ok := ScheduledNextRunAt(iv, t1.Add(5*time.Minute))
	if !ok || !nextIV.Equal(t1.Add(15*time.Minute)) {
		t.Fatalf("ScheduledNextRunAt interval mismatch: got=%v ok=%v", nextIV, ok)
	}
}

func TestStoreAtomicPersistenceCRUDAndRestartRecovery(t *testing.T) {
	dir := t.TempDir()
	clk := newFakeClock(time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC))

	st, err := NewStoreWithClock(dir, clk.Now)
	if err != nil {
		t.Fatalf("NewStoreWithClock failed: %v", err)
	}
	wantPath := filepath.Join(dir, "plugins", PluginID, "tasks.json")
	if st.Path() != wantPath {
		t.Fatalf("store path mismatch: got=%q want=%q", st.Path(), wantPath)
	}

	created, err := st.Create(Task{
		Name:      "  晨会摘要  ",
		Prompt:    "  汇总昨日提交  ",
		ProjectID: "proj-1",
		CWD:       "/repo/app",
		Enabled:   true,
		Kind:      ScheduleDaily,
		DailyTime: "09:00",
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if created.ID == "" || created.Name != "晨会摘要" || created.Prompt != "汇总昨日提交" || created.LastStatus != StatusIdle {
		t.Fatalf("unexpected created task: %+v", created)
	}

	// 检查磁盘仅存在 tasks.json，无残留临时文件。
	entries, err := os.ReadDir(filepath.Dir(wantPath))
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "tasks.json" {
		t.Fatalf("expected atomic single tasks.json file, got %v", entries)
	}

	// 记录一次失败运行，随后 Update 可编辑字段不得覆盖运行态与 UnseenFailure。
	clk.Advance(time.Hour)
	if _, err := st.RecordRunStarted(created.ID, "sess-1", clk.Now()); err != nil {
		t.Fatalf("RecordRunStarted failed: %v", err)
	}
	clk.Advance(time.Minute)
	if _, ok, err := st.RecordTurnFinished("sess-1", true, "network error", clk.Now()); err != nil || !ok {
		t.Fatalf("RecordTurnFinished failed: ok=%v err=%v", ok, err)
	}
	updated, err := st.Update(Task{
		ID:              created.ID,
		Name:            "每半小时巡检",
		Prompt:          "运行健康检查",
		ProjectID:       "proj-2",
		CWD:             "/repo/ops",
		Enabled:         true,
		Kind:            ScheduleInterval,
		IntervalMinutes: 30,
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if updated.LastSessionID != "sess-1" || updated.LastStatus != StatusFailed || !updated.UnseenFailure || updated.LastError != "network error" {
		t.Fatalf("Update must preserve runtime fields, got %+v", updated)
	}
	if updated.CreatedAt != created.CreatedAt {
		t.Fatalf("Update must preserve CreatedAt: got=%d want=%d", updated.CreatedAt, created.CreatedAt)
	}

	// SetEnabled & 重启恢复。
	if _, err := st.SetEnabled(created.ID, false); err != nil {
		t.Fatalf("SetEnabled failed: %v", err)
	}
	reloaded, err := NewStoreWithClock(dir, clk.Now)
	if err != nil {
		t.Fatalf("reload store failed: %v", err)
	}
	got, ok := reloaded.Get(created.ID)
	if !ok {
		t.Fatalf("reloaded store missing task %s", created.ID)
	}
	if got.Name != "每半小时巡检" || got.Kind != ScheduleInterval || got.IntervalMinutes != 30 || got.Enabled || !got.UnseenFailure || got.LastSessionID != "sess-1" {
		t.Fatalf("reloaded task mismatch: %+v", got)
	}

	// MarkSeen & Delete。
	if _, err := reloaded.MarkSeen(created.ID); err != nil {
		t.Fatalf("MarkSeen failed: %v", err)
	}
	if reloaded.UnseenFailureCount() != 0 {
		t.Fatalf("expected 0 unseen failures after MarkSeen, got %d", reloaded.UnseenFailureCount())
	}
	if err := reloaded.Delete(created.ID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if len(reloaded.List()) != 0 {
		t.Fatalf("expected empty store after Delete, got %+v", reloaded.List())
	}

	// 损坏 JSON 必须显式报错。
	if err := os.WriteFile(wantPath, []byte("{bad json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStoreWithClock(dir, clk.Now); err == nil {
		t.Fatal("expected error for corrupted tasks.json")
	}
}

func TestSchedulerStartupCatchupOnceAndPeriodicTick(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	base := time.Date(2026, 5, 4, 14, 0, 0, 0, loc)
	clk := newFakeClock(base)

	st, err := NewStoreWithClock(t.TempDir(), clk.Now)
	if err != nil {
		t.Fatal(err)
	}

	// 任务 A：每日 09:00，上次运行在 3 天前（错过 3 个周期，但重启后只应补跑一次）。
	taskA, err := st.Create(Task{
		ID:        "task-daily-missed",
		Name:      "每日摘要",
		Prompt:    "汇总进展",
		Enabled:   true,
		Kind:      ScheduleDaily,
		DailyTime: "09:00",
		LastRunAt: time.Date(2026, 5, 1, 9, 0, 0, 0, loc).UnixMilli(),
		CreatedAt: time.Date(2026, 4, 30, 8, 0, 0, 0, loc).UnixMilli(),
	})
	if err != nil {
		t.Fatal(err)
	}
	// 任务 B：每隔 10 分钟，上次运行在 45 分钟前（错过 4 个周期，只补跑一次）。
	taskB, err := st.Create(Task{
		ID:              "task-iv-missed",
		Name:            "巡检",
		Prompt:          "检查构建",
		Enabled:         true,
		Kind:            ScheduleInterval,
		IntervalMinutes: 10,
		LastRunAt:       base.Add(-45 * time.Minute).UnixMilli(),
		CreatedAt:       base.Add(-2 * time.Hour).UnixMilli(),
	})
	if err != nil {
		t.Fatal(err)
	}
	// 任务 C：已停用但过期，绝不触发。
	if _, err := st.Create(Task{
		ID:              "task-disabled",
		Name:            "已停用",
		Prompt:          "不应运行",
		Enabled:         false,
		Kind:            ScheduleInterval,
		IntervalMinutes: 5,
		LastRunAt:       base.Add(-time.Hour).UnixMilli(),
		CreatedAt:       base.Add(-2 * time.Hour).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	// 任务 D：每隔 30 分钟，5 分钟前刚跑过，启动时尚未到期。
	taskD, err := st.Create(Task{
		ID:              "task-future",
		Name:            "未来任务",
		Prompt:          "稍后运行",
		Enabled:         true,
		Kind:            ScheduleInterval,
		IntervalMinutes: 30,
		LastRunAt:       base.Add(-5 * time.Minute).UnixMilli(),
		CreatedAt:       base.Add(-time.Hour).UnixMilli(),
	})
	if err != nil {
		t.Fatal(err)
	}

	host := newMockHost()
	tickCh := make(chan time.Time, 4)
	checkedCh := make(chan int, 8)
	var capturedTimer *fakeTimer

	sched := NewScheduler(st, host, Options{
		Clock: clk.Now,
		AfterFunc: func(d time.Duration, fn func()) TimerStopper {
			capturedTimer = &fakeTimer{delay: d, fn: fn}
			return capturedTimer
		},
		TickCh: tickCh,
		OnCheckDone: func(triggered int) {
			checkedCh <- triggered
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sched.Start(ctx)
	defer sched.Stop()

	if capturedTimer == nil || capturedTimer.delay != DefaultStartupCatchupDelay {
		t.Fatalf("expected startup catchup timer of %v, got %+v", DefaultStartupCatchupDelay, capturedTimer)
	}

	// 启动 5s 宽限期前不应抢跑。
	if len(host.LaunchedIDs()) != 0 {
		t.Fatalf("expected 0 launches before startup catchup, got %v", host.LaunchedIDs())
	}

	// 推进时钟 5s 并触发首次启动补跑。
	clk.Advance(DefaultStartupCatchupDelay)
	capturedTimer.Fire()
	if n := <-checkedCh; n != 2 {
		t.Fatalf("expected exactly 2 catchup launches (A & B once each), got %d (%v)", n, host.LaunchedIDs())
	}
	gotLaunched := host.LaunchedIDs()
	if len(gotLaunched) != 2 || gotLaunched[0] != taskA.ID || gotLaunched[1] != taskB.ID {
		t.Fatalf("unexpected catchup launch order: %v", gotLaunched)
	}

	// 将 A 与 B 标为空闲，再推进 1 分钟触发周期 tick：不得重复爆发补跑！
	aNow, _ := st.Get(taskA.ID)
	bNow, _ := st.Get(taskB.ID)
	host.SetSessionRunning(aNow.LastSessionID, false)
	host.SetSessionRunning(bNow.LastSessionID, false)

	clk.Advance(time.Minute)
	tickCh <- clk.Now()
	if n := <-checkedCh; n != 0 {
		t.Fatalf("expected 0 launches 1m after catchup, got %d (%v)", n, host.LaunchedIDs())
	}

	// 推进 9 分钟（距补跑满 10 分钟），仅 B 再次触发。
	clk.Advance(9 * time.Minute)
	tickCh <- clk.Now()
	if n := <-checkedCh; n != 1 {
		t.Fatalf("expected 1 launch for interval task B, got %d (%v)", n, host.LaunchedIDs())
	}
	b2, _ := st.Get(taskB.ID)
	host.SetSessionRunning(b2.LastSessionID, false)

	// 再推进 15 分钟（总计距 base 25m+5s，D 距上次运行满 30m+5s，B 满 15m），B 和 D 触发。
	clk.Advance(15 * time.Minute)
	tickCh <- clk.Now()
	if n := <-checkedCh; n != 2 {
		t.Fatalf("expected 2 launches (B & D), got %d (%v)", n, host.LaunchedIDs())
	}
	ids := host.LaunchedIDs()
	if ids[len(ids)-1] != taskD.ID {
		t.Fatalf("expected taskD in last tick launches, got %v", ids)
	}
}

func TestSchedulerNoOverlapGuardAndRunNow(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC))
	st, err := NewStoreWithClock(t.TempDir(), clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.Create(Task{
		Name:            "长耗时巡检",
		Prompt:          "执行测试",
		Enabled:         true,
		Kind:            ScheduleInterval,
		IntervalMinutes: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	host := newMockHost()
	sched := NewScheduler(st, host, Options{Clock: clk.Now})

	// 第一次手动运行成功，会话 sess-1 处于运行中。
	ran, err := sched.RunNow(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("first RunNow failed: %v", err)
	}
	if ran.LastSessionID != "sess-1" || ran.LastStatus != StatusRunning {
		t.Fatalf("unexpected task after RunNow: %+v", ran)
	}
	firstRunAt := ran.LastRunAt

	// 上次会话仍未空闲：到点 CheckDue 必须跳过且不改写 LastRunAt。
	clk.Advance(10 * time.Minute)
	if n := sched.CheckDue(context.Background()); n != 0 {
		t.Fatalf("expected CheckDue skip while session active, got %d", n)
	}
	afterSkip, _ := st.Get(task.ID)
	if afterSkip.LastRunAt != firstRunAt || afterSkip.LastSessionID != "sess-1" {
		t.Fatalf("skip must not mutate LastRunAt/LastSessionID: %+v", afterSkip)
	}

	// 手动 RunNow 同样尊重不叠跑守卫。
	if _, err := sched.RunNow(context.Background(), task.ID); !errors.Is(err, ErrTaskAlreadyRunning) {
		t.Fatalf("expected ErrTaskAlreadyRunning during overlap, got %v", err)
	}

	// 会话结束并转闲后，RunNow 可正常启动新会话 sess-2。
	host.SetSessionRunning("sess-1", false)
	doneTask, matched, err := sched.OnTurnFinished("sess-1", false, "")
	if err != nil || !matched || doneTask.LastStatus != StatusDone || doneTask.UnseenFailure {
		t.Fatalf("OnTurnFinished success mismatch: task=%+v matched=%v err=%v", doneTask, matched, err)
	}

	ran2, err := sched.RunNow(context.Background(), task.ID)
	if err != nil || ran2.LastSessionID != "sess-2" {
		t.Fatalf("second RunNow after idle failed: task=%+v err=%v", ran2, err)
	}
}

func TestSchedulerTurnFailureUnseenMarkSeenAndSessionDeleted(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC))
	st, err := NewStoreWithClock(t.TempDir(), clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.Create(Task{
		Name:            "发布校验",
		Prompt:          "检查发布包",
		Enabled:         true,
		Kind:            ScheduleInterval,
		IntervalMinutes: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	host := newMockHost()
	sched := NewScheduler(st, host, Options{Clock: clk.Now})

	ran, err := sched.RunNow(context.Background(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	host.SetSessionRunning(ran.LastSessionID, false)

	// 会话失败回调：点亮 UnseenFailure 并记录错误文本。
	failedTask, matched, err := sched.OnTurnFinished(ran.LastSessionID, true, "upstream 502 timeout")
	if err != nil || !matched {
		t.Fatalf("OnTurnFinished failure mismatch: matched=%v err=%v", matched, err)
	}
	if failedTask.LastStatus != StatusFailed || !failedTask.UnseenFailure || failedTask.LastError != "upstream 502 timeout" {
		t.Fatalf("unexpected failed task state: %+v", failedTask)
	}
	if st.UnseenFailureCount() != 1 || len(st.UnseenFailures()) != 1 {
		t.Fatalf("expected 1 unseen failure, got count=%d list=%v", st.UnseenFailureCount(), st.UnseenFailures())
	}

	// 标为已看后：未看计数归零，但最近失败状态与错误原文保留供卡片展示。
	seenTask, err := st.MarkSeen(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if seenTask.UnseenFailure || seenTask.LastStatus != StatusFailed || seenTask.LastError != "upstream 502 timeout" {
		t.Fatalf("MarkSeen should clear unseen flag while keeping status/error: %+v", seenTask)
	}

	// 启动新一轮 sess-2，随后删除旧 sess-1 不影响 sess-2；删除 sess-2 清空引用并将 running 重置为 idle。
	ran2, err := sched.RunNow(context.Background(), task.ID)
	if err != nil || ran2.LastSessionID != "sess-2" {
		t.Fatalf("expected sess-2, got %+v err=%v", ran2, err)
	}
	if n, err := sched.OnSessionDeleted("sess-1"); err != nil || n != 0 {
		t.Fatalf("deleting stale session must not touch active ref: n=%d err=%v", n, err)
	}
	if _, matched, err := sched.OnTurnFinished("sess-1", true, "late stale fail"); err != nil || matched {
		t.Fatalf("stale OnTurnFinished must be ignored: matched=%v err=%v", matched, err)
	}
	if n, err := sched.OnSessionDeleted("sess-2"); err != nil || n != 1 {
		t.Fatalf("OnSessionDeleted(sess-2) mismatch: n=%d err=%v", n, err)
	}
	afterDel, _ := st.Get(task.ID)
	if afterDel.LastSessionID != "" || afterDel.LastStatus != StatusIdle {
		t.Fatalf("expected cleared LastSessionID & idle after deleting running session, got %+v", afterDel)
	}

	// LaunchTask 报错时同样记录失败与未查看标记。
	host.SetLaunchErr(errors.New("no available model"))
	if _, err := sched.RunNow(context.Background(), task.ID); err == nil || !strings.Contains(err.Error(), "no available model") {
		t.Fatalf("expected launch error, got %v", err)
	}
	afterLaunchErr, _ := st.Get(task.ID)
	if afterLaunchErr.LastStatus != StatusFailed || !afterLaunchErr.UnseenFailure || !strings.Contains(afterLaunchErr.LastError, "no available model") {
		t.Fatalf("launch error should mark failed + unseen: %+v", afterLaunchErr)
	}
}

func TestSchedulerContextCancelZeroLeakAndConcurrency(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC))
	st, err := NewStoreWithClock(t.TempDir(), clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.Create(Task{
		Name:            "并发测试任务",
		Prompt:          "检查状态",
		Enabled:         true,
		Kind:            ScheduleInterval,
		IntervalMinutes: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	host := newMockHost()
	var captured *fakeTimer
	sched := NewScheduler(st, host, Options{
		Clock: clk.Now,
		AfterFunc: func(d time.Duration, fn func()) TimerStopper {
			captured = &fakeTimer{delay: d, fn: fn}
			return captured
		},
		TickCh: make(chan time.Time),
	})

	ctx, cancel := context.WithCancel(context.Background())
	sched.Start(ctx)
	if !sched.IsRunning() {
		t.Fatal("scheduler should report running after Start")
	}
	// 重复 Start 必须幂等。
	sched.Start(ctx)

	// 取消父 ctx 后协程应立即回收且启动定时器被停止。
	cancel()
	sched.Wait()
	if sched.IsRunning() {
		t.Fatal("scheduler must not remain running after context cancel")
	}
	if captured == nil || !captured.Stopped() {
		t.Fatal("startup timer must be stopped on shutdown")
	}
	// 重复 Stop 必须安全幂等。
	sched.Stop()

	// 并发竞态验证（-race）。
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				clk.Advance(time.Minute)
				_ = sched.CheckDue(context.Background())
				if ran, err := sched.RunNow(context.Background(), task.ID); err == nil {
					host.SetSessionRunning(ran.LastSessionID, false)
					_, _, _ = sched.OnTurnFinished(ran.LastSessionID, j%2 == 0, "transient err")
				}
				_, _ = st.MarkSeen(task.ID)
				_ = st.List()
				_ = st.UnseenFailureCount()
				if j%5 == 0 {
					_, _ = sched.OnSessionDeleted(fmt.Sprintf("sess-%d", worker))
				}
			}
		}(i)
	}
	wg.Wait()
}
