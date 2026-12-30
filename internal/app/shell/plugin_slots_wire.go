// plugin_slots_wire.go 在主壳层集中装配三个 pluginops 宿主实例、五业务域插件槽位契约、Agent 工具过滤与启停持久化。
package shell

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	chatcomposer "plume/internal/app/chat/composer"
	"plume/internal/app/chat/composer/spawnbar"
	chatmd "plume/internal/app/chat/markdown"
	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
	deskannotate "plume/internal/app/desktop/annotate"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskwin "plume/internal/app/desktop/windows"
	panelbrowser "plume/internal/app/panel/browser"
	panelframe "plume/internal/app/panel/frame"
	panelsidechat "plume/internal/app/panel/sidechat"
	panelsubagents "plume/internal/app/panel/subagents"
	panelwebpreview "plume/internal/app/panel/webpreview"
	setdialog "plume/internal/app/settings/dialog"
	browserset "plume/internal/app/settings/dialog/browser"
	setsessioncards "plume/internal/app/settings/dialog/sessioncards"
	setusage "plume/internal/app/settings/dialog/usage"
	setworktree "plume/internal/app/settings/dialog/worktree"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/shell/pluginops/actions"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/pluginops/collab"
	"plume/internal/app/shell/pluginui"
	collabsidechat "plume/internal/app/shell/turnctl/collab/sidechat"
	collabspawnsession "plume/internal/app/shell/turnctl/collab/spawnsession"
	"plume/internal/app/shell/turnhost"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/state"
	"plume/internal/app/state/environment"
	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/webpage"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *app) wirePluginOpsHosts() {
	s := &a.App
	a.steward = capabilities.NewSteward(capabilities.StewardDeps{
		App:                          s,
		TurnHost:                     &a.turnHost,
		DataDir:                      a.DataDir,
		StopSession:                  a.turns.StopSession,
		DeliverBackgroundBatchToView: a.turns.DeliverBackgroundBatchToView,
		ResolveApproval:              bind2H(s, &a.chat.tools, chattools.ResolveApprovalWithHost),
		ScopeForSession:              bind1R(s, sidebarproj.ScopeForSession),
	})
	a.collab = collab.New(collab.Deps{
		App:           s,
		Runtime:       a.RT,
		DataDir:       a.DataDir,
		Sessions:      a.sessions,
		Turns:         a.turns,
		SubagentTabs:  a.panels.subagentTabs,
		WorktreeCoord: a.worktreeCoord,
		PluginRuntime: a.pluginRT.Load,
		StartTurn:     a.turns.StartTurnAs,
		Panels: collab.PanelBridge{
			CurrentScope: func() statewf.PanelOwnerKey { return a.panelCtrl.CurrentScope() },
			LayoutSnapshot: func(sid string) collab.PanelLayoutSnapshot {
				snap := a.panelCtrl.LayoutSnapshot(sid)
				return collab.PanelLayoutSnapshot{Open: snap.Open, ActiveTabID: snap.ActiveTabID, Tabs: snap.Tabs}
			},
			MainTabIDsByKind:        func(k state.PanelTabKind) []int { return a.panelCtrl.MainTabIDsByKind(k) },
			RebindTabKey:            func(tabID int, key string) bool { return a.panelCtrl.RebindTabKey(tabID, key) },
			OpenTab:                 a.openCollabPanelTab,
			TogglePanelKindShortcut: func(kind state.PanelTabKind) { panelframe.TogglePanelKindShortcut(&a.panels.frame, kind) },
			ForceCloseMainTab:       func(id int) { panelframe.ForceClosePanelTab(&a.panels.frame, id) },
			PopoutTabRefs:           func() []statewf.PanelTabRef { return deskwin.PopoutTabRefs(&a.desktop.windows) },
			CloseTab:                func(tabID int, force bool) { a.panelCtrl.Close(tabID, force) },
			OpenSubagentTab: func(sid, tid string) (statewf.PanelTabRef, string, bool) {
				return turnhost.OpenSubagentTask(s, a.panelCtrl, a.panels.subagentTabs, sid, tid)
			},
			ToggleSubagentTab: func(openTask func(string, string)) {
				toggleKind := func(kind state.PanelTabKind) { panelframe.TogglePanelKindShortcut(&a.panels.frame, kind) }
				turnhost.ToggleSubagentPanel(s, a.panelCtrl, a.panels.subagentTabs, toggleKind, openTask)
			},
			AttachSubagentAutoReveal: func(isEnabled func() bool, openTask func(string, string)) func() {
				return turnhost.AttachSubagentAutoRevealListener(s, a.RT, a.panelCtrl, a.panels.subagentTabs, isEnabled, openTask)
			},
		},
		OpenSplitSession: func(sid string) bool {
			if a.stage != nil && a.stage.OpenSplit(sid) {
				a.recordSessionCardViewed(sid)
				return true
			}
			return false
		},
		IsModuleEnabled: func(moduleID string) bool {
			if a.actions != nil {
				return a.actions.IsPluginEnabled(moduleID)
			}
			return a.isNativeCollabModuleEnabled(moduleID)
		},
		OnOfferDismiss: func(owner, _, offerID string) {
			if (owner == "" || strings.EqualFold(owner, collabspawnsession.ModuleID)) && a.collabSpawn != nil {
				_, _ = a.collabSpawn.ResolveOffer(offerID, collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDismiss})
			}
		},
		OnSessionTruncated: func(ctx context.Context, sid, parentID, childID string, isSideChat bool, removedToolCallIDs []string) {
			if a.collabSideChat != nil {
				a.collabSideChat.OnSessionTruncated(ctx, sid, parentID, childID, isSideChat, removedToolCallIDs)
			}
		},
		OnSelectSubagentTask: func(ref statewf.PanelTabRef, sid, taskID string) {
			if ref.Owner.SessionID == "" && strings.TrimSpace(sid) != "" {
				ref.Owner.SessionID = strings.TrimSpace(sid)
			}
			panelsubagents.OpenTask(&a.panels.subagents, ref, taskID, "")
		},
		OnStopSubagentTask: func(parentID, taskID string) {
			if a.collabSubagents != nil {
				a.RT.Spawn(func() {
					_, _ = a.collabSubagents.StopTask(a.lifecycleCtx(), parentID, taskID, "user_cancelled")
				})
			}
		},
		OnBindSideChatTab: func(tabID int, childSessionID string) {
			panelsidechat.BindChildSession(&a.panels.sidechat, tabID, childSessionID, "")
			a.syncVisibleSideChatTab(tabID, childSessionID)
		},
	})
	a.wireNativeCollabModules()
	a.actions = actions.New(actions.Deps{
		App:                    s,
		RT:                     a.RT,
		DataDir:                a.DataDir,
		PluginRT:               a.pluginRT.Load,
		PluginUIMgr:            func() *pluginui.Manager { return a.pluginUIMgr },
		ExtUI:                  func() *pluginui.ExternalUIAdapter { return a.extUI },
		MainWindow:             a.mainWin.Load,
		LaunchPanelKind:        func(kind state.PanelTabKind) { panelframe.LaunchPanelKind(&a.panels.frame, kind) },
		ClosePanelTab:          func(id int) { panelframe.ClosePanelTab(&a.panels.frame, id) },
		ForceClosePanelTab:     func(id int) { panelframe.ForceClosePanelTab(&a.panels.frame, id) },
		TabByID:                func(tabID int) (statewf.PanelTabRef, bool) { return a.panelCtrl.TabByID(tabID) },
		MainTabIDsByKind:       func(k state.PanelTabKind) []int { return a.panelCtrl.MainTabIDsByKind(k) },
		ResolveFilePreviewPath: func(sid, raw string) (string, error) { return capabilities.ResolveFilePreviewPath(s, sid, raw) },
		OpenFilePreview:        a.openChatFilePreviewAtLine,
		OpenPluginSettings:     bind1H(s, &a.settings.dialog, setdialog.OpenPluginSettings),
		NewExternalEngineProbeAction: func(name string, probe func(context.Context, string) (int, error)) func(func(error)) {
			return setproviders.NewExternalEngineProbeAction(s, &a.settings.providers, name, probe)
		},
		OpenAnnotate: func(absPath, sid string, onSaved func([]byte)) {
			deskannotate.OpenWithCallback(&a.desktop.annotate, absPath, sid, onSaved)
		},
		AllowExportDir: func(pid, dir string) error {
			if a.screenHost == nil {
				return errors.New("screen host unavailable")
			}
			return a.screenHost.AllowExportDir(pid, dir)
		},
		SendToSession:             a.turns.SendToSession,
		SendToView:                a.turns.SendMessageToViewWithDelivery,
		ApplyComposerDraft:        a.sessions.ApplyDraftToTarget,
		OpenSession:               a.sessions.OpenSession,
		NativeOpenLink:            a.nativeOpenLink,
		ListBrowserStartPaneLinks: a.startPaneBrowserLinks,
		NativeBuiltins:            a.nativeBuiltinSpecs(),
	})
}

