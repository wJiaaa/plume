// native_scroll_math.go 提供 macOS 原生滚动物理引擎的纯数学与跨层认领基础原语：
// 光滑无硬墙 Apple c=0.55 橡皮筋曲线及其精确逆映射、Retina 2x 物理像素对齐、临界阻尼闭式弹簧求解与内层认领标记。
package layout

import (
	"math"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	bounceSpringOmega      = float64(18.0)          // 干脆利落的临界阻尼弹簧角频率（~260–340ms 干净归零，无过冲、无长尾微颤）
	bounceFirstFrameDt     = float64(1.0 / 120.0)   // 静止后首帧起步步长（8.33ms），杜绝旧 lastStepAt 引发 50ms 首帧瞬移
	bounceMaxStepDt        = float64(1.0 / 30.0)    // 单帧最大推进步长（33.3ms），防止切后台恢复瞬跳
	bounceStopVisual       = float32(0.4)           // 干净归零位移阈值（Retina 2x 不足 1 物理像素），彻底消除亚像素抗锯齿微颤
	bounceStopVel          = float32(12)            // 干净归零速度阈值（DIP/s）
	touchReleaseIdleWindow = 40 * time.Millisecond  // 触控板手指停顿抬手判定窗口（匹配 60–120Hz 上报间隔，消除悬空僵停）
	scrollVelStaleWindow   = 120 * time.Millisecond // 历史触控速度有效期，超时清零杜绝陈旧速度污染
	nestedIdleGap          = 220 * time.Millisecond
	nestedMomentumGap      = 500 * time.Millisecond
	nestedWheelGlideWindow = 160 * time.Millisecond // 覆盖 MyGo 原生 150ms 滚轮平滑动画
	innerScrollClaimWindow = 2 * time.Millisecond   // 真机同笔事件 Pass 1 微秒级跨层认领窗口
	maxTrackpadImpactVel   = float32(2800)          // 惯性撞边采样输入速度上限（DIP/s）
	maxBounceImpactVel     = float32(1300)          // 惯性撞边弹簧初速度上限（峰值约 26.6 DIP，柔和自然）
	momentumImpactGain     = float32(0.45)          // 惯性速度转撞边缓冲系数
	minMomentumImpactVel   = float32(160)           // 低于此速度静默停稳边界不弹跳
)

// innerScrollClaim 按窗口上下文隔离，在 Pass 1 由内向外遍历同一笔 ScrollEvent 时记录内层可滚控件认领，
// 并单独记录横向可滚容器认领，避免外层双指水平翻页手势误抢代码块、表格或编辑器的横向滚动。
type innerScrollClaim struct {
	at                time.Time
	dx, dy            float32
	precise, momentum bool
	horizAt           time.Time
	horizDX, horizDY  float32
	horizPrecise      bool
	horizMomentum     bool
}

var scrollClaimsByCtx sync.Map // map[*ui.Context]*innerScrollClaim

// BindWindowScrollClaim 在窗口根作用域登记当前窗口的内层滚动认领条目，并在窗口根卸载时释放。
// 子树内的滚动容器仅经 sharedScrollClaim 查找或按需创建，绝不在列表行或 Show 分支注册窗口级清理。
func BindWindowScrollClaim(c *ui.Context) {
	if c == nil {
		c = ui.Current()
	}
	if c == nil {
		return
	}
	cl := sharedScrollClaim(c)
	ui.OnCleanup(func() {
		scrollClaimsByCtx.CompareAndDelete(c, cl)
	})
}

func sharedScrollClaim(c *ui.Context) *innerScrollClaim {
	if c == nil {
		return &innerScrollClaim{}
	}
	if v, ok := scrollClaimsByCtx.Load(c); ok {
		return v.(*innerScrollClaim)
	}
	cl := &innerScrollClaim{}
	actual, _ := scrollClaimsByCtx.LoadOrStore(c, cl)
	return actual.(*innerScrollClaim)
}

