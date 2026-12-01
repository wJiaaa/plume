package chat

import (
	"fmt"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/design"
)

// 回复正文字号：对齐 Plume --text-body（界面字号 14px）。
const replyFontSize float32 = 14

// plumeMarkdownTheme 对齐 Plume markdown.css 的回复正文排版：行高 1.6、墨色 88% 混底色、块间 0.65em、
// 四级标题 1.333 / 1.2 / 1.067 / 1 倍满色 600、列表缩进 20px 项间 5px、引用 2px 竖线、行内代码浅胶囊。
//
// mygo 的 Theme 只有一个 CodeSize 同时管行内代码和代码块：Plume 行内是 12px（13 × 0.92）、代码块 13px，这里折中取 0.9em（12.6px）。
// 标题上下留白在 mygo 里替换块间距，所以写成「块间距 + 标题自己的 margin」折算回正文 em。
func plumeMarkdownTheme(p design.Palette) *markdown.Theme {
	strong, strongWeight := p.Shell.Mix(p.Ink, 0.95), 600
	// macOS 的苹方 / SF Pro 有真 500，配满色不发肥；其他平台用 600。
	if runtime.GOOS == "darwin" {
		strong, strongWeight = p.Ink, 500
	}

	inlineCodeBg := p.Ink.Alpha(0.075)
	sunk := p.Shell.Mix(ui.RGB(0, 0, 0), 0.04)
	if p.Dark {
		inlineCodeBg = p.Ink.Alpha(0.10)
		sunk = p.Shell.Mix(ui.RGB(0, 0, 0), 0.18)
	}

	const gap = 0.65
	th := &markdown.Theme{
		FontSize:            replyFontSize,
		LineHeight:          1.6,
		CodeLineHeight:      1.6,
		Text:                p.Shell.Mix(p.Ink, 0.88),
		Muted:               p.InkMuted,
		Link:                p.Accent,
		Strong:              strong,
		StrongWeight:        strongWeight,
		Code:                p.Ink,
		CodeBackground:      inlineCodeBg,
		CodeSize:            0.9,
		BlockSpacing:        gap,
		ItemSpacing:         0.3333,
		ListIndent:          1.3333,
		QuoteBar:            p.LineSoft,
		QuoteText:           p.InkMuted,
		QuoteBarWidth:       2,
		Rule:                p.Ink.Alpha(0.20),
		CodeBlockBackground: sunk,
		CodeBlockBorder:     p.Ink.Alpha(0.10),
		CodeBlockRadius:     p.RBtn,
		CodeBlockPadding:    12 / replyFontSize,
		CodeColors:          plumeSyntaxColors(p, sunk),
		TableBorder:         p.Line,
		TableHeader:         p.Card,
		TableCellPadding:    [2]float32{0.75, 0.4375},
		Checkbox:            p.Ok,
	}

	sizes := [6]float32{1.33333, 1.2, 1.06667, 1, 1, 1}
	margins := [6]float32{0.65, 0.6, 0.55, 0.35, 0, 0}
	bottoms := [6]float32{0.05, 0.05, 0.05, 0, 0, 0}
	for i := range th.Headings {
		th.Headings[i] = markdown.HeadingStyle{
			Size:   sizes[i],
			Weight: 600,
			Color:  p.Ink,
			Top:    gap + margins[i]*sizes[i],
			Bottom: gap + bottoms[i]*sizes[i],
		}
	}
	return th
}

