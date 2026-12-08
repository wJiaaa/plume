package steward

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestNewActiveStateDefaultsAndInvariants(t *testing.T) {
	st := NewActiveState("vendor.alpha", "  ", pluginapi.StewardObserveAll, 1700000000)
	if !st.Active || st.PluginID != "vendor.alpha" || st.DisplayName != "vendor.alpha" {
		t.Fatalf("unexpected fallback displayName state: %+v", st)
	}
	if st.ObserveScope != pluginapi.StewardObserveAll || st.ManageScope != pluginapi.StewardManageSessions || !st.ForbidAlwaysOK {
		t.Fatalf("unexpected steward invariants: %+v", st)
	}
	if st.StartedAtUnix != 1700000000 {
		t.Fatalf("unexpected startedAtUnix: %d", st.StartedAtUnix)
	}

	named := NewActiveState("vendor.beta", "  Beta Steward  ", pluginapi.StewardObserveNone, 42)
	if named.DisplayName != "Beta Steward" {
		t.Fatalf("expected trimmed display name, got %q", named.DisplayName)
	}
}

func TestControllerLifecycleAndIdempotentNotifications(t *testing.T) {
	ctrl := New()
	if st := ctrl.State(); st.Active {
		t.Fatalf("new controller must start inactive, got %+v", st)
	}

	var events []pluginapi.StewardControlState
	ctrl.SetCallback(func(st pluginapi.StewardControlState) {
		events = append(events, st)
	})

	// 初始状态下 Clear / ClearIfPlugin 均不触发冗余回调。
	ctrl.Clear()
	if ctrl.ClearIfPlugin("vendor.a") {
		t.Fatal("ClearIfPlugin on inactive controller must return false")
	}
	if len(events) != 0 {
		t.Fatalf("expected 0 callbacks on no-op clear, got %d", len(events))
	}

	// 首次 Claim 触发激活通知；相同状态重复 Set 不重复通知。
	stateA := NewActiveState("vendor.a", "Plugin A", pluginapi.StewardObserveAll, 100)
	got, err := ctrl.Claim(func(commit func(pluginapi.StewardControlState)) error {
		commit(stateA)
		return nil
	})
	if err != nil || got != stateA {
		t.Fatalf("Claim A failed: got=%+v err=%v", got, err)
	}
	ctrl.Set(stateA)
	if len(events) != 1 || events[0] != stateA {
		t.Fatalf("expected exactly 1 callback for idempotent Set, got %+v", events)
	}

	// Claim 返回错误时不改变状态也不通知。
	wantErr := errors.New("denied")
	if _, err := ctrl.Claim(func(func(pluginapi.StewardControlState)) error {
		return wantErr
	}); !errors.Is(err, wantErr) {
		t.Fatalf("expected %v, got %v", wantErr, err)
	}
	if ctrl.State() != stateA || len(events) != 1 {
		t.Fatalf("failed Claim must not mutate state or notify: state=%+v events=%d", ctrl.State(), len(events))
	}

	// 独占切换到 Plugin B。
	stateB := NewActiveState("vendor.b", "Plugin B", pluginapi.StewardObserveNone, 200)
	if _, err := ctrl.Claim(func(commit func(pluginapi.StewardControlState)) error {
		commit(stateB)
		return nil
	}); err != nil {
		t.Fatalf("Claim B failed: %v", err)
	}

	// ClearIfPlugin 传旧插件 ID 绝不误清当前代管插件。
	if ctrl.ClearIfPlugin("vendor.a") {
		t.Fatal("ClearIfPlugin with stale plugin id must return false")
	}
	if ctrl.State().PluginID != "vendor.b" {
		t.Fatalf("stale ClearIfPlugin cleared active owner: %+v", ctrl.State())
	}

	// ClearIfPlugin 传当前插件 ID 原子收回并通知。
	if !ctrl.ClearIfPlugin("vendor.b") {
		t.Fatal("ClearIfPlugin with active plugin id must return true")
	}
	if ctrl.State().Active {
		t.Fatalf("expected inactive state after ClearIfPlugin, got %+v", ctrl.State())
	}
	if len(events) != 3 || events[0].PluginID != "vendor.a" || events[1].PluginID != "vendor.b" || events[2].Active {
		t.Fatalf("unexpected notification sequence: %+v", events)
	}
}

func TestControllerClaimCallbackRunsOutsideExternalLockAndAllowsStateRead(t *testing.T) {
	ctrl := New()
	var extMu sync.RWMutex
	var callbackSawState pluginapi.StewardControlState

	ctrl.SetCallback(func(st pluginapi.StewardControlState) {
		// 回调重入读取 Controller.State 并获取外部写锁，验证不会发生自锁或 ABBA 死锁。
		extMu.Lock()
		callbackSawState = ctrl.State()
		extMu.Unlock()
	})

	stateA := NewActiveState("vendor.reentrant", "Reentrant", pluginapi.StewardObserveNone, 1)
	got, err := ctrl.Claim(func(commit func(pluginapi.StewardControlState)) error {
		extMu.RLock()
		defer extMu.RUnlock()
		commit(stateA)
		return nil
	})
	if err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	if got != stateA || callbackSawState != stateA {
		t.Fatalf("unexpected state: got=%+v cb=%+v", got, callbackSawState)
	}
}

func TestControllerConcurrentClaimClearAndCallbackSerialization(t *testing.T) {
	ctrl := New()
	var (
		inCallback atomic.Int32
		overlap    atomic.Bool
		cbMu       sync.Mutex
		lastCB     pluginapi.StewardControlState
		cbCount    int
	)
	ctrl.SetCallback(func(st pluginapi.StewardControlState) {
		if inCallback.Add(1) > 1 {
			overlap.Store(true)
		}
		// 回调期间读取 State() 与实际传入值应保持一致（因为 notifyMu 串行化了所有写者）。
		if observed := ctrl.State(); observed != st {
			t.Errorf("callback observed mismatched state: arg=%+v live=%+v", st, observed)
		}
		cbMu.Lock()
		lastCB = st
		cbCount++
		cbMu.Unlock()
		inCallback.Add(-1)
	})

	const workers = 12
	const iters = 80
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			id := fmt.Sprintf("vendor.w%d", worker)
			for i := 0; i < iters; i++ {
				switch i % 4 {
				case 0:
					_, _ = ctrl.Claim(func(commit func(pluginapi.StewardControlState)) error {
						commit(NewActiveState(id, id, pluginapi.StewardObserveAll, int64(i+1)))
						return nil
					})
				case 1:
					_ = ctrl.State()
				case 2:
					ctrl.ClearIfPlugin(id)
				case 3:
					ctrl.Clear()
				}
			}
		}(w)
	}
	wg.Wait()

	// 最终强制清零后，最后一次回调与当前实时状态必须完全收敛一致。
	ctrl.Clear()
	if overlap.Load() {
		t.Fatal("steward callbacks overlapped concurrently; notifyMu serialization broken")
	}
	cbMu.Lock()
	finalCB := lastCB
	total := cbCount
	cbMu.Unlock()
	if total == 0 {
		t.Fatal("expected at least one state change callback")
	}
	if finalCB != ctrl.State() || finalCB.Active {
		t.Fatalf("final callback state diverged from controller state: cb=%+v live=%+v", finalCB, ctrl.State())
	}
}
