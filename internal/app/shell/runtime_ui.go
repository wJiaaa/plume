// runtime_ui.go 负责插件面渲染遮挡同步、浮层态判断、主窗焦点刷新、采屏宿主初始化与生命周期事件转发。
package shell

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskbridge "plume/internal/app/desktop/bridge"
	deskupdater "plume/internal/app/desktop/updater"
	deskwin "plume/internal/app/desktop/windows"
	panelframe "plume/internal/app/panel/frame"
	panelpreview "plume/internal/app/panel/preview"
	setdialog "plume/internal/app/settings/dialog"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/screenhost"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/redact"
	pluginruntime "plume/internal/plugin/runtime"
)

func (a *app) bindMountedMainDispatch(c *ui.Context) {
	if win := a.mainWin.Load(); win != nil {
		// 主窗视图已挂载且 native 就绪：将异步 UI 派发升级为 c.Post，仅唤醒真正变化信号的引擎，
		// 卸载时自动回退 win.Update 防止关窗期 CallUI 挂死。
		a.RT.BindDispatch(c.Post)
		ui.OnCleanup(func() { a.RT.BindDispatch(win.Update) })
	}
}

func (a *app) syncPluginUIFrame(modals deskbridge.MainModalState) {
	if a.pluginUIMgr == nil {
		return
	}
	a.pluginUIMgr.SyncTheme()
	// 仅在真正阻塞键盘焦点的模态（HasBackdrop）打开时让外部 HTML 插件页/面板退出 placement；
	// 侧栏右键菜单、下拉菜单与自动补全不再触发插件网页闪白，且 SlotSettings 继续豁免自身设置弹窗遮挡。
	secondaryAboveSettings := modals.OccludesSettingsWebView()
	a.pluginUIMgr.SetOcclusionState(secondaryAboveSettings, modals.Settings, secondaryAboveSettings)
}

func (a *app) watchMainNonSettingsOverlayOpen() bool {
	mainWin := a.MainWindow()
	if mainWin.WatchAnyPanePopoverOpen() || mainWin.WatchNotifyOpen() {
		return true
	}
	_ = a.UpdRev()
	if deskupdater.IsHeaderUpdatePopoverOpen(&a.App) {
		return true
	}
	sb := a.SidebarSignals()
	if _ = sb.WatchMenus(); a.hasMainSidebarMenuOpen() {
		return true
	}
	if _ = sb.WatchShortcuts(); a.SessionList.Shortcuts.HasOverlay() {
		return true
	}
	_ = a.Workspace.WatchProjectPickerRev()
	if a.Workspace.ProjectPickerOpen && (a.Workspace.ProjectPickerWindowID == "" || a.Workspace.ProjectPickerWindowID == state.MainWindowID) {
		return true
	}
	_ = a.Workspace.WatchBranchMenuRev()
	if a.Workspace.BranchMenuOpen && (a.Workspace.BranchMenuWindowID == "" || a.Workspace.BranchMenuWindowID == state.MainWindowID) {
		return true
	}
	_ = a.PluginsSignals().WatchUIMount()
	if a.extUI.HasFooterPopoverOpen() || (mainWin.ActivePluginRailPage != "" && a.extUI.HasRailPageOverlay(mainWin.ActivePluginRailPage)) {
		return true
	}
	pSig := a.PanelSignals()
	_ = pSig.WatchPanelModal()
	_ = pSig.WatchFrame()
	if a.panelCtrl.HasStartPaneMenuOpen() || a.hasOpenPreviewTreePopover() {
		return true
	}
	cs := a.Composer.ComposerSignals()
	if _ = cs.WatchDraftRev(); a.Composer.QuotePreviewID != "" || a.Composer.PastePreviewID != "" {
		return true
	}
	if _ = cs.WatchAutocompleteRev(); a.Composer.Ac.Open {
		return true
	}
	if _ = mainWin.EnvCard.Version(); mainWin.EnvCard.HasOpenMenu() || mainWin.EnvCard.OverlayOpen {
		return true
	}
	if _ = mainWin.EnvRuntime.Version(); mainWin.EnvRuntime.HasOpenMenu() {
		return true
	}
	if _ = a.AgentRuntime.Workflow.WatchPlanModeRev(); a.AgentRuntime.Workflow.HasOpenPopover() {
		return true
	}
	return false
}

