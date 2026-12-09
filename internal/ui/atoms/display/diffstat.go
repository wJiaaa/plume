// diffstat.go 提供等宽数字（tnum）绿 +N / 红 −M 改动行数统计与千分位整数格式化。
package display

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// FormatGroupedInt 将整数格式化为带千分位逗号的字符串（如 12345 → "12,345"）。
func FormatGroupedInt(n int) string {
	neg := n < 0
	if neg {
		n = -n
	}
	raw := fmt.Sprintf("%d", n)
	if len(raw) <= 3 {
		if neg {
			return "-" + raw
		}
		return raw
	}
	out := make([]byte, 0, len(raw)+(len(raw)-1)/3+1)
	if neg {
		out = append(out, '-')
	}
	rem := len(raw) % 3
	if rem == 0 {
		rem = 3
	}
	out = append(out, raw[:rem]...)
	for i := rem; i < len(raw); i += 3 {
		out = append(out, ',')
		out = append(out, raw[i:i+3]...)
	}
	return string(out)
}

// DiffStat 渲染统一风格的绿 +N / 红 −M 改动行数统计（等宽数字 tnum + Unicode 负号 −）。
func DiffStat(added, removed int, fontSize, gap float32, grouped, showZero bool) {
	if !showZero && added <= 0 && removed <= 0 {
		return
	}
	if fontSize <= 0 {
		fontSize = theme.FontCaption
	}
	if gap <= 0 {
		gap = theme.Space4
	}
	fmtNum := func(n int) string {
		if grouped {
			return FormatGroupedInt(n)
		}
		return fmt.Sprintf("%d", n)
	}
	r := theme.Reader()
	ui.Row().Style(s.Gap(gap), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		if showZero || added > 0 {
			ui.Text("+"+fmtNum(added)).Style(
				s.Font("monospace"), s.FontSize(fontSize),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ok })), s.FontFeatures("tnum"), s.SingleLine(true),
			)
		}
		if showZero || removed > 0 {
			ui.Text("−"+fmtNum(removed)).Style(
				s.Font("monospace"), s.FontSize(fontSize),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })), s.FontFeatures("tnum"), s.SingleLine(true),
			)
		}
	})
}
