// ui_lifecycle_test.go 验证 plume.sessions 的设置页 OnUIMount/OnUIUnmount 生命周期：
// 覆盖未知/已退役槽位拒绝、乱序 MountSeq 守卫、卸载立即取消在途统计查询并阻断过期 PublishUI。
package sessions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestSessionsUIUnmountCancelsInFlightStatsAndGuardsMountSeq(t *testing.T) {
	statsStarted := make(chan struct{}, 1)
	statsCanceled := make(chan struct{}, 1)
	blockStats := make(chan struct{}, 1)

	srv, _, svc := newServerWithService(pluginapi.Identity{ID: PluginID, Version: "1.0.0"})
	h := plugintest.New(t, srv,
		plugintest.WithSessionID("s-origin"),
		plugintest.WithConcurrency(4),
		plugintest.WithCapabilities(
			pluginapi.CapSessionPeer,
			pluginapi.CapUIPublish,
		),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionPeer, func(ctx context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			if req.Action != pluginapi.PeerActionStats {
				return marshalCap(t, pluginapi.PeerStatsResponse{}), nil
			}
			select {
			case <-blockStats:
				select {
				case statsStarted <- struct{}{}:
				default:
				}
				<-ctx.Done()
				select {
				case statsCanceled <- struct{}{}:
				default:
				}
				return pluginapi.CapabilityResult{}, ctx.Err()
			default:
				return marshalCap(t, ReceiptStats{MaxPairs: PeerPairLRULimit}), nil
			}
		}),
	)

	// 1. 未知槽位与已退役的 tool_card 槽位均拒绝且不记录挂载。
	for _, bad := range []pluginapi.UIMountRequest{
		{SurfaceID: "ext:plume.sessions:unknown", SlotID: "unknown-slot", Kind: pluginapi.UISlotPanel, MountSeq: 1},
		{SurfaceID: "ext:plume.sessions:send-message-card:c1", SlotID: "send-message-card", Kind: pluginapi.UISlotToolCard, MountSeq: 1},
	} {
		err := h.MountUI(bad)
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeNotFound {
			t.Fatalf("expected CodeNotFound for unsupported slot %+v, got %v", bad, err)
		}
	}

	// 2. 挂载设置表面（MountSeq=2）且乱序旧卸载（MountSeq=1）不得误卸。
	const setSurf = "ext:plume.sessions:settings"
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: setSurf,
		SlotID:    SettingsSlotID,
		Kind:      pluginapi.UISlotNativeSettings,
		MountSeq:  2,
	}); err != nil {
		t.Fatalf("MountUI(settings, seq=2) failed: %v", err)
	}
	if err := h.UnmountUI(pluginapi.UIUnmountBody{
		SurfaceID: setSurf,
		MountSeq:  1,
		Reason:    "stale",
	}); err != nil {
		t.Fatalf("stale UnmountUI(seq=1) returned error: %v", err)
	}
	if settings, unmounted := svc.surfaceLifecycleSnapshot(); settings != 1 || unmounted != 0 {
		t.Fatalf("stale unmount must preserve seq=2 settings: settings=%d unmounted=%d", settings, unmounted)
	}
	if err := h.UnmountUI(pluginapi.UIUnmountBody{
		SurfaceID: setSurf,
		MountSeq:  2,
		Reason:    "closed",
	}); err != nil {
		t.Fatalf("UnmountUI(seq=2) failed: %v", err)
	}
	if settings, unmounted := svc.surfaceLifecycleSnapshot(); settings != 0 || unmounted != 1 {
		t.Fatalf("expected settings=0 unmounted=1 after seq=2 unmount, got settings=%d unmounted=%d", settings, unmounted)
	}
	svc.mu.Lock()
	activeAfterUnmount := svc.settingsActive
	svc.mu.Unlock()
	if activeAfterUnmount {
		t.Fatal("settingsActive must reset to false after all mounted settings surfaces unmount")
	}

	// 3. 在途统计查询阻塞期间卸载设置表面：必须立刻取消在途查询。
	const blockSurf = "ext:plume.sessions:settings:block"
	blockStats <- struct{}{}
	mountDone := make(chan error, 1)
	go func() {
		mountDone <- h.MountUI(pluginapi.UIMountRequest{
			SurfaceID: blockSurf,
			SlotID:    SettingsSlotID,
			Kind:      pluginapi.UISlotNativeSettings,
			MountSeq:  3,
		})
	}()

	select {
	case <-statsStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight stats query to start")
	}

	if err := svc.handleUIUnmount(context.Background(), pluginapi.UIUnmountBody{
		SurfaceID: blockSurf,
		MountSeq:  3,
		Reason:    "unmounted_while_inflight",
	}, nil); err != nil {
		t.Fatalf("handleUIUnmount(inflight) failed: %v", err)
	}

	select {
	case <-statsCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight stats query was not canceled on unmount")
	}
	select {
	case <-mountDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight MountUI to exit")
	}
	if settings, unmounted := svc.surfaceLifecycleSnapshot(); settings != 0 || unmounted != 2 {
		t.Fatalf("unexpected final sessions surface counts: settings=%d unmounted=%d", settings, unmounted)
	}
}
