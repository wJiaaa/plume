// Package collabbridge 封装主壳层原生协作模块（sessions/spawnsession/sidechat/subagents）的运行期宿主 Bridge，
// 统一管理常驻核心模块装配、工具注册/过滤、提及聚合器、侧聊子窗格与生命周期同步（零互斥锁）。
// bridge.go 定义精简 Deps、Bridge 结构体、模块装配、生命周期钩子及只读访问器。
package collabbridge

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/chat/composer/mentions"
	"plume/internal/app/chat/tools/spawncards"
	chattranscript "plume/internal/app/chat/transcript"
	panelframe "plume/internal/app/panel/frame"
	panelsidechat "plume/internal/app/panel/sidechat"
	panelsubagents "plume/internal/app/panel/subagents"
	setworktree "plume/internal/app/settings/dialog/worktree"
	"plume/internal/app/shell/pluginops/actions"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	turncollab "plume/internal/app/shell/turnctl/collab"
	collabsessions "plume/internal/app/shell/turnctl/collab/sessions"
	collabsidechat "plume/internal/app/shell/turnctl/collab/sidechat"
	collabspawnsession "plume/internal/app/shell/turnctl/collab/spawnsession"
	collabsubagents "plume/internal/app/shell/turnctl/collab/subagents"
	"plume/internal/app/shell/turnhost"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/tokens/icons"
)

// Deps 定义构造 collabbridge.Bridge 及其底层 L3 原生协作服务所需的最小具体依赖与窄回调。
type Deps struct {
	App              *state.App
	Sessions         *sessionctl.Controller
	Turns            *turnctl.Controller
	SubagentTabs     *turnhost.SubagentTabBinder
	WorktreeCoord    *wt.Coordinator
	PluginRuntime    func() *pluginruntime.Runtime
	PanelCtrl        func() *panelframe.Controller
	FrameHost        *panelframe.Host
	SideChatHost     *panelsidechat.Host
	SubagentsHost    *panelsubagents.Host
	TranscriptHost   *chattranscript.Host
	SidebarSessions  *sidebarsess.Host
	OpenSplitSession func(sessionID string) bool
	LifeCtx          func() context.Context
	ExternalMentions func(req stateplugins.MentionQuery, m locales.Messages) []stateplugins.MentionItem
}

// Bridge 独占并匿名内嵌唯一 L3 原生协作服务 *turncollab.Service，承载全部原生协作模块、面板调度与生命周期编排（零互斥锁）。
type Bridge struct {
	*turncollab.Service
	deps                Deps
	sessions            *collabsessions.Module
	spawn               *collabspawnsession.Module
	sideChat            *collabsidechat.Module
	subagents           *collabsubagents.Module
	spawnOfferCoord     *spawncards.OfferCoordinator
	mentionAgg          *mentions.Aggregator
	sideChatChildPanes  map[int]*chattranscript.ChildPane
	sideChatPaneIDs     map[int]string
	visibleSideChatTabs sync.Map
	spawnLiveSeq        atomic.Uint64
	detachRuntime       atomic.Pointer[func()]
}

// New 一次性构造 Bridge、唯一底层 *turncollab.Service 及全部 4 个原生协作模块（零两段回填）。
func New(deps Deps) *Bridge {
	b := &Bridge{deps: deps}
	if deps.App == nil {
		return b
	}
	app := deps.App
	var startTurn turncollab.StartTurnFunc
	if deps.Turns != nil {
		startTurn = deps.Turns.StartTurnAs
	}
	b.Service = turncollab.New(turncollab.Deps{
		App:              app,
		Runtime:          app.RT,
		DataDir:          app.DataDir,
		Sessions:         deps.Sessions,
		Turns:            deps.Turns,
		SubagentTabs:     deps.SubagentTabs,
		WorktreeCoord:    deps.WorktreeCoord,
		StartTurn:        startTurn,
		ListTools:        b.listTools,
		PeerLiveStatuses: b.peerLiveStatuses,
		PeerOnLetterSent: b.onPeerLetterSent,
		OnOfferDismiss: func(owner, _, offerID string) {
			if (owner == "" || strings.EqualFold(owner, collabspawnsession.ModuleID)) && b.spawn != nil {
				_, _ = b.spawn.ResolveOffer(offerID, collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDismiss})
			}
		},
		// 因为 turnctl/collab 不依赖 mygo/ui，所以由主壳 Bridge 在主线程将超限事件渲染为 Toast。
		OnAutoWakeLimitHit: func(sessionID, title string, limit int, onJump func()) {
			app.PushToast(ui.Toast{
				ID:       "collab-autowake-limit-" + sessionID,
				Type:     "warning",
				Action:   locales.AppToastJump(),
				Title:    locales.CollabChainQuotaHitToast(title, limit),
				OnAction: onJump,
			})
		},
		IsSideChatOwner: func(owner string) bool {
			return strings.EqualFold(strings.TrimSpace(owner), collabsidechat.ModuleID)
		},
		OnParentLifecycle: func(parentID, reason string) {
			if b.subagents != nil {
				b.subagents.ClearParentScheduler(parentID, reason)
			}
		},
	})
	b.initModules()
	return b
}

