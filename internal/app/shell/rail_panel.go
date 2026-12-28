// rail_panel.go 让插件独立页借用主对话的右侧面板：页面声明作用域（可切换的项目与相关会话）后，面板切到这个作用域、
// 摆在页面旁边，文件、git 与预览以选中项目的目录为根；离开页面或取消声明时切回当前对话，主对话的面板行为不变。
package shell

import (
	"cmp"
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	panelctrl "plume/internal/app/desktop/bridge/web/panelctrl"
	webtools "plume/internal/app/desktop/bridge/web/tools"
	panelbrowser "plume/internal/app/panel/browser"
	panelframe "plume/internal/app/panel/frame"
	panelwebpreview "plume/internal/app/panel/webpreview"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

// railPanelState 记录各插件独立页声明的面板作用域（页面 ID → 作用域，Key 已合成）、当前生效作用域键与主壳顶行页头表。
type railPanelState struct {
	scopes  map[string]state.PanelScope
	applied string
	headers map[string]func(pluginsurface.View)
}

func (a *app) registerRailPageHeader(pluginID, slotID string, render func(pluginsurface.View)) {
	key := strings.TrimSpace(pluginID) + "/" + strings.TrimSpace(slotID)
	if key == "/" || render == nil {
		return
	}
	if a.railPanel.headers == nil {
		a.railPanel.headers = map[string]func(pluginsurface.View){}
	}
	a.railPanel.headers[key] = render
}

func (a *app) hasRailPageHeader(pageID string) bool {
	if a.extUI == nil || len(a.railPanel.headers) == 0 {
		return false
	}
	v, ok := a.extUI.BuiltinPageHeaderView(pageID)
	return ok && a.railPanel.headers[v.PluginID+"/"+v.SlotID] != nil
}

func (a *app) buildRailPageHeader(pageID string) bool {
	if a.extUI == nil || len(a.railPanel.headers) == 0 {
		return false
	}
	v, ok := a.extUI.BuiltinPageHeaderView(pageID)
	if !ok {
		return false
	}
	render := a.railPanel.headers[v.PluginID+"/"+v.SlotID]
	if render == nil {
		return false
	}
	render(v)
	return true
}

// declareRailPanelScope 记录插件独立页 pageID 显示时右侧面板的作用域；scope.Key 为空表示取消借用。
// 已生效的作用域只是项目或会话变了时就地更新：没手动切过项目就跟着新的默认项目走，并把已开的文件、git 标签换到新目录。
func (a *app) declareRailPanelScope(pageID string, scope state.PanelScope) {
	pageID = strings.TrimSpace(pageID)
	if pageID == "" {
		return
	}
	if key := strings.TrimSpace(scope.Key); key != "" {
		scope.Key = state.PanelScopeKey(pageID, key)
	}
	prev, had := a.railPanel.scopes[pageID]
	if had && sameDeclaredScope(prev, scope) || !had && scope.Key == "" {
		return
	}
	if scope.Key == "" {
		delete(a.railPanel.scopes, pageID)
	} else {
		if a.railPanel.scopes == nil {
			a.railPanel.scopes = map[string]state.PanelScope{}
		}
		a.railPanel.scopes[pageID] = scope
		if scope.Key == a.railPanel.applied && a.RefreshPanelScope(scope) && a.panelCtrl != nil {
			a.panelCtrl.SyncOpenPanelsWorkspace(false)
		}
	}
	if !a.AgentRuntime.SidebarNav.IsExtensions() && a.MainWindow().ActivePluginRailPage == pageID {
		a.applyRailPanelScope(scope.Key)
	}
	a.SyncStageNav()
	a.BumpPanelGeom()
	a.PanelSignals().BumpFrame()
}

// sameDeclaredScope 比较两次声明是否相同；选中目录与手动标记是面板自己的状态，不在声明里。
func sameDeclaredScope(x, y state.PanelScope) bool {
	return x.Key == y.Key && x.Owner == y.Owner && x.Default == y.Default &&
		slices.Equal(x.Projects, y.Projects) && slices.Equal(x.Sessions, y.Sessions)
}

// railPanelFor 返回插件页 pageID 已声明的面板作用域键；切到该页时首帧即可同步恢复面板开关与更新胶囊位置。
func (a *app) railPanelFor(pageID string) string {
	if sc, ok := a.railPanel.scopes[pageID]; pageID != "" && ok && sc.Key != "" {
		return sc.Key
	}
	return ""
}

// bindRailPanelScopeHooks 在组合根装配主窗独立页切换同步钩子，
// 确保所有切页入口在首帧布局前同步持久化旧布局、切换 PanelOwner 并同步工作目录。
func (a *app) bindRailPanelScopeHooks() {
	mainWin := a.MainWindow()
	mainWin.OnRailPageChange = func(pageID string) {
		a.applyRailPanelScope(a.railPanelFor(pageID))
	}
	mainWin.OnRailPageResetQuiet = func() {
		a.railPanel.applied = ""
	}
}

// watchRailPanelScope 在页面切换命令与兜底监听两处同步维护面板作用域：
// 常规入口经 OnRailPageChange 在发信号前同步切换；兜底监听在 ui.Watch 非 owned 的 apply 回调内同步纠偏，
// 消除 c.Post 异步滞后一帧导致常驻右侧面板错绑旧作用域的问题。
func (a *app) watchRailPanelScope(layoutMemo *ui.Memo[shellLayoutSnap]) {
	a.bindRailPanelScopeHooks()
	ui.Watch(func() string {
		_ = a.WatchStageNav()
		_ = a.WatchPanelGeomRev()
		ls := layoutMemo.Get()
		if ls.inExtensions || ls.railPageID == "" {
			return ""
		}
		return a.railPanel.scopes[ls.railPageID].Key
	}, func(next, _ string) {
		a.applyRailPanelScope(next)
	})
}

// applyRailPanelScope 把面板切到作用域 key（空串即切回当前对话）：先保存旧作用域的标签布局；
// 新作用域每次都从页面给的默认项目开始，所以离开页面再回来会回到默认项目。切完按新目录同步已开的文件、git 标签。
func (a *app) applyRailPanelScope(key string) {
	var next *state.PanelScope
	for _, sc := range a.railPanel.scopes {
		if key != "" && sc.Key == key {
			next = &sc
			break
		}
	}
	if next == nil {
		key = ""
	}
	if a.panelCtrl == nil || key == a.railPanel.applied {
		return
	}
	a.panelCtrl.PersistScope(a.PanelSessionID())
	a.railPanel.applied = key
	a.SetPanelScope(next)
	a.panelCtrl.ActivateScopeQuiet(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: a.PanelSessionID()})
	a.SyncStageNav()
	a.syncStageGeometryForCurrentSession()
	a.panelCtrl.SyncOpenPanelsWorkspace(false)
	a.BumpPanelGeom()
	a.PanelSignals().BumpFrame()
}