func (a *app) hasMainSidebarMenuOpen() bool {
	menuInMain := a.SessionList.Menu != nil && (a.SessionList.Menu.WindowID == "" || a.SessionList.Menu.WindowID == state.MainWindowID)
	return menuInMain || a.Workspace.ProjectMenu != nil || a.SessionList.Groups.Menu != nil || a.SessionList.ProjectSortMenuOpen
}

func (a *app) hasOpenPreviewTreePopover() bool {
	if !a.panelCtrl.IsPanelOpen() {
		return false
	}
	ref, ok := a.panelCtrl.ActiveTab()
	return ok && ref.Kind == string(statewf.PanelPreview) && panelpreview.HasOpenTreePopover(&a.panels.preview, ref.ID)
}

func (a *app) watchAnyOverlayOpen() bool {
	return a.watchModalBackdropOpen() || a.watchMainNonSettingsOverlayOpen()
}

func (a *app) hasAnyOverlayOpen() bool {
	return ui.Untrack(a.watchAnyOverlayOpen)
}

// onMainWindowFocused 在主窗口重获焦点时失效外部命令缓存、刷新当前项目配置，并在命令/常规设置页打开时立即重扫磁盘。
func (a *app) onMainWindowFocused() {
	a.Composer.Ac.ExtCacheAt, a.Composer.Ac.CachedItemsValid = time.Time{}, false
	for _, cp := range [2]*pane.ChatPane{a.Composer.Panes.Primary, a.Composer.Panes.Secondary} {
		if cp != nil {
			cp.Composer.Ac.ExtCacheAt, cp.Composer.Ac.CachedItemsValid = time.Time{}, false
		}
	}
	if cwd := a.CurrentSessionCWD(); cwd != "" {
		sidebarproj.RefreshProjectConfigFor(&a.App, &a.sidebar.projects, cwd)
	}
	if a.Settings.IsOpen() {
		switch a.Settings.Section() {
		case statenav.SecCommands:
			setdialog.RefreshSettingsCommands(&a.App, &a.settings.dialog, true)
		case statenav.SecGeneral:
			setdialog.InvalidateProjectLayers(&a.settings.dialog)
		case statenav.SecPersonalization:
			setdialog.RefreshSettingsPersonalization(&a.App, &a.settings.dialog)
		}
	}
	for _, id := range a.panelCtrl.MainTabIDsByKind(statewf.PanelPreview) {
		panelpreview.RefreshTabIfChanged(&a.App, &a.panels.preview, id)
	}
	for _, ref := range deskwin.PopoutTabRefs(&a.desktop.windows) {
		if ref.Kind == string(statewf.PanelPreview) {
			panelpreview.RefreshTabIfChanged(&a.App, &a.panels.preview, ref.ID)
		}
	}
	if a.pluginUIMgr != nil {
		a.pluginUIMgr.DispatchHostEventToSlot(pluginapi.UISlotPage, "", "host.window_focused", nil)
		a.pluginUIMgr.DispatchHostEventToSlot(pluginapi.UISlotPageSidebar, "", "host.window_focused", nil)
	}
	a.PluginsSignals().BumpUIMount()
}

func (a *app) hasPluginOrCollabModalOpen() bool {
	if a == nil {
		return false
	}
	if a.extUI != nil && a.extUI.HasNativeModalOpen() {
		return true
	}
	return a.nativeCollab.HasModalOpen()
}

func (a *app) onPanelTabMountSeq(tabID int, kind, windowID string, popout bool, mountSeq uint64) {
	if a == nil {
		return
	}
	if pc := a.nativeWeb.PanelCtrl(); pc != nil && (kind == string(statewf.PanelBrowser) || kind == string(statewf.PanelWebPreview)) {
		_, _, _, newWV := a.panelCtrl.ResolveWebViewTarget(tabID, nil)
		isBrowser := kind == string(statewf.PanelBrowser)
		surfID := kind
		if isBrowser {
			surfID = pc.BrowserSurfaceID(tabID)
		}
		pc.SyncSurfaceMount(surfID, tabID, mountSeq, windowID, popout, newWV, isBrowser)
		return
	}
	if a.extUI == nil {
		return
	}
	_, _, _, _ = a.extUI.SyncPanelMountSeq(tabID, kind, windowID, mountSeq)
}

func (a *app) hasAnyWindowFocused() bool {
	return (a.Host.IsWindowFocused != nil && a.Host.IsWindowFocused()) || a.HasFocusedPopoutAtomic()
}

