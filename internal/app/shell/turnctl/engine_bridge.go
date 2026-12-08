// engine_bridge.go 将 Controller 桥接至 turnctl/engine 统一 TurnEngine 与 4 动作 SessionSyncBarrier，
// 提供零特权引擎路由、压缩分流、外部引擎标题生成与一次性重置访问入口。
package turnctl

import (
	"cmp"
	"context"
	"errors"
	"log"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	turnengine "plume/internal/app/shell/turnctl/engine"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/enginecaps"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/filechanges"
)

func (t *Controller) ensureEngineState() {
	if t == nil {
		return
	}
	t.engineOnce.Do(func() {
		t.resets = &turnengine.ResetTracker{}
		t.barrier = turnengine.NewSessionSyncBarrier(turnengine.SyncBarrierDeps{
			App: t.App,
			RunnerFn: func() turnengine.Runner {
				return t.EngineRunner
			},
			Resets: t.resets,
		})
	})
}

func (t *Controller) resetTracker() *turnengine.ResetTracker {
	if t == nil {
		return nil
	}
	t.ensureEngineState()
	return t.resets
}

// SyncBarrier 返回该控制器绑定的 4 动作外部引擎会话同步屏障。
func (t *Controller) SyncBarrier() *turnengine.SessionSyncBarrier {
	if t == nil {
		return nil
	}
	t.ensureEngineState()
	return t.barrier
}

// TurnEngineFor 按目标模型能力矩阵返回对应的零特权 TurnEngine 实例（外部插件引擎或内置 DefaultHarnessEngine）。
func (t *Controller) TurnEngineFor(
	model state.ComposerModel,
	store *session.Store,
	turnAgent *agent.Kernel,
	turnModel agent.Model,
	pricing *llm.ModelPricing,
	recomputePerm func(cwd string) (agent.PermissionMode, bool),
) turnengine.TurnEngine {
	if enginecaps.IsExternalEngine(model) {
		var (
			rt      *state.Runtime
			fcMgr   *filechanges.Manager
			dataDir string
		)
		if t != nil && t.App != nil {
			rt = t.App.RT
			dataDir = t.App.DataDir
			if rt != nil {
				fcMgr = rt.FileChanges
				if dataDir == "" {
					dataDir = rt.DataDir
				}
			}
		}
		return turnengine.NewPluginTurnEngine(turnengine.PluginEngineConfig{
			Runner:      t.EngineRunner,
			Model:       model,
			Store:       store,
			Runtime:     rt,
			FileChanges: fcMgr,
			DataDir:     dataDir,
			Resets:      t.resetTracker(),
			Barrier:     t.SyncBarrier(),
			ActiveHooks: turnengine.ActiveRunHooks{
				Register:   t.registerActiveEngine,
				Unregister: t.unregisterActiveEngine,
			},
			OnTitle:       t.applyStreamedEngineSessionTitle,
			RecomputePerm: recomputePerm,
		})
	}
	return turnengine.NewDefaultHarnessEngine(turnAgent, turnModel, model.ProviderID, model.ModelID, pricing)
}

func (t *Controller) executeTurn(
	ctx context.Context,
	store *session.Store,
	turnAgent *agent.Kernel,
	turnModel agent.Model,
	model state.ComposerModel,
	req agent.TurnRequest,
	cb agent.TurnCallbacks,
	recomputePerm func(cwd string) (agent.PermissionMode, bool),
) (agent.TurnResult, error) {
	eng := t.TurnEngineFor(model, store, turnAgent, turnModel, req.Pricing, recomputePerm)
	return eng.RunTurn(ctx, turnAgent, req, cb)
}

func (t *Controller) runPluginEngineTurn(ctx context.Context, store *session.Store, turnAgent *agent.Kernel, req agent.TurnRequest, model state.ComposerModel, cb agent.TurnCallbacks) (agent.TurnResult, error) {
	eng := t.TurnEngineFor(model, store, turnAgent, nil, req.Pricing, nil)
	return eng.RunTurn(ctx, turnAgent, req, cb)
}

// MarkEngineSessionReset 标记指定会话下一次外部引擎回合须重置远端会话，并立刻清理插件持久化的会话绑定记录。
func (t *Controller) MarkEngineSessionReset(ctx context.Context, sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return
	}
	t.resetTracker().Mark(sid)
	if resetter, ok := t.EngineRunner.(turnengine.SessionResetter); ok && resetter != nil {
		if err := resetter.ClearPluginSessionStore(cmp.Or(ctx, context.Background()), sid); err != nil {
			log.Printf("plume: clear plugin session store for %q failed: %v", sid, err)
		}
	}
}