// followRailPanelToFile 在插件页借用面板时把面板切到包含 path 的项目（记为手动选择），
// 让随后打开的预览、文件树与 git 落在同一个项目里；文件不在作用域的项目里时不动。
func (a *app) followRailPanelToFile(path string) {
	if a.railPanel.applied == "" || a.panelCtrl == nil {
		return
	}
	if dir := a.PanelScopeProjectOf(path); dir != "" && a.SelectPanelScopeProject(dir) {
		a.panelCtrl.SyncOpenPanelsWorkspace(false)
		a.PanelSignals().BumpFrame()
	}
}

func (a *app) railFrozenHooks(vs *shellViewState) (freeze func() bool, veil func() float32) {
	freeze = func() bool {
		return vs.layoutMemo.Get().railPanel && vs.stageFrozen()
	}
	veil = func() float32 {
		if !vs.layoutMemo.Get().railPanel {
			return 0
		}
		return vs.stageVeilProgress()
	}
	return freeze, veil
}

// buildRailPage 渲染插件独立页；借用右侧面板时与主对话共用外提常驻的右侧面板及冻结容器/淡出遮罩。
func (a *app) buildRailPage(palRes ui.Reader[theme.Palette], vs *shellViewState, railID string) {
	if a.extUI == nil || !a.extUI.HasRailPage(railID) {
		return
	}
	freeze, veil := a.railFrozenHooks(vs)
	// 因为内置原生页经 mountNativeView.box.Size() 响应式更新宽高、外置 HTML 页经 Fill/Grow 弹性铺满，
	// 所以不再按 frameInnerW/stageH 重建子树；借用右侧面板时与主对话共用冻结容器与淡出遮罩。
	a.buildStageBodySlot(palRes, vs.stageW, freeze, veil, func() {
		ui.Box().Key("plugin-rail-page-"+railID).Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
			s.Background(s.Palette.Background),
		).Children(func() { a.extUI.BuildRailPage(railID, 0, 0) })
	})
}

