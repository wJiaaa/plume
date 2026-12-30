// draft_adopt.go 负责首轮新建会话草稿转正、面板过继与孤儿空会话异步回收。
package turnctl

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func (t *Controller) finishOrphanDeletionOnUI(sessionID string, delErr error) {
	if delErr == nil && t.App != nil {
		// 写队列可能已关闭，补偿成功后先摘除在途重读已经发布的空会话。
		t.App.RemoveSessionSummaries(map[string]bool{sessionID: true})
		t.App.SidebarSignals().BumpSessions()
	}
	if delErr != nil {
		log.Printf("plume: delete orphan draft session %q failed: %v", sessionID, delErr)
		if t.App != nil {
			t.App.SetErrorText(delErr.Error())
			t.App.BumpChatBanner()
			t.App.PushToast(ui.Toast{Title: locales.AppHistoryUpdateFailedToast(delErr.Error()), Type: "error"})
			t.App.SidebarSignals().BumpSessions()
		}
	}
	if t.Sessions != nil {
		t.Sessions.ReloadSessions()
	}
}

func (t *Controller) recycleOrphanDraftSessionIfUnowned(sid string, expected *state.SessionView) {
	a := t.App
	if a == nil || sid == "" || a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil {
		return
	}
	// 若该 ID 已归属其他存活会话视图，则严禁误删对方的持久记录。
	if existing := a.Views[sid]; existing != nil && existing != expected && !existing.Disposed {
		return
	}
	rt, store, update := a.RT, a.RT.Data.Store, a.RT.DispatchFn()
	baseCtx := cmp.Or(rt.LifeCtx, context.Background())
	doneTurn := rt.TrackTurn()
	go func() {
		defer doneTurn()
		delErr := store.DeleteOrphan(baseCtx, sid)
		if update != nil {
			update(func() {
				t.finishOrphanDeletionOnUI(sid, delErr)
			})
		} else if delErr != nil {
			log.Printf("plume: delete orphan draft session %q failed: %v", sid, delErr)
		}
	}()
}

// AdoptDraft 是新对话在会话库里建好了：记到它的 id 下，人还停在新对话上的话就换成它；
// 返回 true 表示草稿视图已成功接纳，false 表示该草稿已被丢弃或存在 ID 冲突。
func (t *Controller) AdoptDraft(view *state.SessionView, summary session.Summary) bool {
	return t.adoptDraft(view, summary, false)
}

// adoptDraftForTurn 在 UI 主线程同步完成首轮草稿转正与面板过继，并按会话实际归属决定删库与唯一一次 FinishReply。
// 返回 true 表示正式会话与页面归属已就绪且本轮未取消，可安全进入工作区准备与模型工具调用。
func (t *Controller) adoptDraftForTurn(
	ctx context.Context,
	snap *turnLaunchSnapshot,
	summary session.Summary,
	curReply *statetranscript.ChatMessage,
) bool {
	rt := snap.rt
	store := rt.Data.Store
	wait := snap.draftAdoptTimeout
	if wait <= 0 {
		wait = defaultDraftAdoptTimeout
	}

	adoptCtx, cancelAdopt := context.WithTimeout(ctx, wait)
	adopted := false
	// 因为首轮工具调用必须命中过继后的正式会话面板与浏览器会话池，
	// 所以经 Runtime.CallUI 同步等待主线程完成 adoptDraft，并借其取消/超时原子守卫阻止失效闭包迟发。
	ranOnUI := rt.CallUI(adoptCtx, func() {
		adopted = t.adoptDraft(snap.view, summary, snap.planModeSnap)
		if adopted {
			if t.NotifyPopoutWindows != nil {
				t.NotifyPopoutWindows()
			} else {
				deskwin.NotifyPopoutWindows(t.App)
			}
		}
	})
	adoptErr := adoptCtx.Err()
	cancelAdopt()

	if !ranOnUI {
		// 因为 CallUI 拦截了接管闭包且永不迟发，新建会话尚未归属 UI，须经脱离超时上下文回收孤儿空会话。
		delErr := store.DeleteOrphan(ctx, summary.ID)
		if ctx.Err() != nil {
			snap.UpdateAndNotify(func() {
				t.FinishReply(snap.view, curReply, agent.TurnResult{Reply: llm.Message{StopReason: llm.StopAborted}}, nil)
				t.finishOrphanDeletionOnUI(summary.ID, delErr)
			})
			return false
		}
		if adoptErr == nil {
			adoptErr = context.Canceled
		}
		err := fmt.Errorf("bind draft session %s: %w", summary.ID, adoptErr)
		if delErr != nil {
			err = fmt.Errorf("%w (cleanup failed: %w)", err, delErr)
		}
		snap.UpdateAndNotify(func() {
			t.FinishReply(snap.view, curReply, agent.TurnResult{}, err)
			t.finishOrphanDeletionOnUI(summary.ID, delErr)
		})
		return false
	}

	if !adopted {
		// 因为草稿已弃置或存在 ID 冲突且 adoptDraft 内部已按归属决策回收孤儿，此处仅补唯一一次回复收尾并中止本轮。
		snap.UpdateAndNotify(func() {
			t.FinishReply(snap.view, curReply, agent.TurnResult{Reply: llm.Message{StopReason: llm.StopAborted}}, nil)
		})
		return false
	}

	if ctx.Err() != nil {
		// 因为停止发生在接管执行期间或刚接管完成后，会话、面板与队列已归属 UI，不得删库，仅做唯一一次取消收尾。
		snap.UpdateAndNotify(func() {
			t.FinishReply(snap.view, curReply, agent.TurnResult{Reply: llm.Message{StopReason: llm.StopAborted}}, nil)
			if t.Sessions != nil {
				t.Sessions.ReloadSessions()
			}
		})
		return false
	}

	return true
}

