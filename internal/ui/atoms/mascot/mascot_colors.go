// mascot_colors.go 定义四大 Arc Mascot 家族的精致 16 色盘、明暗双主题 Oklab 受光锚色与明亮白眼对比配色引擎。
// 遵循零外圈边框与高对比白眼原则：所有饱和/深色本体配纯净明亮白眼，仅极浅色（如经典 sheet 白幽灵）切换深墨眼。
package mascot

import (
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// ResolvedColors 汇总经明暗主题与去饱和调校后的四大 Mascot 家族共享绘制色组。
type ResolvedColors struct {
	BodyMid      s.Color // 主体平涂色
	BodyTop      s.Color // 受光高光锚色（用于 Pebble/Ghost 微反光与光点）
	BodyShade    s.Color // 同轮廓双层错位立体暗面色（无外圈黑边）
	Highlight    s.Color // 克制左上柔反光色
	Eye          s.Color // 明亮纯净白眼（仅极浅色 > 0.72 切换深墨眼）
	DotBase      s.Color // 伴生光点 / 星芒主色
	DotAccent    s.Color // 强调光点 / 脉冲环色
	GroundShadow s.Color // 柔和接触投影色

	CubeTop   s.Color // Cube Oklab 顶面最亮锚色
	CubeFront s.Color // Cube Oklab 正面居中锚色
	CubeSide  s.Color // Cube Oklab 侧面最暗锚色

	PixelScreen     s.Color // Pixel 深色复古 CRT 屏底色
	PixelEye        s.Color // Pixel 磷光亮色像素眼
	PixelErrorScr   s.Color // Pixel 出错微染红底屏
	PixelErrorEye   s.Color // Pixel 出错危险玫红 × × 眼
	PixelBlush      s.Color // Pixel done 态腮红
	PixelAntennaTip s.Color // Pixel 顶部天线发光尖端
	PixelBubbleBg   s.Color // Pixel thinking 思考云底色
	PixelBubbleDot  s.Color // Pixel thinking 跑马灯高亮像素点
	PixelKeyBg      s.Color // Pixel writing 键盘底板
	PixelKeyLit     s.Color // Pixel writing 闪烁键帽
}

var paletteOrder = []string{
	"blue", "green", "pink", "teal", "violet", "brown", "orange", "red",
	"yellow", "indigo", "lime", "sky", "rose", "mint", "coral", "plum",
}

// 精调 16 色不撞脸颜料盘：去除廉价荧光感，确保浅/深双主题通透耐看且与纯净白眼形成高对比度。
var paletteHex = map[string]string{
	"blue":   "#2d6ff7",
	"green":  "#19975a",
	"pink":   "#d93884",
	"teal":   "#0f948e",
	"violet": "#7c52ec",
	"brown":  "#7a5338",
	"orange": "#e5781c",
	"red":    "#dc4444",
	"yellow": "#cf8f14",
	"indigo": "#4e56e5",
	"lime":   "#5c9c24",
	"sky":    "#1b8fd8",
	"rose":   "#e05176",
	"mint":   "#1ca374",
	"coral":  "#e65f40",
	"plum":   "#9c43b8",
}

// 额外内置命名色（不在 16 色盘中，供经典浅白小幽灵 sheet 或深墨炭 ink 显式调用）。
var extraNamedHex = map[string]string{
	"sheet": "#f2f4f8",
	"ink":   "#1c1f28",
}

// PaletteNames 返回内置 16 色不撞脸调色板名称列表的副本。
func PaletteNames() []string {
	out := make([]string, len(paletteOrder))
	copy(out, paletteOrder)
	return out
}

// ColorByName 根据名称返回内置调色板的 style.Color；支持 16 主色及 "sheet"/"ink"，未知名称回退为 blue。
func ColorByName(name string) s.Color {
	key := strings.ToLower(strings.TrimSpace(name))
	if hex, ok := paletteHex[key]; ok {
		return s.Hex(hex)
	}
	if hex, ok := extraNamedHex[key]; ok {
		return s.Hex(hex)
	}
	return s.Hex(paletteHex["blue"])
}

func inferDarkMixFromPainter(painter *ui.Painter) float32 {
	wt := painter.Theme()
	if wt == nil || !wt.Background.IsSet() {
		return 0
	}
	return clamp01((0.55 - colorLuminance(wt.Background)) / 0.35)
}

// ResolveColors 根据本体基准色、连续明暗插值 darkMix、主题强调色与去饱和度计算四大 Mascot 家族绘制色组。
func ResolveColors(base s.Color, darkMix float32, accent s.Color, desaturate float32) ResolvedColors {
	darkMix, desaturate = clamp01(darkMix), clamp01(desaturate)
	if !base.IsSet() || base.A == 0 {
		base = ColorByName("blue")
	}
	if !accent.IsSet() || accent.A == 0 {
		accent = s.Hex("#339cff")
	}
	white, deep := s.Hex("#ffffff"), s.Hex("#10131c")
	ink := s.Hex("#181a20")

	// 暗色主题下仅轻微提亮保持饱和质感，不洗白发灰。
	body := base.MixOklab(white, theme.Lerp(0.0, 0.08, darkMix))
	if desaturate > 0 {
		body = desaturateColor(body, desaturate)
	}

	lum := colorLuminance(body)
	isLightBody := lum > 0.72

	var bodyTop, bodyShade, eye s.Color
	if isLightBody {
		// 经典极浅色本体（如 sheet 白幽灵）：用柔和冷灰暗面 + 深墨眼保证明暗清晰。
		bodyTop = body.MixOklab(white, 0.35)
		bodyShade = body.MixOklab(s.Hex("#8a93a6"), theme.Lerp(0.24, 0.30, darkMix))
		eye = ink
	} else {
		bodyTop = body.MixOklab(white, theme.Lerp(0.22, 0.25, darkMix))
		bodyShade = body.MixOklab(deep, theme.Lerp(0.24, 0.34, darkMix))
		eye = white
	}

	// Cube Oklab 三面受光锚色（top 最亮 / front 居中 / side 最暗）。
	cubeTop := body.MixOklab(white, theme.Lerp(0.22, 0.24, darkMix))
	cubeFront := body
	cubeSide := body.MixOklab(deep, theme.Lerp(0.28, 0.36, darkMix))
	if isLightBody {
		cubeTop = body.MixOklab(white, 0.45)
		cubeFront = body.MixOklab(s.Hex("#cfd6e3"), 0.14)
		cubeSide = body.MixOklab(s.Hex("#8892a8"), 0.32)
	}

	dotBase := body.MixOklab(white, theme.Lerp(0.10, 0.20, darkMix))
	if isLightBody {
		dotBase = body.MixOklab(ink, 0.26)
	}
	dotAccent := accent.MixOklab(white, theme.Lerp(0.04, 0.14, darkMix))
	if desaturate > 0 {
		dotBase = desaturateColor(dotBase, desaturate)
		dotAccent = desaturateColor(dotAccent, desaturate)
	}

	// Pixel 复古 CRT 屏幕、磷光眼、思考气泡与键盘色组。
	pixelScreen := body.MixOklab(s.Hex("#0d1018"), 0.78)
	pixelEye := white.MixOklab(bodyTop, 0.12)
	if desaturate > 0 {
		pixelEye = desaturateColor(pixelEye, desaturate*0.55).Alpha(0.78)
	}
	pixelBubbleBg := s.Hex("#ffffff").MixOklab(s.Hex("#eef2f8"), 0.35)
	pixelBubbleDot := ink.MixOklab(body, 0.35)
	if darkMix > 0.5 {
		pixelBubbleBg = s.Hex("#2b3140").MixOklab(s.Hex("#e5eaf5"), 0.72)
	}
	pixelKeyBg := bodyShade.MixOklab(deep, 0.25)
	pixelKeyLit := white.MixOklab(bodyTop, 0.20)

	return ResolvedColors{
		BodyMid:         body,
		BodyTop:         bodyTop,
		BodyShade:       bodyShade,
		Highlight:       white.Alpha(theme.Lerp(0.14, 0.10, darkMix)),
		Eye:             eye,
		DotBase:         dotBase,
		DotAccent:       dotAccent,
		GroundShadow:    deep.Alpha(theme.Lerp(0.13, 0.34, darkMix)),
		CubeTop:         cubeTop,
		CubeFront:       cubeFront,
		CubeSide:        cubeSide,
		PixelScreen:     pixelScreen,
		PixelEye:        pixelEye,
		PixelErrorScr:   pixelScreen.MixOklab(s.Hex("#7f1d2d"), 0.52),
		PixelErrorEye:   s.Hex("#f43f5e"),
		PixelBlush:      s.Hex("#fb7185").Alpha(0.88),
		PixelAntennaTip: bodyTop.MixOklab(white, 0.34),
		PixelBubbleBg:   pixelBubbleBg,
		PixelBubbleDot:  pixelBubbleDot,
		PixelKeyBg:      pixelKeyBg,
		PixelKeyLit:     pixelKeyLit,
	}
}

func colorLuminance(c s.Color) float32 {
	return (0.2126*float32(c.R) + 0.7152*float32(c.G) + 0.0722*float32(c.B)) / 255
}

func desaturateColor(c s.Color, amount float32) s.Color {
	amount = clamp01(amount)
	if amount <= 0 {
		return c
	}
	lum := 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
	blend := func(ch uint8) uint8 {
		v := float64(ch)*(1-float64(amount)) + lum*float64(amount)
		return uint8(math.Max(0, math.Min(255, math.Round(v))))
	}
	return s.RGBA(blend(c.R), blend(c.G), blend(c.B), float32(c.A)/255)
}
