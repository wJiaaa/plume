// entry.go 定义 overlays 原子业务包的控制器视图壳、浮层渲染构建表 OverlayBuilders、最小 Host 契约与对外公开入口。
package overlays

import (
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/desktop/media"
	envreg "plume/internal/app/desktop/overlays/environment"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay/lightbox"
	"plume/internal/ui/tokens/theme"
)

var panelPopoutByCtx sync.Map

// OverlayBuilders 汇总所有由顶层壳层注入的跨业务域浮层与模态弹窗渲染器，取代原 state.Bus 上的 36 个 Build* 插槽。
type OverlayBuilders struct {
	BuildSidebarDrawer                   func(topInset float32)
	BuildSidebarShortcutsPicker          func()
	BuildSessionMenu                     func()
	BuildProjectMenu                     func()
	BuildProjectSortMenu                 func()
	BuildProjectPickerPopover            func()
	BuildBranchMenuPopover               func()
	BuildPermissionMenu                  func()
	BuildComposerAutocompletePopover     func()
	BuildThinkingMenu                    func()
	BuildPanelAddMenu                    func()
	BuildStartPaneOverlays               func()
	BuildModelMenu                       func()
	BuildDiagnosticsOverlays             func()
	BuildEnvCommitDialogOverlay          func()
	BuildSettingsOverlay                 func()
	BuildSettingsModelsOverlays          func()
	BuildCommandsSettingsOverlays        func()
	BuildPersonalizationSettingsOverlays func()
	BuildScriptsSettingsOverlays         func()
	BuildSettingsExtOverlays             func()
	BuildExtensionsOverlays              func()
	IsUpdateDialogOpen                   func() bool
	BuildUpdateDialog                    func()
	BuildSessionRenameDialog             func()
	BuildSessionDeleteDialog             func()
	BuildProjectFoldersDialog            func()
	BuildProjectRemoveDialog             func()
	BuildProjectCreateDialog             func()
	BuildFullAccessConfirmDialog         func()
	BuildStorageAndArchiveConfirmDialogs func()
	BuildTerminalCloseConfirmDialog      func()
	BuildTerminalRenameDialog            func()
	BuildFilesConfirmDialogs             func()
	BuildFileCandidatesPopover           func()
	BuildModelSwitchConfirmDialog        func()
	BuildRailMeterPopover                func()
	BuildSkinStudioOverlay               func()
	BuildSkinStudioDialogs               func()
	BuildSidebarHoverCard                func(topInset float32)
	BuildSidebarCarriedPill              func()
}

// OverlayCoreHost 封装全局浮层挂载所需子宿主、皮肤外观、外链与看图器回调（9 字段）。
type OverlayCoreHost struct {
	Builders                    *OverlayBuilders
	Annotate                    *deskannotate.Host
	ChooseSkinStudioSystemTheme func(source mygo.ThemeSource)
	HasActiveStudioSkin         func() bool
	NotifyPopoutWindows         func()
	OpenFilePreview             func(filePath string)
	OpenLightboxAnnotate        func(srcPath string, fromBubble bool, sessionID string)
	OpenSkinStudio              func()
	OpenURL                     func(rawURL, sessionID string, forceExternal bool) error
}

// SessionActionsHost 封装撤回、重试、上下文用量与会话可见性状态查询回调（11 字段）。
type SessionActionsHost struct {
	ConfirmRevertMessage         func()
	ContextUsageForSession       func(sessionID string) (state.ContextUsageInfo, bool)
	CurrentContextUsage          func() (state.ContextUsageInfo, bool)
	DeleteAllArchivedSessions    func()
	ExecuteDeliveryUndo          func()
	ExecuteRevertWithFiles       func(undoFiles bool)
	HasPendingApprovalForSession func(sessionID string) bool
	IsSessionVisible             func(sessionID string) bool
	OpenSession                  func(sessionID string)
	ProjectNameForSession        func(s session.Summary) string
	RetryLastTurn                func(sessionID string)
}

