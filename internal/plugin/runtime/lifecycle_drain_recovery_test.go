// lifecycle_drain_recovery_test.go 验证插件运行时生命周期、归属与排空核心行为：
// 1) 持久化 Owner 与非归属创建者/通知发布者唤醒彻底解耦；
// 2) sessions.write/delete 删前快照保真并在删库后正确授权与唤醒；
// 3) 闹钟待确认状态持久化与失败重启幂等重试；
// 4) DeliverRecoveredTurn 多订阅者部分成功与 scope=owned 过滤；
// 5) Runtime.Close 严格 4 步排空（app.quitting 内写 KV 不死锁、不冷启动休眠插件、关闭后零回调）。
package pluginruntime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	"plume/internal/core/session"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/runtime/capext"
)

func TestOwnedSplitPreDeleteSnapshotAndCreatorWake(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	rt := NewWithConfig(pluginhost.Config{DataDir: dataDir, HostAPI: pluginapi.HostAPIRange}, nil)
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = rt.Close(cctx)
	})

	creatorTurnCh := make(chan pluginapi.HookEvent, 4)
	creatorWSCh := make(chan pluginapi.HookEvent, 4)
	creatorDelCh := make(chan pluginapi.HookEvent, 4)
	ownerDelCh := make(chan pluginapi.HookEvent, 4)

	var creatorHostMu sync.Mutex
	var creatorHost *pluginsdk.Host
	var ownerHostMu sync.Mutex
	var ownerHost *pluginsdk.Host

	// 插件 A：拥有 sessions.read(scope=owned) + sessions.write；创建非 Owned 顶层会话，应能收到 turn.finished 唤醒，
	// 但绝不可凭 CreatorPluginID 获得该非归属会话的 workspace_changed 或 deleted.cwd。
	if err := rt.RegisterTestInProcessPlugin(TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.stage1.creator",
			Version:         "1.0.0",
			DisplayName:     "Creator",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapSessionsRead, Scope: "owned"},
				{Name: pluginapi.CapSessionsWrite},
			},
			Events: []pluginapi.EventHook{
				pluginapi.EventTurnFinished,
				pluginapi.EventSessionWorkspaceChanged,
				pluginapi.EventSessionDeleted,
			},
		},
		RunStream: func(rctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: "com.stage1.creator", Version: "1.0.0", API: pluginapi.V2_15Range})
			_ = srv.OnStarted(func(_ context.Context, h *pluginsdk.Host) {
				creatorHostMu.Lock()
				creatorHost = h
				creatorHostMu.Unlock()
			})
			_ = srv.OnHook(string(pluginapi.EventTurnFinished), func(_ context.Context, ev pluginapi.HookEvent) error {
				creatorTurnCh <- ev
				return nil
			})
			_ = srv.OnHook(string(pluginapi.EventSessionWorkspaceChanged), func(_ context.Context, ev pluginapi.HookEvent) error {
				creatorWSCh <- ev
				return nil
			})
			_ = srv.OnHook(string(pluginapi.EventSessionDeleted), func(_ context.Context, ev pluginapi.HookEvent) error {
				creatorDelCh <- ev
				return nil
			})
			return srv.RunStream(rctx, r, w)
		},
	}); err != nil {
		t.Fatalf("register creator: %v", err)
	}

	// 插件 B：拥有 sessions.read(scope=owned) + sessions.write；创建 Owned=true 会话后删库，
	// 验证删库后异步 PublishSessionDeleted 仍保留删前 Owner 与 CWD 快照。
	if err := rt.RegisterTestInProcessPlugin(TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.stage1.owner",
			Version:         "1.0.0",
			DisplayName:     "Owner",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapSessionsRead, Scope: "owned"},
				{Name: pluginapi.CapSessionsWrite},
			},
			Events: []pluginapi.EventHook{
				pluginapi.EventSessionDeleted,
			},
		},
		RunStream: func(rctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: "com.stage1.owner", Version: "1.0.0", API: pluginapi.V2_15Range})
			_ = srv.OnStarted(func(_ context.Context, h *pluginsdk.Host) {
				ownerHostMu.Lock()
				ownerHost = h
				ownerHostMu.Unlock()
			})
			_ = srv.OnHook(string(pluginapi.EventSessionDeleted), func(_ context.Context, ev pluginapi.HookEvent) error {
				ownerDelCh <- ev
				return nil
			})
			return srv.RunStream(rctx, r, w)
		},
	}); err != nil {
		t.Fatalf("register owner: %v", err)
	}

	var deletedWriteCh = make(chan capext.SessionWrite, 4)
	rt.BindExtendedCapabilities(capext.Deps{
		Store: store,
		OnSessionWrite: func(change capext.SessionWrite) {
			if len(change.DeletedIDs) > 0 {
				deletedWriteCh <- change
			}
		},
	})
	if err := rt.RefreshAndSync(ctx); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}
	rt.Host().StartAutoPlugins(ctx)
	rt.Host().WaitAutoPlugins(ctx)

	waitHost := func(mu *sync.Mutex, hp **pluginsdk.Host) *pluginsdk.Host {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			mu.Lock()
			h := *hp
			mu.Unlock()
			if h != nil {
				return h
			}
			select {
			case <-deadline:
				t.Fatal("timed out waiting for plugin OnStarted")
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	ch := waitHost(&creatorHostMu, &creatorHost)
	oh := waitHost(&ownerHostMu, &ownerHost)

	// 1. Creator 创建非 Owned 顶层会话：ownedSessCache 不得登记它，但 turn.finished 仍可送达。
	pubSess, err := ch.Sessions().Create(ctx, pluginsdk.SessionCreateRequest{
		Title: "Scheduled Top Level",
		CWD:   "/secret/top-level",
		Owned: false,
	})
	if err != nil {
		t.Fatalf("creator Create: %v", err)
	}
	if gotOwner := rt.lookupTrustedSessionOwner(ctx, pubSess.ID); gotOwner != "" {
		t.Fatalf("non-owned created session must NOT enter trusted owner lookup, got %q", gotOwner)
	}

	wsRaw, _ := json.Marshal(pluginapi.SessionWorkspaceChangedPayload{PreviousCWD: "/a", CWD: "/secret/top-level"})
	rt.PublishLifecycle(ctx, pluginapi.HookEvent{
		Name: pluginapi.EventSessionWorkspaceChanged, SessionID: pubSess.ID, Payload: wsRaw,
	})
	select {
	case ev := <-creatorWSCh:
		t.Fatalf("non-owned creator must NOT receive session.workspace_changed under scope=owned, got %+v", ev)
	case <-time.After(120 * time.Millisecond):
	}

	rt.PublishLifecycle(ctx, pluginapi.HookEvent{
		Name: pluginapi.EventTurnFinished, SessionID: pubSess.ID, TurnID: "t-top", Outcome: pluginapi.OutcomeCompleted,
	})
	select {
	case ev := <-creatorTurnCh:
		if ev.SessionID != pubSess.ID {
			t.Fatalf("unexpected turn.finished: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("creator should still receive turn.finished")
	}

	// 2. Owner 创建 Owned=true 会话并经 sessions.write/delete 删库，随后再调用 PublishSessionDeleted（不传 Owner/CWD），
	// 验证删前快照准确恢复 Owner 与 CWD，且另一非归属 owned 插件的 CWD 被剥离。
	ownedSess, err := oh.Sessions().Create(ctx, pluginsdk.SessionCreateRequest{
		Title: "Owned Secret Session",
		CWD:   "/secret/owned-dir",
		Owned: true,
	})
	if err != nil {
		t.Fatalf("owner Create: %v", err)
	}
	if err := oh.Sessions().Delete(ctx, ownedSess.ID); err != nil {
		t.Fatalf("owner Delete: %v", err)
	}
	if _, gerr := store.Get(ctx, ownedSess.ID); gerr == nil {
		t.Fatal("session should already be deleted from SQLite")
	}
	select {
	case w := <-deletedWriteCh:
		if len(w.DeletedSnapshots) != 1 || w.DeletedSnapshots[0].Owner != "com.stage1.owner" || w.DeletedSnapshots[0].CWD != "/secret/owned-dir" {
			t.Fatalf("unexpected capext DeletedSnapshots: %+v", w.DeletedSnapshots)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing SessionWrite DeletedSnapshots")
	}

	// 即使调用方仅传 SessionID，PublishSessionDeleted 也须命中删前缓存快照而不回查已删 SQLite 行。
	rt.PublishSessionDeleted(ctx, DeletedSessionSnapshot{SessionID: ownedSess.ID})

	select {
	case ev := <-ownerDelCh:
		p, derr := pluginapi.DecodeSessionPathPayload(ev)
		if derr != nil || p.CWD != "/secret/owned-dir" {
			t.Fatalf("owner must receive pre-delete CWD snapshot, p=%+v err=%v raw=%s", p, derr, string(ev.Payload))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("owner timed out waiting for session.deleted")
	}
	select {
	case ev := <-creatorDelCh:
		if len(ev.Payload) != 0 {
			t.Fatalf("non-owner scoped plugin must have CWD stripped on session.deleted, got %s", string(ev.Payload))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("creator timed out waiting for session.deleted")
	}
}

func TestAlarmPendingRetryAndRecoveredTurnPartialSuccess(t *testing.T) {
	// 1. 一次性闹钟首次投递失败时必须落盘保留待确认态，重启后以相同 scheduledFor 重试，确认后才删除。
	dataDir := t.TempDir()
	base := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local)
	clk := newTestManualClock(base)

	var attempt1Scheduled int64
	mgr1 := NewAlarmManager(AlarmManagerOptions{
		DataDir:             dataDir,
		Clock:               clk.Now,
		StartupCatchupDelay: -1,
		OnFire: func(_ context.Context, _ string, p pluginapi.AlarmFiredPayload) error {
			attempt1Scheduled = p.ScheduledForUnixMs
			return errors.New("transient plugin crash")
		},
	})
	if _, err := mgr1.SetAlarm("com.demo.retry", pluginapi.AlarmSpec{
		ID:            "once-retry",
		Kind:          pluginapi.AlarmKindOnce,
		AtUnixMs:      base.Add(10 * time.Second).UnixMilli(),
		MisfirePolicy: pluginapi.AlarmMisfireFireOnce,
	}); err != nil {
		t.Fatalf("SetAlarm: %v", err)
	}
	clk.Advance(15 * time.Second)
	if n := mgr1.CheckDueNow(context.Background(), false); n != 1 {
		t.Fatalf("expected 1 fire on attempt 1, got %d", n)
	}
	mgr1.Close()

	// 重启加载：once 闹钟尚未确认，必须仍在磁盘且按相同 scheduledFor 重试。
	var attempt2Scheduled int64
	mgr2 := NewAlarmManager(AlarmManagerOptions{
		DataDir:             dataDir,
		Clock:               clk.Now,
		StartupCatchupDelay: -1,
		OnFire: func(_ context.Context, _ string, p pluginapi.AlarmFiredPayload) error {
			attempt2Scheduled = p.ScheduledForUnixMs
			return nil
		},
	})
	defer mgr2.Close()
	if got, err := mgr2.GetAlarm("com.demo.retry", "once-retry"); err != nil || !got.Found {
		t.Fatalf("unacked once alarm must survive restart: got=%+v err=%v", got, err)
	}
	if n := mgr2.CheckDueNow(context.Background(), true); n != 1 {
		t.Fatalf("expected 1 retry fire after reload, got %d", n)
	}
	mgr2.wg.Wait()
	if attempt1Scheduled == 0 || attempt2Scheduled != attempt1Scheduled {
		t.Fatalf("retry must preserve scheduledFor idempotency key: a1=%d a2=%d", attempt1Scheduled, attempt2Scheduled)
	}
	if got, err := mgr2.GetAlarm("com.demo.retry", "once-retry"); err != nil || got.Found {
		t.Fatalf("acked once alarm must be deleted: got=%+v err=%v", got, err)
	}

	// 2. DeliverRecoveredTurn 多订阅者部分成功 + 稳定业务幂等键 + scope=owned 过滤。
	rt := NewWithConfig(pluginhost.Config{DataDir: t.TempDir(), HostAPI: pluginapi.HostAPIRange}, nil)
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = rt.Close(cctx)
	})

	var aHits, bHits, ownedHits atomic.Int32
	var bFailOnce atomic.Bool
	bFailOnce.Store(true)
	var bEventIDs []string
	var bMu sync.Mutex

	regRec := func(id string, scope string, fn func(pluginapi.HostCallbackRequest) error) {
		t.Helper()
		if err := rt.RegisterTestInProcessPlugin(TestInProcessPluginSpec{
			Manifest: pluginapi.Manifest{
				ManifestVersion: pluginapi.ManifestVersion,
				ID:              id,
				Version:         "1.0.0",
				DisplayName:     id,
				API:             pluginapi.V2_15Range,
				Runtime:         pluginapi.RuntimeNativeBin,
				Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
				Capabilities:    []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsRead, Scope: scope}},
				Callbacks:       []pluginapi.HostCallback{pluginapi.CallbackTurnRecovered},
			},
			RunStream: func(rctx context.Context, r io.Reader, w io.Writer) error {
				srv := pluginsdk.New(pluginapi.Identity{ID: id, Version: "1.0.0", API: pluginapi.V2_15Range})
				_ = srv.OnTurnRecovered(func(_ context.Context, cb pluginapi.HostCallbackRequest, _ pluginapi.TurnRecoveredPayload, _ *pluginsdk.Host) error {
					return fn(cb)
				})
				return srv.RunStream(rctx, r, w)
			},
		}); err != nil {
			t.Fatalf("register %s: %v", id, err)
		}
	}

	regRec("com.rec.alpha", "", func(pluginapi.HostCallbackRequest) error {
		aHits.Add(1)
		return nil
	})
	regRec("com.rec.beta", "", func(cb pluginapi.HostCallbackRequest) error {
		bHits.Add(1)
		bMu.Lock()
		bEventIDs = append(bEventIDs, cb.EventID)
		bMu.Unlock()
		if bFailOnce.CompareAndSwap(true, false) {
			return errors.New("temporary failure")
		}
		return nil
	})
	regRec("com.rec.owned", "owned", func(pluginapi.HostCallbackRequest) error {
		ownedHits.Add(1)
		return nil
	})

	ctx := context.Background()
	if err := rt.RefreshAndSync(ctx); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}
	payload := pluginapi.TurnRecoveredPayload{StopReason: "interrupted", CWD: "/proj"}
	if ok := rt.DeliverRecoveredTurn(ctx, "s-user", "turn-9", payload); ok {
		t.Fatal("partial failure must return false so recovery record is preserved")
	}
	if aHits.Load() != 1 || bHits.Load() != 1 || ownedHits.Load() != 0 {
		t.Fatalf("unexpected first-attempt hits: a=%d b=%d owned=%d", aHits.Load(), bHits.Load(), ownedHits.Load())
	}
	if ok := rt.DeliverRecoveredTurn(ctx, "s-user", "turn-9", payload); !ok {
		t.Fatal("second attempt should succeed once beta recovers")
	}
	if aHits.Load() != 1 || bHits.Load() != 2 || ownedHits.Load() != 0 {
		t.Fatalf("already-acked alpha must not be re-invoked in-process and owned must stay filtered: a=%d b=%d owned=%d", aHits.Load(), bHits.Load(), ownedHits.Load())
	}
	bMu.Lock()
	defer bMu.Unlock()
	if len(bEventIDs) != 2 || bEventIDs[0] != "turn.recovered:s-user:turn-9" || bEventIDs[1] != bEventIDs[0] {
		t.Fatalf("expected stable business idempotency key across retries, got %v", bEventIDs)
	}
}

