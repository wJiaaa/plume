// clickable_box_disabled_width_test.go 防止按钮在禁用与可用之间切换时因描边增减而改变宽度。
package primitive

import (
	"testing"

	"plume/internal/ui/tokens/theme"
)

func TestDisabledToggleKeepsBorderWidth(t *testing.T) {
	for _, dark := range []bool{false, true} {
		pal := theme.Compute(dark, theme.AccentBlue, 0.5)
		for _, tone := range []BoxTone{TonePrimary, ToneAccent, ToneDanger, ToneOutline, ToneDangerOutline, ToneSoft, ToneGhost} {
			on, off := ResolveBoxColors(pal, tone, false, false, false), ResolveBoxColors(pal, tone, false, false, true)
			if on.HasBorder != off.HasBorder {
				t.Errorf("tone=%v dark=%v 可用与禁用的描边不一致：%v / %v", tone, dark, on.HasBorder, off.HasBorder)
			}
		}
	}
}
