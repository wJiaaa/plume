// wire_desktop_chat.go 在壳层装配 chat 垂直业务域的局部 Host 结构体与运行态增量通知。
package shell

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatfilelink "plume/internal/app/chat/filelink"
	chatmd "plume/internal/app/chat/markdown"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/tools/sidechatcards"
	"plume/internal/app/chat/tools/spawncards"
	"plume/internal/app/chat/tools/subagentcards"
	"plume/internal/app/chat/tools/webcards"
	chattranscript "plume/internal/app/chat/transcript"
	deskweb "plume/internal/app/desktop/bridge/web"
	deskmedia "plume/internal/app/desktop/media"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskwin "plume/internal/app/desktop/windows"
	panelframe "plume/internal/app/panel/frame"
	panelpreview "plume/internal/app/panel/preview"
	panelterminal "plume/internal/app/panel/terminal"
	setdialog "plume/internal/app/settings/dialog"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/shell/pluginops/actions"
	collabsidechat "plume/internal/app/shell/turnctl/collab/sidechat"
	collabspawnsession "plume/internal/app/shell/turnctl/collab/spawnsession"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/tweakbar"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/mascot/pixelfox"
	"plume/internal/ui/engines/backdrop"
)

func (a *app) wireChatHosts() {
	s := &a.App
	mediaThumb := bind2R2(s, deskmedia.MediaThumbBitmapState)
	resolvePlanApproval := bind2H(s, &a.turnHost, turnhost.ResolvePlanApproval)
	paneSID := func(cp *state.ChatPane) string {
		if cp != nil && cp.SessionID != "" {
			return cp.SessionID
		}
		return s.ActiveSessionID()
	}

	a.chat.filelink = chatfilelink.Host{
		IsPluginEnabled: a.actions.IsPluginEnabled, NotifyPopoutWindows: a.notifyPopoutWindows,
		OpenFilePreviewAtLine: a.openChatFilePreviewAtLine, OpenURL: a.actions.OpenURL,
		PreviewRelPath: bind1R(s, panelpreview.PreviewRelPath),
	}
	s.ProjectModelOverrideFor = func(cwd string) state.ProjectModelOverride {
		cfg := sidebarproj.EffectiveProjectConfigFor(s, cwd).Effective
		return state.ProjectModelOverride{
			DefaultModel: cfg.DefaultModel, Thinking: cfg.Thinking,
			FavoriteModels: cfg.FavoriteModels, HasFavoriteModels: cfg.HasFavoriteModels,
		}
	}
	a.chat.modelmenu = chatmodelmenu.Host{
		SaveSelection: a.sessions.SaveSelection, Resend: a.turns.ExecuteModelResend,
		OpenProviderSettings: bind0H(s, &a.settings.dialog, setdialog.OpenProviderSettings),
	}
	a.chat.markdown = chatmd.Host{
		FileLink: &a.chat.filelink, IsPluginEnabled: a.actions.IsPluginEnabled,
		HandlesOwnedSessionLinks:  func(owner string) bool { return a.extUI != nil && a.extUI.HandlesOwnedSessionLinks(owner) },
		MatchCodeBlock:            func(req stateplugins.CodeBlockReq) bool { return a.extUI != nil && a.extUI.MatchCodeBlock(req) },
		BuildCodeBlock:            func(req stateplugins.CodeBlockReq) bool { return a.extUI != nil && a.extUI.BuildCodeBlock(req) },
		DismissChoiceCard:         bind2(s, turnhost.DismissChoiceCard),
		OpenFilePreviewAtLine:     a.openChatFilePreviewAtLine,
		OpenFilePreviewAtTime:     a.openChatVideoPreviewAt,
		VideoThumbState:           bind2R2(s, deskmedia.VideoThumbState),
		OnPluginCodeBlockRendered: a.actions.RecordVisiblePluginCodeBlock,
		OpenMarkdownImageLightbox: func(sid, paneID, cwd string, msgID int, clickedDest, clickedAlt string) {
			deskmedia.OpenMarkdownImageLightbox(s, sid, paneID, cwd, msgID, clickedDest, clickedAlt)
		},
		OpenDocumentMarkdownImageLightbox: bind4(s, deskoverlays.OpenDocumentMarkdownImageLightbox),
		OpenSingleMarkdownImageLightbox:   bind3(s, deskoverlays.OpenSingleMarkdownImageLightbox),
		OpenMediaRef:                      a.actions.OpenAuthorizedMediaLightbox,
		OpenSession:                       a.sessions.OpenSession,
		OpenSplitSession: func(sid string) bool {
			if a.stage != nil && a.stage.OpenSplit(sid) {
				a.recordSessionCardViewed(sid)
				return true
			}
			return false
		},
		OpenURL: a.actions.OpenURL, RecordNativeUIDiagnostic: s.RecordNativeUIDiagnostic,
		RunCommandInTerminal: bind1H(s, &a.panels.terminal, panelterminal.RunCommandInTerminal),
		SaveNativeUIState:    bind3(s, turnhost.SaveNativeUIState),
		SendChoiceCardMessage: func(sid, cardKey, text string, reply workflow.OutcomeReply) {
			targetSID := cmp.Or(sid, s.ActiveSessionID())
			s.AgentRuntime.Workflow.SetPendingOutcomeReply(targetSID, &reply)
			turnhost.SendChoiceCardMessageFor(s, &a.turnHost, targetSID, cardKey, text)
			if pick, ok := s.AgentRuntime.Workflow.ChoicePicking[cardKey]; !ok || pick.StartedAt == 0 {
				s.AgentRuntime.Workflow.ClearPendingOutcomeReply(targetSID)
			}
		},
		SendNativeUIMessage: func(sid, key, disp, model string, proposalEpoch uint64) bool {
			targetSID := cmp.Or(sid, s.ActiveSessionID())
			permMode, _, _ := a.turns.EffectivePermissionForSession(targetSID)
			return s.AuthorizeNativeUISend(targetSID, key, disp, model, string(permMode), proposalEpoch, func() bool {
				return turnhost.SendNativeUIMessage(s, &a.turnHost, targetSID, key, disp, model)
			})
		},
	}
	a.chat.cards = chattranscript.CardsHost{
		BuildMarkdown:  bind3H(s, &a.chat.markdown, chatmd.BuildDocumentMarkdown),
		CarryOnSession: a.turns.CarryOnSession, ContinueCurrent: a.turns.ContinueCurrent,
		ContinueSession: a.turns.ContinueSession, MediaThumbBitmapState: mediaThumb,
		MediaInlineThumbBitmapState: func(p, d, mt string, maxSide int) (ui.ImageSource, bool) {
			return deskmedia.MediaInlineThumbBitmapState(s, p, d, mt, maxSide)
		},
		VideoThumbState: bind2R2(s, deskmedia.VideoThumbState),
		BeforeOpenVideoLightbox: func(pid string) {
			chatmd.ReleaseInlineVideosForPane(&a.chat.markdown, pid)
		},
		OpenFilePreview: a.openFilePreview, OpenPlanPanel: a.openPlanPanel,
		OpenReviewPanel: func(sid, cwd, turnKey, title, singleFile string, sum filechanges.Summary) {
			panelpreview.OpenReviewPanel(s, &a.panels.preview, sid, cwd, turnKey, title, singleFile, sum)
		},
		SyncDeliveryReviewSummary: func(sid, turnKey string, sum filechanges.Summary, undoing bool) {
			turnhost.SyncDeliveryReviewSummary(s, &a.panels.preview, sid, turnKey, sum, undoing)
		},
		OpenSession: a.sessions.OpenSession, PlumeEditorTheme: bind2R(s, chatmd.PlumeEditorTheme),
		RequestDeliveryUndo: func(sid, cwd, turnKey, singlePath string, changeIDs []string) {
			turnhost.RequestDeliveryUndo(s, sid, cwd, turnKey, singlePath, changeIDs)
		},
		ResolvePlanApproval: resolvePlanApproval, RetryTurnFromTodo: s.RequestRetryConfirmation,
		StopCurrent: a.turns.StopCurrent, StopSession: a.turns.StopSession,
		MatchToolCard:    a.matchChatToolCard,
		BuildToolCard:    a.buildChatToolCard,
		IsLiveToolCard:   a.isLiveChatToolCard,
		SyncToolCard:     a.syncLiveChatToolCard,
		MatchDeliveryRow: a.matchChatDeliveryRow,
		BuildDeliveryRow: a.buildChatDeliveryRow,
	}
	a.chat.tools = a.buildChatToolsHost()
	a.chat.running = chatrun.Host{
		HasWelcomeLine:     func() bool { return a.extUI.HasWelcomeLine() },
		CurrentWelcomeLine: func(locale string) (string, bool) { return a.extUI.CurrentWelcomeLine(locale) },
		RefreshWelcomeLine: func(ctx context.Context, locale string) { a.extUI.RefreshWelcomeLine(ctx, locale) },
		HomeBackdrop:       func() *backdrop.Scene { return a.extUI.CurrentHomeBackdrop() },
	}
	a.chat.composer = a.buildComposerHost(mediaThumb, paneSID)
	a.chat.transcript = chattranscript.Host{
		FocusPane: a.sessions.FocusPane, Composer: &a.chat.composer, Markdown: &a.chat.markdown,
		Running: &a.chat.running, Tools: &a.chat.tools, Cards: &a.chat.cards,
		AddQuote: a.sessions.AddQuote,
		CanAskInSideChat: func(sessionID string) bool {
			if !a.isNativeCollabModuleEnabled(collabsidechat.ModuleID) || a.collabSideChat == nil {
				return false
			}
			if sid := strings.TrimSpace(sessionID); sid != "" {
				if sum, ok := a.FindSession(sid); ok && sum.IsChild() {
					return false
				}
			}
			return true
		},
		AskInSideChat:           a.askInSideChatFromSelection,
		ExportSessionDiagnostic: a.sessions.ExportSessionDiagnostic,
		BuildBackdropLayer:      bind1H(s, &a.appearanceHost, appearancehost.BuildBackdropLayer),
		SyncSessionWindowDraft:  bind1(s, deskwin.SyncSessionWindowDraftByID),
		HasModalBackdropOpen:    a.hasModalBackdropOpen, HasAnyOverlayOpen: a.watchAnyOverlayOpen,
		AttachFilePaths:      a.sessions.AttachFilePathsFor,
		BuildEnvironmentCard: bind2H(s, &a.desktop.overlays, deskoverlays.BuildEnvironmentCard),
		OpenSession:          a.sessions.OpenSession, ContinueSession: a.turns.ContinueSession, ContinueCurrent: a.turns.ContinueCurrent,
		EnsureSessionLoaded: a.sessions.ShowSession,
		RetryLastTurnFor:    func(sid string) { sessionops.RetryLastTurnFor(s, sid, a.turns.TruncateAndRunTurn) },
		RequestRevertMessage: func(cp *state.ChatPane, msg *state.ChatMessage, isLastUser bool) {
			turnhost.RequestRevertWithFilesFor(s, paneSID(cp), msg, isLastUser, func(sid string, m *state.ChatMessage, last bool) {
				sessionops.RequestRevertMessageSimpleFor(s, sid, m, last, func() { sessionops.ConfirmRevertMessage(s) })
			})
		},
		BeginInlineEdit: func(cp *state.ChatPane, msg *state.ChatMessage) { sessionops.BeginInlineEditFor(s, paneSID(cp), msg) },
		ForkAtMessage: func(cp *state.ChatPane, msg *state.ChatMessage) {
			sessionops.ForkAtMessageFor(s, paneSID(cp), msg, a.sessions.OpenSession, a.sessions.ReloadSessions)
		},
		OpenMemoryPreview:     bind2(s, turnhost.OpenMemoryFilePreview),
		MediaThumbBitmapState: mediaThumb,
		SubmitInlineEdit:      a.turns.SubmitInlineEdit,
		CancelInlineEdit:      sessionops.CancelInlineEdit,
		StopSessionSteward:    bind1H(s, &a.sidebar.sessions, sidebarsess.StopSessionSteward),
		StopSteward:           a.steward.Stop,
		SyncVisiblePluginCards: func(paneID, sessionID string, visible chattranscript.VisiblePluginCards) {
			a.actions.SyncVisiblePluginCards(paneID, sessionID, actions.VisibleCards{
				CallIDs:             visible.CallIDs,
				DeliverySeqs:        visible.DeliverySeqs,
				ConversationCardIDs: visible.ConversationCardIDs,
			})
		},
		TaskProjection:  a.collab.TaskProjection(),
		SelectedTaskID:  a.collab.TaskProjection().SelectedTaskID,
		OnOpenTask:      a.collab.OpenSubagentTask,
		OnStopTask:      a.collab.StopSubagentTask,
		PluginSlotsHost: a.chatTranscriptPluginSlots(),
	}
}

