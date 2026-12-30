// panels_wire.go 装配原生浏览器面板宿主、网页预览面板宿主、浏览器设置宿主与起始页薄绑。
package webbridge

import (
	"cmp"
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/desktop/bridge/web/chromesync"
	panelctrl "plume/internal/app/desktop/bridge/web/panelctrl"
	panelbrowser "plume/internal/app/panel/browser"
	panelframe "plume/internal/app/panel/frame"
	panelwebpreview "plume/internal/app/panel/webpreview"
	browserset "plume/internal/app/settings/dialog/browser"
	"plume/internal/app/state/kit/browserdata"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

// WirePanelHosts 作为浏览器与网页预览叶子 Host 的单一装配者一次性写入全部回调（含面板框架持久化回调）与帧面板跳转入口。
func (b *Bridge) WirePanelHosts(
	browserHost *panelbrowser.Host,
	previewHost *panelwebpreview.Host,
	frameHost *panelframe.Host,
) {
	b.browserHostRef = browserHost
	b.previewHostRef = previewHost
	var onPersist func(int)
	if fc := b.frameCtrl(); fc != nil {
		onPersist = fc.PersistTabFunc()
	}
	browserHost.Deps = b.BuildBrowserPanelDeps(onPersist)
	previewHost.Deps = b.BuildWebPreviewPanelDeps(onPersist)
	frameHost.OpenBrowserOmnibox = func(sid, cwd, raw string) {
		if b.panelCtrl == nil || !b.panelCtrl.BrowserEnabled() {
			return
		}
		b.panelCtrl.OpenBrowserPanel(sid)
		if strings.TrimSpace(raw) == "" {
			return
		}
		b.deps.App.RT.Spawn(func() {
			_, _ = b.panelCtrl.OpenURL(b.lifeCtx(), sid, "", raw, cwd, false)
		})
	}
	frameHost.FocusBrowserTab = func(sid, surfaceID, webTabID string) bool {
		if b.panelCtrl == nil || !b.panelCtrl.BrowserEnabled() {
			return false
		}
		svc := b.EnsureService()
		if svc != nil && strings.TrimSpace(webTabID) != "" {
			poolSID, _ := panelctrl.ResolveBrowserWorkspacePool(b.deps.App.RT.Data.Store, sid)
			_, _ = svc.BrowserManager().SwitchTab(poolSID, webTabID, false)
		}
		b.panelCtrl.OpenBrowserPanelForSurface(sid, surfaceID)
		return true
	}
	frameHost.OpenPreviewArtifact = func(sid, snapID string) {
		if b.panelCtrl == nil || !b.panelCtrl.PreviewEnabled() {
			return
		}
		b.OpenNativeWebPreviewPanel(sid, snapID)
	}
}

func (b *Bridge) onNewBlankTab(tabID int) {
	if b.browserHostRef != nil {
		panelbrowser.OpenNewBlankTab(b.browserHostRef, tabID)
	}
}

func (b *Bridge) resolveBrowserTabSessionID(tabID int) string {
	if fc := b.frameCtrl(); fc != nil {
		if ref, ok := fc.TabByID(tabID); ok && strings.TrimSpace(ref.Owner.SessionID) != "" {
			return strings.TrimSpace(ref.Owner.SessionID)
		}
	}
	return b.deps.App.ActiveSessionID()
}

// BuildBrowserPanelDeps 构造原生内置浏览器右侧面板宿主依赖。
func (b *Bridge) BuildBrowserPanelDeps(onPersist func(tabID int)) panelbrowser.Deps {
	ctrl := b.panelCtrl
	d := panelbrowser.Deps{
		InlineHeaderTabs: true,
		WatchLocal:       ctrl.WatchLocal,
		OnPersistNeeded:  onPersist,
		Snapshot: func(tabID int, sessionID string) panelbrowser.PanelSnapshot {
			return b.sampleBrowserPanelViewSnapshot(tabID, sessionID)
		},
		BuildViewportStack: func(tabID int, stageSize ui.Reader[ui.Size], activeWebTabID ui.Reader[string], suppressed ui.Reader[bool]) {
			fc := b.frameCtrl()
			popout := fc != nil && fc.HasPopoutTab(tabID)
			resolveSID := func() string { return b.resolveBrowserTabSessionID(tabID) }
			ctrl.BuildBrowserViewportStack(theme.Reader(), resolveSID, ctrl.BrowserSurfaceID(tabID), popout, stageSize, activeWebTabID, suppressed)
		},
		BuildViewport: func(tabID int, webTabID string) {
			fc := b.frameCtrl()
			popout := fc != nil && fc.HasPopoutTab(tabID)
			resolveSID := func() string { return b.resolveBrowserTabSessionID(tabID) }
			ctrl.BuildBrowserViewportStack(theme.Reader(), resolveSID, ctrl.BrowserSurfaceID(tabID), popout, ui.NewSignal(ui.Size{}), ui.NewSignal(webTabID), ui.NewSignal(false))
		},
		WebViewAvailable: func() bool { return b.EnsureService() != nil },
		Focused:          func(int) bool { return b.hasWindowFocused() },
		Favicon:          ctrl.BrowserTabFavicon,
		SyncMount: func(info panelbrowser.MountInfo) (bool, error) {
			fc := b.frameCtrl()
			if fc == nil {
				return false, panelctrl.ErrServiceClosed
			}
			surfID := ctrl.BrowserSurfaceID(info.TabID)
			_, _, _, newWV := fc.ResolveWebViewTarget(info.TabID, nil)
			ctrl.BindPanelTabSession(info.TabID, info.SessionID)
			ctrl.SyncSurfaceMount(surfID, info.TabID, info.MountSeq, info.WindowID, info.Popout, newWV, true)
			return false, nil
		},
		OnVisibilityChange: func(tabID int, shown bool) {
			ctrl.SetSurfaceVisible(b.resolveBrowserTabSessionID(tabID), ctrl.BrowserSurfaceID(tabID), tabID, shown)
		},
		UserPinnedTab: func(tabID int, _ string) bool {
			return ctrl.IsUserPinnedTab(ctrl.BrowserSurfaceID(tabID))
		},
		SetUserPinnedTab: func(tabID int, _ string, pinned bool) {
			ctrl.SetUserPinnedTab(ctrl.BrowserSurfaceID(tabID), pinned)
		},
		Navigate: func(_ int, sessionID, webTabID, op string, done func(error)) {
			ctrl.RunPageAction(func(ctx context.Context) error {
				return ctrl.NavigateAction(ctx, sessionID, webTabID, op)
			}, done)
		},
		OpenFromOmnibox: func(tabID int, sessionID, cwd, input string, newTab bool, done func(error)) {
			surfID := ctrl.BrowserSurfaceID(tabID)
			ctrl.RunPageAction(func(ctx context.Context) error {
				_, err := ctrl.OpenURL(ctx, sessionID, surfID, input, cwd, newTab)
				return err
			}, done)
		},
		SwitchTab: func(_ int, sessionID, webTabID string) error {
			svc := b.EnsureService()
			if svc == nil {
				return panelctrl.ErrServiceClosed
			}
			poolSID, _ := panelctrl.ResolveBrowserWorkspacePool(b.deps.App.RT.Data.Store, sessionID)
			_, err := svc.BrowserManager().SwitchTab(poolSID, webTabID, false)
			ctrl.NotifyLocal()
			return err
		},
		CloseTab: func(_ int, sessionID, webTabID string) error {
			svc := b.EnsureService()
			if svc == nil {
				return panelctrl.ErrServiceClosed
			}
			poolSID, _ := panelctrl.ResolveBrowserWorkspacePool(b.deps.App.RT.Data.Store, sessionID)
			err := svc.BrowserManager().CloseTab(poolSID, webTabID)
			ctrl.NotifyLocal()
			return err
		},
		WakeTab: func(_ int, sessionID, webTabID string, done func(error)) {
			ctrl.RunPageAction(func(ctx context.Context) error {
				return ctrl.NavigateAction(ctx, sessionID, webTabID, "reload")
			}, done)
		},
		SetViewport: func(_ int, sessionID, webTabID string, vp browserdata.ViewportSpec, done func(error)) {
			ctrl.RunPageAction(func(ctx context.Context) error {
				_, err := ctrl.UpdateViewport(ctx, sessionID, webTabID, vp)
				return err
			}, done)
		},
		OpenDevTools: func(_ int, sessionID, webTabID string) error {
			ctrl.ToggleDevTools(sessionID, webTabID)
			return nil
		},
		OpenExternal: func(rawURL string) error {
			if b.deps.OpenExternalURL == nil {
				return nil
			}
			return b.deps.OpenExternalURL(rawURL, "", true)
		},
		RecoverCrash: func(_ int, sessionID, webTabID string) error {
			ctrl.RecoverCrash(sessionID, webTabID)
			return nil
		},
		OnNewTab:    func(int, string) bool { return false },
		OnNewWindow: func(sessionID string) { ctrl.OpenNewBrowserPopoutWindow(sessionID) },
		StartPage:   b.BuildBrowserStartPageHost(),
	}
	b.wireBrowserInspectAndSecurityHost(&d, ctrl)
	return d
}

func (b *Bridge) wireBrowserInspectAndSecurityHost(h *panelbrowser.Deps, ctrl *panelctrl.Controller) {
	h.ToggleInspect = func(tabID int, sessionID, webTabID string, active bool) error {
		if active {
			ctrl.StartInspect(sessionID, ctrl.BrowserSurfaceID(tabID), webTabID, 0)
		} else {
			ctrl.StopInspect(sessionID, webTabID)
		}
		return nil
	}
	h.SendInspect = func(_ int, sessionID, webTabID string, captureScreenshot bool) error {
		capData := ctrl.InspectCapture(sessionID)
		if capData == nil {
			return nil
		}
		prompt := panelctrl.FormatInspectPrompt(capData)
		ctrl.ClearInspectCapture(sessionID)
		if !captureScreenshot {
			b.deps.Sessions.ApplyComposerDraft(sessionID, prompt, true, nil)
			return nil
		}
		targetTab := strings.TrimSpace(webTabID)
		if targetTab == "" {
			targetTab = strings.TrimSpace(capData.TabID)
		}
		dataDir := ""
		if b.deps.App != nil {
			dataDir = b.deps.App.DataDir
		}
		var attachPaths []string
		ctrl.RunPageAction(func(ctx context.Context) error {
			shot, err := ctrl.CaptureBrowserTabScreenshot(ctx, sessionID, targetTab)
			if err != nil || len(shot.PNG) == 0 {
				return err
			}
			_, absPath, err := llm.WriteMediaBlobAtomic(llm.MediaRoot(dataDir), ".png", shot.PNG)
			if err != nil {
				return err
			}
			attachPaths = []string{absPath}
			return nil
		}, func(err error) {
			if err != nil && b.deps.App != nil {
				b.deps.App.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			if b.deps.Sessions != nil {
				b.deps.Sessions.ApplyComposerDraft(sessionID, prompt, true, attachPaths)
			}
		})
		return nil
	}
	h.DismissInspect = func(_ int, sessionID, _ string) error {
		ctrl.ClearInspectCapture(sessionID)
		return nil
	}
	h.ResolveApproval = func(sessionID, approvalID string, approved, always bool) error {
		b.resolveBrowserPanelApproval(sessionID, approvalID, approved, always)
		return nil
	}
	h.StopTakeover = func(sessionID string) error {
		if svc := b.EnsureService(); svc != nil && svc.BrowserManager() != nil {
			poolSID, _ := panelctrl.ResolveBrowserWorkspacePool(b.deps.App.RT.Data.Store, sessionID)
			svc.BrowserManager().ReleaseAgentLock(poolSID, "user_stopped")
		}
		if b.tools != nil {
			b.tools.OnTurnStarted(sessionID)
		}
		b.deps.Turns.StopSession(sessionID)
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

func (b *Bridge) sampleBrowserPanelViewSnapshot(tabID int, sessionID string) panelbrowser.PanelSnapshot {
	if b.panelCtrl == nil {
		return panelbrowser.PanelSnapshot{SessionID: sessionID}
	}
	snap := b.panelCtrl.SampleBrowserSnapshot(sessionID, b.panelCtrl.BrowserSurfaceID(tabID))
	tabs := make([]panelbrowser.WebTab, len(snap.Tabs))
	for i, t := range snap.Tabs {
		tabs[i] = t.TabInfo
	}
	var approvals []panelbrowser.Approval
	if b.tools != nil {
		for _, ap := range b.tools.PendingApprovals(snap.SessionID) {
			approvals = append(approvals, panelbrowser.Approval{
				ID: ap.ApprovalID, Kind: ap.Kind, Title: ap.Title, Summary: ap.Summary,
				Origin: ap.Origin, AllowAlways: ap.AllowAlways,
			})
		}
	}
	out := panelbrowser.PanelSnapshot{
		SessionID: snap.SessionID, CWD: ui.Untrack(func() string { return b.deps.App.SessionCWD(snap.SessionID) }),
		Tabs: tabs, ActiveTabID: snap.ActiveTabID,
		AgentLock: snap.AgentLock, ActiveTabLock: snap.ActiveTabLock,
		ActiveAgentCount: snap.ActiveAgentCount, Approvals: approvals,
		InspectActive: snap.InspectActive, Inspect: snap.InspectCapture,
		Crashed: snap.Crashed, LoadErr: snap.LoadErr, LoadErrURL: snap.LoadErrURL,
		RedirectLoopBlocked: snap.RedirectLoopBlocked, HasLiveWebView: snap.HasLiveWebView,
		CertErr: snap.CertErr, AuthPrompt: snap.AuthPrompt, PermPrompt: snap.PermPrompt,
		Blurred: !b.hasWindowFocused(),
	}
	if out.Inspect != nil && out.Inspect.TabID == "" {
		out.Inspect.TabID = snap.ActiveTabID
	}
	return out
}

func (b *Bridge) resolveBrowserPanelApproval(sessionID, approvalID string, approved, always bool) {
	verdict := agent.VerdictDeny
	if approved {
		verdict = agent.VerdictAllowOnce
		if always {
			verdict = agent.VerdictAllowAlways
		}
	}
	if b.deps.ChatTools != nil {
		chattools.ResolveApprovalWithHost(b.deps.App, b.deps.ChatTools, approvalID, agent.ApprovalDecision{
			Verdict: verdict,
			Source:  agent.SourceHuman,
		})
	}
	if b.tools != nil {
		b.tools.ResolvePanelApproval(sessionID, approvalID, approved, always)
	}
	if b.panelCtrl != nil {
		b.panelCtrl.NotifyLocal()
	}
}

// BuildWebPreviewPanelDeps 构造原生交互网页预览右侧面板宿主依赖。
func (b *Bridge) BuildWebPreviewPanelDeps(onPersist func(tabID int)) panelwebpreview.Deps {
	ctrl := b.panelCtrl
	tabForSnap := func(snapshotID string) int {
		if b.previewHostRef == nil {
			return 0
		}
		return b.previewHostRef.TabShowing(snapshotID)
	}
	return panelwebpreview.Deps{
		OnPersistNeeded: onPersist,
		ListSnapshots: func(sessionID string) []panelwebpreview.Snapshot {
			raw := ctrl.PreviewList(sessionID)
			out := make([]panelwebpreview.Snapshot, 0, len(raw))
			for _, s := range raw {
				out = append(out, b.ConvertDeskPreviewSnapshot(s, sessionID))
			}
			return out
		},
		WatchLocal: ctrl.WatchPreview,
		WatchTheme: ctrl.WatchPageTheme,
		BuildViewport: func(snapshotID string) {
			tabID := tabForSnap(snapshotID)
			popout := false
			if fc := b.frameCtrl(); fc != nil && tabID > 0 {
				if ref, ok := fc.TabByID(tabID); ok {
					popout = statewf.IsPopoutWindow(ref.Owner.WindowID)
				}
			}
			ctrl.BuildPreviewViewport(ctrl.PreviewSurfaceID(tabID), snapshotID, 0, popout)
		},
		WebViewAvailable: func() bool { return b.EnsureService() != nil },
		HasLiveHandle:    ctrl.PreviewHasLiveHandle,
		Poster:           ctrl.PreviewPosterBitmap,
		MarkGesture:      ctrl.PreviewMarkUserGesture,
		SyncMount: func(info panelwebpreview.MountInfo) {
			fc := b.frameCtrl()
			if fc == nil {
				return
			}
			_, _, _, newWV := fc.ResolveWebViewTarget(info.TabID, nil)
			ctrl.SyncSurfaceMount(ctrl.PreviewSurfaceID(info.TabID), info.TabID, 1, info.WindowID, info.Popout, newWV, false)
		},
		Activate: func(sessionID, snapshotID string, done func(error)) {
			sid := cmp.Or(strings.TrimSpace(sessionID), b.activeSessionID())
			surfID := ctrl.PreviewSurfaceID(tabForSnap(snapshotID))
			ctrl.RunPageAction(func(ctx context.Context) error {
				return ctrl.PreviewMoveToPanel(ctx, sid, surfID, snapshotID)
			}, done)
		},
		Reload: func(sessionID, snapshotID string, done func(error)) {
			sid := cmp.Or(strings.TrimSpace(sessionID), b.activeSessionID())
			surfID := ctrl.PreviewSurfaceID(tabForSnap(snapshotID))
			ctrl.RunPageAction(func(ctx context.Context) error {
				return ctrl.PreviewReload(ctx, sid, surfID, snapshotID)
			}, done)
		},
		ReturnToChat: b.returnWebPageToChat,
	}
}

// returnWebPageToChat 把侧栏里的网页放回对话；会先留下静态画面，放在后台做。
func (b *Bridge) returnWebPageToChat(snapshotID string) {
	if ctrl := b.panelCtrl; ctrl != nil && strings.TrimSpace(snapshotID) != "" {
		ctrl.RunPageAction(func(context.Context) error {
			ctrl.PreviewReturnFromPanel(snapshotID)
			return nil
		}, nil)
	}
}

func (b *Bridge) buildBrowserSettingsSnapshot(svc *deskweb.Service, includeProfiles bool) browserset.Snapshot {
	if svc == nil {
		return browserset.Snapshot{Settings: browserdata.DefaultBrowserSettings()}
	}
	st := svc.ChromeSyncer().Status()
	var lastSyncUnix int64
	if !st.LastSyncAt.IsZero() {
		lastSyncUnix = st.LastSyncAt.Unix()
	}
	syncView := &browserset.ChromeSyncStatus{
		Supported:      st.Supported,
		Enabled:        st.Enabled,
		NeedsFDA:       st.NeedsFDA,
		Paused:         st.Paused,
		SyncedCount:    st.SyncedCount,
		LastSyncAtUnix: lastSyncUnix,
		ActiveProfile:  st.ActiveProfile,
		LastErrMessage: st.LastErrMessage,
	}
	var profiles []browserset.ChromeProfile
	if includeProfiles {
		if list, err := chromesync.ListChromeProfiles(); err == nil {
			profiles = make([]browserset.ChromeProfile, 0, len(list))
			for _, p := range list {
				profiles = append(profiles, browserset.ChromeProfile{
					Dir:         p.Dir,
					DisplayName: p.DisplayName,
					Active:      p.Active,
					HasCookies:  strings.TrimSpace(p.CookiesPath) != "",
				})
			}
		}
	}
	return browserset.Snapshot{
		Settings:       svc.BrowserSettings().Get().Normalize(),
		ChromeProfiles: profiles,
		ChromeSync:     syncView,
	}
}

// BuildBrowserSettingsHost 构造「设置 › 浏览器」宿主，并同步 Chrome 同步状态与搜索执行器。
func (b *Bridge) BuildBrowserSettingsHost() browserset.Host {
	return browserset.Host{
		WatchSettingsRev: b.WatchSettingsRev,
		LoadSnapshot: func(_ context.Context) (browserset.Snapshot, error) {
			return b.buildBrowserSettingsSnapshot(b.EnsureService(), true), nil
		},
		SaveSettings: func(_ context.Context, next browserdata.BrowserSettings) (browserset.Snapshot, error) {
			svc := b.EnsureService()
			if svc == nil {
				return browserset.Snapshot{}, panelctrl.ErrServiceClosed
			}
			norm := next.Normalize()
			updated, err := svc.BrowserSettings().Update(func(cur *browserdata.BrowserSettings) {
				*cur = norm
			})
			if err != nil {
				return browserset.Snapshot{}, err
			}
			if !updated.ChromeCookieSync || updated.ChromeSyncConfirmed {
				apply := svc.ChromeSyncer().RequestConfiguration(updated.ChromeCookieSync, updated.ChromeProfile)
				if b.deps.App.RT != nil {
					b.deps.App.RT.Spawn(func() { _ = apply(b.lifeCtx()) })
				}
			}
			b.SyncSearchRunner()
			return b.buildBrowserSettingsSnapshot(svc, false), nil
		},
		ListProfiles: func(_ context.Context) (browserset.Snapshot, error) {
			return b.buildBrowserSettingsSnapshot(b.EnsureService(), true), nil
		},
		SyncChromeNow: func(ctx context.Context) (browserset.Snapshot, error) {
			svc := b.EnsureService()
			if svc == nil {
				return browserset.Snapshot{}, panelctrl.ErrServiceClosed
			}
			cur := svc.BrowserSettings().Get()
			if err := svc.ChromeSyncer().RetryOrSync(ctx, svc.LifeCtx(), cur.ChromeCookieSync, cur.ChromeProfile); err != nil {
				return browserset.Snapshot{}, err
			}
			return b.buildBrowserSettingsSnapshot(svc, false), nil
		},
		ClearSiteData: func(_ context.Context) (browserset.Snapshot, error) {
			svc := b.EnsureService()
			if svc == nil {
				return browserset.Snapshot{}, panelctrl.ErrServiceClosed
			}
			if err := svc.ChromeSyncer().ClearSynced(); err != nil {
				return browserset.Snapshot{}, err
			}
			if drv, ok := svc.PageDriver().(interface{ ClearSiteData() error }); ok {
				if err := drv.ClearSiteData(); err != nil {
					return browserset.Snapshot{}, err
				}
			}
			return b.buildBrowserSettingsSnapshot(svc, false), nil
		},
		OpenURL: func(rawURL string) error {
			if b.deps.OpenExternalURL == nil {
				return nil
			}
			return b.deps.OpenExternalURL(rawURL, "", true)
		},
		OnMutated: func() {
			if b.panelCtrl != nil {
				b.panelCtrl.NotifyLocal()
			}
			b.BumpSettingsRev()
		},
	}
}

// BuildBrowserStartPageHost 构造内置浏览器新标签起始页宿主回调集。
func (b *Bridge) BuildBrowserStartPageHost() *panelbrowser.StartPageHost {
	ctrl := b.panelCtrl
	return &panelbrowser.StartPageHost{
		Settings: ctrl.StartPageSettings,
		WatchSettings: func(c *ui.Context, fn func()) func() {
			if ctrl == nil {
				return nil
			}
			return ctrl.WatchLocal(c, fn)
		},
		SaveApp:             ctrl.SaveStartPageApp,
		DeleteApp:           ctrl.DeleteStartPageApp,
		ReorderApps:         ctrl.ReorderStartPageApps,
		ToggleFavorite:      ctrl.ToggleStartPageFavorite,
		SetSearchEngine:     ctrl.SetStartPageSearchEngine,
		AddSearchEngine:     ctrl.AddStartPageSearchEngine,
		RemoveSearchEngine:  ctrl.RemoveStartPageSearchEngine,
		UpdateBackground:    ctrl.UpdateStartPageBackground,
		ResetBackground:     ctrl.ResetStartPageBackground,
		PickAndSaveImage:    ctrl.PickAndSaveStartPageImage,
		FetchFavicon:        ctrl.FetchStartPageFavicon,
		ResolveBgBitmap:     ctrl.ResolveStartPageBgBitmap,
		PresetPreviewBitmap: ctrl.PresetStartPageBitmap,
		LoadIconBitmap:      ctrl.LoadStartPageIconBitmap,
		NotifyToast: func(text string, isErr bool) {
			kind := "info"
			if isErr {
				kind = "error"
			}
			b.deps.App.PushToast(ui.Toast{Title: text, Type: kind})
		},
		OnEngineChanged: b.SyncSearchRunner,
	}
}
