// Package codetheme 提供 Plume 代码高亮主题目录、Oklab 明暗插值配色与行内代码 WCAG AA 对比度计算。
// themes.go 定义 9 款浅色与 10 款深色代码高亮主题、旧版 codeTheme 兼容映射及 MyGo editor.Theme 构造。
package codetheme

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const (
	// DefaultLightID 是默认浅色代码主题标识。
	DefaultLightID = "plume-light"
	// DefaultDarkID 是默认深色代码主题标识。
	DefaultDarkID = "plume-dark"
)

type syntaxColorSpec struct {
	kw, str, num, cmt, fn, typ, v, op, punc, tag, prop string
}

// Spec 描述一套代码高亮主题的底色、前景、增删高亮色与各语法词元色值。
type Spec struct {
	ID           string
	Label        string
	UseDefault   bool
	Dark         bool
	Inherit      bool
	Background   string
	Foreground   string
	AddedColor   ui.Color // 不透明基色，供 editor.Theme.Added（MyGo 内部再混出淡行底色与词级高亮）
	RemovedColor ui.Color // 不透明基色，供 editor.Theme.Deleted
	AddedBg      ui.Color // 半透明行底色，供外观页代码预览示例行
	RemovedBg    ui.Color
	tokens       syntaxColorSpec
}

// LightThemes 列出全部内置浅色代码高亮主题。
var LightThemes = []Spec{
	{
		ID: "plume-light", Label: "Plume", UseDefault: true, Inherit: true,
		Background: "#f7f7f8", Foreground: "#1a1c1f",
		AddedColor: ui.RGB(16, 185, 129), RemovedColor: ui.RGB(239, 68, 68),
		AddedBg: ui.RGBA(16, 185, 129, 0.13), RemovedBg: ui.RGBA(239, 68, 68, 0.12),
		// 对齐 Arc 参考图的高阶克制三色语法体系（沉静海蓝关键字 + 松青绿字符串 + 暖琥珀数字 + 干净中性标识符）。
		tokens: syntaxColorSpec{"#1f7dcf", "#0c8a6d", "#c96f00", "#8a8e96", "#1d63b8", "#9e5a16", "#1a1c1f", "#6c717a", "#7d828c", "#1f7dcf", "#2f333a"},
	},
	{
		ID: "solarized-light", Label: "Solarized Light",
		Background: "#fdf6e3", Foreground: "#657b83",
		AddedColor: ui.RGB(133, 153, 0), RemovedColor: ui.RGB(220, 50, 47),
		AddedBg: ui.RGBA(133, 153, 0, 0.16), RemovedBg: ui.RGBA(220, 50, 47, 0.14),
		tokens: syntaxColorSpec{"#859900", "#2aa198", "#d33682", "#8a938e", "#268bd2", "#b58900", "#657b83", "#859900", "#657b83", "#268bd2", "#b58900"},
	},
	{
		ID: "claude-light", Label: "Claude Light",
		Background: "#faf8f5", Foreground: "#2c2a29",
		AddedColor: ui.RGB(46, 125, 50), RemovedColor: ui.RGB(211, 47, 47),
		AddedBg: ui.RGBA(46, 125, 50, 0.14), RemovedBg: ui.RGBA(211, 47, 47, 0.12),
		tokens: syntaxColorSpec{"#9b3f18", "#2d7d46", "#b85d19", "#8c877d", "#1c6db2", "#7b4f9d", "#2c2a29", "#8c877d", "#767168", "#c2410c", "#9b3f18"},
	},
	{
		ID: "github-light", Label: "GitHub Light",
		Background: "#ffffff", Foreground: "#24292f",
		AddedColor: ui.RGB(46, 160, 67), RemovedColor: ui.RGB(255, 129, 130),
		AddedBg: ui.RGBA(46, 160, 67, 0.15), RemovedBg: ui.RGBA(255, 129, 130, 0.20),
		tokens: syntaxColorSpec{"#cf222e", "#0a3069", "#0550ae", "#6e7781", "#8250df", "#953800", "#24292f", "#cf222e", "#57606a", "#116329", "#0550ae"},
	},
	{
		ID: "pierre-light", Label: "Pierre Light",
		Background: "#f4f1ea", Foreground: "#383630",
		AddedColor: ui.RGB(76, 175, 80), RemovedColor: ui.RGB(244, 67, 54),
		AddedBg: ui.RGBA(76, 175, 80, 0.15), RemovedBg: ui.RGBA(244, 67, 54, 0.14),
		tokens: syntaxColorSpec{"#a3451e", "#457b54", "#b8621b", "#8c867a", "#2962ff", "#6a4c93", "#383630", "#78716c", "#78716c", "#a3451e", "#b8621b"},
	},
	{
		ID: "one-light", Label: "One Light",
		Background: "#fafafa", Foreground: "#383a42",
		AddedColor: ui.RGB(80, 161, 79), RemovedColor: ui.RGB(228, 86, 73),
		AddedBg: ui.RGBA(80, 161, 79, 0.16), RemovedBg: ui.RGBA(228, 86, 73, 0.15),
		tokens: syntaxColorSpec{"#a626a4", "#50a14f", "#986801", "#8b8c93", "#4078f2", "#c18401", "#383a42", "#0184bc", "#383a42", "#e45649", "#986801"},
	},
	{
		ID: "catppuccin-latte", Label: "Catppuccin Latte",
		Background: "#eff1f5", Foreground: "#4c4f69",
		AddedColor: ui.RGB(64, 160, 43), RemovedColor: ui.RGB(210, 15, 57),
		AddedBg: ui.RGBA(64, 160, 43, 0.16), RemovedBg: ui.RGBA(210, 15, 57, 0.15),
		tokens: syntaxColorSpec{"#8839ef", "#40a02b", "#fe640b", "#7c7f93", "#1e66f5", "#179299", "#4c4f69", "#04a5e5", "#6c6f85", "#d20f39", "#fe640b"},
	},
	{
		ID: "vitesse-light", Label: "Vitesse Light",
		Background: "#ffffff", Foreground: "#393a34",
		AddedColor: ui.RGB(21, 128, 61), RemovedColor: ui.RGB(185, 28, 28),
		AddedBg: ui.RGBA(21, 128, 61, 0.14), RemovedBg: ui.RGBA(185, 28, 28, 0.12),
		tokens: syntaxColorSpec{"#2e8b57", "#b56959", "#2f6f9f", "#8a998a", "#598bb5", "#2e808f", "#393a34", "#758575", "#889888", "#1e7a68", "#b56959"},
	},
	{
		ID: "min-light", Label: "Min Light",
		Background: "#ffffff", Foreground: "#212121",
		AddedColor: ui.RGB(34, 197, 94), RemovedColor: ui.RGB(239, 68, 68),
		AddedBg: ui.RGBA(34, 197, 94, 0.15), RemovedBg: ui.RGBA(239, 68, 68, 0.14),
		tokens: syntaxColorSpec{"#3730a3", "#15803d", "#61728a", "#9097a3", "#1d4ed8", "#4b5563", "#111827", "#6b7280", "#9ca3af", "#111827", "#4b5563"},
	},
}

