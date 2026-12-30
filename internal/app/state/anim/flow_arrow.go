// flow_arrow.go 实现「回到最新」按钮里的下箭头：执行中收成横排三个小点，依次亮起并往下轻沉；悬停或执行结束时三点连回完整箭头。
package anim

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	flowArrowPeriod    = 1400 * time.Millisecond
	flowArrowMorph     = 160 * time.Millisecond
	flowArrowFrameRate = 30
	// flowArrowLag 是相邻两点的相位差，读起来是一道亮光从左到右依次往下点。
	flowArrowLag = 0.13
	// flowArrowSpread 是收成三点时的横向放大倍数：箭头两角只隔 14 格，直接当点距会挤在一起。
	flowArrowSpread = float32(1.42)
	// flowArrowDip 是点亮时往下沉的距离（24 格坐标）。
	flowArrowDip = float32(3)
)

// FlowArrowSpec 描述一枚可在「三点」与「箭头」之间连续变形的下箭头。
type FlowArrowSpec struct {
	Size    float32
	Running func() bool // 是否正在执行
	Hovered func() bool
	Dots    func(theme.Palette) s.Color // 三点颜色
	Arrow   func(theme.Palette) s.Color // 箭头常态颜色
	Hover   func(theme.Palette) s.Color // 箭头悬停颜色
}

// DrawFlowArrow 渲染下箭头。没有在执行时与普通下箭头图标完全一致，也不申请动画帧；减少动效时三点静止显示。
func DrawFlowArrow(spec FlowArrowSpec) {
	pal := theme.Reader()
	reduced := theme.ReducedOf(pal)
	c := ui.Current()
	origin := c.Now()
	toFloat := func(on bool) float32 {
		if on {
			return 1
		}
		return 0
	}
	morph := theme.AnimateToOrJump(func() float32 { return toFloat(!spec.Running() || spec.Hovered()) },
		ui.Animation{Duration: flowArrowMorph, Ease: theme.EasePlumeOut}, reduced)
	hover := theme.AnimateToOrJump(func() float32 { return toFloat(spec.Hovered()) },
		ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut}, reduced)

	box := ui.Box().Style(s.Width(spec.Size), s.Height(spec.Size), s.NoShrink(true)).IgnoreInput(true)
	theme.RepaintOnTheme(box)
	ui.Watch(func() [2]float32 { return [2]float32{morph.Get(), hover.Get()} }, func(_, _ [2]float32) { box.Repaint() })
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		cur := pal.Peek()
		m := min(float32(1), max(float32(0), morph.Peek()))
		phase := float64(-1)
		if still := cur.Reduced || ui.Untrack(reduced); m < 1 && !still {
			painter.AnimationFrameRate(flowArrowFrameRate)
			phase = float64(painter.Now().Sub(origin)%flowArrowPeriod) / float64(flowArrowPeriod)
		}
		arrow := spec.Arrow(cur).MixOklab(spec.Hover(cur), min(float32(1), max(float32(0), hover.Peek())))
		paintFlowArrow(painter, r, m, phase, spec.Dots(cur), arrow)
	})
}

// flowGlow 返回某个点在给定相位的亮度（0 到 1）：前半个周期亮一次再暗下去，后半个周期休息；phase 为负表示静止。
func flowGlow(phase, lag float64) float32 {
	if phase < 0 {
		return 0
	}
	p := phase - lag
	if p < 0 {
		p++
	}
	if p >= 0.5 {
		return 0
	}
	return float32(0.5 - 0.5*math.Cos(4*math.Pi*p))
}

// paintFlowArrow 按 Lucide arrow-down（24 格：竖线 12,5→12,19，两翼 5,12→12,19 与 19,12→12,19）绘制；m 从 0（三点）到 1（箭头）。
// 三点就落在箭头的两个翼尖和竖线中点上：变形时两侧的点划向箭头尖，中间的点往上下拉成竖线。
func paintFlowArrow(painter *ui.Painter, r ui.Rect, m float32, phase float64, dots, arrow s.Color) {
	k := min(r.W, r.H) / 24
	ox, oy := r.X+(r.W-24*k)/2, r.Y+(r.H-24*k)/2
	spread := theme.Lerp(flowArrowSpread, 1, m)
	at := func(x, y float32) (float32, float32) { return ox + (12+(x-12)*spread)*k, oy + y*k }
	lx, midY := at(5, 12)
	rx, _ := at(19, 12)
	cx, tipY := at(12, 19)
	_, topY := at(12, 5)
	col := dots.MixOklab(arrow, m)
	width := max(float32(1.1), 2*k)

	if m > 0.01 {
		line := func(x0, y0, x1, y1 float32) {
			path := (&ui.Path{}).MoveTo(x0, y0).Cap(ui.RoundCap)
			path.LineTo(theme.Lerp(x0, x1, m), theme.Lerp(y0, y1, m))
			painter.StrokePath(path, width, col)
		}
		line(lx, midY, cx, tipY)
		line(rx, midY, cx, tipY)
		line(cx, midY, cx, topY)
		line(cx, midY, cx, tipY)
	}
	if m >= 1 {
		return
	}
	for i, x := range [3]float32{lx, cx, rx} {
		glow := flowGlow(phase, float64(i)*flowArrowLag)
		alpha := theme.Lerp(0.45, 1, glow)
		if phase < 0 {
			alpha = 1
		}
		rad := theme.Lerp(2.7*k, width/2, m)
		y := midY + flowArrowDip*k*glow*(1-m)
		painter.Fill(ui.Rect{X: x - rad, Y: y - rad, W: 2 * rad, H: 2 * rad}, col.Alpha(theme.Lerp(alpha, 1, m)), rad)
	}
}