// SessionMetaHost 封装项目与会话快捷创建、归档置顶及子会话跳转回调（6 字段）。
type SessionMetaHost struct {
	AddProjectFromDialog func()
	NewChatInProject     func(projectID string)
	OpenSideChatSession  func(parentID, sideID string)
	OpenSubagentTask     func(sessionID, taskID string)
	SetSessionArchived   func(id string, archived bool)
	SetSessionPinned     func(id string, pinned bool)
}

// PanelNavigationHost 封装命令面板与浮层触发右侧各类工具面板及活动栏页的导航回调（11 字段）。
type PanelNavigationHost struct {
	CollectStartPanePlugins func(sessionID, cwd string, m locales.Messages) state.StartPanePluginSnapshot
	LaunchPanelKind         func(kind state.PanelTabKind)
	OpenFilesPanel          func()
	OpenGitPanel            func()
	OpenMemoryFilePreview   func(path, title string)
	OpenPlanPanel           func(sessionID, reqID, title, filePath, md string)
	OpenPluginMarket        func()
	OpenRailPage            func(pageID string)
	OpenTasksPanel          func(locateJobID string)
	OpenTracePanel          func(sessionID string)
	TogglePanelKindShortcut func(kind state.PanelTabKind)
}

// EnvironmentOpsHost 封装环境卡片 Git 装配、项目脚本运行与端点探测回调（7 字段）。
type EnvironmentOpsHost struct {
	OpenScriptEditor           func(projectID, scriptID string)
	OpenScriptsSettings        func(projectID string)
	PopulateEnvironmentGitHost func(host *envview.Host, cwd string)
	RevealProjectScript        func(sessionID, jobID string)
	RunProjectScript           func(sessionID, projectID, cwd, scriptID string)
	StopProjectScript          func(sessionID, jobID string)
	TriggerEndpointDiscovery   func(sessionID string)
}

// Host 组合全局浮层、命令面板、通知中心与环境卡片所需的五个正交子契约。
type Host struct {
	OverlayCoreHost
	SessionActionsHost
	SessionMetaHost
	PanelNavigationHost
	EnvironmentOpsHost

	envRegistry    *envreg.Registry
	cmdKTrack      theme.DialogMotionTrack
	lightboxMotion lightboxMotionState
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	*state.App
	host *Host
}

// BuildEnvironmentCard 渲染当前会话右上角的环境卡片浮层。
func BuildEnvironmentCard(a *state.App, h *Host, sv *state.SessionView, width float32) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentCard(sv, width)
}

// BuildEnvironmentOverlays 渲染环境卡片关联的确认框与弹出浮层。
func BuildEnvironmentOverlays(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentOverlays()
}

// BuildEnvironmentToggle 渲染会话顶栏右侧的环境卡片开关按钮。
func BuildEnvironmentToggle(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentToggle()
}

// BuildEnvironmentToggleFor 为指定分屏会话渲染带窗格键隔离的环境卡片开关按钮。
func BuildEnvironmentToggleFor(a *state.App, h *Host, sessionID, keyPrefix string, focused bool) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentToggleFor(sessionID, keyPrefix, focused)
}

// BuildEnvironmentToggleForPane 为独立会话窗或指定窗格渲染使用独立 EnvCard 状态的环境卡片开关按钮。
func BuildEnvironmentToggleForPane(a *state.App, h *Host, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentToggleForPane(cp)
}

// BuildGlobalOverlays 统一挂载主窗口常驻浮层、菜单、弹窗与灯箱。
func BuildGlobalOverlays(a *state.App, h *Host, drawerTop float32) {
	(&view{App: a, host: h.orEmpty()}).buildGlobalOverlays(drawerTop)
}

// BuildSessionWindowOverlays 为独立会话弹出窗口挂载归属该窗格的输入弹层、确认框与看图灯箱。
func BuildSessionWindowOverlays(a *state.App, h *Host, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildSessionWindowOverlays(cp)
}

