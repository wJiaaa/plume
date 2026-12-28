// app.go 定义主应用状态结构体 app 与初始化/收尾入口 newApp / close。
package shell

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	"plume/internal/app/chat/composer/mentions"
	chatfilelink "plume/internal/app/chat/filelink"
	chatmd "plume/internal/app/chat/markdown"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/tools/spawncards"
	chattranscript "plume/internal/app/chat/transcript"
	deskannotate "plume/internal/app/desktop/annotate"
	deskbridge "plume/internal/app/desktop/bridge"
	deskweb "plume/internal/app/desktop/bridge/web"
	panelctrl "plume/internal/app/desktop/bridge/web/panelctrl"
	webtools "plume/internal/app/desktop/bridge/web/tools"
	deskonboarding "plume/internal/app/desktop/onboarding"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskstage "plume/internal/app/desktop/stage"
	deskupdater "plume/internal/app/desktop/updater"
	deskwin "plume/internal/app/desktop/windows"
	panelbrowser "plume/internal/app/panel/browser"
	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	panelgit "plume/internal/app/panel/git"
	panelplan "plume/internal/app/panel/plan"
	panelpreview "plume/internal/app/panel/preview"
	panelsidechat "plume/internal/app/panel/sidechat"
	panelsubagents "plume/internal/app/panel/subagents"
	panelterminal "plume/internal/app/panel/terminal"
	panelwebpreview "plume/internal/app/panel/webpreview"
	setappearance "plume/internal/app/settings/appearance"
	setdialog "plume/internal/app/settings/dialog"
	setmodels "plume/internal/app/settings/models"
	setproviders "plume/internal/app/settings/providers"
	setstorage "plume/internal/app/settings/storage"
	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/shell/pluginops/actions"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/pluginops/collab"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/screenhost"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	collabsessions "plume/internal/app/shell/turnctl/collab/sessions"
	collabsidechat "plume/internal/app/shell/turnctl/collab/sidechat"
	collabspawnsession "plume/internal/app/shell/turnctl/collab/spawnsession"
	collabsubagents "plume/internal/app/shell/turnctl/collab/subagents"
	"plume/internal/app/shell/turnhost"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/sidebar/rail/sessioncards"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/agent/tools"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/engines/pluginsurface"
)

type panelHosts struct {
	browser      panelbrowser.Host
	files        panelfiles.Host
	preview      panelpreview.Host
	webpreview   panelwebpreview.Host
	git          panelgit.Host
	plan         panelplan.Host
	sidechat     panelsidechat.Host
	subagents    panelsubagents.Host
	terminal     panelterminal.Host
	frame        panelframe.Host
	subagentTabs *turnhost.SubagentTabBinder
}

type settingsHosts struct {
	providers  setproviders.Host
	models     setmodels.Host
	appearance setappearance.Host
	storage    setstorage.Host
	dialog     setdialog.Host
}

type sidebarHosts struct {
	projects sidebarproj.Host
	sessions sidebarsess.Host
	rail     sidebarrail.Host
}

type desktopHosts struct {
	annotate   deskannotate.Host
	bridge     deskbridge.Host
	onboarding deskonboarding.Host
	overlays   deskoverlays.Host
	stage      deskstage.Host
	updater    deskupdater.Host
	windows    deskwin.Host
}

type chatHosts struct {
	filelink   chatfilelink.Host
	modelmenu  chatmodelmenu.Host
	markdown   chatmd.Host
	cards      chattranscript.CardsHost
	tools      chattools.Host
	running    chatrun.Host
	composer   chatcomposer.Host
	transcript chattranscript.Host
}

