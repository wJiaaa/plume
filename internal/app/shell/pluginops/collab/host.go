// host.go 定义协作宿主总入口 Host、依赖注入契约 Deps、CollabHub 接线、会话唤醒与幂等关闭。
package collab

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	collabsessions "plume/internal/plugin/builtin/collab/sessions"
	collabsidechat "plume/internal/plugin/builtin/collab/sidechat"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
)

// StartTurnFunc 描述在 UI 主线程带显式触发因果启动单轮对话的唯一发轮入口，通常由组合根直接绑定 turnctl.Controller.StartTurnAs。
type StartTurnFunc func(
	view *state.SessionView,
	text string,
	images []llm.Content,
	isContinue bool,
	model state.ComposerModel,
	cause delivery.TurnCause,
	fileRefs ...llm.FileAttachment,
) bool

// Deps 汇集构造协作宿主所需的共享状态、控制器与薄回调依赖。
type Deps struct {
	App                *state.App
	Runtime            *state.Runtime
	DataDir            string
	Sessions           *sessionctl.Controller
	Turns              *turnctl.Controller
	Transcript         *chattranscript.Host
	ChooseModelForPane func(pane *state.ChatPane, modelIndex int)
	SubagentTabs       *turnhost.SubagentTabBinder
	WorktreeCoord      *wt.Coordinator
	PluginRuntime      func() *pluginruntime.Runtime
	StartTurn          StartTurnFunc
	Panels             PanelBridge
	OpenSplitSession   func(sessionID string) bool
	OpenRailPage       func(pageID string)
	ReloadSessions     func()
	AttachmentStrip    func(key string, paths func() []string, onRemove func(path string)) // 画主对话同款附件条，转交插件原生视图
	ListRow            ListRowFunc
}

// HubControllerBinder 由组合根提供，在单代 CollabHub 接线确立后绑定外部控制器回调，并返回同代仍持有所有权时执行的对称清理函数。
type HubControllerBinder func(isActive func() bool, hub *delivery.CollabHub) func()

// Host 统一持有协作域唯一的 RolePolicyStore、TaskProjection 与运行时订阅句柄。
// 所有并发可见句柄均以 atomic 维护，无互斥锁。
type Host struct {
	deps                 Deps
	app                  *state.App
	rt                   *state.Runtime
	sessions             *sessionctl.Controller
	reloadSessions       func()
	turns                *turnctl.Controller
	transcript           *chattranscript.Host
	subagentTabs         *turnhost.SubagentTabBinder
	roles                *RolePolicyStore
	projection           *TaskProjection
	hubWireGen           atomic.Uint64
	detachHub            atomic.Pointer[func()]
	detachRuntime        atomic.Pointer[func()]
	sideChatModelGen     atomic.Uint64
	sideChatModelLatest  atomic.Pointer[string]
	sideChatModelSyncing atomic.Bool
	peerCards            sync.Map
	// avatars 缓存解码后的内置动物头像位图，只在 UI 主线程读写。
	avatars map[string]*ui.Bitmap
}

// New 构造协作宿主，初始化唯一的 RolePolicyStore 与 TaskProjection。
func New(deps Deps) *Host {
	rt := deps.Runtime
	if rt == nil && deps.App != nil {
		rt = deps.App.RT
	}
	reloadSessions := deps.ReloadSessions
	if reloadSessions == nil && deps.Sessions != nil {
		reloadSessions = deps.Sessions.ReloadSessions
	}
	return &Host{
		deps:           deps,
		app:            deps.App,
		rt:             rt,
		sessions:       deps.Sessions,
		reloadSessions: reloadSessions,
		turns:          deps.Turns,
		transcript:     deps.Transcript,
		subagentTabs:   deps.SubagentTabs,
		roles:          newPersistentRolePolicyStore(rolePolicyPath(collabDataDir(deps.DataDir, deps.App, rt))),
		projection:     NewTaskProjection(rt),
	}
}

// RolePolicies 返回协作宿主唯一持有的角色工具策略存储。
func (h *Host) RolePolicies() *RolePolicyStore {
	if h == nil {
		return nil
	}
	return h.roles
}

