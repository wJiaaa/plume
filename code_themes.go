// code_themes.go 定义 9 款浅色与 10 款深色代码高亮主题、旧版 codeTheme 兼容映射及 MyGo editor.Theme Oklab 插值构造。
package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/locales"
)

const (
	defaultLightCodeThemeID = "plume-light"
	defaultDarkCodeThemeID  = "plume-dark"
)

type syntaxColorSpec struct {
	kw, str, num, cmt, fn, typ, v, op, punc, tag, prop string
}

type codeThemeSpec struct {
	id           string
	label        string
	useDefault   bool
	dark         bool
	inherit      bool
	background   string
	foreground   string
	addedColor   ui.Color // 不透明基色，供 editor.Theme.Added（MyGo 内部再混出淡行底色与词级高亮）
	removedColor ui.Color // 不透明基色，供 editor.Theme.Deleted
	addedBg      ui.Color // 半透明行底色，供外观页代码预览示例行
	removedBg    ui.Color
	tokens       syntaxColorSpec
}

var lightCodeThemes = []codeThemeSpec{
	{
		id: "plume-light", label: "Plume", useDefault: true, inherit: true,
		background: "#ffffff", foreground: "#1a1c1f",
		addedColor: ui.RGB(16, 185, 129), removedColor: ui.RGB(239, 68, 68),
		addedBg: ui.RGBA(16, 185, 129, 0.13), removedBg: ui.RGBA(239, 68, 68, 0.12),
		tokens: syntaxColorSpec{"#d6285a", "#16803c", "#0369a1", "#6b7280", "#6d28d9", "#0e7490", "#1a1c1f", "#6d28d9", "#6b7280", "#a21caf", "#b45309"},
	},
	{
		id: "solarized-light", label: "Solarized Light",
		background: "#fdf6e3", foreground: "#657b83",
		addedColor: ui.RGB(133, 153, 0), removedColor: ui.RGB(220, 50, 47),
		addedBg: ui.RGBA(133, 153, 0, 0.16), removedBg: ui.RGBA(220, 50, 47, 0.14),
		tokens: syntaxColorSpec{"#859900", "#2aa198", "#d33682", "#8a938e", "#268bd2", "#b58900", "#657b83", "#859900", "#657b83", "#268bd2", "#b58900"},
	},
	{
		id: "claude-light", label: "Claude Light",
		background: "#faf8f5", foreground: "#2c2a29",
		addedColor: ui.RGB(46, 125, 50), removedColor: ui.RGB(211, 47, 47),
		addedBg: ui.RGBA(46, 125, 50, 0.14), removedBg: ui.RGBA(211, 47, 47, 0.12),
		tokens: syntaxColorSpec{"#9b3f18", "#2d7d46", "#b85d19", "#8c877d", "#1c6db2", "#7b4f9d", "#2c2a29", "#8c877d", "#767168", "#c2410c", "#9b3f18"},
	},
	{
		id: "github-light", label: "GitHub Light",
		background: "#ffffff", foreground: "#24292f",
		addedColor: ui.RGB(46, 160, 67), removedColor: ui.RGB(255, 129, 130),
		addedBg: ui.RGBA(46, 160, 67, 0.15), removedBg: ui.RGBA(255, 129, 130, 0.20),
		tokens: syntaxColorSpec{"#cf222e", "#0a3069", "#0550ae", "#6e7781", "#8250df", "#953800", "#24292f", "#cf222e", "#57606a", "#116329", "#0550ae"},
	},
	{
		id: "pierre-light", label: "Pierre Light",
		background: "#f4f1ea", foreground: "#383630",
		addedColor: ui.RGB(76, 175, 80), removedColor: ui.RGB(244, 67, 54),
		addedBg: ui.RGBA(76, 175, 80, 0.15), removedBg: ui.RGBA(244, 67, 54, 0.14),
		tokens: syntaxColorSpec{"#a3451e", "#457b54", "#b8621b", "#8c867a", "#2962ff", "#6a4c93", "#383630", "#78716c", "#78716c", "#a3451e", "#b8621b"},
	},
	{
		id: "one-light", label: "One Light",
		background: "#fafafa", foreground: "#383a42",
		addedColor: ui.RGB(80, 161, 79), removedColor: ui.RGB(228, 86, 73),
		addedBg: ui.RGBA(80, 161, 79, 0.16), removedBg: ui.RGBA(228, 86, 73, 0.15),
		tokens: syntaxColorSpec{"#a626a4", "#50a14f", "#986801", "#8b8c93", "#4078f2", "#c18401", "#383a42", "#0184bc", "#383a42", "#e45649", "#986801"},
	},
	{
		id: "catppuccin-latte", label: "Catppuccin Latte",
		background: "#eff1f5", foreground: "#4c4f69",
		addedColor: ui.RGB(64, 160, 43), removedColor: ui.RGB(210, 15, 57),
		addedBg: ui.RGBA(64, 160, 43, 0.16), removedBg: ui.RGBA(210, 15, 57, 0.15),
		tokens: syntaxColorSpec{"#8839ef", "#40a02b", "#fe640b", "#7c7f93", "#1e66f5", "#179299", "#4c4f69", "#04a5e5", "#6c6f85", "#d20f39", "#fe640b"},
	},
	{
		id: "vitesse-light", label: "Vitesse Light",
		background: "#ffffff", foreground: "#393a34",
		addedColor: ui.RGB(21, 128, 61), removedColor: ui.RGB(185, 28, 28),
		addedBg: ui.RGBA(21, 128, 61, 0.14), removedBg: ui.RGBA(185, 28, 28, 0.12),
		tokens: syntaxColorSpec{"#2e8b57", "#b56959", "#2f6f9f", "#8a998a", "#598bb5", "#2e808f", "#393a34", "#758575", "#889888", "#1e7a68", "#b56959"},
	},
	{
		id: "min-light", label: "Min Light",
		background: "#ffffff", foreground: "#212121",
		addedColor: ui.RGB(34, 197, 94), removedColor: ui.RGB(239, 68, 68),
		addedBg: ui.RGBA(34, 197, 94, 0.15), removedBg: ui.RGBA(239, 68, 68, 0.14),
		tokens: syntaxColorSpec{"#3730a3", "#15803d", "#61728a", "#9097a3", "#1d4ed8", "#4b5563", "#111827", "#6b7280", "#9ca3af", "#111827", "#4b5563"},
	},
}