func (a *app) buildChatToolsHost() chattools.Host {
	s := &a.App
	resolvePlanApproval := bind2H(s, &a.turnHost, turnhost.ResolvePlanApproval)
	return chattools.Host{
		Markdown: &a.chat.markdown, BuildThinkingBlock: bind3H(s, &a.chat.transcript, chattranscript.BuildThinkingBlock),
		EffectivePermission: a.turns.EffectivePermissionForSession, HasAnyOverlayOpen: a.watchAnyOverlayOpen,
		HasModalBackdropOpen: a.watchModalBackdropOpen,
		OpenBrowserPanel:     a.openChatBrowserPanel,
		OpenFilePreview:      a.openFilePreview, OpenPlanPanel: a.openPlanPanel,
		OpenTasksPanel:          func(id string) { panelframe.OpenTasksPanel(&a.panels.frame, id) },
		OpenURL:                 a.actions.OpenURL,
		PanelFocusWithin:        func() bool { return panelframe.PanelFocusWithin(&a.panels.frame) },
		RefreshProjectConfigFor: bind1H(s, &a.sidebar.projects, sidebarproj.RefreshProjectConfigFor),
		SetSessionPermission: func(sid string, choice agent.PermissionMode) {
			sessionops.SetSessionPermissionAsync(s, sid, choice, func(targetSID string, _ bool) {
				if targetSID != "" {
					a.turns.ApplySessionPermissionChange(targetSID)
					a.collab.RejudgeSessionOnUI(targetSID)
				}
			})
		},
		SetDefaultPermission: a.setDefaultPermission,
		ResolveElicitation:   bind2HR(s, &a.turnHost, turnhost.ResolveElicitation),
		ResolveAskUser:       bind2H(s, &a.turnHost, turnhost.ResolveAskUser),
		ResolvePlanApproval:  resolvePlanApproval, SessionActions: a.sessions,
		MatchRequestCard: func(req stateplugins.RequestCardReq) bool {
			if a.isProtectedPendingRequest(req.RequestID) {
				return false
			}
			if spawncards.MatchOfferCard(req, a.isNativeCollabModuleEnabled(collabspawnsession.ModuleID)) {
				return true
			}
			return a.extUI.MatchRequestCard(req)
		},
		BuildRequestCard: func(req stateplugins.RequestCardReq) bool {
			if a.isProtectedPendingRequest(req.RequestID) {
				return false
			}
			if spawncards.MatchOfferCard(req, a.isNativeCollabModuleEnabled(collabspawnsession.ModuleID)) {
				spawncards.BuildOffer(spawncards.OfferCardSpec{
					RequestCardReq: req,
					Coordinator:    a.spawnOfferCoord,
				}, a.buildSpawnCardHost())
				return true
			}
			return a.extUI.BuildRequestCard(req)
		},
		CleanupRequestCard: func(id string) { a.extUI.CleanupRequestCard(id) },
	}
}