// app 值嵌入共享状态内核 state.App，并作为唯一组合根持有各业务控制器与三个插件宿主句柄。
type app struct {
	state.App
	sessions            *sessionctl.Controller
	turns               *turnctl.Controller
	stage               *deskstage.Controller
	panelCtrl           *panelframe.Controller
	overlayBuilders     deskoverlays.OverlayBuilders
	settings            settingsHosts
	panels              panelHosts
	sidebar             sidebarHosts
	desktop             desktopHosts
	onboarding          deskonboarding.State
	foxIntro            *deskonboarding.FoxIntroController
	replayFoxIntroHook  func() bool
	chat                chatHosts
	turnHost            turnhost.Host
	appearanceHost      appearancehost.Host
	pluginUIMgr         *pluginui.Manager
	extUI               *pluginui.ExternalUIAdapter
	actions             *actions.Host
	collab              *collab.Host
	collabSessions      *collabsessions.Module
	collabSpawn         *collabspawnsession.Module
	collabSideChat      *collabsidechat.Module
	collabSubagents     *collabsubagents.Module
	spawnOfferCoord     *spawncards.OfferCoordinator
	mentionAgg          *mentions.Aggregator
	sideChatChildPanes  map[int]*chattranscript.ChildPane
	visibleSideChatTabs sync.Map
	spawnLiveSeq        atomic.Uint64
	webSvc              atomic.Pointer[deskweb.Service]
	webPanelCtrl        *panelctrl.Controller
	webTools            *webtools.Toolkit
	webExternal         *deskWebExternalBackend
	webSettingsRev      *ui.Signal[uint64]
	detachWebStore      atomic.Pointer[func()]
	steward             *capabilities.Steward
	pluginPersistReady  atomic.Bool
	closing             atomic.Bool
	screenHost          *screenhost.Service
	pluginRT            atomic.Pointer[pluginruntime.Runtime]
	unregPluginV2       atomic.Pointer[func()]
	mainWin             atomic.Pointer[mygo.Window]
	mainFrameHandle     ui.Element
	lastChromeRight     float32
	platformOS          string
	worktreeCoord       *wt.Coordinator
	railPanel           railPanelState
	sessionCards        *sessioncards.Tracker
	sessionCardWaiting  map[string]struct{}
}

