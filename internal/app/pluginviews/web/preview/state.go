// state.go 承载交互网页预览视图的挂载级零锁控制器 surfaceController：
// 管理挂载生命周期、可见即可用的自动激活、140ms 拖宽防抖、手势输入观察与共享错态恢复条。
package preview

import (
	"math"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	resizeDebounce = 140 * time.Millisecond
	defaultHeight  = 320

	eventSurfaceUpdated = "web_surface.updated"
	eventSurfaceCapture = "web_surface.captured"

	actionActivate        = "activate"
	actionDeactivate      = "deactivate"
	actionMoveToPanel     = "move_to_panel"
	actionReturnFromPanel = "return_from_panel"
	actionCaptureCopy     = "capture_copy"
	actionReload          = "reload"
	actionClose           = "close"
)

type widthRenderState struct {
	effectiveW float32
	debouncing bool
}

// surfaceController 维护单个已挂载卡片或面板实例的纯主线程交互状态（零互斥锁）。
type surfaceController struct {
	view        pluginsurface.View
	deps        Deps
	ctx         *ui.Context
	r           ui.Reader[theme.Palette]
	viewKey     string
	isPanel     bool
	fixedSnapID string
	fallbackTtl string

	disposed    bool
	mountSeq    uint64
	stateGen    uint64
	viewportGen uint64

	lastState          pluginapi.WebSurfaceStateResponse
	activeInChat       bool
	placedOnce         bool // 本次挂载是否已经自动激活过；被让位后不再自动抢回，避免多块网页互相挤占
	returnedToChat     bool
	returnedSnapID     string
	busyAction         string
	lastErr            string
	lastErrUnavailable bool
	panelAutoActSnapID string

	// 140ms 拖宽防抖状态（仅在受控视口存活时生效；静帧与移入面板态即时提交最新宽度）。
	committedW       float32
	pendingW         float32
	widthDebouncing  bool
	widthTimerCancel func()

	revSig    *ui.Signal[uint64]
	widthSig  *ui.Signal[widthRenderState]
	heightSig *ui.Signal[float32]
	hoverSig  *ui.Signal[bool]
}

func newSurfaceController(
	v pluginsurface.View,
	deps Deps,
	viewKey string,
	isPanel bool,
	initialArt *pluginapi.PreviewArtifactView,
	fixedSnapID string,
	fallbackTitle string,
) *surfaceController {
	c := ui.Current()
	st := pluginapi.WebSurfaceStateResponse{Mode: "preview"}
	if initialArt != nil && strings.TrimSpace(initialArt.SnapshotID) != "" {
		st.ActiveID = strings.TrimSpace(initialArt.SnapshotID)
		st.Artifacts = []pluginapi.PreviewArtifactView{*initialArt}
	} else if fixedSnapID != "" {
		st.ActiveID = fixedSnapID
	}

	initW := readWidthUntracked(v, c)
	sc := &surfaceController{
		view:        v,
		deps:        deps,
		ctx:         c,
		r:           theme.Reader(),
		viewKey:     viewKey,
		isPanel:     isPanel,
		fixedSnapID: strings.TrimSpace(fixedSnapID),
		fallbackTtl: strings.TrimSpace(fallbackTitle),
		mountSeq:    v.MountSeq,
		lastState:   st,
		committedW:  initW,
		pendingW:    initW,
		revSig:      ui.NewSignal[uint64](0),
		widthSig:    ui.NewSignal(widthRenderState{effectiveW: initW}),
		heightSig:   ui.NewSignal(cardHeightOf(initialArt)),
		hoverSig:    ui.NewSignal(false),
	}
	return sc
}

// cardHeightOf 取网页内容的高度；还不知道时先留出默认高度。
func cardHeightOf(art *pluginapi.PreviewArtifactView) float32 {
	if art == nil || art.Height <= 0 {
		return defaultHeight
	}
	return float32(art.Height)
}

