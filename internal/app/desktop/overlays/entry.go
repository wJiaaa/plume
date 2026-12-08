// entry.go 定义 overlays 原子业务包的控制器视图壳、浮层渲染构建表 OverlayBuilders、最小 Host 契约与对外公开入口。
package overlays

import (
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/desktop/media"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	envview "plume/internal/app/state/environment"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

var panelPopoutByCtx sync.Map

// OverlayBuilders 汇总所有由顶层壳层注入的跨业务域浮层与模态弹窗渲染器，取代原 state.Bus 上的 36 个 Build* 插槽。
type OverlayBuilders struct {
	BuildSidebarDrawer                   func(p theme.Palette, topInset float32)
	BuildSidebarShortcutsPicker          func(p theme.Palette)
	BuildSessionMenu                     func(p theme.Palette)
	BuildProjectMenu                     func(p theme.Palette)
	BuildProjectSortMenu                 func(p theme.Palette)
	BuildProjectPickerPopover            func(p theme.Palette)
	BuildBranchMenuPopover               func(p theme.Palette)
	BuildPermissionMenu                  func(p theme.Palette)
	BuildComposerAutocompletePopover     func(p theme.Palette)
	BuildThinkingMenu                    func(p theme.Palette)
	BuildPanelAddMenu                    func(p theme.Palette)
	BuildStartPaneOverlays               func(p theme.Palette)
	BuildModelMenu                       func(p theme.Palette)
	BuildDiagnosticsOverlays             func(p theme.Palette)
	BuildEnvCommitDialogOverlay          func(p theme.Palette)
	BuildSettingsOverlay                 func(p theme.Palette)
	BuildSettingsModelsOverlays          func(p theme.Palette)
	BuildCommandsSettingsOverlays        func(p theme.Palette)
	BuildPersonalizationSettingsOverlays func(p theme.Palette)
	BuildScriptsSettingsOverlays         func(p theme.Palette)
	BuildSettingsExtOverlays             func(p theme.Palette)
	BuildExtensionsOverlays              func(p theme.Palette)
	IsUpdateDialogOpen                   func() bool
	BuildUpdateDialog                    func(p theme.Palette)
	BuildSessionRenameDialog             func(p theme.Palette)
	BuildSessionDeleteDialog             func(p theme.Palette)
	BuildProjectFoldersDialog            func(p theme.Palette)
	BuildProjectRemoveDialog             func(p theme.Palette)
	BuildProjectCreateDialog             func(p theme.Palette)
	BuildFullAccessConfirmDialog         func(p theme.Palette)
	BuildStorageAndArchiveConfirmDialogs func(p theme.Palette)
	BuildTerminalCloseConfirmDialog      func(p theme.Palette)
	BuildTerminalRenameDialog            func(p theme.Palette)
	BuildFilesConfirmDialogs             func(p theme.Palette)
	BuildFileCandidatesPopover           func(p theme.Palette)
	BuildModelSwitchConfirmDialog        func(p theme.Palette)
	BuildSkinStudioQuickPopover          func(p theme.Palette)
	BuildRailMeterPopover                func(p theme.Palette)
	BuildSkinStudioOverlay               func(p theme.Palette)
	BuildSkinStudioDialogs               func(p theme.Palette)
	BuildSidebarHoverCard                func(p theme.Palette, topInset float32)
	BuildSidebarCarriedPill              func(p theme.Palette)
}

// Host 定义全局浮层、命令面板、通知中心与环境卡片所需的最小跨大域回调契约。
type Host struct {
	Builders *OverlayBuilders
	Annotate *deskannotate.Host

	AddProjectFromDialog         func()
	ChooseSkinStudioSystemTheme  func(source mygo.ThemeSource)
	ConfirmRevertMessage         func()
	ContextUsageForSession       func(sessionID string) (state.ContextUsageInfo, bool)
	CurrentContextUsage          func() (state.ContextUsageInfo, bool)
	DeleteAllArchivedSessions    func()
	ExecuteDeliveryUndo          func()
	ExecuteRevertWithFiles       func(undoFiles bool)
	HasActiveStudioSkin          func() bool
	HasPendingApprovalForSession func(sessionID string) bool
	IsSessionVisible             func(sessionID string) bool
	NewChatInProject             func(projectID string)
	NotifyPopoutWindows          func()
	OpenFilePreview              func(filePath string)
	OpenFilesPanel               func()
	OpenGitPanel                 func()
	OpenLightboxAnnotate         func(srcPath string, fromBubble bool, sessionID string)
	OpenMemoryFilePreview        func(path, title string)
	OpenPlanPanel                func(sessionID, reqID, title, filePath, md string)
	OpenScriptEditor             func(projectID, scriptID string)
	OpenScriptsSettings          func(projectID string)
	OpenSession                  func(sessionID string)
	OpenSkinStudio               func()
	OpenTasksPanel               func(locateJobID string)
	OpenTracePanel               func(sessionID string)
	OpenURL                      func(rawURL, sessionID string, forceExternal bool) error
	PopulateEnvironmentGitHost   func(host *envview.Host, cwd string)
	ProjectNameForSession        func(s session.Summary) string
	RetryLastTurn                func()
	RetryLastTurnFor             func(sessionID string)
	RevealProjectScript          func(sessionID, jobID string)
	RunProjectScript             func(sessionID, projectID, cwd, scriptID string)
	SetSessionArchived           func(id string, archived bool)
	SetSessionPinned             func(id string, pinned bool)
	StopProjectScript            func(sessionID, jobID string)
	TogglePanelKindShortcut      func(kind state.PanelTabKind)
	TriggerEndpointDiscovery     func(sessionID string)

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
func BuildEnvironmentCard(a *state.App, h *Host, sv *state.SessionView, width float32, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentCard(sv, width, p)
}

// BuildEnvironmentOverlays 渲染环境卡片关联的确认框与弹出浮层。
func BuildEnvironmentOverlays(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentOverlays(p)
}

// BuildEnvironmentToggle 渲染会话顶栏右侧的环境卡片开关按钮。
func BuildEnvironmentToggle(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentToggle(p)
}

// BuildEnvironmentToggleFor 为指定分屏会话渲染带窗格键隔离的环境卡片开关按钮。
func BuildEnvironmentToggleFor(a *state.App, h *Host, p theme.Palette, sessionID, keyPrefix string, focused bool) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentToggleFor(p, sessionID, keyPrefix, focused)
}

// BuildEnvironmentToggleForPane 为独立会话窗或指定窗格渲染使用独立 EnvCard 状态的环境卡片开关按钮。
func BuildEnvironmentToggleForPane(a *state.App, h *Host, p theme.Palette, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentToggleForPane(p, cp)
}

// BuildGlobalOverlays 统一挂载主窗口常驻浮层、菜单、弹窗与灯箱。
func BuildGlobalOverlays(a *state.App, h *Host, p theme.Palette, drawerTop float32) {
	(&view{App: a, host: h.orEmpty()}).buildGlobalOverlays(p, drawerTop)
}

// BuildSessionWindowOverlays 为独立会话弹出窗口挂载归属该窗格的输入弹层、确认框与看图灯箱。
func BuildSessionWindowOverlays(a *state.App, h *Host, p theme.Palette, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildSessionWindowOverlays(p, cp)
}

// BuildToastViewportAt 在指定顶部内边距处挂载顶部居中 Toast 通知视口。
func BuildToastViewportAt(a *state.App, p theme.Palette, topPad float32) {
	(&view{App: a}).buildToastViewportAt(p, topPad)
}

// CmdKEntries 按查询词过滤并生成当前 Cmd+K 命令面板的动作条目列表。
func CmdKEntries(a *state.App, h *Host, m locales.Messages, query string) []CmdKEntry {
	return (&view{App: a, host: h.orEmpty()}).cmdKEntries(m, query)
}

// NotificationEntries 汇总当前会话、子会话归并与插件贡献的活动栏通知条目。
func NotificationEntries(a *state.App, h *Host, m locales.Messages, p theme.Palette) []NotificationEntry {
	return (&view{App: a, host: h.orEmpty()}).notificationEntries(m, p)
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
func BuildPanelWindowLightbox(a *state.App, h *Host, p theme.Palette, paneID string) {
	ui.Overlay(func() {})
	if a == nil || paneID == "" {
		return
	}
	(&view{App: a, host: h.orEmpty()}).buildImageLightboxFor(p, func(lb *state.ImageLightboxState) bool {
		return lb != nil && len(lb.Images) > 0 && lb.PaneID == paneID
	})
}

// lightboxSourceIntrinsicSize 读取位图物理像素或矢量图逻辑尺寸。
func lightboxSourceIntrinsicSize(src ui.ImageSource) (w, h float32, isVector bool) {
	switch v := src.(type) {
	case *ui.Bitmap:
		if v != nil {
			bw, bh := v.Size()
			return float32(bw), float32(bh), false
		}
	case *ui.SVG:
		if v != nil {
			sw, sh := v.Size()
			return sw, sh, true
		}
	case interface{ Size() (int, int) }:
		bw, bh := v.Size()
		return float32(bw), float32(bh), false
	case interface{ Size() (float32, float32) }:
		sw, sh := v.Size()
		return sw, sh, true
	}
	return 0, 0, false
}

// ComputeLightboxDisplaySize 按自然逻辑尺寸计算灯箱初始展示尺寸与真实适配比例：大图等比缩进视口，小图默认 1:1 清晰居中绝不暴拉发糊。
func ComputeLightboxDisplaySize(pxW, pxH float32, isVector bool, dpr, maxW, maxH float32) (dispW, dispH, fitScale float32) {
	if pxW <= 0 || pxH <= 0 || maxW <= 0 || maxH <= 0 {
		return 0, 0, 1
	}
	natW, natH := pxW, pxH
	if !isVector {
		if dpr < 1 {
			dpr = 1
		}
		natW, natH = pxW/dpr, pxH/dpr
	}
	fitScale = min(float32(1), min(maxW/natW, maxH/natH))
	dispW, dispH = natW*fitScale, natH*fitScale
	const minLongSide float32 = 64
	if longSide := max(dispW, dispH); longSide > 0 && longSide < minLongSide {
		if up := min(minLongSide/longSide, min(maxW/dispW, maxH/dispH)); up > 1 {
			dispW, dispH, fitScale = dispW*up, dispH*up, fitScale*up
		}
	}
	return dispW, dispH, fitScale
}

type lightboxMotionState struct {
	wasOpen                       bool
	openedPtr                     *state.ImageLightboxState
	track                         anim.ImageFlightTrack
	slide                         anim.ImageSlideTrack
	lastImage                     state.LightboxImage
	lastSource                    ui.ImageSource
	lastRest                      ui.Rect
	lastScale, lastOffX, lastOffY float32
	origin                        anim.ImageFlightRect
	originIdx                     int
	sourcePath                    string
}

func (st *lightboxMotionState) syncOwnedSource(c *ui.Context, open bool) {
	if !open && st.track.Phase != anim.ImageFlightClosing {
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
) (open, flying, closing, sliding bool) {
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
			st.wasOpen, st.openedPtr, st.originIdx = true, lb, lb.Index
			st.lastRest = ui.Rect{}
			st.origin = anim.ImageFlightRect{Rect: cur.OriginRect, Radius: cur.OriginRadius}
			st.sourcePath = cur.Path
			st.slide.Reset()
			st.track.StartOpen(now, st.origin, anim.LightboxFlightDuration, anim.ImageFlightFallbackEnterDuration, reduced)
		} else if lb.Index != st.originIdx {
			st.originIdx = lb.Index
			st.origin = anim.ImageFlightRect{Rect: cur.OriginRect, Radius: cur.OriginRadius}
			st.sourcePath = cur.Path
			st.track.Settle()
		}
		st.lastImage, st.lastScale, st.lastOffX, st.lastOffY = cur, lb.Scale, lb.OffsetX, lb.OffsetY
		if src, _ := resolve(cur); src != nil {
			st.lastSource = src
		}
	} else if st.wasOpen {
		st.wasOpen, st.openedPtr = false, nil
		st.slide.Reset()
		var start anim.ImageFlightRect
		if st.track.Phase == anim.ImageFlightOpening {
			if curBox, _, _, ok := st.track.SampleVisual(now); ok && curBox.Valid() {
				start = curBox
			}
		}
		if !start.Valid() && st.lastRest.W > 0 && st.lastRest.H > 0 {
			start = anim.TransformedImageRect(st.lastRest, rCard, st.lastScale, st.lastOffX, st.lastOffY)
		}
		st.track.StartClose(now, start, st.origin, anim.LightboxFlightDuration, anim.ImageFlightFallbackExitDuration, reduced)
	}
	if reduced {
		st.slide.Reset()
		if open {
			st.track.Phase, st.track.StartPending, st.track.Duration = anim.ImageFlightSettled, false, 0
		} else {
			st.track.Reset()
		}
	}
	st.syncOwnedSource(c, open)
	return open, open && st.track.Phase == anim.ImageFlightOpening, !open && st.track.Phase == anim.ImageFlightClosing, open && st.slide.Active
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
	} else if lb.Scale > 1.01 || lb.OffsetX != 0 || lb.OffsetY != 0 {
		partingRect = anim.TransformedImageRect(st.lastRest, rCard, lb.Scale, lb.OffsetX, lb.OffsetY).Rect
	}
	if partingRect.W <= 0 || partingRect.H <= 0 {
		mw, mh := max(float32(200), ws.Width-120), max(float32(200), ws.Height-140)
		partingRect = ui.Rect{X: (ws.Width - mw) / 2, Y: (ws.Height - mh) / 2, W: mw, H: mh}
	}
	st.slide.Start(now, delta, max(partingRect.W, ws.Width*0.5)+anim.LightboxSlideGap, partingSrc, partingRect, rCard, reduced)
	lb.Index = (lb.Index + delta + len(lb.Images)) % len(lb.Images)
	cur := lb.Images[lb.Index]
	st.originIdx, st.origin, st.sourcePath = lb.Index, anim.ImageFlightRect{Rect: cur.OriginRect, Radius: cur.OriginRadius}, cur.Path
	st.track.Settle()
	st.lastImage = cur
	if src, _ := resolve(cur); src != nil {
		st.lastSource = src
	}
	st.syncOwnedSource(c, true)
}
