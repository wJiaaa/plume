// wire_panel.go 在壳层装配右侧面板垂直业务域（files/preview/git/plan/terminal/frame）的局部 Host 结构体与计划面板回调。
package shell

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	chattools "plume/internal/app/chat/tools"
	deskbridge "plume/internal/app/desktop/bridge"
	panelctrl "plume/internal/app/desktop/bridge/web/panelctrl"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskwin "plume/internal/app/desktop/windows"
	panelbrowser "plume/internal/app/panel/browser"
	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	panelgit "plume/internal/app/panel/git"
	panelplan "plume/internal/app/panel/plan"
	panelpreview "plume/internal/app/panel/preview"
	panelterminal "plume/internal/app/panel/terminal"
	panelwebpreview "plume/internal/app/panel/webpreview"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/turnhost"
	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/browserdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/infra/redact"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/tokens/theme"
)

func (a *app) wirePanelHosts() {
	s := &a.App
	s.Host.HasActiveTerminals = func() bool { return panelterminal.HasAnyLiveTerminal(&a.panels.terminal) }
	editorTheme, replyMdTheme := bind2R(s, chatmd.PlumeEditorTheme), bind1R(s, chatmd.PreviewMarkdownTheme)
	docMdTheme := bind1R(s, chatmd.DocumentMarkdownTheme)
	docMdOpts := bind4H(s, &a.chat.markdown, chatmd.ConfigureDocumentMarkdownOptions)

	a.panels.files = panelfiles.Host{
		CurrentScope:         bind0R(s, sidebarproj.CurrentScope),
		OpenFilePreview:      a.openFilePreview,
		PromoteChatWorkspace: func(sid, dir string) { sidebarproj.PromoteChatWorkspace(s, &a.sidebar.projects, sid, dir) },
		RefreshGitStatusFor:  bind2(s, sidebarproj.RefreshGitStatusFor),
		NotifyPopoutWindows:  a.notifyPopoutWindows,
	}
	a.panels.preview = panelpreview.Host{
		AddFileQuote:                     a.sessions.AddFileQuote,
		ConfigureDocumentMarkdownOptions: docMdOpts,
		HasAnyOverlayOpen:                a.watchAnyOverlayOpen,
		HasModalBackdropOpen:             a.watchModalBackdropOpen,
		OpenURL:                          a.actions.OpenURL,
		PlumeEditorTheme:                 editorTheme,
		ReplyMarkdownTheme:               replyMdTheme,
		RequestDeliveryUndo:              func(sid, cwd, tk, sp string, ids []string) { turnhost.RequestDeliveryUndo(s, sid, cwd, tk, sp, ids) },
		NotifyPopoutWindows:              a.notifyPopoutWindows,
		MatchDocumentViewer: func(req stateplugins.DocumentViewerReq) bool {
			return a.extUI != nil && a.extUI.MatchDocumentViewer(req)
		},
		BuildDocumentViewer: func(req stateplugins.DocumentViewerReq) bool {
			return a.extUI != nil && a.extUI.BuildDocumentViewer(req)
		},
		CleanupDocumentViewer: func(viewerID string) {
			if a.extUI != nil {
				a.extUI.CleanupDocumentViewer(viewerID)
			}
		},
	}
	a.panels.git = panelgit.Host{
		AppendComposerPrompt:        a.sessions.AppendComposerPrompt,
		CreateAndSwitchGitBranch:    func(cwd, target string) { sidebarproj.CreateAndSwitchGitBranch(s, &a.sidebar.projects, cwd, target) },
		CreateTurnModel:             bind1R(s, setproviders.CreateTurnModel),
		LoadBranchesFor:             func(cwd string) { sidebarproj.LoadBranchesFor(s, &a.sidebar.projects, cwd) },
		OpenFilePreview:             a.openFilePreview,
		PlumeEditorTheme:            editorTheme,
		RefreshGitStatusFor:         bind2(s, sidebarproj.RefreshGitStatusFor),
		ResolveComposerModelPricing: bind1HR(s, &a.settings.providers, setproviders.ResolveComposerModelPricing),
		RunOneshotText:              a.turns.RunOneshotText,
		SendDiffCommentsToAgent: func(sessionID, prompt string, fromPopout bool) {
			if fromPopout && s.Host.FocusMainWindow != nil {
				s.Host.FocusMainWindow()
			}
			_ = a.turns.SendDiffCommentsToSession(sessionID, prompt)
		},
		SwitchGitBranch:     func(cwd, target string) { sidebarproj.SwitchGitBranch(s, &a.sidebar.projects, cwd, target) },
		NotifyPopoutWindows: a.notifyPopoutWindows,
	}
	a.panels.plan = panelplan.Host{
		ConfigureDocumentMarkdownOptions: docMdOpts,
		DocumentMarkdownTheme:            docMdTheme,
		PlumeEditorTheme:                 editorTheme,
		ReplyMarkdownTheme:               replyMdTheme,
		NotifyPopoutWindows:              a.notifyPopoutWindows,
	}
	a.wirePlanPanelCallbacks(&a.panels.plan, a.openFilePreview)
	a.panels.terminal = panelterminal.Host{
		NewTerminal:           terminal.New,
		FocusPreviewPanel:     func() { panelpreview.FocusPreviewPanel(s, &a.panels.preview) },
		HasBlockingNavModal:   bind2HR(s, &a.desktop.bridge, deskbridge.HasBlockingNavModal),
		OpenFilePreviewAtLine: a.openFilePreviewAtLine,
		OpenURL:               a.actions.OpenURL,
		ToggleSidebarClean:    bind0(s, deskbridge.ToggleSidebarClean),
		NotifyPopoutWindows:   a.notifyPopoutWindows,
		RunInTerminal: func(req stateplugins.TerminalRunReq, onFallback func(), onError func(error)) bool {
			if a.extUI == nil {
				return false
			}
			return a.extUI.RunInTerminal(req, onFallback, onError)
		},
	}
	a.panels.frame = panelframe.Host{
		Browser: &a.panels.browser, Files: &a.panels.files, Git: &a.panels.git, Plan: &a.panels.plan,
		Preview: &a.panels.preview, SideChat: &a.panels.sidechat, Subagents: &a.panels.subagents,
		Terminal: &a.panels.terminal, WebPreview: &a.panels.webpreview,
		PluginSlotsHost: a.panelFramePluginSlots(),
		ClosePopoutWindowByTabID: func(tabID int, disposeTab bool) {
			deskwin.ClosePanelWindowByTabID(s, &a.desktop.windows, tabID, disposeTab)
		},
		FocusPopoutWindowByTabID: func(tabID int) bool { return deskwin.FocusPanelWindowByTabID(&a.desktop.windows, tabID) },
		PopoutPanelTab:           func(id int) { deskwin.PopoutPanelTab(s, &a.desktop.windows, id) },
		OnPopoutSessionAdopted:   func(oldSID, newSID string) { deskwin.UpdatePopoutSessionOwner(&a.desktop.windows, oldSID, newSID) },
		SyncStageGeometry:        a.syncStageGeometryForCurrentSession,
		OnPanelTabMountSeq:       a.onPanelTabMountSeq,
		SessionActions:           a.sessions, StopSession: a.turns.StopSession,
		OpenURL: a.actions.OpenURL, OpenFilePreview: a.openFilePreview,
		OpenPlanPanel:      a.openPlanPanel,
		OpenImagesLightbox: func(imgs []llm.Content, idx int) { deskoverlays.OpenContentImagesLightbox(s, imgs, idx) },
		OpenPluginMarket: func() {
			s.LeavePluginRailPage()
			s.OpenPluginMarket()
			s.SidebarSignals().BumpShortcuts()
		},
		OpenRailPage:            a.actions.OpenRailPage,
		CollectStartPanePlugins: a.actions.CollectStartPanePlugins,
		OpenSubagentTask:        a.collab.OpenSubagentTask,
		OpenSideChatSession:     a.collab.OpenSideChatSession,
		OpenPluginSlot:          a.actions.OpenPluginSlot,
		HasModalBackdropOpen:    a.hasModalBackdropOpen,
		AttachFilePaths:         a.sessions.AttachFilePathsFor,
	}
	a.panelCtrl = panelframe.NewController(s, &a.panels.frame)
	a.wireNativeCollabPanelHosts()
}