// SessionsModule 返回会话管理协作模块。
func (b *Bridge) SessionsModule() *collabsessions.Module {
	if b == nil {
		return nil
	}
	return b.sessions
}

// SpawnModule 返回衍生会话协作模块。
func (b *Bridge) SpawnModule() *collabspawnsession.Module {
	if b == nil {
		return nil
	}
	return b.spawn
}

// SideChatModule 返回侧聊协作模块。
func (b *Bridge) SideChatModule() *collabsidechat.Module {
	if b == nil {
		return nil
	}
	return b.sideChat
}

// CanAskInSideChat 报告指定会话是否允许从选区发起侧聊（须具备侧聊模块且非子会话）。
func (b *Bridge) CanAskInSideChat(sessionID string) bool {
	if b == nil || b.sideChat == nil || b.deps.App == nil {
		return false
	}
	if sid := strings.TrimSpace(sessionID); sid != "" {
		if sum, ok := b.deps.App.FindSession(sid); ok && sum.IsChild() {
			return false
		}
	}
	return true
}

// SubagentsModule 返回子智能体协作模块。
func (b *Bridge) SubagentsModule() *collabsubagents.Module {
	if b == nil {
		return nil
	}
	return b.subagents
}

// SpawnOfferCoord 返回衍生建议卡片的协调器。
func (b *Bridge) SpawnOfferCoord() *spawncards.OfferCoordinator {
	if b == nil {
		return nil
	}
	return b.spawnOfferCoord
}

// MentionAgg 返回汇总原生角色与外部插件提及条目的聚合器。
func (b *Bridge) MentionAgg() *mentions.Aggregator {
	if b == nil {
		return nil
	}
	return b.mentionAgg
}