func (a *app) buildComposerHost(
	mediaThumb func(string, int) (*ui.Bitmap, bool), paneSID func(*state.ChatPane) string,
) chatcomposer.Host {
	s := &a.App
	return chatcomposer.Host{
		ChromeHost: chatcomposer.ChromeHost{
			ModelMenu: &a.chat.modelmenu, Running: &a.chat.running, Tools: &a.chat.tools, Cards: &a.chat.cards,
			BuildSetupStatusBar:       bind0(s, setdialog.BuildSetupStatusBar),
			BuildComposerWorkspaceBar: bind0H(s, &a.sidebar.projects, sidebarproj.BuildComposerWorkspaceBar),
			EffectivePermissionLabelFor: func(m locales.Messages, cwd string) string {
				eff, _, _ := a.turns.EffectivePermissionFor(cwd)
				return chattools.PermissionModeLabelFor(m, eff)
			},
			OpenCommandsSettings:   bind0H(s, &a.settings.dialog, setdialog.OpenCommandsSettings),
			SelectSettingsProvider: bind1(s, setproviders.SelectSettingsProvider),
			MascotHat:              func() *pixelfox.Hat { return a.extUI.CurrentMascotHat() },
		},
		MediaHost: chatcomposer.MediaHost{
			AddAttachmentsFromDialog: a.sessions.AddAttachmentsFromDialogFor,
			TryPasteClipboardImage:   a.sessions.TryPasteClipboardImageFor,
			RemoveQuote:              a.sessions.RemoveQuote, MediaThumbBitmapState: mediaThumb,
			OpenFilePreview: a.openFilePreview,
			CopyImageToClipboard: func(relPath string) error {
				return deskmedia.CopyMediaImageToClipboard(s, ui.Current().Clipboard(), relPath)
			},
			BuildMessageClipboardData: func(spoken string, images []llm.Content, fileRefs []llm.FileAttachment, rawText string, msgs locales.Messages) (transfer.Data, bool) {
				return deskmedia.BuildMessageClipboardData(s, spoken, images, fileRefs, rawText, msgs)
			},
			CurrentScopeRoots:   bind0R(s, sidebarproj.CurrentScopeRoots),
			EngineSlashCommands: a.actions.Commands().EngineSlashCommands,
		},
		SessionSyncHost: chatcomposer.SessionSyncHost{
			FocusPane: a.sessions.FocusPane, NotifyPopoutWindows: a.notifyPopoutWindows,
			SessionActions:           a.sessions,
			SyncSessionWindowDraft:   bind1(s, deskwin.SyncSessionWindowDraftByID),
			PushDraftToSessionWindow: bind2(s, deskwin.PushDraftToSessionWindow),
			TogglePlanMode:           func(cp *state.ChatPane) { turnhost.TogglePlanModeFor(s, paneSID(cp)) },
			HandleGlobalKey:          a.handleRichInputConflictShortcut,
		},
		TurnQueueHost: chatcomposer.TurnQueueHost{
			SubmitComposer:                a.turns.SubmitComposer,
			SubmitPopoutComposer:          bind4H(s, &a.desktop.windows, deskwin.SubmitPopoutComposer),
			SendMessageToViewWithDelivery: a.turns.SendMessageToViewWithDelivery,
			StopCurrent:                   a.turns.StopCurrent, StopSession: a.turns.StopSession,
			MoveQueueItem: a.turns.MoveQueueItem, PromoteQueueItemToSteer: a.turns.PromoteQueueItemToSteer,
			SendQueueItemNow: a.turns.SendQueueItemNow, RemoveQueueItem: a.turns.RemoveQueueItem, EditQueueItem: a.turns.EditQueueItem,
			OnHumanComposerAccepted: a.turns.GrantPeerSessionsFromRaw,
		},
		PluginSlotsHost: a.chatComposerPluginSlots(),
	}
}