func (a *app) wirePlanPanelCallbacks(h *panelplan.Host, openPreview func(string)) {
	s, carryOn := &a.App, func(sid, p string) {
		if a.turns != nil {
			a.turns.CarryOnSession(sid, p)
		}
	}
	h.OnOpenFile = func(path string) { openPreview(panelplan.ResolveFilePath(s, h, path)) }
	h.OnRetryStep = func(id string) {
		turnhost.TriggerPlanStepAction(s, panelplan.ResolveSessionID(s, h), id, false, carryOn)
	}
	h.OnSkipStep = func(id string) {
		turnhost.TriggerPlanStepAction(s, panelplan.ResolveSessionID(s, h), id, true, carryOn)
	}
	h.OnKeepPlanning = func() { turnhost.TriggerPlanDecision(s, &a.turnHost, panelplan.ResolveSessionID(s, h), false) }
	h.OnApprovePlan = func() { turnhost.TriggerPlanDecision(s, &a.turnHost, panelplan.ResolveSessionID(s, h), true) }
	h.OnOpenTask = a.collab.OpenSubagentTask
}

func (a *app) wireNativeWebPanelHosts() {
	persistBrowser := a.panels.browser.OnPersistNeeded
	a.panels.browser = a.buildBrowserPanelHost()
	if persistBrowser != nil {
		a.panels.browser.OnPersistNeeded = persistBrowser
	}
	persistPreview := a.panels.webpreview.OnPersistNeeded
	a.panels.webpreview = a.buildWebPreviewPanelHost()
	if persistPreview != nil {
		a.panels.webpreview.OnPersistNeeded = persistPreview
	}
	a.panels.frame.OpenBrowserOmnibox = func(sid, cwd, raw string) {
		if a.webPanelCtrl == nil || !a.webPanelCtrl.BrowserEnabled() {
			return
		}
		a.webPanelCtrl.OpenBrowserPanel(sid)
		if strings.TrimSpace(raw) == "" {
			return
		}
		a.RT.Spawn(func() {
			_, _ = a.webPanelCtrl.OpenURL(a.lifecycleCtx(), sid, "", raw, cwd, false)
		})
	}
	a.panels.frame.FocusBrowserTab = func(sid, surfaceID, webTabID string) bool {
		if a.webPanelCtrl == nil || !a.webPanelCtrl.BrowserEnabled() {
			return false
		}
		svc := a.ensureWebService()
		if svc != nil && strings.TrimSpace(webTabID) != "" {
			poolSID, _ := panelctrl.ResolveBrowserWorkspacePool(a.RT.Data.Store, sid)
			_, _ = svc.BrowserManager().SwitchTab(poolSID, webTabID, false)
		}
		a.webPanelCtrl.OpenBrowserPanelForSurface(sid, surfaceID)
		return true
	}
	a.panels.frame.OpenPreviewArtifact = func(sid, snapID string) {
		if a.webPanelCtrl == nil || !a.webPanelCtrl.PreviewEnabled() {
			return
		}
		a.openNativeWebPreviewPanel(sid, snapID)
	}
}

