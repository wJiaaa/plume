// scale_fade.go 提供不触发 MyGo v0.10.0 大坐标 CPU ClipMask 的纯 GPU 离屏缩放淡入淡出效果，
// 以及对齐旧版 Plume overlay.css 的对话框标准时长、缓动曲线与通用遮罩/入场缩放原语。
package theme

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	// DialogEnterDuration 对齐旧 Plume theme.css 的 --plume-t-base（200ms）。
	DialogEnterDuration = 200 * time.Millisecond
	// DialogExitDuration 对齐旧 Plume theme.css 的 --plume-t-leave（120ms）。
	DialogExitDuration = 120 * time.Millisecond
	// CardEnterDuration 对齐环境卡片等紧凑浮层的快速入场时长（150ms）。
	CardEnterDuration = 150 * time.Millisecond
	// CardExitDuration 对齐环境卡片等紧凑浮层的快速退场时长（120ms）。
	CardExitDuration = 120 * time.Millisecond
	// DialogStartScale 对齐旧 Plume overlay.css 的 scale(0.98)：只缩 2%，读起来像在原地长出来。
	DialogStartScale float32 = 0.98
	// dialogEffectEpsilon 用于判定弹窗淡入/淡出透明度是否已收敛到不可见或满不透明。
	dialogEffectEpsilon float32 = 0.001
)

var (
	// EasePlumeOut 对齐旧 Plume theme.css 的 --plume-e-out。
	EasePlumeOut = ui.CubicBezier(0.165, 0.84, 0.44, 1)
	// EasePlumeIn 对齐旧 Plume theme.css 的 --plume-e-in（浮层/弹窗退场镜像曲线）。
	EasePlumeIn = ui.CubicBezier(0.55, 0, 1, 0.45)
	// DialogEffectMargin 为弹窗离屏缩放留足双层投影（offsetY=8, blur=22 → 1.5*blur+offsetY≈42）外扩边距，
	// 避免动画期间投影边缘被裁切，且与稳态 Cache 的 ink 边距一致不触发纹理重分配。
	DialogEffectMargin = ui.Point{X: 44, Y: 44}
)

// scaleFadeEffect 将元素的离屏缓存位图围绕元素几何中心做缩放与透明混合。
// 由于元素自身不设置 Element.Scale（world.Set 保持 false），其内部圆角裁切与滚动区在光栅化进离屏纹理时
// 不会经过 ui/effect.go 的 unworld 逆矩阵计算，从根源避免大坐标窗口触发 CPU raster.ClipMask 纹理堆积。
type scaleFadeEffect struct {
	scale   float32
	opacity float32
	margin  ui.Point
}

// ScaleFadeEffect 返回用于弹窗原地微缩放淡入/淡出的离屏效果。
// 当 opacity >= 0.999 时不施加额外 Tint，直接透传宿主 Painter 透明度；
// margin 应覆盖元素外投影范围（如 DialogEffectMargin），避免动画期间投影边缘被裁切。
func ScaleFadeEffect(scale, opacity float32, margin ui.Point) ui.Effect {
	return scaleFadeEffect{
		scale:   scale,
		opacity: opacity,
		margin:  margin,
	}
}

func (e scaleFadeEffect) EffectMargin() ui.Point {
	return e.margin
}

func (e scaleFadeEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	paintScaleFade(p, box, content, inset, e.scale, e.opacity)
}

// paintScaleFade 围绕 box 几何中心缩放并淡变绘制离屏位图。
func paintScaleFade(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point, scale, opacity float32) {
	paintScaleFadeAt(p, box, content, inset, scale, opacity, 0.5, 0.5)
}

// paintScaleFadeAt 围绕 box 内自定义比例锚点 (originX, originY) 缩放并淡变绘制离屏位图：
//   - GPU 后端通过 p.Transform(ui.Scaling) 保持浮点亚像素采样，避免 ImageRegion 无 Transform 时
//     走 p.snap(dst) 整数像素取整导致 0.98→1.00 尾段阶梯顿挫；
//   - 软件光栅后端按该锚点计算轴对齐目标矩形，绕开逐像素逆仿射 transformed() 开销。
func paintScaleFadeAt(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point, scale, opacity, originX, originY float32) {
	if content == nil || opacity <= dialogEffectEpsilon || scale <= 0 {
		return
	}
	pixelScale := p.Scale()
	if pixelScale <= 0 {
		pixelScale = 1
	}
	w, h := content.Size()
	if w <= 0 || h <= 0 {
		return
	}
	from := ui.Rect{
		X: box.X - inset.X/pixelScale,
		Y: box.Y - inset.Y/pixelScale,
		W: float32(w) / pixelScale,
		H: float32(h) / pixelScale,
	}
	px := box.X + box.W*originX
	py := box.Y + box.H*originY
	var opts ui.ImageOptions
	if opacity < 1-dialogEffectEpsilon {
		alpha := min(float32(1), max(float32(0), opacity))
		opts.Tint = ui.RGBA(255, 255, 255, alpha)
	}
	if p.Accelerated() {
		p.Transform(ui.Scaling(scale, scale), px, py, func() {
			p.ImageRegion(content, ui.Rect{}, from, opts)
		})
		return
	}
	dst := ui.Rect{
		X: px + (from.X-px)*scale,
		Y: py + (from.Y-py)*scale,
		W: from.W * scale,
		H: from.H * scale,
	}
	p.ImageRegion(content, ui.Rect{}, dst, opts)
}

