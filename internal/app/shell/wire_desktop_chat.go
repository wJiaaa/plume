// wire_desktop_chat.go 在壳层装配 chat 垂直业务域的局部 Host 结构体，分担主装配文件规模。
package shell

import (
	"context"
	"errors"
	"slices"

	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatfilelink "plume/internal/app/chat/filelink"
	chatmd "plume/internal/app/chat/markdown"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
	deskbridge "plume/internal/app/desktop/bridge"
	deskmedia "plume/internal/app/desktop/media"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskwin "plume/internal/app/desktop/windows"
	panelframe "plume/internal/app/panel/frame"
	panelplan "plume/internal/app/panel/plan"
	panelpreview "plume/internal/app/panel/preview"
	panelterminal "plume/internal/app/panel/terminal"
	setdialog "plume/internal/app/settings/dialog"
	setproviders "plume/internal/app/settings/providers"
	shellbuiltin "plume/internal/app/shell/builtin"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/plugin/runtime/extproviders"
	"plume/internal/ui/tokens/theme"
)

func (a *app) wireChatHosts() {
	s := &a.App
	notifyPopout := bind0(s, deskwin.NotifyPopoutWindows)
	openFilePreview := func(path string) { panelpreview.OpenFilePreview(s, &a.panels.preview, path) }
	openFilePreviewAtLine := func(filePath string, line int) {
		panelpreview.OpenFilePreviewAtLine(s, &a.panels.preview, filePath, line)
	}
	mediaThumb := bind2R2(s, deskmedia.MediaThumbBitmapState)
	hasModalBackdrop := func() bool { return deskbridge.HasModalBackdropOpen(s, &a.desktop.bridge) }
	continueCurrent := func() { sessionops.ContinueSession(s, &a.chat.modelmenu, s.CurrentID, a.turns.StartTurn) }
	continueSession := func(sid string) { sessionops.ContinueSession(s, &a.chat.modelmenu, sid, a.turns.StartTurn) }
	reqEditResend := func(app *state.App, sid string, msg *state.ChatMessage, edited string, fb sessionops.TruncateAndRunFn) {
		turnhost.RequestEditResendWithFilesFor(app, &a.turnHost, sid, msg, edited, fb)
	}
	simpleRevertFor := func(sid string, msg *state.ChatMessage, isLastUser bool) {
		sessionops.RequestRevertMessageSimpleFor(s, sid, msg, isLastUser, func() { sessionops.ConfirmRevertMessage(s) })
	}
	reqRevertFor := func(sid string, msg *state.ChatMessage, isLastUser bool) {
		turnhost.RequestRevertWithFilesFor(s, sid, msg, isLastUser, simpleRevertFor)
	}

	a.chat.filelink = chatfilelink.Host{
		NotifyPopoutWindows:   notifyPopout,
		OpenFilePreviewAtLine: openFilePreviewAtLine,
		OpenURL:               a.openURL,
		PreviewRelPath:        bind1R(s, panelpreview.PreviewRelPath),
	}
	a.chat.modelmenu = chatmodelmenu.Host{
		NotifyPopoutWindows: notifyPopout,
		ProjectModelOverrideFor: func(cwd string) chatmodelmenu.ProjectModelOverride {
			cfg := sidebarproj.EffectiveProjectConfigFor(s, cwd)
			return chatmodelmenu.ProjectModelOverride{
				DefaultModel:      cfg.Effective.DefaultModel,
				Thinking:          cfg.Effective.Thinking,
				FavoriteModels:    cfg.Effective.FavoriteModels,
				HasFavoriteModels: cfg.Effective.HasFavoriteModels,
			}
		},
		ReloadSessions:        a.sessions.ReloadSessions,
		ReplaceSessionSummary: bind1(s, sidebarsess.ReplaceSessionSummary),
		StartTurn:             a.turns.StartTurn,
	}
	a.chat.markdown = chatmd.Host{
		FileLink:                  &a.chat.filelink,
		DismissChoiceCard:         func(sid, cardKey string) { turnhost.DismissChoiceCard(s, sid, cardKey) },
		OpenFilePreviewAtLine:     openFilePreviewAtLine,
		OnPluginCodeBlockRendered: a.recordVisiblePluginCodeBlock,
		OpenMarkdownImageLightbox: func(sid, paneID, cwd string, msgID int, clickedDest, clickedAlt string) {
			deskmedia.OpenMarkdownImageLightbox(s, sid, paneID, cwd, msgID, clickedDest, clickedAlt)
		},
		OpenDocumentMarkdownImageLightbox: func(root, docText, clickedDest, clickedAlt string) {
			deskoverlays.OpenDocumentMarkdownImageLightbox(s, root, docText, clickedDest, clickedAlt)
		},
		OpenSingleMarkdownImageLightbox: bind3(s, deskoverlays.OpenSingleMarkdownImageLightbox),
		OpenURL:                         a.openURL,
		RecordNativeUIDiagnostic: func(sid, blockKey, message string) {
			shellbuiltin.RecordNativeUIDiagnostic(s, sid, blockKey, message)
		},
		RunCommandInTerminal: func(raw string) { panelterminal.RunCommandInTerminal(s, &a.panels.terminal, raw) },
		SaveNativeUIState:    bind3(s, turnhost.SaveNativeUIState),
		SendChoiceCardMessage: func(cardKey, text string) {
			turnhost.SendChoiceCardMessageFor(s, &a.turnHost, s.CurrentID, cardKey, text)
		},
		SendChoiceCardMessageFor: func(sid, cardKey, text string) {
			turnhost.SendChoiceCardMessageFor(s, &a.turnHost, sid, cardKey, text)
		},
		SendNativeUIMessage: func(sid, key, disp, model string) bool {
			return turnhost.SendNativeUIMessage(s, &a.turnHost, sid, key, disp, model)
		},
	}
	a.chat.cards = chattranscript.CardsHost{
		BuildMarkdown: func(key, text, docDir string, p theme.Palette) {
			chatmd.BuildDocumentMarkdown(s, &a.chat.markdown, key, text, docDir, p)
		},
		CarryOnSession:        a.turns.CarryOnSession,
		ContinueCurrent:       continueCurrent,
		ContinueSession:       continueSession,
		MediaThumbBitmapState: mediaThumb,
		MediaInlineThumbBitmapState: func(p, d, mt string, maxSide int) (ui.ImageSource, bool) {
			return deskmedia.MediaInlineThumbBitmapState(s, p, d, mt, maxSide)
		},
		OpenFilePreview: openFilePreview,
		OpenReviewPanel: func(sid, cwd, turnKey, title, singleFile string, sum filechanges.Summary) {
			panelpreview.OpenReviewPanel(s, &a.panels.preview, sid, cwd, turnKey, title, singleFile, sum)
		},
		OpenSession:      a.sessions.OpenSession,
		PlumeEditorTheme: bind2R(s, chatmd.PlumeEditorTheme),
		RequestDeliveryUndo: func(sid, cwd, turnKey, singlePath string, changeIDs []string) {
			turnhost.RequestDeliveryUndo(s, sid, cwd, turnKey, singlePath, changeIDs)
		},
		RetryTurnFromTodo: func() { a.Overlays.RetryConfirm = true; a.Signals.Notify(kit.DomainOverlays) },
		StopCurrent:       a.turns.StopCurrent,
		StopSession:       a.turns.StopSession,
	}
	a.chat.tools = chattools.Host{
		Markdown: &a.chat.markdown,
		BuildThinkingBlock: func(sv *state.SessionView, m *state.ChatMessage, live bool, p theme.Palette) {
			chattranscript.BuildThinkingBlock(s, &a.chat.transcript, sv, m, live, p)
		},
		EffectivePermission:    bind0R3(s, sidebarproj.EffectivePermission),
		EffectivePermissionFor: a.turns.EffectivePermissionFor,
		HasAnyOverlayOpen:      a.hasAnyOverlayOpen,
		HasModalBackdropOpen:   hasModalBackdrop,
		OpenFilePreview:        openFilePreview,
		OpenPlanPanel: func(sid, reqID, title, filePath, md string) {
			panelplan.OpenPlanPanel(s, &a.panels.plan, sid, reqID, title, filePath, md)
		},
		OpenSession:             a.sessions.OpenSession,
		OpenTasksPanel:          func(id string) { panelframe.OpenTasksPanel(s, &a.panels.frame, id) },
		PanelFocusWithin:        func() bool { return panelframe.PanelFocusWithin(s) },
		RefreshProjectConfigFor: func(cwd string) { sidebarproj.RefreshProjectConfigFor(s, &a.sidebar.projects, cwd) },
		ResolveAskUser:          func(id string, reply statewf.AskUserReply) { turnhost.ResolveAskUser(s, id, reply) },
		ResolvePlanApproval:     func(id string, reply statewf.PlanReply) { turnhost.ResolvePlanApproval(s, id, reply) },
		SessionTitleByID:        a.sessions.SessionTitleByID,
	}
	a.chat.running = chatrun.Host{
		ModelMenu: &a.chat.modelmenu,
		BuildComposer: func(p theme.Palette, centered bool) {
			chatcomposer.BuildComposer(s, &a.chat.composer, p, centered)
		},
	}
	a.chat.composer = chatcomposer.Host{
		ModelMenu:                 &a.chat.modelmenu,
		Running:                   &a.chat.running,
		Tools:                     &a.chat.tools,
		Cards:                     &a.chat.cards,
		BuildSetupStatusBar:       bind1(s, setdialog.BuildSetupStatusBar),
		BuildComposerExtWidgets:   func(p theme.Palette) { turnhost.BuildComposerExtWidgets(s, &a.turnHost, p) },
		BuildComposerWorkspaceBar: bindOverlay2(s, &a.sidebar.projects, sidebarproj.BuildComposerWorkspaceBar),
		EffectivePermissionLabelFor: func(m locales.Messages, cwd string) string {
			eff, _, _ := a.turns.EffectivePermissionFor(cwd)
			return chattools.PermissionModeLabelFor(m, eff)
		},
		AddAttachmentsFromDialogFor: a.sessions.AddAttachmentsFromDialogFor,
		AddAttachmentsFromDialog:    a.sessions.AddAttachmentsFromDialog,
		TryPasteClipboardImageFor:   a.sessions.TryPasteClipboardImageFor,
		TryPasteClipboardImage:      a.sessions.TryPasteClipboardImage,
		RemoveQuote:                 a.sessions.RemoveQuote,
		MediaThumbBitmapState:       mediaThumb,
		OpenFilePreview:             openFilePreview,
		CopyImageToClipboard:        a.copyMediaImageToClipboard,
		CurrentScopeRoots: func() []string {
			scope := sidebarproj.CurrentScope(s)
			var roots []string
			if scope.CWD != "" {
				roots = append(roots, scope.CWD)
			}
			for _, extra := range scope.ExtraRoots {
				if extra != "" && !slices.Contains(roots, extra) {
					roots = append(roots, extra)
				}
			}
			return roots
		},
		SelectSettingsProvider:   bind1(s, setproviders.SelectSettingsProvider),
		OpenCommandsSettings:     bind0(s, setdialog.OpenCommandsSettings),
		EngineSlashCommands:      a.engineSlashCommands,
		DisposeSessionView:       a.sessions.DisposeSessionView,
		ShowSession:              a.sessions.ShowSession,
		OpenSession:              a.sessions.OpenSession,
		SyncSessionWindowDraft:   bind1(s, deskwin.SyncSessionWindowDraftByID),
		PushDraftToSessionWindow: bind2(s, deskwin.PushDraftToSessionWindow),
		NotifyPopoutWindows:      notifyPopout,
		SubmitComposer:           a.turns.SubmitComposer,
		SubmitPopoutComposer: func(sid, raw string, later bool, setText func(string)) {
			deskwin.SubmitPopoutComposer(s, &a.desktop.windows, sid, raw, later, setText)
		},
		SendMessageToViewWithDelivery: a.turns.SendMessageToViewWithDelivery,
		StopSession:                   a.turns.StopSession,
		StopCurrent:                   a.turns.StopCurrent,
		TogglePlanModeFor:             bind1(s, turnhost.TogglePlanModeFor),
		TogglePlanMode:                func() { turnhost.TogglePlanModeFor(s, s.CurrentID) },
		MoveQueueItem:                 a.turns.MoveQueueItem,
		PromoteQueueItemToSteer:       a.turns.PromoteQueueItemToSteer,
		SendQueueItemNow:              a.turns.SendQueueItemNow,
		RemoveQueueItem:               a.turns.RemoveQueueItem,
		EditQueueItem:                 a.turns.EditQueueItem,
		HandleGlobalKey:               a.handleRichInputConflictShortcut,
	}
	a.chat.transcript = chattranscript.Host{
		Composer:               &a.chat.composer,
		Markdown:               &a.chat.markdown,
		Running:                &a.chat.running,
		Tools:                  &a.chat.tools,
		Cards:                  &a.chat.cards,
		AddQuote:               a.sessions.AddQuote,
		BuildBackdropLayer:     a.renderBackdropLayer,
		SyncSessionWindowDraft: bind1(s, deskwin.SyncSessionWindowDraftByID),
		HasModalBackdropOpen:   hasModalBackdrop,
		HasAnyOverlayOpen:      a.hasAnyOverlayOpen,
		AttachFilePathsFor:     a.sessions.AttachFilePathsFor,
		AttachFilePaths:        a.sessions.AttachFilePaths,
		BuildEnvironmentCard: func(sv *state.SessionView, width float32, p theme.Palette) {
			deskoverlays.BuildEnvironmentCard(s, &a.desktop.overlays, sv, width, p)
		},
		OpenSession:     a.sessions.OpenSession,
		ContinueSession: continueSession,
		ContinueCurrent: continueCurrent,
		RetryLastTurnFor: func(sid string) {
			sessionops.RetryLastTurnFor(s, &a.chat.modelmenu, sid, a.turns.TruncateAndRunTurn)
		},
		RequestRevertMessageFor: reqRevertFor,
		RequestRevertMessage:    func(msg *state.ChatMessage, isLastUser bool) { reqRevertFor("", msg, isLastUser) },
		BeginInlineEditFor:      func(sid string, msg *state.ChatMessage) { sessionops.BeginInlineEditFor(s, sid, msg) },
		BeginInlineEdit:         func(msg *state.ChatMessage) { sessionops.BeginInlineEditFor(s, "", msg) },
		ForkAtMessageFor: func(sid string, msg *state.ChatMessage) {
			sessionops.ForkAtMessageFor(s, sid, msg, a.sessions.OpenSession)
		},
		ForkAtMessage:         func(msg *state.ChatMessage) { sessionops.ForkAtMessageFor(s, "", msg, a.sessions.OpenSession) },
		OpenHookRunsModal:     bind1(s, turnhost.OpenHookRunsModal),
		MediaThumbBitmapState: mediaThumb,
		SubmitInlineEditFor: func(sid string, msg *state.ChatMessage) {
			sessionops.SubmitInlineEditFor(s, &a.chat.modelmenu, sid, msg, reqEditResend, a.turns.TruncateAndRunTurn)
		},
		SubmitInlineEdit: func(msg *state.ChatMessage) {
			sessionops.SubmitInlineEditFor(s, &a.chat.modelmenu, "", msg, reqEditResend, a.turns.TruncateAndRunTurn)
		},
		CancelInlineEdit: sessionops.CancelInlineEdit,
		StopSteward: func() {
			if a.stopStewardFn != nil {
				a.stopStewardFn()
			}
		},
		SyncVisiblePluginCards: a.syncVisiblePluginCards,
	}
	a.sessions.ChatComposer = &a.chat.composer
	a.sessions.ChatModelMenu = &a.chat.modelmenu
	a.turns.ChatComposer = &a.chat.composer
	a.turns.ChatModelMenu = &a.chat.modelmenu
	a.turns.TurnHost = &a.turnHost
	shellbuiltin.BindNativeSubagentMetaResolver(func() *extproviders.AgentRegistry {
		if rt := a.pluginRT.Load(); rt != nil {
			return rt.AgentRegistry()
		}
		return nil
	})
}

