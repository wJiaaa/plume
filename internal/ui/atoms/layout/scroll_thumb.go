// scroll_thumb.go 提供全站独立、视觉与交互完全统一的 macOS 风格 Overlay 滚动条与滚动块组件：
// 支持滚动活跃淡入、静止自动淡出、右缘无拦截唤醒（不可见时零吞点击、零打断内容悬停）、
// 悬停 4px→6px 平滑加宽、跟手拖拽、轨道上下点击翻页及越界橡皮筋弹性缩条。
package layout

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	overlayBarHoldDuration = 800 * time.Millisecond
	// 14px 热区在 Windows 10 4px 右缘缩放边框左侧仍保留 10px 稳定可抓区，同时维持视觉滑块 RightInset=2 不变。
	overlayBarHitWidth          = float32(14)
	overlayBarWakeWidth         = float32(14)
	overlayBarRestWidth         = float32(4)
	overlayBarHoverWidth        = float32(6)
	overlayBarMinThumb          = float32(28)
	overlayBarMinSquish         = float32(18)
	overlayBarDefaultRightInset = float32(2)
	overlayBarPageJumpRatio     = float32(0.85)
)

// OverlayScrollbarMetrics 定义 Plume 全站 Overlay 滚动条的权威几何、时序与透明度规格（单一事实源），
// 供原生滚动容器与嵌入式 WebView 覆层滚动条共享一致的视觉与交互手感。
type OverlayScrollbarMetrics struct {
	HoldMs        int
	HitWidth      float32
	WakeWidth     float32
	RestWidth     float32
	HoverWidth    float32
	MinThumb      float32
	RightInset    float32
	PageJumpRatio float32
	RestAlpha     float32
	HoverAlpha    float32
	DragAlpha     float32
}

// DefaultOverlayScrollbarMetrics 按主题深浅混合度返回全站统一 Overlay 滚动条权威规格。
func DefaultOverlayScrollbarMetrics(darkMix float32) OverlayScrollbarMetrics {
	return OverlayScrollbarMetrics{
		HoldMs:        int(overlayBarHoldDuration / time.Millisecond),
		HitWidth:      overlayBarHitWidth,
		WakeWidth:     overlayBarWakeWidth,
		RestWidth:     overlayBarRestWidth,
		HoverWidth:    overlayBarHoverWidth,
		MinThumb:      overlayBarMinThumb,
		RightInset:    overlayBarDefaultRightInset,
		PageJumpRatio: overlayBarPageJumpRatio,
		RestAlpha:     theme.Lerp(0.36, 0.44, darkMix),
		HoverAlpha:    theme.Lerp(0.60, 0.68, darkMix),
		DragAlpha:     theme.Lerp(0.74, 0.82, darkMix),
	}
}

// OverlayScrollbarSpec 描述独立竖向 Overlay 滚动条与滚动块组件的全部外观与联动参数。
type OverlayScrollbarSpec struct {
	Key            string
	State          *ui.ScrollState
	ScrollElement  ui.Element     // 可选滚动容器元素，供拖拽滑块时同步触发立即滚动
	ViewHeight     func() float32 // 视口高度读取器（nil 默认 0）
	Overscroll     func() float32 // 可选越界位移读取器（nil 默认 0）
	HostHovered    func() bool    // 可选宿主悬停状态读取器（nil 默认 false）
	EdgeHovered    func() bool    // 可选右缘热区悬停状态读取器（nil 默认 false）
	TopInset       float32
	BottomInset    func() float32
	RightInset     float32
	AlwaysShow     bool
	ShowOnHover    bool
	OnUserDrag     func()
	OnDragState    func(dragging bool)
	ScrollIntentFn func() (dir int, at time.Time)
	LiveY          func() float32  // 可选帧前实时竖向滚动位置读取器（nil 时回退到 State.Y）
	LiveMaxY       func() float32  // 可选帧前实时最大滚动量读取器（nil 时回退到 State.MaxY）
	OnJumpScroll   func(y float32) // 可选拖拽同步跳转回调（nil 时直接调 ScrollElement/State.ScrollTo）
}

