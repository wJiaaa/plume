package turnctl

import (
	"context"
	"testing"
	"time"
)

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
