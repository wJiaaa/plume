// cards.go 提供一体化命令行执行卡（ExecCard）、工具输出卡（OutputCard）与结构化代码框（CodeBox）。
package codeview

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

// ExecCardSpec 描述一体化命令行执行卡片（上半区命令高亮 + 下半区结果高亮，完整展开无内部滚动条）的全部参数。
type ExecCardSpec struct {
	Key            string
	Command        string
	Output         string
	HasOutput      bool
	IsError        bool
	Running        bool
	StatusText     string // 运行中计时文案或无输出/停止/取消语义文案
	StatusColor    ui.Color
	NoticeText     string // 额外终态提示（如后台任务状态）
	NoticeColor    ui.Color
	MaxRunes       int
	MaxHeight      float32
	FontFamily     string
	FontSize       float32
	CodeTheme      *editor.Theme
	CmdCopiedUntil *time.Time
	OutCopiedUntil *time.Time
	Reduced        bool
	Labels         Labels
}

// OutputCardSpec 描述独立工具输出卡片（如 ls / glob / grep / 通用输出）的参数。
type OutputCardSpec struct {
	Key         string
	Raw         string
	ToolHint    string
	Title       string // 可选覆盖顶栏标题；为空时按识别类型自动生成
	IsError     bool
	MaxRunes    int
	MaxHeight   float32
	FontFamily  string
	FontSize    float32
	CodeTheme   *editor.Theme
	CopiedUntil *time.Time
	Reduced     bool
	Labels      Labels
}

// CodeBoxSpec 描述独立命令框或 JSON 参数框（供审批卡与通用工具参数区复用）的参数。
type CodeBoxSpec struct {
	Key         string
	Title       string
	Raw         string
	IsShell     bool
	IsJSON      bool
	SoftFill    bool
	MaxHeight   float32
	FontFamily  string
	FontSize    float32
	CodeTheme   *editor.Theme
	CopiedUntil *time.Time
	Reduced     bool
	Labels      Labels
}

const (
	previewCommandLines = 6
	previewCommandChars = 480
	previewOutputLines  = 10
	previewOutputChars  = 720
	previewCodeBoxLines = 10
	previewCodeBoxChars = 640
)

// ExecCard 渲染一体化圆角细框命令行执行卡片：默认紧凑预览，超长时一键原地展开全部或收起，绝无内部滚动条。
func ExecCard(c *ui.Context, p theme.Palette, spec ExecCardSpec) ui.Element {
	lb := spec.Labels.resolved()
	surface := CardSurface(p, spec.CodeTheme)
	ink := codeInkOf(spec.CodeTheme, p)
	size := spec.FontSize
	if size <= 0 {
		size = 12
	}
	card := ui.Column(c.Key(spec.Key+"-exec-card")).FillWidth().
		Background(surface).Border(1, CardBorder(p)).Radius(p.RBtn).Clip()
	cmdExpanded := ui.Local(card, "exec-cmd-expanded", func() bool { return false })
	outExpanded := ui.Local(card, "exec-out-expanded", func() bool { return false })

	card.Children(func() {
		if strings.TrimSpace(spec.Command) != "" {
			buildSectionBar(c, p, spec.Key+"-cmd", lb.Shell, "", false,
				spec.Command, lb.CopyCommand, lb.Copy, lb.Copied, spec.CmdCopiedUntil, ink)
			ui.Box(c).FillWidth().Height(1).Background(SectionDivider(p))
			cmdSpans := TokenizeShell(spec.Command, spec.FontFamily, size, spec.CodeTheme, p)
			shownCmd, cmdLines, cmdClipped := ClipSpansForPreview(cmdSpans, previewCommandLines, previewCommandChars, p.InkFaint)
			if *cmdExpanded {
				shownCmd = cmdSpans
			}
			ui.Row(c).FillWidth().Padding(8, 12, 9, 12).Gap(7).AlignItems(ui.Start).Children(func() {
				ui.Text(c, "$").Font(spec.FontFamily).FontSize(size).LineHeight(1.48).TextColor(p.InkFaint).Unselectable().Shrink(0)
				ui.RichText(c, shownCmd...).LineHeight(1.48).Selectable().Grow(1).MinWidth(0)
			})
			if cmdClipped {
				toggleLabel := fmt.Sprintf(lb.ExpandAllFmt, cmdLines)
				if *cmdExpanded {
					toggleLabel = lb.Collapse
				}
				BuildExpandToggleBar(c, p, spec.Key+"-cmd-toggle", toggleLabel, *cmdExpanded, true, spec.Reduced, func() {
					*cmdExpanded = !*cmdExpanded
				})
			}
		}

		hasBottom := spec.HasOutput || spec.Running || spec.StatusText != "" || spec.NoticeText != ""
		if !hasBottom {
			return
		}
		if strings.TrimSpace(spec.Command) != "" {
			ui.Box(c).FillWidth().Height(1).Background(SectionDivider(p))
		}
		if spec.NoticeText != "" {
			nc := spec.NoticeColor
			if nc.A == 0 {
				nc = p.InkMuted
			}
			ui.Box(c).FillWidth().Padding(7, 12, 2, 12).Children(func() {
				ui.Text(c, spec.NoticeText).FontSize(12).FontWeight(500).TextColor(nc)
			})
		}
		if spec.HasOutput {
			fmtOut := FormatOutput(spec.Output, "", spec.IsError, spec.MaxRunes, lb.TruncatedNotice, spec.FontFamily, size, spec.CodeTheme, p)
			secTitle := lb.Result
			if spec.IsError {
				secTitle = lb.Error
			} else if fmtOut.KindTag != "" {
				secTitle = lb.Result + " · " + strings.ToUpper(fmtOut.KindTag)
			}
			meta := formatCountMeta(fmtOut, lb)
			buildSectionBar(c, p, spec.Key+"-out", secTitle, meta, spec.IsError,
				spec.Output, lb.CopyOutput, lb.Copy, lb.Copied, spec.OutCopiedUntil, ink)
			renderExpandableSpans(c, p, spec.Key+"-out", fmtOut, lb, previewOutputLines, previewOutputChars, outExpanded, spec.Reduced)
		}
		if spec.StatusText != "" {
			sc := spec.StatusColor
			if sc.A == 0 {
				sc = p.InkFaint
			}
			ui.Box(c).FillWidth().Padding(7, 12, 8, 12).Children(func() {
				ui.Text(c, spec.StatusText).FontSize(12).TextColor(sc).FontFeatures("tnum")
			})
		}
	})
	return card
}

