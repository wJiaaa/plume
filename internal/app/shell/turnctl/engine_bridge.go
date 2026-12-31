// engine_bridge.go 将 Controller 桥接至 internal/plugin/engine 统一 TurnEngine 与 4 动作 SessionSyncBarrier，
// 提供零特权引擎路由、压缩分流、外部引擎标题生成与一次性重置访问入口。
package turnctl

import (
	"cmp"
	"context"
	"errors"
	"log"
	"strings"
	"sync/atomic"

	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/app/shell/turnhost"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	turnengine "plume/internal/plugin/engine"
)

func (t *Controller) ensureEngineState() {
	if t == nil {
		return
	}
	t.engineOnce.Do(func() {
		t.resets = &turnengine.ResetTracker{}
		t.barrier = turnengine.NewSessionSyncBarrier(turnengine.SyncBarrierDeps{
			StoreFn: func() *session.Store {
				if t.App != nil && t.App.RT != nil && t.App.RT.Data != nil {
					return t.App.RT.Data.Store
				}
				return nil
			},
			RunnerFn: func() turnengine.Runner {
				return t.EngineRunner
			},
			Resets: t.resets,
			DirtyTracker: func(ensure bool) *workspace.WorkspaceDirtyTracker {
				if t.App == nil {
					return nil
				}
				if ensure {
					// 因为 Workflow 为主线程无锁状态，所以仅在 UI 主线程写路径（ensure=true）触发惰性初始化。
					t.App.AgentRuntime.Workflow.EnsureInit()
				}
				return t.App.AgentRuntime.Workflow.WorkspaceDirty
			},
			DispatchUI: func(fn func()) {
				// 因为 PostUI 内置无头内联、启动缓冲、主线程派发与关闭安全丢弃四态，所以不再另设 HasDispatchUI 双轨回退。
				if t.App != nil && t.App.RT != nil {
					t.App.RT.PostUI(fn)
				}
			},
		})
	})
}

func composerModelSpec(m pane.ComposerModel) turnengine.ModelSpec {
	return turnengine.ModelSpec{
		ID:           m.Id,
		ProviderID:   m.ProviderID,
		ModelID:      m.ModelID,
		API:          string(m.Api),
		BaseURL:      m.BaseURL,
		AgentID:      m.AgentID,
		PluginID:     m.PluginID,
		ModelMode:    m.EngineModelMode,
		Capabilities: m.EngineCaps,
		NativeTools:  m.NativeTools,
	}
}

func (t *Controller) buildEngineDeps(store *session.Store) turnengine.Deps {
	deps := turnengine.Deps{
		Store: store,
	}
	if t == nil || t.App == nil || t.App.RT == nil {
		return deps
	}
	rt := t.App.RT
	if rt.Data != nil {
		if deps.Store == nil {
			deps.Store = rt.Data.Store
		}
		deps.FileChanges = rt.Data.FileChanges
		deps.ScratchMgr = rt.Data.ScratchMgr
		deps.DataDir = rt.Data.DataDir
	}
	if rt.Collab != nil {
		deps.TaskSink = rt.Collab.Tasks()
	}
	if rt.Ext != nil {
		deps.Telemetry = rt.Ext.LazyTelemetryObserver()
	} else if rt.Agent != nil {
		deps.Telemetry = rt.Agent.Observer()
	}
	return deps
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
	model pane.ComposerModel,
	store *session.Store,
	turnAgent *agent.Kernel,
	turnModel agent.Model,
	pricing *llm.ModelPricing,
	livePerm func(cwd string) (approval.PermissionResolution, uint64),
) turnengine.TurnEngine {
	if model.EngineMeta().IsExternalEngine() {
		var gate agent.RequestGate
		if turnAgent != nil && (store == nil || turnAgent.Store() == store) {
			gate = turnAgent.RequestGate()
		}
		return turnengine.NewPluginTurnEngine(turnengine.PluginEngineConfig{
			Runner:      t.EngineRunner,
			Model:       composerModelSpec(model),
			Deps:        t.buildEngineDeps(store),
			Resets:      t.resetTracker(),
			Barrier:     t.SyncBarrier(),
			RequestGate: gate,
			ActiveHooks: turnengine.ActiveRunHooks{
				Register:   t.registerActiveEngine,
				Unregister: t.unregisterActiveEngine,
			},
			OnTitle:        t.applyStreamedEngineSessionTitle,
			LivePermission: livePerm,
		})
	}
	return turnengine.NewDefaultHarnessEngine(turnAgent, turnModel, model.ProviderID, model.ModelID, pricing).WithLivePermission(livePerm)
}