// buildPersistentSidePanel 将右侧面板外提脱离 DynamicOn(stageMemo) 常驻挂载：
// 对话页与借用右侧面板的独立页之间切换时复用同一面板实例，避免误毁/重建，并在无右面板独立页或上下堆叠态退场。
func (a *app) buildPersistentSidePanel(vs *shellViewState) {
	ui.Show(func() bool {
		ls := vs.layoutMemo.Get()
		return (!ls.inStandalonePage || ls.railPanel) && !vs.singleStacked()
	}, func() {
		panelframe.BuildPanelLive(&a.panels.frame, panelframe.PanelLiveLayout{
			InnerPanelW:    func() float32 { return vs.geomMemo.Get().geom.TargetInnerW },
			PanelProgress:  vs.panelProgress,
			MaxProgress:    vs.maxProgress,
			Compact:        vs.narrowDrawer,
			ToggleRightPad: func() float32 { return vs.layoutMemo.Get().panelTogglePad },
		})
	})
}

type mainPageKey struct{ mode, railID string }

func (a *app) buildTSXRailStageMemos(pageMemo *ui.Memo[mainPageKey]) (*ui.Memo[string], *ui.Memo[mainPageKey]) {
	activeTSX := ui.NewMemo(func() string {
		pk := pageMemo.Get()
		if pk.mode == "rail" && a.extUI != nil && a.extUI.IsTSXRailPage(pk.railID) {
			return pk.railID
		}
		return ""
	})
	stageMemo := ui.NewMemo(func() mainPageKey {
		pk := pageMemo.Get()
		if pk.mode == "rail" && a.extUI != nil && a.extUI.IsTSXRailPage(pk.railID) {
			return mainPageKey{mode: "tsx-rail"}
		}
		return pk
	})
	return activeTSX, stageMemo
}

// buildTSXRailKeepAliveHost 以 MyGo Element.Hidden 有限保活外部 TSX 独立页：
// 切离时隐藏不销毁以保留草稿、筛选、开关与滚动现场，并由 PageKeepAlive 负责 LRU 上限与离页空闲卸载；
// 借用右侧面板最大化/还原时与主对话及普通插件页共用冻结容器与淡出遮罩。
func (a *app) buildTSXRailKeepAliveHost(palRes ui.Reader[theme.Palette], vs *shellViewState, activeTSXPage *ui.Memo[string]) {
	if a.extUI == nil {
		return
	}
	c := ui.Current()
	first := true
	ui.Watch(activeTSXPage.Get, func(next, _ string) {
		if first {
			first = false
			if next != "" && c != nil {
				c.Post(func() { a.extUI.SyncActiveTSXRailPage(next) })
			}
			return
		}
		a.extUI.SyncActiveTSXRailPage(next)
	})
	keptMemo := ui.NewMemoFunc(func() []string {
		return a.extUI.KeptTSXRailPages()
	}, slices.Equal)
	freeze, veil := a.railFrozenHooks(vs)
	ui.Row().Key("tsx-rail-keepalive-host").Style(
		s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Stretch),
	).Hidden(func() bool {
		return activeTSXPage.Get() == "" || (vs.layoutMemo.Get().railPanel && vs.maxProgress() >= 1)
	}).Children(func() {
		panelframe.BuildFrozenStageSlot(
			"tsx-stage-clip", "tsx-stage-inner", vs.stageW, freeze, freeze, veil,
			func() (s.Color, bool) { return palRes.Peek().Shell, freeze() },
			func() {
				ui.For(keptMemo, func(id string) string { return id }, func(railID string) {
					ui.Box().Key("plugin-rail-page-"+railID).Style(
						s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0),
						s.Background(s.Palette.Background),
					).Hidden(func() bool {
						return activeTSXPage.Get() != railID
					}).Children(func() {
						a.extUI.BuildRailPage(railID, 0, 0)
					})
				})
			},
		)
	})
}

