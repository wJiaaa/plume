// rail_panel.go 让插件独立页借用主对话的右侧面板：页面声明作用域（可切换的项目与相关会话）后，面板切到这个作用域、
// 摆在页面旁边，文件、git 与预览以选中项目的目录为根；离开页面或取消声明时切回当前对话，主对话的面板行为不变。
package shell

import (
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/shell/pluginui"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

// railPanelState 记录各插件独立页声明的面板作用域（页面 ID → 作用域，Key 已合成）与当前生效作用域键。
type railPanelState struct {
	scopes        map[string]state.PanelScope
	scopeSurfaces map[string]string
	applied       string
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
		delete(a.railPanel.scopeSurfaces, pageID)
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
	} else if scope.Key == "" && prev.Key != "" && a.railPanel.applied == prev.Key {
		a.applyRailPanelScope("")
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
	// 因为外部 TSX 页经 surfaceWidth/surfaceHeight 响应式更新宽高、外置 HTML 页经 Fill/Grow 弹性铺满，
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

func (a *app) hasTSXRailPageHeader(pageID string) bool {
	return a.extUI != nil && a.extUI.HasTSXRailPageHeader(pageID)
}

// setTSXPanelScope 承接外部 TSX 独立页的 PlumeHost.setPanelScope 声明并复用 declareRailPanelScope；
// 传入的 sessions 逐条核验 sum.Owner == pluginID、非归档、非子会话且未待删/未释放，并按 surfaceID 防止同页侧栏抽屉误清主页面作用域。
func (a *app) setTSXPanelScope(pluginID, pageID, surfaceID string, spec *pluginui.TSXPanelScopeSpec) {
	pid, pageID, sid := strings.TrimSpace(pluginID), strings.TrimSpace(pageID), strings.TrimSpace(surfaceID)
	if a == nil || pid == "" || pageID == "" || !strings.HasPrefix(pageID, "ext:"+pid+":") {
		return
	}
	if spec == nil || strings.TrimSpace(spec.Key) == "" {
		if cur := a.railPanel.scopeSurfaces[pageID]; sid != "" && cur != "" && cur != sid {
			return
		}
		delete(a.railPanel.scopeSurfaces, pageID)
		a.declareRailPanelScope(pageID, state.PanelScope{})
		return
	}
	if a.railPanel.scopeSurfaces == nil {
		a.railPanel.scopeSurfaces = map[string]string{}
	}
	a.railPanel.scopeSurfaces[pageID] = sid
	scope := state.PanelScope{Key: spec.Key, Owner: pid, Default: spec.DefaultProject}
	for _, p := range spec.Projects {
		if dir := strings.TrimSpace(p.Dir); dir != "" && filepath.IsAbs(dir) {
			scope.Projects = append(scope.Projects, state.PanelScopeProject{ID: p.ID, Name: p.Name, Dir: dir})
		}
	}
	for _, item := range spec.Sessions {
		sessID := strings.TrimSpace(item.ID)
		if sessID == "" || a.SessionList.PendingDeletes[sessID] || (a.Views[sessID] != nil && a.Views[sessID].Disposed) {
			continue
		}
		if _, ok := a.OwnedSession(pid, sessID); ok {
			scope.Sessions = append(scope.Sessions, state.PanelScopeSession{ID: sessID, Label: item.Label, Member: item.Member, Dir: item.Dir})
		}
	}
	a.declareRailPanelScope(pageID, scope)
}

// buildTSXRailPageHeaderHost 在主窗口 40px 单条顶行外提常驻挂载 TSX page_header 槽位：
// 共享侧栏开合 titlePadLeft 动画、kit.ResolveWindowChrome 三端避让与面板最大化冻结遮罩，
// 切离独立页或面板全屏落位时自动隐藏/不可点/读屏不可见，切页按先退后显驱动零重影过渡。
func (a *app) buildTSXRailPageHeaderHost(palRes ui.Reader[theme.Palette], vs *shellViewState, leftPillSpacer func(string)) {
	reducedFn := theme.ReducedOf(palRes)
	activeTSXHeader := ui.NewMemo(func() string {
		_ = a.PluginsSignals().WatchCatalog()
		if ls := vs.layoutMemo.Get(); ls.inStandalonePage && !ls.inExtensions && a.hasTSXRailPageHeader(ls.railPageID) {
			return ls.railPageID
		}
		return ""
	})
	isHostHidden := func() bool {
		return activeTSXHeader.Get() == "" || (vs.layoutMemo.Get().railPanel && vs.maxProgress() >= 1)
	}
	baseTopW := func() float32 {
		ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
		basePanelW := float32(0)
		if ls.railPanel && !g.slide.SingleStacked {
			basePanelW = kit.SplitShellWidth(ls.panelW, g.slide.PanelProgress)
		}
		return max(float32(1), ls.winW-g.curSidebarW-kit.CardInset-basePanelW)
	}
	freeze, veil := a.railFrozenHooks(vs)
	ui.Row().Key("tsx-rail-page-header-host").Style(
		s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip),
	).IgnoreInput(isHostHidden).AccessHidden(isHostHidden).Hidden(isHostHidden).Children(func() {
		panelframe.BuildFrozenStageSlot("tsx-top-clip", "tsx-top-inner", baseTopW, freeze,
			func() bool { return freeze() || veil() > 0 }, veil,
			func() (s.Color, bool) { return palRes.Peek().WindowOuterColor(false), !vs.vibrancy.Peek() },
			func() {
				ui.Row().Key("tsx-ext-top-drag").Style(
					s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center), s.Overflow(s.Clip),
					s.Padding(func() s.Edges {
						return s.Pad(0, topRowRightPad(vs, vs.layoutMemo.Get().railPanel), 0, vs.geomMemo.Get().titlePadLeft)
					}),
				).DragWindow().Children(func() {
					pluginui.BuildTSXPageHeaderStack(pluginui.TSXPageHeaderStackSpec{
						ActivePageID: activeTSXHeader.Get,
						KeptPageIDs: func() []string {
							_ = activeTSXHeader.Get()
							_ = a.PluginsSignals().WatchUIMount()
							if a.extUI == nil {
								return nil
							}
							return a.extUI.KeptTSXRailPageHeaders()
						},
						ReduceMotion: func() bool { return a.ReduceMotion() || ui.Untrack(reducedFn) },
						RenderHeader: func(pid string) {
							if a.extUI != nil {
								a.extUI.BuildTSXRailPageHeader(pid)
							}
						},
					})
					ui.DynamicOn(func() float32 {
						switch w := vs.layoutMemo.Get().winW; {
						case w > 0 && w < 420:
							return 400
						case w >= 760:
							return 760
						default:
							return 600
						}
					}, func(bw float32) { sidebarrail.BuildTopRightMetersInline(&a.App, &a.sidebar.rail, bw, false) })
					leftPillSpacer("tsx-top-pill-spacer")
				})
			})
	})
}

