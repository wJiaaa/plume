// motion_effects.go 实现呼吸指示点、思考球画布与虚线环转圈器。
package anim

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/engines/thinking"
	"plume/internal/ui/tokens/theme"
)

// breatheFrameRate 将 2.4s 慢速 12x12 呼吸点帧率收口到 30fps，视觉平滑度无感下降而多会话待机重绘与悬停开销减半。
const breatheFrameRate = 30

// DrawPlumeBreathe 画会话在跑时的呼吸点：2.4s 双波纹（错开半周期，scale 0.3→1，opacity 0.55→0）
// + 核心微胀（0.58→0.62）+ accent ↔ violet 色相流动。
func DrawPlumeBreathe[AC, VC ColorValue](size float32, accentVal AC, violetVal VC, reduced bool) {
	readAccent, _, _ := colorValueReader(accentVal)
	readViolet, _, _ := colorValueReader(violetVal)
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
	theme.RepaintOnTheme(box)
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		accent, violet := ui.Untrack(readAccent), ui.Untrack(readViolet)
		if reduced || theme.Peek().Reduced {
			coreR := size * 0.29
			painter.Fill(ui.Rect{X: cx - coreR, Y: cy - coreR, W: coreR * 2, H: coreR * 2}, accent, coreR)
			return
		}
		painter.AnimationFrameRate(breatheFrameRate)
		t := float32(math.Mod(float64(painter.Now().UnixMilli()), 2400.0) / 2400.0)
		col := accent.MixOklab(violet, plumeBreatheHueMix(t))

		offsets := [2]float32{0, 0.5}
		for _, offset := range offsets {
			wt := t + offset
			if wt >= 1 {
				wt -= 1
			}
			k := easeSineInOut(wt)
			waveR := (size * 0.5) * (0.30 + 0.70*k)
			waveAlpha := 0.55 * (1.0 - k)
			if waveAlpha > 0.01 {
				waveCol := accent.MixOklab(violet, plumeBreatheHueMix(wt))
				painter.Border(
					ui.Rect{X: cx - waveR, Y: cy - waveR, W: waveR * 2, H: waveR * 2},
					waveCol.Alpha(waveAlpha),
					1.35,
					waveR,
				)
			}
		}

		var coreScale float32
		switch {
		case t < 0.33:
			coreScale = 0.58 + 0.04*easeSineInOut(t/0.33)
		case t < 0.66:
			coreScale = 0.62 - 0.02*easeSineInOut((t-0.33)/0.33)
		default:
			coreScale = 0.60 - 0.02*easeSineInOut((t-0.66)/0.34)
		}
		coreR := (size * 0.5) * coreScale
		painter.Fill(ui.Rect{X: cx - coreR, Y: cy - coreR, W: coreR * 2, H: coreR * 2}, col, coreR)
	})
}

// plumeBreatheHueMix 对应 0%/33% accent -> 66% violet -> 100% accent 的色相曲线。
func plumeBreatheHueMix(t float32) float32 {
	switch {
	case t <= 0.33:
		return 0
	case t <= 0.66:
		return easeSineInOut((t - 0.33) / 0.33)
	default:
		return 1 - easeSineInOut((t-0.66)/0.34)
	}
}

// DrawThinkingOrbForMood 使用完整移植的 thinking-orbs@0.3.2 引擎画 9 种 Mood 的纯单色思考球。
func DrawThinkingOrbForMood(size float32, mood string, reduced bool) {
	pal := theme.Reader()
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
	theme.RepaintOn(box, pal)
	origin := ui.Current().Now()
	scratch := &thinking.RenderScratch{}
	resolved := thinking.ResolvePreset(mood, float64(size))
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		orbSize := float64(min(r.W, r.H))
		if orbSize <= 0 {
			return
		}
		cur := pal.Peek()
		t := thinking.StaticSeconds
		if !reduced && !cur.Reduced {
			painter.AnimationFrameRate(thinking.FrameRate)
			elapsed := max(0.0, painter.Now().Sub(origin).Seconds())
			t = elapsed * resolved.Speed()
		}
		frame := thinking.BuildFrameInto(&resolved, orbSize, t, scratch)
		thinking.PaintFrameWithScratch(painter, r, frame, cur.DarkMix, scratch)
	})
}

