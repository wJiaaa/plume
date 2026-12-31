// turn_runner.go 实现单轮对话执行驱动 StartTurn、续跑/截断重发、队列去插话与空闲压缩调度。
package turnctl

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// turnLaunchMeta 描述出队、协作唤醒或打断启动本轮时附加的来源与元数据，与 Delivery 正交避免误标 Synthetic。
type turnLaunchMeta struct {
	queueItemID     string
	origin          string
	fromPlugin      string
	displayText     string
	interruptedPrev bool
	outcomeReply    *session.RecordOutcomeReply
	peerMeta        *session.RecordPeerMeta
	collabBatch     *delivery.Batch
	peerGrants      []string
}

// StartTurn 拍齐主线程不可变快照并在 Runtime.Spawn 中启动单轮 Agent 执行，结果仅经 rt.Dispatch 回流主线程。
// 返回 true 表示本轮已通过启动守卫并进入执行；返回 false 表示被前置守卫拒绝（如文件撤销锁定中）。
func (t *Controller) StartTurn(view *state.SessionView, text string, images []llm.Content, isContinue bool, model pane.ComposerModel, fileRefs ...llm.FileAttachment) bool {
	return t.startTurnCore(view, text, images, isContinue, model, delivery.TurnCause{By: delivery.CauseHuman}, nil, turnLaunchMeta{}, fileRefs...)
}

func (t *Controller) rejectIfUndoing() bool {
	a := t.App
	if fc := a.AgentRuntime.Workflow.FileChanges; fc != nil && fc.Lock.IsUndoing() {
		a.PushToast(ui.Toast{Title: locales.FileUndoFailedToast(locales.FileUndoInProgressReason()), Type: "error"})
		return true
	}
	return false
}

func (t *Controller) startTurnCore(
	view *state.SessionView,
	text string,
	images []llm.Content,
	isContinue bool,
	model pane.ComposerModel,
	cause delivery.TurnCause,
	deliveryMeta *session.RecordDeliveryMeta,
	launchMeta turnLaunchMeta,
	fileRefs ...llm.FileAttachment,
) bool {
	_, ok := t.startTurnWithID(view, text, images, isContinue, model, cause, deliveryMeta, launchMeta, fileRefs...)
	return ok
}

func (t *Controller) startTurnWithID(
	view *state.SessionView,
	text string,
	images []llm.Content,
	isContinue bool,
	model pane.ComposerModel,
	cause delivery.TurnCause,
	deliveryMeta *session.RecordDeliveryMeta,
	launchMeta turnLaunchMeta,
	fileRefs ...llm.FileAttachment,
) (string, bool) {
	a := t.App
	if view == nil || view.Disposed || a.SessionList.PendingDeletes[view.Id] {
		return "", false
	}
	if t.rejectIfUndoing() {
		return "", false
	}
	// 只有通过启动守卫且写队列受理了出队操作，才能开始消费该消息。
	if launchMeta.queueItemID != "" && !t.RemoveQueueItemDB(view.Id, launchMeta.queueItemID) {
		return "", false
	}
	if view.Id != "" && a.RT != nil && a.RT.Agent != nil {
		// 主线程入口即刻抢占取消在途空闲压缩，封死创建后台协程前的竞态窗口。
		a.RT.Agent.DeliveryBus().CancelIdle(view.Id)
	}
	t.cancelRevealPump(view)
	t.flushTrailingReplyReveal(view)
	user, reply, displayText, wasFirstTurn := t.appendTurnMessagesOnUI(view, text, images, isContinue, model, deliveryMeta, launchMeta, fileRefs)
	ctx := t.armTurnCancelOnUI(view)
	snap := t.captureTurnLaunchSnapshot(view, user, reply, text, displayText, images, isContinue, wasFirstTurn, model, cause, deliveryMeta, launchMeta, fileRefs)
	snap.turnID = t.nextTurnID(snap.sessionID)
	if snap.sessionID != "" {
		t.setActiveTurnID(snap.sessionID, snap.turnID)
		if a.RT != nil && a.RT.Collab != nil {
			a.RT.Collab.BeginTurn(snap.sessionID, snap.turnID, cause)
		}
	}
	snap.UpdateAndNotify = func(fn func()) {
		snap.rt.Dispatch(func() {
			fn()
			if len(a.SessionWindows) > 0 {
				t.refreshPopoutAndTray()
			}
		})
	}
	snap.rt.Spawn(func() {
		t.runTurnInBackground(ctx, snap)
	})
	return snap.turnID, true
}