// buildTSXRailKeepAliveHost 以 MyGo Element.Hidden 有限保活外部 TSX 独立页：
// 切离时隐藏不销毁以保留草稿、筛选、开关与滚动现场，并由 PageKeepAlive 负责 LRU 上限与离页空闲卸载；
// 借用右侧面板最大化/还原时与主对话及普通插件页共用冻结容器与淡出遮罩。
func (a *app) buildTSXRailKeepAliveHost(palRes ui.Reader[theme.Palette], vs *shellViewState, activeTSXPage *ui.Memo[string]) {
	c := ui.Current()
	first := true
	ui.Watch(activeTSXPage.Get, func(next, _ string) {
		if first {
			first = false
			if next != "" && c != nil {
				c.Post(func() {
					if a.extUI != nil {
						a.extUI.SyncActiveTSXRailPage(next)
					}
				})
			}
			return
		}
		if a.extUI != nil {
			a.extUI.SyncActiveTSXRailPage(next)
		}
	})
	keptMemo := ui.NewMemoFunc(func() []string {
		_ = activeTSXPage.Get()
		_ = a.PluginsSignals().WatchUIMount()
		if a.extUI == nil {
			return nil
		}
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
						if a.extUI != nil {
							a.extUI.BuildRailPage(railID, 0, 0)
						}
					})
				})
			},
		)
	})
}

// openHiddenStandaloneSession 在不破坏 IsHiddenSubsession 主舞台隔离的前提下，
// 依据已启用插件在 page 槽位声明的 handlesOwnedSessionLinks 通用路由独立会话深链并透传 focusSessionId。
func (a *app) openHiddenStandaloneSession(sessionID string) bool {
	if a == nil || a.extUI == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	sum, ok := a.FindSession(sid)
	if !ok || sum.SessionKind() != session.SessionKindStandalone {
		return false
	}
	pageID, ok := a.extUI.OwnedSessionLinkPage(sum.Owner)
	if !ok {
		return false
	}
	a.extUI.FocusRailPageSession(pageID, sid)
	a.actions.OpenRailPage(pageID)
	return true
}

func (a *app) buildResizersAndSidebar(vs *shellViewState, topInsetFn func() float32) {
	ui.Show(func() bool {
		ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
		return ls.inlineSidebarOpen && g.openProgress >= 0.99
	}, func() {
		ui.DynamicOn(topInsetFn, func(topInset float32) {
			ls, g := vs.layoutMemo.Peek(), vs.geomMemo.Peek()
			sidebarrail.BuildSidebarResizer(&a.App, &a.sidebar.rail, ls.winW, ls.sidebarW, ls.maxSidebarW, g.openProgress, topInset, vs.sidebarDragW, vs.sidebarEdge)
		})
	})
	ui.Show(func() bool {
		ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
		return (!ls.inStandalonePage || ls.railPanel) && !g.slide.SingleStacked &&
			a.panelCtrl.IsPanelOpen() && !a.panelCtrl.IsMaximized() &&
			g.slide.PanelProgress >= 0.99 && g.slide.MaxProgress <= 0.01 &&
			ls.panelW >= 1 && ls.maxPanelW > ls.minPanelW
	}, func() {
		ui.DynamicOn(topInsetFn, func(topInset float32) {
			ls, g := vs.layoutMemo.Peek(), vs.geomMemo.Peek()
			panelframe.BuildPanelResizer(
				&a.panels.frame, ls.winW, ls.sidebarW*boolToFloat32(ls.inlineSidebarOpen),
				ls.panelW, ls.minPanelW, ls.maxPanelW, g.slide.PanelProgress, g.slide.MaxProgress,
				topInset, ls.chrome.RightInset, vs.panelDragW, vs.panelEdge,
			)
		})
	})
	ui.Show(func() bool { return !vs.layoutMemo.Get().narrowDrawer }, func() {
		sidebarrail.BuildSidebarLive(&a.App, &a.sidebar.rail, sidebarrail.SidebarLiveLayout{
			SidebarW:     func() float32 { return vs.layoutMemo.Get().sidebarW },
			OpenProgress: func() float32 { return vs.geomMemo.Get().inlineOpen },
			TopSpacerH:   topInsetFn,
		})
	})
}