// DarkThemes 列出全部内置深色代码高亮主题。
var DarkThemes = []Spec{
	{
		ID: "plume-dark", Label: "Plume", UseDefault: true, Dark: true, Inherit: true,
		Background: "#1d1d1f", Foreground: "#e6e7ea",
		AddedColor: ui.RGB(8, 196, 128), RemovedColor: ui.RGB(242, 85, 90),
		AddedBg: ui.RGBA(8, 196, 128, 0.13), RemovedBg: ui.RGBA(242, 85, 90, 0.14),
		// 对齐 Arc 参考图的高阶克制三色语法体系（柔和天蓝关键字 + 翡翠绿字符串 + 暖琥珀数字/参数 + 纯净冷白标识符）。
		tokens: syntaxColorSpec{"#6ab4ff", "#34c287", "#eb8b34", "#787c85", "#8bc5ff", "#e09f5a", "#e6e7ea", "#9ba0a8", "#7e838c", "#6ab4ff", "#d0d4dc"},
	},
	{
		ID: "github-dark", Label: "GitHub Dark", Dark: true,
		Background: "#0d1117", Foreground: "#c9d1d9",
		AddedColor: ui.RGB(46, 160, 67), RemovedColor: ui.RGB(248, 81, 73),
		AddedBg: ui.RGBA(46, 160, 67, 0.22), RemovedBg: ui.RGBA(248, 81, 73, 0.22),
		tokens: syntaxColorSpec{"#ff7b72", "#a5d6ff", "#79c0ff", "#8b949e", "#d2a8ff", "#ffa657", "#c9d1d9", "#ff7b72", "#8b949e", "#7ee787", "#79c0ff"},
	},
	{
		ID: "claude-dark", Label: "Claude Dark", Dark: true,
		Background: "#1e1e1e", Foreground: "#e3e1de",
		AddedColor: ui.RGB(74, 222, 128), RemovedColor: ui.RGB(248, 113, 113),
		AddedBg: ui.RGBA(74, 222, 128, 0.18), RemovedBg: ui.RGBA(248, 113, 113, 0.20),
		tokens: syntaxColorSpec{"#f97583", "#9ecbff", "#ffab70", "#797672", "#b392f0", "#79b8ff", "#e3e1de", "#f97583", "#9e9a94", "#85e89d", "#ffab70"},
	},
	{
		ID: "github-dark-dimmed", Label: "GitHub Dark Dimmed", Dark: true,
		Background: "#22272e", Foreground: "#adbac7",
		AddedColor: ui.RGB(52, 125, 57), RemovedColor: ui.RGB(182, 35, 36),
		AddedBg: ui.RGBA(52, 125, 57, 0.28), RemovedBg: ui.RGBA(182, 35, 36, 0.28),
		tokens: syntaxColorSpec{"#f47067", "#96d0ff", "#6cb6ff", "#768390", "#dcbdfb", "#f69d50", "#adbac7", "#f47067", "#768390", "#8ddb8c", "#6cb6ff"},
	},
	{
		ID: "pierre-dark", Label: "Pierre Dark", Dark: true,
		Background: "#0b0b0c", Foreground: "#e8e8ea",
		AddedColor: ui.RGB(8, 196, 128), RemovedColor: ui.RGB(242, 85, 90),
		AddedBg: ui.RGBA(8, 196, 128, 0.12), RemovedBg: ui.RGBA(242, 85, 90, 0.14),
		tokens: syntaxColorSpec{"#ff678d", "#5dcd70", "#68cdf2", "#737373", "#9e6afb", "#07c0ef", "#ffa35a", "#9e6afb", "#686c70", "#d568ea", "#60d099"},
	},
	{
		ID: "one-dark-pro", Label: "One Dark Pro", Dark: true,
		Background: "#282c34", Foreground: "#abb2bf",
		AddedColor: ui.RGB(152, 195, 121), RemovedColor: ui.RGB(224, 108, 117),
		AddedBg: ui.RGBA(152, 195, 121, 0.20), RemovedBg: ui.RGBA(224, 108, 117, 0.22),
		tokens: syntaxColorSpec{"#c678dd", "#98c379", "#d19a66", "#7f848e", "#61afef", "#e5c07b", "#abb2bf", "#56b6c2", "#abb2bf", "#e06c75", "#d19a66"},
	},
	{
		ID: "dracula", Label: "Dracula", Dark: true,
		Background: "#282a36", Foreground: "#f8f8f2",
		AddedColor: ui.RGB(80, 250, 123), RemovedColor: ui.RGB(255, 85, 85),
		AddedBg: ui.RGBA(80, 250, 123, 0.20), RemovedBg: ui.RGBA(255, 85, 85, 0.24),
		tokens: syntaxColorSpec{"#ff79c6", "#f1fa8c", "#bd93f9", "#6272a4", "#50fa7b", "#8be9fd", "#f8f8f2", "#ff79c6", "#f8f8f2", "#ff79c6", "#50fa7b"},
	},
	{
		ID: "dracula-soft", Label: "Dracula Soft", Dark: true,
		Background: "#282a36", Foreground: "#e2e2dc",
		AddedColor: ui.RGB(80, 250, 123), RemovedColor: ui.RGB(255, 85, 85),
		AddedBg: ui.RGBA(80, 250, 123, 0.16), RemovedBg: ui.RGBA(255, 85, 85, 0.18),
		tokens: syntaxColorSpec{"#e880b9", "#e6ed93", "#b89fe6", "#69779b", "#6fe891", "#96e1f0", "#e2e2dc", "#e880b9", "#cfd0ca", "#e880b9", "#6fe891"},
	},
	{
		ID: "catppuccin-mocha", Label: "Catppuccin Mocha", Dark: true,
		Background: "#1e1e2e", Foreground: "#cdd6f4",
		AddedColor: ui.RGB(166, 227, 161), RemovedColor: ui.RGB(243, 139, 168),
		AddedBg: ui.RGBA(166, 227, 161, 0.20), RemovedBg: ui.RGBA(243, 139, 168, 0.22),
		tokens: syntaxColorSpec{"#cba6f7", "#a6e3a1", "#fab387", "#6c7086", "#89b4fa", "#f9e2af", "#cdd6f4", "#89dceb", "#9399b2", "#f38ba8", "#fab387"},
	},
	{
		ID: "nord", Label: "Nord", Dark: true,
		Background: "#2e3440", Foreground: "#d8dee9",
		AddedColor: ui.RGB(163, 190, 140), RemovedColor: ui.RGB(191, 97, 106),
		AddedBg: ui.RGBA(163, 190, 140, 0.22), RemovedBg: ui.RGBA(191, 97, 106, 0.24),
		tokens: syntaxColorSpec{"#81a1c1", "#a3be8c", "#b48ead", "#6f7c96", "#88c0d0", "#8fbcbb", "#d8dee9", "#81a1c1", "#eceff4", "#bf616a", "#d08770"},
	},
}