// SyncAssistantPolicies 从当前插件目录快照同步各插件的 manifest.assistantPolicy.denyBuiltinTools 与声明式 manifest.roles 目录。
func (h *Host) SyncAssistantPolicies(pluginRT *pluginruntime.Runtime) {
	if h == nil || h.roles == nil {
		return
	}
	if pluginRT == nil {
		h.roles.SetAssistantPolicies(nil)
		h.roles.SetDeclaredRoles(nil)
		return
	}
	snap := pluginRT.CatalogSnapshot()
	policies := make(map[string][]string)
	declaredRoles := make(map[string][]pluginapi.RoleDecl)
	for _, entry := range snap {
		if entry.Status != "enabled" {
			continue
		}
		if entry.AssistantPolicy != nil && len(entry.AssistantPolicy.DenyBuiltinTools) > 0 {
			policies[entry.ID] = entry.AssistantPolicy.DenyBuiltinTools
		}
		if len(entry.Roles) > 0 {
			declaredRoles[entry.ID] = entry.Roles
		}
	}
	h.roles.SetAssistantPolicies(policies)
	h.roles.SetDeclaredRoles(declaredRoles)
}

// TaskProjection 返回面向对话流任务胶囊的只读任务投影适配器。
func (h *Host) TaskProjection() *TaskProjection {
	if h == nil {
		return nil
	}
	return h.projection
}

// WireCollabHub 将 L1 delivery.CollabHub 与 LetterLedger 接入主线程唤醒、Agent 步骤边界与会话截断监听，
// 并以严格单调世代号统一管理本代回调与组合根控制器绑定（bind）的对称清理。
// 重复调用会先撤销上一代接线；返回的摘除函数幂等且按世代所有权保护，绝不误清后续新代绑定。
func (h *Host) WireCollabHub(bind HubControllerBinder) func() {
	if h == nil || h.rt == nil {
		return func() {}
	}
	h.releaseHubWiring()

	// 世代号严格单调递增、永不归零，防止旧代闭包或迟到 Dispatch 与后续新代碰撞。
	gen := h.hubWireGen.Add(1)
	genPtr := &h.hubWireGen
	isActive := func() bool { return genPtr.Load() == gen }

	rt := h.rt
	var hub *delivery.CollabHub
	var ledger *delivery.LetterLedger
	if rt.Collab != nil {
		hub = rt.Collab.Hub()
		ledger = rt.Collab.Ledger()
	}
	if rt.Agent != nil && hub != nil {
		rt.Agent.SetCollabHub(hub)
	}
	var releaseControllers func()
	if bind != nil {
		releaseControllers = bind(isActive, hub)
	}
	if hub != nil {
		hub.SetCallbacks(delivery.CollabHubCallbacks{
			OnWake: func(sessionID string, _ delivery.ReadyKind) {
				if !isActive() || strings.TrimSpace(sessionID) == "" {
					return
				}
				rt.Dispatch(func() {
					if isActive() {
						h.WakeCollabSessionOnUI(sessionID)
					}
				})
			},
			OnAutoWakeLimitHit: func(sessionID string) {
				if !isActive() || strings.TrimSpace(sessionID) == "" {
					return
				}
				rt.Dispatch(func() {
					if !isActive() || h.app == nil {
						return
					}
					title := sessionID
					if h.sessions != nil {
						title = h.sessions.SessionTitleByID(sessionID)
					}
					h.app.PushToast(ui.Toast{
						ID:     "collab-autowake-limit-" + sessionID,
						Type:   "warning",
						Action: locales.AppToastJump(),
						Title:  locales.CollabChainQuotaHitToast(title, delivery.AutoWakeLimit),
						OnAction: func() {
							if isActive() && h.sessions != nil {
								h.sessions.OpenSession(sessionID)
							}
						},
					})
				})
			},
		})
	}
	if ledger != nil {
		var store *session.Store
		if rt.Data != nil {
			store = rt.Data.Store
		}
		ledger.SetOnChange(func(rec delivery.LetterReceipt) {
			if !isActive() {
				return
			}
			if rec.Fate == delivery.LetterAwaiting {
				h.surfaceAwaitingLetter(rec)
			} else {
				h.dismissResolvedPeerCard(rec.Letter.ID)
			}
			rt.Dispatch(func() {
				if isActive() && h.app != nil {
					if sig := h.app.SessionSignal(rec.Letter.FromSessionID); sig != nil {
						sig.BumpMessages()
					}
					if sig := h.app.SessionSignal(rec.Letter.ToSessionID); sig != nil {
						sig.BumpMessages()
					}
					h.app.BumpApprovals()
				}
			})
			rt.Spawn(func() {
				if !isActive() {
					return
				}
				ctx, cancel := context.WithTimeout(cmp.Or(rt.LifeCtx, context.Background()), 5*time.Second)
				defer cancel()
				h.InvokeRunningPluginUIRPC(
					ctx,
					collabsessions.PluginID,
					collabsessions.SendMessageCardSlotID,
					rec.Letter.FromSessionID,
					capext.PeerLetterChangedRPCMethod,
					capext.BuildPeerLetterChangedPayload(ctx, store, rec),
				)
			})
		})
		h.SyncAwaitingLetters()
	}

	unsubTrunc := func() {}
	if rt.Data != nil && rt.Data.Store != nil {
		unsubTrunc = rt.Data.Store.OnTruncated(func(sessionID string, removedToolCallIDs []string) {
			if !isActive() || sessionID == "" {
				return
			}
			if rt.Agent != nil {
				rt.Agent.ResetRepetitionWatch(sessionID)
			}
			if rt.Collab != nil {
				if curHub := rt.Collab.Hub(); curHub != nil {
					for _, callID := range removedToolCallIDs {
						if callID != "" {
							curHub.InvalidateItem(sessionID, callID)
						}
					}
				}
			}
		})
	}

	var unregisterClose atomic.Pointer[func()]
	var cleaned atomic.Bool
	var detachFn func()
	detachFn = func() {
		if !cleaned.CompareAndSwap(false, true) {
			return
		}
		// 通过单调 CAS(gen, gen+1) 争夺本代清理权：若已被新代接管则只撤本代局部订阅，绝不误清后续绑定。
		stillOwner := genPtr.CompareAndSwap(gen, gen+1)
		h.detachHub.CompareAndSwap(&detachFn, nil)
		if unreg := unregisterClose.Swap(nil); unreg != nil && *unreg != nil {
			(*unreg)()
		}
		unsubTrunc()
		if stillOwner {
			if ledger != nil {
				ledger.SetOnChange(nil)
			}
			if hub != nil {
				hub.SetCallbacks(delivery.CollabHubCallbacks{})
			}
			if releaseControllers != nil {
				releaseControllers()
			}
			if rt.Agent != nil && hub != nil && rt.Agent.CollabHub() == hub {
				rt.Agent.SetCollabHub(nil)
			}
		}
	}
	h.detachHub.Store(&detachFn)
	unreg := rt.OnClose(detachFn)
	unregisterClose.Store(&unreg)
	if cleaned.Load() {
		// 因为 rt 已关闭或并发解绑可能在 Store 前完成了 detachFn，所以补清残留句柄与 closeCallbacks。
		h.detachHub.CompareAndSwap(&detachFn, nil)
		if u := unregisterClose.Swap(nil); u != nil && *u != nil {
			(*u)()
		}
	}
	return detachFn
}

