// queue_persist.go 封装基于 Runtime.DBWriter 的 FIFO 队列写盘闭环，杜绝乱序复活。
package turnctl

import (
	"context"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// SubmitQueueDB 按 FIFO 顺序串行执行队列写库任务，统一经 Runtime.DBWriter 杜绝乱序复活；
// 极简无头测试未初始化 DBWriter 时同步内联执行以保持严格顺序。
func (t *Controller) SubmitQueueDB(fn func()) {
	if fn == nil {
		return
	}
	if t.App.RT != nil && t.App.RT.DBWriter != nil {
		t.App.RT.DBWriter.Submit(fn)
		return
	}
	fn()
}

// RemoveQueueItemDB 从 SQLite 队列表中异步移除指定项。
func (t *Controller) RemoveQueueItemDB(sid, itemID string) {
	a := t.App
	if sid == "" || a.RT == nil || a.RT.Store == nil {
		return
	}
	rt, store := a.RT, a.RT.Store
	t.SubmitQueueDB(func() {
		if err := store.RemoveQueueItem(context.Background(), sid, itemID); err != nil {
			rt.Dispatch(func() { a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
		}
	})
}

// PersistQueueItem 将队列项写入 SQLite 并在回流主线程时仅回填元数据，不整结构体覆盖。
func (t *Controller) PersistQueueItem(view *state.SessionView, item session.QueueItem, prependSteps int) {
	a := t.App
	if view.Id == "" || a.RT == nil || a.RT.Store == nil {
		return
	}
	rt, store, sid := a.RT, a.RT.Store, view.Id
	t.SubmitQueueDB(func() {
		var (
			saved session.QueueItem
			err   error
		)
		if item.Steered {
			saved, err = store.PushSteered(context.Background(), sid, item)
		} else {
			saved, err = store.Enqueue(context.Background(), sid, item)
			if err == nil && prependSteps > 0 {
				err = store.MoveQueueItem(context.Background(), sid, saved.ID, -prependSteps)
			}
		}
		rt.Dispatch(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"})
				return
			}
			for i := range view.Queue {
				if view.Queue[i].ID == item.ID {
					if saved.ID != "" {
						view.Queue[i].ID = saved.ID
					}
					if saved.CreatedAt != 0 {
						view.Queue[i].CreatedAt = saved.CreatedAt
					}
					break
				}
			}
		})
	})
}