func (a *app) isProtectedPendingRequest(requestID string) bool {
	if a == nil || a.steward == nil || strings.TrimSpace(requestID) == "" {
		return false
	}
	for _, pa := range a.AgentRuntime.Approvals {
		if pa != nil && pa.Req.ID == requestID {
			if pa.Kind == state.RequestKindOffer {
				return false
			}
			if pa.Kind == state.RequestKindElicitation {
				return true
			}
			return a.steward.IsProtectedPluginApproval(pa)
		}
	}
	return false
}

func (a *app) setDefaultPermission(mode agent.PermissionMode) {
	s := &a.App
	norm := approval.NormalizeMode(mode)
	s.Prefs.SetPermissionMode(string(norm))
	s.SavePreferences()
	if cwd := s.CurrentSessionCWD(); cwd != "" {
		sidebarproj.RefreshProjectConfigFor(s, &a.sidebar.projects, cwd)
	}
	a.turns.ApplyDefaultPermissionChange()
	a.collab.RejudgeAllAwaitingOnUI()
	s.Workspace.BumpWorkspace()
}

func (a *app) onActiveSessionChanged(sessionID string) {
	a.recordSessionCardViewed(sessionID)
	if a.collab != nil {
		a.collab.SyncAwaitingForSession(sessionID)
	}
	if a.pluginUIMgr != nil {
		a.pluginUIMgr.NotifySessionChanged(sessionID)
	}
}

