// image_flight.go 提供可复用的 L2 通用共享元素图片飞行覆盖层组件 ImageFlight：
// 基于同包 FlightController、OriginFromRect 与 PaintPoseImage，纯 Go 侧逐帧 GPU 绘制展开、
// 回飞、中途折返、seenPart 滚动视口裁切与离屏淡缩降级，静止态零帧消耗且原生支持 ReduceMotion 瞬切。
package lightbox

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// ImageFlightPhase 常量定义 ImageFlight 的声明式飞行阶段。
const (
	ImageFlightPhaseIdle  = ""
	ImageFlightPhaseOpen  = "open"
	ImageFlightPhaseClose = "close"
)

// ImageFlightSpec 描述通用共享元素图片飞行层的几何起止矩形、图像源与生命周期回调。
// From 与 To 均采用窗口 DIP 坐标（可直接由 Element.Bounds() 获取）：
//   - phase="open"：从 From（可经 ClipViewport 做 seenPart 裁切）飞向 To；From 无效时退化为 To 原位淡缩入场；
//   - phase="close"：从 From 飞向 To（可经 ClipViewport 做 seenPart 裁切），支持展开中途折返；To 无效或滚出视口时退化为原位轻缩淡出；
//   - phase=""：空闲态，停止飞行并卸载画布（0fps）。
type ImageFlightSpec struct {
	Key          string
	Phase        func() string
	FlightKey    func() string
	Source       func() ui.ImageSource
	From         func() ui.Rect
	To           func() ui.Rect
	ClipViewport func() ui.Rect
	FromRadius   func() float32
	ToRadius     func() float32
	Reduced      func() bool
	Overlay      bool
	ZIndex       int
	OnSettled    func(phase string)
}

type imageFlightWatchKey struct {
	phase     string
	flightKey string
	srcSeq    uint64
	toRect    ui.Rect
	toRadius  float32
	reduced   bool
}

type imageFlightRuntime struct {
	c            *ui.Context
	pal          ui.Reader[theme.Palette]
	spec         ImageFlightSpec
	fc           FlightController
	activeSig    *ui.Signal[bool]
	canvasEl     ui.Element
	latestSrc    ui.ImageSource
	latestKey    imageFlightWatchKey
	srcSeq       uint64
	hasTarget    bool
	waitDeadline time.Time
	settledGen   uint64
	activePhase  string
	disposed     bool
}

// ImageFlight 挂载通用共享元素图片飞行覆盖层，供原生视图与外部 TSX 插件共享复用。
// 须在 MyGo UI 主线程视图构建期调用；飞行期间仅通过 Draw 回调纯 GPU 贴图，静止态自动卸载零开销。
func ImageFlight(spec ImageFlightSpec) {
	c := ui.Current()
	pal := theme.Reader()
	reducedFn := theme.ReducedOf(pal)
	motionReader := motion.Reader()

	key := strings.TrimSpace(spec.Key)
	if key == "" {
		key = "image-flight"
	}
	zIndex := spec.ZIndex
	if zIndex <= 0 {
		zIndex = 2
	}

	rt := &imageFlightRuntime{
		c:         c,
		pal:       pal,
		spec:      spec,
		activeSig: ui.NewSignal(false),
	}
	ui.OnCleanup(func() {
		rt.disposed = true
		rt.settledGen++
		rt.fc.Reset()
		rt.latestSrc = nil
	})

	readWatchKey := func() imageFlightWatchKey {
		phase := normalizeFlightPhase(callStringFn(spec.Phase))
		fkey := strings.TrimSpace(callStringFn(spec.FlightKey))
		src := callSourceFn(spec.Source)
		if imageSourceChanged(rt.latestSrc, src) {
			rt.latestSrc = src
			rt.srcSeq++
		}
		toRect := callRectFn(spec.To)
		toRadius := resolveFlightRadius(callFloat32Fn(spec.ToRadius), pal)
		// 联合读取主题与窗口动效配置：既热响应系统/应用 ReduceMotion 与 Instant 模式，
		// 也保证在静态 theme.With 与静态参数下仍有真实信号订阅（零 StaticEffects）。
		mp := motionReader.Get()
		reduced := reducedFn() || mp.Reduced || mp.Instant || callBoolFn(spec.Reduced)
		key := imageFlightWatchKey{
			phase:     phase,
			flightKey: fkey,
			srcSeq:    rt.srcSeq,
			toRect:    toRect,
			toRadius:  toRadius,
			reduced:   reduced,
		}
		rt.latestKey = key
		return key
	}

	first := true
	ui.Watch(readWatchKey, func(cur, prev imageFlightWatchKey) {
		if rt.disposed {
			return
		}
		if first {
			first = false
			if cur.phase != ImageFlightPhaseIdle {
				// 因为 ui.Watch 首帧在构建期内同步触发，所以通过 c.Post 延后写 Signal 避免 OwnedWrites；
				// 回调时读取 rt.latestKey，避免挂载同帧后续到来的 toRect 更新被旧快照丢弃。
				rt.postStart()
			}
			return
		}

		phaseChanged := cur.phase != prev.phase || cur.flightKey != prev.flightKey
		if phaseChanged {
			rt.applyTransition(cur)
			return
		}
		if cur.reduced && rt.fc.Animating() {
			rt.finishImmediately(cur.phase)
			return
		}
		if rt.fc.Phase == PhaseOpening && !rt.hasTarget && validRect(cur.toRect) {
			rt.hasTarget = true
			rt.fc.SetTarget(cur.toRect, cur.toRadius)
			rt.repaintCanvas()
			return
		}
		if rt.fc.Phase == PhaseClosing && !rt.now().After(rt.fc.startAt) && (cur.toRect != prev.toRect || cur.toRadius != prev.toRadius) {
			clipVP := ui.Untrack(func() ui.Rect { return callRectFn(rt.spec.ClipViewport) })
			target := OriginFromRect(cur.toRect, clipVP, cur.toRadius)
			rt.fc.enterClosing(rt.now(), rt.fc.fromPose, rt.fc.backdropStart, target)
			rt.repaintCanvas()
			return
		}
		if cur.srcSeq != prev.srcSeq && rt.fc.Animating() {
			rt.repaintCanvas()
		}
	})

	mountCanvas := func() {
		canvas := ui.Box().
			Key(key+"-canvas").
			Ref(&rt.canvasEl).
			Style(lbFullAbs, s.ZIndex(zIndex)).
			IgnoreInput(true).
			AccessHidden(true)
		canvas.Draw(func(painter *ui.Painter, _ ui.Rect) {
			rt.drawFrame(painter)
		})
	}

	ui.Show(rt.activeSig.Get, func() {
		if spec.Overlay {
			ui.Overlay(mountCanvas)
			return
		}
		mountCanvas()
	})
}