// BuildToastViewportAt 在指定顶部内边距处挂载顶部居中 Toast 通知视口。
func BuildToastViewportAt(a *state.App, topPad float32) {
	(&view{App: a}).buildToastViewportAt(topPad)
}

// CmdKEntries 按查询词过滤并生成当前 Cmd+K 命令面板的动作条目列表。
func CmdKEntries(a *state.App, h *Host, m locales.Messages, query string) []CmdKEntry {
	return (&view{App: a, host: h.orEmpty()}).cmdKEntries(m, query)
}

// NotificationEntries 汇总当前会话、子会话归并与插件贡献的活动栏通知条目。
func NotificationEntries(a *state.App, h *Host, m locales.Messages) []NotificationEntry {
	return (&view{App: a, host: h.orEmpty()}).notificationEntries(m)
}

// OpenSingleMarkdownImageLightbox 打开单张工作区/文档图片灯箱，自动识别当前窗口的独立窗格归属。
func OpenSingleMarkdownImageLightbox(a *state.App, root, path, title string) {
	(&view{App: a}).openSingleMarkdownImageLightbox(root, path, title)
}

// OpenDocumentMarkdownImageLightbox 打开文档预览 Markdown 内点击的本地图片灯箱，收集整篇文档的全部本地图片以支持左右切换。
func OpenDocumentMarkdownImageLightbox(a *state.App, root, docText, clickedDest, clickedAlt string) {
	media.OpenMarkdownLocalImageLightbox(a, WindowOverlayPaneID(a), root, docText, clickedDest, clickedAlt)
}

// OpenContentImagesLightbox 以灯箱预览消息内容块中的图片集合。
func OpenContentImagesLightbox(a *state.App, imgs []llm.Content, index int) {
	(&view{App: a}).openContentImagesLightbox(imgs, index)
}

// InlineImageBitmapState 查询或异步解码内联 Base64 图片位图状态。
func InlineImageBitmapState(a *state.App, data string) (*ui.Bitmap, bool) {
	return (&view{App: a}).inlineImageBitmapState(data)
}

// ToggleCmdK 开关 Cmd+K 快速命令面板并通知浮层域更新。
func ToggleCmdK(a *state.App) {
	(&view{App: a}).toggleCmdK()
}

// UnreadNotificationCount 计算当前未读通知总数（含隐藏子会话归并与插件未读通知）。
func UnreadNotificationCount(a *state.App, h *Host) int {
	return (&view{App: a, host: h.orEmpty()}).unreadNotificationCount()
}

// BindPanelPopoutPaneID 将独立面板窗的归属窗格 ID 绑定到当前渲染窗口上下文，供弹出预览面板内的图片灯箱识别所属独立窗。
func BindPanelPopoutPaneID(paneID string) {
	if c := currentUIContextSafe(); c != nil {
		panelPopoutByCtx.Store(c, paneID)
		ui.OnCleanup(func() { panelPopoutByCtx.Delete(c) })
	}
}

// WindowOverlayPaneID 返回当前渲染窗口的独立窗格 ID（同时支持独立会话窗与独立面板窗），主窗口返回空串。
func WindowOverlayPaneID(a *state.App) string {
	if a != nil {
		if id := a.WindowPopoutPaneID(); id != "" {
			return id
		}
	}
	if c := currentUIContextSafe(); c != nil {
		if v, ok := panelPopoutByCtx.Load(c); ok {
			if id, ok := v.(string); ok {
				return id
			}
		}
	}
	return ""
}

// BuildPanelWindowLightbox 在独立面板窗内渲染归属该窗口的全屏图片灯箱，并保留常驻 Overlay 节点以确保退场动画完整。
func BuildPanelWindowLightbox(a *state.App, h *Host, paneID string) {
	ui.Overlay(func() {})
	if a == nil || paneID == "" {
		return
	}
	(&view{App: a, host: h.orEmpty()}).buildImageLightboxFor(func(lb *state.ImageLightboxState) bool {
		return lb != nil && len(lb.Images) > 0 && lb.PaneID == paneID
	})
}

