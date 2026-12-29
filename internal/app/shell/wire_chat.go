// wire_chat.go 在壳层装配 chat 垂直业务域的局部 Host 结构体与运行态增量通知。
package shell

import (
	"cmp"
	"context"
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
	chattranscript "plume/internal/app/chat/transcript"
	deskmedia "plume/internal/app/desktop/media"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskwin "plume/internal/app/desktop/windows"
	panelframe "plume/internal/app/panel/frame"
	panelpreview "plume/internal/app/panel/preview"
	panelterminal "plume/internal/app/panel/terminal"
	setdialog "plume/internal/app/settings/dialog"
	setproviders "plume/internal/app/settings/providers"
	appearancehost "plume/internal/app/shell/hosts/appearance"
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
	a.chat.markdown = a.buildChatMarkdownHost()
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
		MatchDeliveryRow: a.nativeCollab.MatchChatDeliveryRow,
		BuildDeliveryRow: a.nativeCollab.BuildChatDeliveryRow,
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
			if !a.nativeCollab.IsModuleEnabled(collabsidechat.ModuleID) || a.nativeCollab.SideChatModule() == nil {
				return false
			}
			if sid := strings.TrimSpace(sessionID); sid != "" {
				if sum, ok := a.FindSession(sid); ok && sum.IsChild() {
					return false
				}
			}
			return true
		},
		AskInSideChat:           a.nativeCollab.AskInSideChatFromSelection,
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
		TaskProjection:  chattranscript.NewTaskProjection(a.RT),
		SelectedTaskID:  a.nativeCollab.SelectedTaskID,
		OnOpenTask:      a.nativeCollab.OpenSubagentTask,
		OnStopTask:      a.nativeCollab.StopSubagentTask,
		PluginSlotsHost: a.chatTranscriptPluginSlots(),
	}
}

func (a *app) buildChatMarkdownHost() chatmd.Host {
	s := &a.App
	return chatmd.Host{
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
				a.sessionCards.RecordViewed(sid)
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
}

func (a *app) buildChatToolsHost() chattools.Host {
	s := &a.App
	resolvePlanApproval := bind2H(s, &a.turnHost, turnhost.ResolvePlanApproval)
	return chattools.Host{
		Markdown: &a.chat.markdown, BuildThinkingBlock: bind3H(s, &a.chat.transcript, chattranscript.BuildThinkingBlock),
		EffectivePermission: a.turns.EffectivePermissionForSession, HasAnyOverlayOpen: a.watchAnyOverlayOpen,
		HasModalBackdropOpen: a.watchModalBackdropOpen,
		OpenBrowserPanel:     a.nativeWeb.OpenChatBrowserPanel,
		OpenFilePreview:      a.openFilePreview, OpenPlanPanel: a.openPlanPanel,
		OpenTasksPanel:          func(id string) { panelframe.OpenTasksPanel(&a.panels.frame, id) },
		OpenURL:                 a.actions.OpenURL,
		PanelFocusWithin:        func() bool { return panelframe.PanelFocusWithin(&a.panels.frame) },
		RefreshProjectConfigFor: bind1H(s, &a.sidebar.projects, sidebarproj.RefreshProjectConfigFor),
		SetSessionPermission: func(sid string, choice agent.PermissionMode) {
			sessionops.SetSessionPermissionAsync(s, sid, choice, func(targetSID string, _ bool) {
				if targetSID != "" {
					a.turns.ApplySessionPermissionChange(targetSID)
					a.nativeCollab.RejudgeSessionOnUI(targetSID)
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
			if spawncards.MatchOfferCard(req, a.nativeCollab.IsModuleEnabled(collabspawnsession.ModuleID)) {
				return true
			}
			return a.extUI.MatchRequestCard(req)
		},
		BuildRequestCard: func(req stateplugins.RequestCardReq) bool {
			if a.isProtectedPendingRequest(req.RequestID) {
				return false
			}
			if spawncards.MatchOfferCard(req, a.nativeCollab.IsModuleEnabled(collabspawnsession.ModuleID)) {
				spawncards.BuildOffer(spawncards.OfferCardSpec{
					RequestCardReq: req,
					Coordinator:    a.nativeCollab.SpawnOfferCoord(),
				}, a.nativeCollab.BuildSpawnCardHost())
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
	a.nativeCollab.RejudgeAllAwaitingOnUI()
	s.Workspace.BumpWorkspace()
}

func (a *app) onActiveSessionChanged(sessionID string) {
	a.sessionCards.RecordViewed(sessionID)
	if a.nativeCollab != nil {
		a.nativeCollab.SyncAwaitingForSession(sessionID)
	}
	if a.pluginUIMgr != nil {
		a.pluginUIMgr.NotifySessionChanged(sessionID)
	}
}

func (a *app) matchChatToolCard(req stateplugins.ToolCardReq) bool {
	return a.isBuiltinNativeToolCard(req) || (a.extUI != nil && a.extUI.MatchToolCard(req))
}

func (a *app) buildChatToolCard(req stateplugins.ToolCardReq) {
	if chattools.MatchPreviewToolCard(req, a.nativeWeb.Tools() != nil && a.nativeWeb.Tools().PreviewEnabled()) {
		chattools.BuildPreviewToolCard(req, a.nativeWeb.BuildWebPreviewCardHost(req))
		return
	}
	if spawncards.MatchToolCard(req, a.nativeCollab.IsModuleEnabled(collabspawnsession.ModuleID)) {
		spawncards.BuildToolCard(spawncards.ToolCardSpec{ToolCardReq: req}, a.nativeCollab.BuildSpawnCardHost())
		return
	}
	if a.nativeCollab.IsModuleEnabled(collabsidechat.ModuleID) && sidechatcards.MatchToolCard(req) {
		sidechatcards.BuildCard(sidechatcards.CardSpec{ToolCardReq: req}, a.nativeCollab.BuildSideChatCardHost())
		return
	}
	if a.nativeCollab.IsModuleEnabled(subagent.ModuleID) && collabdata.MatchesTaskCardTool(req.ToolName) {
		subagentcards.BuildTaskCard(subagentcards.CardSpec{ToolCardReq: req}, a.nativeCollab.BuildSubagentCardHost())
		return
	}
	if a.extUI != nil {
		a.extUI.BuildToolCard(req)
	}
}

func (a *app) isBuiltinNativeToolCard(req stateplugins.ToolCardReq) bool {
	if chattools.MatchPreviewToolCard(req, a.nativeWeb.Tools() != nil && a.nativeWeb.Tools().PreviewEnabled()) {
		return true
	}
	if spawncards.MatchToolCard(req, a.nativeCollab.IsModuleEnabled(collabspawnsession.ModuleID)) {
		return true
	}
	if a.nativeCollab.IsModuleEnabled(collabsidechat.ModuleID) && sidechatcards.MatchToolCard(req) {
		return true
	}
	return a.nativeCollab.IsModuleEnabled(subagent.ModuleID) && collabdata.MatchesTaskCardTool(req.ToolName)
}

func (a *app) isLiveChatToolCard(req stateplugins.ToolCardReq) bool {
	return !a.isBuiltinNativeToolCard(req) && a.extUI != nil && a.extUI.IsLiveToolCard(req)
}

func (a *app) syncLiveChatToolCard(req stateplugins.ToolCardReq) bool {
	return !a.isBuiltinNativeToolCard(req) && a.extUI != nil && a.extUI.SyncToolCard(req)
}