type overlayScrollbarCfg struct {
	spec           OverlayScrollbarSpec
	barKey         string
	topInset       float32
	bottomInset    func() float32
	rightInset     float32
	readViewH      func() float32
	readY          func() float32
	readMaxY       func() float32
	readOverscroll func() float32
	readHostHov    func() bool
	readEdgeHot    func() bool
	onZoneLeave    func()
}

func normalizeOverlayScrollbarSpec(spec OverlayScrollbarSpec) overlayScrollbarCfg {
	cfg := overlayScrollbarCfg{
		spec:     spec,
		barKey:   spec.Key,
		topInset: max(float32(0), spec.TopInset),
		bottomInset: func() float32 {
			if spec.BottomInset != nil {
				return max(float32(0), spec.BottomInset())
			}
			return 0
		},
		rightInset:     spec.RightInset,
		readViewH:      spec.ViewHeight,
		readY:          spec.LiveY,
		readMaxY:       spec.LiveMaxY,
		readOverscroll: spec.Overscroll,
		readHostHov:    spec.HostHovered,
		readEdgeHot:    spec.EdgeHovered,
	}
	if cfg.rightInset <= 0 {
		cfg.rightInset = overlayBarDefaultRightInset
	}
	if cfg.barKey == "" {
		cfg.barKey = "plume-overlay-scrollbar"
	}
	if cfg.readViewH == nil {
		cfg.readViewH = func() float32 { return 0 }
	}
	if cfg.readY == nil {
		cfg.readY = spec.State.Y
	}
	if cfg.readMaxY == nil {
		cfg.readMaxY = spec.State.MaxY
	}
	if cfg.readOverscroll == nil {
		cfg.readOverscroll = func() float32 { return 0 }
	}
	if cfg.readHostHov == nil {
		cfg.readHostHov = func() bool { return false }
	}
	if cfg.readEdgeHot == nil {
		cfg.readEdgeHot = func() bool { return false }
	}
	return cfg
}

type overlayScrollbarRuntime struct {
	c         *ui.Context
	cfg       overlayScrollbarCfg
	st        *ui.ScrollState
	palReader ui.Reader[theme.Palette]
	reducedFn func() bool

	activeSig       *ui.Signal[bool]
	draggingSig     *ui.Signal[bool]
	zoneHoveredSig  *ui.Signal[bool]
	dragThumbTopSig *ui.Signal[float32]
	stab            *scrollbarStabilizer

	dragStartWinY     float32
	dragStartThumbTop float32
	dragStartThumbH   float32
	dragStartTravel   float32
	dragLastObsStY    float32
	dragTargetY       float32
	dragHitSnapEnd    bool

	cancelHold func()
	hasLastY   bool
	lastY      float32
	lastRest   float32 // 上次采样时离底部的距离

	metrics     *ui.Memo[overlayBarMetrics]
	easeTick    *ui.Signal[int] // 滑块还在平滑到位时逐帧推进
	opacityAnim *ui.Animated
	widthAnim   ui.Reader[float32]
	interactive *ui.Memo[bool]
}

func newOverlayScrollbarRuntime(
	c *ui.Context,
	cfg overlayScrollbarCfg,
	palReader ui.Reader[theme.Palette],
	reducedFn func() bool,
) *overlayScrollbarRuntime {
	rt := &overlayScrollbarRuntime{
		c:               c,
		cfg:             cfg,
		st:              cfg.spec.State,
		palReader:       palReader,
		reducedFn:       reducedFn,
		activeSig:       ui.NewSignal(false),
		draggingSig:     ui.NewSignal(false),
		zoneHoveredSig:  ui.NewSignal(false),
		dragThumbTopSig: ui.NewSignal(float32(0)),
		stab:            &scrollbarStabilizer{},
		easeTick:        ui.NewSignal(0),
	}
	ui.OnCleanup(func() {
		rt.stopHold()
		rt.setDragging(false)
	})
	rt.bindScrollWake()
	rt.bindMetricsAndMotion()
	return rt
}