func convertDeskTweakSchema(src *deskweb.TweakSchema) *tweakbar.Schema {
	if src == nil {
		return nil
	}
	groups := make([]tweakbar.Group, 0, len(src.Groups))
	for _, g := range src.Groups {
		ctrls := make([]tweakbar.Control, 0, len(g.Controls))
		for _, c := range g.Controls {
			opts := make([]tweakbar.Option, 0, len(c.Options))
			for _, o := range c.Options {
				opts = append(opts, tweakbar.Option{Label: o.Label, Value: o.Value})
			}
			ctrls = append(ctrls, tweakbar.Control{
				Key: c.Key, Label: c.Label, Type: tweakbar.ControlKind(c.Type),
				Value: c.Value, Min: c.Min, Max: c.Max, Step: c.Step, Options: opts,
			})
		}
		groups = append(groups, tweakbar.Group{ID: g.ID, Title: g.Title, Controls: ctrls})
	}
	return &tweakbar.Schema{Groups: groups}
}

func (a *app) convertDeskPreviewSnapshot(snap deskweb.PreviewSnapshot, fallbackSID string) tweakbar.PreviewSnapshot {
	inPanel, dirty := false, false
	if a.webPanelCtrl != nil {
		if svc := a.webPanelCtrl.Service(); svc != nil {
			inPanel = svc.PreviewHost().IsMovedToPanel(snap.ID)
			dirty = svc.PreviewHost().TweakDirty(snap.ID)
		}
	}
	var tweakVals map[string]any
	if len(snap.State) > 0 {
		// 非对象或损坏状态 JSON 按空调参映射降级，不影响预览快照渲染。
		_ = json.Unmarshal(snap.State, &tweakVals)
	}
	sid := cmp.Or(snap.SessionID, fallbackSID)
	return tweakbar.PreviewSnapshot{
		ID: snap.ID, SessionID: sid, Title: snap.Title,
		SourceKind: string(snap.SourceKind), Height: snap.Height,
		Checked: snap.Checked, CheckedOK: snap.CheckedOK, Published: snap.Published,
		InPanel: inPanel, ReadOnly: a.isSessionReadOnly(sid),
		Tweak: convertDeskTweakSchema(snap.Tweak), TweakValues: tweakVals, TweakDirty: dirty,
	}
}