// newApp 构造停在新对话上的主应用，并一次性建齐并发安全 Runtime、各业务控制器与插件宿主句柄。
func newApp(dataDir string, store *session.Store, pref state.Preferences, update func(fn func())) *app {
	pref.SidebarWidth = state.NormalizeSidebarWidth(pref.SidebarWidth)
	pref.PanelWidth = state.NormalizePanelWidth(pref.PanelWidth)

	var a *app
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:   dataDir,
		Store:     store,
		Dispatch:  update,
		TrashItem: mygo.Shell.TrashItem,
		OnPrefsWriteErr: func(err error) {
			message := locales.ErrorPrefsSaveFailed(err.Error())
			if a != nil && a.RT != nil {
				a.RT.Dispatch(func() {
					a.SetErrorText(message)
					a.BumpChatBanner()
				})
			}
		},
		InitialConfig: state.BuildRuntimeConfig(pref),
	})

	a = &app{App: state.App{
		RT:          rt,
		DataDir:     dataDir,
		Prefs:       state.NewPrefsStore(pref),
		Views:       map[string]*state.SessionView{},
		SidebarOpen: true,
		SessionList: sidebarsess.NewSessionListState(),
		Host: state.HostBridgeState{
			ApplyThemeSource: mygo.Theme.SetSource,
			Updater:          deskupdater.NewDefaultUpdater(dataDir),
			NewPopoutWindow:  deskwin.DefaultPopoutWindowFactory,
			OpenFileDialog: func(opts mygo.OpenDialogOptions) ([]string, error) {
				if p := platform.E2EAttachFilePath(); p != "" {
					return []string{p}, nil
				}
				return mygo.Dialog.Open(opts)
			},
			OpenDirDialog:       mygo.Dialog.Open,
			SaveFileDialog:      mygo.Dialog.Save,
			ReadClipboardImage:  mygo.Clipboard.ReadImage,
			ReadClipboardFiles:  mygo.Clipboard.ReadFiles,
			WriteClipboardText:  mygo.Clipboard.WriteText,
			WriteClipboardImage: mygo.Clipboard.WriteImage,
		},
		HostRuntime: state.HostRuntimeState{
			Upd: state.UpdateState{Channel: pref.ResolvedUpdateChannel()},
		},
		Workspace: state.WorkspaceUIState{
			WorkspaceCache: map[string]*state.WorkspaceCacheEntry{},
		},
		SessionWindows: map[string]*state.SessionPopoutWindow{},
		Settings: state.SettingsUIState{
			SettingsSection:  state.SecGeneral,
			ArchivedSelected: map[string]bool{},
		},
		PluginSurfaces: pluginsurface.NewState(nil),
	}, sessionCards: &sessioncards.Tracker{}}
	a.PluginSurfaces.SetTextResolver(resolvePluginSurfaceText)
	a.PushHistory("")
	rt.Ext.ShutdownPlugins = a.shutdownPluginsAndDevices
	rt.Data.AlwaysAllow.SetOnChange(func() {
		rt.Dispatch(func() { a.Settings.BumpAlwaysAllowRev() })
	})
	a.Composer.InitDefaults()
	a.EnsurePanes()
	if primaryPS := a.MainWindow().EnsurePane(a.PrimaryPane()); primaryPS != nil {
		primaryPS.ModelMenu.SetPick(state.RailPickAll)
	}
	a.EnsureSplitStage()
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.FileChanges = rt.Data.FileChanges
	a.sessions = sessionctl.New(&a.App)
	a.turns = turnctl.New(&a.App, a.sessions)
	a.panels.subagentTabs = turnhost.NewSubagentTabBinder()
	a.worktreeCoord = a.sessions.InitWorktree(dataDir)
	a.wireHosts()
	appearancehost.Init(&a.App, &a.appearanceHost)
	deskupdater.CleanupOldFilesAsync(&a.App)
	if store != nil {
		reg := agent.NewRegistry()
		tools.RegisterBuiltins(reg)
		if a.webTools != nil {
			for _, tl := range a.webTools.AllTools() {
				reg.RegisterTool(tl)
			}
		}
		reg.RegisterTool(agent.NewNativeUIHelpTool())
		reg.RegisterHook(agent.NewNativeUIHook(rt.Data.NativeUIDiags, func() bool {
			return rt.Config().NativeUIEnabled()
		}))
		reg.RegisterHook(a.newNativeWebPromptHook())
		a.registerNativeCollabModules(reg)
		rt.Agent = agent.NewKernel(store, reg)
		a.configureAgentSessionToolFilter(store)
		rt.Agent.SetAlwaysAllowStore(rt.Data.AlwaysAllow)
		rt.Agent.SetPresetStore(rt.Data.PromptPresets)
		rt.Agent.SetScratchManager(rt.Data.ScratchMgr)
		rt.Agent.SetFileChangesManager(rt.Data.FileChanges)
		a.wireCollabHub()
		turnhost.InitJobsRuntime(&a.App, reg, &a.panels.terminal, func(sid, payload string) {
			if sid != "" && payload != "" {
				sourceID, _ := delivery.ExtractBackgroundSourceID(payload)
				a.turns.DeliverBackgroundNotice(sid, sourceID, payload)
			}
		})
		if a.RT.Ext.BgJobs != nil && rt.Agent != nil {
			bus := rt.Agent.DeliveryBus()
			a.RT.Ext.BgJobs.SetOnRetract(func(sid, jobID string) {
				bus.RetractBackgroundNotice(sid, jobID)
			})
			bus.SetBackgroundFlushHook(func(sid string) {
				rt.Dispatch(func() {
					a.turns.OnBackgroundNoticesReady(sid)
				})
			})
		}
		turnhost.InitExtensionsRuntime(&a.App, &a.turnHost, reg)
		if router := rt.Agent.ResourceRouter(); router != nil && a.collabSubagents != nil {
			_ = router.Register(a.collabSubagents.ResourceHandler())
		}
		turnhost.PruneStartupOrphansAsync(rt)
	}
	return a
}