func (a *app) approveLocalTrust(ctx context.Context, pluginID string, devMode bool) error {
	if rt := a.pluginRT.Load(); rt != nil {
		return rt.ApproveLocalTrust(ctx, pluginID, devMode)
	}
	return errors.New("plugin runtime unavailable")
}

func (a *app) revokeLocalTrust(ctx context.Context, pluginID string) error {
	if rt := a.pluginRT.Load(); rt != nil {
		return rt.RevokeLocalTrust(ctx, pluginID)
	}
	return errors.New("plugin runtime unavailable")
}

func (a *app) refreshPlugins(ctx context.Context) error {
	if rt := a.pluginRT.Load(); rt != nil {
		return rt.RefreshAndSync(ctx)
	}
	return nil
}

func (a *app) onPluginUninstalled(pluginID string) {
	if a == nil || a.pluginUIMgr == nil || pluginID == "" {
		return
	}
	if a.RT != nil && a.RT.HasDispatch() {
		a.RT.Dispatch(func() { a.pluginUIMgr.UnmountPlugin(pluginID) })
		return
	}
	a.pluginUIMgr.UnmountPlugin(pluginID)
}

func (a *app) onAssistantDelta(sessionID, delta string) {
	if rt := a.pluginRT.Load(); rt != nil && sessionID != "" && delta != "" {
		rt.PublishObservationEvent("assistant.delta", sessionID, delta, true)
	}
}

