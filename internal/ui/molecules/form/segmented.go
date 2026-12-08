// segmented.go 提供液态双沿差速分段选择器（Segmented），用于 2~5 个互斥选项的即时切换。
package form

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

// SegmentedOption 描述分段选择器中的单个选项（支持纯文字、图标+文字或纯图标紧凑模式）。
type SegmentedOption struct {
	Label    string
	Tooltip  string
	Icon     *ui.SVG
	IconSize float32
	IconOnly bool
}

// Segmented 渲染无外描边、2px 同心内衬的纯文字分段选择器（compact=true 为 24px 紧凑档，false 为 30px 常规档）。
func Segmented(p theme.Palette, key string, selected *ui.Signal[int], labels []string, compact, reduced bool, onChange ...func(int)) ui.Element {
	opts := make([]SegmentedOption, len(labels))
	for i, l := range labels {
		opts[i] = SegmentedOption{Label: l}
	}
	return SegmentedOptions(p, key, selected, opts, compact, reduced, onChange...)
}

// SegmentedOptions 渲染支持图标与文字选项的分段选择器；指示块通过 satin EdgeTrack 在 Draw 阶段按 painter.Now() 推进。
func SegmentedOptions(p theme.Palette, key string, selected *ui.Signal[int], opts []SegmentedOption, compact, reduced bool, onChange ...func(int)) ui.Element {
	n := len(opts)
	if n == 0 {
		return ui.Element{}
	}
	if selected == nil {
		selected = ui.NewSignal(-1)
	}
	isReduced := reduced || p.Reduced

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

	edge := &motion.EdgeTrack{}
	track := ui.Row().Key(key).Style(
		s.Height(trackH), s.Padding(2), s.Gap(2),
		s.Radius(outerR), s.Background(p.Ink.Alpha(0.06)),
		s.Align(s.Center), s.NoShrink(true),
	)

	btns := make([]ui.Element, n)
	track.Children(func() {
		for i, opt := range opts {
			idx := i
			cellPadX := padX
			if opt.IconOnly && opt.Icon != nil {
				cellPadX = 6
			}
			btn := ui.ButtonBase().Key(fmt.Sprintf("%s-opt-%d", key, idx)).Group().Style(
				s.Height(cellH), s.Padding(0, cellPadX),
				s.Radius(railR), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.TextColor(p.Icon),
				s.Hover(s.TextColor(p.Ink)),
				s.When(func() bool { return selected.Get() == idx }, s.TextColor(p.Ink)),
			).Label(opt.Label)
			if tip := opt.Tooltip; tip != "" {
				btn.Tooltip(tip)
			} else if opt.IconOnly && opt.Label != "" {
				btn.Tooltip(opt.Label)
			}
			icSize := opt.IconSize
			if icSize <= 0 {
				icSize = defaultIconSize
			}
			btn.Children(func() {
				icoKey := fmt.Sprintf("%s-opt-%d-ico", key, idx)
				switch {
				case opt.Icon != nil && opt.IconOnly:
					action.AnimatedIconGroup(icoKey, opt.Icon, icSize, s.Color{}, isReduced)
				case opt.Icon != nil:
					ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
						action.AnimatedIconGroup(icoKey, opt.Icon, icSize, s.Color{}, isReduced)
						ui.Text(opt.Label).Style(s.FontSize(fontSize), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
					})
				default:
					ui.Text(opt.Label).Style(s.FontSize(fontSize), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
				}
			})
			btn.OnClick(func() {
				if selected.Peek() == idx {
					return
				}
				selected.Set(idx)
				for _, cb := range onChange {
					if cb != nil {
						cb(idx)
					}
				}
			})
			btns[idx] = btn
		}
	})

	trackSize := track.Size()
	ui.Effect(func() {
		_ = selected.Get()
		_ = trackSize.Get()
		track.Repaint()
	})

	track.Draw(func(painter *ui.Painter, tr ui.Rect) {
		cur := selected.Peek()
		if cur < 0 || cur >= n {
			return
		}
		target := btns[cur].Bounds()
		if target.W <= 0 || tr.W <= 0 {
			return
		}
		left := target.X - tr.X
		right := left + target.W
		now := painter.Now()
		edge.Sync(now, cur, left, right, isReduced, true)
		l, r, scaleY, moving := edge.Sample(now)
		if moving {
			painter.RepaintNext()
		}
		if r-l < 2 {
			return
		}
		h := (tr.H - 4) * scaleY
		kr := ui.Rect{X: tr.X + l, Y: tr.Y + (tr.H-h)/2, W: r - l, H: h}
		d := p.DarkMix
		if shadowAlpha := 0.14 * (1 - d); shadowAlpha > 0.005 {
			painter.Shadow(kr, railR, 0, 1, 2.5, 0, s.RGBA(0, 0, 0, shadowAlpha))
		}
		painter.Fill(kr, p.Shell.MixOklab(p.Elevated, d), railR)
		if strokeAlpha := 0.06 * (1 - d); strokeAlpha > 0.005 {
			painter.Border(kr, p.Ink.Alpha(strokeAlpha), 0.5, railR)
		}
	})
	return track
}