func (a *app) configureAgentSessionToolFilter(store *session.Store) {
	rt := a.RT
	baseToolFilter := agent.NativeUISessionToolFilter(
		func() bool { return rt.Config().NativeUIEnabled() },
		a.IsTopLevelSession,
	)
	sessionsFilter := a.collabSessions.ToolFilter()
	spawnFilter := a.collabSpawn.ToolFilter()
	sideChatFilter := collabsidechat.ToolFilter(store)
	rt.Agent.SetSessionToolFilter(func(sessionID string, tool agent.Tool) bool {
		if !baseToolFilter(sessionID, tool) {
			return false
		}
		if a.webTools != nil && tool != nil && !a.webTools.IsToolEnabled(tool.Definition().Name) {
			return false
		}
		if !sessionsFilter(sessionID, tool) || !spawnFilter(sessionID, tool) || !sideChatFilter(sessionID, tool) {
			return false
		}
		if tool != nil && collabsidechat.IsTool(tool.Definition().Name) && !a.isNativeCollabModuleEnabled(collabsidechat.ModuleID) {
			return false
		}
		if tool != nil && isNativeSubagentKernelTool(tool.Definition().Name) && !a.isNativeCollabModuleEnabled(subagent.ModuleID) {
			return false
		}
		return true
	})
}

// wireCollabHub 由组合根独占绑定 turns/sessions 的协作唤醒回调，并纳入 collab.Host 的单调世代对称清理闭环。
func (a *app) wireCollabHub() func() {
	if a == nil || a.collab == nil {
		return func() {}
	}
	turns := a.turns
	sessions := a.sessions
	collabHost := a.collab
	return collabHost.WireCollabHub(func(isActive func() bool, hub *delivery.CollabHub) func() {
		wiredWake := false
		if turns != nil {
			wiredWake = true
			turns.WakeCollabSession = func(sid string) {
				if !isActive() {
					return
				}
				collabHost.WakeCollabSessionOnUI(sid)
			}
		}
		wiredLoaded := false
		if sessions != nil && hub != nil {
			wiredLoaded = true
			sessions.OnSessionLoaded = func(sid string) {
				if !isActive() {
					return
				}
				collabHost.SyncAwaitingForSession(sid)
				if hub.ReadyCount(sid) > 0 {
					collabHost.WakeCollabSessionOnUI(sid)
				}
			}
		}
		return func() {
			if wiredWake {
				turns.WakeCollabSession = nil
			}
			if wiredLoaded {
				sessions.OnSessionLoaded = nil
			}
		}
	})
}

// close 幂等回收全部运行中会话、更新任务、OAuth 流程、面板终端、后台串行写盘队列与全部设备宿主服务。
func (a *app) close() {
	if a == nil || a.RT == nil {
		return
	}
	if a.foxIntro != nil {
		a.foxIntro.Abort("app_quit")
	}
	a.RT.Close(2*time.Second, func() {
		for _, view := range a.Views {
			if view != nil && view.Cancel != nil {
				view.Cancel()
			}
		}
		if draft := a.DraftView(); draft != nil && draft.Cancel != nil {
			draft.Cancel()
		}
		deskupdater.ShutdownAndFlush(&a.App, deskupdater.DefaultShutdownFlushTimeout)
		a.AgentRuntime.ExtensionsHub.CancelAllOAuth()
		a.SessionList.HoverCard.CancelLoad()
	}, func() {
		deskwin.CloseAllSessionTerminals(&a.App, &a.desktop.windows)
	})
}

// closeDeviceServices 按稳定逆序幂等回收全局热键/采屏、协作定时调度、WebView 与动作宿主。
func (a *app) closeDeviceServices() {
	if a == nil {
		return
	}
	a.closing.Store(true)
	if a.screenHost != nil {
		a.screenHost.CloseAll()
	}
	if a.mentionAgg != nil {
		a.mentionAgg.Close()
	}
	if a.collabSubagents != nil {
		a.collabSubagents.Close()
	}
	if a.collab != nil {
		a.collab.Close()
	}
	a.closeWebRuntime()
	if a.actions != nil {
		a.actions.Close()
	}
}

// bootstrapBuiltinPlugins 在取得设备服务前完成 UI 绑定初始化与内置插件整批注册；失败时仅撤销本次 UI 绑定。
func (a *app) bootstrapBuiltinPlugins(pluginRT *pluginruntime.Runtime, dataDir string) error {
	if pluginRT == nil || pluginRT.IsClosed() {
		return errors.New("plugin runtime unavailable")
	}
	if err := a.initPluginUIManager(pluginRT, dataDir); err != nil {
		return err
	}
	if err := RegisterBuiltinContractPlugins(pluginRT, a.pluginUIMgr, dataDir); err != nil {
		a.rollbackPluginUIManager(pluginRT)
		return err
	}
	a.ensureWebService()
	a.initScreenHost(pluginRT, dataDir)
	return nil
}