func (rt *imageFlightRuntime) now() time.Time {
	if rt.c != nil {
		return rt.c.Now()
	}
	return time.Now()
}

func (rt *imageFlightRuntime) postStart() {
	gen := rt.settledGen
	run := func() {
		if rt.disposed || rt.settledGen != gen {
			return
		}
		latest := rt.latestKey
		if latest.phase == ImageFlightPhaseIdle {
			return
		}
		rt.applyTransition(latest)
	}
	if rt.c != nil {
		rt.c.Post(run)
		return
	}
	run()
}

func (rt *imageFlightRuntime) applyTransition(cur imageFlightWatchKey) {
	rt.settledGen++
	gen := rt.settledGen
	rt.activePhase = cur.phase

	switch cur.phase {
	case ImageFlightPhaseOpen:
		fromRect := ui.Untrack(func() ui.Rect { return callRectFn(rt.spec.From) })
		clipVP := ui.Untrack(func() ui.Rect { return callRectFn(rt.spec.ClipViewport) })
		fromR := resolveFlightRadius(ui.Untrack(func() float32 { return callFloat32Fn(rt.spec.FromRadius) }), rt.pal)
		origin := OriginFromRect(fromRect, clipVP, fromR)
		startNow := rt.now()

		rt.hasTarget = false
		rt.waitDeadline = startNow.Add(motion.DurationLightboxOpen)
		rt.fc.StartOpen(startNow, origin, cur.reduced)
		if validRect(cur.toRect) {
			rt.hasTarget = true
			rt.fc.SetTarget(cur.toRect, cur.toRadius)
		}
		if !rt.fc.Animating() {
			rt.setActive(false)
			rt.scheduleSettled(gen, ImageFlightPhaseOpen)
			return
		}
		rt.setActive(true)
		rt.repaintCanvas()

	case ImageFlightPhaseClose:
		fromRect := ui.Untrack(func() ui.Rect { return callRectFn(rt.spec.From) })
		clipVP := ui.Untrack(func() ui.Rect { return callRectFn(rt.spec.ClipViewport) })
		fromR := resolveFlightRadius(ui.Untrack(func() float32 { return callFloat32Fn(rt.spec.FromRadius) }), rt.pal)
		target := OriginFromRect(cur.toRect, clipVP, cur.toRadius)

		rt.hasTarget = true
		rt.waitDeadline = time.Time{}
		rt.fc.StartClose(rt.now(), fromRect, fromR, 1, 0, 0, target, cur.reduced)
		if !rt.fc.Animating() {
			rt.setActive(false)
			rt.scheduleSettled(gen, ImageFlightPhaseClose)
			return
		}
		rt.setActive(true)
		rt.repaintCanvas()

	default:
		rt.hasTarget = false
		rt.waitDeadline = time.Time{}
		rt.fc.Reset()
		rt.setActive(false)
	}
}