func (sc *surfaceController) bindLifecycle() {
	var unsub func()
	if sc.view.Subscribe != nil {
		unsub = sc.view.Subscribe(sc.handleEvent)
	}
	ui.OnCleanup(func() {
		sc.disposed = true
		sc.cancelWidthTimer()
		if unsub != nil {
			unsub()
		}
	})

	// 监听容器宽度变化（跳过首帧同步回调）：活视口走 140ms 防抖，非活视口态即时贴合容器宽度。
	firstWidth := true
	ui.Watch(sc.readWidth, func(nextW, _ float32) {
		if firstWidth {
			firstWidth = false
			return
		}
		if sc.disposed {
			return
		}
		sc.onWidthChanged(nextW)
	})

	// 监听可见性与焦点态变化（跳过首帧同步回调）：只同步挂载状态并在重新可见时补上激活；切走窗口不销毁网页，回来时操作进度还在。
	firstVis := true
	ui.Watch(func() [2]bool {
		return [2]bool{sc.readVisible(), sc.readFocused()}
	}, func(cur, prev [2]bool) {
		if firstVis {
			firstVis = false
			return
		}
		if sc.disposed || cur == prev {
			return
		}
		sc.onVisibilityFocusChanged(cur[0], cur[1], cur[0] != prev[0])
	})

	// 因为视图构建期内同步写信号会触发 OwnedWrites，所以首屏 sync_mount 与 state 拉取经 c.Post 派发。
	if sc.ctx != nil {
		sc.ctx.Post(func() {
			if sc.disposed {
				return
			}
			vis := sc.peekVisible()
			foc := sc.peekFocused()
			sc.postSyncMount(vis, vis && foc)
			sc.loadState()
		})
	}
}

func (sc *surfaceController) bump() {
	if sc.disposed {
		return
	}
	sc.revSig.Set(sc.revSig.Peek() + 1)
}

func (sc *surfaceController) readWidth() float32 {
	if sc.view.Width != nil {
		return sc.view.Width.Get()
	}
	if sc.ctx != nil {
		return sc.ctx.Size().Get().Width
	}
	return 0
}

func readWidthUntracked(v pluginsurface.View, c *ui.Context) float32 {
	if v.Width != nil {
		return ui.Untrack(v.Width.Get)
	}
	if c != nil {
		return ui.Untrack(func() float32 { return c.Size().Get().Width })
	}
	return 0
}

func (sc *surfaceController) peekWidth() float32 {
	return readWidthUntracked(sc.view, sc.ctx)
}

func (sc *surfaceController) peekHeight() float32 {
	if sc.view.Height != nil {
		return ui.Untrack(sc.view.Height.Get)
	}
	if sc.ctx != nil {
		return ui.Untrack(func() float32 { return sc.ctx.Size().Get().Height })
	}
	return 0
}

func (sc *surfaceController) readVisible() bool {
	vis := true
	if sc.view.Shown != nil {
		vis = sc.view.Shown.Get()
	}
	if sc.ctx != nil && sc.ctx.WindowHidden().Get() {
		vis = false
	}
	return vis
}

func (sc *surfaceController) peekVisible() bool {
	return ui.Untrack(sc.readVisible)
}

func (sc *surfaceController) readFocused() bool {
	// 订阅主窗激活态信号以响应失焦/复焦；若宿主注入了覆盖独立副窗的 deps.Focused，则以其结果为准。
	winActive := true
	if sc.ctx != nil {
		winActive = sc.ctx.WindowActive().Get()
	}
	if sc.deps.Focused != nil {
		return sc.deps.Focused()
	}
	return winActive
}

func (sc *surfaceController) peekFocused() bool {
	return ui.Untrack(sc.readFocused)
}

func (sc *surfaceController) activeArtifact() *pluginapi.PreviewArtifactView {
	if sc.fixedSnapID != "" {
		for i := range sc.lastState.Artifacts {
			if sc.lastState.Artifacts[i].SnapshotID == sc.fixedSnapID {
				return &sc.lastState.Artifacts[i]
			}
		}
		return nil
	}
	if len(sc.lastState.Artifacts) == 0 {
		return nil
	}
	if id := strings.TrimSpace(sc.lastState.ActiveID); id != "" {
		if idx := slices.IndexFunc(sc.lastState.Artifacts, func(a pluginapi.PreviewArtifactView) bool {
			return a.SnapshotID == id
		}); idx >= 0 {
			return &sc.lastState.Artifacts[idx]
		}
	}
	for i := len(sc.lastState.Artifacts) - 1; i >= 0; i-- {
		if sc.lastState.Artifacts[i].Published {
			return &sc.lastState.Artifacts[i]
		}
	}
	return &sc.lastState.Artifacts[len(sc.lastState.Artifacts)-1]
}