func (rt *overlayScrollbarRuntime) setDragging(on bool) {
	if rt.draggingSig.Peek() == on {
		return
	}
	rt.draggingSig.Set(on)
	if rt.cfg.spec.OnDragState != nil {
		rt.cfg.spec.OnDragState(on)
	}
}

func (rt *overlayScrollbarRuntime) stopHold() {
	if rt.cancelHold != nil {
		rt.cancelHold()
		rt.cancelHold = nil
	}
}

func (rt *overlayScrollbarRuntime) bumpActive() {
	rt.activeSig.Set(true)
	rt.stopHold()
	rt.cancelHold = rt.c.After(overlayBarHoldDuration, func() {
		rt.cancelHold = nil
		rt.activeSig.Set(false)
	})
}

func (rt *overlayScrollbarRuntime) bindScrollWake() {
	// 监听滚动偏移与越界变化：发生真实移动时唤醒滚动条并在 800ms 静止后自动淡出。
	type scrollSample struct{ y, maxY, over float32 }
	ui.Watch(func() scrollSample {
		return scrollSample{y: rt.cfg.readY(), maxY: rt.cfg.readMaxY(), over: rt.cfg.readOverscroll()}
	}, func(cur, _ scrollSample) {
		rest := cur.maxY - cur.y
		// 离底部的距离没变，说明只是上方行高量准、历史载入或跟底增长，没有人在滚动，不该亮起滚动条。
		contentOnly := abs32(rest-rt.lastRest) <= 0.5 && !rt.userScrolledRecently()
		if !rt.hasLastY {
			rt.hasLastY = true
			rt.lastY = cur.y
		} else if abs32(cur.y-rt.lastY) > 0.25 {
			rt.lastY = cur.y
			if !contentOnly && !rt.draggingSig.Peek() {
				rt.bumpActive()
			}
		}
		rt.lastRest = rest
		if abs32(cur.over) >= 0.5 && !rt.draggingSig.Peek() {
			rt.bumpActive()
		}
	})
}

func (rt *overlayScrollbarRuntime) userScrolledRecently() bool {
	if rt.draggingSig.Peek() {
		return true
	}
	if rt.cfg.spec.ScrollIntentFn == nil {
		return false
	}
	dir, at := rt.cfg.spec.ScrollIntentFn()
	return dir != 0 && rt.c.Now().Sub(at) <= scrollbarIntentWindow
}

