// lightbox.go 将 L2 全窗口连续图片灯箱（lightbox.View）封装为受控 TSX 组件 PlumeLightbox，
// 供任意外部 TSX 插件复用全窗口半透暗幕、原位飞入/回飞、多图横滑、GPU 缩放/平移与原生 Lucide 矢量毛玻璃工具条。
package media

import (
	"encoding/json"
	"math"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/overlay/lightbox"
	"plume/internal/ui/tokens/theme"
)

type plumeLightboxProps struct {
	Key             string    `json:"key,omitempty"`
	Open            bool      `json:"open,omitempty"`
	Index           int       `json:"index,omitempty"`
	Items           string    `json:"items,omitempty"`
	OriginRect      string    `json:"originRect,omitempty"`
	OriginRadius    float64   `json:"originRadius,omitempty"`
	FallbackMaxSide int       `json:"fallbackMaxSide,omitempty"`
	ImmediateClose  bool      `json:"immediateClose,omitempty"`
	Copied          bool      `json:"copied,omitempty"`
	OnClose         func()    `json:"onClose,omitempty"`
	OnIndexChange   func(int) `json:"onIndexChange,omitempty"`
	OnCloseComplete func()    `json:"onCloseComplete,omitempty"`
	OnAnnotate      func(int) `json:"onAnnotate,omitempty"`
	OnCopy          func(int) `json:"onCopy,omitempty"`
	OnSaveAs        func(int) `json:"onSaveAs,omitempty"`
}

type lightboxItemDTO struct {
	MediaRef     string  `json:"mediaRef,omitempty"`
	ImageRef     string  `json:"imageRef,omitempty"`
	FallbackRef  string  `json:"fallbackRef,omitempty"`
	Title        string  `json:"title,omitempty"`
	OriginRect   string  `json:"originRect,omitempty"`
	OriginRadius float64 `json:"originRadius,omitempty"`
}

type lightboxWatchSnap struct {
	open     bool
	idx      int
	itemsRaw string
}

type plumeLightboxCtrl struct {
	key               string
	h                 Hooks
	c                 *ui.Context
	r                 ui.Reader[theme.Palette]
	winSize           ui.Reader[ui.Size]
	watchReduced      func() bool
	originRectFn      func() string
	staticOriginRect  ui.Rect
	staticOriginRad   float32
	originRadiusFn    func() float64
	fallbackMaxSideFn func() float64
	immediateCloseFn  func() bool
	copiedFn          func() bool
	onClose           func(...any)
	onIndexChange     func(...any)
	onCloseComplete   func(...any)
	onAnnotate        func(...any)
	onCopy            func(...any)
	onSaveAs          func(...any)

	flight         lightbox.FlightController
	slide          lightbox.SlideTrack
	lastSource     ui.ImageSource
	lastRest       ui.Rect
	lastItem       lightboxItemDTO
	wasOpen        bool
	overlayEntered bool
	cachedRaw      string
	cachedItems    []lightboxItemDTO

	openSig        *ui.Signal[bool]
	animSig        *ui.Signal[bool]
	slidingSig     *ui.Signal[bool]
	idxSig         *ui.Signal[int]
	scaleSig       *ui.Signal[float32]
	offXSig        *ui.Signal[float32]
	offYSig        *ui.Signal[float32]
	fitScaleSig    *ui.Signal[float32]
	transformedSig *ui.Signal[bool]
	itemsRevSig    *ui.Signal[uint64]
}