// nativeBuiltinSpecs 登记直连本体、不走外部插件协议但接入「设置 › 插件 › 内置」统一展示与热启停的原生模块。
func (a *app) nativeBuiltinSpecs() []actions.NativeBuiltinSpec {
	return append([]actions.NativeBuiltinSpec{
		{
			ID:          panelbrowser.PluginID,
			Name:        func(m locales.Messages) string { return m.BrowserPluginName() },
			Description: func(m locales.Messages) string { return m.BrowserPluginDesc() },
			Version:     browserset.DefaultVersion,
			Category:    stateplugins.CategoryWorkspace,
			Icon:        icons.Globe,
			CanDisable:  true,
			HasSettings: true,
			IsEnabled: func() bool {
				return ui.Untrack(func() bool { return a.Prefs.PluginEnabled(panelbrowser.PluginID, true) })
			},
			SetEnabled: func(enabled bool) error {
				a.Prefs.SetPluginEnabled(panelbrowser.PluginID, enabled)
				a.SavePreferences()
				if a.webPanelCtrl != nil {
					a.webPanelCtrl.SetBrowserEnabled(enabled)
				}
				if a.webTools != nil {
					a.webTools.SetBrowserEnabled(enabled)
				}
				a.syncBrowserSearchRunner()
				if a.panelCtrl != nil {
					a.panelCtrl.ReconcileCatalog()
				}
				a.PluginsSignals().BumpCatalog()
				a.PanelSignals().BumpFrame()
				return nil
			},
		},
		{
			ID:          panelwebpreview.PluginID,
			Name:        func(m locales.Messages) string { return m.PreviewWebPluginName() },
			Description: func(m locales.Messages) string { return m.PreviewWebPluginDesc() },
			Version:     "1.0.0",
			Category:    stateplugins.CategoryWorkspace,
			Icon:        icons.LayoutGrid,
			CanDisable:  true,
			HasSettings: false,
			IsEnabled: func() bool {
				return ui.Untrack(func() bool { return a.Prefs.PluginEnabled(panelwebpreview.PluginID, true) })
			},
			SetEnabled: func(enabled bool) error {
				a.Prefs.SetPluginEnabled(panelwebpreview.PluginID, enabled)
				a.SavePreferences()
				if a.webPanelCtrl != nil {
					a.webPanelCtrl.SetPreviewEnabled(enabled)
				}
				if a.webTools != nil {
					a.webTools.SetPreviewEnabled(enabled)
				}
				if a.panelCtrl != nil {
					a.panelCtrl.ReconcileCatalog()
				}
				a.PluginsSignals().BumpCatalog()
				a.PanelSignals().BumpFrame()
				return nil
			},
		},
		{
			ID:          setworktree.PluginID,
			Name:        func(m locales.Messages) string { return m.WtPluginName() },
			Description: func(m locales.Messages) string { return m.WtPluginDesc() },
			Version:     setworktree.DefaultVersion,
			Category:    stateplugins.CategoryWorkspace,
			Icon:        icons.GitFork,
			CanDisable:  true,
			HasSettings: true,
			IsEnabled: func() bool {
				return ui.Untrack(func() bool { return a.Prefs.PluginEnabled(setworktree.PluginID, true) })
			},
			SetEnabled: func(enabled bool) error {
				a.Prefs.SetPluginEnabled(setworktree.PluginID, enabled)
				a.SavePreferences()
				a.PluginsSignals().BumpCatalog()
				a.Workspace.BumpWorkspace()
				return nil
			},
		},
		{
			ID:          setusage.PluginID,
			Name:        func(m locales.Messages) string { return m.UsagePluginName() },
			Description: func(m locales.Messages) string { return m.UsagePluginDesc() },
			Version:     setusage.DefaultVersion,
			Category:    stateplugins.CategoryWorkspace,
			Icon:        icons.BarChart3,
			CanDisable:  true,
			HasSettings: true,
			IsEnabled: func() bool {
				return ui.Untrack(func() bool { return a.Prefs.PluginEnabled(setusage.PluginID, true) })
			},
			SetEnabled: func(enabled bool) error {
				a.Prefs.SetPluginEnabled(setusage.PluginID, enabled)
				a.SavePreferences()
				a.PluginsSignals().BumpCatalog()
				return nil
			},
		},
		{
			ID:          setsessioncards.PluginID,
			Name:        func(m locales.Messages) string { return m.SessionCardsPluginName() },
			Description: func(m locales.Messages) string { return m.SessionCardsPluginDesc() },
			Version:     "1.0.0",
			Category:    stateplugins.CategoryAppearance,
			Icon:        icons.Sparkles,
			CanDisable:  true,
			HasSettings: true,
			IsEnabled: func() bool {
				return ui.Untrack(func() bool { return a.Prefs.PluginEnabled(setsessioncards.PluginID, true) })
			},
			SetEnabled: func(enabled bool) error {
				a.Prefs.SetPluginEnabled(setsessioncards.PluginID, enabled)
				a.SavePreferences()
				if !enabled {
					a.disableSessionCards()
				} else {
					a.enableSessionCards()
				}
				a.PluginsSignals().BumpCatalog()
				a.SidebarSignals().BumpSessions()
				return nil
			},
		},
	}, a.nativeCollabBuiltinSpecs()...)
}