// ComputeLightboxDisplaySize 按自然逻辑尺寸计算灯箱初始展示尺寸与真实适配比例（委托 L2 lightbox 分子）。
func ComputeLightboxDisplaySize(pxW, pxH float32, isVector bool, dpr, maxW, maxH float32) (dispW, dispH, fitScale float32) {
	return lightbox.ComputeDisplaySize(pxW, pxH, isVector, dpr, maxW, maxH)
}

type lightboxMotionState struct {
	wasOpen                       bool
	openedPtr                     *state.ImageLightboxState
	flight                        lightbox.FlightController
	slide                         lightbox.SlideTrack
	lastImage                     state.LightboxImage
	lastSource                    ui.ImageSource
	lastRest                      ui.Rect
	lastScale, lastOffX, lastOffY float32
	origin                        lightbox.Origin
	originIdx                     int
	sourcePath                    string
}

func (st *lightboxMotionState) syncOwnedSource(c *ui.Context, open bool) {
	if !open && !st.flight.Animating() {
		st.lastSource, st.sourcePath = nil, ""
		anim.SetLightboxOwnedSource(c, "")
		return
	}
	if st.origin.Valid() && st.sourcePath != "" {
		anim.SetLightboxOwnedSource(c, st.sourcePath)
		return
	}
	anim.SetLightboxOwnedSource(c, "")
}

func (st *lightboxMotionState) syncFromApp(
	c *ui.Context, lb *state.ImageLightboxState, rCard float32, reduced bool,
	resolve func(state.LightboxImage) (ui.ImageSource, bool),
) (open, animating, sliding bool) {
	now := c.Now()
	open = lb != nil && len(lb.Images) > 0
	if open {
		if lb.Index < 0 || lb.Index >= len(lb.Images) {
			lb.Index = 0
		}
		if lb.Scale <= 0 {
			lb.Scale = 1
		}
		cur := lb.Images[lb.Index]
		if !st.wasOpen || st.openedPtr != lb {
			st.wasOpen = true
			st.openedPtr = lb
			st.setOrigin(lb.Index, cur)
			st.lastRest = ui.Rect{}
			st.slide.Reset()
			st.flight.StartOpen(now, st.origin, reduced)
		} else if lb.Index != st.originIdx {
			st.setOrigin(lb.Index, cur)
			st.flight.Settle()
		}
		st.lastImage = cur
		st.lastScale = lb.Scale
		st.lastOffX = lb.OffsetX
		st.lastOffY = lb.OffsetY
		if src, _ := resolve(cur); src != nil {
			st.lastSource = src
		}
	} else if st.wasOpen {
		st.wasOpen, st.openedPtr = false, nil
		st.slide.Reset()
		st.flight.StartClose(now, st.lastRest, rCard, st.lastScale, st.lastOffX, st.lastOffY, st.origin, reduced)
	}
	if reduced {
		st.slide.Reset()
		if open {
			st.flight.Phase = lightbox.PhaseSettled
		} else {
			st.flight.Reset()
		}
	}
	st.syncOwnedSource(c, open)
	return open, st.flight.Animating(), open && st.slide.Active
}

