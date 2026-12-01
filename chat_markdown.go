package main

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/kittors/satin-mygo/motion"
)

type codeThemePreset struct {
	id   string
	name string
}

var codeThemePresets = []codeThemePreset{
	{id: "default", name: "Plume 默认"},
	{id: "github", name: "GitHub"},
	{id: "one", name: "One"},
	{id: "tokyo", name: "Tokyo Night"},
	{id: "catppuccin", name: "Catppuccin"},
}

type mdThemeKey struct {
	palette      palette
	fontSize     float32
	codeFontSize float32
	codeTheme    string
}

// plumeMarkdownTheme 对齐 Plume markdown.css 的回复正文排版，同时支持用户调整字号与代码主题。
func plumeMarkdownTheme(p palette, bodyFontSize, codeFontSize float32, codeThemeID string) *markdown.Theme {
	if bodyFontSize <= 0 {
		bodyFontSize = 14
	}
	if codeFontSize <= 0 {
		codeFontSize = 13
	}
	strong, strongWeight := p.shell.Mix(p.ink, 0.95), 600
	// macOS 的苹方 / SF Pro 有真 500，配满色不发肥；其他平台用 600。
	if runtime.GOOS == "darwin" {
		strong, strongWeight = p.ink, 500
	}

	inlineCodeBg := p.ink.Alpha(0.075)
	sunk := p.shell.Mix(ui.RGB(0, 0, 0), 0.04)
	if p.dark {
		inlineCodeBg = p.ink.Alpha(0.10)
		sunk = p.shell.Mix(ui.RGB(0, 0, 0), 0.18)
	}

	const gap = 0.65
	th := &markdown.Theme{
		FontSize:            bodyFontSize,
		LineHeight:          1.6,
		CodeLineHeight:      1.6,
		Text:                p.shell.Mix(p.ink, 0.88),
		Muted:               p.inkMuted,
		Link:                p.accent,
		Strong:              strong,
		StrongWeight:        strongWeight,
		Code:                p.ink,
		CodeBackground:      inlineCodeBg,
		CodeSize:            codeFontSize / bodyFontSize,
		BlockSpacing:        gap,
		ItemSpacing:         0.3333,
		ListIndent:          1.3333,
		QuoteBar:            p.lineSoft,
		QuoteText:           p.inkMuted,
		QuoteBarWidth:       2,
		Rule:                p.ink.Alpha(0.20),
		CodeBlockBackground: sunk,
		CodeBlockBorder:     p.ink.Alpha(0.10),
		CodeBlockRadius:     p.rBtn,
		CodeBlockPadding:    12 / bodyFontSize,
		CodeColors:          plumeSyntaxColors(p, sunk, codeThemeID),
		TableBorder:         p.line,
		TableHeader:         p.card,
		TableCellPadding:    [2]float32{0.75, 0.4375},
		Checkbox:            p.ok,
	}

	sizes := [6]float32{1.33333, 1.2, 1.06667, 1, 1, 1}
	margins := [6]float32{0.65, 0.6, 0.55, 0.35, 0, 0}
	bottoms := [6]float32{0.05, 0.05, 0.05, 0, 0, 0}
	for i := range th.Headings {
		th.Headings[i] = markdown.HeadingStyle{
			Size:   sizes[i],
			Weight: 600,
			Color:  p.ink,
			Top:    gap + margins[i]*sizes[i],
			Bottom: gap + bottoms[i]*sizes[i],
		}
	}
	return th
}

