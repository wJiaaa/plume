// session_selection.go 协调会话模型和思考档位的乐观更新与串行写入。
package sessionctl

import (
	"context"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// 模型与引擎一起提交。档位有独立的确认顺序，后改档位不能吞掉先前的模型失败。
type selectionKey struct {
	id    string
	model bool
}

type selectionWrites struct {
	revision   uint64
	committed  session.ModelChange
	afterWrite func(bool)
}

// AwaitModelWrite 在模型写入尚未确认时登记该会话的重发动作。后续选择取代当前写入时取消旧动作。
func (s *Controller) AwaitModelWrite(id string, resume func(bool)) bool {
	if s == nil {
		return false
	}
	writes := s.selectionWrites[selectionKey{id: id, model: true}]
	if writes == nil {
		return false
	}
	revision := writes.revision
	writes.afterWrite = func(saved bool) { resume(saved && writes.revision == revision) }
	return true
}

func (s *Controller) sessionRow(id string) *session.Summary {
	for i := range s.App.Sessions {
		if s.App.Sessions[i].ID == id {
			return &s.App.Sessions[i]
		}
	}
	return nil
}

// SaveSelection 在主线程预览选择，按字段过滤过期回包。刚转正的会话可能还未加入侧栏。
func (s *Controller) SaveSelection(id string, change session.ModelChange) bool {
	a := s.App
	row := s.sessionRow(id)
	if a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil {
		if err := s.enqueueSelection(id, row, change); err != nil {
			a.PushToast(ui.Toast{Title: locales.AppHistoryUpdateFailedToast(err.Error()), Type: "error"})
			return false
		}
	}
	if row != nil {
		change.Apply(row)
	}
	s.selectionRevision++
	return true
}

func (s *Controller) enqueueSelection(id string, row *session.Summary, change session.ModelChange) error {
	rt := s.App.RT
	store, dispatch := rt.Data.Store, rt.DispatchFn()
	key := selectionKey{id: id, model: change.Model != ""}
	writes := s.selectionWrites[key]
	if writes == nil {
		writes = &selectionWrites{}
		if row != nil {
			writes.committed = session.ModelChange{Model: row.Model, HarnessID: row.HarnessID, ThinkingEffort: row.ThinkingEffort}
		}
	}
	revision := writes.revision + 1
	var writeErr error
	accepted := rt.Data.DBWriter.Submit(func() {
		updated, err := store.SetModelThinkingAndHarness(context.Background(), id, change.Model, change.ThinkingEffort, change.HarnessID, change.UpdateHarness)
		if dispatch != nil {
			dispatch(func() { s.finishSelection(key, writes, revision, updated, err) })
		} else {
			writeErr = err
		}
	})
	if !accepted {
		return context.Canceled
	}
	if dispatch == nil {
		// 无头环境没有异步回包入口，仍按同一写队列顺序确认提交结果。
		rt.FlushDB()
		return writeErr
	}
	if s.selectionWrites == nil {
		s.selectionWrites = make(map[selectionKey]*selectionWrites)
	}
	writes.revision = revision
	s.selectionWrites[key] = writes
	return nil
}

func (s *Controller) finishSelection(key selectionKey, writes *selectionWrites, revision uint64, updated session.Summary, err error) {
	if s.selectionWrites[key] != writes {
		return
	}
	// 写队列和主线程均按提交顺序派发，后一次失败时回到最近成功的值。
	if err == nil {
		writes.committed = session.ModelChange{Model: updated.Model, HarnessID: updated.HarnessID, ThinkingEffort: updated.ThinkingEffort}
	}
	if revision != writes.revision {
		return
	}
	delete(s.selectionWrites, key)
	if writes.afterWrite != nil {
		defer writes.afterWrite(err == nil)
	}
	row := s.sessionRow(key.id)
	if row != nil {
		if key.model {
			row.Model, row.HarnessID = writes.committed.Model, writes.committed.HarnessID
		} else {
			row.ThinkingEffort = writes.committed.ThinkingEffort
		}
	}
	a := s.App
	if err != nil {
		if view := a.Views[key.id]; key.model && view != nil {
			view.PendingResend = nil
		}
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		if key.id == a.ActiveSessionID() {
			a.SyncSessionModelAndEffortOnSwitch()
		}
	}
	a.Signals.Notify(kit.DomainSidebar, kit.DomainComposer, kit.DomainOverlays)
}