var darkCodeThemes = []codeThemeSpec{
	{
		id: "plume-dark", label: "Plume", useDefault: true, dark: true, inherit: true,
		background: "#171717", foreground: "#ededed",
		addedColor: ui.RGB(8, 196, 128), removedColor: ui.RGB(242, 85, 90),
		addedBg: ui.RGBA(8, 196, 128, 0.13), removedBg: ui.RGBA(242, 85, 90, 0.14),
		tokens: syntaxColorSpec{"#ff678d", "#5dcd70", "#68cdf2", "#787c82", "#a77bfa", "#38c6f4", "#ffa35a", "#b388ff", "#7d8288", "#d568ea", "#ffa35a"},
	},
	{
		id: "github-dark", label: "GitHub Dark", dark: true,
		background: "#0d1117", foreground: "#c9d1d9",
		addedColor: ui.RGB(46, 160, 67), removedColor: ui.RGB(248, 81, 73),
		addedBg: ui.RGBA(46, 160, 67, 0.22), removedBg: ui.RGBA(248, 81, 73, 0.22),
		tokens: syntaxColorSpec{"#ff7b72", "#a5d6ff", "#79c0ff", "#8b949e", "#d2a8ff", "#ffa657", "#c9d1d9", "#ff7b72", "#8b949e", "#7ee787", "#79c0ff"},
	},
	{
		id: "claude-dark", label: "Claude Dark", dark: true,
		background: "#1e1e1e", foreground: "#e3e1de",
		addedColor: ui.RGB(74, 222, 128), removedColor: ui.RGB(248, 113, 113),
		addedBg: ui.RGBA(74, 222, 128, 0.18), removedBg: ui.RGBA(248, 113, 113, 0.20),
		tokens: syntaxColorSpec{"#f97583", "#9ecbff", "#ffab70", "#797672", "#b392f0", "#79b8ff", "#e3e1de", "#f97583", "#9e9a94", "#85e89d", "#ffab70"},
	},
	{
		id: "github-dark-dimmed", label: "GitHub Dark Dimmed", dark: true,
		background: "#22272e", foreground: "#adbac7",
		addedColor: ui.RGB(52, 125, 57), removedColor: ui.RGB(182, 35, 36),
		addedBg: ui.RGBA(52, 125, 57, 0.28), removedBg: ui.RGBA(182, 35, 36, 0.28),
		tokens: syntaxColorSpec{"#f47067", "#96d0ff", "#6cb6ff", "#768390", "#dcbdfb", "#f69d50", "#adbac7", "#f47067", "#768390", "#8ddb8c", "#6cb6ff"},
	},
	{
		id: "pierre-dark", label: "Pierre Dark", dark: true,
		background: "#0b0b0c", foreground: "#e8e8ea",
		addedColor: ui.RGB(8, 196, 128), removedColor: ui.RGB(242, 85, 90),
		addedBg: ui.RGBA(8, 196, 128, 0.12), removedBg: ui.RGBA(242, 85, 90, 0.14),
		tokens: syntaxColorSpec{"#ff678d", "#5dcd70", "#68cdf2", "#737373", "#9e6afb", "#07c0ef", "#ffa35a", "#9e6afb", "#686c70", "#d568ea", "#60d099"},
	},
	{
		id: "one-dark-pro", label: "One Dark Pro", dark: true,
		background: "#282c34", foreground: "#abb2bf",
		addedColor: ui.RGB(152, 195, 121), removedColor: ui.RGB(224, 108, 117),
		addedBg: ui.RGBA(152, 195, 121, 0.20), removedBg: ui.RGBA(224, 108, 117, 0.22),
		tokens: syntaxColorSpec{"#c678dd", "#98c379", "#d19a66", "#7f848e", "#61afef", "#e5c07b", "#abb2bf", "#56b6c2", "#abb2bf", "#e06c75", "#d19a66"},
	},
	{
		id: "dracula", label: "Dracula", dark: true,
		background: "#282a36", foreground: "#f8f8f2",
		addedColor: ui.RGB(80, 250, 123), removedColor: ui.RGB(255, 85, 85),
		addedBg: ui.RGBA(80, 250, 123, 0.20), removedBg: ui.RGBA(255, 85, 85, 0.24),
		tokens: syntaxColorSpec{"#ff79c6", "#f1fa8c", "#bd93f9", "#6272a4", "#50fa7b", "#8be9fd", "#f8f8f2", "#ff79c6", "#f8f8f2", "#ff79c6", "#50fa7b"},
	},
	{
		id: "dracula-soft", label: "Dracula Soft", dark: true,
		background: "#282a36", foreground: "#e2e2dc",
		addedColor: ui.RGB(80, 250, 123), removedColor: ui.RGB(255, 85, 85),
		addedBg: ui.RGBA(80, 250, 123, 0.16), removedBg: ui.RGBA(255, 85, 85, 0.18),
		tokens: syntaxColorSpec{"#e880b9", "#e6ed93", "#b89fe6", "#69779b", "#6fe891", "#96e1f0", "#e2e2dc", "#e880b9", "#cfd0ca", "#e880b9", "#6fe891"},
	},
	{
		id: "catppuccin-mocha", label: "Catppuccin Mocha", dark: true,
		background: "#1e1e2e", foreground: "#cdd6f4",
		addedColor: ui.RGB(166, 227, 161), removedColor: ui.RGB(243, 139, 168),
		addedBg: ui.RGBA(166, 227, 161, 0.20), removedBg: ui.RGBA(243, 139, 168, 0.22),
		tokens: syntaxColorSpec{"#cba6f7", "#a6e3a1", "#fab387", "#6c7086", "#89b4fa", "#f9e2af", "#cdd6f4", "#89dceb", "#9399b2", "#f38ba8", "#fab387"},
	},
	{
		id: "nord", label: "Nord", dark: true,
		background: "#2e3440", foreground: "#d8dee9",
		addedColor: ui.RGB(163, 190, 140), removedColor: ui.RGB(191, 97, 106),
		addedBg: ui.RGBA(163, 190, 140, 0.22), removedBg: ui.RGBA(191, 97, 106, 0.24),
		tokens: syntaxColorSpec{"#81a1c1", "#a3be8c", "#b48ead", "#6f7c96", "#88c0d0", "#8fbcbb", "#d8dee9", "#81a1c1", "#eceff4", "#bf616a", "#d08770"},
	},
}

