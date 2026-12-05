// sidechat_concurrency_test.go 回归验证后台工具协程调用 Status / ClearChildQueue 经 UI 线程同步不产生竞态且返回真实计数。
package sidechat

import (
	"context"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/session"
)

func TestAppParentControllerSyncQueueAndStatusUnderAsyncUI(t *testing.T) {
	uiCh := make(chan func(), 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for fn := range uiCh {
			fn()
		}
	}()
	t.Cleanup(func() {
		close(uiCh)
		<-done
	})

	rt := state.NewRuntime(state.RuntimeOptions{
		Dispatch: func(fn func()) {
			uiCh <- fn
		},
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT: rt,
		Views: map[string]*state.SessionView{
			"p-sync": {
				Id: "p-sync",
				Queue: []session.QueueItem{
					{ID: "u1", Origin: "user", Text: "keep"},
					{ID: "c1", Origin: "child", Text: "drop1"},
					{ID: "c2", Origin: "child", Text: "drop2"},
				},
			},
		},
	}
	p := New(a, nil)
	ctrl := &appParentController{plugin: p}

	st := ctrl.Status("p-sync")
	if st.QueuedCount != 3 {
		t.Fatalf("expected QueuedCount=3, got %+v", st)
	}

	cleared, err := ctrl.ClearChildQueue(context.Background(), "p-sync")
	if err != nil {
		t.Fatalf("ClearChildQueue failed: %v", err)
	}
	if cleared != 2 {
		t.Fatalf("expected ClearChildQueue to return 2 cleared child items, got %d", cleared)
	}

	stAfter := ctrl.Status("p-sync")
	if stAfter.QueuedCount != 1 {
		t.Fatalf("expected 1 user queue item remaining, got %+v", stAfter)
	}
}