func (rt *overlayScrollbarRuntime) bindMetricsAndMotion() {
	rt.metrics = ui.NewMemo(func() overlayBarMetrics {
		// 拖拽期间由指尖 1:1 位置直接驱动滑块几何，彻底隔离流式 MaxY 暴涨与虚拟列表估算漂移引起的重排跳动。
		if rt.draggingSig.Get() && rt.dragStartTravel > 0 {
			return computeDraggedBarMetrics(rt.cfg.readViewH(), rt.cfg.topInset, rt.cfg.bottomInset(), rt.dragThumbTopSig.Get(), rt.dragStartThumbH, rt.dragStartTravel)
		}
		extDir, extAt := 0, time.Time{}
		if rt.cfg.spec.ScrollIntentFn != nil {
			extDir, extAt = rt.cfg.spec.ScrollIntentFn()
		}
		_ = rt.easeTick.Get()
		return rt.stab.resolve(scrollSampleInput{
			now: rt.c.Now(), viewH: rt.cfg.readViewH(), topInset: rt.cfg.topInset, bottomInset: rt.cfg.bottomInset(),
			scrollY: rt.cfg.readY(), maxY: rt.cfg.readMaxY(), overscroll: rt.cfg.readOverscroll(),
			snap: rt.reducedFn() || rt.opacityAnim == nil || rt.opacityAnim.Peek() <= 0.005, extDir: extDir, extAt: extAt,
		})
	})
	// 因为构建期不得写信号，平滑到位的续帧放在帧回调里；到位后返回 false 停钟。
	ease := ui.OnFrame(func(ui.Frame) bool {
		if !rt.stab.easing || rt.draggingSig.Peek() {
			return false
		}
		rt.easeTick.Set(rt.easeTick.Peek() + 1)
		return true
	})
	ui.Watch(rt.metrics.Get, func(overlayBarMetrics, overlayBarMetrics) {
		if rt.stab.easing {
			ease.Start()
		}
	})

	targetOpacityFn := func() float32 {
		dm := rt.palReader.Get().DarkMix
		switch {
		case rt.draggingSig.Get():
			return theme.Lerp(0.74, 0.82, dm)
		case rt.cfg.readEdgeHot() || rt.zoneHoveredSig.Get():
			return theme.Lerp(0.60, 0.68, dm)
		case rt.activeSig.Get() || rt.cfg.spec.AlwaysShow:
			return theme.Lerp(0.36, 0.44, dm)
		case rt.cfg.spec.ShowOnHover && rt.cfg.readHostHov():
			return theme.Lerp(0.28, 0.36, dm)
		default:
			return 0
		}
	}

	initOp := ui.Untrack(targetOpacityFn)
	rt.opacityAnim = ui.NewAnimated(initOp, ui.Animation{Duration: 150 * time.Millisecond, Ease: easeOut, NonMotion: true})
	ui.Watch(targetOpacityFn, func(target, _ float32) {
		dur := 150 * time.Millisecond
		if target == 0 {
			dur = 280 * time.Millisecond
		}
		theme.JumpOrAnimate(rt.opacityAnim, target, ui.Animation{Duration: dur, Ease: easeOut, NonMotion: true}, ui.Untrack(rt.reducedFn))
	})

	rt.widthAnim = theme.AnimateToOrJump(func() float32 {
		if rt.draggingSig.Get() || rt.cfg.readEdgeHot() || rt.zoneHoveredSig.Get() {
			return overlayBarHoverWidth
		}
		return overlayBarRestWidth
	}, ui.Animation{Duration: motion.DurationInstant, Ease: easeOut}, rt.reducedFn)

	// 可见即交互：滑块在屏幕可见（滚动唤醒、右缘唤醒、热区悬停、拖拽、常驻或 ShowOnHover）时挂载完整热区，
	// 静止隐身时 100% PassThrough，绝不吞右侧按钮点击。
	rt.interactive = ui.NewMemo(func() bool {
		return rt.draggingSig.Get() ||
			rt.activeSig.Get() ||
			rt.zoneHoveredSig.Get() ||
			rt.cfg.readEdgeHot() ||
			rt.cfg.spec.AlwaysShow ||
			(rt.cfg.spec.ShowOnHover && rt.cfg.readHostHov())
	})
}

func (rt *overlayScrollbarRuntime) jumpScrollY(target float32) {
	rt.jumpScrollTo(target, target)
}

func (rt *overlayScrollbarRuntime) jumpScrollTo(scrollTarget, recordY float32) {
	if rt.cfg.spec.OnJumpScroll != nil {
		rt.cfg.spec.OnJumpScroll(recordY)
		rt.lastY = recordY
		return
	}
	curX := ui.Untrack(rt.st.X)
	if rt.cfg.spec.ScrollElement.Valid() {
		rt.cfg.spec.ScrollElement.ScrollTo(curX, scrollTarget)
	} else {
		rt.st.ScrollTo(curX, scrollTarget)
	}
	rt.lastY = recordY
}