// TakeEngineSessionReset 原子消费指定会话的一次性外部引擎重置标记。
func (t *Controller) TakeEngineSessionReset(sessionID string) bool {
	return t.resetTracker().Take(sessionID)
}

// HandleEngineSessionTruncated 委托 SessionSyncBarrier 执行截断连续性核验与原生 revert / 定向重置。
func (t *Controller) HandleEngineSessionTruncated(ctx context.Context, sessionID string) {
	if t == nil {
		return
	}
	t.SyncBarrier().OnSessionTruncated(ctx, sessionID)
}

// HandleEngineSessionForked 委托 SessionSyncBarrier 执行分叉连续性核验与原生 fork / Briefing 交接。
func (t *Controller) HandleEngineSessionForked(ctx context.Context, sourceSessionID, forkedSessionID string) {
	if t == nil {
		return
	}
	t.SyncBarrier().OnSessionForked(ctx, sourceSessionID, forkedSessionID)
}

func (t *Controller) buildEngineCompactFunc(sid string, mdl state.ComposerModel) func(ctx context.Context, note string) (session.CompactionRun, *session.ContextEstimate, error) {
	if !enginecaps.IsExternalEngine(mdl) {
		return nil
	}
	cwd := ""
	if t != nil && t.App != nil {
		cwd = t.App.SessionCWD(sid)
	}
	return func(ctx context.Context, note string) (session.CompactionRun, *session.ContextEstimate, error) {
		return t.executeEngineCompact(ctx, sid, cwd, mdl, note)
	}
}

// ExecuteEngineCompact 通过外部执行引擎发起原生 /compact 压缩，并返回可直接写盘与渲染的压缩运行记录与上下文估算。
func (t *Controller) ExecuteEngineCompact(ctx context.Context, sessionID string, model state.ComposerModel, note string) (session.CompactionRun, *session.ContextEstimate, error) {
	return t.executeEngineCompact(ctx, sessionID, "", model, note)
}

func (t *Controller) executeEngineCompact(ctx context.Context, sessionID, cwd string, model state.ComposerModel, note string) (session.CompactionRun, *session.ContextEstimate, error) {
	if t == nil || t.EngineRunner == nil {
		return session.CompactionRun{}, nil, errors.New("plugin engine runner unavailable")
	}
	var store *session.Store
	if t.App != nil && t.App.RT != nil {
		store = t.App.RT.Store
	}
	eng := t.TurnEngineFor(model, store, nil, nil, nil, nil)
	res, err := eng.CompactSession(ctx, turnengine.CompactRequest{
		SessionID: sessionID,
		CWD:       cwd,
		ModelID:   model.ModelID,
		Note:      note,
		Manual:    true,
	})
	if err != nil {
		return session.CompactionRun{}, nil, err
	}
	return res.Run, res.Estimate, nil
}

func (t *Controller) shouldStartEngineAutoTitle(sessionID, text string, mainModel state.ComposerModel) bool {
	if t == nil || t.App == nil || t.EngineRunner == nil || !enginecaps.IsExternalEngine(mainModel) || !enginecaps.SupportsAutoTitle(mainModel) {
		return false
	}
	if _, ok := t.EngineRunner.(turnengine.ActionRunner); !ok {
		return false
	}
	a, trimmed := t.App, strings.TrimSpace(text)
	if strings.TrimSpace(a.Prefs.TitleModel) != "" || !a.Prefs.AutoTitleEnabled() || !workflow.ShouldGenerateTitle(trimmed) {
		return false
	}
	if strings.HasPrefix(trimmed, delivery.DeliveredHeader) || strings.HasPrefix(trimmed, "<env>") || strings.HasPrefix(trimmed, "<system-update>") {
		return false
	}
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok && s.SessionKind() != session.SessionKindTop {
			return false
		}
	}
	return true
}