func (a *app) nativeOpenLink(rawURL, sessionID string, forceExternal bool) (bool, error) {
	if a == nil || a.webPanelCtrl == nil || !a.webPanelCtrl.BrowserEnabled() {
		return false, nil
	}
	svc := a.ensureWebService()
	if svc == nil {
		return false, nil
	}
	_, isLocal, err := deskweb.ValidateOpenURLScheme(rawURL)
	if err != nil {
		return true, err
	}
	if !isLocal && !deskweb.ShouldRouteExternalLinkInApp(rawURL, svc.BrowserSettings().Get(), forceExternal) {
		return false, nil
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), a.ActiveSessionID())
	_, err = a.webPanelCtrl.OpenURL(a.lifecycleCtx(), sid, "", rawURL, a.resolveSessionCWDSafe(a.lifecycleCtx(), sid), true)
	if err == nil && a.RT != nil {
		a.RT.PostUI(func() { a.webPanelCtrl.OpenBrowserPanel(sid) })
	}
	return true, err
}

func (a *app) resolveSessionCWDSafe(ctx context.Context, sid string) string {
	if a == nil {
		return ""
	}
	target := strings.TrimSpace(sid)
	if target != "" && a.RT != nil && a.RT.Data.Store != nil {
		if ctx == nil {
			ctx = a.lifecycleCtx()
		}
		if sum, err := a.RT.Data.Store.Get(ctx, target); err == nil {
			if cwd := strings.TrimSpace(sum.CWD); cwd != "" {
				return cwd
			}
		}
	}
	return strings.TrimSpace(ui.Untrack(func() string { return a.SessionCWD(target) }))
}

func (a *app) startPaneBrowserLinks(sid string) []statewf.StartPaneLinkItem {
	if a == nil || a.webPanelCtrl == nil || !a.webPanelCtrl.BrowserEnabled() {
		return nil
	}
	svc := a.webSvc.Load()
	if svc == nil || svc.BrowserManager() == nil {
		return nil
	}
	poolSID, _ := panelctrl.ResolveBrowserWorkspacePool(a.RT.Data.Store, sid)
	tabs := svc.BrowserManager().ListTabs(poolSID)
	out := make([]statewf.StartPaneLinkItem, 0, len(tabs))
	for _, t := range tabs {
		out = append(out, statewf.StartPaneLinkItem{
			TabID:     t.ID,
			SurfaceID: t.SurfaceID,
			Title:     cmp.Or(strings.TrimSpace(t.Title), strings.TrimSpace(t.URL)),
			URL:       t.URL,
		})
	}
	return out
}

func (a *app) openNativeWebPreviewPanel(sessionID, snapshotID string) {
	if a == nil || a.panelCtrl == nil {
		return
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), a.ActiveSessionID())
	ref, ok := a.panelCtrl.Open(panelframe.OpenRequest{
		Kind:      state.PanelWebPreview,
		Scope:     statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid},
		OpenPanel: true,
	})
	if ok && strings.TrimSpace(snapshotID) != "" {
		title := ""
		if a.webPanelCtrl != nil {
			if snap, found := a.webPanelCtrl.PreviewGet(snapshotID); found {
				title = snap.Title
			}
		}
		panelwebpreview.OpenSnapshot(&a.panels.webpreview, ref, snapshotID, title)
	}
}

func (a *app) mergedSlashCommands(sessionID string, m locales.Messages) []commands.Entry {
	var out []commands.Entry
	if a.webTools != nil && a.webTools.BrowserEnabled() {
		for _, sc := range a.webTools.BrowserSlashCommands() {
			out = append(out, commands.Entry{
				Name:         sc.Name,
				Description:  sc.Description,
				ArgumentHint: sc.Usage,
				Source:       panelbrowser.PluginID,
			})
		}
	}
	out = append(out, a.nativeCollabSlashCommands(sessionID, m)...)
	if a.actions != nil && a.actions.Commands() != nil {
		out = append(out, a.actions.Commands().SlashCommands(sessionID, m)...)
	}
	return out
}

func (a *app) hasMergedSlashCommand(name string) bool {
	trimmed := strings.TrimPrefix(strings.TrimSpace(name), "/")
	if a.webTools != nil && a.webTools.BrowserEnabled() {
		for _, sc := range a.webTools.BrowserSlashCommands() {
			if strings.EqualFold(sc.Name, trimmed) {
				return true
			}
		}
	}
	if a.hasNativeCollabSlashCommand(name) {
		return true
	}
	return a.actions != nil && a.actions.Commands() != nil && a.actions.Commands().HasSlashCommand(name)
}