func (t *Controller) appendTurnMessagesOnUI(
	view *state.SessionView,
	text string,
	images []llm.Content,
	isContinue bool,
	model pane.ComposerModel,
	deliveryMeta *session.RecordDeliveryMeta,
	launchMeta turnLaunchMeta,
	fileRefs []llm.FileAttachment,
) (user, reply *statetranscript.ChatMessage, displayText string, wasFirstTurn bool) {
	a := t.App
	now := time.Now()
	wasFirstTurn = len(view.Messages) == 0 && !isContinue
	fromWelcome := view.Id == "" && wasFirstTurn
	if !isContinue {
		displayText = launchMeta.displayText
		if displayText == "" {
			displayText = kit.DeriveDisplayText(text, len(fileRefs) > 0)
		}
		user = t.NewMessage(true, text, now)
		user.DisplayText = displayText
		user.Images = images
		user.FileRefs = append([]llm.FileAttachment(nil), fileRefs...)
		user.Delivery = deliveryMeta
		user.Peer = clonePeerMeta(launchMeta.peerMeta)
		user.OutcomeReply = cloneOutcomeReply(launchMeta.outcomeReply)
		user.Origin = launchMeta.origin
		user.FromPlugin = launchMeta.fromPlugin
		if user.FromPlugin == "" && deliveryMeta != nil {
			user.FromPlugin = deliveryMeta.FromPlugin
		}
		user.Done = true
		if !fromWelcome {
			user.SentAt = now
		}
		view.Messages = append(view.Messages, user)
		view.RecordEnvProjectionMessage(user)
		if deliveryMeta == nil && launchMeta.peerMeta == nil {
			a.AnchorTranscriptToSentMessageForSession(view, user.Id)
		} else {
			a.ResetTranscriptToLatestForSession(view)
		}
	}
	reply = t.NewMessage(false, "", now)
	reply.StartedAt = now
	reply.ProviderID, reply.ModelID, reply.ThinkingOpen = model.ProviderID, model.ModelID, false
	view.LastStop = nil
	view.Messages = append(view.Messages, reply)
	turnhost.BumpComposerDraftForSession(a, view.Id)
	sig := a.ViewSignal(view.Id, view)
	sig.BumpMessages()
	sig.BumpRunning()
	return user, reply, displayText, wasFirstTurn
}

func (t *Controller) armTurnCancelOnUI(view *state.SessionView) context.Context {
	a := t.App
	parentCtx := a.RT.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	view.Cancel = cancel
	a.SyncKeepAwake()
	a.SyncAnyRunning()
	a.ViewSignal(view.Id, view).BumpRunning()
	if view.Id != "" {
		a.ClearPendingDoneNotify(view.Id)
		sidebarsess.SetSessionActivity(a, view.Id, statenav.ActivityNone)
	}
	return ctx
}

func (t *Controller) captureNewSessionProjectOnUI(sessionID string) (newProjectID, newCWD string) {
	if sessionID != "" {
		return "", ""
	}
	if curProj := t.App.CurrentProject(); curProj != nil {
		return curProj.ID, curProj.Path
	}
	return "", ""
}