func (b *Bridge) initModules() {
	if b == nil || b.Service == nil || b.deps.App == nil || b.deps.App.RT == nil {
		return
	}
	app := b.deps.App
	rt := app.RT
	svc := b.Service
	app.SyncRuntimeConfig()
	var offersPending, offersSeq atomic.Uint64
	b.spawnOfferCoord = spawncards.NewOfferCoordinator()
	b.sessions = collabsessions.New(svc, collabsessions.Options{
		Locale: locales.ActiveLocale,
	})
	b.spawn = collabspawnsession.New(svc, collabspawnsession.Options{
		Store: func() *session.Store { return rt.Data.Store },
		OffersEnabled: func() bool {
			if tok := offersPending.Load(); tok != 0 {
				return tok&1 == 1
			}
			return rt.Config().IsSpawnOffersEnabled()
		},
		SetOffersEnabled: func(on bool) {
			var bit uint64
			if on {
				bit = 1
			}
			tok := (offersSeq.Add(1) << 1) | bit
			offersPending.Store(tok)
			rt.PostUI(func() {
				app.Prefs.SetSpawnOffersEnabled(on)
				app.SavePreferences()
				offersPending.CompareAndSwap(tok, 0)
			})
		},
		DismissedIDs: func() []string { return rt.Config().SpawnDismissedProposalIDs() },
		SaveDismissedIDs: func(ids []string) {
			copied := slices.Clone(ids)
			rt.PostUI(func() {
				app.Prefs.SetSpawnDismissedProposalIDs(copied)
				app.SavePreferences()
			})
		},
		CanAutoSpawn:      app.RT.Collab.Causes().CanAutoSpawn,
		WorktreeAvailable: func() bool { return app.RT.Config().IsPluginEnabled(setworktree.PluginID, true) },
		OnSessionArchivedUI: func(change session.ArchiveChange) {
			app.RT.PostUI(func() {
				if b.deps.SidebarSessions != nil {
					sidebarsess.ApplyCommittedArchive(app, b.deps.SidebarSessions, change)
				}
			})
		},
		Locale:  locales.ActiveLocale,
		Spawn:   app.RT.Spawn,
		BaseCtx: b.lifeCtx,
		OnOfferPending: func(_ collabdata.OfferView) {
			app.RT.PostUI(func() {
				app.BumpApprovals()
				app.PluginsSignals().BumpLightSlots()
			})
		},
	})
	if app.RT.Collab != nil {
		app.RT.Collab.SetApprovalProbe(func(ctx context.Context, sessionIDs []string) map[string]bool {
			live := b.peerLiveStatuses(ctx, sessionIDs)
			if len(live) == 0 {
				return nil
			}
			waiting := make(map[string]bool, len(live))
			for sid, info := range live {
				if info.WaitingApproval {
					waiting[sid] = true
				}
			}
			return waiting
		})
	}
	b.sideChat = collabsidechat.New(svc, collabsidechat.Config{
		Store:            app.RT.Data.Store,
		Turns:            b.deps.Turns,
		App:              app,
		Runtime:          app.RT,
		DefaultModel:     func() string { return app.RT.Config().SideChatDefaultModel() },
		PeerLiveStatuses: svc.PeerLiveStatuses,
		IsSideVisible: func(_, sideID string) bool {
			return b.isSideChatChildVisible(sideID)
		},
		OnSessionDeleted: func(sid string) {
			app.RT.PostUI(func() {
				b.discardSideChatChildDrafts(sid)
				if b.deps.Sessions != nil {
					b.deps.Sessions.CleanupDeletedSessions([]string{sid}, map[string]bool{sid: true})
					b.deps.Sessions.ReloadSessions()
				} else {
					app.DiscardSessionDraft(sid)
				}
			})
		},
	})
	b.sideChat.Subscribe(func(_ string) {
		app.RT.PostUI(func() {
			app.PanelSignals().BumpTabMeta()
			app.PanelSignals().BumpFrame()
		})
	})
	b.subagents = collabsubagents.NewModule(svc, app.DataDir, collabsubagents.Options{
		ListModels: b.subagentModelEntries,
		LoadMessages: func(ctx context.Context, sessionID string) ([]llm.Message, error) {
			if app.RT == nil || app.RT.Data == nil || app.RT.Data.Store == nil {
				return nil, nil
			}
			return app.RT.Data.Store.Messages(ctx, sessionID)
		},
	})
	cfg := app.RT.Config()
	app.Settings.SetSideChatModel(cfg.SideChatDefaultModel())
	b.mentionAgg = mentions.NewAggregator(mentions.Config{
		BaseCtx:  b.lifeCtx,
		Spawn:    app.RT.Spawn,
		Dispatch: app.RT.PostUI,
		OnUpdate: func() {
			if cp := app.ActivePane(); cp != nil {
				cp.EnsureComposer().ComposerSignals().BumpAutocomplete()
			}
		},
		NativeRoles: func(cwd string) []subagent.RoleSpec {
			if b.subagents == nil {
				return nil
			}
			return b.subagents.Roles().EnabledRoles(cwd)
		},
		ExternalSnapshot: b.deps.ExternalMentions,
	})
}

// RegisterModules 向 Agent 工具注册表永久登记全部常驻原生协作工具与钩子。
func (b *Bridge) RegisterModules(reg *agent.Registry) {
	if b == nil || reg == nil {
		return
	}
	if b.sessions != nil {
		b.sessions.Register(reg)
	}
	if b.spawn != nil {
		b.spawn.Register(reg)
	}
	if b.sideChat != nil {
		b.sideChat.Register(reg)
	}
	if b.subagents != nil {
		b.subagents.Register(reg)
	}
}

