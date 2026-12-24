// hooks_callbacks_dispatch_test.go 验证 v2.12 宿主出站 Scope 隔离、字段级路径剥离、
// 有界异步唤醒不阻塞其他订阅者、app.quitting 仅已 Ready 实例投递及旧版本拒载。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func TestOutboundScopeIsolationAndFieldLevelPathStripping(t *testing.T) {
	ctx := context.Background()
	host := New(Config{DataDir: t.TempDir()})
	t.Cleanup(func() { _ = host.Close(context.Background()) })

	// 1. 验证旧版（v2.0..v2.11）内置契约插件直接返回 CodeIncompatible 拒载。
	errLegacy := host.RegisterInProcessPlugin(InProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "plume.stage1.legacy",
			Version:         "1.0.0",
			DisplayName:     "Legacy",
			API:             pluginapi.VersionRange{Major: 2, MinMinor: 0, MaxMinor: 11},
			Runtime:         pluginapi.RuntimeNativeBin,
		},
		RunStream: func(context.Context, io.Reader, io.Writer) error { return nil },
	})
	var perr *pluginapi.Error
	if !errors.As(errLegacy, &perr) || perr.Code != pluginapi.CodeIncompatible {
		t.Fatalf("legacy v2.11 manifest must be rejected with CodeIncompatible, got %v", errLegacy)
	}

	host.SetSessionOwnerLookup(func(_ context.Context, sid string) string {
		if sid == "s-owned" {
			return "plume.stage1.owned"
		}
		return ""
	})

	allCh := make(chan pluginapi.HookEvent, 16)
	ownedCh := make(chan pluginapi.HookEvent, 16)
	noneCh := make(chan pluginapi.HookEvent, 16)
	allRecCh := make(chan pluginapi.HostCallbackRequest, 4)
	ownedRecCh := make(chan pluginapi.HostCallbackRequest, 4)

	commonEvents := []pluginapi.EventHook{
		pluginapi.EventSessionOpened,
		pluginapi.EventSessionArchived,
		pluginapi.EventSessionDeleted,
		pluginapi.EventSessionWorkspaceChanged,
	}

	registerSub := func(id string, caps []pluginapi.CapabilityGrant, events []pluginapi.EventHook, cbs []pluginapi.HostCallback, evCh chan pluginapi.HookEvent, recCh chan pluginapi.HostCallbackRequest) {
		t.Helper()
		m := pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              id,
			Version:         "1.0.0",
			DisplayName:     id,
			API:             pluginapi.V2_12Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Capabilities:    caps,
			Events:          events,
			Callbacks:       cbs,
		}
		if err := host.RegisterInProcessPlugin(InProcessPluginSpec{
			Manifest: m,
			RunStream: newV210InProcStream(m, func(srv *pluginsdk.Server) {
				for _, ev := range events {
					_ = srv.OnHook(string(ev), func(_ context.Context, e pluginapi.HookEvent) error {
						evCh <- e
						return nil
					})
				}
				if recCh != nil {
					_ = srv.OnTurnRecovered(func(_ context.Context, cb pluginapi.HostCallbackRequest, _ pluginapi.TurnRecoveredPayload, _ *pluginsdk.Host) error {
						recCh <- cb
						return nil
					})
				}
			}),
		}); err != nil {
			t.Fatalf("register %s: %v", id, err)
		}
	}

	registerSub("plume.stage1.all",
		[]pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsRead}},
		commonEvents,
		[]pluginapi.HostCallback{pluginapi.CallbackTurnRecovered},
		allCh, allRecCh,
	)
	registerSub("plume.stage1.owned",
		[]pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsRead, Scope: "owned"}},
		commonEvents,
		[]pluginapi.HostCallback{pluginapi.CallbackTurnRecovered},
		ownedCh, ownedRecCh,
	)
	registerSub("plume.stage1.none",
		nil,
		[]pluginapi.EventHook{pluginapi.EventSessionOpened, pluginapi.EventSessionArchived, pluginapi.EventSessionDeleted},
		nil,
		noneCh, nil,
	)

	if _, err := host.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	host.StartAutoPlugins(ctx)
	host.WaitAutoPlugins(ctx)

	recvEvent := func(ch <-chan pluginapi.HookEvent, label string) pluginapi.HookEvent {
		t.Helper()
		select {
		case ev := <-ch:
			return ev
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for %s", label)
			return pluginapi.HookEvent{}
		}
	}
	expectNoEvent := func(ch <-chan pluginapi.HookEvent, label string) {
		t.Helper()
		select {
		case ev := <-ch:
			t.Fatalf("unexpected %s event: %+v", label, ev)
		case <-time.After(80 * time.Millisecond):
		}
	}

	// 2. session.workspace_changed：非归属会话绝不投递给 sessions.read(scope=owned)；归属会话才投递。
	wsPayload, _ := json.Marshal(pluginapi.SessionWorkspaceChangedPayload{PreviousCWD: "/a", CWD: "/b/secret"})
	host.EmitHook(pluginapi.HookEvent{
		Name: pluginapi.EventSessionWorkspaceChanged, EventID: "ws-user", SessionID: "s-user", Payload: wsPayload,
	}, "", nil)
	if got := recvEvent(allCh, "all workspace_changed user"); got.EventID != "ws-user" {
		t.Fatalf("unexpected all ws event: %+v", got)
	}
	expectNoEvent(ownedCh, "owned workspace_changed user")

	host.EmitHook(pluginapi.HookEvent{
		Name: pluginapi.EventSessionWorkspaceChanged, EventID: "ws-owned", SessionID: "s-owned", Payload: wsPayload,
	}, "plume.stage1.owned", nil)
	if got := recvEvent(allCh, "all workspace_changed owned"); got.EventID != "ws-owned" {
		t.Fatalf("unexpected all ws owned event: %+v", got)
	}
	if got := recvEvent(ownedCh, "owned workspace_changed owned"); got.EventID != "ws-owned" {
		t.Fatalf("unexpected owned ws owned event: %+v", got)
	}

	// 3. session.archived(archived=false, cwd="/secret")：无权限与非归属 owned 仅剥离 CWD，完整保留 archived=false。
	unarchPayload, _ := json.Marshal(pluginapi.SessionArchivedPayload{Archived: false, CWD: "/secret/project"})
	host.EmitHook(pluginapi.HookEvent{
		Name: pluginapi.EventSessionArchived, EventID: "unarch-user", SessionID: "s-user", Payload: unarchPayload,
	}, "", nil)

	evAll := recvEvent(allCh, "all unarchive")
	evOwned := recvEvent(ownedCh, "owned unarchive")
	evNone := recvEvent(noneCh, "none unarchive")

	pAll, err := pluginapi.DecodeSessionArchivedPayload(evAll)
	if err != nil || pAll.Archived || pAll.CWD != "/secret/project" {
		t.Fatalf("read.all must keep archived=false and cwd: p=%+v err=%v", pAll, err)
	}
	for label, ev := range map[string]pluginapi.HookEvent{"owned": evOwned, "none": evNone} {
		if len(ev.Payload) == 0 {
			t.Fatalf("%s session.archived payload must NOT be wiped to nil", label)
		}
		p, derr := pluginapi.DecodeSessionArchivedPayload(ev)
		if derr != nil || p.Archived || p.CWD != "" {
			t.Fatalf("%s must preserve archived=false and strip CWD: p=%+v err=%v raw=%s", label, p, derr, string(ev.Payload))
		}
	}

	// 4. session.opened 携带 cwd + 额外字段：无权读取时仅剥离 cwd，不擦除无关字段。
	host.EmitHook(pluginapi.HookEvent{
		Name: pluginapi.EventSessionOpened, EventID: "open-extra", SessionID: "s-user",
		Payload: json.RawMessage(`{"cwd":"/secret/path","extra":"keep"}`),
	}, "", nil)
	_ = recvEvent(allCh, "all open")
	for label, ch := range map[string]<-chan pluginapi.HookEvent{"owned": ownedCh, "none": noneCh} {
		ev := recvEvent(ch, label+" open")
		var fields map[string]any
		if err := json.Unmarshal(ev.Payload, &fields); err != nil {
			t.Fatalf("%s open payload decode: %v (%s)", label, err, string(ev.Payload))
		}
		if _, hasCWD := fields["cwd"]; hasCWD {
			t.Fatalf("%s must have cwd stripped, got %v", label, fields)
		}
		if fields["extra"] != "keep" {
			t.Fatalf("%s must preserve unrelated fields, got %v", label, fields)
		}
	}

	// 5. turn.recovered 回调的 sessions.read(scope=owned) 隔离。
	if subs := host.EnabledCallbackSubscribers(pluginapi.CallbackTurnRecovered, ""); len(subs) != 1 || subs[0] != "plume.stage1.all" {
		t.Fatalf("user session turn.recovered subscribers must only include read.all, got %v", subs)
	}
	if subs := host.EnabledCallbackSubscribers(pluginapi.CallbackTurnRecovered, "plume.stage1.owned"); len(subs) != 2 {
		t.Fatalf("owned session turn.recovered subscribers should include both, got %v", subs)
	}
	recRaw, _ := json.Marshal(pluginapi.TurnRecoveredPayload{StopReason: "interrupted", CWD: "/secret/user"})
	if err := host.DeliverCallback(ctx, "plume.stage1.owned", pluginapi.HostCallbackRequest{
		Name: pluginapi.CallbackTurnRecovered, EventID: "rec-user", SessionID: "s-user", TurnID: "t1", Payload: recRaw,
	}); !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
		t.Fatalf("owned plugin must be denied turn.recovered for non-owned session, got %v", err)
	}
	if err := host.DeliverCallback(ctx, "plume.stage1.owned", pluginapi.HostCallbackRequest{
		Name: pluginapi.CallbackTurnRecovered, EventID: "rec-owned", SessionID: "s-owned", TurnID: "t2", Payload: recRaw,
	}); err != nil {
		t.Fatalf("owned plugin must receive turn.recovered for owned session, got %v", err)
	}
	select {
	case cb := <-ownedRecCh:
		if cb.SessionID != "s-owned" || cb.TurnID != "t2" {
			t.Fatalf("unexpected owned recovered callback: %+v", cb)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for owned turn.recovered callback")
	}
}