func (rt *overlayScrollbarRuntime) pageJump(dir float32) {
	m := rt.metrics.Peek()
	maxY := ui.Untrack(rt.cfg.readMaxY)
	curY := ui.Untrack(rt.cfg.readY)
	curX := ui.Untrack(rt.st.X)
	pageStep := max(float32(48), m.viewH*overlayBarPageJumpRatio)
	target := min(maxY, max(float32(0), curY+dir*pageStep))
	if rt.cfg.spec.OnUserDrag != nil {
		rt.cfg.spec.OnUserDrag()
	}
	rt.stab.noteIntent(scrollDir(dir), rt.c.Now())
	if ui.Untrack(rt.reducedFn) {
		rt.jumpScrollY(target)
	} else if rt.cfg.spec.ScrollElement.Valid() {
		rt.cfg.spec.ScrollElement.ScrollTo(curX, target, ui.Animation{Duration: 220 * time.Millisecond, Ease: easeOut})
	} else {
		rt.st.ScrollTo(curX, target, ui.Animation{Duration: 220 * time.Millisecond, Ease: easeOut})
	}
	rt.bumpActive()
}

func (rt *overlayScrollbarRuntime) handleGrabPointer(ev ui.PointerEvent) {
	switch ev.Kind {
	case ui.PointerPress:
		rt.beginGrabDrag(ev)
	case ui.PointerMove:
		rt.updateGrabDrag(ev)
	case ui.PointerRelease, ui.PointerCancel:
		if rt.draggingSig.Peek() {
			rt.stab.syncFromDrag(rt.dragThumbTopSig.Peek(), rt.dragStartThumbH, rt.metrics.Peek().trackH, ui.Untrack(rt.cfg.readY), ui.Untrack(rt.cfg.readMaxY))
			rt.setDragging(false)
			rt.bumpActive()
		}
	}
}

func (rt *overlayScrollbarRuntime) beginGrabDrag(ev ui.PointerEvent) {
	if ev.Button != 0 {
		return
	}
	if rt.cfg.spec.OnUserDrag != nil {
		rt.cfg.spec.OnUserDrag()
	}
	rt.dragStartWinY = ev.Window.Y
	curY := ui.Untrack(rt.cfg.readY)
	curMaxY := ui.Untrack(rt.cfg.readMaxY)
	rt.dragLastObsStY, rt.dragTargetY = curY, curY
	rt.dragHitSnapEnd = false
	m0 := rt.metrics.Peek()
	if m0.travel <= 0 {
		m0 = computeOverlayBarMetrics(ui.Untrack(rt.cfg.readViewH), rt.cfg.topInset, rt.cfg.bottomInset(), curY, curMaxY, 0)
	}
	rt.dragStartThumbTop, rt.dragStartThumbH, rt.dragStartTravel = m0.thumbTop, m0.thumbH, m0.travel
	rt.dragThumbTopSig.Set(rt.dragStartThumbTop)
	rt.setDragging(true)
	if ui.Untrack(rt.st.Scrolling) {
		rt.jumpScrollY(curY)
	}
	// 拖拽期间 draggingSig 为真已保活滚动条可见态，停掉旧淡出定时器即可，松手后再启动 800ms 倒计时。
	rt.stopHold()
	rt.activeSig.Set(true)
}

// computeDragTargetY 按当前剩余轨道比例映射目标滚动偏移：
// 上拖仅按剩余上行比例缩放（与流式增长的 curMaxY 解耦，零反拉），
// 下拖按剩余下行比例平滑收敛至最新 curMaxY（总高不变时严格等价于线性 1:1 往返，总高变化时不半途截断）。
func computeDragTargetY(prevTop, nextTop, travel, baseY, curMaxY float32) (targetY float32, snapEnd bool) {
	if curMaxY <= 0 {
		return 0, false
	}
	stepDY := nextTop - prevTop
	if nextTop <= 0.5 && stepDY < 0 {
		return 0, false
	}
	if nextTop >= travel-0.5 && stepDY > 0 {
		return curMaxY, true
	}
	clampedBase := min(curMaxY, max(float32(0), baseY))
	if stepDY < 0 {
		if prevTop <= 0 {
			return 0, false
		}
		return min(curMaxY, max(float32(0), clampedBase*(nextTop/prevTop))), false
	}
	remBot := travel - prevTop
	if remBot <= 0 {
		return curMaxY, true
	}
	nextY := clampedBase + (curMaxY-clampedBase)*(stepDY/remBot)
	return min(curMaxY, max(float32(0), nextY)), false
}

