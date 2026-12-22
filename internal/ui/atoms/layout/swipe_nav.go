// swipe_nav.go 将触控板双指水平导航的耦合弹簧状态机桥接到 MyGo 1.0 Retained Mode，
// 以单层纯 GPU 矢量画布渲染圆弧进度环、体积守恒弹性胶囊、柔光强调盛放与视差箭头，稳态严格 0fps。
package layout

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func mulColorAlpha(col s.Color, factor float32) s.Color {
	return col.Alpha((float32(col.A) / 255.0) * factor)
}

// SwipeNavController 绑定当前窗口的触控板双指历史导航状态机、帧循环与边缘纯 GPU 矢量浮层。
type SwipeNavController struct {
	c           *ui.Context
	opts        SwipeNavOptions
	claim       *innerScrollClaim
	ph          swipeNavPhysics
	snap        swipeVisualSnap
	visibleSig  *ui.Signal[bool]
	repaintFn   func()
	loop        *ui.FrameLoop
	themeRed    func() bool
	cancelStuck func()
	disposed    bool
}

// NewSwipeNavController 在当前 UI 作用域创建并挂载触控板双指历史导航控制器，卸载时自动清理帧循环与兜底定时器。
func NewSwipeNavController(opts SwipeNavOptions) *SwipeNavController {
	c := ui.Current()
	ctrl := &SwipeNavController{
		c:          c,
		opts:       opts,
		claim:      sharedScrollClaim(c),
		visibleSig: ui.NewSignal(false),
		themeRed:   theme.Reduced(),
	}
	ctrl.loop = ui.OnFrame(func(f ui.Frame) bool {
		return ctrl.stepFrame(f.Now)
	})
	ctrl.loop.Stop()
	ui.OnCleanup(ctrl.dispose)
	return ctrl
}

func (c *SwipeNavController) isReduced() bool {
	if c.opts.Reduced != nil && c.opts.Reduced() {
		return true
	}
	if c.themeRed != nil && ui.Untrack(c.themeRed) {
		return true
	}
	return c.c != nil && c.c.Preferences().ReduceMotion
}

func (c *SwipeNavController) stopStuckTimer() {
	if c.cancelStuck != nil {
		c.cancelStuck()
		c.cancelStuck = nil
	}
}

func (c *SwipeNavController) armStuckTimer() {
	c.stopStuckTimer()
	if c.c == nil || c.disposed {
		return
	}
	c.cancelStuck = c.c.After(swipeStuckSafetyWindow, func() {
		c.cancelStuck = nil
		if c.disposed || c.ph.phase != swipePhaseTracking {
			return
		}
		c.Cancel()
	})
}

func (c *SwipeNavController) publish(now time.Time) {
	next := c.ph.snapshot(now)
	changed := next != c.snap
	c.snap = next
	if c.visibleSig.Peek() != next.visible {
		c.visibleSig.Set(next.visible)
	}
	if changed && next.visible && c.repaintFn != nil {
		c.repaintFn()
	}
}

func (c *SwipeNavController) stepFrame(now time.Time) bool {
	if c.disposed {
		return false
	}
	cont := c.ph.step(now, c.isReduced())
	c.publish(now)
	return cont
}

func (c *SwipeNavController) dispose() {
	c.disposed = true
	c.stopStuckTimer()
	c.repaintFn = nil
	if c.loop != nil {
		c.loop.Stop()
	}
	c.ph.cancelImmediate()
}

// HandleScroll 供外层容器 OnScroll 调用，处理触控板双指水平滑动并返回是否消费该事件。
func (c *SwipeNavController) HandleScroll(ev ui.ScrollEvent) bool {
	if c == nil || c.disposed || c.c == nil {
		return false
	}
	now := c.c.Now()
	horizClaimed := c.claim != nil && c.claim.matchedHorizontal(now, ev)
	reduced := c.isReduced()
	consumed, navDelta, needAnim := c.ph.handleScroll(now, ev, horizClaimed, c.opts, reduced)

	if c.ph.phase == swipePhaseTracking {
		c.armStuckTimer()
	} else {
		c.stopStuckTimer()
	}
	c.publish(now)
	if needAnim && c.loop != nil {
		c.loop.Start()
	} else if c.ph.phase == swipePhaseIdle && c.loop != nil {
		c.loop.Stop()
	}
	if navDelta != 0 && c.opts.OnNavigate != nil {
		c.opts.OnNavigate(navDelta)
	}
	return consumed
}

// Cancel 中止当前尚未松手的横滑手势并平滑收起指示器（用于弹窗打开、页面切换或窗口失焦）。
func (c *SwipeNavController) Cancel() {
	if c == nil || c.disposed || c.c == nil {
		return
	}
	c.stopStuckTimer()
	now := c.c.Now()
	wasTracking := c.ph.phase == swipePhaseTracking || c.ph.mode == swipeModeActive
	c.ph.resetGestureOnly()
	if !wasTracking {
		return
	}
	c.ph.startRetract(now, c.isReduced(), 0)
	c.publish(now)
	if c.ph.phase == swipePhaseRetracting && c.loop != nil {
		c.loop.Start()
	} else if c.loop != nil {
		c.loop.Stop()
	}
}

