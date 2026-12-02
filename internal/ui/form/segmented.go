// segmented.go 提供液态双沿差速分段选择器（Segmented），用于 2~5 个互斥选项的即时切换。
package form

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/theme"
)

type segmentedState struct {
	edge motion.EdgeTrack
}

// Segmented 渲染无外描边、2px 同心内衬的分段选择器（compact=true 为 24px 紧凑档，false 为 30px 常规档）。
// 指示块通过 satin EdgeTrack 在 Draw 阶段按 painter.Now() 推进，动画帧只重绘不触发整树重排。
func Segmented(c *ui.Context, p theme.Palette, key string, selected *int, labels []string, compact, reduced bool) (changed bool) {
	n := len(labels)
	if n == 0 || selected == nil {
		return false
	}
	if *selected < 0 || *selected >= n {
		*selected = 0
	}

	outerR := p.RBtn
	trackH := theme.HeightDefault
	cellH := theme.HeightCompact
	padX := theme.Space12
	fontSize := theme.FontSmall
	if compact {
		trackH = theme.HeightSM
		cellH = 20
		padX = theme.Space8
		fontSize = theme.FontLabel
		outerR = p.RSM
	}
	railR := max(float32(0), outerR-2)

	track := ui.Row(c.Key(key)).Height(trackH).Padding(2).Gap(2).Radius(outerR).Background(p.Ink.Alpha(0.06)).AlignItems(ui.Center)
	st := ui.Local(track, "plume-seg", func() segmentedState { return segmentedState{} })
	trackRect := track.Bounds()

	itemRects := make([]ui.Rect, n)
	track.Children(func() {
		for i, label := range labels {
			act := *selected == i
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-opt-%d", key, i))).Height(cellH).Padding(0, padX).Radius(railR).
				Center().Cursor(ui.CursorPointer).Label(label)
			fg := p.InkMuted
			if act || btn.Hovered() {
				fg = p.Ink
			}
			btn.Children(func() {
				ui.Text(c, label).FontSize(fontSize).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
			})
			itemRects[i] = btn.Bounds()
			if btn.Clicked() && *selected != i {
				*selected = i
				changed = true
			}
		}
	})

	current := *selected
	target := itemRects[current]
	if target.W <= 0 || trackRect.W <= 0 {
		return changed
	}
	left := target.X - trackRect.X
	right := left + target.W
	st.edge.Sync(c.Now(), current, left, right, reduced, true)
	track.Draw(func(painter *ui.Painter, tr ui.Rect) {
		now := painter.Now()
		st.edge.Sync(now, current, left, right, reduced, true)
		l, r, scaleY, moving := st.edge.Sample(now)
		if moving {
			painter.AnimationFrame()
		}
		if r-l < 2 {
			return
		}
		h := (tr.H - 4) * scaleY
		kr := ui.Rect{X: tr.X + l, Y: tr.Y + (tr.H-h)/2, W: r - l, H: h}
		d := p.DarkMix
		if shadowAlpha := 0.14 * (1 - d); shadowAlpha > 0.005 {
			painter.Shadow(kr, railR, 0, 1, 2.5, 0, ui.RGBA(0, 0, 0, shadowAlpha))
		}
		painter.Fill(kr, p.Shell.MixOklab(p.Elevated, d), railR)
		if strokeAlpha := 0.06 * (1 - d); strokeAlpha > 0.005 {
			painter.Stroke(kr, p.Ink.Alpha(strokeAlpha), railR, 0.5)
		}
	})
	return changed
}