func mountPlumeLightbox(p tsx.Props, h Hooks) {
	c := ui.Current()
	r := theme.Reader()
	if c == nil || r == nil {
		return
	}
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-lb")
	}
	openFn := p.BoolFunc("open", false)
	indexFn := p.FloatFunc("index", 0)
	itemsFn := p.StringFunc("items")
	originRectFn := p.StringFunc("originRect")
	staticRect, staticRad := parseAnyFlightRect(p, "originRect")
	reducedOf := theme.ReducedOf(r)

	ctrl := &plumeLightboxCtrl{
		key:               key,
		h:                 h,
		c:                 c,
		r:                 r,
		winSize:           c.Size(),
		watchReduced:      func() bool { return reducedOf() || h.reducedMotion() },
		originRectFn:      originRectFn,
		staticOriginRect:  staticRect,
		staticOriginRad:   staticRad,
		originRadiusFn:    p.FloatFunc("originRadius", 0),
		fallbackMaxSideFn: p.FloatFunc("fallbackMaxSide", 0),
		immediateCloseFn:  p.BoolFunc("immediateClose", false),
		copiedFn:          p.BoolFunc("copied", false),
		onClose:           p.Callback("onClose"),
		onIndexChange:     p.Callback("onIndexChange"),
		onCloseComplete:   p.Callback("onCloseComplete"),
		onAnnotate:        p.Callback("onAnnotate"),
		onCopy:            p.Callback("onCopy"),
		onSaveAs:          p.Callback("onSaveAs"),
		openSig:           ui.NewSignal(false),
		animSig:           ui.NewSignal(false),
		slidingSig:        ui.NewSignal(false),
		idxSig:            ui.NewSignal(0),
		scaleSig:          ui.NewSignal[float32](1),
		offXSig:           ui.NewSignal[float32](0),
		offYSig:           ui.NewSignal[float32](0),
		fitScaleSig:       ui.NewSignal[float32](1),
		transformedSig:    ui.NewSignal(false),
		itemsRevSig:       ui.NewSignal[uint64](0),
	}

	readSnap := func() lightboxWatchSnap {
		return lightboxWatchSnap{
			open:     openFn(),
			idx:      int(math.Round(indexFn())),
			itemsRaw: itemsFn(),
		}
	}

	// 首帧初始态直接写入初始信号值，避免在视图构建体内调用 Signal.Set。
	initSnap := ui.Untrack(readSnap)
	initItems := ctrl.parseItems(initSnap.itemsRaw)
	if initSnap.open && len(initItems) > 0 {
		idx := max(0, min(len(initItems)-1, initSnap.idx))
		cur := initItems[idx]
		ctrl.wasOpen = true
		ctrl.enterOverlayOnce()
		ctrl.lastItem = cur
		ctrl.flight.StartOpen(c.Now(), ctrl.resolveOrigin(cur), ctrl.isReduced())
		if src, _ := ctrl.resolveItemSource(cur); src != nil {
			ctrl.lastSource = src
		}
		ctrl.idxSig = ui.NewSignal(idx)
		ctrl.itemsRevSig = ui.NewSignal[uint64](1)
		ctrl.animSig = ui.NewSignal(ctrl.flight.Animating())
		ctrl.openSig = ui.NewSignal(true)
	}

	ui.Watch(readSnap, func(next, prev lightboxWatchSnap) {
		ctrl.applySnap(next, prev)
	})
	ui.OnCleanup(func() {
		ctrl.leaveOverlayOnce()
		ctrl.flight.Reset()
		ctrl.slide.Reset()
		ctrl.lastSource = nil
	})

	lightbox.View(lightbox.ViewSpec{
		Key:     key,
		Flight:  &ctrl.flight,
		Slide:   &ctrl.slide,
		Open:    ctrl.openSig.Get,
		Reduced: ctrl.watchReduced,
		Index:   ctrl.idxSig.Get,
		Count: func() int {
			_ = ctrl.itemsRevSig.Get()
			return len(ctrl.cachedItems)
		},
		Scale:   ctrl.scaleSig.Get,
		OffsetX: ctrl.offXSig.Get,
		OffsetY: ctrl.offYSig.Get,
		RenderRevision: func() [2]uint64 {
			var imgRev uint64
			if ctrl.h.ImageReadyRev != nil {
				imgRev = ctrl.h.ImageReadyRev()
			}
			return [2]uint64{ctrl.itemsRevSig.Get(), imgRev}
		},
		ResolveSource: func(idx int) (ui.ImageSource, bool, string) {
			cur := ctrl.itemAt(idx)
			ctrl.lastItem = cur
			src, loading := ctrl.resolveItemSource(cur)
			return src, loading, cur.Title
		},
		FallbackView: func(loading bool, title string) {
			ui.Box().Style(s.Padding(24, 32), theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Float))
			})).Children(func() {
				ui.Text(func() string {
					if loading {
						return ctrl.h.messages().CommonLoading()
					}
					return ctrl.h.messages().LightboxLoadFailed(title)
				}).Style(s.FontSize(13), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })))
			})
		},
		OnFitScaleChanged: func(fit float32) {
			if math.Abs(float64(fit-ctrl.fitScaleSig.Peek())) > 0.005 {
				ctrl.fitScaleSig.Set(fit)
			}
		},
		OnRequestClose:   ctrl.requestClose,
		OnSetScale:       ctrl.setScale,
		OnPanDelta:       ctrl.panBy,
		OnResetTransform: ctrl.resetTransform,
		OnStepIndex:      ctrl.stepIndex,
		OnCloseComplete: func() {
			if !ctrl.openSig.Peek() && !ctrl.flight.Animating() {
				ctrl.lastSource = nil
			}
			ctrl.notifyCloseComplete()
		},
		AnimatingSig: ctrl.animSig,
		SlidingSig:   ctrl.slidingSig,
		LastSource:   &ctrl.lastSource,
		LastRest:     &ctrl.lastRest,
		Labels: lightbox.Labels{
			DialogLabel: func() string {
				return ctrl.h.messages().LightboxLabel(ctrl.itemAt(ctrl.idxSig.Get()).Title)
			},
		},
		RenderChrome: func(zoomIn, zoomOut func()) {
			ctrl.buildChromeBars(zoomIn, zoomOut)
		},
	})
}