func (a *app) openCollabPanelTab(req collab.PanelOpenRequest) (statewf.PanelTabRef, bool) {
	return a.panelCtrl.Open(panelframe.OpenRequest{
		Kind: req.Kind, Scope: req.Scope, Key: req.Key, Multiple: req.Multiple, OpenPanel: req.OpenPanel,
	})
}

// syncPluginCollabGate 让协作停用位跟随插件运行时的真实启停状态，是外部插件置位与解除停用位的唯一入口。
// 因为启用、停用回调与后台清理会在不同协程交错执行，所以写入后复核状态版本，期间发生过跃迁就按最新状态重来。
func (a *app) syncPluginCollabGate(rt *pluginruntime.Runtime, pluginID string) {
	for {
		epoch := rt.PluginStateEpoch(pluginID)
		if rt.IsPluginEnabled(pluginID) {
			a.collab.EnableModule(pluginID)
		} else {
			a.collab.MarkModuleDisabled(pluginID)
		}
		if rt.PluginStateEpoch(pluginID) == epoch {
			return
		}
	}
}

func (a *app) handlePluginStateChanged(pluginID string, enabled bool) {
	if a == nil || a.RT == nil {
		return
	}
	a.RT.PostUI(func() {
		a.PluginsSignals().BumpCatalog()
		a.PanelSignals().BumpFrame()
		sb := a.SidebarSignals()
		sb.BumpSessions()
		sb.BumpShortcuts()
		if !a.pluginPersistReady.Load() {
			return
		}
		a.Prefs.SetPluginEnabled(pluginID, enabled)
		a.SavePreferences()
		if enabled {
			a.bootstrapPluginGlobalShortcutIfNeeded(pluginID)
		}
	})
}