func TestBoundedAsyncWakeNonBlockingAndReadyOnlyQuitting(t *testing.T) {
	ctx := context.Background()
	host := New(Config{DataDir: t.TempDir()})
	t.Cleanup(func() { _ = host.Close(context.Background()) })

	wakeEntered := make(chan struct{}, 1)
	releaseSlowWake := make(chan struct{})
	var closeSlowWake sync.Once
	t.Cleanup(func() { closeSlowWake.Do(func() { close(releaseSlowWake) }) })

	slowGot := make(chan pluginapi.HookEvent, 4)
	fastGot := make(chan pluginapi.HookEvent, 4)
	var slowCount atomic.Int32
	var sleepQuitStarts atomic.Int32
	var readyQuitHits atomic.Int32

	mSlow := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.stage1.slowwake",
		Version:         "1.0.0",
		DisplayName:     "Slow Wake",
		API:             pluginapi.V2_12Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		Events:          []pluginapi.EventHook{pluginapi.EventTurnFinished},
	}
	mFast := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.stage1.fastready",
		Version:         "1.0.0",
		DisplayName:     "Fast Ready",
		API:             pluginapi.V2_12Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
		Events:          []pluginapi.EventHook{pluginapi.EventTurnFinished},
		Callbacks:       []pluginapi.HostCallback{pluginapi.CallbackAppQuitting},
	}
	mSleepQuit := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.stage1.sleepquit",
		Version:         "1.0.0",
		DisplayName:     "Sleep Quit",
		API:             pluginapi.V2_12Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		Callbacks:       []pluginapi.HostCallback{pluginapi.CallbackAppQuitting},
	}

	if err := host.RegisterInProcessPlugin(
		InProcessPluginSpec{
			Manifest: mSlow,
			RunStream: func(runCtx context.Context, in io.Reader, out io.Writer) error {
				select {
				case wakeEntered <- struct{}{}:
				default:
				}
				select {
				case <-releaseSlowWake:
				case <-runCtx.Done():
					return runCtx.Err()
				}
				return newV210InProcStream(mSlow, func(srv *pluginsdk.Server) {
					_ = srv.OnHook(string(pluginapi.EventTurnFinished), func(_ context.Context, e pluginapi.HookEvent) error {
						slowCount.Add(1)
						slowGot <- e
						return nil
					})
				})(runCtx, in, out)
			},
		},
		InProcessPluginSpec{
			Manifest: mFast,
			RunStream: newV210InProcStream(mFast, func(srv *pluginsdk.Server) {
				_ = srv.OnHook(string(pluginapi.EventTurnFinished), func(_ context.Context, e pluginapi.HookEvent) error {
					fastGot <- e
					return nil
				})
				_ = srv.OnAppQuitting(func(_ context.Context, _ *pluginsdk.Host) error {
					readyQuitHits.Add(1)
					return nil
				})
			}),
		},
		InProcessPluginSpec{
			Manifest: mSleepQuit,
			RunStream: func(runCtx context.Context, in io.Reader, out io.Writer) error {
				sleepQuitStarts.Add(1)
				return newV210InProcStream(mSleepQuit, func(srv *pluginsdk.Server) {
					_ = srv.OnAppQuitting(func(_ context.Context, _ *pluginsdk.Host) error { return nil })
				})(runCtx, in, out)
			},
		},
	); err != nil {
		t.Fatalf("RegisterInProcessPlugin: %v", err)
	}
	if _, err := host.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	host.StartAutoPlugins(ctx)
	host.WaitAutoPlugins(ctx)

	// 1. 触发慢冷启动唤醒目标，但 EmitHook 必须立即返回且不阻塞已 Ready 的 fastready 收到后续事件。
	start := time.Now()
	host.EmitHook(pluginapi.HookEvent{
		Name: pluginapi.EventTurnFinished, EventID: "tf-1", SessionID: "s-wake", TurnID: "t-1", Outcome: pluginapi.OutcomeCompleted,
	}, "plume.stage1.slowwake", []string{"plume.stage1.slowwake"})
	host.EmitHook(pluginapi.HookEvent{
		Name: pluginapi.EventTurnFinished, EventID: "tf-2", SessionID: "s-other", TurnID: "t-2", Outcome: pluginapi.OutcomeCompleted,
	}, "", nil)
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("EmitHook must never block caller on slow wake, took %v", elapsed)
	}

	select {
	case <-wakeEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for background wake worker to enter slow plugin")
	}
	for i := range 2 {
		select {
		case <-fastGot:
		case <-time.After(500 * time.Millisecond):
			t.Fatalf("fast ready subscriber blocked while slow wake in progress (got %d/2)", i)
		}
	}

	// 放行慢插件启动：应只收到一次 hook.event notify。
	closeSlowWake.Do(func() { close(releaseSlowWake) })
	select {
	case ev := <-slowGot:
		if ev.EventID != "tf-1" || ev.SessionID != "s-wake" {
			t.Fatalf("unexpected slow wake event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for slow wake delivery")
	}
	time.Sleep(50 * time.Millisecond)
	if n := slowCount.Load(); n != 1 {
		t.Fatalf("woken plugin must receive hook.event exactly once, got %d", n)
	}

	// 2. DeliverCallbackToReadyInstances(app.quitting) 仅发给已 Ready 的 fastready，绝不冷启动休眠的 sleepquit。
	delivered := host.DeliverCallbackToReadyInstances(ctx, pluginapi.HostCallbackRequest{
		Name: pluginapi.CallbackAppQuitting, EventID: "quit-ready-only",
	})
	if delivered != 1 || readyQuitHits.Load() != 1 {
		t.Fatalf("expected exactly 1 ready quitting delivery, delivered=%d hits=%d", delivered, readyQuitHits.Load())
	}
	if sleepQuitStarts.Load() != 0 {
		t.Fatalf("DeliverCallbackToReadyInstances must NEVER cold-start sleeping plugin, starts=%d", sleepQuitStarts.Load())
	}
}

