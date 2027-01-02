// live_queue_auth_test.go 验证宿主 session.live 队列溢出的纯状态优先淘汰与 Gap 缺口标记、
// session.manage 授权不隐式提升观察权限、session.observe(owned) 持久化归属校验与实例代际/启停隔离。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestRunningInstanceLiveQueueOverflowEvictsStatusFirstAndMarksGap(t *testing.T) {
	inst := &runningInstance{
		liveQueue:      make([]pluginapi.SessionLiveFrame, 0, defaultLiveQueueCapacity),
		liveGapPending: make(map[string]bool),
		liveSignal:     make(chan struct{}, 1),
		stopSupervisor: make(chan struct{}),
	}

	// 1. 填满队列：第 0 条为正文增量帧，第 1 条为纯状态帧，其余为正文增量帧。
	if !inst.enqueueSessionLive(pluginapi.SessionLiveFrame{
		SessionID: "s-delta", Seq: 1, Phase: pluginapi.LivePhaseStreaming, Running: true, TextDelta: "keep-me",
	}) {
		t.Fatal("first enqueue should not overflow")
	}
	if !inst.enqueueSessionLive(pluginapi.SessionLiveFrame{
		SessionID: "s-status", Seq: 1, Phase: pluginapi.LivePhaseThinking, Running: true,
	}) {
		t.Fatal("second enqueue should not overflow")
	}
	for i := 2; i < defaultLiveQueueCapacity; i++ {
		if !inst.enqueueSessionLive(pluginapi.SessionLiveFrame{
			SessionID: "s-delta", Seq: uint64(i), Phase: pluginapi.LivePhaseStreaming, Running: true, TextDelta: "chunk",
		}) {
			t.Fatalf("enqueue %d should not overflow", i)
		}
	}

	// 2. 溢出入队新帧（s-other）：应优先淘汰 s-status 的纯状态帧而非 s-delta 的正文帧，并为 s-status 记下缺口标记。
	if inst.enqueueSessionLive(pluginapi.SessionLiveFrame{
		SessionID: "s-other", Seq: 1, Phase: pluginapi.LivePhaseTools, Running: true,
	}) {
		t.Fatal("expected overflow return false when queue is full")
	}

	// 3. 弹出首帧必须是保留下来的 s-delta("keep-me")，随后 s-status 下一帧入队必须自动携带 Gap=true。
	first, ok := inst.popSessionLive()
	if !ok || first.SessionID != "s-delta" || first.TextDelta != "keep-me" {
		t.Fatalf("overflow should have evicted pure-status frame instead of first delta, got %+v", first)
	}
	if !inst.enqueueSessionLive(pluginapi.SessionLiveFrame{
		SessionID: "s-status", Seq: 2, Phase: pluginapi.LivePhaseStreaming, Running: true, TextDelta: "after-gap",
	}) {
		t.Fatal("enqueue after pop should not overflow")
	}
	var last pluginapi.SessionLiveFrame
	for {
		f, more := inst.popSessionLive()
		if !more {
			break
		}
		last = f
	}
	if last.SessionID != "s-status" || !last.Gap || last.TextDelta != "after-gap" {
		t.Fatalf("evicted session next frame must carry Gap=true, got %+v", last)
	}

	// 4. 同会话溢出场景：Seq1..Seq64 入队后 Seq65 淘汰 Seq1，首条存活帧 Seq2 必须立即置 Gap=true，尾帧 Seq65 保留且不漏缺口。
	for i := 1; i <= defaultLiveQueueCapacity; i++ {
		inst.enqueueSessionLive(pluginapi.SessionLiveFrame{
			SessionID: "s-same", Seq: uint64(i), Phase: pluginapi.LivePhaseStreaming, Running: true, TextDelta: "d",
		})
	}
	if inst.enqueueSessionLive(pluginapi.SessionLiveFrame{
		SessionID: "s-same", Seq: uint64(defaultLiveQueueCapacity + 1), Phase: pluginapi.LivePhaseStreaming, Running: true, TextDelta: "latest",
	}) {
		t.Fatal("expected same-session overflow")
	}
	firstSurviving, ok := inst.popSessionLive()
	if !ok || firstSurviving.Seq != 2 || !firstSurviving.Gap {
		t.Fatalf("same-session overflow must mark first surviving frame (Seq=2) with Gap=true, got ok=%v frame=%+v", ok, firstSurviving)
	}
	var tail pluginapi.SessionLiveFrame
	for {
		f, more := inst.popSessionLive()
		if !more {
			break
		}
		tail = f
	}
	if tail.Seq != uint64(defaultLiveQueueCapacity+1) || tail.Gap || tail.TextDelta != "latest" {
		t.Fatalf("same-session overflow must preserve newest tail frame cleanly after first surviving Gap, got %+v", tail)
	}
}