func (a *app) matchChatToolCard(req stateplugins.ToolCardReq) bool {
	return a.isBuiltinNativeToolCard(req) || (a.extUI != nil && a.extUI.MatchToolCard(req))
}

func (a *app) buildChatToolCard(req stateplugins.ToolCardReq) {
	if chattools.MatchPreviewToolCard(req, a.webTools != nil && a.webTools.PreviewEnabled()) {
		chattools.BuildPreviewToolCard(req, a.buildWebPreviewCardHost(req))
		return
	}
	if spawncards.MatchToolCard(req, a.isNativeCollabModuleEnabled(collabspawnsession.ModuleID)) {
		spawncards.BuildToolCard(spawncards.ToolCardSpec{ToolCardReq: req}, a.buildSpawnCardHost())
		return
	}
	if a.isNativeCollabModuleEnabled(collabsidechat.ModuleID) && sidechatcards.MatchToolCard(req) {
		sidechatcards.BuildCard(sidechatcards.CardSpec{ToolCardReq: req}, a.buildSideChatCardHost())
		return
	}
	if a.isNativeCollabModuleEnabled(subagent.ModuleID) && collabdata.MatchesTaskCardTool(req.ToolName) {
		subagentcards.BuildTaskCard(subagentcards.CardSpec{ToolCardReq: req}, a.buildSubagentCardHost())
		return
	}
	if a.extUI != nil {
		a.extUI.BuildToolCard(req)
	}
}