func (ctrl *plumeLightboxCtrl) parseItems(raw string) []lightboxItemDTO {
	if raw == ctrl.cachedRaw {
		return ctrl.cachedItems
	}
	ctrl.cachedRaw = raw
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		ctrl.cachedItems = nil
		return nil
	}
	var items []lightboxItemDTO
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		ctrl.cachedItems = nil
		return nil
	}
	ctrl.cachedItems = items
	return items
}

func (ctrl *plumeLightboxCtrl) itemAt(idx int) lightboxItemDTO {
	if len(ctrl.cachedItems) == 0 {
		return ctrl.lastItem
	}
	if idx < 0 || idx >= len(ctrl.cachedItems) {
		return ctrl.cachedItems[0]
	}
	return ctrl.cachedItems[idx]
}

func (ctrl *plumeLightboxCtrl) isReduced() bool {
	return ui.Untrack(ctrl.watchReduced)
}

func (ctrl *plumeLightboxCtrl) enterOverlayOnce() {
	if !ctrl.overlayEntered {
		ctrl.overlayEntered = true
		ctrl.h.enterOverlay()
	}
}

func (ctrl *plumeLightboxCtrl) leaveOverlayOnce() {
	if ctrl.overlayEntered {
		ctrl.overlayEntered = false
		ctrl.h.leaveOverlay()
	}
}

func (ctrl *plumeLightboxCtrl) notifyCloseComplete() {
	if ctrl.onCloseComplete != nil && !ctrl.h.isClosed() {
		ctrl.onCloseComplete()
	}
}

func (ctrl *plumeLightboxCtrl) resolveOrigin(item lightboxItemDTO) lightbox.Origin {
	var rect ui.Rect
	var parsedRad float32
	var ok bool
	if item.OriginRect != "" {
		rect, parsedRad, ok = parseFlightRectString(item.OriginRect)
	}
	if !ok {
		raw := ui.Untrack(ctrl.originRectFn)
		if rect, parsedRad, ok = parseFlightRectString(raw); !ok && ctrl.staticOriginRect.W > 0 && ctrl.staticOriginRect.H > 0 {
			rect, parsedRad, ok = ctrl.staticOriginRect, ctrl.staticOriginRad, true
		}
	}
	if !ok {
		return lightbox.Origin{}
	}
	rad := float32(ui.Untrack(ctrl.originRadiusFn))
	if rad <= 0 && item.OriginRadius > 0 {
		rad = float32(item.OriginRadius)
	}
	if rad <= 0 {
		rad = parsedRad
	}
	if rad <= 0 {
		rad = ctrl.r.Peek().RCard
	}
	return lightbox.OriginFromRect(rect, ui.Rect{}, rad)
}