// DialogMotionTrack 追踪常驻弹窗（如设置、Cmd+K）的开关动画轨迹，
// 让 200ms 入场与 120ms 退场的中间帧在 Painter 阶段按实时时钟采样，仅走纯重绘（repaintFrame），
// 无需每帧重建整棵应用视图树，同时支持半途平滑折返与三态 ReduceMotion。
//
// 从完全关闭态打开时，入场起点推迟到下一帧再定：打开那一帧要首次构建、排版并光栅化整页内容，
// 往往耗时数十毫秒，若从它开始计时，首个可见帧已走过大半条 EasePlumeOut 曲线，读起来像直接弹出。
// 这与 Chromium CSS 动画在首帧上屏后才确定开始时间的做法一致。
type DialogMotionTrack struct {
	initialized bool
	open        bool
	from        float32
	to          float32
	startAt     time.Time
	// startPending 为 true 时 startAt 只是打开那一帧的时间，首个更晚的采样会把它改成该帧时间。
	startPending bool
	duration     time.Duration
	ease         ui.Easing
}

// Sync 在视图构建阶段同步弹窗开关目标（使用默认 200ms 入场 / 120ms 退场时长），
// 返回当前进度、是否处于过渡中以及距离落定的剩余时长。
func (t *DialogMotionTrack) Sync(now time.Time, open, reduced bool) (progress float32, moving bool, remaining time.Duration) {
	return t.SyncWithDuration(now, open, reduced, DialogEnterDuration, DialogExitDuration)
}

// SyncWithDuration 在视图构建阶段按自定义入场与退场时长同步浮层/卡片开关目标，
// 支持半途平滑折返与减弱动效瞬切；若入参时长非正值则回退标准弹窗时长。
func (t *DialogMotionTrack) SyncWithDuration(now time.Time, open, reduced bool, enterDur, exitDur time.Duration) (progress float32, moving bool, remaining time.Duration) {
	if enterDur <= 0 {
		enterDur = DialogEnterDuration
	}
	if exitDur <= 0 {
		exitDur = DialogExitDuration
	}
	target := float32(0)
	if open {
		target = 1
	}
	if !t.initialized {
		t.initialized = true
		t.open = open
		if !open || reduced {
			t.from, t.to, t.duration, t.ease = target, target, 0, nil
			return target, false, 0
		}
		t.from = 0
		t.to = 1
		t.startAt = now
		t.startPending = true
		t.duration = enterDur
		t.ease = EasePlumeOut
		return 0, true, enterDur
	}
	if reduced {
		t.open = open
		t.from, t.to, t.duration, t.ease = target, target, 0, nil
		t.startPending = false
		return target, false, 0
	}
	if open != t.open {
		cur, _, _ := t.Sample(now)
		t.open = open
		t.from = cur
		t.to = target
		t.startAt = now
		// 只有从不可见处打开时内容才需要重新构建；半途折返时内容仍在屏上，立即开始计时。
		t.startPending = open && cur <= dialogEffectEpsilon
		if cur == target {
			t.duration, t.ease = 0, nil
			return target, false, 0
		}
		if open {
			t.duration = enterDur
			t.ease = EasePlumeOut
		} else {
			t.duration = exitDur
			t.ease = EasePlumeIn
		}
		return cur, true, t.duration
	}
	return t.Sample(now)
}