func (a *app) isBuiltinNativeToolCard(req stateplugins.ToolCardReq) bool {
	if chattools.MatchPreviewToolCard(req, a.webTools != nil && a.webTools.PreviewEnabled()) {
		return true
	}
	if spawncards.MatchToolCard(req, a.isNativeCollabModuleEnabled(collabspawnsession.ModuleID)) {
		return true
	}
	if a.isNativeCollabModuleEnabled(collabsidechat.ModuleID) && sidechatcards.MatchToolCard(req) {
		return true
	}
	return a.isNativeCollabModuleEnabled(subagent.ModuleID) && collabdata.MatchesTaskCardTool(req.ToolName)
}

func (a *app) isLiveChatToolCard(req stateplugins.ToolCardReq) bool {
	return !a.isBuiltinNativeToolCard(req) && a.extUI != nil && a.extUI.IsLiveToolCard(req)
}

func (a *app) syncLiveChatToolCard(req stateplugins.ToolCardReq) bool {
	return !a.isBuiltinNativeToolCard(req) && a.extUI != nil && a.extUI.SyncToolCard(req)
}

func toSubagentDeliverySpec(req stateplugins.DeliveryRowReq) subagentcards.DeliverySpec {
	return subagentcards.DeliverySpec{
		DeliveryRowSnapshot: collabdata.DeliveryRowSnapshot{
			SessionID:     req.SessionID,
			DeliveryKind:  req.DeliveryKind,
			SourceSession: req.SourceSession,
			ToolCallID:    req.ToolCallID,
			Status:        req.Status,
			Summary:       req.Summary,
			Body:          req.Body,
		},
		PaneID:     req.PaneID,
		MessageSeq: req.MessageSeq,
		Details:    req.Details,
		Width:      req.Width,
	}
}

func (a *app) matchChatDeliveryRow(req stateplugins.DeliveryRowReq) bool {
	return a.isNativeCollabModuleEnabled(subagent.ModuleID) &&
		subagentcards.ParseDeliveryRowSnapshot(toSubagentDeliverySpec(req)).IsSubagentDelivery()
}

func (a *app) buildChatDeliveryRow(req stateplugins.DeliveryRowReq) {
	spec := toSubagentDeliverySpec(req)
	if a.isNativeCollabModuleEnabled(subagent.ModuleID) &&
		subagentcards.ParseDeliveryRowSnapshot(spec).IsSubagentDelivery() {
		subagentcards.BuildDeliveryRow(spec, a.buildSubagentCardHost())
	}
}

func (a *app) openChatBrowserPanel(sid string) {
	if a.webPanelCtrl != nil {
		a.webPanelCtrl.OpenBrowserPanel(sid)
	}
}