func (sc *surfaceController) currentSnapID() string {
	if sc.fixedSnapID != "" {
		return sc.fixedSnapID
	}
	if art := sc.activeArtifact(); art != nil {
		return art.SnapshotID
	}
	return strings.TrimSpace(sc.lastState.ActiveID)
}

func (sc *surfaceController) isMovedToPanel() bool {
	if sc.isPanel {
		return false
	}
	art := sc.activeArtifact()
	return art != nil && art.InPanel
}

func (sc *surfaceController) hasViewport() bool {
	if sc.deps.BuildViewport == nil {
		return false
	}
	if sc.deps.WebViewAvailable != nil && !sc.deps.WebViewAvailable() {
		return false
	}
	return true
}

func (sc *surfaceController) isViewportActiveNow() bool {
	snapID := sc.currentSnapID()
	if snapID == "" || !sc.hasViewport() {
		return false
	}
	if !sc.peekVisible() {
		return false
	}
	if sc.isPanel {
		return !sc.returnedToChat && sc.activeArtifact() != nil
	}
	return sc.activeInChat && !sc.isMovedToPanel()
}

func (sc *surfaceController) maybeAutoActivatePanel() {
	if !sc.isPanel || sc.disposed || sc.returnedToChat || !sc.hasViewport() || sc.deps.HasLiveHandle == nil {
		return
	}
	if !sc.peekVisible() {
		return
	}
	art := sc.activeArtifact()
	if art == nil || strings.TrimSpace(art.SnapshotID) == "" {
		return
	}
	snapID := strings.TrimSpace(art.SnapshotID)
	if sc.deps.HasLiveHandle(snapID) {
		sc.panelAutoActSnapID = ""
		return
	}
	if sc.panelAutoActSnapID == snapID || sc.busyAction == actionMoveToPanel {
		return
	}
	sc.panelAutoActSnapID = snapID
	sc.sendAction(actionMoveToPanel, snapID, nil, false)
}

func (sc *surfaceController) cancelWidthTimer() {
	if sc.widthTimerCancel != nil {
		sc.widthTimerCancel()
		sc.widthTimerCancel = nil
	}
}

func (sc *surfaceController) commitWidthImmediate(w float32) {
	sc.cancelWidthTimer()
	if w > 0 {
		sc.committedW = w
		sc.pendingW = w
	}
	sc.widthDebouncing = false
	sc.widthSig.Set(widthRenderState{effectiveW: sc.committedW, debouncing: false})
}

func (sc *surfaceController) onWidthChanged(nextW float32) {
	if nextW <= 0 {
		return
	}
	if !sc.isViewportActiveNow() {
		sc.commitWidthImmediate(nextW)
		return
	}
	if sc.committedW <= 0 || math.Abs(float64(nextW-sc.committedW)) < 1.0 {
		sc.commitWidthImmediate(nextW)
		return
	}
	sc.pendingW = nextW
	sc.widthDebouncing = true
	sc.widthSig.Set(widthRenderState{effectiveW: sc.committedW, debouncing: true})
	sc.cancelWidthTimer()
	if sc.ctx == nil {
		sc.commitWidthImmediate(nextW)
		return
	}
	sc.widthTimerCancel = sc.ctx.After(resizeDebounce, func() {
		if sc.disposed {
			return
		}
		sc.widthTimerCancel = nil
		sc.committedW = sc.pendingW
		sc.widthDebouncing = false
		sc.widthSig.Set(widthRenderState{effectiveW: sc.committedW, debouncing: false})
		vis := sc.peekVisible()
		foc := sc.peekFocused()
		sc.postSyncMount(vis, vis && foc)
	})
}

