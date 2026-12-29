// Package collabbridge 封装主壳层原生协作模块（sessions/spawnsession/sidechat/subagents）的运行期宿主 Bridge，
// 统一管理模块装配、工具注册/过滤、热启停、提及聚合器、侧聊子窗格与生命周期同步（零互斥锁）。
// bridge.go 定义精简 Deps、Bridge 结构体、模块装配与启停、生命周期钩子及只读访问器。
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
	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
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
	PopoutTabRefs    func() []statewf.PanelTabRef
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
		App:           app,
		Runtime:       app.RT,
		DataDir:       app.DataDir,
		Sessions:      deps.Sessions,
		Turns:         deps.Turns,
		SubagentTabs:  deps.SubagentTabs,
		WorktreeCoord: deps.WorktreeCoord,
		StartTurn:     startTurn,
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

// IsNativeSubagentKernelTool 报告工具名是否属于内核级子智能体原语。
func IsNativeSubagentKernelTool(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case "task", "stop_subagent", "yield":
		return true
	default:
		return false
	}
}

func (b *Bridge) initModules() {
	if b == nil || b.Service == nil || b.deps.App == nil || b.deps.App.RT == nil {
		return
	}
	app := b.deps.App
	svc := b.Service
	app.SyncRuntimeConfig()
	var offersPending, offersSeq atomic.Uint64
	b.spawnOfferCoord = spawncards.NewOfferCoordinator()
	b.sessions = collabsessions.New(svc, collabsessions.Options{
		Enabled: func() bool { return b.IsModuleEnabled(collabsessions.ModuleID) },
		Locale:  locales.ActiveLocale,
	})
	b.spawn = collabspawnsession.New(svc, collabspawnsession.Options{
		Store:   func() *session.Store { return app.RT.Data.Store },
		Enabled: func() bool { return b.IsModuleEnabled(collabspawnsession.ModuleID) },
		OffersEnabled: func() bool {
			if tok := offersPending.Load(); tok != 0 {
				return tok&1 == 1
			}
			return app.RT.Config().IsSpawnOffersEnabled()
		},
		SetOffersEnabled: func(on bool) {
			var bit uint64
			if on {
				bit = 1
			}
			tok := (offersSeq.Add(1) << 1) | bit
			offersPending.Store(tok)
			app.RT.PostUI(func() {
				app.Prefs.SetSpawnOffersEnabled(on)
				app.SavePreferences()
				offersPending.CompareAndSwap(tok, 0)
			})
		},
		DismissedIDs: func() []string { return app.RT.Config().SpawnDismissedProposalIDs() },
		SaveDismissedIDs: func(ids []string) {
			copied := slices.Clone(ids)
			app.RT.PostUI(func() {
				app.Prefs.SetSpawnDismissedProposalIDs(copied)
				app.SavePreferences()
			})
		},
		CanAutoSpawn:      app.RT.Collab.Causes().CanAutoSpawn,
		WorktreeAvailable: func() bool { return app.RT.Config().IsPluginEnabled(setworktree.PluginID, true) },
		OnSessionArchivedUI: func(sid string) {
			app.RT.PostUI(func() {
				if b.deps.SidebarSessions != nil {
					sidebarsess.SetSessionArchived(app, b.deps.SidebarSessions, sid, true)
				}
			})
		},
		Locale: locales.ActiveLocale,
		OnOfferPending: func(_ collabdata.OfferView) {
			app.RT.PostUI(func() {
				app.BumpApprovals()
				app.PluginsSignals().BumpLightSlots()
			})
		},
	})
	b.sideChat = collabsidechat.New(svc, collabsidechat.Config{
		Store:        app.RT.Data.Store,
		Turns:        b.deps.Turns,
		App:          app,
		Runtime:      app.RT,
		IsEnabled:    func() bool { return b.IsModuleEnabled(collabsidechat.ModuleID) },
		DefaultModel: func() string { return app.RT.Config().SideChatDefaultModel() },
		IsSideVisible: func(_, sideID string) bool {
			return b.isSideChatChildVisible(sideID)
		},
		OnSessionDeleted: func(_ string) {
			app.RT.PostUI(func() {
				if b.deps.Sessions != nil {
					b.deps.Sessions.ReloadSessions()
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
	for _, id := range []string{collabsessions.ModuleID, collabspawnsession.ModuleID, collabsidechat.ModuleID, subagent.ModuleID} {
		if !cfg.IsPluginEnabled(id, true) {
			b.MarkModuleDisabled(id)
		}
	}
	app.Settings.SetSideChatSettings(cfg.SideChatDefaultModel(), cfg.IsPluginEnabled(collabsidechat.ModuleID, true))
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
			if !b.IsModuleEnabled(subagent.ModuleID) || b.subagents == nil {
				return nil
			}
			return b.subagents.Roles().EnabledRoles(cwd)
		},
		ExternalSnapshot: b.deps.ExternalMentions,
	})
}

// RegisterModules 向 Agent 工具注册表登记全部原生协作工具与钩子。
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
		for _, t := range b.subagents.Tools() {
			reg.RegisterPluginTool(subagent.ModuleID, t)
		}
		reg.RegisterPluginHook(subagent.ModuleID, b.subagents.AgentHook())
	}
}

// ToolFilter 组合 4 个原生协作模块的会话级工具过滤器。
func (b *Bridge) ToolFilter(store *session.Store) func(sessionID string, tool agent.Tool) bool {
	if b == nil {
		return func(string, agent.Tool) bool { return true }
	}
	sessionsFilter := b.sessions.ToolFilter()
	spawnFilter := b.spawn.ToolFilter()
	sideChatFilter := collabsidechat.ToolFilter(store)
	return func(sessionID string, tool agent.Tool) bool {
		if !sessionsFilter(sessionID, tool) || !spawnFilter(sessionID, tool) || !sideChatFilter(sessionID, tool) {
			return false
		}
		if tool != nil && collabsidechat.IsTool(tool.Definition().Name) && !b.IsModuleEnabled(collabsidechat.ModuleID) {
			return false
		}
		if tool != nil && IsNativeSubagentKernelTool(tool.Definition().Name) && !b.IsModuleEnabled(subagent.ModuleID) {
			return false
		}
		return true
	}
}

// IsModuleEnabled 报告指定原生协作模块当前是否处于启用态。
func (b *Bridge) IsModuleEnabled(id string) bool {
	if b == nil || b.deps.App == nil {
		return false
	}
	if b.Service != nil && b.Service.IsModuleDisabled(id) {
		return false
	}
	if b.deps.App.RT == nil {
		return true
	}
	return b.deps.App.RT.Config().IsPluginEnabled(id, true)
}

// SetModuleEnabled 热切换指定原生协作模块的启停态并同步面板、目录与提及缓存。
func (b *Bridge) SetModuleEnabled(id string, enabled bool) error {
	app := b.deps.App
	app.Prefs.SetPluginEnabled(id, enabled)
	app.SavePreferences()
	if enabled {
		if b.Service != nil {
			b.Service.EnableModule(id)
		}
		if id == subagent.ModuleID && b.subagents != nil {
			b.subagents.Enable()
		}
	} else if b.Service != nil {
		token := b.Service.MarkModuleDisabledToken(id)
		b.CloseSubsessionPanelsOnUI(id)
		app.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(b.Service.WithDisableToken(b.lifeCtx(), token), 10*time.Second)
			defer cancel()
			switch id {
			case collabspawnsession.ModuleID:
				if b.spawn != nil && b.Service.MatchesDisableToken(ctx, id) {
					b.spawn.HotDisable(ctx)
				}
				b.Service.HotDisableModule(ctx, id)
			case subagent.ModuleID:
				if b.subagents != nil {
					b.subagents.HotDisable(ctx)
				} else {
					b.Service.HotDisableModule(ctx, id)
				}
			default:
				b.Service.HotDisableModule(ctx, id)
			}
		})
	}
	if id == collabsidechat.ModuleID {
		app.Settings.SetSideChatSettings(app.RT.Config().SideChatDefaultModel(), enabled)
	}
	if b.mentionAgg != nil {
		b.mentionAgg.Invalidate()
	}
	if fc := b.frameCtrl(); fc != nil {
		fc.ReconcileCatalog()
	}
	app.PluginsSignals().BumpCatalog()
	app.PluginsSignals().BumpLightSlots()
	app.PanelSignals().BumpFrame()
	app.SidebarSignals().BumpSessions()
	return nil
}