// OutputCard 渲染独立圆角细框工具输出卡片：默认紧凑预览，超长时支持一键原地展开全部或收起，无内部滚动条。
func OutputCard(c *ui.Context, p theme.Palette, spec OutputCardSpec) ui.Element {
	lb := spec.Labels.resolved()
	surface := CardSurface(p, spec.CodeTheme)
	ink := codeInkOf(spec.CodeTheme, p)
	size := spec.FontSize
	if size <= 0 {
		size = 12
	}
	fmtOut := FormatOutput(spec.Raw, spec.ToolHint, spec.IsError, spec.MaxRunes, lb.TruncatedNotice, spec.FontFamily, size, spec.CodeTheme, p)
	title := spec.Title
	if title == "" {
		title = outputTitleFor(fmtOut, lb)
	}
	meta := formatCountMeta(fmtOut, lb)

	card := ui.Column(c.Key(spec.Key+"-out-card")).FillWidth().
		Background(surface).Border(1, CardBorder(p)).Radius(p.RBtn).Clip()
	expanded := ui.Local(card, "out-expanded", func() bool { return false })

	card.Children(func() {
		buildSectionBar(c, p, spec.Key+"-hdr", title, meta, spec.IsError,
			spec.Raw, lb.CopyOutput, lb.Copy, lb.Copied, spec.CopiedUntil, ink)
		ui.Box(c).FillWidth().Height(1).Background(SectionDivider(p))
		renderExpandableSpans(c, p, spec.Key+"-body", fmtOut, lb, previewOutputLines, previewOutputChars, expanded, spec.Reduced)
	})
	return card
}