func (st *lightboxMotionState) startSlideStep(
	c *ui.Context, lb *state.ImageLightboxState, delta int, ws ui.Size, rCard float32, reduced bool,
	resolve func(state.LightboxImage) (ui.ImageSource, bool),
) {
	now := c.Now()
	partingSrc, partingRect := st.lastSource, st.lastRest
	if st.slide.Active {
		_, enterDX, _ := st.slide.SampleOffsets(now)
		partingRect.X += enterDX
	} else if lightbox.IsTransformed(lb.Scale, lb.OffsetX, lb.OffsetY) {
		p := lightbox.TransformedPose(st.lastRest, rCard, lb.Scale, lb.OffsetX, lb.OffsetY)
		partingRect = ui.Rect{X: p.Rect.X, Y: p.Rect.Y, W: p.Rect.W, H: p.Rect.H}
	}
	if partingRect.W <= 0 || partingRect.H <= 0 {
		mw, mh := max(float32(200), ws.Width-120), max(float32(200), ws.Height-140)
		partingRect = ui.Rect{X: (ws.Width - mw) / 2, Y: (ws.Height - mh) / 2, W: mw, H: mh}
	}
	st.slide.Start(now, delta, max(partingRect.W, ws.Width*0.5)+anim.LightboxSlideGap, partingSrc, partingRect, rCard, reduced)
	lb.Index = (lb.Index + delta + len(lb.Images)) % len(lb.Images)
	cur := lb.Images[lb.Index]
	st.setOrigin(lb.Index, cur)
	st.flight.Settle()
	st.lastImage = cur
	if src, _ := resolve(cur); src != nil {
		st.lastSource = src
	}
	st.syncOwnedSource(c, true)
}

func (st *lightboxMotionState) setOrigin(idx int, cur state.LightboxImage) {
	st.originIdx = idx
	st.origin = lightbox.OriginFromRect(cur.OriginRect, ui.Rect{}, cur.OriginRadius)
	st.sourcePath = cur.Path
}