func (a *app) chatComposerPluginSlots() chatcomposer.PluginSlotsHost {
	cmds := a.actions.Commands()
	return chatcomposer.PluginSlotsHost{
		ComposerAboveSignature: func() string {
			base := a.extUI.ComposerAboveSignature()
			if a.collabSpawn != nil && a.isNativeCollabModuleEnabled(collabspawnsession.ModuleID) {
				return "spawn:1|" + base
			}
			return base
		},
		BuildComposerAbove: func(m locales.Messages, req stateplugins.ComposerAboveReq) {
			if a.collabSpawn != nil && a.isNativeCollabModuleEnabled(collabspawnsession.ModuleID) {
				spawnbar.Build(spawnbar.Spec{ComposerAboveReq: req}, a.buildSpawnBarHost())
			}
			a.extUI.BuildComposerAbove(m, req)
		},
		BuildComposerItems:  func(sessionID string) bool { return a.extUI.BuildComposerItems(sessionID) },
		HasComposerHint:     func(sessionID string) bool { return a.extUI.HasComposerHint(sessionID) },
		BuildComposerHint:   func(sessionID string) bool { return a.extUI.BuildComposerHint(sessionID) },
		HasMentionProviders: cmds.HasMentionProviders,
		MentionRevision:     cmds.MentionRevision,
		MentionItems:        cmds.MentionItems,
		MentionAggregator:   a.mentionAgg,
		HasCommandProviders: func() bool {
			return (a.webTools != nil && a.webTools.BrowserEnabled()) ||
				a.isNativeCollabModuleEnabled(collabsidechat.ModuleID) ||
				a.isNativeCollabModuleEnabled(subagent.ModuleID) ||
				cmds.HasCommandProviders()
		},
		SlashCommands: func(sessionID string, m locales.Messages) []commands.Entry {
			return a.mergedSlashCommands(sessionID, m)
		},
		ExecuteSlashCommand:  a.executeMergedSlashCommand,
		DollarCommands:       cmds.DollarCommands,
		ExecuteDollarCommand: cmds.ExecuteDollarCommand,
		QueueActions:         a.nativeCollabQueueActions,
	}
}

