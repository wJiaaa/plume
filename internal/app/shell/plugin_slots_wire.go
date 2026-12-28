// plugin_slots_wire.go 在主壳层集中装配四个 pluginops 宿主实例、五业务域插件槽位契约、Agent 工具过滤与启停持久化。
package shell

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	chatcomposer "plume/internal/app/chat/composer"
	chatmd "plume/internal/app/chat/markdown"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
	deskannotate "plume/internal/app/desktop/annotate"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskwin "plume/internal/app/desktop/windows"
	panelframe "plume/internal/app/panel/frame"
	setdialog "plume/internal/app/settings/dialog"
	setusage "plume/internal/app/settings/dialog/usage"
	setworktree "plume/internal/app/settings/dialog/worktree"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/shell/pluginops/actions"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/pluginops/collab"
	webops "plume/internal/app/shell/pluginops/web"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/turnhost"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/state"
	"plume/internal/app/state/environment"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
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
		App:        s,
		ListRow:    sidebarrail.ListRow(s, &a.sidebar.sessions),
		Runtime:    a.RT,
		DataDir:    a.DataDir,
		Sessions:   a.sessions,
		Turns:      a.turns,
		Transcript: &a.chat.transcript,
		AttachmentStrip: func(key string, paths func() []string, onRemove func(path string)) {
			chatcomposer.BuildPathAttachmentStrip(s, &a.chat.composer, key, paths, onRemove)
		},
		ChooseModelForPane: func(pane *state.ChatPane, modelIndex int) {
			chatmodelmenu.ChooseModelForPane(s, &a.chat.modelmenu, pane, modelIndex)
		},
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
			DeclarePageScope: a.declareRailPanelScope,
		},
		OpenSplitSession: func(sid string) bool { return a.stage != nil && a.stage.OpenSplit(sid) },
		OpenRailPage:     func(pageID string) { a.actions.OpenRailPage(pageID) },
	})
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
		SendToSession:                   a.turns.SendToSession,
		SendToView:                      a.turns.SendMessageToViewWithDelivery,
		ApplyComposerDraft:              a.sessions.ApplyDraftToTarget,
		OpenSession:                     a.sessions.OpenSession,
		HandleCollabSubsessionOpenPanel: a.collab.HandleSubsessionOpenPanelAction,
		HandleSideChatOpenPanel:         a.collab.HandleSideChatOpenPanelAction,
		HandleSubagentPanelToggle:       a.collab.HandleSubagentPanelToggle,
		HandleBrowserOpenPanel: func(pid, target string, payload, res map[string]any) bool {
			return a.web != nil && a.web.HandleBrowserOpenPanelAction(pid, target, payload, res)
		},
		ListBrowserStartPaneLinks: func(sid string) []statewf.StartPaneLinkItem {
			if a.web == nil {
				return nil
			}
			return a.web.StartPaneBrowserLinks(sid)
		},
		HandleWebPublishEvent: func(pid string, instGen uint64, body pluginapi.UIPublishBody, nativeMatched bool) {
			a.web.HandlePublishedBrowserSurface(pid, instGen, body, nativeMatched)
		},
		NativeBuiltins: a.nativeBuiltinSpecs(),
	})
}

// nativeBuiltinSpecs 登记直连本体、不走外部插件协议但接入「设置 › 插件 › 内置」统一展示与热启停的原生模块。
func (a *app) nativeBuiltinSpecs() []actions.NativeBuiltinSpec {
	return []actions.NativeBuiltinSpec{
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
	}
}

func (a *app) wireWebHost() {
	s := &a.App
	a.web = webops.New(webops.Deps{
		App:                 s,
		RT:                  a.RT,
		PanelCtrl:           a.panelCtrl,
		DataDir:             a.DataDir,
		PluginRuntime:       a.pluginRT.Load,
		MainWindow:          a.mainWin.Load,
		HasAnyWindowFocused: a.hasAnyWindowFocused,
		OpenExternalURL:     a.actions.DefaultOpenExternalURL,
		OpenURL:             a.actions.OpenURL,
		OpenSettings:        a.OpenSettings,
		OpenPluginSlot:      a.actions.OpenPluginSlot,
		OpenBrowserTab: func(scope statewf.PanelOwnerKey, background bool) (statewf.PanelTabRef, bool) {
			kind := state.PanelTabKind(a.web.PanelSurfaceID("plume.browser", "browser-panel"))
			return a.panelCtrl.Open(panelframe.OpenRequest{
				Kind:       kind,
				Scope:      scope,
				Title:      locales.In("").BrowserPanelTitle(),
				Icon:       icons.Globe,
				Multiple:   true,
				OpenPanel:  !background,
				Background: background,
			})
		},
		FocusBrowserTab: func(tabID int) bool {
			return a.panelCtrl.RevealOrFocusTab(tabID)
		},
		PopoutPanelTab: func(tabID int) {
			deskwin.PopoutPanelTab(s, &a.desktop.windows, tabID)
		},
		OpenBackgroundTab: func(kind state.PanelTabKind, title string, icon *ui.SVG, scope statewf.PanelOwnerKey) {
			a.panelCtrl.Open(panelframe.OpenRequest{Kind: kind, Title: title, Icon: icon, Background: true, Scope: scope})
		},
		SendSessionMessage: func(v *state.SessionView, text string, deliver commands.Delivery) bool {
			return a.turns.SendMessageToViewWithDelivery(v, false, text, nil, nil, deliver, false)
		},
		StopSession:        a.turns.StopSession,
		ApplyComposerDraft: a.sessions.ApplyComposerDraft,
		OpenSession:        a.sessions.OpenSession,
		ResolveApproval: func(reqID string, approved, always bool) {
			verdict := agent.VerdictDeny
			if approved {
				verdict = agent.VerdictAllowOnce
				if always {
					verdict = agent.VerdictAllowAlways
				}
			}
			chattools.ResolveApprovalWithHost(s, &a.chat.tools, reqID, agent.ApprovalDecision{
				Verdict: verdict,
				Source:  agent.SourceHuman,
			})
		},
	})
	a.panels.frame.OpenBrowserOmnibox = a.web.OpenBrowserOmnibox
	a.panels.frame.FocusBrowserTab = a.web.FocusBrowserTabByID
	a.panels.frame.OpenPreviewArtifact = a.web.OpenPreviewArtifact
}