func (h *Host) releaseHubWiring() {
	if h == nil {
		return
	}
	if prev := h.detachHub.Swap(nil); prev != nil && *prev != nil {
		(*prev)()
	}
}

// WakeCollabSessionOnUI 仅在 UI 主线程调用：若目标会话空闲且模型可用，则消费协作就绪批次并启动后台跟进；
// 若目标会话正在运行则交由外部引擎实时插话或留待 Agent.SendTurn 步骤边界消费。
func (h *Host) WakeCollabSessionOnUI(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || h == nil || h.app == nil || h.rt == nil || h.rt.Collab == nil || h.rt.Collab.Hub() == nil || h.turns == nil {
		return
	}
	if summary, found := h.app.FindSession(sid); !found || summary.Archived {
		return
	}
	hub := h.rt.Collab.Hub()
	v := h.app.Views[sid]
	if v != nil && v.Cancel != nil {
		// 外部引擎运行中优先经 SteerEngineTurn 实时注入；原生引擎继续留待 Agent.SendTurn 步骤边界消费。
		h.turns.TrySteerActiveEngineCollab(v, hub)
		return
	}
	if _, ok := h.app.ModelForSession(sid); !ok || (v != nil && (v.Disposed || v.Loading || v.Truncating || v.Compacting || len(v.Queue) > 0)) {
		return
	}
	created := false
	if v == nil {
		if hub.ReadyCount(sid) == 0 {
			return
		}
		// 存在持久化存储时先走正式加载流程，防止空壳 SessionView 占坑后导致历史消息与队列在 UI 中隐身。
		if h.rt.Data != nil && h.rt.Data.Store != nil && h.sessions != nil {
			h.sessions.ShowSession(sid)
			return
		}
		v, created = h.app.EnsureSessionView(sid)
		if v == nil {
			return
		}
	}
	effPerm, _, _ := h.turns.EffectivePermissionForSession(sid)
	effPolicy := h.turns.EffectiveInboundPolicyForSession(sid)
	batch, ok := hub.Claim(sid, delivery.ClaimWake, effPolicy, string(effPerm))
	if !ok || batch.Empty() {
		if created {
			h.app.DiscardNewSessionView(sid, v)
		}
		return
	}
	if !h.turns.StartCollabTurn(v, batch) {
		hub.Restore(batch, true, "wake_rejected")
		if created {
			h.app.DiscardNewSessionView(sid, v)
		}
	}
}