func (a *app) chatTranscriptPluginSlots() chattranscript.PluginSlotsHost {
	return chattranscript.PluginSlotsHost{
		HasTurnFooter:        func(sessionID string) bool { return a.extUI.HasTurnFooter(sessionID) },
		BuildTurnFooter:      func(sessionID string) bool { return a.extUI.BuildTurnFooter(sessionID) },
		BuildReplyActions:    func(sessionID string) bool { return a.extUI.BuildReplyActions(sessionID) },
		HasConversationCards: func(sessionID string) bool { return a.extUI.HasConversationCards(sessionID) },
		BuildConversationCards: func(req stateplugins.ConversationCardReq) bool {
			return a.extUI.BuildConversationCards(req)
		},
		SelectionActions: func(req stateplugins.SelectionActionReq) []stateplugins.SelectionActionItem {
			return a.extUI.SelectionActions(req)
		},
		PageCopy: a.pageCopy,
	}
}

// pageCopy 供复制回答与导出会话取出已展示网页的标题、文字和截图；不是网页或没有展示过时返回假。
func (a *app) pageCopy(_ string, details json.RawMessage) (string, []byte, bool) {
	page, ok := webpage.PublishedPage(details)
	if !ok {
		return "", nil, false
	}
	parts := []string{"**" + cmp.Or(page.Title, locales.PreviewWebPanelTitle()) + "**"}
	if a.webPanelCtrl != nil {
		if snap, found := a.webPanelCtrl.PreviewGet(page.SnapshotID); found && snap.Text != "" {
			parts = append(parts, snap.Text)
		}
	}
	var png []byte
	// 截图取不到时仍保留文字，不让整次复制或导出失败。
	if path, _, err := llm.ResolveMediaBlobPath(llm.MediaRoot(a.DataDir), page.ScreenshotRef); err == nil {
		png, _ = os.ReadFile(path)
	}
	return strings.Join(parts, "\n\n"), png, true
}