func boolToFloat32(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func saveScreenCaptureMedia(ctx context.Context, mediaStore sessionops.PluginMediaStore, mime string, data []byte) (string, error) {
	ref, err := mediaStore.Save(ctx, sessionops.ScreenCaptureMediaSessionID, mime, data)
	if err != nil {
		return "", err
	}
	// 截屏落盘至 _screencap 后同步登记中立媒体资产（自动探测宽高），使截屏产物零改造进入通用画廊。
	if uerr := mediaStore.UpsertAsset(ctx, "", pluginapi.MediaAssetUpsertRequest{
		MediaRef: ref,
		Kind:     "screenshot",
		Source:   "com.plumeai.screenshot",
	}); uerr != nil {
		log.Printf("plume: upsert screenshot asset %s failed: %v", ref, uerr)
	}
	return ref, nil
}

func (a *app) initScreenHost(pluginRT *pluginruntime.Runtime, dataDir string) {
	mediaStore := sessionops.PluginMediaStore{DataDir: dataDir, Store: a.RT.Data.Store}
	a.screenHost = screenhost.New(screenhost.Config{
		UsePointerCursor: a.Prefs.UsePointerCursorEnabled,
		DataDir:          dataDir, LifeCtx: func() context.Context { return a.RT.LifeCtx }, PostUI: a.RT.PostUI, BindMotion: a.BindWindowMotion, ReduceMotion: a.WatchReduceMotion,
		SaveMedia: func(ctx context.Context, mime string, data []byte) (string, error) {
			return saveScreenCaptureMedia(ctx, mediaStore, mime, data)
		},
		ReadMedia: func(ctx context.Context, mediaRef string) (string, []byte, error) {
			absPath, mimeType, err := mediaStore.ResolveAuthorizedMediaFile(ctx, a.RT.CurrentSessionID(), mediaRef)
			if err != nil {
				return "", nil, err
			}
			raw, err := sessionops.ReadBoundedDeviceMediaBytes(absPath)
			return mimeType, raw, err
		},
		ResolveMediaPath: func(ctx context.Context, callerSessionID, mediaRef string) (string, error) {
			absPath, _, err := mediaStore.ResolveAuthorizedMediaFile(
				ctx,
				cmp.Or(strings.TrimSpace(callerSessionID), a.RT.CurrentSessionID()),
				mediaRef,
			)
			return absPath, err
		},
		WriteClipboardText: a.Host.WriteClipboardText, WriteClipboardImage: a.Host.WriteClipboardImage, OnShortcutTriggered: pluginRT.SendShortcutTriggered,
		IsPluginEnabled:         pluginRT.IsPluginEnabled,
		IssueGesture:            a.pluginUIMgr.NewActivePluginGestureIssuer(pluginRT.InstanceGeneration),
		SaveFileDialog:          a.Host.SaveFileDialog,
		VerifyGesture:           a.pluginUIMgr.NewActivePluginGestureVerifier(pluginRT.InstanceGeneration),
		ResolvePluginOwnedRoots: pluginRT.PluginOwnedRoots,
	})
	pluginRT.SetShortcutGestureIssuer(a.pluginUIMgr.NewActivePluginGestureIssuer(pluginRT.InstanceGeneration))
}

// restoreAndBootstrapGlobalShortcuts 在插件目录首轮就绪后恢复持久化全局快捷键，
// 恢复完成再开放引导门控，并与安装/重装共用同一判定与唤醒入口，避免 onDemand 插件每次开机常驻。
func (a *app) restoreAndBootstrapGlobalShortcuts(ctx context.Context, pluginRT *pluginruntime.Runtime) {
	if a == nil || a.screenHost == nil || pluginRT == nil {
		return
	}
	a.screenHost.RestorePersistedShortcuts(pluginRT.IsPluginEnabled)
	a.shortcutsRestored.Store(true)
	if ctx == nil {
		ctx = a.lifecycleCtx()
	}
	for _, entry := range pluginRT.CatalogSnapshot() {
		if ctx.Err() != nil {
			return
		}
		if !a.shouldBootstrapGlobalShortcut(pluginRT, entry.ID) {
			continue
		}
		a.wakePluginForGlobalShortcut(ctx, pluginRT, entry.ID)
	}
}

func (a *app) bootstrapPluginGlobalShortcutIfNeeded(pluginID string) {
	if a == nil || a.screenHost == nil || a.RT == nil || !a.shortcutsRestored.Load() {
		return
	}
	pluginRT := a.pluginRT.Load()
	pid := strings.TrimSpace(pluginID)
	if !a.shouldBootstrapGlobalShortcut(pluginRT, pid) {
		return
	}
	lifeCtx := a.lifecycleCtx()
	a.RT.Spawn(func() {
		a.wakePluginForGlobalShortcut(lifeCtx, pluginRT, pid)
	})
}

func (a *app) shouldBootstrapGlobalShortcut(pluginRT *pluginruntime.Runtime, pluginID string) bool {
	if a == nil || a.screenHost == nil || pluginRT == nil {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" || a.screenHost.HasPersistedShortcutState(pid) || !pluginRT.IsPluginEnabled(pid) {
		return false
	}
	for _, entry := range pluginRT.CatalogSnapshot() {
		if entry.ID == pid && entry.Status == "enabled" {
			return pluginDeclaresCapability(entry.Capabilities, string(pluginapi.CapGlobalShortcut))
		}
	}
	return false
}

func (a *app) wakePluginForGlobalShortcut(ctx context.Context, pluginRT *pluginruntime.Runtime, pid string) {
	if ctx.Err() != nil || a.screenHost.HasPersistedShortcutState(pid) || !pluginRT.IsPluginEnabled(pid) {
		return
	}
	wakeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// 引导失败仅跳过，不阻塞其余插件初始化，用户打开设置页或点击入口时仍可再次触发注册。
	_, _ = pluginRT.EnsurePluginReady(wakeCtx, pid)
}

func pluginDeclaresCapability(caps []string, want string) bool {
	for _, c := range caps {
		if c == want {
			return true
		}
	}
	return false
}

func (a *app) lifecycleCtx() context.Context {
	if a != nil && a.RT != nil && a.RT.LifeCtx != nil {
		return a.RT.LifeCtx
	}
	return context.Background()
}

func (a *app) mountMainViewWatchers() {
	firstFlushPanel := true
	ui.Watch(func() [2]uint64 {
		return [2]uint64{a.PanelSignals().WatchFrame(), a.PluginsSignals().WatchCatalog()}
	}, func(_, _ [2]uint64) {
		if firstFlushPanel {
			firstFlushPanel = false
			return
		}
		panelframe.FlushPendingPanelHeaderActions(&a.panels.frame)
	})
	firstSyncApprovals := true
	ui.Watch(a.WatchApprovalsRev, func(_, _ uint64) {
		// 因为 ui.Watch 挂载时会同步执行首帧回调，跳过首帧避免在视图构建体内写入 Tracker 信号。
		if firstSyncApprovals {
			firstSyncApprovals = false
			return
		}
		a.sessionCards.SyncApprovals()
	})
	a.nativeCollab.MountWatchers()
}

func activeTurnStartForView(v *state.SessionView, fallback time.Time) time.Time {
	if v != nil {
		if !v.TurnRun.StartedAt.IsZero() {
			return v.TurnRun.StartedAt
		}
		if startMs, _ := turnhost.SessionViewTimestamps(v, true); startMs > 0 {
			return time.UnixMilli(startMs)
		}
	}
	return fallback
}

func (a *app) publishLifecycle(ev pluginapi.HookEvent) {
	if a == nil {
		return
	}
	switch ev.Name {
	case pluginapi.EventSessionOpened, pluginapi.EventSessionFocusChanged:
		a.sessionCards.RecordViewed(ev.SessionID)
	case pluginapi.EventSessionDeleted:
		a.sessionCards.RecordRemoved(ev.SessionID)
	case pluginapi.EventSessionArchived:
		if p, err := pluginapi.DecodeSessionArchivedPayload(ev); err == nil {
			a.sessionCards.RecordArchived(ev.SessionID, p.Archived)
			a.nativeCollab.SyncSessionArchived(ev.SessionID, p.Archived)
		}
	}
	if rt := a.pluginRT.Load(); rt != nil {
		rt.PublishLifecycle(a.lifecycleCtx(), ev)
	}
}

func (a *app) publishSessionDeleted(sessionID, owner, cwd string) {
	if a == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	a.sessionCards.RecordRemoved(sid)
	a.nativeCollab.SyncSessionDeleted(sid)
	if a.pluginUIMgr != nil && sid != "" {
		if raw, err := json.Marshal(map[string]string{"sessionId": sid}); err == nil {
			a.pluginUIMgr.DispatchHostEventToSessionSlot(pluginapi.UISlotToolCard, sid, pluginui.EventHostSessionDeleted, raw)
		}
	}
	if rt := a.pluginRT.Load(); rt != nil {
		rt.PublishSessionDeleted(a.lifecycleCtx(), pluginruntime.DeletedSessionSnapshot{
			SessionID: sid, Owner: strings.TrimSpace(owner), CWD: strings.TrimSpace(cwd),
		})
	}
}

func (a *app) liveHub() *pluginruntime.SessionLiveHub {
	if a == nil {
		return nil
	}
	if rt := a.pluginRT.Load(); rt != nil {
		return rt.LiveHub()
	}
	return nil
}

func (a *app) activeTurnID(sessionID string) string {
	if a == nil || a.turns == nil {
		return ""
	}
	return a.turns.ActiveTurnID(sessionID)
}

// publishTurnStarted 在主线程记录原生会话卡片回合起点、广播回合开始生命周期事件并通知浏览器宿主。
func (a *app) publishTurnStarted(sessionID, parentID, _ string) {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" {
		return
	}
	now := time.Now()
	a.sessionCards.RecordTurnStarted(sid, now)
	a.nativeWeb.OnTurnStarted(sid)
	tid := strings.TrimSpace(a.activeTurnID(sid))
	a.nativeCollab.SyncTurnStarted(sid, tid)
	if hub := a.liveHub(); hub != nil {
		hub.RecordStepStart(sid, tid, 0)
	}
	var payload json.RawMessage
	if raw, err := json.Marshal(pluginapi.TurnStartedPayload{
		TurnID:      tid,
		ParentID:    strings.TrimSpace(parentID),
		TimestampMs: now.UnixMilli(),
	}); err == nil {
		payload = raw
	}
	a.publishLifecycle(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnStarted,
		SessionID: sid,
		TurnID:    tid,
		Payload:   payload,
	})
}

