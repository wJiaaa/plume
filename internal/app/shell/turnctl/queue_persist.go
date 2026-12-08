// queue_persist.go 封装基于 Runtime.DBWriter 的 FIFO 队列写盘闭环，以及外部引擎运行期协作回报的实时插话投递与持久化。
package turnctl

import (
	"cmp"
	"context"
	"log"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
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

// TrySteerActiveEngineCollab 尝试将 CollabHub 就绪的协作回报实时注入正在运行的外部执行引擎回合；
// 外部引擎拒绝或报错时将批次退回 ready 队列，若此时回合恰已结束则立刻触发空闲唤醒，避免子智能体回报死锁或丢失。
func (t *Controller) TrySteerActiveEngineCollab(view *state.SessionView, hub *delivery.CollabHub) bool {
	if t == nil || t.App == nil || t.App.RT == nil || t.EngineRunner == nil || view == nil || view.Id == "" || view.Disposed || hub == nil {
		return false
	}
	run, ok := t.lookupActiveEngine(view.Id)
	if !ok {
		return false
	}
	batch, ok := hub.ConsumeBoundary(view.Id, false, nil, true)
	if !ok || batch.Empty() || strings.TrimSpace(batch.Text) == "" {
		return false
	}
	var meta *session.RecordDeliveryMeta
	if ds, hasMeta := batch.DeliverySummary(); hasMeta {
		meta = &session.RecordDeliveryMeta{Kind: ds.Kind, SourceSession: ds.SourceSession, Status: ds.Status, Summary: ds.Summary, Details: ds.Details}
	}
	rt, runner, sid := t.App.RT, t.EngineRunner, view.Id
	parentCtx := cmp.Or(rt.LifeCtx, context.Background())
	ro := run.readOnly
	rt.Spawn(func() {
		steerCtx, cancel := context.WithTimeout(parentCtx, engineSteerTimeout)
		defer cancel()
		accepted, _, err := runner.SteerEngineTurn(steerCtx, run.pluginID, EngineTurnSteerRequest{
			TurnID:         run.turnID,
			SessionID:      run.sessionID,
			EngineID:       run.engineID,
			Text:           batch.Text,
			PermissionMode: run.permissionMode,
			ReadOnly:       &ro,
		})
		if err != nil || !accepted {
			hub.RestoreReady(sid, batch)
			rt.Dispatch(func() {
				if !view.Disposed && view.Cancel == nil && t.WakeCollabSession != nil && hub.ReadyCount(sid) > 0 {
					t.WakeCollabSession(sid)
				}
			})
			return
		}
		t.applyAcceptedEngineCollabDelivery(parentCtx, view, run, batch.Text, meta)
	})
	return true
}

func (t *Controller) applyAcceptedEngineCollabDelivery(parentCtx context.Context, view *state.SessionView, run activeEngineRun, text string, meta *session.RecordDeliveryMeta) {
	rt := t.App.RT
	if run.acc != nil {
		if handled, seq, postFn := run.acc.acceptMidTurnDelivery(parentCtx, rt.Store, run.sessionID, text, meta); handled {
			if postFn != nil {
				postFn()
			}
			return
		} else {
			t.dispatchDeliveryBubbleToView(view, text, meta, seq)
			return
		}
	}
	seq := persistMidTurnDeliveryMessage(parentCtx, rt.Store, run.sessionID, text, meta)
	t.dispatchDeliveryBubbleToView(view, text, meta, seq)
}

func (acc *engineTurnAcc) acceptMidTurnDelivery(ctx context.Context, store *session.Store, sessionID, text string, meta *session.RecordDeliveryMeta) (bool, int, func()) {
	acc.sem <- struct{}{}
	if !acc.finished && acc.hasContentLocked() && meta != nil && acc.cb.OnDelivery != nil {
		snap := acc.takeStepSnapLocked()
		acc.stepIdx++
		acc.startedAt = time.Now().UnixMilli()
		nextStep := acc.stepIdx
		savedSeq := -1
		if len(acc.pendingSteps) == 0 && snap.allToolsDone() {
			_, savedSeq, _ = acc.persistStepSnapLocked(ctx, snap, llm.StopToolUse, "", nil, nil)
		} else {
			acc.pendingSteps = append(acc.pendingSteps, snap)
		}
		delivSeq := persistMidTurnDeliveryMessage(ctx, store, sessionID, text, meta)
		<-acc.sem
		onStepSaved, onDelivery, onStepStart := acc.cb.OnStepSaved, acc.cb.OnDelivery, acc.cb.OnStepStart
		return true, delivSeq, func() {
			if savedSeq >= 0 {
				callIf2(onStepSaved, snap.stepIdx, savedSeq)
			}
			onDelivery(text, meta, delivSeq)
			callIf2(onStepStart, nextStep, -1)
		}
	}
	delivSeq := persistMidTurnDeliveryMessage(ctx, store, sessionID, text, meta)
	<-acc.sem
	return false, delivSeq, nil
}

func persistMidTurnDeliveryMessage(ctx context.Context, store *session.Store, sessionID, text string, meta *session.RecordDeliveryMeta) int {
	if store == nil || sessionID == "" {
		return -1
	}
	msg := llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: text}},
		Synthetic: true,
		MidTurn:   true,
		Timestamp: time.Now().UnixMilli(),
	}
	seq, err := store.AppendRecord(context.WithoutCancel(ctx), sessionID, session.Record{Message: msg, Delivery: meta})
	if err != nil {
		log.Printf("plume: persist mid-turn engine delivery for %q failed: %v", sessionID, err)
		return -1
	}
	return seq
}

func (t *Controller) dispatchDeliveryBubbleToView(view *state.SessionView, text string, meta *session.RecordDeliveryMeta, seq int) {
	if meta == nil {
		return
	}
	metaCopy := *meta
	t.App.RT.Dispatch(func() {
		if view == nil || view.Disposed {
			return
		}
		now := time.Now()
		msg := t.NewMessage(true, text, now)
		msg.Seq = seq
		msg.Delivery = &metaCopy
		msg.Done = true
		n := len(view.Messages)
		if n > 0 && isEmptyStreamingAssistant(view.Messages[n-1]) {
			tail := view.Messages[n-1]
			view.Messages = append(view.Messages[:n-1], msg, tail)
		} else {
			view.Messages = append(view.Messages, msg)
		}
		t.App.ResetTranscriptToLatestForSession(view)
	})
}