// plumeSyntaxColors 对齐 Plume theme.css 的 --plume-syntax-* 两套配色。
func plumeSyntaxColors(p design.Palette, background ui.Color) *editor.Theme {
	ct := &editor.Theme{Background: background, Text: p.Ink}
	set := func(kind editor.TokenKind, color ui.Color) { ct.Tokens[kind].Color = color }
	if p.Dark {
		set(editor.TokenKeyword, ui.Hex("#ff678d"))
		set(editor.TokenString, ui.Hex("#5dcd70"))
		set(editor.TokenRegexp, ui.Hex("#5dcd70"))
		set(editor.TokenNumber, ui.Hex("#68cdf2"))
		set(editor.TokenConstant, ui.Hex("#68cdf2"))
		set(editor.TokenComment, ui.Hex("#787c82"))
		set(editor.TokenFunction, ui.Hex("#a77bfa"))
		set(editor.TokenType, ui.Hex("#38c6f4"))
		set(editor.TokenVariable, ui.Hex("#ffa35a"))
		set(editor.TokenOperator, ui.Hex("#b388ff"))
		set(editor.TokenPunctuation, ui.Hex("#7d8288"))
		set(editor.TokenTag, ui.Hex("#d568ea"))
		set(editor.TokenProperty, ui.Hex("#ffa35a"))
		return ct
	}
	set(editor.TokenKeyword, ui.Hex("#d6285a"))
	set(editor.TokenString, ui.Hex("#16803c"))
	set(editor.TokenRegexp, ui.Hex("#16803c"))
	set(editor.TokenNumber, ui.Hex("#0369a1"))
	set(editor.TokenConstant, ui.Hex("#0369a1"))
	set(editor.TokenComment, ui.Hex("#6b7280"))
	set(editor.TokenFunction, ui.Hex("#6d28d9"))
	set(editor.TokenType, ui.Hex("#0e7490"))
	set(editor.TokenVariable, p.Ink)
	set(editor.TokenOperator, ui.Hex("#6d28d9"))
	set(editor.TokenPunctuation, ui.Hex("#6b7280"))
	set(editor.TokenTag, ui.Hex("#a21caf"))
	set(editor.TokenProperty, ui.Hex("#b45309"))
	return ct
}

// replyMarkdownTheme 返回当前色板的回复主题。markdown 视图按值比较主题、变了就丢掉排版缓存，
// CodeColors 又是指针，所以按色板缓存一份，色板不变就复用同一个指针。
func (s *State) replyMarkdownTheme(p design.Palette) *markdown.Theme {
	if s.mdTheme == nil || s.mdThemePalette != p {
		s.mdTheme = plumeMarkdownTheme(p)
		s.mdThemePalette = p
	}
	return s.mdTheme
}

// buildCodeBlock 对齐 Plume .markdown-code：没有标题栏、不显示语言名，默认自动换行；
// 复制按钮在右列，单行时和代码同一行居中，多行时停在右上角；框宽跟着代码、不超过正文栏。
func (s *State) buildCodeBlock(c *ui.Context, b *markdown.CodeBlockView, p design.Palette, msgID int) {
	th := s.replyMarkdownTheme(p)
	copyKey := fmt.Sprintf("%d:%d", msgID, b.Index)
	copied := c.Now().Sub(s.codeCopiedAt[copyKey]) < 1500*time.Millisecond

	box := ui.Row(c).AlignSelf(ui.Start).MaxWidthPercent(100).AlignItems(ui.Start).
		Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder).Radius(th.CodeBlockRadius).Clip().
		// mygo 的代码体顶上只留 0.25em，补到和 Plume 一样上下各 12px。
		Padding(12-0.25*replyFontSize, 0, 0, 0)
	box.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			b.Body(c)
		})

		// 22px 按钮和第一行代码（13px × 1.6）居中：上边距 12 + (20.8 − 22) / 2 ≈ 11.4，减掉上面补的那截。
		ui.Column(c).Shrink(0).Padding(11.4-(12-0.25*replyFontSize), 8, 0, 0).Children(func() {
			btn := ui.ButtonBase(c.Key("code-copy-"+copyKey)).Size(22, 22).Radius(p.RSM).Center().
				Cursor(ui.CursorPointer).Label("复制代码").Tooltip("复制代码").Disabled(b.Open).
				Transition(motion.HoverColors())
			if btn.Hovered() && !b.Open {
				btn.Background(p.Ink.Alpha(0.08))
			}
			// 复制图标和对勾用内容过渡互换，只重绘。
			icon, color := design.IconCopy, p.Ink.Alpha(0.65)
			if copied {
				icon, color = design.IconCheck, p.Ok
			}
			btn.Children(func() {
				ui.Icon(c, icon).Size(12.5, 12.5).TextColor(color).ContentTransition(ui.ContentTransition{})
			})
			if btn.Clicked() && !b.Open {
				mygo.Clipboard.WriteText(b.Code())
				if s.codeCopiedAt == nil {
					s.codeCopiedAt = map[string]time.Time{}
				}
				s.codeCopiedAt[copyKey] = c.Now()
				c.After(1500 * time.Millisecond)
			}
		})
	})
}
