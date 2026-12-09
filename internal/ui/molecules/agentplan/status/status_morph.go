// status_morph.go 提供胶囊与极简锚定浮层共用的克制圆角解析与收起态内联快捷动作芯片。
package status

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// islandRadii 返回与全局圆角规范对齐的收起态克制胶囊圆角（10–12px）与浮层卡片圆角（p.RCard）。
func islandRadii(p theme.Palette) (pillR, expandedR float32) {
	expandedR = p.RCard
	if expandedR <= 0 {
		expandedR = 14
	}
	expandedR = min(PillHeight*0.5, expandedR)
	pillBase := p.RBtn + 1
	if pillBase < 10 {
		pillBase = 11
	}
	pillR = min(expandedR, min(float32(12), pillBase))
	return pillR, expandedR
}

func buildQuickActionChip(
	key string,
	pal ui.Reader[theme.Palette],
	readAction func() *QuickAction,
	iconOnlyFn func() bool,
	onClick func(actionID string),
) {
	isIconOnly := func() bool { return iconOnlyFn != nil && iconOnlyFn() }
	toneColors := func() (fg, bg, bgHover s.Color) {
		cur := pal.Get()
		fg, bg, bgHover = cur.InkMuted, cur.CardHover, cur.Elevated
		if a := readAction(); a != nil {
			switch a.Tone {
			case QuickToneAccent:
				return cur.Accent, cur.Accent.Alpha(0.14), cur.Accent.Alpha(0.22)
			case QuickToneDanger:
				return cur.Danger, cur.Danger.Alpha(0.12), cur.Danger.Alpha(0.20)
			}
		}
		return fg, bg, bgHover
	}
	labelFn := func() string {
		if a := readAction(); a != nil {
			return a.Label
		}
		return ""
	}
	tipFn := func() string {
		if a := readAction(); a != nil {
			if a.Tooltip != "" {
				return a.Tooltip
			}
			return a.Label
		}
		return ""
	}
	iconFn := func() *ui.SVG {
		if a := readAction(); a != nil && a.Icon != nil {
			return a.Icon
		}
		return icons.ArrowUpRight
	}

	chipHover := ui.NewSignal(false)
	chipR := func() float32 {
		r := min(pal.Get().RSM, float32(7))
		if r <= 0 {
			return 7
		}
		return r
	}
	btn := ui.ButtonBase().Key(key).Style(
		s.Height(22), s.Radius(chipR), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			_, bg, bh := toneColors()
			if chipHover.Get() {
				return bh
			}
			return bg
		}),
		s.TextColor(func() s.Color { fg, _, _ := toneColors(); return fg }),
		s.Dynamic(func() s.Attr {
			if isIconOnly() {
				return s.Of(s.Width(22), s.Padding(0))
			}
			return s.Of(s.Padding(0, 8), s.Gap(4))
		}),
		theme.LivePressMotionState(),
		theme.HoverOf(pal),
	).Label(labelFn).Tooltip(tipFn)
	btn.OnHover(chipHover.Set)
	btn.Children(func() {
		ui.Icon(iconFn).Style(
			s.Width(11.5), s.Height(11.5), s.NoShrink(true),
			s.TextColor(func() s.Color { fg, _, _ := toneColors(); return fg }),
		)
		ui.Show(func() bool { return !isIconOnly() }, func() {
			ui.Text(labelFn).Style(
				s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium),
				s.TextColor(func() s.Color { fg, _, _ := toneColors(); return fg }),
				s.SingleLine(true),
			)
		})
	})
	btn.OnClick(func() {
		if a := ui.Untrack(readAction); a != nil && onClick != nil {
			onClick(a.ID)
		}
	})
}