// Label 返回代码主题的本地化展示名。
func Label(m locales.Messages, spec Spec) string {
	if spec.UseDefault {
		return m.SettingsCodeThemeDefault()
	}
	return spec.Label
}

// FindLight 按 ID 查找浅色代码主题，未命中时回退至默认浅色主题。
func FindLight(id string) Spec {
	for _, spec := range LightThemes {
		if spec.ID == id {
			return spec
		}
	}
	return LightThemes[0]
}

// FindDark 按 ID 查找深色代码主题，未命中时回退至默认深色主题。
func FindDark(id string) Spec {
	for _, spec := range DarkThemes {
		if spec.ID == id {
			return spec
		}
	}
	return DarkThemes[0]
}

// MapLegacy 将旧版单一 codeTheme 偏好值映射到对应的浅色或深色主题 ID。
func MapLegacy(legacy string, dark bool) string {
	switch legacy {
	case "github":
		if dark {
			return "github-dark"
		}
		return "github-light"
	case "one":
		if dark {
			return "one-dark-pro"
		}
		return "one-light"
	case "catppuccin":
		if dark {
			return "catppuccin-mocha"
		}
		return "catppuccin-latte"
	default:
		if dark {
			return DefaultDarkID
		}
		return DefaultLightID
	}
}

// MixColor 在浅/深两种颜色间按明暗混合度执行 Oklab 插值，边界值直接收敛无抖动。
func MixColor(light, dark ui.Color, mix float32) ui.Color {
	switch {
	case mix <= theme.SnapEpsilon:
		return light
	case mix >= 1-theme.SnapEpsilon:
		return dark
	default:
		return light.MixOklab(dark, mix)
	}
}