// paintActionSpinner 负责 ActionSpinner 的双路径绘制：GPU 走 SDF 着色器，软件后端走矢量描边。
func paintActionSpinner(painter *ui.Painter, r ui.Rect, col s.Color, reduced bool, values *shader.Values) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	boxSize := min(r.W, r.H)
	strokeW := max(float32(1.2), boxSize*(2.0/24.0))
	rad := max(float32(1), boxSize*(10.0/24.0))
	trackRect := ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}
	if reduced {
		painter.Border(trackRect, col.Alpha(0.5), strokeW, rad)
		return
	}
	painter.Border(trackRect, col.Alpha(0.18), strokeW, rad)
	painter.AnimationFrameRate(thinking.FrameRate)
	ms := math.Mod(float64(painter.Now().UnixMilli()), 1100.0)
	if ms < 0 {
		ms += 1100.0
	}
	start := float32(ms / 1100.0)
	const arcSweepRad float32 = 19.2 / 10.0
	if painter.Accelerated() && values != nil {
		values.Color(spinnerColorVar, col).
			Float(spinnerPhaseVar, start*2*math.Pi).
			Float(spinnerSweepVar, arcSweepRad).
			Float(spinnerRadiusVar, rad).
			Float(spinnerHalfWVar, strokeW*0.5).
			Float(spinnerModeVar, 0)
		spinnerRingShader.Draw(painter, r, shader.Options{Values: values})
		return
	}
	circum := float32(2 * math.Pi * float64(rad))
	arcLen := rad * arcSweepRad
	arc := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Dash(-start*circum, arcLen, circum-arcLen)
	painter.StrokePath(arc, strokeW, col)
}

// DrawStatusSpinner 对齐原版 Plume StatusSpinner：6 段等分圆头等亮度虚线环，1100ms 匀速旋转；
// reduced 时切为 0.5 透明度实线圆。GPU 走纯 SDF 着色器，软件后端走原生矢量描边。
func DrawStatusSpinner[C ColorValue](size float32, colVal C, reduced bool) {
	readCol, _, _ := colorValueReader(colVal)
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
	theme.RepaintOnTheme(box)
	values := spinnerRingShader.NewValues()
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		col := ui.Untrack(readCol)
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		boxSize := min(r.W, r.H)
		strokeW := max(float32(1.2), boxSize*(2.0/24.0))
		rad := max(float32(1), boxSize*(10.0/24.0))
		if reduced || theme.Peek().Reduced {
			trackRect := ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}
			painter.Border(trackRect, col.Alpha(0.5), strokeW, rad)
			return
		}
		painter.AnimationFrameRate(thinking.FrameRate)
		ms := math.Mod(float64(painter.Now().UnixMilli()), 1100.0)
		if ms < 0 {
			ms += 1100.0
		}
		progress := float32(ms / 1100.0)
		if painter.Accelerated() && values != nil {
			values.Color(spinnerColorVar, col).
				Float(spinnerPhaseVar, progress*2*math.Pi).
				Float(spinnerSweepVar, math.Pi/6.0).
				Float(spinnerRadiusVar, rad).
				Float(spinnerHalfWVar, strokeW*0.5).
				Float(spinnerModeVar, 1)
			spinnerRingShader.Draw(painter, r, shader.Options{Values: values})
			return
		}
		circum := float32(2 * math.Pi * float64(rad))
		dash := circum / 12.0
		ring := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Dash(-progress*circum, dash, dash)
		painter.StrokePath(ring, strokeW, col)
	})
}