// CodeBox 渲染独立的结构化命令框或 JSON 参数框（默认紧凑预览，超长一键展开/收起，无内部滚动条）。
func CodeBox(c *ui.Context, p theme.Palette, spec CodeBoxSpec) ui.Element {
	lb := spec.Labels.resolved()
	surface := CardSurface(p, spec.CodeTheme)
	if spec.SoftFill {
		surface = p.Card
	}
	ink := codeInkOf(spec.CodeTheme, p)
	size := spec.FontSize
	if size <= 0 {
		size = 12
	}
	src := strings.TrimSpace(spec.Raw)
	if spec.IsJSON {
		if pretty, ok := PrettyJSON([]byte(src)); ok {
			src = pretty
		}
	}
	title := spec.Title
	if title == "" {
		switch {
		case spec.IsShell:
			title = lb.Shell
		case spec.IsJSON:
			title = lb.JSON
		}
	}
	var spans []ui.Span
	switch {
	case spec.IsShell:
		spans = TokenizeShell(src, spec.FontFamily, size, spec.CodeTheme, p)
	case spec.IsJSON:
		spans = TokenizeJSON(src, spec.FontFamily, size, spec.CodeTheme, p)
	default:
		spans = []ui.Span{{Text: src, Font: spec.FontFamily, Size: size, Color: ink}}
	}

	card := ui.Column(c.Key(spec.Key + "-codebox")).FillWidth().
		Background(surface).Radius(p.RBtn).Clip()
	if !spec.SoftFill {
		card.Border(1, CardBorder(p))
	}
	expanded := ui.Local(card, "codebox-expanded", func() bool { return false })
	shownSpans, totalLines, clipped := ClipSpansForPreview(spans, previewCodeBoxLines, previewCodeBoxChars, p.InkFaint)
	if *expanded {
		shownSpans = spans
	}
	copyLabel := lb.Copy
	if spec.IsShell {
		copyLabel = lb.CopyCommand
	}
	if spec.SoftFill {
		// 嵌入式轻量代码框（如审批弹窗命令/JSON 区）：省略冗余标题栏以保持紧凑高度，悬停或已复制时在右上角展示轻量复制图标。
		copied := spec.CopiedUntil != nil && c.Now().Before(*spec.CopiedUntil)
		if copied {
			c.After(spec.CopiedUntil.Sub(c.Now()))
		}
		card.Children(func() {
			if spec.IsShell {
				ui.Row(c).FillWidth().Padding(7, 30, 7, 10).Gap(6).AlignItems(ui.Start).Children(func() {
					ui.Text(c, "$").Font(spec.FontFamily).FontSize(size).LineHeight(1.45).TextColor(p.InkFaint).Unselectable().Shrink(0)
					ui.RichText(c, shownSpans...).LineHeight(1.45).Selectable().Grow(1).MinWidth(0)
				})
			} else {
				ui.Box(c).FillWidth().Padding(7, 30, 7, 10).Children(func() {
					ui.RichText(c, shownSpans...).LineHeight(1.45).Selectable()
				})
			}
			if card.Hovered() || copied {
				btn, _ := action.CopyButton(c, p, action.CopySpec{
					Key:      spec.Key + "-copy",
					Label:    copyLabel,
					Text:     src,
					Until:    spec.CopiedUntil,
					Size:     22,
					IconSize: 12,
					Radius:   p.RSM,
				})
				btn.Absolute().Top(5).Right(5)
			}
			if clipped {
				toggleLabel := fmt.Sprintf(lb.ExpandAllFmt, totalLines)
				if *expanded {
					toggleLabel = lb.Collapse
				}
				BuildExpandToggleBar(c, p, spec.Key+"-toggle", toggleLabel, *expanded, true, spec.Reduced, func() {
					*expanded = !*expanded
				})
			}
		})
		return card
	}
	card.Children(func() {
		buildSectionBar(c, p, spec.Key+"-hdr", title, "", false,
			src, copyLabel, lb.Copy, lb.Copied, spec.CopiedUntil, ink)
		ui.Box(c).FillWidth().Height(1).Background(SectionDivider(p))
		if spec.IsShell {
			ui.Row(c).FillWidth().Padding(8, 12, 9, 12).Gap(7).AlignItems(ui.Start).Children(func() {
				ui.Text(c, "$").Font(spec.FontFamily).FontSize(size).LineHeight(1.48).TextColor(p.InkFaint).Unselectable().Shrink(0)
				ui.RichText(c, shownSpans...).LineHeight(1.48).Selectable().Grow(1).MinWidth(0)
			})
		} else {
			ui.Box(c).FillWidth().Padding(8, 12, 9, 12).Children(func() {
				ui.RichText(c, shownSpans...).LineHeight(1.48).Selectable()
			})
		}
		if clipped {
			toggleLabel := fmt.Sprintf(lb.ExpandAllFmt, totalLines)
			if *expanded {
				toggleLabel = lb.Collapse
			}
			BuildExpandToggleBar(c, p, spec.Key+"-toggle", toggleLabel, *expanded, true, spec.Reduced, func() {
				*expanded = !*expanded
			})
		}
	})
	return card
}

func renderExpandableSpans(c *ui.Context, p theme.Palette, key string, fmtOut FormattedOutput, lb Labels, maxLines, maxChars int, expanded *bool, reduced bool) {
	shown, totalLines, clipped := ClipSpansForPreview(fmtOut.Spans, maxLines, maxChars, p.InkFaint)
	if *expanded {
		shown = fmtOut.Spans
	}
	ui.Box(c).FillWidth().Padding(8, 14, 10, 12).Children(func() {
		ui.RichText(c, shown...).LineHeight(1.5).Selectable()
	})
	if clipped {
		count := fmtOut.LineCount
		if count <= 0 {
			count = totalLines
		}
		toggleLabel := fmt.Sprintf(lb.ExpandAllFmt, count)
		if fmtOut.Kind == KindDirectory {
			toggleLabel = fmt.Sprintf(lb.ExpandAllItemsFmt, count)
		}
		if *expanded {
			toggleLabel = lb.Collapse
		}
		BuildExpandToggleBar(c, p, key+"-toggle", toggleLabel, *expanded, true, reduced, func() {
			*expanded = !*expanded
		})
	}
}

func outputTitleFor(f FormattedOutput, lb Labels) string {
	switch f.Kind {
	case KindError:
		return lb.Error
	case KindJSON:
		return strings.ToUpper(lb.JSON)
	case KindDirectory:
		return lb.Directory
	case KindGrep:
		return lb.Matches
	case KindCode:
		if f.KindTag != "" {
			return f.KindTag
		}
		return lb.Output
	default:
		return lb.Output
	}
}

func formatCountMeta(f FormattedOutput, lb Labels) string {
	if f.LineCount <= 1 {
		return ""
	}
	if f.Kind == KindDirectory {
		return fmt.Sprintf(lb.ItemsFmt, f.LineCount)
	}
	return fmt.Sprintf(lb.LinesFmt, f.LineCount)
}

func codeInkOf(ct *editor.Theme, p theme.Palette) ui.Color {
	if ct != nil && ct.Text.A > 0 {
		return ct.Text
	}
	return p.Ink
}