func (a *view) buildDockedEnvironmentCardLive(c *ui.Context, cp *state.ChatPane, envState *envview.State, envRt *envview.RuntimeState) {
	readSess := func() (string, *state.SessionView) {
		if cp != nil {
			if cp.SessionID != "" {
				return cp.SessionID, a.ViewForPane(cp)
			}
			if !cp.IsPrimary() || a.Composer.Panes.IsSplit() {
				return "", nil
			}
		}
		return a.CurrentID, a.CurrentView()
	}
	buildAllSections := func(sid string, sv *state.SessionView) (envview.Prefs, []envview.SectionSnapshot) {
		loc := ui.Untrack(c.Locale)
		m := locales.In(loc)
		host := a.environmentHostFor(m, sid, sv, envState, envRt, true)
		host.Mode = envview.ModeDocked
		ctx := a.environmentProviderCtx(loc, m, host, envState, envRt, true)
		reg := a.ensureEnvRegistry()
		secs := mergeEnvironmentSections(reg.BuildSections(ctx), a.pluginEnvironmentSections(m, host, ctx.ProjectID))
		return a.Prefs.EnvironmentCardPrefs(), secs
	}
	makeBand := func(
		sigFn func(sid, cwd string, sv *state.SessionView) uint64,
		filterFn func(prefs envview.Prefs, secs []envview.SectionSnapshot) []envview.SectionSnapshot,
		trackSession bool,
	) envview.CardBandSource {
		var lastSig uint64
		var lastSID string
		var lastVis bool
		var hasInit bool
		var cached []envview.SectionSnapshot
		return envview.CardBandSource{
			Key: func() envview.CardBandKey {
				sid, sv := readSess()
				cwd := a.SessionCWD(sid)
				sig := sigFn(sid, cwd, sv)
				bandSID := ""
				if trackSession {
					bandSID = sid
				}
				if !hasInit || sig != lastSig || bandSID != lastSID {
					hasInit, lastSig, lastSID = true, sig, bandSID
					cached = ui.Untrack(func() []envview.SectionSnapshot {
						if sid == "" || sv == nil {
							return nil
						}
						prefs, secs := buildAllSections(sid, sv)
						return filterFn(prefs, secs)
					})
					lastVis = len(cached) > 0
				}
				if !lastVis {
					return envview.CardBandKey{Sig: 0, HasVisible: false, SessionID: bandSID}
				}
				return envview.CardBandKey{Sig: sig, HasVisible: true, SessionID: bandSID}
			},
			Build: func() []envview.SectionSnapshot {
				return cached
			},
		}
	}
	envview.BuildCardLive(envState, envview.CardLiveSpec{
		Context: func() envview.ContextHost {
			_ = a.Signals.Watch(kit.DomainSettings)
			_ = a.OverlaySignals().EnvCardRev.Get()
			sid, _ := readSess()
			return envview.ContextHost{
				SessionID: sid,
				CWD:       a.SessionCWD(sid),
				Reduced:   a.ReduceMotion(),
				Prefs: func() envview.Prefs {
					_ = a.Signals.Watch(kit.DomainSettings)
					_ = a.OverlaySignals().EnvCardRev.Get()
					return a.Prefs.EnvironmentCardPrefs()
				},
				OnSavePrefs:     a.saveEnvironmentCardPrefs,
				Mode:            envview.ModeDocked,
				HasOpenSubMenu:  func() bool { return envRt.ScriptsMenuOpen || envRt.PluginsMenuOpen },
				OnCloseSubMenus: func() { envRt.CloseMenus() },
			}
		},
		MaxAvailHeight: func() float32 {
			_ = a.Signals.Watch(kit.DomainLayout)
			_ = envState.Version()
			sh := float32(0)
			if cp != nil {
				sh = max(cp.StageH, cp.PaneRect.H)
			}
			if sh <= 0 {
				sh = a.ChatSplit.StageH
			}
			if sh <= 0 {
				return 0
			}
			avail := sh - 24
			if envState.RightPlanDocked && envState.RightPlanHeight > 0 {
				avail = max(float32(180), avail-envState.RightPlanHeight-12)
			}
			return max(float32(140), avail)
		},
		Quick: makeBand(func(_, cwd string, _ *state.SessionView) uint64 {
			return a.watchEnvBandQuickSig(c, cwd, envRt)
		}, func(prefs envview.Prefs, secs []envview.SectionSnapshot) []envview.SectionSnapshot {
			var out []envview.SectionSnapshot
			for _, sec := range envview.VisibleSectionsByPlace(prefs, secs, envview.PlaceHead) {
				if sec.Order < 0 {
					out = append(out, sec)
				}
			}
			return out
		}, false),
		Head: makeBand(func(sid, cwd string, _ *state.SessionView) uint64 {
			return a.watchEnvBandHeadSig(c, sid, cwd, envState, envRt)
		}, func(prefs envview.Prefs, secs []envview.SectionSnapshot) []envview.SectionSnapshot {
			var out []envview.SectionSnapshot
			for _, sec := range envview.VisibleSectionsByPlace(prefs, secs, envview.PlaceHead) {
				if sec.Order >= 0 {
					out = append(out, sec)
				}
			}
			return out
		}, false),
		VCS: makeBand(func(_, cwd string, _ *state.SessionView) uint64 {
			return a.watchEnvBandVCSSig(c, cwd, envState)
		}, func(prefs envview.Prefs, secs []envview.SectionSnapshot) []envview.SectionSnapshot {
			return envview.VisibleSectionsByPlace(prefs, secs, envview.PlaceVCS)
		}, false),
		Body: makeBand(func(sid, _ string, sv *state.SessionView) uint64 {
			return a.watchEnvBandBodySig(c, sid, sv, envState, envRt)
		}, func(prefs envview.Prefs, secs []envview.SectionSnapshot) []envview.SectionSnapshot {
			bg := envview.VisibleSectionsByPlace(prefs, secs, envview.PlaceBackground)
			out := envview.VisibleSectionsByPlace(prefs, secs, envview.PlaceOutput)
			return append(bg, out...)
		}, true),
		Foot: makeBand(func(_, _ string, sv *state.SessionView) uint64 {
			return a.watchEnvBandFootSig(c, sv)
		}, func(prefs envview.Prefs, secs []envview.SectionSnapshot) []envview.SectionSnapshot {
			return envview.VisibleSectionsByPlace(prefs, secs, envview.PlaceFoot)
		}, true),
	})
}