func (a *app) resolveBrowserTabSessionID(tabID int) string {
	if a.panelCtrl != nil {
		if ref, ok := a.panelCtrl.TabByID(tabID); ok && strings.TrimSpace(ref.Owner.SessionID) != "" {
			return strings.TrimSpace(ref.Owner.SessionID)
		}
	}
	return a.ActiveSessionID()
}

func (a *app) buildBrowserPanelHost() panelbrowser.Host {
	ctrl := a.webPanelCtrl
	h := panelbrowser.Host{
		InlineHeaderTabs: true,
		WatchLocal:       ctrl.WatchLocal,
		Snapshot: func(tabID int, sessionID string) panelbrowser.PanelSnapshot {
			return a.sampleBrowserPanelViewSnapshot(tabID, sessionID)
		},
		BuildViewportStack: func(tabID int, stageSize ui.Reader[ui.Size], activeWebTabID ui.Reader[string], suppressed ui.Reader[bool]) {
			popout := a.panelCtrl != nil && a.panelCtrl.HasPopoutTab(tabID)
			resolveSID := func() string { return a.resolveBrowserTabSessionID(tabID) }
			ctrl.BuildBrowserViewportStack(theme.Reader(), resolveSID, ctrl.BrowserSurfaceID(tabID), popout, stageSize, activeWebTabID, suppressed)
		},
		BuildViewport: func(tabID int, webTabID string) {
			popout := a.panelCtrl != nil && a.panelCtrl.HasPopoutTab(tabID)
			resolveSID := func() string { return a.resolveBrowserTabSessionID(tabID) }
			ctrl.BuildBrowserViewportStack(theme.Reader(), resolveSID, ctrl.BrowserSurfaceID(tabID), popout, ui.NewSignal(ui.Size{}), ui.NewSignal(webTabID), ui.NewSignal(false))
		},
		WebViewAvailable: func() bool { return a.ensureWebService() != nil },
		Focused:          func(int) bool { return a.hasAnyWindowFocused() },
		Favicon:          ctrl.BrowserTabFavicon,
		SyncMount: func(info panelbrowser.MountInfo) (bool, error) {
			surfID := ctrl.BrowserSurfaceID(info.TabID)
			_, _, _, newWV := a.panelCtrl.ResolveWebViewTarget(info.TabID, nil)
			ctrl.BindPanelTabSession(info.TabID, info.SessionID)
			ctrl.SyncSurfaceMount(surfID, info.TabID, info.MountSeq, info.WindowID, info.Popout, newWV, true)
			return false, nil
		},
		OnVisibilityChange: func(tabID int, shown bool) {
			ctrl.SetSurfaceVisible(a.resolveBrowserTabSessionID(tabID), ctrl.BrowserSurfaceID(tabID), tabID, shown)
		},
		UserPinnedTab: func(tabID int, sessionID string) bool {
			return ctrl.IsUserPinnedTab(ctrl.BrowserSurfaceID(tabID) + "|" + sessionID)
		},
		SetUserPinnedTab: func(tabID int, sessionID string, pinned bool) {
			ctrl.SetUserPinnedTab(ctrl.BrowserSurfaceID(tabID)+"|"+sessionID, pinned)
		},
		Navigate: func(_ int, sessionID, webTabID, op string) error {
			return ctrl.NavigateAction(a.lifecycleCtx(), sessionID, webTabID, op)
		},
		OpenFromOmnibox: func(tabID int, sessionID, cwd, input string, newTab bool) error {
			_, err := ctrl.OpenURL(a.lifecycleCtx(), sessionID, ctrl.BrowserSurfaceID(tabID), input, cwd, newTab)
			return err
		},
		SwitchTab: func(_ int, sessionID, webTabID string) error {
			svc := a.ensureWebService()
			if svc == nil {
				return errWebServiceClosed
			}
			poolSID, _ := panelctrl.ResolveBrowserWorkspacePool(a.RT.Data.Store, sessionID)
			_, err := svc.BrowserManager().SwitchTab(poolSID, webTabID, false)
			ctrl.NotifyLocal()
			return err
		},
		CloseTab: func(_ int, sessionID, webTabID string) error {
			svc := a.ensureWebService()
			if svc == nil {
				return errWebServiceClosed
			}
			poolSID, _ := panelctrl.ResolveBrowserWorkspacePool(a.RT.Data.Store, sessionID)
			err := svc.BrowserManager().CloseTab(poolSID, webTabID)
			ctrl.NotifyLocal()
			return err
		},
		WakeTab: func(_ int, sessionID, webTabID string) error {
			return ctrl.NavigateAction(a.lifecycleCtx(), sessionID, webTabID, "reload")
		},
		SetViewport: func(_ int, sessionID, webTabID string, vp browserdata.ViewportSpec) error {
			_, err := ctrl.UpdateViewport(a.lifecycleCtx(), sessionID, webTabID, vp)
			return err
		},
		OpenDevTools: func(_ int, sessionID, webTabID string) error {
			ctrl.ToggleDevTools(sessionID, webTabID)
			return nil
		},
		OpenExternal: func(rawURL string) error {
			return a.actions.DefaultOpenExternalURL(rawURL, "", true)
		},
		RecoverCrash: func(_ int, sessionID, webTabID string) error {
			ctrl.RecoverCrash(sessionID, webTabID)
			return nil
		},
		OnNewTab:    func(int, string) bool { return false },
		OnNewWindow: func(sessionID string) { ctrl.OpenNewBrowserPopoutWindow(sessionID) },
		StartPage:   a.buildBrowserStartPageHost(),
	}
	a.wireBrowserInspectAndSecurityHost(&h, ctrl)
	return h
}