func TestEmitHookIgnoresUnknownWakeTargetsWithoutStartingWorkers(t *testing.T) {
	host := New(Config{DataDir: t.TempDir()})
	t.Cleanup(func() { _ = host.Close(context.Background()) })

	host.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "tf-unknown-owner",
		SessionID: "s-orphan",
		TurnID:    "t-orphan",
		Outcome:   pluginapi.OutcomeCompleted,
	}, "com.uninstalled.historical-owner", []string{"com.uninstalled.historical-owner", "com.missing.helper"})

	host.mu.RLock()
	wakeCh := host.hookWakeCh
	host.mu.RUnlock()
	if wakeCh != nil {
		t.Fatal("unknown/uninstalled wakeTargets must not lazily start hook wake workers")
	}
	if dropped := host.Stats().DroppedHooks; dropped != 0 {
		t.Fatalf("expected 0 dropped hooks for unknown wakeTargets, got %d", dropped)
	}
}

func TestAutoStartBarrierAndStartAutoPluginsJoinInFlightStartup(t *testing.T) {
	ctx := context.Background()
	host := New(Config{DataDir: t.TempDir()})
	t.Cleanup(func() { _ = host.Close(ctx) })

	enteredHello := make(chan struct{}, 1)
	releaseHello := make(chan struct{})
	if err := host.RegisterInProcessPlugin(InProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.test.slow-autostart",
			Version:         "1.0.0",
			DisplayName:     "Slow AutoStart",
			API:             pluginapi.V2_12Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Callbacks:       []pluginapi.HostCallback{pluginapi.CallbackAppQuitting},
		},
		RunStream: func(rctx context.Context, r io.Reader, w io.Writer) error {
			select {
			case enteredHello <- struct{}{}:
			default:
			}
			select {
			case <-releaseHello:
			case <-rctx.Done():
				return rctx.Err()
			}
			srv := pluginsdk.New(pluginapi.Identity{ID: "com.test.slow-autostart", Version: "1.0.0", API: pluginapi.V2_12Range})
			_ = srv.OnAppQuitting(func(context.Context, *pluginsdk.Host) error { return nil })
			return srv.RunStream(rctx, r, w)
		},
	}); err != nil {
		t.Fatalf("RegisterInProcessPlugin: %v", err)
	}

	// 模拟 services_reconcile 提前获取自启屏障并启动首个 StartAutoPlugins，使插件停留在 StateStarting。
	releaseBarrier := host.BeginAutoStartBarrier()
	if releaseBarrier == nil {
		t.Fatal("expected non-nil BeginAutoStartBarrier")
	}
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		host.StartAutoPlugins(ctx)
		releaseBarrier()
	}()
	select {
	case <-enteredHello:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for slow auto-start plugin to enter startup")
	}

	// 在 StateStarting 窗口内，并发调用 StartAutoPlugins 与 WaitAutoPlugins 均必须等待收敛而非提前返回。
	joinDone := make(chan struct{})
	go func() {
		defer close(joinDone)
		host.StartAutoPlugins(ctx)
	}()
	waitDone := make(chan bool, 1)
	go func() {
		waitDone <- host.WaitAutoPlugins(ctx)
	}()

	select {
	case <-joinDone:
		t.Fatal("StartAutoPlugins must join in-flight StateStarting plugin instead of skipping it")
	case <-waitDone:
		t.Fatal("WaitAutoPlugins must not return while ActivationOnStartup plugin is still StateStarting")
	case <-time.After(40 * time.Millisecond):
	}

	close(releaseHello)
	select {
	case <-joinDone:
	case <-time.After(2 * time.Second):
		t.Fatal("StartAutoPlugins did not converge after release")
	}
	select {
	case ok := <-waitDone:
		if !ok {
			t.Fatal("WaitAutoPlugins returned false unexpectedly")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("WaitAutoPlugins did not converge after release")
	}
	<-firstDone

	if !host.HasReadyCallbackSubscribers(pluginapi.CallbackAppQuitting) {
		t.Fatal("auto-start plugin must be Ready immediately after StartAutoPlugins/WaitAutoPlugins return")
	}
}