func (cl *innerScrollClaim) mark(now time.Time, ev ui.ScrollEvent) {
	cl.at = now
	cl.dx = ev.DX
	cl.dy = ev.DY
	cl.precise = ev.Precise
	cl.momentum = ev.Momentum
}

func (cl *innerScrollClaim) matched(now time.Time, ev ui.ScrollEvent) bool {
	if cl.at.IsZero() {
		return false
	}
	d := now.Sub(cl.at)
	return d >= 0 && d < innerScrollClaimWindow && cl.dx == ev.DX && cl.dy == ev.DY && cl.precise == ev.Precise && cl.momentum == ev.Momentum
}

func (cl *innerScrollClaim) markHorizontal(now time.Time, ev ui.ScrollEvent) {
	cl.horizAt = now
	cl.horizDX = ev.DX
	cl.horizDY = ev.DY
	cl.horizPrecise = ev.Precise
	cl.horizMomentum = ev.Momentum
}

func (cl *innerScrollClaim) matchedHorizontal(now time.Time, ev ui.ScrollEvent) bool {
	if cl.horizAt.IsZero() {
		return false
	}
	d := now.Sub(cl.horizAt)
	return d >= 0 && d < innerScrollClaimWindow &&
		cl.horizDX == ev.DX && cl.horizDY == ev.DY &&
		cl.horizPrecise == ev.Precise && cl.horizMomentum == ev.Momentum
}

// MarkHorizontalScrollClaim 标记当前窗口的该笔滚动事件已被内层横向可滚控件（如编辑器/Diff 视图）认领，
// 供外层双指水平导航手势识别器避让。
func MarkHorizontalScrollClaim(c *ui.Context, now time.Time, ev ui.ScrollEvent) {
	if c == nil {
		c = ui.Current()
	}
	if c == nil {
		return
	}
	sharedScrollClaim(c).markHorizontal(now, ev)
}

func scrollDir(dy float32) int {
	if dy < 0 {
		return -1
	}
	return 1
}

// rubberbandDim 计算光滑无硬墙橡皮筋的渐近张力尺度：越拉越紧实，单调递增且自然收敛在 (64..110 DIP) 内。
func rubberbandDim(viewH float32) float32 {
	if viewH <= 0 {
		return 96
	}
	return max(float32(64), min(float32(110), viewH*0.22))
}

func applyRubberband(raw, viewH float32) float32 {
	return ui.Rubberband(raw, 0, 0, rubberbandDim(viewH))
}

// rubberbandInverse 为 ui.Rubberband(raw, 0, 0, dim) 的精确数学逆映射（同源 MyGo touch.go:rawFor），
// 保证回弹中途手指重新贴上触控板时 0px 瞬移无缝接管。
func rubberbandInverse(over, viewH float32) float32 {
	dim := rubberbandDim(viewH)
	a := abs32(over)
	if dim <= 0 || a < 1e-4 {
		return 0
	}
	if a >= dim*0.99 {
		a = dim * 0.99
	}
	const c = 0.55
	r := dim / c * (1/(1-a/dim) - 1)
	if over < 0 {
		return -r
	}
	return r
}

// quantizeOverscroll 将越界视觉位移对齐至 0.5 DIP（Retina 2x 单物理像素网格），低于停止阈值直接归零，
// 彻底杜绝滚动结束后字体与 1px 细线的亚像素微颤。
func quantizeOverscroll(over float32) float32 {
	if abs32(over) < bounceStopVisual {
		return 0
	}
	return float32(math.Round(float64(over)*2) / 2)
}

// stepCriticallyDamped 解析求解临界阻尼弹簧一步（帧率无关、永不震荡发散）。
func stepCriticallyDamped(x0, v0, omega, dt float64) (x, v float64) {
	if dt <= 0 {
		return x0, v0
	}
	if dt > bounceMaxStepDt {
		dt = bounceMaxStepDt
	}
	e := math.Exp(-omega * dt)
	c2 := v0 + omega*x0
	x = (x0 + c2*dt) * e
	v = (v0 - omega*c2*dt) * e
	return x, v
}

func abs32(v float32) float32 {
	return float32(math.Abs(float64(v)))
}