func (a *app) buildWebPreviewCardHost(req stateplugins.ToolCardReq) webcards.Host {
	ctrl := a.webPanelCtrl
	surfaceKey := "webpreview-card:" + cmp.Or(strings.TrimSpace(req.PaneID), "main") + ":" + strings.TrimSpace(req.CallID)
	return webcards.Host{
		GetSnapshot: func(sessionID, snapshotID string) (webcards.Snapshot, bool) {
			if ctrl == nil {
				return webcards.Snapshot{}, false
			}
			snap, ok := ctrl.PreviewGet(snapshotID)
			if !ok {
				return webcards.Snapshot{}, false
			}
			return a.convertDeskPreviewSnapshot(snap, sessionID), true
		},
		WatchLocal: func(c *ui.Context, fn func()) func() {
			if ctrl == nil {
				return nil
			}
			return ctrl.WatchPreview(c, fn)
		},
		BuildViewport: func(snapshotID string) {
			if ctrl != nil {
				ctrl.BuildPreviewViewport(surfaceKey, snapshotID, 1, req.Popout)
			}
		},
		WebViewAvailable: func() bool {
			return a.ensureWebService() != nil
		},
		Focused: a.hasAnyWindowFocused,
		Poster: func(snapshotID string) *ui.Bitmap {
			if ctrl == nil {
				return nil
			}
			return ctrl.PreviewPosterBitmap(snapshotID)
		},
		MarkGesture: func(snapshotID string) {
			if ctrl != nil {
				ctrl.PreviewMarkUserGesture(snapshotID)
			}
		},
		SyncMount: func(info webcards.MountInfo) (bool, error) {
			if ctrl == nil {
				return false, errors.New("web: service closed")
			}
			ctrl.SyncSurfaceMount(info.SurfaceKey, 0, 1, info.WindowID, info.Popout, req.NewWebView, false)
			return false, nil
		},
		ActivateInChat: func(sessionID, snapshotID string) error {
			if ctrl == nil {
				return errors.New("web: service closed")
			}
			return ctrl.PreviewActivateInChat(a.lifecycleCtx(), sessionID, surfaceKey, snapshotID)
		},
		DeactivateInChat: func(_, snapshotID string) error {
			if ctrl != nil {
				ctrl.PreviewDeactivateChat(snapshotID)
			}
			return nil
		},
		MoveToPanel: func(sessionID, snapshotID string) error {
			if ctrl == nil {
				return errors.New("web: service closed")
			}
			return ctrl.PreviewMoveToPanel(a.lifecycleCtx(), sessionID, string(state.PanelWebPreview), snapshotID)
		},
		FocusPanel: func(sessionID, snapshotID string) error {
			a.openNativeWebPreviewPanel(sessionID, snapshotID)
			return nil
		},
		ReturnToChat: func(_, snapshotID string) error {
			if ctrl != nil {
				ctrl.PreviewReturnFromPanel(snapshotID)
			}
			return nil
		},
		CopyFullPage: func(_, snapshotID string) error {
			if ctrl == nil {
				return errors.New("web: service closed")
			}
			_, err := ctrl.PreviewCaptureFullPage(a.lifecycleCtx(), snapshotID, true)
			return err
		},
		ApplyTweaks: func(_, snapshotID string, values map[string]any) error {
			if ctrl == nil {
				return errors.New("web: service closed")
			}
			return ctrl.PreviewUpdateTweaks(snapshotID, values)
		},
		ResetTweaks: func(_, snapshotID string, _ map[string]any) error {
			if ctrl == nil {
				return errors.New("web: service closed")
			}
			return ctrl.PreviewResetTweaks(snapshotID)
		},
		SendTweaks: func(_, snapshotID string, values map[string]any) error {
			if ctrl == nil {
				return errors.New("web: service closed")
			}
			raw, _ := json.Marshal(values)
			return ctrl.PreviewSendTweaks(a.lifecycleCtx(), snapshotID, string(raw))
		},
		NotifyToast: func(level, title, body string) {
			a.PushToast(ui.Toast{Title: title, Description: body, Type: level})
		},
	}
}