func (ctrl *plumeLightboxCtrl) resolveItemSource(item lightboxItemDTO) (ui.ImageSource, bool) {
	if ctrl.h.ResolveImageRef == nil {
		return nil, false
	}
	primary := strings.TrimSpace(item.MediaRef)
	if primary == "" {
		primary = strings.TrimSpace(item.ImageRef)
	}
	if primary == "" {
		return nil, false
	}
	pid := ctrl.h.PluginID
	if bmp, ready := ctrl.h.ResolveImageRef(pid, primary, 0); ready && bmp != nil {
		return bmp, false
	}
	fbSide := normalizeMaxSideValue(ui.Untrack(ctrl.fallbackMaxSideFn))
	fbRef := strings.TrimSpace(item.FallbackRef)
	if fbRef != "" && (fbRef != primary || fbSide > 0) {
		if bmp, ready := ctrl.h.ResolveImageRef(pid, fbRef, fbSide); ready && bmp != nil {
			return bmp, false
		}
	}
	sameRefSide := fbSide
	if sameRefSide <= 0 && strings.HasPrefix(primary, "media://") {
		sameRefSide = defaultFlightMediaFallbackMaxSide
	}
	if sameRefSide > 0 && !(fbRef == primary && sameRefSide == fbSide) {
		if bmp, ready := ctrl.h.ResolveImageRef(pid, primary, sameRefSide); ready && bmp != nil {
			return bmp, false
		}
	}
	return nil, true
}

func (ctrl *plumeLightboxCtrl) applySnap(next, prev lightboxWatchSnap) {
	items := ctrl.parseItems(next.itemsRaw)
	reduced := ctrl.isReduced()
	now := ctrl.c.Now()
	wantOpen := next.open && len(items) > 0

	if wantOpen {
		idx := max(0, min(len(items)-1, next.idx))
		cur := items[idx]
		if !ctrl.wasOpen {
			ctrl.wasOpen = true
			ctrl.enterOverlayOnce()
			ctrl.lastItem = cur
			ctrl.lastRest = ui.Rect{}
			ctrl.slide.Reset()
			ctrl.slidingSig.Set(false)
			ctrl.resetTransform()
			ctrl.flight.StartOpen(now, ctrl.resolveOrigin(cur), reduced)
			if src, _ := ctrl.resolveItemSource(cur); src != nil {
				ctrl.lastSource = src
			} else {
				ctrl.lastSource = nil
			}
			ctrl.idxSig.Set(idx)
			ctrl.itemsRevSig.Set(ctrl.itemsRevSig.Peek() + 1)
			ctrl.animSig.Set(ctrl.flight.Animating())
			ctrl.openSig.Set(true)
			return
		}
		if next.itemsRaw != prev.itemsRaw {
			ctrl.itemsRevSig.Set(ctrl.itemsRevSig.Peek() + 1)
		}
		if idx != ctrl.idxSig.Peek() {
			ctrl.lastItem = cur
			ctrl.flight.Settle()
			ctrl.animSig.Set(false)
			ctrl.resetTransform()
			if src, _ := ctrl.resolveItemSource(cur); src != nil {
				ctrl.lastSource = src
			} else {
				ctrl.lastSource = nil
			}
			ctrl.lastRest = ui.Rect{}
			ctrl.idxSig.Set(idx)
		}
		return
	}

	if ctrl.wasOpen {
		ctrl.wasOpen = false
		ctrl.leaveOverlayOnce()
		ctrl.slide.Reset()
		ctrl.slidingSig.Set(false)
		imm := ui.Untrack(ctrl.immediateCloseFn)
		origin := ctrl.resolveOrigin(ctrl.lastItem)
		ctrl.flight.StartClose(
			now,
			ctrl.lastRest,
			ctrl.r.Peek().RCard,
			ctrl.scaleSig.Peek(),
			ctrl.offXSig.Peek(),
			ctrl.offYSig.Peek(),
			origin,
			reduced || imm,
		)
		ctrl.animSig.Set(ctrl.flight.Animating())
		ctrl.openSig.Set(false)
		if !ctrl.flight.Animating() {
			ctrl.lastSource = nil
			ctrl.notifyCloseComplete()
		}
	}
}