func (rt *overlayScrollbarRuntime) updateGrabDrag(ev ui.PointerEvent) {
	if !rt.draggingSig.Peek() || rt.dragStartTravel <= 0 {
		return
	}
	prevTop := rt.dragThumbTopSig.Peek()
	nextTop := min(rt.dragStartTravel, max(float32(0), rt.dragStartThumbTop+ev.Window.Y-rt.dragStartWinY))
	stepDY := nextTop - prevTop
	if stepDY == 0 {
		return
	}
	curMaxY := ui.Untrack(rt.cfg.readMaxY)
	if curMaxY <= 0 {
		return
	}
	rt.dragThumbTopSig.Set(nextTop)
	stY := ui.Untrack(rt.cfg.readY)
	baseY := rt.dragTargetY
	if stY != rt.dragLastObsStY {
		baseY, rt.dragLastObsStY = stY, stY
	}
	nextY, snapEnd := computeDragTargetY(prevTop, nextTop, rt.dragStartTravel, baseY, curMaxY)
	rt.dragTargetY = nextY
	// 仅在刚离开底端吸附（snapEnd -> !snapEnd）时再调用一次 OnUserDrag 清除 listEl.ScrollTo(math.MaxFloat32)
	// 写入的底端延迟目标（v.want），避免高频 PointerMove 每帧重复解绑与重建淡出定时器。
	if rt.dragHitSnapEnd && !snapEnd && rt.cfg.spec.OnUserDrag != nil {
		rt.cfg.spec.OnUserDrag()
	}
	rt.dragHitSnapEnd = snapEnd
	if snapEnd {
		// 因为虚拟列表当帧总高可能高于上一帧缓存的 st.MaxY()，所以抵底吸附传入 math.MaxFloat32 保证命中 style.End。
		rt.jumpScrollTo(math.MaxFloat32, nextY)
	} else {
		rt.jumpScrollY(nextY)
	}
}

func (rt *overlayScrollbarRuntime) renderHitZones() {
	ui.OnCleanup(func() {
		if rt.zoneHoveredSig.Peek() {
			rt.zoneHoveredSig.Set(false)
		}
	})

	// 由单一外层 hitHost 托管整条轨道悬停态：在 up/grab/down 间移动不触发假离开，
	// 指针快速甩回带 OnPointerMove 的正文或拖离轨道松手时也能可靠清掉陈旧 edgeHot。
	hitHost := ui.Box().Key(rt.cfg.barKey+"-hit").Style(
		s.Position(s.Absolute), s.Top(0), s.Right(0), s.Width(overlayBarHitWidth), s.Height(s.Fill), s.ZIndex(1),
	).OnHover(func(in bool) {
		rt.zoneHoveredSig.Set(in)
		if !in && rt.cfg.onZoneLeave != nil {
			rt.cfg.onZoneLeave()
		}
	})

	hitHost.Children(func() {
		ui.Show(func() bool { return rt.metrics.Get().hasUp }, func() {
			ui.Box().Key(rt.cfg.barKey+"-up").Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.Width(overlayBarHitWidth),
				s.Height(func() s.Length { return s.Px(rt.metrics.Get().grabTop) }), s.ZIndex(1),
			).OnClick(func() {
				if !rt.draggingSig.Peek() {
					rt.pageJump(-1)
				}
			})
		})

		ui.Show(func() bool { return rt.metrics.Get().hasDown }, func() {
			ui.Box().Key(rt.cfg.barKey+"-down").Style(
				s.Position(s.Absolute),
				s.Top(func() s.Length { return s.Px(rt.metrics.Get().downTop) }), s.Right(0), s.Width(overlayBarHitWidth),
				s.Height(func() s.Length { return s.Px(rt.metrics.Get().downH) }), s.ZIndex(1),
			).OnClick(func() {
				if !rt.draggingSig.Peek() {
					rt.pageJump(1)
				}
			})
		})

		ui.Box().Key(rt.cfg.barKey+"-grab").Style(
			s.Position(s.Absolute),
			s.Top(func() s.Length { return s.Px(rt.metrics.Get().grabTop) }), s.Right(0), s.Width(overlayBarHitWidth),
			s.Height(func() s.Length { return s.Px(rt.metrics.Get().grabH) }), s.ZIndex(2),
		).DragAxis(s.Vertical).OnPointer(rt.handleGrabPointer)
	})
}