func (t *Controller) ensureTurnSessionAndWorktree(
	ctx context.Context,
	snap *turnLaunchSnapshot,
	curReply *statetranscript.ChatMessage,
) (string, bool) {
	store, turnAgent := snap.rt.Data.Store, snap.rt.Agent
	sessionID := snap.sessionID
	if sessionID == "" {
		summary, err := store.CreateWithOptions(ctx, session.CreateOptions{
			ProjectID:      snap.newProjectID,
			CWD:            snap.newCWD,
			Model:          snap.modelSnap.Id,
			HarnessID:      snap.modelSnap.EngineMeta().HarnessID(),
			ThinkingEffort: snap.chosenEffortSnap,
			ServiceTier:    snap.chosenTierSnap,
		})
		if err != nil {
			snap.UpdateAndNotify(func() {
				if errors.Is(err, context.Canceled) || ctx.Err() != nil {
					t.FinishReply(snap.view, curReply, agent.TurnResult{Reply: llm.Message{StopReason: llm.StopAborted}}, nil)
					return
				}
				t.FinishReply(snap.view, curReply, agent.TurnResult{}, err)
			})
			return "", false
		}
		if ctx.Err() != nil {
			// 因为新会话尚未交接给 UI，取消后经脱离超时上下文回收孤儿空会话，删库失败一并上报并触发重读。
			delErr := store.DeleteOrphan(ctx, summary.ID)
			snap.UpdateAndNotify(func() {
				t.FinishReply(snap.view, curReply, agent.TurnResult{Reply: llm.Message{StopReason: llm.StopAborted}}, nil)
				t.finishOrphanDeletionOnUI(summary.ID, delErr)
			})
			return "", false
		}
		sessionID = summary.ID
		if len(snap.launchMeta.peerGrants) > 0 {
			if updated, gErr := store.AddPeerGrants(context.WithoutCancel(ctx), sessionID, snap.launchMeta.peerGrants); gErr == nil {
				summary = updated
			}
		}
		if snap.planModeSnap {
			if err := store.UpdateContext(context.WithoutCancel(ctx), sessionID, func(cur *session.ContextRecord) {
				cur.PlanMode = true
			}); err != nil {
				log.Printf("plume: persist initial plan mode (session=%q) failed: %v", sessionID, err)
			}
		}
		if snap.draftPermChoice != "" {
			if err := store.SetSessionPermissionMode(context.WithoutCancel(ctx), sessionID, string(snap.draftPermChoice), false); err != nil {
				log.Printf("plume: persist initial permission mode (session=%q) failed: %v", sessionID, err)
			}
		}
		if !t.adoptDraftForTurn(ctx, snap, summary, curReply) {
			return "", false
		}
		t.setActiveTurnID(sessionID, snap.turnID)
	}
	// 先让草稿绑定新会话，等待条和「查看终端」才能命中正在初始化的会话。
	if !t.prepareTurnWorkspaceForTurn(ctx, snap, store, sessionID, curReply) {
		return "", false
	}
	if ctx.Err() == nil && snap.wantAutoTitle && snap.titleModel != nil {
		t.StartAutoTitleAsync(snap.view, turnAgent, snap.titleModel, sessionID, snap.titleText, snap.titleProv, snap.titleModID, snap.titlePricing, snap.UpdateAndNotify)
	} else if ctx.Err() == nil && snap.wantEngineAutoTitle {
		t.StartEngineAutoTitleAsync(snap.view, sessionID, snap.titleText, snap.modelSnap, snap.UpdateAndNotify)
	}
	return sessionID, true
}