func (a *app) desktopOverlaysPluginSlots() deskoverlays.PluginSlotsHost {
	return deskoverlays.PluginSlotsHost{
		PluginSnapshotVersion: func() uint64 { return a.extUI.SlotSnapshotVersion() },
		PluginPanelSpecs:      func(m locales.Messages) []stateplugins.PluginPanelSpec { return a.extUI.PanelSpecs(m) },
		EnvironmentSections: func(req stateplugins.EnvironmentSectionReq, m locales.Messages) []environment.SectionSnapshot {
			return a.extUI.EnvironmentSections(req, m)
		},
		CmdKEntries: func(sessionID string) []stateplugins.PluginCmdKEntry {
			native := a.nativeCollabCmdKEntries(sessionID)
			ext := a.actions.MergedCmdKEntries(sessionID)
			if len(native) == 0 {
				return ext
			}
			return append(native, ext...)
		},
		UninstalledMarketCmdKEntries: func(m locales.Messages) []stateplugins.PluginCmdKEntry {
			return turnhost.UninstalledMarketCmdKEntries(&a.App, &a.turnHost, m)
		},
		OnCmdKOpened:       func() { turnhost.EnsureMarketCatalogForCmdK(&a.App) },
		RailPages:          func(m locales.Messages) []stateplugins.RailPageSpec { return a.extUI.RailPages(m) },
		SettingsNavEntries: func(m locales.Messages) []stateplugins.SettingsNavEntry { return a.extUI.SettingsNavEntries(m) },
		NotificationItems:  a.actions.NotificationItems,
	}
}

func (a *app) desktopWindowsPluginSlots() deskwin.PluginSlotsHost {
	return deskwin.PluginSlotsHost{
		PluginPanelSpecs:           func(m locales.Messages) []stateplugins.PluginPanelSpec { return a.extUI.PanelSpecs(m) },
		HasPluginPanelKind:         func(kind string) bool { return a.extUI.HasPanelKind(kind) },
		HandlePluginGlobalShortcut: a.collab.HandlePanelShortcuts,
		BuildPluginPanelOverlays: func() {
			winID := ""
			if w := a.CurrentWindow(); w != nil {
				winID = w.WindowID
			}
			a.extUI.BuildPanelTabOverlayForWindow(winID)
		},
		BuildSessionToolbar:       func(sessionID string) bool { return a.extUI.BuildSessionToolbar(sessionID) },
		ExecutePluginSlashCommand: a.executeMergedSlashCommand,
	}
}

func (a *app) sidebarRailPluginSlots() sidebarrail.PluginSlotsHost {
	return sidebarrail.PluginSlotsHost{
		RailPages:            func(m locales.Messages) []stateplugins.RailPageSpec { return a.extUI.RailPages(m) },
		HasRailPageSidebar:   func(pageID string) bool { return a.extUI.HasRailPageSidebar(pageID) },
		BuildRailPageSidebar: func(req stateplugins.PageSidebarReq) { a.extUI.BuildRailPageSidebar(req) },
		KeptRailPageSidebars: func() []string { return a.extUI.KeptTSXRailPageSidebars() },
		SidebarBadges: func(req stateplugins.SidebarSessionReq, m locales.Messages) []stateplugins.SidebarBadge {
			return a.extUI.SessionBadges(req, m)
		},
		InterceptSidebarClick:    func(sessionID string, mods ui.Modifiers) bool { return a.extUI.InterceptSessionClick(sessionID, mods) },
		RailMeters:               func() []stateplugins.RailMeterItem { return a.extUI.RailMeters() },
		BuildFooterPluginButtons: func(keyPrefix string) { a.extUI.BuildFooterPluginButtons(keyPrefix) },
	}
}