func TestSessionManageGrantDoesNotImplicitlyPromoteObserveScope(t *testing.T) {
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")

	// 仅声明 session.manage 而未声明 session.observe 时，授予 session.manage 绝不可隐式获得 session.live 观察权。
	m := sessionManageProbeManifest(
		"vendor.manage-no-observe", "Manage No Observe",
		[]pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionManage}},
	)
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, m.ID), m, "k1", priv)

	host := New(Config{
		DataDir:  dataDir,
		HostAPI:  pluginapi.V2_15Range,
		Launcher: &inProcMockLauncher{apiRange: pluginapi.V2_15Range},
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"vendor."}}},
		},
	})
	t.Cleanup(func() { _ = host.Close(context.Background()) })

	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if err := host.SetSessionManageGranted(m.ID, true); err != nil {
		t.Fatalf("SetSessionManageGranted: %v", err)
	}
	if _, err := host.EnsureReady(context.Background(), m.ID); err != nil {
		t.Fatalf("EnsureReady: %v", err)
	}
	if host.HasReadyLiveObservers() {
		t.Fatal("SetSessionManageGranted must not implicitly promote session.observe")
	}
	if err := host.EmitSessionLiveTo(m.ID, 0, pluginapi.SessionLiveFrame{SessionID: "s1", Seq: 1, Phase: pluginapi.LivePhaseIdle}, ""); err == nil {
		t.Fatal("plugin without session.observe must be denied EmitSessionLiveTo")
	}
}

func TestObserveOwnedIsolationAndRestartGenerationGuard(t *testing.T) {
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")

	ownedDrafts := versionedEchoManifest("vendor.owned-bot", "1.0.0", "Owned Bot")
	ownedDrafts.Capabilities = []pluginapi.CapabilityGrant{
		{Name: pluginapi.CapSessionObserve, Scope: "owned-drafts"},
		{Name: pluginapi.CapSessionsRead, Scope: "owned"},
	}
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, ownedDrafts.ID), ownedDrafts, "k1", priv)

	gotCh := make(chan pluginapi.SessionLiveFrame, 8)
	launcher := &inProcMockLauncher{
		apiRange: pluginapi.V2_15Range,
		onSessionLive: func(_ <-chan struct{}, _ VerifiedImage, frame pluginapi.SessionLiveFrame) {
			gotCh <- frame
		},
	}
	host := New(Config{
		DataDir:  dataDir,
		Launcher: launcher,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"vendor."}}},
		},
	})
	t.Cleanup(func() { _ = host.Close(context.Background()) })

	host.SetSessionOwnerLookup(func(_ context.Context, sid string) string {
		if sid == "s-mine" {
			return ownedDrafts.ID
		}
		return "vendor.other-bot"
	})

	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if host.HasReadyLiveObservers() {
		t.Fatal("HasReadyLiveObservers must be false before boot")
	}
	if _, err := host.Call(context.Background(), ownedDrafts.ID+"/echo", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("boot failed: %v", err)
	}
	obs := host.ReadyLiveObservers()
	if len(obs) != 1 || obs[0].PluginID != ownedDrafts.ID || obs[0].Observe != pluginapi.SessionObserveOwned || !obs[0].AllowDrafts {
		t.Fatalf("unexpected ReadyLiveObservers: %+v", obs)
	}
	gen1 := obs[0].InstGen

	// 非归属会话必须被拒绝。
	if err := host.EmitSessionLiveTo(ownedDrafts.ID, gen1, pluginapi.SessionLiveFrame{
		SessionID: "s-other", Seq: 1, Phase: pluginapi.LivePhaseStreaming, Running: true, TextDelta: "secret",
	}, "vendor.other-bot"); err == nil {
		t.Fatal("non-owned session must be denied")
	} else {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
			t.Fatalf("expected CodePermissionDenied, got %v", err)
		}
	}

	// 归属会话允许投递且保留 TextDelta。
	if err := host.EmitSessionLiveTo(ownedDrafts.ID, gen1, pluginapi.SessionLiveFrame{
		SessionID: "s-mine", Seq: 1, Phase: pluginapi.LivePhaseStreaming, Running: true, TextDelta: "mine",
	}, ownedDrafts.ID); err != nil {
		t.Fatalf("owned session live emit failed: %v", err)
	}
	select {
	case got := <-gotCh:
		if got.SessionID != "s-mine" || got.TextDelta != "mine" {
			t.Fatalf("unexpected owned frame: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for owned live frame")
	}

	// 重启并重新拉起后实例代际递增：旧代际 gen1 帧绝不投递给新实例 gen2。
	if err := host.RestartPlugin(context.Background(), ownedDrafts.ID); err != nil {
		t.Fatalf("RestartPlugin: %v", err)
	}
	if _, err := host.EnsureReady(context.Background(), ownedDrafts.ID); err != nil {
		t.Fatalf("EnsureReady after restart: %v", err)
	}
	obs2 := host.ReadyLiveObservers()
	if len(obs2) != 1 || obs2[0].InstGen <= gen1 {
		t.Fatalf("expected incremented InstGen after restart, before=%d after=%+v", gen1, obs2)
	}
	if err := host.EmitSessionLiveTo(ownedDrafts.ID, gen1, pluginapi.SessionLiveFrame{
		SessionID: "s-mine", Seq: 2, Phase: pluginapi.LivePhaseIdle,
	}, ownedDrafts.ID); err != nil {
		t.Fatalf("stale generation emit should silently drop, got %v", err)
	}
	select {
	case leak := <-gotCh:
		t.Fatalf("stale generation frame must not reach restarted instance: %+v", leak)
	case <-time.After(60 * time.Millisecond):
	}

	// 停用插件后 HasReadyLiveObservers 立即回到 false。
	if err := host.SetUserEnabled(context.Background(), ownedDrafts.ID, false); err != nil {
		t.Fatalf("SetUserEnabled(false): %v", err)
	}
	if host.HasReadyLiveObservers() {
		t.Fatal("HasReadyLiveObservers must be false after observer is disabled")
	}
}