// ResolveBlockSurface 按浅/深代码主题与当前明暗混合度返回代码块最终底色、前景色与增删基色。
func ResolveBlockSurface(p theme.Palette, fallbackBg ui.Color, lightSpec, darkSpec Spec) (bg, fg, added, removed ui.Color) {
	lBg, dBg := fallbackBg, fallbackBg
	lFg, dFg := p.Ink, p.Ink
	lAdd, dAdd := p.Ok, p.Ok
	lRem, dRem := p.Danger, p.Danger
	if !lightSpec.Inherit {
		lBg = ui.Hex(lightSpec.Background)
		lFg = ui.Hex(lightSpec.Foreground)
		lAdd = lightSpec.AddedColor
		lRem = lightSpec.RemovedColor
	}
	if !darkSpec.Inherit {
		dBg = ui.Hex(darkSpec.Background)
		dFg = ui.Hex(darkSpec.Foreground)
		dAdd = darkSpec.AddedColor
		dRem = darkSpec.RemovedColor
	}
	return MixColor(lBg, dBg, p.DarkMix),
		MixColor(lFg, dFg, p.DarkMix),
		MixColor(lAdd, dAdd, p.DarkMix),
		MixColor(lRem, dRem, p.DarkMix)
}

// SyntaxColors 按用户所选浅/深代码主题返回语法着色方案；明暗过渡期间逐 token 做 Oklab 平滑插值。
func SyntaxColors(p theme.Palette, fallbackBg ui.Color, lightID, darkID string) *editor.Theme {
	lightSpec := FindLight(lightID)
	darkSpec := FindDark(darkID)
	bg, fg, added, removed := ResolveBlockSurface(p, fallbackBg, lightSpec, darkSpec)
	ct := &editor.Theme{
		Background: bg,
		Text:       fg,
		Added:      added,
		Deleted:    removed,
	}
	set := func(kind editor.TokenKind, color ui.Color) { ct.Tokens[kind].Color = color }
	resolve := func(lightHex, darkHex string) ui.Color {
		lc := fg
		if lightHex != "" {
			lc = ui.Hex(lightHex)
		}
		dc := fg
		if darkHex != "" {
			dc = ui.Hex(darkHex)
		}
		return MixColor(lc, dc, p.DarkMix)
	}
	ls := lightSpec.tokens
	ds := darkSpec.tokens
	set(editor.TokenKeyword, resolve(ls.kw, ds.kw))
	strCol := resolve(ls.str, ds.str)
	set(editor.TokenString, strCol)
	set(editor.TokenRegexp, strCol)
	numCol := resolve(ls.num, ds.num)
	set(editor.TokenNumber, numCol)
	set(editor.TokenConstant, numCol)
	set(editor.TokenComment, resolve(ls.cmt, ds.cmt))
	set(editor.TokenFunction, resolve(ls.fn, ds.fn))
	set(editor.TokenType, resolve(ls.typ, ds.typ))
	set(editor.TokenVariable, resolve(ls.v, ds.v))
	set(editor.TokenOperator, resolve(ls.op, ds.op))
	set(editor.TokenPunctuation, resolve(ls.punc, ds.punc))
	set(editor.TokenTag, resolve(ls.tag, ds.tag))
	set(editor.TokenProperty, resolve(ls.prop, ds.prop))
	set(editor.TokenEscape, resolve(ls.prop, ds.prop))
	set(editor.TokenMeta, resolve(ls.cmt, ds.cmt))
	set(editor.TokenAttribute, resolve(ls.prop, ds.prop))
	set(editor.TokenHeading, resolve(ls.fn, ds.fn))
	set(editor.TokenLink, resolve(ls.fn, ds.fn))
	set(editor.TokenCode, strCol)
	set(editor.TokenInserted, strCol)
	set(editor.TokenDeleted, numCol)
	set(editor.TokenInvalid, resolve(ls.tag, ds.tag))
	return ct
}