// ToolFilter 返回常驻原生协作模块的会话级工具作用域过滤器（限定侧聊工具仅在侧聊子会话内可见）。
func (b *Bridge) ToolFilter(store *session.Store) func(sessionID string, tool agent.Tool) bool {
	if b == nil {
		return func(string, agent.Tool) bool { return true }
	}
	return collabsidechat.ToolFilter(store)
}

// BuiltinSpecs 返回 4 个常驻核心协作模块在「设置 › 插件 › 内置」中的统一目录条目（仅展示与配置，不可停用）。
func (b *Bridge) BuiltinSpecs() []actions.NativeBuiltinSpec {
	makeSpec := func(id string, name, desc func(locales.Messages) string, icon *ui.SVG) actions.NativeBuiltinSpec {
		return actions.NativeBuiltinSpec{
			ID:          id,
			Name:        name,
			Description: desc,
			Version:     "1.0.0",
			Category:    stateplugins.CategoryCollaboration,
			Icon:        icon,
			CanDisable:  false,
			HasSettings: true,
		}
	}
	return []actions.NativeBuiltinSpec{
		makeSpec(collabsessions.ModuleID, locales.Messages.SessionsPluginName, locales.Messages.SessionsPluginDesc, icons.MessagesSquare),
		makeSpec(collabspawnsession.ModuleID, locales.Messages.SpawnPluginName, locales.Messages.SpawnPluginDesc, icons.MessageSquarePlus),
		makeSpec(collabsidechat.ModuleID, locales.Messages.SideChatPanelTitle, locales.Messages.SideChatPluginDesc, icons.MessagesSquare),
		makeSpec(subagent.ModuleID, locales.Messages.SubagentsPanelTitle, locales.Messages.SubagentsPluginDesc, icons.Bot),
	}
}

// MountWatchers 挂载衍生会话模块依赖的审批、视图与会话列表变更监听。
func (b *Bridge) MountWatchers() {
	if b == nil || b.spawn == nil || b.deps.App == nil {
		return
	}
	app := b.deps.App
	first := true
	ui.Watch(func() [3]uint64 {
		return [3]uint64{app.WatchApprovalsRev(), app.WatchViewsRev(), app.SidebarSignals().WatchSessions()}
	}, func(_, _ [3]uint64) {
		if first {
			first = false
			return
		}
		snaps := capabilities.CollectSessionStatusSnaps(app)
		seq := b.spawnLiveSeq.Add(1)
		for sid, st := range snaps {
			b.spawn.OnSessionLive(sid, b.activeTurnID(sid), seq, st.Running, st.WaitingCount, st.Done)
		}
	})
}

// SyncTurnStarted 向衍生会话与侧聊模块广播回合开始事件。
func (b *Bridge) SyncTurnStarted(sid, tid string) {
	if b == nil {
		return
	}
	if b.spawn != nil {
		b.spawn.OnTurnStarted(sid, tid)
	}
	if b.sideChat != nil && b.deps.App != nil && b.deps.App.RT != nil {
		app := b.deps.App
		app.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
			defer cancel()
			b.sideChat.OnTurnStarted(ctx, sid, tid)
		})
	}
}

// SyncTurnFinished 异步向衍生会话、侧聊与子智能体模块广播回合结束事件。
func (b *Bridge) SyncTurnFinished(sid, tid string, normOutcome pluginapi.HookOutcome, stopReason, errMsg string) {
	if b == nil || b.deps.App == nil {
		return
	}
	app := b.deps.App
	if b.spawn != nil {
		app.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
			defer cancel()
			b.spawn.OnTurnFinished(ctx, sid, tid, string(normOutcome))
		})
	}
	if b.sideChat != nil {
		app.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
			defer cancel()
			b.sideChat.OnTurnFinished(ctx, sid, string(normOutcome))
		})
	}
	if b.subagents != nil {
		app.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
			defer cancel()
			b.subagents.HandleTurnFinished(ctx, sid, string(normOutcome), stopReason, errMsg)
		})
	}
}