func (a *app) openCollabPanelTab(req collab.PanelOpenRequest) (statewf.PanelTabRef, bool) {
	ref, ok := a.panelCtrl.Open(panelframe.OpenRequest{
		Kind: req.Kind, Scope: req.Scope, Key: req.Key, Multiple: req.Multiple, OpenPanel: req.OpenPanel, Title: req.Title,
	})
	// 插件面板标签显示插件设的动态标题，没有时用槽位标题，所以打开后把标题记到这个标签上；键与 Manager.PanelMeta 的多实例标签键一致。
	if ok && req.PluginID != "" && req.Title != "" && a.pluginUIMgr != nil {
		a.pluginUIMgr.SetSlotTitle(req.PluginID, fmt.Sprintf("%s:%d", ref.Kind, ref.ID), req.Title)
	}
	return ref, ok
}

func (a *app) handlePluginStateChanged(pluginID string, enabled bool) {
	if a == nil || a.RT == nil {
		return
	}
	a.RT.PostUI(func() {
		if pluginID == "plume.side-chat" {
			modelID, _ := a.collab.SideChatDefaultModel()
			a.Settings.SetSideChatSettings(modelID, enabled)
		}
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
		ComposerAboveSignature: func() string { return a.extUI.ComposerAboveSignature() },
		BuildComposerAbove:     func(m locales.Messages, req stateplugins.ComposerAboveReq) { a.extUI.BuildComposerAbove(m, req) },
		BuildComposerItems:     func(sessionID string) bool { return a.extUI.BuildComposerItems(sessionID) },
		HasComposerHint:        func(sessionID string) bool { return a.extUI.HasComposerHint(sessionID) },
		BuildComposerHint:      func(sessionID string) bool { return a.extUI.BuildComposerHint(sessionID) },
		HasMentionProviders:    cmds.HasMentionProviders,
		MentionRevision:        cmds.MentionRevision,
		MentionItems:           cmds.MentionItems,
		HasCommandProviders:    cmds.HasCommandProviders,
		SlashCommands:          cmds.SlashCommands,
		ExecuteSlashCommand:    cmds.ExecuteSlashCommand,
		DollarCommands:         cmds.DollarCommands,
		ExecuteDollarCommand:   cmds.ExecuteDollarCommand,
		QueueActions: func(req stateplugins.QueueActionReq) []stateplugins.QueueActionItem {
			return a.extUI.QueueActions(req)
		},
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
	}
}

func (a *app) desktopOverlaysPluginSlots() deskoverlays.PluginSlotsHost {
	return deskoverlays.PluginSlotsHost{
		PluginSnapshotVersion: func() uint64 { return a.extUI.SlotSnapshotVersion() },
		PluginPanelSpecs:      func(m locales.Messages) []stateplugins.PluginPanelSpec { return a.extUI.PanelSpecs(m) },
		EnvironmentSections: func(req stateplugins.EnvironmentSectionReq, m locales.Messages) []environment.SectionSnapshot {
			return a.extUI.EnvironmentSections(req, m)
		},
		CmdKEntries: a.actions.MergedCmdKEntries,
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
		ExecutePluginSlashCommand: a.actions.Commands().ExecuteSlashCommand,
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
			if kind == prefs.CanonicalPanelKindSubagents {
				turnhost.CleanupSubagentPanelTab(&a.App, a.panelCtrl, a.panels.subagentTabs, tabID)
			}
			if a.web != nil {
				a.web.CleanupPanelTab(tabID, kind)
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
		Catalog:    a.actions.PluginCatalog,
		SetEnabled: a.actions.SetPluginEnabled,
		IsEnabled:  a.actions.IsPluginEnabled,
		HasSettings: func(pluginID string) bool {
			return a.actions.HasNativeBuiltinSettings(pluginID) || (a.extUI != nil && a.extUI.HasPluginSettings(pluginID))
		},
		IsHTMLSettings:         func(pluginID string) bool { return a.extUI != nil && a.extUI.HasHTMLSettingsSlot(pluginID) },
		HasChildOverlay:        func(pluginID string) bool { return a.extUI.HasSettingsChildOverlay(pluginID) },
		HasModalOverlay:        func(pluginID string) bool { return a.extUI.HasSettingsModalOpen(pluginID) },
		BuildSettings:          func(pluginID string) { a.extUI.BuildPluginSettingsBody(pluginID) },
		BuildGeneralSettings:   func() { a.extUI.BuildGeneralSettingsRows() },
		RefreshGeneralSettings: func() { a.extUI.RefreshGeneralSettings() },
		SettingsNavEntries:     func(m locales.Messages) []stateplugins.SettingsNavEntry { return a.extUI.SettingsNavEntries(m) },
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