// plumeSyntaxColors 按深浅模式与用户所选代码主题返回语法着色方案。
func plumeSyntaxColors(p palette, background ui.Color, themeID string) *editor.Theme {
	ct := &editor.Theme{Background: background, Text: p.ink}
	set := func(kind editor.TokenKind, color ui.Color) { ct.Tokens[kind].Color = color }
	apply := func(kw, str, num, cmt, fn, typ, v, op, punc, tag, prop string) {
		set(editor.TokenKeyword, ui.Hex(kw))
		set(editor.TokenString, ui.Hex(str))
		set(editor.TokenRegexp, ui.Hex(str))
		set(editor.TokenNumber, ui.Hex(num))
		set(editor.TokenConstant, ui.Hex(num))
		set(editor.TokenComment, ui.Hex(cmt))
		set(editor.TokenFunction, ui.Hex(fn))
		set(editor.TokenType, ui.Hex(typ))
		if v == "" {
			set(editor.TokenVariable, p.ink)
		} else {
			set(editor.TokenVariable, ui.Hex(v))
		}
		set(editor.TokenOperator, ui.Hex(op))
		set(editor.TokenPunctuation, ui.Hex(punc))
		set(editor.TokenTag, ui.Hex(tag))
		set(editor.TokenProperty, ui.Hex(prop))
	}

	if p.dark {
		switch themeID {
		case "github":
			apply("#ff7b72", "#a5d6ff", "#79c0ff", "#8b949e", "#d2a8ff", "#ffa657", "#ffa657", "#ff7b72", "#c9d1d9", "#7ee787", "#79c0ff")
		case "one":
			apply("#c678dd", "#98c379", "#d19a66", "#5c6370", "#61afef", "#e5c07b", "#e06c75", "#56b6c2", "#abb2bf", "#e06c75", "#d19a66")
		case "tokyo":
			apply("#bb9af7", "#9ece6a", "#ff9e64", "#565f89", "#7aa2f7", "#2ac3de", "#c0caf5", "#89ddff", "#9aa5ce", "#f7768e", "#73daca")
		case "catppuccin":
			apply("#cba6f7", "#a6e3a1", "#fab387", "#6c7086", "#89b4fa", "#f9e2af", "#f38ba8", "#89dceb", "#9399b2", "#f38ba8", "#94e2d5")
		default:
			apply("#ff678d", "#5dcd70", "#68cdf2", "#787c82", "#a77bfa", "#38c6f4", "#ffa35a", "#b388ff", "#7d8288", "#d568ea", "#ffa35a")
		}
		return ct
	}

	switch themeID {
	case "github":
		apply("#cf222e", "#0a3069", "#0550ae", "#6e7781", "#8250df", "#953800", "", "#cf222e", "#57606a", "#116329", "#0550ae")
	case "one":
		apply("#a626a4", "#50a14f", "#986801", "#a0a1a7", "#4078f2", "#c18401", "#e45649", "#0184bc", "#383a42", "#e45649", "#986801")
	case "tokyo":
		apply("#7847bd", "#587539", "#b15c00", "#848cb5", "#2e7de9", "#007197", "", "#006a83", "#6172b0", "#f52a65", "#118c74")
	case "catppuccin":
		apply("#8839ef", "#40a02b", "#fe640b", "#9ca0b0", "#1e66f5", "#df8e1d", "#d20f39", "#04a5e5", "#6c6f85", "#d20f39", "#179299")
	default:
		apply("#d6285a", "#16803c", "#0369a1", "#6b7280", "#6d28d9", "#0e7490", "", "#6d28d9", "#6b7280", "#a21caf", "#b45309")
	}
	return ct
}

// replyMarkdownTheme 返回当前色板与排版偏好对应的回复主题，并按值键缓存避免每帧失效排版缓存。
func (a *app) replyMarkdownTheme(p palette) *markdown.Theme {
	key := mdThemeKey{
		palette:      p,
		fontSize:     a.prefs.fontSizeValue(),
		codeFontSize: a.prefs.codeFontSizeValue(),
		codeTheme:    a.prefs.codeThemeID(),
	}
	if a.mdTheme == nil || a.mdThemeKey != key {
		a.mdTheme = plumeMarkdownTheme(p, key.fontSize, key.codeFontSize, key.codeTheme)
		a.mdThemeKey = key
	}
	return a.mdTheme
}

