// mount_backoff_test.go 验证声明式轻槽位在 MountUI 失败时按指数退避冷却，且在成功、换代或清理后即时复位。
package htmlhost

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestEnsureNativeSlotMountedExponentialBackoffAndReset(t *testing.T) {
	rt := newFakeRuntime()
	var mountErrMu sync.Mutex
	var mountErr error = pluginapi.NewError(pluginapi.CodeBusy, "maximum running plugin processes reached")
	errReported := make(chan error, 16)

	rt.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		mountErrMu.Lock()
		err := mountErr
		mountErrMu.Unlock()
		if err != nil {
			return nil, "", err
		}
		return json.RawMessage(`{"ok":true}`), "inst-1", nil
	}

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	mgr := NewManager(ManagerConfig{
		Runtime: rt,
		OnError: func(_ string, err error) {
			errReported <- err
		},
	})
	t.Cleanup(mgr.Close)
	mgr.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	mgr.EnsureNativeSlotMounted("com.demo.quote", "gen1", "welcome", "ext:com.demo.quote:welcome", pluginapi.UISlotWelcomeLine)
	<-rt.mountCh
	<-errReported

	for i := 0; i < 5; i++ {
		mgr.EnsureNativeSlotMounted("com.demo.quote", "gen1", "welcome", "ext:com.demo.quote:welcome", pluginapi.UISlotWelcomeLine)
	}
	select {
	case req := <-rt.mountCh:
		t.Fatalf("unexpected retry during 2s backoff window: %+v", req)
	case <-time.After(40 * time.Millisecond):
	}

	advance(mountBackoffBase)
	mgr.EnsureNativeSlotMounted("com.demo.quote", "gen1", "welcome", "ext:com.demo.quote:welcome", pluginapi.UISlotWelcomeLine)
	<-rt.mountCh
	<-errReported

	advance(3 * time.Second)
	mgr.EnsureNativeSlotMounted("com.demo.quote", "gen1", "welcome", "ext:com.demo.quote:welcome", pluginapi.UISlotWelcomeLine)
	select {
	case req := <-rt.mountCh:
		t.Fatalf("unexpected retry before 4s exponential backoff elapsed: %+v", req)
	case <-time.After(40 * time.Millisecond):
	}

	mgr.ClearStoppedInstanceMounts("com.demo.quote", 0, 0)
	mountErrMu.Lock()
	mountErr = nil
	mountErrMu.Unlock()
	mgr.EnsureNativeSlotMounted("com.demo.quote", "gen1", "welcome", "ext:com.demo.quote:welcome", pluginapi.UISlotWelcomeLine)
	select {
	case <-rt.mountCh:
	case <-time.After(time.Second):
		t.Fatal("expected immediate MountUI retry after ClearStoppedInstanceMounts")
	}
}