func (rt *imageFlightRuntime) finishImmediately(phase string) {
	rt.settledGen++
	gen := rt.settledGen
	if phase == ImageFlightPhaseOpen {
		rt.fc.Settle()
	} else {
		rt.fc.Reset()
	}
	rt.setActive(false)
	if phase == ImageFlightPhaseOpen || phase == ImageFlightPhaseClose {
		rt.scheduleSettled(gen, phase)
	}
}

func (rt *imageFlightRuntime) drawFrame(painter *ui.Painter) {
	if !rt.fc.Animating() {
		return
	}
	gen := rt.settledGen
	now := painter.Now()
	// 防御调用方进入 open 阶段却迟迟不提供有效目标矩形：超时后主动收口，避免无限 60fps 空转。
	if rt.fc.Phase == PhaseOpening && !rt.hasTarget {
		if !rt.waitDeadline.IsZero() && now.After(rt.waitDeadline) {
			rt.fc.Settle()
			rt.scheduleFinishFromDraw(gen, ImageFlightPhaseOpen)
			return
		}
		painter.AnimationFrame()
		return
	}
	pose, _, moving, finishedClose, ok := rt.fc.Sample(now)
	if moving {
		painter.AnimationFrame()
	}
	if ok && rt.latestSrc != nil {
		PaintPoseImage(painter, rt.latestSrc, pose)
	}
	if finishedClose {
		rt.scheduleFinishFromDraw(gen, ImageFlightPhaseClose)
		return
	}
	if !moving && rt.fc.Phase == PhaseSettled {
		rt.scheduleFinishFromDraw(gen, ImageFlightPhaseOpen)
	}
}

func (rt *imageFlightRuntime) scheduleFinishFromDraw(gen uint64, phase string) {
	// 严守 Draw 回调内零 Signal.Set 红线：通过 c.Post 在同帧末尾卸载飞行画布并通知调用方。
	finish := func() {
		if rt.disposed || rt.settledGen != gen {
			return
		}
		rt.settledGen++
		rt.setActive(false)
		if rt.spec.OnSettled != nil {
			rt.spec.OnSettled(phase)
		}
	}
	if rt.c != nil {
		rt.c.Post(finish)
		return
	}
	finish()
}

func (rt *imageFlightRuntime) scheduleSettled(gen uint64, phase string) {
	if rt.spec.OnSettled == nil {
		return
	}
	fire := func() {
		if rt.disposed || rt.settledGen != gen {
			return
		}
		rt.settledGen++
		rt.spec.OnSettled(phase)
	}
	if rt.c != nil {
		rt.c.Post(fire)
		return
	}
	fire()
}

func (rt *imageFlightRuntime) setActive(v bool) {
	if rt.activeSig.Peek() != v {
		rt.activeSig.Set(v)
	}
}

func (rt *imageFlightRuntime) repaintCanvas() {
	if rt.canvasEl.Valid() {
		rt.canvasEl.Repaint()
	}
}

func normalizeFlightPhase(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ImageFlightPhaseOpen, "opening":
		return ImageFlightPhaseOpen
	case ImageFlightPhaseClose, "closing":
		return ImageFlightPhaseClose
	default:
		return ImageFlightPhaseIdle
	}
}

func resolveFlightRadius(raw float32, pal ui.Reader[theme.Palette]) float32 {
	if raw > 0 {
		return raw
	}
	if pal != nil {
		return pal.Peek().RCard
	}
	return 10
}

func validRect(r ui.Rect) bool {
	return r.W > 0 && r.H > 0
}

func callStringFn(fn func() string) string {
	if fn == nil {
		return ""
	}
	return fn()
}

func callSourceFn(fn func() ui.ImageSource) ui.ImageSource {
	if fn == nil {
		return nil
	}
	return fn()
}

func callRectFn(fn func() ui.Rect) ui.Rect {
	if fn == nil {
		return ui.Rect{}
	}
	return fn()
}

func callFloat32Fn(fn func() float32) float32 {
	if fn == nil {
		return 0
	}
	return fn()
}

func callBoolFn(fn func() bool) bool {
	if fn == nil {
		return false
	}
	return fn()
}

func imageSourceChanged(prev, next ui.ImageSource) bool {
	if (prev == nil) != (next == nil) {
		return true
	}
	if prev == nil {
		return false
	}
	pBmp, okP := prev.(*ui.Bitmap)
	nBmp, okN := next.(*ui.Bitmap)
	if okP && okN {
		return pBmp != nBmp
	}
	return okP != okN
}