func (a *app) panelFramePluginSlots() panelframe.PluginSlotsHost {
	return panelframe.PluginSlotsHost{
		PluginPanelSpecs:     func(m locales.Messages) []stateplugins.PluginPanelSpec { return a.extUI.PanelSpecs(m) },
		HasPluginPanelKind:   func(kind string) bool { return a.extUI.HasPanelKind(kind) },
		BuildPluginPanelBody: func(req stateplugins.PanelBodyReq) { a.extUI.BuildPanelBody(req) },
		PanelTabMeta:         a.panelTabMeta,
		InterceptClosePanelTab: func(tabID int, kind string, confirmClose func()) bool {
			winID := ""
			if ref, ok := a.panelCtrl.TabByID(tabID); ok {
				winID = ref.Owner.WindowID
			}
			return a.extUI.InterceptClosePanelTabInWindow(tabID, kind, winID, confirmClose)
		},
		BuildPluginPanelOverlays: func() { a.extUI.BuildPanelTabOverlayForWindow(state.MainWindowID) },
		PanelConsumesEscape:      func(tabID int, kind string) bool { return a.extUI.PanelConsumesEscape(tabID, kind) },
		CleanupPanelTab: func(tabID int, kind string) {
			if a.webPanelCtrl != nil && kind == string(state.PanelBrowser) {
				a.webPanelCtrl.CleanupPanelTab(tabID, state.PanelBrowser)
				return
			}
			if kind == string(state.PanelSubagents) {
				turnhost.CleanupSubagentPanelTab(&a.App, a.panelCtrl, a.panels.subagentTabs, tabID)
				return
			}
			if a.extUI != nil {
				a.extUI.CleanupPanelTab(tabID, kind)
			}
		},
		CleanupDocumentViewer: func(viewerID string) { a.extUI.CleanupDocumentViewer(viewerID) },
		OpenTerminal: func(req stateplugins.TerminalOpenReq, onFallback func(), onError func(error)) bool {
			return a.extUI.OpenTerminal(req, onFallback, onError)
		},
		HasRailPage: func(pageID string) bool { return a.extUI.HasRailPage(pageID) },
	}
}

func (a *app) settingsDialogPluginSlots() *setdialog.PluginSlotsHost {
	return &setdialog.PluginSlotsHost{
		Catalog:        a.actions.PluginCatalog,
		SetEnabled:     a.actions.SetPluginEnabled,
		SetToolsPinned: a.actions.SetPluginToolsPinned,
		IsEnabled:      a.actions.IsPluginEnabled,
		HasSettings: func(pluginID string) bool {
			return a.actions.HasNativeBuiltinSettings(pluginID) || (a.extUI != nil && a.extUI.HasPluginSettings(pluginID))
		},
		IsHTMLSettings:     func(pluginID string) bool { return a.extUI != nil && a.extUI.HasHTMLSettingsSlot(pluginID) },
		HasChildOverlay:    func(pluginID string) bool { return a.extUI.HasSettingsChildOverlay(pluginID) },
		HasModalOverlay:    func(pluginID string) bool { return a.extUI.HasSettingsModalOpen(pluginID) },
		BuildSettings:      func(pluginID string) { a.extUI.BuildPluginSettingsBody(pluginID) },
		SettingsNavEntries: func(m locales.Messages) []stateplugins.SettingsNavEntry { return a.extUI.SettingsNavEntries(m) },
	}
}

func (a *app) tsxEditorTheme(p theme.Palette) *editor.Theme {
	return chatmd.PlumeEditorTheme(&a.App, p, p.CodeBg)
}

func (a *app) closeCompactSidebarDrawer() {
	if a == nil || !a.SidebarOpen {
		return
	}
	var winW float32
	if c := theme.TryCurrentUI(); c != nil {
		winW = c.Size().Peek().Width
	}
	if winW <= 0 {
		if w := a.mainWin.Load(); w != nil {
			cw, _ := w.ContentSize()
			winW = float32(cw)
		}
	}
	// 仅在窄窗浮层抽屉态（< CompactWindowWidth）才收起左侧栏，宽屏常驻侧栏点选条目绝不收起。
	if winW <= 0 || winW >= kit.CompactWindowWidth {
		return
	}
	a.SetSidebarOpen(false)
}

func trimTerminalTailLines(text string, maxLines int) string {
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}
