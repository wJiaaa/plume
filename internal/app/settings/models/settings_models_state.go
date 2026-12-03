// settings_models_state.go 定义模型设置页的状态结构、弹窗草稿初始化与确定性色相供应商头像控件。
package models

import (
	"math"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

var providerAPIFormats = []llm.APIFormat{
	llm.APIOpenAIResponses,
	llm.APIOpenAIChat,
	llm.APIAnthropicMessages,
}

var providerAPIFormatLabels = []string{
	"Responses",
	"Chat Completions",
	"Messages",
}

// buildProviderAvatar 对齐 Electron ProviderAvatar：按名称稳定哈希生成色相，在浅/深色下自动与 ink 混合保证可读性。
func buildProviderAvatar(c *ui.Context, name string, size float32, dimmed bool, p theme.Palette) {
	hue := 7
	for _, r := range name {
		hue = (hue*31 + int(r)) % 360
	}
	if hue < 0 {
		hue += 360
	}
	initial := "?"
	for _, r := range strings.TrimSpace(name) {
		initial = string(unicode.ToUpper(r))
		break
	}
	base := hslColor(float64(hue), 0.65, 0.52)
	bg := base.Alpha(0.15)
	fg := base.MixOklab(p.Ink, 0.28)
	radius, fontSize := p.RSM, theme.FontCaption
	if size >= 32 {
		radius, fontSize = p.RBtn, theme.FontH3
	}
	box := ui.Box(c).Size(size, size).Radius(radius).Background(bg).Center().Shrink(0)
	if dimmed {
		box.Opacity(0.5)
	}
	box.Children(func() {
		ui.Text(c, initial).FontSize(fontSize).FontWeight(theme.WeightSemibold).TextColor(fg).SingleLine()
	})
}

func hslColor(h, s, l float64) ui.Color {
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60.0, 2)-1))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	toByte := func(v float64) uint8 {
		n := math.Round((v + m) * 255)
		if n < 0 {
			return 0
		}
		if n > 255 {
			return 255
		}
		return uint8(n)
	}
	return ui.RGB(toByte(r), toByte(g), toByte(b))
}