func (rt *overlayScrollbarRuntime) renderVisualTrack() {
	ui.Show(func() bool {
		m := rt.metrics.Get()
		h := min(m.thumbH, max(float32(0), m.trackH-m.thumbTop))
		return rt.opacityAnim.Get() > 0.005 && h > 1
	}, func() {
		ui.Box().Key(rt.cfg.barKey+"-pill").Style(
			s.Position(s.Absolute),
			s.Top(func() s.Length { return s.Px(rt.metrics.Get().thumbTop) }),
			s.Right(rt.cfg.rightInset),
			s.Width(func() s.Length { return s.Px(rt.widthAnim.Get()) }),
			s.Height(func() s.Length {
				m := rt.metrics.Get()
				return s.Px(min(m.thumbH, max(float32(0), m.trackH-m.thumbTop)))
			}),
			s.Radius(func() float32 { return rt.widthAnim.Get() / 2 }),
			s.Background(func() s.Color {
				cur := rt.palReader.Get()
				col := cur.InkMuted
				if rt.draggingSig.Get() {
					col = cur.Ink
				}
				return col.Alpha(rt.opacityAnim.Get())
			}),
			s.ZIndex(3),
		).IgnoreInput(true)
	})
}

// OverlayScrollbar 在滚动容器外层绘制独立的跨端统一 Overlay 滚动条与滚动块组件。
// 遵循 macOS AppKit NSScrollerStyleOverlay 交互：隐身及非右缘悬停时 100% PassThrough/IgnoreInput，绝不吞右侧按钮点击或打断悬停。
func OverlayScrollbar(spec OverlayScrollbarSpec) {
	buildOverlayScrollbar(spec, nil)
}

func buildOverlayScrollbar(spec OverlayScrollbarSpec, onZoneLeave func()) {
	if spec.State == nil {
		return
	}
	c := ui.Current()
	cfg := normalizeOverlayScrollbarSpec(spec)
	cfg.onZoneLeave = onZoneLeave
	palReader := theme.Reader()
	reducedFn := theme.ReducedOf(palReader)

	hasOverflow := ui.NewMemo(func() bool {
		vh := cfg.readViewH()
		return cfg.readMaxY() > 1 && vh-cfg.topInset-cfg.bottomInset() > overlayBarMinSquish+4
	})

	ui.Show(hasOverflow, func() {
		rt := newOverlayScrollbarRuntime(c, cfg, palReader, reducedFn)
		track := ui.Box().Key(cfg.barKey+"-track").PassThrough(true).Style(
			s.Position(s.Absolute),
			s.Top(cfg.topInset), s.Right(0),
			s.Width(overlayBarHitWidth),
			s.Height(func() s.Length { return s.Px(rt.metrics.Get().trackH) }),
			s.ZIndex(25),
		)
		track.Children(func() {
			ui.Show(rt.interactive, rt.renderHitZones)
			rt.renderVisualTrack()
		})
	})
}
