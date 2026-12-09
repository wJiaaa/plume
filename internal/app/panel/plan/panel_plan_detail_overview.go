// panel_plan_detail_overview.go 提供统一计划节点详情的草案输入外壳与耗时格式化辅助。
package plan

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func buildDraftModeTab(key string, labelFn func() string, activeFn func() bool, onClick func()) {
	pal := theme.Reader()
	btn := ui.ButtonBase().Key(key).Label(labelFn).Style(
		s.Height(theme.HeightXS), s.Padding(0, 8),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			if activeFn() {
				return s.Of(
					s.Radius(cur.RXS), s.Background(cur.Float), s.TextColor(cur.Ink),
					s.BorderWidth(1), s.BorderColor(cur.LineSoft), theme.HoverAttr(cur.Animating),
				)
			}
			return s.Of(
				s.Radius(cur.RXS), s.Background(s.Transparent), s.TextColor(cur.InkMuted),
				s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)), theme.HoverAttr(cur.Animating),
			)
		}),
	)
	btn.Children(func() {
		ui.Text(labelFn).Style(s.FontSize(theme.FontLabel), s.SingleLine(true))
	})
	btn.OnClick(onClick)
}

func buildDraftInputShell(pal ui.Reader[theme.Palette], padY, padX float32, child func()) {
	ui.Box().Style(
		s.Grow(1), s.MinWidth(0), s.Width(s.Fill), s.Padding(padY, padX), s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RSM), s.Background(cur.Input), s.BorderColor(cur.Line),
				s.FocusWithin(s.BorderColor(cur.Accent)), theme.HoverAttr(cur.Animating),
			)
		}),
	).Children(child)
}

func formatPlanDuration(sec int) string {
	if sec <= 0 {
		return ""
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	mins, rem := sec/60, sec%60
	if mins < 60 {
		if rem == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm %ds", mins, rem)
	}
	return fmt.Sprintf("%dh %02dm", mins/60, mins%60)
}