// Sample 按给定时间戳计算当前开关进度 [0, 1]、是否仍在过渡及剩余时长；
// 入场起点待定时，首个晚于打开帧的采样会把起点定在该时刻。
func (t *DialogMotionTrack) Sample(now time.Time) (progress float32, moving bool, remaining time.Duration) {
	if t == nil {
		return 1, false, 0
	}
	if t.duration <= 0 || t.from == t.to {
		return t.to, false, 0
	}
	if t.startPending && now.After(t.startAt) {
		t.startAt = now
		t.startPending = false
	}
	elapsed := now.Sub(t.startAt)
	if elapsed <= 0 {
		return t.from, true, t.duration
	}
	if elapsed >= t.duration {
		return t.to, false, 0
	}
	u := float32(elapsed.Seconds() / t.duration.Seconds())
	k := u
	if t.ease != nil {
		k = t.ease(u)
	}
	p := min(float32(1), max(float32(0), t.from+(t.to-t.from)*k))
	return p, true, t.duration - elapsed
}

type dialogTrackScaleFadeEffect struct {
	track   *DialogMotionTrack
	originX float32
	originY float32
	margin  ui.Point
}

// DialogScaleFadeEffect 返回由 DialogMotionTrack 驱动、围绕几何中心缩放的纯重绘淡变效果。
func DialogScaleFadeEffect(track *DialogMotionTrack, margin ui.Point) ui.Effect {
	return DialogScaleFadeEffectAt(track, 0.5, 0.5, margin)
}

// DialogScaleFadeEffectAt 返回由 DialogMotionTrack 驱动、围绕自定义比例锚点 (originX, originY) 缩放的纯重绘淡变效果；
// 例如右上角锚点传 (1, 0)，中心锚点传 (0.5, 0.5)。
func DialogScaleFadeEffectAt(track *DialogMotionTrack, originX, originY float32, margin ui.Point) ui.Effect {
	return dialogTrackScaleFadeEffect{
		track:   track,
		originX: originX,
		originY: originY,
		margin:  margin,
	}
}

func (e dialogTrackScaleFadeEffect) EffectMargin() ui.Point {
	return e.margin
}

func (e dialogTrackScaleFadeEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	cur, moving, _ := e.track.Sample(p.Now())
	if moving {
		p.AnimationFrame()
	}
	if cur <= dialogEffectEpsilon {
		return
	}
	scale := DialogStartScale + (1-DialogStartScale)*cur
	paintScaleFadeAt(p, box, content, inset, scale, cur, e.originX, e.originY)
}

type dialogEnterScaleEffect struct {
	bornAt time.Time
	margin ui.Point
}

func (e dialogEnterScaleEffect) EffectMargin() ui.Point {
	return e.margin
}

func (e dialogEnterScaleEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	elapsed := p.Now().Sub(e.bornAt)
	scale := float32(1)
	if elapsed < DialogEnterDuration {
		t := float32(max(0.0, elapsed.Seconds()/DialogEnterDuration.Seconds()))
		k := min(float32(1), max(float32(0), EasePlumeOut(t)))
		scale = DialogStartScale + (1-DialogStartScale)*k
		p.AnimationFrame()
	}
	paintScaleFade(p, box, content, inset, scale, 1)
}

// DialogBackdropTransition 返回对齐旧版 Plume 的弹窗遮罩/容器纯淡入淡出过渡：
// 入场 200ms EasePlumeOut，退场 120ms EasePlumeIn，零位移与零元素级缩放；
// 当 reduced 为 true 时单帧瞬切，支持应用内三态 ReduceMotion。
func DialogBackdropTransition(reduced bool) ui.ElementTransition {
	if reduced {
		return ui.ElementTransition{
			Duration:     -1,
			ExitDuration: -1,
			Position:     true,
		}
	}
	return ui.ElementTransition{
		Duration:     DialogEnterDuration,
		Ease:         EasePlumeOut,
		ExitDuration: DialogExitDuration,
		ExitEase:     EasePlumeIn,
		Position:     true,
		Enter:        &ui.Motion{Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	}
}

// DialogEnterScaleEffect 为调用方关闭即早返回的通用弹窗提供 200ms 原地微缩放（0.98 → 1）入场效果：
// 透明度由外层宿主 Transition 统一驱动，此处仅叠加中心缩放并透传宿主透明度；
// 中间帧通过 PaintEffect 的 Painter.AnimationFrame() 纯重绘，仅在落定时由 c.After 卸载离屏缓存。
func DialogEnterScaleEffect(c *ui.Context, card ui.Element, reduced bool) ui.Effect {
	if reduced {
		return nil
	}
	bornAt := *ui.Local(card, "plume-dialog-enter-at", func() time.Time { return c.Now() })
	elapsed := c.Now().Sub(bornAt)
	if elapsed >= DialogEnterDuration {
		return nil
	}
	c.After(DialogEnterDuration - elapsed)
	return dialogEnterScaleEffect{bornAt: bornAt, margin: DialogEffectMargin}
}