// SingleModeTheme 构造指定单一明暗模式的代码主题（供外观页浅/深双预览卡使用）。
func SingleModeTheme(spec Spec) *editor.Theme {
	bg := ui.Hex(spec.Background)
	fg := ui.Hex(spec.Foreground)
	ct := &editor.Theme{
		Background: bg,
		Text:       fg,
		Added:      spec.AddedColor,
		Deleted:    spec.RemovedColor,
	}
	t := spec.tokens
	set := func(kind editor.TokenKind, hex string) {
		if hex != "" {
			ct.Tokens[kind].Color = ui.Hex(hex)
		} else {
			ct.Tokens[kind].Color = fg
		}
	}
	set(editor.TokenKeyword, t.kw)
	set(editor.TokenString, t.str)
	set(editor.TokenRegexp, t.str)
	set(editor.TokenNumber, t.num)
	set(editor.TokenConstant, t.num)
	set(editor.TokenComment, t.cmt)
	set(editor.TokenFunction, t.fn)
	set(editor.TokenType, t.typ)
	set(editor.TokenVariable, t.v)
	set(editor.TokenOperator, t.op)
	set(editor.TokenPunctuation, t.punc)
	set(editor.TokenTag, t.tag)
	set(editor.TokenProperty, t.prop)
	set(editor.TokenEscape, t.prop)
	set(editor.TokenMeta, t.cmt)
	set(editor.TokenAttribute, t.prop)
	set(editor.TokenHeading, t.fn)
	set(editor.TokenLink, t.fn)
	set(editor.TokenCode, t.str)
	set(editor.TokenInserted, t.str)
	set(editor.TokenDeleted, t.num)
	set(editor.TokenInvalid, t.tag)
	return ct
}