func (a *app) wireBrowserInspectAndSecurityHost(h *panelbrowser.Host, ctrl *panelctrl.Controller) {
	h.ToggleInspect = func(tabID int, sessionID, webTabID string, active bool) error {
		if active {
			ctrl.StartInspect(sessionID, ctrl.BrowserSurfaceID(tabID), webTabID, 0)
		} else {
			ctrl.StopInspect(sessionID, webTabID)
		}
		return nil
	}
	h.SendInspect = func(_ int, sessionID, _ string, _ bool) error {
		capData := ctrl.InspectCapture(sessionID)
		if capData == nil {
			return nil
		}
		a.sessions.ApplyComposerDraft(sessionID, panelctrl.FormatInspectPrompt(capData), true, nil)
		ctrl.ClearInspectCapture(sessionID)
		return nil
	}
	h.DismissInspect = func(_ int, sessionID, _ string) error {
		ctrl.ClearInspectCapture(sessionID)
		return nil
	}
	h.ResolveApproval = func(sessionID, approvalID string, approved, always bool) error {
		a.resolveBrowserPanelApproval(sessionID, approvalID, approved, always)
		return nil
	}
	h.StopTakeover = func(sessionID string) error {
		if svc := a.ensureWebService(); svc != nil && svc.BrowserManager() != nil {
			poolSID, _ := panelctrl.ResolveBrowserWorkspacePool(a.RT.Data.Store, sessionID)
			svc.BrowserManager().ReleaseAgentLock(poolSID, "user_stopped")
		}
		if a.webTools != nil {
			a.webTools.OnTurnStarted(sessionID)
		}
		a.turns.StopSession(sessionID)
		ctrl.NotifyLocal()
		return nil
	}
	h.TrustCert = func(sessionID, webTabID string) error {
		if pg := ctrl.SecurityPromptPage(sessionID, webTabID); pg != nil {
			pg.TrustPendingCertAndReload()
		}
		ctrl.NotifyLocal()
		return nil
	}
	h.DismissCertErr = func(sessionID, webTabID string) {
		if pg := ctrl.SecurityPromptPage(sessionID, webTabID); pg != nil {
			pg.DismissPendingCertError()
		}
		ctrl.NotifyLocal()
	}
	h.SubmitAuth = func(sessionID, webTabID, username, password string) error {
		if pg := ctrl.SecurityPromptPage(sessionID, webTabID); pg != nil {
			pg.SubmitAuthAndReload(username, password)
		}
		ctrl.NotifyLocal()
		return nil
	}
	h.DismissAuth = func(sessionID, webTabID string) {
		if pg := ctrl.SecurityPromptPage(sessionID, webTabID); pg != nil {
			pg.DismissAuthPrompt()
		}
		ctrl.NotifyLocal()
	}
	h.GrantPermission = func(sessionID, webTabID string, reload bool) error {
		if pg := ctrl.SecurityPromptPage(sessionID, webTabID); pg != nil {
			pg.GrantPendingPermission(reload)
		}
		ctrl.NotifyLocal()
		return nil
	}
	h.DenyPermission = func(sessionID, webTabID string) {
		if pg := ctrl.SecurityPromptPage(sessionID, webTabID); pg != nil {
			pg.DenyPendingPermission()
		}
		ctrl.NotifyLocal()
	}
}