// ensureHydratedSession 在后台协作入口向存量会话发轮或直投前统一完成 SQLite 历史水合，避免空壳占坑与加载中乱序。
func (h *Host) ensureHydratedSession(ctx context.Context, sessionID string) error {
	if h == nil || h.sessions == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	return h.sessions.EnsureSessionLoaded(ctx, sessionID)
}

func (h *Host) acquireSessionViewForTurnOnUI(sid string) (*state.SessionView, bool, error) {
	view := h.app.Views[sid]
	if view != nil && (view.Disposed || view.Loading || view.Truncating || view.Compacting) {
		return nil, false, fmt.Errorf("collab: session view busy for %q", sid)
	}
	if view != nil {
		return view, false, nil
	}
	view, created := h.app.EnsureSessionView(sid)
	if view == nil {
		return nil, false, fmt.Errorf("collab: session view unavailable for %q", sid)
	}
	return view, created, nil
}

func (h *Host) patchArchivedSessionsAsync(ids []string) {
	if h == nil || h.app == nil || h.rt == nil || len(ids) == 0 {
		return
	}
	copied := slices.Clone(ids)
	h.rt.Dispatch(func() {
		for _, cid := range copied {
			h.app.PatchSessionSummary(cid, func(s *session.Summary) { s.Archived = true })
		}
	})
}

func (h *Host) onSubsessionCreatedUI(sum session.Summary) {
	if h == nil || h.app == nil {
		return
	}
	if existing := h.app.Views[sum.ID]; existing != nil && existing.Disposed {
		return
	}
	h.app.InsertSessionSummary(sum, 0)
	_, _ = h.app.EnsureSessionView(sum.ID)
}

func (h *Host) onSubsessionDeletedUI(sid string) {
	if h == nil || h.app == nil {
		return
	}
	// 仅在创建补偿回调且目标视图尚未启动活跃轮次时摘除，禁止无条件强摘已运行活视图；已启轮则留待对账。
	if v := h.app.Views[sid]; v != nil && v.Cancel == nil {
		v.Disposed = true
		h.app.DetachSessionView(sid, v)
	}
	h.app.RemoveSessionSummaries(map[string]bool{sid: true})
	h.reloadSessionsOnUI()
}

func (h *Host) reloadSessionsOnUI() {
	if h.reloadSessions != nil {
		h.reloadSessions()
	}
}

func (h *Host) reconcileSubsessionDeleteFailure(sessionID string, deleteErr error) {
	logCollabErr("collab subsession rollback delete reconcile", sessionID, deleteErr)
	if h == nil || h.rt == nil {
		return
	}
	h.rt.Dispatch(h.reloadSessionsOnUI)
}

// InvokeRunningPluginUIRPC 仅在目标插件已有运行中实例代际时发起同步 UI RPC，避免触发冷启动。
func (h *Host) InvokeRunningPluginUIRPC(ctx context.Context, pluginID, surfaceID, sessionID, method string, payload any) {
	pRT := h.pluginRuntime()
	if pRT == nil {
		return
	}
	gen, ok := pRT.InstanceGeneration(pluginID)
	if !ok || gen == "" {
		return
	}
	argsRaw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, err = pRT.InvokeUIRPC(ctx, pluginID, "", 0, pluginapi.UIRPCRequest{
		SurfaceID: surfaceID,
		SessionID: sessionID,
		Method:    method,
		Args:      argsRaw,
	})
	logCollabErr(method, sessionID, err)
}