// SyncSessionArchived 同步会话归档状态给衍生会话与侧聊模块（保留活跃轮次与在跑子智能体自然收尾，不提前标停）。
func (b *Bridge) SyncSessionArchived(sid string, archived bool) {
	if b == nil {
		return
	}
	if !archived {
		// 归档会清空投递中心里的队列，恢复会话时按账本把没送到的结果装回来。
		b.Service.RestorePendingReports(sid)
	}
	if b.spawn != nil {
		b.spawn.OnSessionArchived(sid, archived)
	}
	if b.sideChat != nil && b.deps.App != nil && b.deps.App.RT != nil {
		app := b.deps.App
		app.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
			defer cancel()
			b.sideChat.OnSessionArchived(ctx, sid, archived)
		})
	}
}

// SyncSessionDeleted 清理已删除会话在子智能体调度器、衍生会话与侧聊模块中的运行态。
func (b *Bridge) SyncSessionDeleted(sid string) {
	if b == nil {
		return
	}
	if b.subagents != nil {
		b.subagents.ClearParentScheduler(sid, delivery.TaskStopParentDeleted)
	}
	if b.spawn != nil {
		b.spawn.OnSessionDeleted(sid)
	}
	if b.sideChat != nil {
		b.sideChat.OnSessionDeleted(b.lifeCtx(), sid)
	}
}

// Close 幂等撤销运行时订阅并关闭提及聚合器、子智能体模块及底层原生协作服务。
func (b *Bridge) Close() {
	if b == nil {
		return
	}
	if detach := b.detachRuntime.Swap(nil); detach != nil && *detach != nil {
		(*detach)()
	}
	if b.mentionAgg != nil {
		b.mentionAgg.Close()
	}
	if b.subagents != nil {
		b.subagents.Close()
	}
	b.spawn.Close()
	if b.Service != nil {
		b.Service.Close()
	}
}

// InvalidateMentions 使提及候选缓存失效（供设置变更与插件目录变更触发）。
func (b *Bridge) InvalidateMentions() {
	if b != nil && b.mentionAgg != nil {
		b.mentionAgg.Invalidate()
	}
}

func (b *Bridge) subagentModelEntries() []collabsubagents.ModelEntry {
	if b == nil || b.deps.App == nil {
		return nil
	}
	app := b.deps.App
	readModels := func() []collabsubagents.ModelEntry {
		models := app.Models()
		out := make([]collabsubagents.ModelEntry, 0, len(models))
		for _, m := range models {
			if id := strings.TrimSpace(m.Id); id != "" {
				out = append(out, collabsubagents.ModelEntry{
					ID:               id,
					ModelID:          strings.TrimSpace(m.ModelID),
					Name:             strings.TrimSpace(m.Name),
					Provider:         strings.TrimSpace(m.Provider),
					SupportsThinking: m.SupportsThinking,
				})
			}
		}
		return out
	}
	// 因为 agent://models 由后台工具协程触发，而 App.Models 归 UI 主线程独占，
	// 所以仅在无头同步模式内联读取，异步 UI 生命周期一律经 CallUI 回切主线程。
	if app.RT == nil || !app.RT.IsAsyncUI() {
		return readModels()
	}
	ctx, cancel := context.WithTimeout(b.lifeCtx(), 3*time.Second)
	defer cancel()
	var out []collabsubagents.ModelEntry
	if !app.RT.CallUI(ctx, func() {
		out = readModels()
	}) {
		return nil
	}
	return out
}

func (b *Bridge) frameCtrl() *panelframe.Controller {
	if b == nil || b.deps.PanelCtrl == nil {
		return nil
	}
	return b.deps.PanelCtrl()
}

func (b *Bridge) lifeCtx() context.Context {
	if b != nil && b.deps.LifeCtx != nil {
		if ctx := b.deps.LifeCtx(); ctx != nil {
			return ctx
		}
	}
	return context.Background()
}

func (b *Bridge) activeTurnID(sid string) string {
	if b == nil || b.deps.Turns == nil {
		return ""
	}
	return b.deps.Turns.ActiveTurnID(sid)
}
