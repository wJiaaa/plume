// segmented.go 提供液态双沿差速分段选择器（Segmented），用于 2~5 个互斥选项的即时切换。
package form

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

type segmentedState struct {
	edge motion.EdgeTrack
}

// SegmentedOption 描述分段选择器中的单个选项（支持纯文字、图标+文字或纯图标紧凑模式）。
type SegmentedOption struct {
	Label    string
	Tooltip  string
	Icon     *ui.SVG
	IconSize float32
	IconOnly bool
}

// Segmented 渲染无外描边、2px 同心内衬的纯文字分段选择器（compact=true 为 24px 紧凑档，false 为 30px 常规档）。
func Segmented(c *ui.Context, p theme.Palette, key string, selected *int, labels []string, compact, reduced bool) (changed bool) {
	opts := make([]SegmentedOption, len(labels))
	for i, l := range labels {
		opts[i] = SegmentedOption{Label: l}
	}
	return SegmentedOptions(c, p, key, selected, opts, compact, reduced)
}

// SegmentedOptions 渲染支持图标与文字选项的分段选择器；指示块通过 satin EdgeTrack 在 Draw 阶段按 painter.Now() 推进。
func SegmentedOptions(c *ui.Context, p theme.Palette, key string, selected *int, opts []SegmentedOption, compact, reduced bool) (changed bool) {
	n := len(opts)
	if n == 0 || selected == nil {
		return false
	}
	if *selected < 0 || *selected >= n {
		*selected = -1
	}

	outerR := p.RBtn
	trackH := theme.HeightDefault
	cellH := theme.HeightCompact
	padX := theme.Space12
	fontSize := theme.FontSmall
	defaultIconSize := float32(13.5)
	if compact {
		trackH = theme.HeightSM
		cellH = 20
		padX = theme.Space8
		fontSize = theme.FontLabel
		outerR = p.RSM
		defaultIconSize = 12.5
	}
	railR := max(float32(0), outerR-2)

	track := ui.Row(c.Key(key)).Height(trackH).Padding(2).Gap(2).Radius(outerR).Background(p.Ink.Alpha(0.06)).AlignItems(ui.Center).Shrink(0)
	st := ui.Local(track, "plume-seg", func() segmentedState { return segmentedState{} })
	trackRect := track.Bounds()

	itemRects := make([]ui.Rect, n)
	track.Children(func() {
		for i, opt := range opts {
			act := *selected == i
			cellPadX := padX
			if opt.IconOnly && opt.Icon != nil {
				cellPadX = 6
			}
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-opt-%d", key, i))).Height(cellH).Padding(0, cellPadX).Radius(railR).
				Center().Cursor(ui.CursorPointer).Label(opt.Label)
			if tip := opt.Tooltip; tip != "" {
				btn.Tooltip(tip)
			} else if opt.IconOnly && opt.Label != "" {
				btn.Tooltip(opt.Label)
			}
			fg := p.Icon
			if act || btn.Hovered() {
				fg = p.Ink
			}
			icSize := opt.IconSize
			if icSize <= 0 {
				icSize = defaultIconSize
			}
			btn.Children(func() {
				icoKey := fmt.Sprintf("%s-opt-%d-ico", key, i)
				switch {
				case opt.Icon != nil && opt.IconOnly:
					action.AnimatedIcon(c, icoKey, opt.Icon, icSize, fg, btn.Hovered(), reduced)
				case opt.Icon != nil:
					ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
						action.AnimatedIcon(c, icoKey, opt.Icon, icSize, fg, btn.Hovered(), reduced)
						ui.Text(c, opt.Label).FontSize(fontSize).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
					})
				default:
					ui.Text(c, opt.Label).FontSize(fontSize).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
				}
			})
			itemRects[i] = btn.Bounds()
			if btn.Clicked() && *selected != i {
				*selected = i
				changed = true
			}
		}
	})

	current := *selected
	if current < 0 || current >= n {
		return changed
	}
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