func (a *app) sampleBrowserPanelViewSnapshot(tabID int, sessionID string) panelbrowser.PanelSnapshot {
	if a.webPanelCtrl == nil {
		return panelbrowser.PanelSnapshot{SessionID: sessionID}
	}
	snap := a.webPanelCtrl.SampleBrowserSnapshot(sessionID, a.webPanelCtrl.BrowserSurfaceID(tabID))
	tabs := make([]panelbrowser.WebTab, len(snap.Tabs))
	for i, t := range snap.Tabs {
		tabs[i] = t.TabInfo
	}
	var approvals []panelbrowser.Approval
	if a.webTools != nil {
		for _, ap := range a.webTools.PendingApprovals(snap.SessionID) {
			approvals = append(approvals, panelbrowser.Approval{
				ID: ap.ApprovalID, Kind: ap.Kind, Title: ap.Title, Summary: ap.Summary,
				Origin: ap.Origin, AllowAlways: ap.AllowAlways,
			})
		}
	}
	out := panelbrowser.PanelSnapshot{
		SessionID: snap.SessionID, CWD: ui.Untrack(func() string { return a.SessionCWD(snap.SessionID) }),
		Tabs: tabs, ActiveTabID: snap.ActiveTabID,
		AgentLock: snap.AgentLock, ActiveTabLock: snap.ActiveTabLock,
		ActiveAgentCount: snap.ActiveAgentCount, Approvals: approvals,
		InspectActive: snap.InspectActive, Inspect: snap.InspectCapture,
		Crashed: snap.Crashed, LoadErr: snap.LoadErr, LoadErrURL: snap.LoadErrURL,
		RedirectLoopBlocked: snap.RedirectLoopBlocked, HasLiveWebView: snap.HasLiveWebView,
		CertErr: snap.CertErr, AuthPrompt: snap.AuthPrompt, PermPrompt: snap.PermPrompt,
		Blurred: !a.hasAnyWindowFocused(),
	}
	if out.Inspect != nil && out.Inspect.TabID == "" {
		out.Inspect.TabID = snap.ActiveTabID
	}
	return out
}