func (ctrl *plumeLightboxCtrl) requestClose() {
	ctrl.h.markTrustedInput()
	if ctrl.onClose != nil && !ctrl.h.isClosed() {
		ctrl.onClose()
	}
}

func (ctrl *plumeLightboxCtrl) setScale(nextScale float32) {
	clamped := min(float32(5.0), max(float32(0.25), nextScale))
	ctrl.scaleSig.Set(clamped)
	if clamped <= 1.01 {
		ctrl.offXSig.Set(0)
		ctrl.offYSig.Set(0)
	}
	ctrl.transformedSig.Set(lightbox.IsTransformed(clamped, ctrl.offXSig.Peek(), ctrl.offYSig.Peek()))
}

func (ctrl *plumeLightboxCtrl) panBy(dx, dy float32) {
	nx := ctrl.offXSig.Peek() + dx
	ny := ctrl.offYSig.Peek() + dy
	ctrl.offXSig.Set(nx)
	ctrl.offYSig.Set(ny)
	ctrl.transformedSig.Set(lightbox.IsTransformed(ctrl.scaleSig.Peek(), nx, ny))
}

func (ctrl *plumeLightboxCtrl) resetTransform() {
	ctrl.scaleSig.Set(1)
	ctrl.offXSig.Set(0)
	ctrl.offYSig.Set(0)
	ctrl.transformedSig.Set(false)
}

func (ctrl *plumeLightboxCtrl) stepIndex(delta int) {
	if !ctrl.openSig.Peek() || len(ctrl.cachedItems) <= 1 {
		return
	}
	ctrl.h.markTrustedInput()
	curIdx := ctrl.idxSig.Peek()
	nextIdx := (curIdx + delta + len(ctrl.cachedItems)) % len(ctrl.cachedItems)
	now := ctrl.c.Now()
	ws := ctrl.winSize.Peek()
	rCard := ctrl.r.Peek().RCard
	partingSrc := ctrl.lastSource
	partingRect := ctrl.slide.PartingRectAt(now, ctrl.lastRest, rCard, ctrl.scaleSig.Peek(), ctrl.offXSig.Peek(), ctrl.offYSig.Peek())
	if partingRect.W <= 0 || partingRect.H <= 0 {
		mw, mh := max(float32(200), ws.Width-120), max(float32(200), ws.Height-140)
		partingRect = ui.Rect{X: (ws.Width - mw) / 2, Y: (ws.Height - mh) / 2, W: mw, H: mh}
	}
	ctrl.slide.Start(now, delta, ws.Width, partingSrc, partingRect, rCard, ctrl.isReduced())
	ctrl.flight.Settle()
	ctrl.animSig.Set(false)
	ctrl.resetTransform()
	cur := ctrl.cachedItems[nextIdx]
	ctrl.lastItem = cur
	// 切图时无条件同步新源并清空旧图矩形，避免异步解码未完成时复绘旧图或首帧沿用旧尺寸。
	src, _ := ctrl.resolveItemSource(cur)
	ctrl.lastSource = src
	ctrl.lastRest = ui.Rect{}
	ctrl.idxSig.Set(nextIdx)
	ctrl.slidingSig.Set(ctrl.slide.Active)
	if ctrl.onIndexChange != nil && !ctrl.h.isClosed() {
		ctrl.onIndexChange(nextIdx)
	}
}