// plumeEditorTheme 返回与 Plume 色板和所选代码主题一致的 MyGo editor.Theme，供文件预览、Git Diff 与审批卡共用。
func (a *app) plumeEditorTheme(p palette, bg ui.Color) *editor.Theme {
	ct := plumeSyntaxColors(p, bg, a.prefs.codeThemeID())
	ct.LineNumber = p.inkFaint.Alpha(0.65)
	ct.ActiveLineNumber = p.ink
	ct.ActiveLine = p.ink.Alpha(0.04)
	ct.Selection = p.accent.Alpha(0.24)
	ct.InactiveSelection = p.ink.Alpha(0.10)
	ct.Cursor = p.ink
	ct.IndentGuide = p.lineSoft
	ct.ActiveIndentGuide = p.lineFloat
	ct.Added = p.ok
	ct.Deleted = p.danger
	ct.Modified = p.accent
	return ct
}

func isRunnableShellLang(lang string) bool {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "bash", "sh", "zsh", "shell", "console", "terminal":
		return true
	default:
		return false
	}
}

// buildCodeBlock 对齐 Plume .markdown-code：没有标题栏、默认自动换行；
// 右上角提供复制按钮，可执行 shell 代码块在复制左侧增加「在终端运行」▶ 按钮。
func (a *app) buildCodeBlock(c *ui.Context, b *markdown.CodeBlockView, p palette, msgID int) {
	th := a.replyMarkdownTheme(p)
	bodySize := a.prefs.fontSizeValue()
	copyKey := fmt.Sprintf("%d:%d", msgID, b.Index)
	copied := c.Now().Sub(a.codeCopiedAt[copyKey]) < 1500*time.Millisecond
	runnable := isRunnableShellLang(b.Language) && cleanShellCommand(b.Code()) != ""

	box := ui.Row(c).AlignSelf(ui.Start).MaxWidthPercent(100).AlignItems(ui.Start).
		Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder).Radius(th.CodeBlockRadius).Clip().
		// mygo 的代码体顶上只留 0.25em，补到上下各 12px。
		Padding(12-0.25*bodySize, 0, 0, 0)
	box.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			b.Body(c)
		})

		// 按钮与第一行代码居中对齐。
		topPad := max(float32(0), 11.4-(12-0.25*bodySize))
		ui.Row(c).Shrink(0).Padding(topPad, 8, 0, 4).Gap(2).AlignItems(ui.Center).Children(func() {
			if runnable {
				runBtn := ui.ButtonBase(c.Key("code-run-"+copyKey)).Size(22, 22).Radius(p.rSM).Center().
					Cursor(ui.CursorPointer).Label("在终端运行").Tooltip("在终端运行").Disabled(b.Open).
					Transition(motion.HoverColors())
				if runBtn.Hovered() && !b.Open {
					runBtn.Background(p.ink.Alpha(0.08))
				}
				runBtn.Children(func() {
					ui.Icon(c, iconPlay).Size(11, 11).TextColor(p.ink.Alpha(0.70))
				})
				if runBtn.Clicked() && !b.Open {
					a.runCommandInTerminal(c, b.Code())
				}
			}

			btn := ui.ButtonBase(c.Key("code-copy-"+copyKey)).Size(22, 22).Radius(p.rSM).Center().
				Cursor(ui.CursorPointer).Label("复制代码").Tooltip("复制代码").Disabled(b.Open).
				Transition(motion.HoverColors())
			if btn.Hovered() && !b.Open {
				btn.Background(p.ink.Alpha(0.08))
			}
			// 复制图标和对勾用内容过渡互换，只重绘。
			icon, color := iconCopy, p.ink.Alpha(0.65)
			if copied {
				icon, color = iconCheck, p.ok
			}
			btn.Children(func() {
				ui.Icon(c, icon).Size(12.5, 12.5).TextColor(color).ContentTransition(ui.ContentTransition{})
			})
			if btn.Clicked() && !b.Open {
				mygo.Clipboard.WriteText(b.Code())
				if a.codeCopiedAt == nil {
					a.codeCopiedAt = map[string]time.Time{}
				}
				a.codeCopiedAt[copyKey] = c.Now()
				c.After(1500 * time.Millisecond)
			}
		})
	})
}