func codeThemeLabel(m locales.Messages, spec codeThemeSpec) string {
	if spec.useDefault {
		return m.SettingsCodeThemeDefault()
	}
	return spec.label
}

func findLightCodeTheme(id string) codeThemeSpec {
	for _, spec := range lightCodeThemes {
		if spec.id == id {
			return spec
		}
	}
	return lightCodeThemes[0]
}

func findDarkCodeTheme(id string) codeThemeSpec {
	for _, spec := range darkCodeThemes {
		if spec.id == id {
			return spec
		}
	}
	return darkCodeThemes[0]
}

func mapLegacyCodeTheme(legacy string, dark bool) string {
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
			return defaultDarkCodeThemeID
		}
		return defaultLightCodeThemeID
	}
}

func mixCodeColor(light, dark ui.Color, mix float32) ui.Color {
	switch {
	case mix <= themeTransitionSnapEpsilon:
		return light
	case mix >= 1-themeTransitionSnapEpsilon:
		return dark
	default:
		return light.MixOklab(dark, mix)
	}
}

// resolveCodeBlockSurface 按浅/深代码主题与当前明暗混合度返回代码块最终底色、前景色与增删基色。
func resolveCodeBlockSurface(p palette, fallbackBg ui.Color, lightSpec, darkSpec codeThemeSpec) (bg, fg, added, removed ui.Color) {
	lBg, dBg := fallbackBg, fallbackBg
	lFg, dFg := p.ink, p.ink
	lAdd, dAdd := p.ok, p.ok
	lRem, dRem := p.danger, p.danger
	if !lightSpec.inherit {
		lBg = ui.Hex(lightSpec.background)
		lFg = ui.Hex(lightSpec.foreground)
		lAdd = lightSpec.addedColor
		lRem = lightSpec.removedColor
	}
	if !darkSpec.inherit {
		dBg = ui.Hex(darkSpec.background)
		dFg = ui.Hex(darkSpec.foreground)
		dAdd = darkSpec.addedColor
		dRem = darkSpec.removedColor
	}
	return mixCodeColor(lBg, dBg, p.darkMix),
		mixCodeColor(lFg, dFg, p.darkMix),
		mixCodeColor(lAdd, dAdd, p.darkMix),
		mixCodeColor(lRem, dRem, p.darkMix)
}

// plumeSyntaxColors 按用户所选浅/深代码主题返回语法着色方案；明暗过渡期间逐 token 做 Oklab 平滑插值。
func plumeSyntaxColors(p palette, fallbackBg ui.Color, lightID, darkID string) *editor.Theme {
	lightSpec := findLightCodeTheme(lightID)
	darkSpec := findDarkCodeTheme(darkID)
	bg, fg, added, removed := resolveCodeBlockSurface(p, fallbackBg, lightSpec, darkSpec)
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
		return mixCodeColor(lc, dc, p.darkMix)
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

// singleModeCodeTheme 构造指定单一明暗模式的代码主题（供外观页浅/深双预览卡使用）。
func singleModeCodeTheme(spec codeThemeSpec) *editor.Theme {
	bg := ui.Hex(spec.background)
	fg := ui.Hex(spec.foreground)
	ct := &editor.Theme{
		Background: bg,
		Text:       fg,
		Added:      spec.addedColor,
		Deleted:    spec.removedColor,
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