func (a *app) newNativeWebPromptHook() agent.Hook {
	return turnctl.NewNativeWebPromptHook(
		func() (string, string) {
			if a == nil || a.webTools == nil {
				return "", ""
			}
			var browserSkill, previewGuide string
			if a.webTools.BrowserEnabled() {
				browserSkill = webtools.BrowserSkillMarkdown()
			}
			if a.webTools.PreviewEnabled() {
				previewGuide = webtools.PreviewGuideText()
			}
			return browserSkill, previewGuide
		},
		func(sessionID string) string {
			if a == nil || a.webTools == nil || !a.webTools.PreviewEnabled() {
				return ""
			}
			return a.webTools.DrainPreviewContextForTurn(sessionID, a.activeTurnID(sessionID))
		},
	)
}

// validateBuiltinViewBindings 对现有目录及即将提交的全部清单（含停用项）做双向核验。
func validateBuiltinViewBindings(manager *pluginui.Manager, pluginRT *pluginruntime.Runtime, specs []pluginruntime.BuiltinContractSpec) error {
	var catalog []pluginui.ExternalSlotEntry
	for _, spec := range specs {
		for _, slot := range spec.Manifest.UISlots {
			catalog = append(catalog, pluginui.ExternalSlotEntry{PluginID: spec.Manifest.ID, Origin: "builtin", Slot: slot})
		}
	}
	for _, e := range pluginRT.CatalogSnapshot() {
		if e.Origin != "builtin" {
			continue
		}
		for _, slot := range e.UISlots {
			catalog = append(catalog, pluginui.ExternalSlotEntry{
				PluginID: e.ID, Origin: e.Origin, DisplayName: e.Name,
				Generation: e.Generation, EnabledOrder: e.EnabledOrder, Slot: slot,
			})
		}
	}
	return manager.ValidateBuiltinViewBindings(catalog)
}

func (a *app) runAsyncUI(bg func() func()) bool {
	if a == nil || a.RT == nil || a.RT.DispatchFn() == nil || bg == nil {
		return false
	}
	rt := a.RT
	rt.Spawn(func() {
		if uiFn := bg(); uiFn != nil {
			rt.PostUI(uiFn)
		}
	})
	return true
}

var pluginSurfaceStaticTexts = map[pluginsurface.TextKey]func() string{
	pluginsurface.TextValidationSummary:       locales.PluginSurfaceValidationSummary,
	pluginsurface.TextValidationRequired:      locales.PluginSurfaceValidationRequired,
	pluginsurface.TextValidationInvalidOption: locales.PluginSurfaceValidationInvalidOption,
	pluginsurface.TextInProgress:              locales.PluginSurfaceInProgress,
	pluginsurface.TextCopyCommand:             locales.PluginSurfaceCopyCommand,
	pluginsurface.TextFilterModelsLabel:       locales.PluginSurfaceFilterModelsLabel,
	pluginsurface.TextFilterModelsPlaceholder: locales.PluginSurfaceFilterModelsPlaceholder,
	pluginsurface.TextClearFilter:             locales.PluginSurfaceClearFilter,
	pluginsurface.TextNoMatchingModels:        locales.PluginSurfaceNoMatchingModels,
	pluginsurface.TextUnsavedChanges:          locales.PluginSurfaceUnsavedChanges,
	pluginsurface.TextRevert:                  locales.PluginSurfaceRevert,
	pluginsurface.TextShowPassword:            locales.PluginSurfaceShowPassword,
	pluginsurface.TextHidePassword:            locales.PluginSurfaceHidePassword,
}

func resolvePluginSurfaceText(key pluginsurface.TextKey, arg string) string {
	switch key {
	case pluginsurface.TextPluginOwnerPrefix:
		return locales.PluginSurfaceOwnerPrefix(arg)
	case pluginsurface.TextCopyCommandTooltip:
		return locales.PluginSurfaceCopyCommandTooltip(arg)
	}
	if fn := pluginSurfaceStaticTexts[key]; fn != nil {
		return fn()
	}
	return pluginsurface.DefaultText(key, arg)
}