func (a *app) executeMergedSlashCommand(sessionID, name, args string) stateplugins.CommandExecOutcome {
	trimmed := strings.TrimPrefix(strings.TrimSpace(name), "/")
	if a.webTools != nil && a.webTools.BrowserEnabled() {
		for _, sc := range a.webTools.BrowserSlashCommands() {
			if strings.EqualFold(sc.Name, trimmed) {
				sid := cmp.Or(strings.TrimSpace(sessionID), a.ActiveSessionID())
				cwd := a.SessionCWD(sid)
				a.RT.Spawn(func() {
					res, err := a.webTools.ExecuteBrowserCommand(a.lifecycleCtx(), webtools.CommandRequest{
						Name: trimmed, Args: args, SessionID: sid, CWD: cwd,
					})
					if err != nil {
						a.RT.PostUI(func() { a.PushToast(ui.Toast{Title: err.Error(), Type: "error"}) })
					} else if msg := strings.TrimSpace(res.Output); msg != "" {
						a.RT.PostUI(func() { a.PushToast(ui.Toast{Title: msg, Type: "info"}) })
					}
				})
				return stateplugins.CommandExecDispatched
			}
		}
	}
	if out := a.executeNativeCollabSlashCommand(sessionID, name, args); out != stateplugins.CommandExecNotFound {
		return out
	}
	if a.actions != nil && a.actions.Commands() != nil {
		return a.actions.Commands().ExecuteSlashCommand(sessionID, name, args)
	}
	return stateplugins.CommandExecNotFound
}

func (a *app) onWebTurnStarted(sid string) {
	if a.webPanelCtrl != nil {
		a.webPanelCtrl.OnTurnStarted(sid)
	}
	if a.webTools != nil {
		a.webTools.OnTurnStarted(sid)
	}
}

func (a *app) onWebTurnFinished(sid string) {
	if a.webPanelCtrl != nil {
		a.webPanelCtrl.OnTurnFinished(sid)
	}
	if a.webTools != nil {
		a.webTools.OnTurnFinished(sid)
	}
}

func (a *app) onWebSessionDeleted(sid string) {
	if a.webPanelCtrl != nil {
		a.webPanelCtrl.OnSessionDeleted(sid)
	}
	if a.webTools != nil {
		a.webTools.OnSessionDeleted(sid)
	}
}

func (a *app) adoptWebDraftPanel(newSID string) {
	if a.webPanelCtrl != nil {
		a.webPanelCtrl.AdoptDraft(newSID)
	}
}

func (a *app) snapshotBrowserPanelContext(sessionID string) []turnhost.BrowserPanelTabSnapshot {
	if a.webPanelCtrl == nil || !a.webPanelCtrl.BrowserEnabled() {
		return nil
	}
	raw := a.webPanelCtrl.SnapshotBrowserPanelContext(sessionID)
	out := make([]turnhost.BrowserPanelTabSnapshot, len(raw))
	for i, t := range raw {
		out[i] = turnhost.BrowserPanelTabSnapshot(t)
	}
	return out
}

func (a *app) watchWebSettingsRev() uint64 {
	if a == nil || a.webSettingsRev == nil {
		return 0
	}
	return a.webSettingsRev.Get()
}

func (a *app) bumpWebSettingsRev() {
	if a == nil || a.webSettingsRev == nil || a.RT == nil {
		return
	}
	a.RT.PostUI(func() {
		if a.webSettingsRev != nil {
			a.webSettingsRev.Set(a.webSettingsRev.Peek() + 1)
		}
	})
}

func (a *app) isSessionReadOnly(sessionID string) bool {
	if a == nil || a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil {
		return false
	}
	sum, ok := a.FindSession(strings.TrimSpace(sessionID))
	return ok && sum.Archived
}

func (a *app) writeClipboardPNG(pngBytes []byte) error {
	if a == nil || a.Host.WriteClipboardImage == nil {
		return errClipboardImageWriterMissing
	}
	if len(pngBytes) == 0 {
		return errClipboardImageEmpty
	}
	return a.Host.WriteClipboardImage(pngBytes)
}

func (a *app) sendNativeWebSessionMessage(_ context.Context, sessionID, text string) error {
	if a == nil || a.turns == nil {
		return errWebServiceClosed
	}
	_, err := a.turns.SendToSession(sessionID, text, commands.DeliveryDefault)
	return err
}