// BuiltinSpecs 返回 4 个原生协作模块在「设置 › 插件 › 内置」中的统一目录条目。
func (b *Bridge) BuiltinSpecs() []actions.NativeBuiltinSpec {
	makeSpec := func(id string, name, desc func(locales.Messages) string, icon *ui.SVG) actions.NativeBuiltinSpec {
		modID := id
		return actions.NativeBuiltinSpec{
			ID:          modID,
			Name:        name,
			Description: desc,
			Version:     "1.0.0",
			Category:    stateplugins.CategoryCollaboration,
			Icon:        icon,
			CanDisable:  true,
			HasSettings: true,
			IsEnabled:   func() bool { return b.IsModuleEnabled(modID) },
			SetEnabled:  func(on bool) error { return b.SetModuleEnabled(modID, on) },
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

// SyncTurnStarted 向衍生会话模块广播回合开始事件。
func (b *Bridge) SyncTurnStarted(sid, tid string) {
	if b != nil && b.spawn != nil {
		b.spawn.OnTurnStarted(sid, tid)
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

// SyncSessionArchived 同步会话归档状态给衍生会话模块。
func (b *Bridge) SyncSessionArchived(sid string, archived bool) {
	if b != nil && b.spawn != nil {
		b.spawn.OnSessionArchived(sid, archived)
	}
}

// SyncSessionDeleted 清理已删除会话在衍生会话与侧聊模块中的运行态。
func (b *Bridge) SyncSessionDeleted(sid string) {
	if b == nil {
		return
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
	out := make([]collabsubagents.ModelEntry, 0, len(b.deps.App.Models))
	for _, m := range b.deps.App.Models {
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