func (t *Controller) runTurnInBackground(ctx context.Context, snap turnLaunchSnapshot) {
	store, turnAgent := snap.rt.Data.Store, snap.rt.Agent
	curReply := snap.reply
	sessionID, ok := t.ensureTurnSessionAndWorktree(ctx, &snap, curReply)
	if !ok {
		if snap.launchMeta.collabBatch != nil && snap.rt != nil && snap.rt.Collab != nil && snap.rt.Collab.Hub() != nil {
			snap.rt.Collab.Hub().Restore(*snap.launchMeta.collabBatch, true, "turn_setup_failed")
		}
		if snap.sessionID != "" {
			finishCollabTurn(ctx, snap.rt, store, snap.sessionID, snap.turnID, "cancelled", "")
		}
		return
	}
	if snap.sessionID == "" && snap.rt != nil && snap.rt.Collab != nil {
		snap.rt.Collab.BeginTurn(sessionID, snap.turnID, snap.cause)
	}

	// 发送前实时按目标会话目录的 `.plume/config.json` 计算收紧后的权限、个性化覆写与重试策略。
	prepareTurnChatWorkspace(&snap.scopeSnap, sessionID, snap.chatWSSnap)
	promptParentID := ""
	if snap.isChildSnap {
		promptParentID = snap.parentIDSnap
	}
	effRes, promptCfg, retrySrc := resolveTurnProjectConfigForInputs(
		snap.rt,
		sessionID,
		promptParentID,
		snap.scopeSnap.CWD,
		snap.modelSnap.Name,
		snap.globalProjectSnap,
		snap.permInputsSnap,
	)
	promptCfg.ReadOnly = snap.planModeSnap
	promptCfg.Control = snap.controlSnap
	// 严禁把插件数据目录全局注入所有会话：仅当目标会话显式归属某插件时，才将该插件受控工作子目录纳入该会话免审批目录。
	sessionOwner := resolveTurnSessionOwner(ctx, store, sessionID, snap.ownerSnap)
	extraScratch := append([]string{promptCfg.ScratchDir}, resolveOwnedPluginScratchDirs(snap.scopeSnap.DataDir, sessionOwner)...)
	sessionops.PopulateLineageScratchDirs(snap.rt.Data.ScratchMgr, store, snap.sessionsSnap, &snap.scopeSnap, sessionID, extraScratch...)
	snap.streamOpts.RetrySource = retrySrc
	snap.UpdateAndNotify(func() {
		t.trackLivePermission(sessionID, snap.livePerm)
		if snap.onTurnStarted != nil {
			snap.onTurnStarted(sessionID, snap.parentIDSnap, snap.scopeSnap.CWD)
		}
	})
	extBundle := snap.rt.Ext.ExtBundle
	turnCWD := snap.scopeSnap.CWD
	if extBundle != nil && sessionID != "" {
		extBundle.OnTurnStarted(sessionID, turnCWD)
	}
	endTurn := turnAgent.DeliveryBus().BeginTurn(sessionID)
	var endOnce sync.Once
	finishBusTurn := func(outcome, replyText string) {
		endOnce.Do(func() {
			if extBundle != nil && sessionID != "" {
				extBundle.OnTurnEnded(sessionID, turnCWD)
			}
			endTurn()
			finishCollabTurn(ctx, snap.rt, store, sessionID, snap.turnID, outcome, replyText)
			if snap.rt.Ext.Wakeups != nil && sessionID != "" {
				snap.rt.Ext.Wakeups.MarkTurnEnded(sessionID, "")
			}
		})
	}
	defer finishBusTurn("cancelled", "")

	deps, req := t.buildTurnExecutionRequest(ctx, &snap, sessionID, &curReply, effRes, promptCfg)
	cb, finishStream := turnhost.BuildTurnCallbacks(deps)
	res, err := t.executeTurn(ctx, store, turnAgent, snap.turnModel, snap.modelSnap, req, cb, req.LivePermission)
	// 先于主线程 FinishReply 归还总线世代并完成轮末协作回传直判，确保续发新轮或调度空闲压缩时总线已干净回到 StateIdle。
	finishBusTurn(resolveTurnOutcome(res, err), res.Reply.Text())
	persistedChatCWD, wsErr := finalizeTurnChatWorkspace(store, sessionID, snap.scopeSnap, snap.chatWSSnap)
	// 在合批器同一把入队锁保护期内显式调用 snap.UpdateAndNotify，保证任意在途定时冲刷先于 FinishReply 入队。
	finishStream(func(applyTailOnUI func()) {
		snap.UpdateAndNotify(func() {
			applyTailOnUI()
			a := t.App
			t.untrackLivePermission(sessionID, snap.livePerm)
			statetranscript.CloseThinkingTimer(curReply)
			if snap.user != nil && res.UserSeq >= 0 {
				snap.user.Seq = res.UserSeq
			}
			if wsErr == nil && persistedChatCWD != "" {
				sessionops.ApplyPersistedChatWorkspace(a, sessionID, persistedChatCWD)
			}
			t.FinishReply(snap.view, curReply, res, err)
			if wsErr != nil {
				log.Printf("plume: finalize turn chat workspace failed for session %q: %v", sessionID, wsErr)
				if !snap.view.Disposed && a.Views[sessionID] == snap.view {
					a.PushToast(ui.Toast{Title: locales.AppHistoryUpdateFailedToast(wsErr.Error()), Type: "error"})
				}
			}
			turnhost.RecoverReviewingOnTurnEnd(a, sessionID)
			if t.HandleTurnProviderFailure != nil {
				t.HandleTurnProviderFailure(snap.modelSnap.ProviderID, err)
			}
			if t.Sessions != nil {
				t.Sessions.ReloadSessions()
			}
		})
	})
}