func (sc *surfaceController) onVisibilityFocusChanged(vis, foc, visChanged bool) {
	sc.postSyncMount(vis, vis && foc)
	if !visChanged {
		return
	}
	if !vis {
		sc.commitWidthImmediate(sc.peekWidth())
	} else if sc.isPanel {
		sc.panelAutoActSnapID = ""
		sc.maybeAutoActivatePanel()
	} else {
		sc.activateInPlace()
	}
	sc.bump()
}

// forgetHover 在网页收起后清掉它上报的悬停，否则操作按钮会一直停在那里。
func (sc *surfaceController) forgetHover() {
	if sc.ctx == nil || sc.disposed {
		return
	}
	sc.ctx.Post(func() {
		if !sc.disposed {
			sc.hoverSig.Set(false)
		}
	})
}

// isLive 报告网页当前是否真的开着；同时打开的网页有上限，最久没看的会让位并退回静态画面。
func (sc *surfaceController) isLive() bool {
	if !sc.activeInChat || !sc.hasViewport() {
		return false
	}
	return sc.deps.HasLiveHandle == nil || sc.deps.HasLiveHandle(sc.currentSnapID())
}

// activateInPlace 让正文中的网页直接可用，不需要用户先点一下；它不授予页面任何手势权限。
func (sc *surfaceController) activateInPlace() {
	snapID := sc.currentSnapID()
	if sc.isPanel || sc.disposed || snapID == "" || !sc.hasViewport() || !sc.peekVisible() || sc.isMovedToPanel() || sc.isLive() {
		return
	}
	sc.sendAction(actionActivate, snapID, nil, false)
}

// resumeInChat 在网页从侧栏回到正文后接着可用。
func (sc *surfaceController) resumeInChat() {
	sc.activeInChat = false
	sc.placedOnce = true
	sc.activateInPlace()
}

func (sc *surfaceController) clearError() {
	sc.lastErr = ""
	sc.lastErrUnavailable = false
}

func (sc *surfaceController) setErrorMessage(msg string) {
	trimmed := strings.TrimSpace(msg)
	if trimmed != "" {
		sc.lastErr = trimmed
		sc.lastErrUnavailable = false
		return
	}
	sc.lastErr = ""
	sc.lastErrUnavailable = true
}

func (sc *surfaceController) recoverFromError() {
	sc.clearError()
	sc.bump()
	sc.loadState()
	if snapID := sc.currentSnapID(); snapID != "" && sc.isViewportActiveNow() {
		sc.sendAction(actionReload, snapID, nil, false)
		return
	}
	sc.activateInPlace()
}

func (sc *surfaceController) observeLiveGesture(snapID string) func(ui.InputEvent) {
	return func(ev ui.InputEvent) {
		if sc.deps.MarkGesture != nil && isRealGestureEvent(ev) {
			sc.deps.MarkGesture(snapID)
		}
	}
}

type errorBarKey struct {
	msg         string
	unavailable bool
}

func (sc *surfaceController) buildErrorBar(keyPrefix string) {
	ui.DynamicOn(func() errorBarKey {
		_ = sc.revSig.Get()
		return errorBarKey{msg: sc.lastErr, unavailable: sc.lastErrUnavailable}
	}, func(ek errorBarKey) {
		if ek.msg == "" && !ek.unavailable {
			return
		}
		textFn := func() string {
			if ek.msg != "" {
				return ek.msg
			}
			return locales.PreviewWebUnavailable()
		}
		ui.Row().Key(keyPrefix+"-err").Style(
			s.Width(s.Fill), s.Padding(theme.Space6, theme.Space10),
			s.Align(s.Center), s.Gap(theme.Space8), s.Background(s.Palette.Danger.Alpha(0.10)),
		).Children(func() {
			ui.Text(textFn).Style(
				s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0),
			)
			action.Button(action.ButtonSpec{
				Key:     keyPrefix + "-err-retry",
				Label:   locales.CommonRetry,
				Icon:    icons.RefreshCw,
				Tone:    action.ToneOutline,
				Size:    action.SizeXS,
				OnClick: sc.recoverFromError,
			})
		})
	})
}

func isRealGestureEvent(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputKeyDown:
		return true
	case ui.InputPointerUp:
		return !ev.Canceled
	default:
		return false
	}
}

func sanitizeKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "default"
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}