func (a *app) resolveBrowserPanelApproval(sessionID, approvalID string, approved, always bool) {
	verdict := agent.VerdictDeny
	if approved {
		verdict = agent.VerdictAllowOnce
		if always {
			verdict = agent.VerdictAllowAlways
		}
	}
	chattools.ResolveApprovalWithHost(&a.App, &a.chat.tools, approvalID, agent.ApprovalDecision{
		Verdict: verdict,
		Source:  agent.SourceHuman,
	})
	if a.webTools != nil {
		a.webTools.ResolvePanelApproval(sessionID, approvalID, approved, always)
	}
	if a.webPanelCtrl != nil {
		a.webPanelCtrl.NotifyLocal()
	}
}

func (a *app) buildWebPreviewPanelHost() panelwebpreview.Host {
	ctrl := a.webPanelCtrl
	return panelwebpreview.Host{
		ListSnapshots: func(sessionID string) []panelwebpreview.Snapshot {
			raw := ctrl.PreviewList(sessionID)
			out := make([]panelwebpreview.Snapshot, 0, len(raw))
			for _, s := range raw {
				out = append(out, a.convertDeskPreviewSnapshot(s, sessionID))
			}
			return out
		},
		ActiveSnapshotID: func(sessionID string) string {
			snaps := ctrl.PreviewList(sessionID)
			if svc := ctrl.Service(); svc != nil {
				for i := len(snaps) - 1; i >= 0; i-- {
					if svc.PreviewHost().IsMovedToPanel(snaps[i].ID) {
						return snaps[i].ID
					}
				}
			}
			if len(snaps) > 0 {
				return snaps[len(snaps)-1].ID
			}
			return ""
		},
		WatchLocal: ctrl.WatchPreview,
		BuildViewport: func(snapshotID string) {
			ctrl.BuildPreviewViewport(string(state.PanelWebPreview), snapshotID, 1, false)
		},
		WebViewAvailable: func() bool { return a.ensureWebService() != nil },
		HasLiveHandle:    ctrl.PreviewHasLiveHandle,
		Focused:          a.hasAnyWindowFocused,
		Poster:           ctrl.PreviewPosterBitmap,
		MarkGesture:      ctrl.PreviewMarkUserGesture,
		SyncMount: func(info panelwebpreview.MountInfo) (bool, error) {
			_, _, _, newWV := a.panelCtrl.ResolveWebViewTarget(info.TabID, nil)
			ctrl.SyncSurfaceMount(string(state.PanelWebPreview), info.TabID, 1, info.WindowID, info.Popout, newWV, false)
			return false, nil
		},
		ActivateInPanel: func(sessionID, snapshotID string) error {
			return ctrl.PreviewMoveToPanel(a.lifecycleCtx(), sessionID, string(state.PanelWebPreview), snapshotID)
		},
		SelectSnapshot: func(sessionID, snapshotID string) error {
			return ctrl.PreviewMoveToPanel(a.lifecycleCtx(), sessionID, string(state.PanelWebPreview), snapshotID)
		},
		Reload: func(sessionID, snapshotID string) error {
			return ctrl.PreviewReload(a.lifecycleCtx(), sessionID, string(state.PanelWebPreview), snapshotID)
		},
		ReturnToChat: func(_, snapshotID string) error {
			ctrl.PreviewReturnFromPanel(snapshotID)
			return nil
		},
		CloseSnapshot: func(_, snapshotID string) error {
			return ctrl.PreviewClose(snapshotID)
		},
		CopyFullPage: func(_, snapshotID string) error {
			_, err := ctrl.PreviewCaptureFullPage(a.lifecycleCtx(), snapshotID, true)
			return err
		},
		ApplyTweaks: func(_, snapshotID string, values map[string]any) error {
			return ctrl.PreviewUpdateTweaks(snapshotID, values)
		},
		ResetTweaks: func(_, snapshotID string, _ map[string]any) error {
			return ctrl.PreviewResetTweaks(snapshotID)
		},
		SendTweaks: func(_, snapshotID string, values map[string]any) error {
			raw, _ := json.Marshal(values)
			return ctrl.PreviewSendTweaks(a.lifecycleCtx(), snapshotID, string(raw))
		},
		NotifyToast: func(level, title, body string) {
			a.PushToast(ui.Toast{Title: title, Description: body, Type: level})
		},
	}
}

