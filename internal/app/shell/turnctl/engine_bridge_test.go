// engine_bridge_test.go 验证外部引擎同步屏障关闭期无竞态与 BindSessionSync 订阅随运行时生命周期释放。
package turnctl

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/workspace"
)

func TestEngineSyncBarrierShutdownDoesNotRaceOnUIWorkspaceDirty(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{})
	rt.ExpectAsyncDispatch()
	rt.BindDispatch(func(fn func()) { fn() })

	app := &state.App{RT: rt}
	ctrl := &Controller{App: app}
	ctrl.ensureEngineState()
	barrier := ctrl.barrier

	ws := t.TempDir()
	barrier.OnWorkspaceMutated(ws, "a.go", "b.go")
	snap1 := barrier.PeekDirtyForSession(ws, "s1")
	snap2 := barrier.PeekDirtyForSession(ws, "s2")
	if len(snap1.Paths) == 0 || len(snap2.Paths) == 0 {
		t.Fatalf("expected non-empty dirty snapshots before close, got %+v / %+v", snap1, snap2)
	}

	// 模拟应用进入关闭阶段：UI 派发器关闭后，多个在途外部引擎回合结束并尝试回写脏消费水位。
	rt.UI.Close()

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		sid := fmt.Sprintf("s%d", i+1)
		snap := workspace.DirtySnapshot{Version: snap1.Version, Paths: append([]string(nil), snap1.Paths...)}
		go func() {
			defer wg.Done()
			for range 20 {
				_ = barrier.PeekDirtyForSession(ws, sid)
				_ = barrier.ConsumeDirtyIfAcceptedForSession(ws, sid, snap)
			}
		}()
	}
	wg.Wait()
}

func TestBindSessionSyncHasRuntimeLifetime(t *testing.T) {
	for _, scenario := range []struct {
		name        string
		binds       int
		closeBefore bool
		wantClears  int
	}{
		{name: "重复接线只通知一次", binds: 2, wantClears: 1},
		{name: "关闭后释放应用订阅", binds: 1, closeBefore: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			runner := newMockActionResetEngineRunner()
			tc, _, app, store, _, _ := newEngineTestHarness(t, runner)
			ctx := context.Background()
			summary, err := store.Create(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var otherNotifications int
			store.OnDeleted(func(string) { otherNotifications++ })
			for range scenario.binds {
				tc.BindSessionSync()
			}
			if scenario.closeBefore {
				app.RT.Close(time.Second, nil, nil)
				tc.BindSessionSync()
				if app.RT.Ext.OnSessionTruncated != nil || app.RT.Ext.OnSessionForked != nil {
					t.Fatal("关闭后仍持有截断或分叉应用回调")
				}
			}
			if err := store.Delete(ctx, summary.ID); err != nil {
				t.Fatal(err)
			}
			runner.actionMu.Lock()
			clears := len(runner.clearedIDs)
			runner.actionMu.Unlock()
			if clears != scenario.wantClears {
				t.Errorf("删除会话调用旧 runner 次数=%d，期望=%d", clears, scenario.wantClears)
			}
			if otherNotifications != 1 {
				t.Errorf("独立 Store 订阅通知次数=%d，期望=1", otherNotifications)
			}
		})
	}
}