func TestLongValidIDsProduceBoundedDeterministicCallbackEventIDs(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local)
	clk := newTestManualClock(base)

	rt := NewWithConfig(pluginhost.Config{
		DataDir: t.TempDir(),
		Clock:   clk,
		HostAPI: pluginapi.HostAPIRange,
	}, nil)
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = rt.Close(cctx)
	})

	// 构造合法但超长（拼接后 >128 字节）的 pluginID、alarmID、sessionID 与 turnID。
	longPluginID := "com.longprefix." + strings.Repeat("a", 40) + "." + strings.Repeat("b", 35) // 91B <= 96B
	longAlarmID := "alarm-" + strings.Repeat("x", 100)                                          // 106B <= 128B
	longSessID := "sess-" + strings.Repeat("s", 100)                                            // 105B <= 128B
	longTurnID := "turn-" + strings.Repeat("t", 100)                                            // 105B <= 128B

	alarmGot := make(chan pluginapi.AlarmFiredPayload, 2)
	recGot := make(chan pluginapi.HostCallbackRequest, 2)

	if err := rt.RegisterTestInProcessPlugin(TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              longPluginID,
			Version:         "1.0.0",
			DisplayName:     "Long ID Callback Probe",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapAlarmsManage},
				{Name: pluginapi.CapSessionsRead},
			},
			Callbacks: []pluginapi.HostCallback{
				pluginapi.CallbackAlarmFired,
				pluginapi.CallbackTurnRecovered,
			},
		},
		RunStream: func(rctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: longPluginID, Version: "1.0.0", API: pluginapi.V2_15Range})
			_ = srv.OnAlarm(func(_ context.Context, p pluginapi.AlarmFiredPayload, _ *pluginsdk.Host) error {
				alarmGot <- p
				return nil
			})
			_ = srv.OnTurnRecovered(func(_ context.Context, cb pluginapi.HostCallbackRequest, _ pluginapi.TurnRecoveredPayload, _ *pluginsdk.Host) error {
				recGot <- cb
				return nil
			})
			return srv.RunStream(rctx, r, w)
		},
	}); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin: %v", err)
	}
	if err := rt.RefreshAndSync(ctx); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}

	// 1. 超长 pluginID + alarmID 闹钟必须成功送达，绝不因 EventID 超 128 字节返回 CodeInvalidArgument 并被误删。
	if _, err := rt.Alarms().SetAlarm(longPluginID, pluginapi.AlarmSpec{
		ID:            longAlarmID,
		Kind:          pluginapi.AlarmKindOnce,
		AtUnixMs:      base.Add(5 * time.Second).UnixMilli(),
		MisfirePolicy: pluginapi.AlarmMisfireFireOnce,
	}); err != nil {
		t.Fatalf("SetAlarm long ID: %v", err)
	}
	clk.Advance(10 * time.Second)
	if n := rt.Alarms().CheckDueNow(ctx, false); n != 1 {
		t.Fatalf("expected 1 due alarm, got %d", n)
	}
	select {
	case got := <-alarmGot:
		if got.AlarmID != longAlarmID {
			t.Fatalf("unexpected alarmID: %q", got.AlarmID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for long-ID alarm.fired callback")
	}

	// 2. 超长 sessionID + turnID 恢复回调必须成功送达，且 EventID 满足 <= 128 字节并跨次确定性一致。
	if ok := rt.DeliverRecoveredTurn(ctx, longSessID, longTurnID, pluginapi.TurnRecoveredPayload{StopReason: "interrupted"}); !ok {
		t.Fatal("DeliverRecoveredTurn with long valid IDs must succeed")
	}
	select {
	case cb := <-recGot:
		if len(cb.EventID) > maxCallbackEventIDBytes || !strings.HasPrefix(cb.EventID, "turn.recovered:sha256:") {
			t.Fatalf("expected bounded deterministic sha256 EventID, got %q (len=%d)", cb.EventID, len(cb.EventID))
		}
		if again := boundedCallbackEventID("turn.recovered", longSessID, longTurnID); again != cb.EventID {
			t.Fatalf("boundedCallbackEventID not deterministic: %q != %q", again, cb.EventID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for long-ID turn.recovered callback")
	}
}

func TestCloseDrainOrderAppQuittingKVWriteAndZeroPostCloseCallbacks(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	rt := NewWithConfig(pluginhost.Config{DataDir: dataDir, HostAPI: pluginapi.HostAPIRange}, nil)

	var sleepStarts atomic.Int32
	var closeFinished atomic.Bool
	var lateCallbacks atomic.Int32
	rt.SetErrorCallback(func(error) {
		if closeFinished.Load() {
			lateCallbacks.Add(1)
		}
	})
	rt.SetHTMLStateSyncCallback(func(_, _ string, _ any) {
		if closeFinished.Load() {
			lateCallbacks.Add(1)
		}
	})

	if err := rt.RegisterTestInProcessPlugin(
		TestInProcessPluginSpec{
			Manifest: pluginapi.Manifest{
				ManifestVersion: pluginapi.ManifestVersion,
				ID:              "com.stage1.quit-kv",
				Version:         "1.0.0",
				DisplayName:     "Quit KV",
				API:             pluginapi.V2_15Range,
				Runtime:         pluginapi.RuntimeNativeBin,
				Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
				Capabilities: []pluginapi.CapabilityGrant{
					{Name: pluginapi.CapStoreRead},
					{Name: pluginapi.CapStoreWrite},
				},
				Callbacks: []pluginapi.HostCallback{pluginapi.CallbackAppQuitting},
			},
			RunStream: func(rctx context.Context, r io.Reader, w io.Writer) error {
				srv := pluginsdk.New(pluginapi.Identity{ID: "com.stage1.quit-kv", Version: "1.0.0", API: pluginapi.V2_15Range})
				_ = srv.OnAppQuitting(func(qctx context.Context, h *pluginsdk.Host) error {
					return h.Store().Set(qctx, "clean_exit", true)
				})
				return srv.RunStream(rctx, r, w)
			},
		},
		TestInProcessPluginSpec{
			Manifest: pluginapi.Manifest{
				ManifestVersion: pluginapi.ManifestVersion,
				ID:              "com.stage1.quit-sleep",
				Version:         "1.0.0",
				DisplayName:     "Quit Sleep",
				API:             pluginapi.V2_15Range,
				Runtime:         pluginapi.RuntimeNativeBin,
				Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
				Callbacks:       []pluginapi.HostCallback{pluginapi.CallbackAppQuitting},
			},
			RunStream: func(rctx context.Context, r io.Reader, w io.Writer) error {
				sleepStarts.Add(1)
				srv := pluginsdk.New(pluginapi.Identity{ID: "com.stage1.quit-sleep", Version: "1.0.0", API: pluginapi.V2_15Range})
				_ = srv.OnAppQuitting(func(context.Context, *pluginsdk.Host) error { return nil })
				return srv.RunStream(rctx, r, w)
			},
		},
	); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin: %v", err)
	}
	if err := rt.RefreshAndSync(ctx); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}
	rt.Host().StartAutoPlugins(ctx)
	rt.Host().WaitAutoPlugins(ctx)

	closeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rt.Close(closeCtx); err != nil {
		t.Fatalf("Runtime.Close failed: %v", err)
	}
	closeFinished.Store(true)

	if sleepStarts.Load() != 0 {
		t.Fatalf("Runtime.Close must NOT cold-start dormant app.quitting subscriber, starts=%d", sleepStarts.Load())
	}
	raw, found, err := rt.ReadPluginStoreKey("com.stage1.quit-kv", "clean_exit")
	if err != nil || !found || string(raw) != "true" {
		t.Fatalf("KV write inside app.quitting must persist cleanly: raw=%q found=%v err=%v", string(raw), found, err)
	}
	time.Sleep(50 * time.Millisecond)
	if n := lateCallbacks.Load(); n != 0 {
		t.Fatalf("expected 0 callbacks after Runtime.Close returned, got %d", n)
	}
}