func (t *Controller) executeTurn(
	ctx context.Context,
	store *session.Store,
	turnAgent *agent.Kernel,
	turnModel agent.Model,
	model pane.ComposerModel,
	req agent.TurnRequest,
	cb agent.TurnCallbacks,
	livePerm func(cwd string) (approval.PermissionResolution, uint64),
) (agent.TurnResult, error) {
	eng := t.TurnEngineFor(model, store, turnAgent, turnModel, req.Pricing, livePerm)
	return eng.RunTurn(ctx, turnAgent, req, cb)
}

func (t *Controller) runPluginEngineTurn(
	ctx context.Context,
	store *session.Store,
	turnAgent *agent.Kernel,
	req agent.TurnRequest,
	model pane.ComposerModel,
	cb agent.TurnCallbacks,
) (agent.TurnResult, error) {
	eng := t.TurnEngineFor(model, store, turnAgent, nil, req.Pricing, nil)
	return eng.RunTurn(ctx, turnAgent, req, cb)
}

// MarkEngineSessionReset 标记指定会话下一次外部引擎回合须重置远端会话，并持久化 PendingReset 与清理插件会话绑定记录。
func (t *Controller) MarkEngineSessionReset(ctx context.Context, sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return
	}
	baseCtx := cmp.Or(ctx, context.Background())
	t.resetTracker().Mark(sid)
	if t.App != nil && t.App.RT != nil && t.App.RT.Data != nil && t.App.RT.Data.Store != nil {
		if _, err := t.App.RT.Data.Store.MarkEnginePendingReset(baseCtx, sid, "", ""); err != nil {
			log.Printf("plume: mark persistent engine pending reset for %q failed: %v", sid, err)
		}
	}
	if resetter, ok := t.EngineRunner.(turnengine.SessionResetter); ok && resetter != nil {
		if err := resetter.ClearPluginSessionStore(baseCtx, sid); err != nil {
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

func (t *Controller) buildCompactFunc(sid string, mdl pane.ComposerModel) turnhost.CompactFn {
	if t == nil || t.App == nil {
		return nil
	}
	var (
		store     *session.Store
		turnAgent *agent.Kernel
		turnModel agent.Model
		pricing   *llm.ModelPricing
	)
	if t.App.RT != nil {
		store, turnAgent = t.App.RT.Data.Store, t.App.RT.Agent
	}
	cwd := t.App.SessionCWD(sid)
	// 在主线程提前捕获媒体目录与模型静态能力，避免异步压缩闭包在后台协程读取 t.App.DataDir。
	mediaDir := deskmedia.MediaDir(t.App)
	supportsImages := mdl.SupportsImages
	supportsThinking := mdl.SupportsThinking
	maxOutputTokens := mdl.MaxOutputTokens
	if !mdl.EngineMeta().IsExternalEngine() {
		turnModel = t.createTurnModelIfNeeded(mdl)
		pricing = sidebarsess.ResolveComposerModelPricing(t.App, t.SidebarSess, mdl)
	}
	eng := t.TurnEngineFor(mdl, store, turnAgent, turnModel, pricing, nil)
	return func(ctx context.Context, req turnhost.CompactExecRequest) (bool, session.CompactionRun, *session.ContextEstimate, error) {
		if req.Manual && t.App.RT != nil && req.SessionID != "" {
			rt, targetID := t.App.RT, req.SessionID
			defer rt.Dispatch(func() {
				// 紧接主线程 finishManualCompaction 将 Compacting 归零后，唤醒压缩期间暂存的系统后台通知。
				t.OnBackgroundNoticesReady(targetID)
			})
		}
		res, err := eng.CompactSession(ctx, turnengine.CompactRequest{
			SessionID:        req.SessionID,
			CWD:              cwd,
			ModelID:          mdl.ModelID,
			Note:             req.Note,
			WindowTokens:     req.WindowTokens,
			MaxOutputTokens:  maxOutputTokens,
			Manual:           req.Manual,
			IdleOnly:         req.IdleOnly,
			LastReqAt:        req.LastReqAt,
			AfterSeq:         req.AfterSeq,
			RunID:            req.RunID,
			ProviderID:       mdl.ProviderID,
			MediaDir:         mediaDir,
			SupportsImages:   &supportsImages,
			SupportsThinking: &supportsThinking,
			Pricing:          pricing,
		})
		if err != nil {
			return false, session.CompactionRun{}, nil, err
		}
		return res.Compacted, res.Run, res.Estimate, nil
	}
}

// ExecuteEngineCompact 通过外部执行引擎发起原生 /compact 压缩，并返回可直接写盘与渲染的压缩运行记录与上下文估算。
func (t *Controller) ExecuteEngineCompact(ctx context.Context, sessionID string, model pane.ComposerModel, note string) (session.CompactionRun, *session.ContextEstimate, error) {
	return t.executeEngineCompact(ctx, sessionID, "", model, note)
}

func (t *Controller) executeEngineCompact(
	ctx context.Context,
	sessionID, cwd string,
	model pane.ComposerModel,
	note string,
) (session.CompactionRun, *session.ContextEstimate, error) {
	if t == nil || t.EngineRunner == nil {
		return session.CompactionRun{}, nil, errors.New("plugin engine runner unavailable")
	}
	var store *session.Store
	if t.App != nil && t.App.RT != nil {
		store = t.App.RT.Data.Store
	}
	eng := t.TurnEngineFor(model, store, nil, nil, nil, nil)
	res, err := eng.CompactSession(ctx, turnengine.CompactRequest{
		SessionID: sessionID,
		CWD:       cwd,
		ModelID:   model.ModelID,
		Note:      note,
		Manual:    true,
		AfterSeq:  -1,
	})
	if err != nil {
		return session.CompactionRun{}, nil, err
	}
	return res.Run, res.Estimate, nil
}

func (t *Controller) shouldStartEngineAutoTitle(sessionID, text string, mainModel pane.ComposerModel) bool {
	if t == nil || t.App == nil || t.EngineRunner == nil || !mainModel.EngineMeta().IsExternalEngine() || !mainModel.EngineMeta().SupportsAutoTitle() {
		return false
	}
	a, trimmed := t.App, strings.TrimSpace(text)
	if strings.TrimSpace(a.Prefs.TitleModel()) != "" || !a.Prefs.AutoTitleEnabled() || !workflow.ShouldGenerateTitle(trimmed) {
		return false
	}
	if delivery.IsAutomatedText(trimmed) || strings.HasPrefix(trimmed, "<env>") || strings.HasPrefix(trimmed, "<plume:event") {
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
func (t *Controller) StartEngineAutoTitleAsync(view *state.SessionView, sid, firstText string, model pane.ComposerModel, updateAndNotify func(func())) {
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
	a, rt := t.App, t.App.RT
	store, parentCtx := rt.Data.Store, cmp.Or(rt.LifeCtx, context.Background())
	eng := t.TurnEngineFor(model, store, rt.Agent, nil, nil, nil)
	notify := updateAndNotify
	if notify == nil {
		notify = rt.DispatchFn()
	}
	titleCtx, titleCancel := context.WithTimeout(parentCtx, turnengine.AutoTitleTimeout)
	var gen atomic.Uint64
	clearGenOnUI := func() {
		if notify == nil {
			return
		}
		notify(func() {
			if g := gen.Load(); g != 0 {
				t.clearTitleCancelOnUI(view, sid, g)
			}
		})
	}
	if notify != nil {
		notify(func() {
			if view == nil || view.Disposed || (view.Id != "" && a.Views[view.Id] != view) {
				titleCancel()
				return
			}
			gen.Store(t.installTitleCancelOnUI(view, sid, titleCancel))
		})
	}
	if !rt.TrySpawn(func() {
		defer func() {
			clearGenOnUI()
			titleCancel()
		}()
		t.runEngineAutoTitleWorker(titleCtx, eng, store, view, sid, trimmedText, notify)
	}) {
		titleCancel()
		clearGenOnUI()
	}
}

func (t *Controller) runEngineAutoTitleWorker(
	titleCtx context.Context,
	eng turnengine.TurnEngine,
	store *session.Store,
	view *state.SessionView,
	sid, trimmedText string,
	notify func(func()),
) {
	if titleCtx.Err() != nil {
		return
	}
	rawTitle, runErr := eng.GenerateTitle(titleCtx, sid, trimmedText)
	if runErr != nil {
		if titleCtx.Err() == nil {
			log.Printf("plume: engine auto-title failed for session %q: %v", sid, runErr)
		}
		return
	}
	if titleCtx.Err() != nil || rawTitle == "" {
		return
	}
	if _, _, err := t.ApplyEngineSessionTitle(titleCtx, store, view, sid, rawTitle, notify); err != nil && titleCtx.Err() == nil {
		log.Printf("plume: apply engine auto-title failed for session %q: %v", sid, err)
	}
}

// ApplyEngineSessionTitle 清洗外部引擎返回的原始标题，通过 store.SetAutoTitle 原子落盘（严格尊重 TitleEdited）并通知主线程更新侧边栏摘要。
func (t *Controller) ApplyEngineSessionTitle(
	ctx context.Context,
	store *session.Store,
	view *state.SessionView,
	sid, rawTitle string,
	updateAndNotify func(func()),
) (session.Summary, bool, error) {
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
				if view != nil && (view.Disposed || a.Views[sid] != view) {
					return
				}
				sidebarsess.ApplyAutoTitle(a, updated)
				a.ViewSignal(sid, a.Views[sid]).BumpMeta()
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

// BindSessionSync 幂等注册当前应用的截断、分叉、删除与首条消息初始标题回调，并在运行时关闭时解绑。
func (t *Controller) BindSessionSync() {
	s := t.App
	if s == nil || s.RT == nil {
		return
	}
	t.sessionSyncOnce.Do(func() {
		rt := s.RT
		lifeCtx := cmp.Or(rt.LifeCtx, context.Background())
		barrier := t.SyncBarrier()
		rt.Ext.OnSessionTruncated = func(sid string) { barrier.OnSessionTruncated(lifeCtx, sid) }
		rt.Ext.OnSessionForked = func(src, dst string) { barrier.OnSessionForked(lifeCtx, src, dst) }
		if rt.Data.Store != nil {
			rt.OnClose(rt.Data.Store.OnDeleted(func(sid string) { barrier.OnSessionDeleted(lifeCtx, sid) }))
			rt.OnClose(rt.Data.Store.OnInitialTitle(func(sid, title string) {
				// 因为 AppendRecords 在后台协程落盘，所以经 PostUI 回切主线程单向填充空标题，避免后台越界读写 state.App。
				rt.PostUI(func() {
					if sidebarsess.ApplyInitialTitle(s, sid, title) {
						s.ViewSignal(sid, s.Views[sid]).BumpMeta()
						t.refreshPopoutAndTray()
					}
				})
			}))
		}
		rt.OnClose(func() {
			rt.Ext.OnSessionTruncated = nil
			rt.Ext.OnSessionForked = nil
		})
	})
}