// StartEngineAutoTitleAsync 在 20s 超时上下文中异步调用外部执行引擎（action="title", ReadOnly=true）生成首轮会话标题，
// 清洗后经 store.SetAutoTitle 落盘（绝不覆盖手工改名）并刷新侧边栏摘要。
func (t *Controller) StartEngineAutoTitleAsync(view *state.SessionView, sid, firstText string, model state.ComposerModel, updateAndNotify func(func())) {
	if t == nil || t.App == nil || t.App.RT == nil || t.EngineRunner == nil {
		return
	}
	sid, trimmedText := strings.TrimSpace(sid), strings.TrimSpace(firstText)
	if sid == "" || trimmedText == "" {
		return
	}
	if runes := []rune(trimmedText); len(runes) > turnengine.MaxTitleInputRunes {
		trimmedText = string(runes[:turnengine.MaxTitleInputRunes])
	}
	a, rt, runner := t.App, t.App.RT, t.EngineRunner
	store, parentCtx := rt.Store, cmp.Or(rt.LifeCtx, context.Background())
	notify := updateAndNotify
	if notify == nil {
		notify = rt.DispatchFn()
	}
	titleCtx, titleCancel := context.WithTimeout(parentCtx, turnengine.AutoTitleTimeout)
	if notify != nil {
		notify(func() {
			if view == nil || view.Disposed || (view.Id != "" && a.Views[view.Id] != view) {
				titleCancel()
				return
			}
			view.TitleCancel = titleCancel
		})
	}
	doneTurn := rt.TrackTurn()
	go func() {
		defer func() {
			if notify != nil {
				notify(func() {
					if view != nil && view.TitleCancel != nil {
						view.TitleCancel = nil
					}
				})
			}
			titleCancel()
			doneTurn()
		}()
		if titleCtx.Err() != nil {
			return
		}
		pluginID, engineID, ok := runner.ResolveEngine(cmp.Or(model.AgentID, model.ProviderID), cmp.Or(model.PluginID, model.ManagedBy))
		if !ok {
			return
		}
		turnID := turnengine.NextTurnID("eng-title", sid)
		req := pluginapi.EngineTurnRequest{TurnID: turnID, SessionID: sid, EngineID: engineID, ModelID: model.ModelID, Text: trimmedText, ReadOnly: true}
		sem := make(chan struct{}, 1)
		var eventTitle string
		var textBuf strings.Builder
		stopCancelWatch := turnengine.WatchCancel(titleCtx, runner, pluginID, turnID, sid)
		res, runErr := turnengine.RunActionTurn(titleCtx, runner, pluginID, req, "title", false, func(ev pluginapi.EngineTurnEvent) {
			sem <- struct{}{}
			defer func() { <-sem }()
			if ev.Kind == "session_title" {
				eventTitle = cmp.Or(strings.TrimSpace(ev.Text), eventTitle)
			} else if ev.Kind == "text" && ev.Text != "" {
				textBuf.WriteString(ev.Text)
			}
		})
		stopCancelWatch()
		if runErr != nil {
			if titleCtx.Err() == nil {
				log.Printf("plume: engine auto-title failed for session %q: %v", sid, runErr)
			}
			return
		}
		if titleCtx.Err() != nil || res.StopReason == "error" || res.StopReason == "aborted" {
			return
		}
		if _, _, err := t.ApplyEngineSessionTitle(titleCtx, store, view, sid, cmp.Or(eventTitle, textBuf.String(), res.Text), notify); err != nil && titleCtx.Err() == nil {
			log.Printf("plume: apply engine auto-title failed for session %q: %v", sid, err)
		}
	}()
}

// ApplyEngineSessionTitle 清洗外部引擎返回的原始标题，通过 store.SetAutoTitle 原子落盘（严格尊重 TitleEdited）并通知主线程更新侧边栏摘要。
func (t *Controller) ApplyEngineSessionTitle(ctx context.Context, store *session.Store, view *state.SessionView, sid, rawTitle string, updateAndNotify func(func())) (session.Summary, bool, error) {
	sid, cleaned := strings.TrimSpace(sid), turnengine.CleanSessionTitle(rawTitle)
	if store == nil || sid == "" || cleaned == "" {
		return session.Summary{}, false, nil
	}
	updated, ok, err := store.SetAutoTitle(cmp.Or(ctx, context.Background()), sid, cleaned)
	if err != nil || !ok {
		return updated, ok, err
	}
	if t != nil && t.App != nil {
		a := t.App
		notify := updateAndNotify
		if notify == nil && a.RT != nil {
			notify = a.RT.DispatchFn()
		}
		if notify != nil {
			notify(func() {
				if view != nil && (view.Disposed || (a.Views != nil && a.Views[sid] != view)) {
					return
				}
				sidebarsess.ReplaceSessionSummary(a, updated)
			})
		}
	}
	return updated, true, nil
}

func (t *Controller) applyStreamedEngineSessionTitle(ctx context.Context, store *session.Store, sid, rawTitle string) {
	if _, _, err := t.ApplyEngineSessionTitle(ctx, store, nil, sid, rawTitle, nil); err != nil && (ctx == nil || ctx.Err() == nil) {
		log.Printf("plume: apply streamed engine session title failed for %q: %v", sid, err)
	}
}