func (t *Controller) adoptDraft(view *state.SessionView, summary session.Summary, planMode bool) bool {
	a := t.App
	sid := strings.TrimSpace(summary.ID)
	if a == nil || sid == "" {
		return false
	}
	if view == nil || view.Disposed {
		t.recycleOrphanDraftSessionIfUnowned(sid, view)
		return false
	}
	// 同一活指针已接管该正式 ID 时幂等返回，绝不重复写盘队列、重复过继面板或重复广播开窗。
	if a.Views != nil && a.Views[sid] == view && view.Id == sid {
		return true
	}
	// 同一主线程回调内先核对视图，再受理队列。拒收时原草稿继续持有完整待发项。
	if !a.CanAttachSessionView(sid, view) || !t.submitDraftQueue(view, sid) {
		t.recycleOrphanDraftSessionIfUnowned(sid, view)
		return false
	}
	if !a.AttachSessionView(sid, view) {
		t.recycleOrphanDraftSessionIfUnowned(sid, view)
		return false
	}
	a.InsertSessionSummary(summary, 0)
	_, _ = a.AgentRuntime.Workflow.PromoteDraftPerm(sid)
	if planMode {
		a.AgentRuntime.Workflow.EnsureInit()
		a.AgentRuntime.Workflow.PlanModeBySess[sid] = true
		if a.RT != nil && a.RT.Agent != nil {
			a.RT.Agent.SetLivePlanMode(sid, true)
		}
	}
	if a.RT != nil && a.RT.Agent != nil {
		for _, item := range view.Queue {
			if item.Steered {
				a.RT.Agent.DeliveryBus().PushSteered(sid, item)
			}
		}
	}
	if a.DraftView() != view {
		return true
	}
	a.Composer.DraftModelID = ""
	a.Composer.DraftThinkingEffort = ""
	a.Composer.DraftServiceTier = ""
	if planMode {
		a.AgentRuntime.Workflow.PlanDraftMode = false
		a.AgentRuntime.Workflow.BumpPlanModeRev()
	}
	// 因为当前草稿面板与浏览器草稿池归属正在转正的 view，即便建库期间主窗已切去其他会话也须同步过继，
	// 且下层 panelCtrl.AdoptDraft 与 MigrateDraftBrowserSession 不会抢夺非空主窗焦点。
	if t.AdoptDraftPanel != nil {
		t.AdoptDraftPanel(sid)
	}
	if a.CurrentID == "" {
		a.ActivePane().SessionID = sid
		a.ReplaceCurrentHistory("", sid)
		a.CommitActiveSession(sid)
	}
	// 主窗换到正式 ID 后才摘草稿：先摘会让界面短暂认成空对话，把正在下落的输入框动画打断。
	a.DetachDraftView(view)
	if t.OnSessionOpened != nil {
		t.OnSessionOpened(sid)
	}
	if t.Sessions != nil && t.Sessions.OnSplitSessionOpened != nil {
		t.Sessions.OnSplitSessionOpened(sid)
	} else {
		a.SyncSplitOnSessionOpened(sid)
	}
	a.SyncStageNav()
	a.SidebarSignals().BumpSessions()
	a.ViewSignal(sid, view).BumpLifecycle()
	a.SyncAnyRunning()
	return true
}