func (a *app) onActiveSessionChanged(sessionID string) {
	if a.pluginUIMgr != nil {
		a.pluginUIMgr.NotifySessionChanged(sessionID)
	}
}

func (a *app) recordVisiblePluginCodeBlock(paneID, blockID string) {
	if a == nil || blockID == "" {
		return
	}
	paneKey := paneID
	if paneKey == "" {
		paneKey = "primary"
	}
	if a.frameVisibleCodeBlocks == nil {
		a.frameVisibleCodeBlocks = map[string]map[string]struct{}{}
	}
	set := a.frameVisibleCodeBlocks[paneKey]
	if set == nil {
		set = map[string]struct{}{}
		a.frameVisibleCodeBlocks[paneKey] = set
	}
	set[blockID] = struct{}{}
}

// syncVisiblePluginCards 根据本帧对话流虚拟列表实际渲染的调用、投递、对话富卡与代码块集合同步卡片 WebView 视口可见态，驱动离屏回收。
func (a *app) syncVisiblePluginCards(paneID, sessionID string, visible chattranscript.VisiblePluginCards) {
	if a.pluginUIMgr == nil {
		return
	}
	paneKey := paneID
	if paneKey == "" {
		paneKey = "primary"
	}
	var codeBlocks map[string]struct{}
	if a.frameVisibleCodeBlocks != nil {
		codeBlocks = a.frameVisibleCodeBlocks[paneKey]
		delete(a.frameVisibleCodeBlocks, paneKey)
	}
	hasAny := len(visible.CallIDs) > 0 || len(visible.DeliverySeqs) > 0 || len(visible.ConversationCardIDs) > 0 || len(codeBlocks) > 0
	cur := map[string]struct{}{}
	if rt := a.pluginRT.Load(); rt != nil && hasAny {
		for _, e := range rt.CatalogSnapshot() {
			if e.Status != "enabled" {
				continue
			}
			pluginui.CollectVisibleCardSurfaceIDs(e.ID, e.UISlots, sessionID, visible.CallIDs, visible.DeliverySeqs, visible.ConversationCardIDs, codeBlocks, cur)
		}
	}
	for sid := range cur {
		a.pluginUIMgr.MarkCardVisible(sid, true)
	}
	if a.visiblePluginCards == nil {
		if len(cur) == 0 {
			return
		}
		a.visiblePluginCards = map[string]map[string]struct{}{}
	}
	prev := a.visiblePluginCards[paneKey]
	if len(cur) == 0 {
		delete(a.visiblePluginCards, paneKey)
	} else {
		a.visiblePluginCards[paneKey] = cur
	}
	for oldID := range prev {
		if _, still := cur[oldID]; still {
			continue
		}
		visibleElsewhere := false
		for otherPane, set := range a.visiblePluginCards {
			if otherPane != paneKey {
				if _, ok := set[oldID]; ok {
					visibleElsewhere = true
					break
				}
			}
		}
		if !visibleElsewhere {
			a.pluginUIMgr.MarkCardVisible(oldID, false)
		}
	}
}