func (a *app) publishTurnFinished(sessionID, outcome string) {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" {
		return
	}
	// 先刷出并结清实时流末段增量与 50ms 定时器，再发布终态 turn.finished 生命周期事件。
	if hub := a.liveHub(); hub != nil {
		hub.FinishSession(sid)
	}
	normOutcome := capabilities.NormalizeHookOutcome(outcome)
	a.sessionCards.RecordTurnFinished(sid, normOutcome == pluginapi.OutcomeCompleted, time.Now())
	a.nativeWeb.OnTurnFinished(sid)
	errMsg := ""
	if normOutcome == pluginapi.OutcomeFailed {
		errMsg = a.lastSessionFailureMessage(sid)
	}
	tid := a.activeTurnID(sid)
	stopReason := canonicalTurnStopReason(outcome)
	var payload json.RawMessage
	if stopReason != "" {
		if raw, err := json.Marshal(pluginapi.TurnFinishedPayload{StopReason: stopReason}); err == nil {
			payload = raw
		}
	}
	a.nativeCollab.SyncTurnFinished(sid, tid, normOutcome, stopReason, errMsg)
	a.publishLifecycle(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		SessionID: sid,
		TurnID:    tid,
		Outcome:   normOutcome,
		Error:     errMsg,
		Payload:   payload,
	})
	a.sessions.OnWorktreeTurnFinished(sid)
	a.PluginsSignals().BumpLightSlots()
	a.SidebarSignals().BumpSessions()
}

