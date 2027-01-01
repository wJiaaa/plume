// alarms_notifications_test.go 验证宿主通用持久化闹钟引擎（alarms.manage）、通用顶栏通知注册表（ui.notifications），
// 以及按需唤醒（alarm.fired / notification.clicked / owned 会话 turn.finished）完整闭环。
package pluginruntime

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/host/uibatch"
	"plume/internal/plugin/runtime/capext"
)

type testManualClock struct {
	mu  sync.RWMutex
	now time.Time
}

func newTestManualClock(t time.Time) *testManualClock {
	return &testManualClock{now: t}
}

func (c *testManualClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

func (c *testManualClock) Set(t time.Time) {
	c.mu.Lock()
	c.now = t
	c.mu.Unlock()
}

func (c *testManualClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func (c *testManualClock) AfterFunc(d time.Duration, fn func()) uibatch.Stoppable {
	return time.AfterFunc(d, fn)
}

func TestAlarmManagerPersistenceScheduleMisfireAndSingleFlight(t *testing.T) {
	dataDir := t.TempDir()
	base := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	clk := newTestManualClock(base)

	var mu sync.Mutex
	var fired []string
	var firedPayloads []pluginapi.AlarmFiredPayload
	enabled := map[string]bool{"com.demo.alpha": true, "com.demo.beta": true}

	mgr := NewAlarmManager(AlarmManagerOptions{
		DataDir:             dataDir,
		Clock:               clk.Now,
		TickInterval:        15 * time.Second,
		StartupCatchupDelay: -1,
		IsPluginEnabled: func(pid string) bool {
			mu.Lock()
			defer mu.Unlock()
			return enabled[pid]
		},
		OnFire: func(_ context.Context, pid string, p pluginapi.AlarmFiredPayload) error {
			mu.Lock()
			fired = append(fired, pid+"/"+p.AlarmID)
			firedPayloads = append(firedPayloads, p)
			mu.Unlock()
			return nil
		},
	})
	defer mgr.Close()

	// 1. 注册 interval、daily 与 once 三种闹钟，并验证命名空间隔离与下次触发时刻。
	setInt, err := mgr.SetAlarm("com.demo.alpha", pluginapi.AlarmSpec{
		ID:              "int-1",
		Kind:            pluginapi.AlarmKindInterval,
		IntervalSeconds: 60,
		MisfirePolicy:   pluginapi.AlarmMisfireSkip,
		Payload:         json.RawMessage(`{"tag":"int"}`),
	})
	if err != nil {
		t.Fatalf("SetAlarm interval 失败: %v", err)
	}
	if setInt.Alarm.NextRunAtUnixMs != base.Add(60*time.Second).UnixMilli() {
		t.Fatalf("interval NextRunAtUnixMs 不符: got=%d want=%d", setInt.Alarm.NextRunAtUnixMs, base.Add(60*time.Second).UnixMilli())
	}

	setDaily, err := mgr.SetAlarm("com.demo.alpha", pluginapi.AlarmSpec{
		ID:            "daily-1",
		Kind:          pluginapi.AlarmKindDaily,
		DailyTime:     "09:30",
		MisfirePolicy: pluginapi.AlarmMisfireFireOnce,
	})
	if err != nil {
		t.Fatalf("SetAlarm daily 失败: %v", err)
	}
	wantDaily := time.Date(2026, 12, 21, 9, 30, 0, 0, time.Local).UnixMilli()
	if setDaily.Alarm.NextRunAtUnixMs != wantDaily {
		t.Fatalf("daily NextRunAtUnixMs 应为当日 09:30: got=%d want=%d", setDaily.Alarm.NextRunAtUnixMs, wantDaily)
	}

	if _, err := mgr.SetAlarm("com.demo.beta", pluginapi.AlarmSpec{
		ID:            "once-1",
		Kind:          pluginapi.AlarmKindOnce,
		AtUnixMs:      base.Add(30 * time.Second).UnixMilli(),
		MisfirePolicy: pluginapi.AlarmMisfireFireOnce,
	}); err != nil {
		t.Fatalf("SetAlarm once 失败: %v", err)
	}

	// 命名空间隔离：alpha 无法查看到 beta 的闹钟。
	if got, err := mgr.GetAlarm("com.demo.alpha", "once-1"); err != nil || got.Found {
		t.Fatalf("跨插件 GetAlarm 必须隔离: got=%+v err=%v", got, err)
	}

	// 持久化落盘与重开恢复。
	if _, err := os.Stat(filepath.Join(dataDir, alarmFileName)); err != nil {
		t.Fatalf("plugin-alarms.json 未落盘: %v", err)
	}
	reloaded := NewAlarmManager(AlarmManagerOptions{
		DataDir:             dataDir,
		Clock:               clk.Now,
		TickInterval:        15 * time.Second,
		StartupCatchupDelay: -1,
		IsPluginEnabled: func(pid string) bool {
			mu.Lock()
			defer mu.Unlock()
			return enabled[pid]
		},
		OnFire: func(_ context.Context, pid string, p pluginapi.AlarmFiredPayload) error {
			mu.Lock()
			fired = append(fired, pid+"/"+p.AlarmID)
			firedPayloads = append(firedPayloads, p)
			mu.Unlock()
			return nil
		},
	})
	defer reloaded.Close()

	listAlpha, err := reloaded.ListAlarms("com.demo.alpha")
	if err != nil || len(listAlpha.Alarms) != 2 {
		t.Fatalf("重启后 alpha 应恢复 2 条闹钟: got=%+v err=%v", listAlpha, err)
	}

	// 2. 启动期失火补跑策略：时钟直接跨过 09:40（超过 09:01 int-1、09:30 daily-1、09:00:30 once-1）。
	// int-1(skip) 不触发但推进下次时间；daily-1(fire_once) 与 once-1(fire_once) 触发且 CatchUp=true；once-1 触发后自删。
	clk.Set(time.Date(2026, 12, 21, 9, 40, 0, 0, time.Local))
	n := reloaded.CheckDueNow(context.Background(), true)
	if n != 2 {
		t.Fatalf("失火补跑期望触发 2 条（daily-1 + once-1），实际=%d", n)
	}
	reloaded.wg.Wait()

	mu.Lock()
	if len(fired) != 2 {
		mu.Unlock()
		t.Fatalf("失火补跑实际回调条数=%d，内容=%v", len(fired), fired)
	}
	for _, p := range firedPayloads {
		if !p.CatchUp {
			mu.Unlock()
			t.Fatalf("失火补跑载荷应标记 CatchUp=true: %+v", p)
		}
		if p.AlarmID == "int-1" {
			mu.Unlock()
			t.Fatalf("MisfirePolicy=skip 的 int-1 不应在失火补跑期触发")
		}
	}
	mu.Unlock()

	if onceRec, err := reloaded.GetAlarm("com.demo.beta", "once-1"); err != nil || onceRec.Found {
		t.Fatalf("once 闹钟触发后必须自动清除: got=%+v err=%v", onceRec, err)
	}
	if intRec, err := reloaded.GetAlarm("com.demo.alpha", "int-1"); err != nil || !intRec.Found || intRec.Alarm.NextRunAtUnixMs <= clk.Now().UnixMilli() {
		t.Fatalf("skip 失火闹钟应顺延至未来: got=%+v err=%v", intRec, err)
	}
	if dailyRec, err := reloaded.GetAlarm("com.demo.alpha", "daily-1"); err != nil || !dailyRec.Found {
		t.Fatalf("daily 闹钟触发后应保留并滚至次日: got=%+v err=%v", dailyRec, err)
	} else {
		wantTomorrow := time.Date(2026, 12, 22, 9, 30, 0, 0, time.Local).UnixMilli()
		if dailyRec.Alarm.NextRunAtUnixMs != wantTomorrow {
			t.Fatalf("daily 次日时刻不符: got=%d want=%d", dailyRec.Alarm.NextRunAtUnixMs, wantTomorrow)
		}
	}

	// 3. 停用插件不触发且不删配置；单飞锁阻止同闹钟并发叠跑。
	mu.Lock()
	enabled["com.demo.alpha"] = false
	mu.Unlock()
	clk.Advance(2 * time.Minute)
	if got := reloaded.CheckDueNow(context.Background(), false); got != 0 {
		t.Fatalf("停用插件的到期闹钟不可触发，got=%d", got)
	}

	mu.Lock()
	enabled["com.demo.alpha"] = true
	mu.Unlock()

	enterCh := make(chan struct{}, 2)
	releaseCh := make(chan struct{})
	var overlapCount atomic.Int32
	sfMgr := NewAlarmManager(AlarmManagerOptions{
		DataDir:             t.TempDir(),
		Clock:               clk.Now,
		TickInterval:        15 * time.Second,
		StartupCatchupDelay: -1,
		OnFire: func(_ context.Context, _ string, _ pluginapi.AlarmFiredPayload) error {
			overlapCount.Add(1)
			enterCh <- struct{}{}
			<-releaseCh
			return nil
		},
	})
	defer sfMgr.Close()
	if _, err := sfMgr.SetAlarm("com.demo.sf", pluginapi.AlarmSpec{
		ID:              "sf-1",
		Kind:            pluginapi.AlarmKindInterval,
		IntervalSeconds: 60,
		MisfirePolicy:   pluginapi.AlarmMisfireFireOnce,
	}); err != nil {
		t.Fatalf("SetAlarm sf-1 失败: %v", err)
	}
	clk.Advance(61 * time.Second)
	if got := sfMgr.CheckDueNow(context.Background(), false); got != 1 {
		t.Fatalf("首次到期应触发 1 次，got=%d", got)
	}
	<-enterCh
	// 推进时钟再次到期，但首次仍在执行中，单飞锁必须拦截叠跑。
	clk.Advance(61 * time.Second)
	if got := sfMgr.CheckDueNow(context.Background(), false); got != 0 {
		t.Fatalf("同闹钟在途期间绝不可叠跑，got=%d", got)
	}
	close(releaseCh)
	sfMgr.wg.Wait()
	if overlapCount.Load() != 1 {
		t.Fatalf("单飞校验失败: overlapCount=%d", overlapCount.Load())
	}

	// 4. ClearAlarms（单条 / 全部）与 PrunePlugins 卸载清理。
	if resp, err := reloaded.ClearAlarms("com.demo.alpha", "int-1", false); err != nil || resp.Removed != 1 {
		t.Fatalf("单条删除 int-1 失败: resp=%+v err=%v", resp, err)
	}
	reloaded.PrunePlugins(map[string]struct{}{"com.demo.other": {}})
	if afterPrune, err := reloaded.ListAlarms("com.demo.alpha"); err != nil || len(afterPrune.Alarms) != 0 {
		t.Fatalf("PrunePlugins 应清理未登记插件残留闹钟: got=%+v err=%v", afterPrune, err)
	}
}

func TestNotificationManagerPersistenceTransientAndSnapshot(t *testing.T) {
	dataDir := t.TempDir()
	mgr := NewNotificationManager(dataDir)

	var changeHits atomic.Int32
	mgr.SetChangedCallback(func() { changeHits.Add(1) })

	// 1. 持久通知写入、回调触发与磁盘落盘（含 Priority>10 自动裁剪至上限 10）。
	upResp, err := mgr.UpsertNotification("com.plumeai.scheduled", pluginapi.NotificationSpec{
		ID:         "task-fail-1",
		Title:      "每日巡检",
		Status:     "上次运行失败",
		Tone:       pluginapi.NotificationToneDanger,
		Unread:     true,
		Priority:   20,
		SessionID:  "sess-1",
		PageSlotID: "scheduled",
		ActionID:   "open_failed",
	})
	if err != nil {
		t.Fatalf("UpsertNotification 失败: %v", err)
	}
	if upResp.Notification.Priority != 10 {
		t.Fatalf("Priority 超出上限 10 应自动裁剪为 10，got=%d", upResp.Notification.Priority)
	}
	if changeHits.Load() != 1 {
		t.Fatalf("UpsertNotification 应触发变更回调 1 次，got=%d", changeHits.Load())
	}

	// 2. 临时运行期通知（如待审批任务，persist=false）进入内存快照且不落盘，重复相同内容不重复刷回调。
	opsSpecs := []pluginapi.NotificationSpec{{
		ID:             "approval-1",
		Title:          "运维待审批",
		Status:         "prod-web",
		Tone:           pluginapi.NotificationToneWarning,
		Unread:         true,
		Priority:       1,
		SessionID:      "sess-ops",
		PageSlotID:     "ops",
		AutoReadOnPage: true,
	}}
	mgr.ReplacePluginNotifications("com.example.ops", opsSpecs, false)
	if changeHits.Load() != 2 {
		t.Fatalf("首次 ReplacePluginNotifications 应触发变更回调，got=%d", changeHits.Load())
	}
	mgr.ReplacePluginNotifications("com.example.ops", opsSpecs, false)
	if changeHits.Load() != 2 {
		t.Fatalf("相同集合 ReplacePluginNotifications 不应重复触发回调，got=%d", changeHits.Load())
	}

	// 3. SnapshotEnabled 按 Priority 升序排列并过滤停用插件。
	snap := mgr.SnapshotEnabled(func(pid string) bool { return true })
	if len(snap) != 2 || snap[0].PluginID != "com.example.ops" || snap[1].PluginID != "com.plumeai.scheduled" {
		t.Fatalf("SnapshotEnabled 排序不符: %+v", snap)
	}
	filtered := mgr.SnapshotEnabled(func(pid string) bool { return pid != "com.example.ops" })
	if len(filtered) != 1 || filtered[0].PluginID != "com.plumeai.scheduled" {
		t.Fatalf("SnapshotEnabled 未过滤停用插件: %+v", filtered)
	}

	// 4. 重开磁盘加载：持久通知完整恢复，临时通知（com.example.ops）绝不落盘残留。
	reloaded := NewNotificationManager(dataDir)
	reloadedSnap := reloaded.SnapshotEnabled(nil)
	if len(reloadedSnap) != 1 || reloadedSnap[0].PluginID != "com.plumeai.scheduled" || reloadedSnap[0].Spec.ID != "task-fail-1" {
		t.Fatalf("重启后应仅恢复持久通知、绝不残留临时通知: %+v", reloadedSnap)
	}

	// 5. RemoveNotification 与 ClearNotifications 生效并写盘。
	if rm, err := reloaded.RemoveNotification("com.plumeai.scheduled", "task-fail-1"); err != nil || rm.Removed != 1 {
		t.Fatalf("RemoveNotification 失败: rm=%+v err=%v", rm, err)
	}
	if _, err := reloaded.UpsertNotification("com.plumeai.scheduled", pluginapi.NotificationSpec{
		ID: "n-a", Title: "A", Tone: pluginapi.NotificationToneInfo,
	}); err != nil {
		t.Fatalf("Upsert n-a 失败: %v", err)
	}
	if cl, err := reloaded.ClearNotifications("com.plumeai.scheduled"); err != nil || cl.Removed != 1 {
		t.Fatalf("ClearNotifications 失败: cl=%+v err=%v", cl, err)
	}
	reloaded2 := NewNotificationManager(dataDir)
	if len(reloaded2.SnapshotEnabled(nil)) != 0 {
		t.Fatalf("ClearNotifications 后重启应为空: %+v", reloaded2.SnapshotEnabled(nil))
	}
}

func TestRuntimeGenericPrimitivesAlarmAndOwnerWake(t *testing.T) {
	dataDir := t.TempDir()
	base := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	clk := newTestManualClock(base)

	rt := NewWithConfig(pluginhost.Config{
		DataDir: dataDir,
		Clock:   clk,
		HostAPI: pluginapi.HostAPIRange,
	}, func(fn func()) {
		if fn != nil {
			fn()
		}
	})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = rt.Close(ctx)
	}()

	rt.BindExtendedCapabilities(capext.Deps{})
	rt.sessions.mu.Lock()
	rt.sessions.sessionOwnerFn = func(_ context.Context, sid string) string {
		if sid == "sess-owned-by-watcher" {
			return "com.demo.owner-watcher"
		}
		return ""
	}
	rt.sessions.mu.Unlock()

	alarmFiredCh := make(chan pluginapi.AlarmFiredPayload, 2)
	turnErrCh := make(chan pluginapi.HookEvent, 2)
	notifClickCh := make(chan pluginapi.NotificationClickedPayload, 2)

	// 插件 A：按需激活，响应 alarm.fired 后直接经能力网关调用 alarms.manage/list + ui.notifications/upsert。
	if err := rt.RegisterTestInProcessPlugin(TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.demo.alarm-runner",
			Version:         "1.0.0",
			DisplayName:     "Alarm Runner",
			Description:     "验证通用闹钟按需唤醒",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapAlarmsManage},
				{Name: pluginapi.CapUINotifications},
			},
			Callbacks: []pluginapi.HostCallback{
				pluginapi.CallbackAlarmFired,
			},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: "com.demo.alarm-runner", Version: "1.0.0", API: pluginapi.V2_15Range})
			_ = srv.OnAlarm(func(hctx context.Context, p pluginapi.AlarmFiredPayload, host *pluginsdk.Host) error {
				if _, err := host.Alarms().List(hctx); err != nil {
					return err
				}
				if _, err := host.Notifications().Upsert(hctx, pluginapi.NotificationSpec{
					ID:       "fired-" + p.AlarmID,
					Title:    "闹钟已触发",
					Status:   p.AlarmID,
					Tone:     pluginapi.NotificationToneInfo,
					Unread:   true,
					Priority: 15,
					ActionID: "ack",
				}); err != nil {
					return err
				}
				alarmFiredCh <- p
				return nil
			})
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册 alarm-runner 失败: %v", err)
	}

	// 插件 B：按需激活，仅应在其归属会话的 turn.finished 或 notification.clicked 时被唤醒，普通用户会话绝不唤醒。
	if err := rt.RegisterTestInProcessPlugin(TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.demo.owner-watcher",
			Version:         "1.0.0",
			DisplayName:     "Owner Watcher",
			Description:     "验证 owned 会话事件与通知点击按需唤醒",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapUINotifications},
			},
			Callbacks: []pluginapi.HostCallback{
				pluginapi.CallbackNotificationClicked,
			},
			Events: []pluginapi.EventHook{
				pluginapi.EventTurnFinished,
			},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: "com.demo.owner-watcher", Version: "1.0.0", API: pluginapi.V2_15Range})
			_ = srv.OnHook(string(pluginapi.EventTurnFinished), func(_ context.Context, ev pluginapi.HookEvent) error {
				turnErrCh <- ev
				return nil
			})
			_ = srv.OnNotificationClicked(func(_ context.Context, p pluginapi.NotificationClickedPayload, _ *pluginsdk.Host) error {
				notifClickCh <- p
				return nil
			})
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册 owner-watcher 失败: %v", err)
	}

	ctx := context.Background()
	if err := rt.RefreshAndSync(ctx); err != nil {
		t.Fatalf("RefreshAndSync 失败: %v", err)
	}

	// 确认两个 onDemand 插件冷启动初始态均未唤醒。
	if gen := rt.InstanceGen("com.demo.alarm-runner"); gen != 0 {
		t.Fatalf("onDemand 插件 alarm-runner 初始不应唤醒，gen=%d", gen)
	}
	if gen := rt.InstanceGen("com.demo.owner-watcher"); gen != 0 {
		t.Fatalf("onDemand 插件 owner-watcher 初始不应唤醒，gen=%d", gen)
	}

	// 1. 预置一条持久闹钟并推进时钟到期 -> 宿主自动按需唤醒 alarm-runner 并投递 alarm.fired。
	if _, err := rt.Alarms().SetAlarm("com.demo.alarm-runner", pluginapi.AlarmSpec{
		ID:              "wake-me",
		Kind:            pluginapi.AlarmKindInterval,
		IntervalSeconds: 60,
		MisfirePolicy:   pluginapi.AlarmMisfireFireOnce,
		Payload:         json.RawMessage(`{"job":"digest"}`),
	}); err != nil {
		t.Fatalf("SetAlarm 失败: %v", err)
	}
	clk.Advance(61 * time.Second)
	if n := rt.Alarms().CheckDueNow(ctx, false); n != 1 {
		t.Fatalf("到期闹钟应触发 1 次，got=%d", n)
	}
	select {
	case got := <-alarmFiredCh:
		if got.AlarmID != "wake-me" || string(got.Payload) != `{"job":"digest"}` {
			t.Fatalf("alarm.fired 载荷异常: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待 alarm.fired 按需唤醒超时")
	}
	snap := rt.Notifications().SnapshotEnabled(rt.IsPluginEnabled)
	if len(snap) != 1 || snap[0].PluginID != "com.demo.alarm-runner" || snap[0].Spec.ID != "fired-wake-me" {
		t.Fatalf("alarm-runner 通过 ui.notifications/upsert 发布的通知未入表: %+v", snap)
	}

	// 2. 普通用户会话（Owner==""）的 turn.finished 绝不唤醒休眠态 owner-watcher。
	rt.PublishLifecycle(ctx, pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		SessionID: "sess-normal-user",
		TurnID:    "turn-u1",
		Outcome:   pluginapi.OutcomeCompleted,
	})
	if gen := rt.InstanceGen("com.demo.owner-watcher"); gen != 0 {
		t.Fatalf("普通用户会话的 turn.finished 不得唤醒休眠态 onDemand 插件，gen=%d", gen)
	}

	// 3. 归属 owner-watcher 的会话失败结束 -> 自动按需唤醒并透传 Error 摘要。
	rt.PublishLifecycle(ctx, pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		SessionID: "sess-owned-by-watcher",
		TurnID:    "turn-o1",
		Outcome:   pluginapi.OutcomeFailed,
		Error:     "upstream 429 rate limited",
	})
	select {
	case ev := <-turnErrCh:
		if ev.SessionID != "sess-owned-by-watcher" || ev.Outcome != pluginapi.OutcomeFailed || ev.Error != "upstream 429 rate limited" {
			t.Fatalf("owned 会话 turn.finished 载荷异常: %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待 owned 会话 turn.finished 按需唤醒超时")
	}

	// 4. 通知点击回派 -> 投递 notification.clicked。
	rt.DispatchNotificationClick("com.demo.owner-watcher", pluginapi.NotificationClickedPayload{
		NotificationID: "n-click-1",
		ActionID:       "inspect_failure",
		SessionID:      "sess-owned-by-watcher",
		Payload:        json.RawMessage(`{"retry":true}`),
	})
	select {
	case got := <-notifClickCh:
		if got.NotificationID != "n-click-1" || got.ActionID != "inspect_failure" || got.SessionID != "sess-owned-by-watcher" {
			t.Fatalf("notification.clicked 载荷异常: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待 notification.clicked 投递超时")
	}
}

func TestAlarmManagerCheckDueNowCloseConcurrency(t *testing.T) {
	base := time.Date(2026, 12, 22, 10, 0, 0, 0, time.Local)
	for range 64 {
		var fired atomic.Int32
		mgr := NewAlarmManager(AlarmManagerOptions{
			Clock:               func() time.Time { return base.Add(time.Minute) },
			TickInterval:        time.Second,
			StartupCatchupDelay: -1,
			OnFire: func(_ context.Context, _ string, _ pluginapi.AlarmFiredPayload) error {
				fired.Add(1)
				return nil
			},
		})
		if _, err := mgr.SetAlarm("com.demo.race", pluginapi.AlarmSpec{
			ID:            "once-1",
			Kind:          pluginapi.AlarmKindOnce,
			AtUnixMs:      base.UnixMilli(),
			MisfirePolicy: pluginapi.AlarmMisfireFireOnce,
		}); err != nil {
			t.Fatalf("SetAlarm 失败: %v", err)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			mgr.CheckDueNow(context.Background(), false)
		}()
		go func() {
			defer wg.Done()
			mgr.Close()
		}()
		wg.Wait()
	}
}