func resolveTSXTerminalFont(a *app, fontSize float32) terminal.Font {
	fam := strings.TrimSpace(ui.Untrack(a.ResolvedCodeFont))
	if fam == "" {
		fam = "monospace"
	}
	sz := fontSize
	if sz <= 0 {
		sz = ui.Untrack(a.Prefs.CodeFontSizeValue)
	}
	if sz <= 0 {
		sz = 13
	}
	return terminal.Font{Family: fam, Size: sz, LineHeight: 1.2}
}

func (a *app) bindTSXTerminal(extUI *pluginui.ExternalUIAdapter, pluginRT *pluginruntime.Runtime, addCleanup func(func())) {
	if a == nil || extUI == nil || pluginRT == nil {
		return
	}
	var streamThemes sync.Map
	themeKey := func(pluginID, streamID string) string { return pluginID + "\x00" + streamID }
	loadThemeJSON := func(pluginID, streamID string) string {
		if v, ok := streamThemes.Load(themeKey(pluginID, streamID)); ok {
			return v.(string)
		}
		return ""
	}
	pluginRT.SetOnTerminalStreamClosedCallback(func(pluginID, streamID string) {
		streamThemes.Delete(themeKey(pluginID, streamID))
		if a.pluginUIMgr != nil {
			a.pluginUIMgr.ReleaseTerminalRelay(pluginID, streamID)
		}
	})
	extUI.BindTSXTerminal(pluginui.TSXTerminalHooks{
		Build: func(pluginID, surfaceID, streamID string, fontSize float32) {
			mgr, tsMgr := a.pluginUIMgr, pluginRT.TerminalStreams()
			if mgr == nil || tsMgr == nil {
				return
			}
			pluginui.BuildNativeTSXTerminalView(pluginui.NativeTSXTerminalSpec{
				PluginID:  pluginID,
				StreamID:  streamID,
				Font:      resolveTSXTerminalFont(a, fontSize),
				LoadTheme: func() string { return loadThemeJSON(pluginID, streamID) },
				GetHosted: func() *terminal.Terminal { return mgr.GetHostedTerminal(pluginID, streamID) },
				OpenRelay: func() (io.ReadWriteCloser, bool) {
					conn, ok := tsMgr.LookupStream(pluginID, streamID)
					if !ok || conn == nil {
						return nil, false
					}
					return mgr.BorrowTerminalRelay(pluginID, streamID, conn), true
				},
				BindHosted:   func(t *terminal.Terminal) bool { return mgr.BindHostedTerminal(pluginID, streamID, t, nil) },
				ReleaseRelay: func() { mgr.ReleaseTerminalRelay(pluginID, streamID) },
				TrackFocus:   func(el ui.Element) { mgr.TrackTerminalFocus(surfaceID, el) },
			})
		},
		SetFont: func(pluginID, streamID string, fontSize float32) {
			if a.pluginUIMgr != nil {
				if curTerm := a.pluginUIMgr.GetHostedTerminal(pluginID, streamID); curTerm != nil {
					curTerm.SetFont(resolveTSXTerminalFont(a, fontSize))
				}
			}
		},
		SetTheme: func(pluginID, streamID, themeJSON string) {
			trimmed := strings.TrimSpace(themeJSON)
			if trimmed == "" {
				streamThemes.Delete(themeKey(pluginID, streamID))
			} else {
				streamThemes.Store(themeKey(pluginID, streamID), trimmed)
			}
			if a.pluginUIMgr != nil {
				if curTerm := a.pluginUIMgr.GetHostedTerminal(pluginID, streamID); curTerm != nil {
					nextTh := pluginui.BuildTSXTerminalTheme(nil, trimmed)
					curTerm.SetTheme(nextTh, nextTh)
				}
			}
		},
		CaptureTail: func(pluginID, streamID string, maxLines int) (string, error) {
			tsMgr := pluginRT.TerminalStreams()
			if tsMgr == nil {
				return "", errors.New("terminal stream manager unavailable")
			}
			// 强制验证 streamID 归属当前 pluginID，严禁跨插件读取其它终端输出。
			if _, ok := tsMgr.LookupStream(pluginID, streamID); !ok {
				return "", errors.New("terminal stream not found or access denied")
			}
			if a.pluginUIMgr == nil {
				return "", errors.New("terminal manager unavailable")
			}
			curTerm := a.pluginUIMgr.GetHostedTerminal(pluginID, streamID)
			if curTerm == nil {
				return "", nil
			}
			return redact.Text(trimTerminalTailLines(curTerm.Text(), maxLines)), nil
		},
	})
	if addCleanup != nil {
		addCleanup(func() {
			pluginRT.SetOnTerminalStreamClosedCallback(nil)
			extUI.BindTSXTerminal(pluginui.TSXTerminalHooks{})
		})
	}
}

func (a *app) tsxModelCatalog() pluginui.TSXModelCatalogSnapshot {
	if a == nil {
		return pluginui.TSXModelCatalogSnapshot{}
	}
	_ = a.ModelCatalogRev()
	_ = a.Prefs.Model()
	_ = a.Prefs.ThinkingEffort()
	defModel := ""
	if m, ok := a.ActiveModel(); ok {
		defModel = strings.TrimSpace(m.Id)
	}
	return pluginui.TSXModelCatalogSnapshot{
		Models:        state.ComposerModelPickerOptions(a.Models),
		DefaultModel:  defModel,
		DefaultEffort: strings.TrimSpace(a.Prefs.ThinkingEffort()),
	}
}