func (t *Controller) notifyQueueChangedFor(view *state.SessionView) {
	if t == nil || t.App == nil {
		return
	}
	sid := ""
	if view != nil {
		sid = view.Id
	}
	turnhost.BumpComposerDraftForSession(t.App, sid)
	t.App.ViewSignal(sid, view).BumpQueue()
	// 排队条仅归属会话输入框，不涉及独立面板弹出窗，因此直接调用无 Host 的会话窗通知即可。
	deskwin.NotifyPopoutWindows(t.App)
	if t.App.RT != nil && t.App.RT.HasDispatch() {
		t.App.RT.Dispatch(func() {})
	}
}

// NotifyQueueChanged 通知主窗口与所有独立会话弹出窗口重绘排队条。
func (t *Controller) NotifyQueueChanged() {
	if t == nil || t.App == nil {
		return
	}
	turnhost.BumpComposerDraftForSession(t.App, "")
	for sid, v := range t.App.Views {
		if v != nil {
			t.App.ViewSignal(sid, v).BumpQueue()
		}
	}
	if draft := t.App.DraftView(); draft != nil {
		draft.Signals().BumpQueue()
	}
	// 排队条仅归属会话输入框，不涉及独立面板弹出窗，因此直接调用无 Host 的会话窗通知即可。
	deskwin.NotifyPopoutWindows(t.App)
	if t.App.RT != nil && t.App.RT.HasDispatch() {
		t.App.RT.Dispatch(func() {})
	}
}

func resolveTurnSessionOwner(ctx context.Context, store *session.Store, sessionID, ownerSnap string) string {
	if owner := strings.TrimSpace(ownerSnap); owner != "" {
		return owner
	}
	if store == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	if sum, err := store.Get(ctx, strings.TrimSpace(sessionID)); err == nil {
		return strings.TrimSpace(sum.Owner)
	}
	return ""
}

// resolveOwnedPluginScratchDirs 仅在目标会话显式归属某合法插件时返回其受控工作子目录，
// 绝不把其他插件数据目录或插件根目录放行给非归属会话。
func resolveOwnedPluginScratchDirs(dataDir, owner string) []string {
	cleanDataDir := strings.TrimSpace(dataDir)
	cleanOwner := strings.TrimSpace(owner)
	if cleanDataDir == "" || cleanOwner == "" {
		return nil
	}
	if workDir, err := pluginapi.PluginWorkDir(cleanDataDir, cleanOwner); err == nil && workDir != "" {
		return []string{workDir}
	}
	return nil
}