func canonicalTurnStopReason(outcome string) string {
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case "completed", "done", "ok", "success":
		return string(session.StopReasonDone)
	case "cancelled", "canceled", "aborted", "stopped":
		return string(session.StopReasonAborted)
	case "failed", "error":
		return string(session.StopReasonError)
	case "max_turns":
		return string(session.StopReasonMaxTurns)
	case "stalled":
		return string(session.StopReasonStalled)
	case "interrupted":
		return string(session.StopReasonInterrupted)
	default:
		return ""
	}
}

func (a *app) lastSessionFailureMessage(sid string) string {
	v := a.Views[sid]
	if v == nil {
		return ""
	}
	if v.LastStop != nil && strings.TrimSpace(v.LastStop.Error) != "" {
		return redactFailureSummary(v.LastStop.Error)
	}
	for i := len(v.Messages) - 1; i >= 0; i-- {
		if msg := v.Messages[i]; msg != nil && strings.TrimSpace(msg.Failed) != "" {
			return redactFailureSummary(msg.Failed)
		}
	}
	return ""
}

func redactFailureSummary(raw string) string {
	// 先经 redact.Text 脱敏再按 1024 runes 截断，防止模型报错中的凭据或令牌透出到插件事件。
	runes := []rune(redact.Text(strings.TrimSpace(raw)))
	if len(runes) > 1024 {
		runes = runes[:1024]
	}
	return string(runes)
}