// BuildOverlay 在目标容器（如对话主舞台）边缘挂载零拦截、零重排的纯 GPU 矢量指示器浮层。
func (c *SwipeNavController) BuildOverlay(backIcon, forwardIcon *ui.SVG) {
	if c == nil {
		return
	}
	palRes := theme.Reader()
	ui.Show(c.visibleSig, func() {
		canvas := ui.Box().Key("swipe-nav-overlay").Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Bottom(0),
			s.Left(0),
			s.Right(0),
			s.ZIndex(40),
		).IgnoreInput(true)

		c.repaintFn = canvas.Repaint
		ui.OnCleanup(func() {
			c.repaintFn = nil
		})
		theme.RepaintOn(canvas, palRes)

		// Draw 内仅读取普通快照字段与 palRes.Peek()，绝不订阅信号；由帧循环显式 canvas.Repaint() 驱动。
		canvas.Draw(func(painter *ui.Painter, r ui.Rect) {
			snap := c.snap
			if !snap.visible || snap.dir == 0 || snap.opacity <= 0.005 || r.W <= 0 || r.H <= 0 {
				return
			}
			cur := palRes.Peek()
			icon := backIcon
			if snap.dir > 0 {
				icon = forwardIcon
			}
			painter.Clip(r, 0, func() {
				paintSwipeNavIndicator(painter, r, snap, cur, icon)
			})
		})
	})
}

func paintSwipeNavIndicator(
	p *ui.Painter,
	r ui.Rect,
	snap swipeVisualSnap,
	cur theme.Palette,
	icon *ui.SVG,
) {
	cy := r.Y + r.H*0.5
	dirSign := float32(1)
	if snap.dir > 0 {
		dirSign = -1
	}

	// 1. 计算体积守恒弹性胶囊中心与尺寸（slide=0 恰好完整藏于边缘外，slide=56 时距边 16px）。
	cx := r.X - swipePillDiameter*0.5 + snap.slide
	if snap.dir > 0 {
		cx = r.X + r.W + swipePillDiameter*0.5 - snap.slide
	}
	w := swipePillDiameter * snap.scaleX
	h := swipePillDiameter * snap.scaleY
	pillRect := ui.Rect{X: cx - w*0.5, Y: cy - h*0.5, W: w, H: h}
	radius := min(w, h) * 0.5

	// 2. 悬浮阴影 + 磁吸高亮态柔光强调晕染。
	dropA := theme.Lerp(0.10, 0.30, cur.DarkMix) * snap.opacity
	p.Shadow(pillRect, radius, 0, 3, 12, -2, s.RGBA(0, 0, 0, dropA))
	if snap.armedMix > 0.02 {
		glowA := theme.Lerp(0.24, 0.42, cur.DarkMix) * snap.armedMix * snap.opacity
		p.Shadow(pillRect, radius, 0, 2, 16, 0, cur.Accent.Alpha(glowA))
	}

	// 3. 渐暖半透明底色 → 实心强调色盛放（消除死板灰底跳变）。
	tint := 0.14 + 0.24*snap.progress
	idleAlpha := theme.Lerp(0.84, 0.94, snap.progress)
	idleBg := cur.Float.MixOklab(cur.Accent, tint).Alpha(idleAlpha)
	fillCol := mulColorAlpha(idleBg.MixOklab(cur.Accent, snap.armedMix), snap.opacity)
	p.Fill(pillRect, fillCol, radius)

	// 4. 未完全盛放前绘制外缘精细轨道 + 12 点顺时针圆弧进度环（回拉时实时倒退）。
	ringAlpha := (1 - snap.armedMix) * snap.opacity
	if ringAlpha > 0.02 {
		ringRX := w*0.5 - 1.2
		ringRY := h*0.5 - 1.2
		if ringRX > 4 && ringRY > 4 {
			var track ui.Path
			appendEllipseFromTop(&track, cx, cy, ringRX, ringRY)
			p.StrokePath(&track, 1.4, mulColorAlpha(cur.LineFloat, ringAlpha*0.85))
			if snap.progress > 0.02 {
				var arc ui.Path
				appendEllipseFromTop(&arc, cx, cy, ringRX, ringRY)
				arc.Cap(ui.RoundCap).Trim(0, snap.progress)
				p.StrokePath(&arc, 2.2, cur.Accent.Alpha(ringAlpha*0.95))
			}
		}
	}

	// 5. 矢量箭头 + 独立视差随动偏移（图形箭头优先纯白高对比，极浅强调色自动回退 cur.OnAccent）。
	if icon != nil {
		iconScale := (snap.scaleX + snap.scaleY) * 0.5
		iconSz := swipePillIconSize * iconScale
		iconCX := cx + dirSign*snap.arrowOffset
		iconRect := ui.Rect{
			X: iconCX - iconSz*0.5,
			Y: cy - iconSz*0.5,
			W: iconSz,
			H: iconSz,
		}
		armedIcon := s.RGB(255, 255, 255)
		if theme.ContrastRatio(cur.Accent, armedIcon) < 2.2 {
			armedIcon = cur.OnAccent
		}
		idleIcon := cur.Ink.MixOklab(cur.Accent, 0.38*snap.progress)
		iconCol := mulColorAlpha(idleIcon.MixOklab(armedIcon, snap.armedMix), snap.opacity)
		p.Icon(icon, iconRect, iconCol)
	}
}

// appendEllipseFromTop 从 12 点钟方向顺时针构造闭合椭圆路径，供 Trim(0, progress) 绘制顺时针进度环。
func appendEllipseFromTop(path *ui.Path, cx, cy, rx, ry float32) {
	const k = float32(0.55228475)
	kx, ky := rx*k, ry*k
	path.MoveTo(cx, cy-ry)
	path.CubeTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	path.CubeTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	path.CubeTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	path.CubeTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	path.Close()
}