// InvokeUIRPCAsync 在受管后台协程中带 5 秒超时向协作插件发起 UI RPC。
func (h *Host) InvokeUIRPCAsync(pluginID, surfaceID, sessionID, method string, args map[string]any) {
	pRT := h.pluginRuntime()
	if pRT == nil {
		return
	}
	argsRaw, err := json.Marshal(args)
	if err != nil {
		logCollabErr(method, sessionID, err)
		return
	}
	h.spawnOp(5*time.Second, func(ctx context.Context, _ *state.Runtime) {
		_, rpcErr := pRT.InvokeUIRPC(ctx, pluginID, "", 0, pluginapi.UIRPCRequest{
			SurfaceID: surfaceID,
			SessionID: sessionID,
			Method:    method,
			Args:      argsRaw,
		})
		logCollabErr(method, sessionID, rpcErr)
	})
}

// scheduleSideChatDefaultModelSync 以单协程串行合并方式通知运行中的侧边聊天插件，避免并发 RPC 乱序回写旧值。
func (h *Host) scheduleSideChatDefaultModelSync(modelID string) {
	val := modelID
	h.sideChatModelLatest.Store(&val)
	h.sideChatModelGen.Add(1)
	if !h.sideChatModelSyncing.CompareAndSwap(false, true) {
		return
	}
	h.spawnOp(5*time.Second, func(ctx context.Context, _ *state.Runtime) {
		for {
			gen := h.sideChatModelGen.Load()
			latest := h.sideChatModelLatest.Load()
			if latest != nil {
				h.InvokeRunningPluginUIRPC(
					ctx,
					collabsidechat.PluginID,
					collabsidechat.SettingsSlotID,
					"",
					"sidechat.set_default_model",
					map[string]any{"defaultModelId": *latest},
				)
			}
			if h.sideChatModelGen.Load() != gen {
				continue
			}
			h.sideChatModelSyncing.Store(false)
			// 释放标志前若刚好有新世代写入，重新接管排空，避免最后一次更新漏同步。
			if h.sideChatModelGen.Load() == gen || !h.sideChatModelSyncing.CompareAndSwap(false, true) {
				return
			}
		}
	})
}

// Close 幂等撤销运行时 Hook、工具过滤器包装与存储订阅并断开协作中心回调。
func (h *Host) Close() {
	if h == nil {
		return
	}
	if detach := h.detachRuntime.Swap(nil); detach != nil && *detach != nil {
		(*detach)()
	}
	h.releaseHubWiring()
	h.closePeerInboxCards()
	if h.rt != nil && h.rt.Collab != nil {
		h.rt.Collab.SetApprovalProbe(nil)
	}
	if h.roles != nil {
		h.roles.ClearAll()
		h.roles.Close()
	}
}

func (h *Host) pluginRuntime() *pluginruntime.Runtime {
	if h == nil || h.deps.PluginRuntime == nil {
		return nil
	}
	return h.deps.PluginRuntime()
}

func (h *Host) isPluginEnabled(pluginID string) bool {
	if h == nil || strings.TrimSpace(pluginID) == "" {
		return false
	}
	if rt := h.pluginRuntime(); rt != nil {
		return rt.IsPluginEnabled(pluginID)
	}
	return false
}

func (h *Host) callUISync(ctx context.Context, fn func()) error {
	if h == nil || h.rt == nil {
		return errors.New("host runtime unavailable")
	}
	if !h.rt.CallUI(ctx, fn) {
		return uiDispatchErr(ctx)
	}
	return nil
}

func (h *Host) spawnOp(timeout time.Duration, fn func(ctx context.Context, rt *state.Runtime)) {
	if h == nil || h.rt == nil || fn == nil {
		return
	}
	rt := h.rt
	rt.Spawn(func() {
		ctx, cancel := context.WithTimeout(cmp.Or(rt.LifeCtx, context.Background()), timeout)
		defer cancel()
		fn(ctx, rt)
	})
}

func uiDispatchErr(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New("ui dispatch unavailable")
}

func logCollabErr(op, id string, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("%s %s warning: %v", op, id, err)
	}
}

func pluginCatalogEntry(pluginRT *pluginruntime.Runtime, pluginID string) (pluginruntime.PluginEntry, bool) {
	if pluginRT != nil && pluginID != "" {
		snap := pluginRT.CatalogSnapshot()
		if idx := slices.IndexFunc(snap, func(e pluginruntime.PluginEntry) bool { return e.ID == pluginID }); idx >= 0 {
			return snap[idx], true
		}
	}
	return pluginruntime.PluginEntry{}, false
}
