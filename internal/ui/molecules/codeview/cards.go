// cards.go 提供一体化命令行执行卡（ExecCard）、工具输出卡（OutputCard）与结构化代码框（CodeBox）。
package codeview

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

// ExecCardSpec 描述一体化命令行执行卡片（上半区命令高亮 + 下半区结果高亮，完整展开无内部滚动条）的全部参数。
type ExecCardSpec struct {
	Key         string
	Command     string
	Output      string
	HasOutput   bool
	IsError     bool
	Running     bool
	StatusText  string // 运行中计时文案或无输出/停止/取消语义文案
	StatusColor s.Color
	NoticeText  string // 额外终态提示（如后台任务状态）
	NoticeColor s.Color
	MaxRunes    int
	MaxHeight   float32
	FontFamily  string
	FontSize    float32
	CodeTheme   *editor.Theme
	CmdCopied   *ui.Signal[bool] // 可选外部命令已复制信号；nil 时组件内部托管
	OutCopied   *ui.Signal[bool] // 可选外部输出已复制信号；nil 时组件内部托管
	Reduced     bool
	Labels      Labels
}

// OutputCardSpec 描述独立工具输出卡片（如 ls / glob / grep / 通用输出）的参数。
type OutputCardSpec struct {
	Key        string
	Raw        string
	ToolHint   string
	Title      string // 可选覆盖顶栏标题；为空时按识别类型自动生成
	IsError    bool
	MaxRunes   int
	MaxHeight  float32
	FontFamily string
	FontSize   float32
	CodeTheme  *editor.Theme
	Copied     *ui.Signal[bool] // 可选外部已复制信号；nil 时组件内部托管
	Reduced    bool
	Labels     Labels
}

// CodeBoxSpec 描述独立命令框或 JSON 参数框（供审批卡与通用工具参数区复用）的参数。
type CodeBoxSpec struct {
	Key        string
	Title      string
	Raw        string
	IsShell    bool
	IsJSON     bool
	SoftFill   bool
	MaxHeight  float32
	FontFamily string
	FontSize   float32
	CodeTheme  *editor.Theme
	Copied     *ui.Signal[bool] // 可选外部已复制信号；nil 时组件内部托管
	Reduced    bool
	Labels     Labels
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
func ExecCard(p theme.Palette, spec ExecCardSpec) ui.Element {
	lb := spec.Labels.resolved()
	surface := CardSurface(p, spec.CodeTheme)
	ink := codeInkOf(spec.CodeTheme, p)
	size := spec.FontSize
	if size <= 0 {
		size = 12
	}
	card := ui.Column().Key(spec.Key+"-exec-card").Style(
		s.Width(s.Fill),
		s.Background(surface),
		s.BorderWidth(1),
		s.BorderColor(CardBorder(p)),
		s.Radius(p.RBtn),
		s.Overflow(s.Clip),
	)
	cmdExpanded := ui.NewSignal(false)
	outExpanded := ui.NewSignal(false)

	card.Children(func() {
		if strings.TrimSpace(spec.Command) != "" {
			buildSectionBar(p, spec.Key+"-cmd", lb.Shell, "", false,
				spec.Command, lb.CopyCommand, lb.Copy, lb.Copied, spec.CmdCopied, ink)
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(SectionDivider(p)))
			cmdSpans := TokenizeShell(spec.Command, spec.FontFamily, size, spec.CodeTheme, p)
			previewCmd, cmdLines, cmdClipped := ClipSpansForPreview(cmdSpans, previewCommandLines, previewCommandChars, p.InkFaint)
			ui.Row().Style(s.Width(s.Fill), s.Padding(8, 12, 9, 12), s.Gap(7), s.Align(s.Start)).Children(func() {
				ui.Text("$").Style(s.Font(spec.FontFamily), s.FontSize(size), s.LineHeight(1.48), s.TextColor(p.InkFaint), s.NoShrink(true)).Unselectable()
				renderSpansToggleable(cmdSpans, previewCmd, cmdClipped, cmdExpanded, 1.48, true)
			})
			if cmdClipped {
				expandLabel := fmt.Sprintf(lb.ExpandAllFmt, cmdLines)
				BuildExpandToggleBar(p, spec.Key+"-cmd-toggle", func() string {
					if cmdExpanded.Get() {
						return lb.Collapse
					}
					return expandLabel
				}, cmdExpanded, true, spec.Reduced, func() {
					cmdExpanded.Set(!cmdExpanded.Peek())
				})
			}
		}

		hasBottom := spec.HasOutput || spec.Running || spec.StatusText != "" || spec.NoticeText != ""
		if !hasBottom {
			return
		}
		if strings.TrimSpace(spec.Command) != "" {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(SectionDivider(p)))
		}
		if spec.NoticeText != "" {
			nc := spec.NoticeColor
			if !nc.IsSet() || nc.A == 0 {
				nc = p.InkMuted
			}
			ui.Box().Style(s.Width(s.Fill), s.Padding(7, 12, 2, 12)).Children(func() {
				ui.Text(spec.NoticeText).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(nc))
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
			buildSectionBar(p, spec.Key+"-out", secTitle, meta, spec.IsError,
				spec.Output, lb.CopyOutput, lb.Copy, lb.Copied, spec.OutCopied, ink)
			renderExpandableSpans(p, spec.Key+"-out", fmtOut, lb, previewOutputLines, previewOutputChars, outExpanded, spec.Reduced)
		}
		if spec.StatusText != "" {
			sc := spec.StatusColor
			if !sc.IsSet() || sc.A == 0 {
				sc = p.InkFaint
			}
			ui.Box().Style(s.Width(s.Fill), s.Padding(7, 12, 8, 12)).Children(func() {
				ui.Text(spec.StatusText).Style(s.FontSize(12), s.TextColor(sc), s.FontFeatures("tnum"))
			})
		}
	})
	return card
}

// OutputCard 渲染独立圆角细框工具输出卡片：默认紧凑预览，超长时支持一键原地展开全部或收起，无内部滚动条。
func OutputCard(p theme.Palette, spec OutputCardSpec) ui.Element {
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

	card := ui.Column().Key(spec.Key+"-out-card").Style(
		s.Width(s.Fill),
		s.Background(surface),
		s.BorderWidth(1),
		s.BorderColor(CardBorder(p)),
		s.Radius(p.RBtn),
		s.Overflow(s.Clip),
	)
	expanded := ui.NewSignal(false)

	card.Children(func() {
		buildSectionBar(p, spec.Key+"-hdr", title, meta, spec.IsError,
			spec.Raw, lb.CopyOutput, lb.Copy, lb.Copied, spec.Copied, ink)
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(SectionDivider(p)))
		renderExpandableSpans(p, spec.Key+"-body", fmtOut, lb, previewOutputLines, previewOutputChars, expanded, spec.Reduced)
	})
	return card
}

// CodeBox 渲染独立的结构化命令框或 JSON 参数框（默认紧凑预览，超长一键展开/收起，无内部滚动条）。
func CodeBox(p theme.Palette, spec CodeBoxSpec) ui.Element {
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
		spans = []ui.Span{{Text: src, Style: s.Of(s.Font(spec.FontFamily), s.FontSize(size), s.TextColor(ink))}}
	}

	cardAttrs := []s.Attr{s.Width(s.Fill), s.Background(surface), s.Radius(p.RBtn), s.Overflow(s.Clip)}
	if !spec.SoftFill {
		cardAttrs = append(cardAttrs, s.BorderWidth(1), s.BorderColor(CardBorder(p)))
	}
	card := ui.Column().Key(spec.Key + "-codebox").Style(cardAttrs...)
	expanded := ui.NewSignal(false)
	previewSpans, totalLines, clipped := ClipSpansForPreview(spans, previewCodeBoxLines, previewCodeBoxChars, p.InkFaint)
	copyLabel := lb.Copy
	if spec.IsShell {
		copyLabel = lb.CopyCommand
	}
	renderCodeBody := func(padTop, padRight, padBottom, padLeft, gap, lh float32) {
		if spec.IsShell {
			ui.Row().Style(s.Width(s.Fill), s.Padding(padTop, padRight, padBottom, padLeft), s.Gap(gap), s.Align(s.Start)).Children(func() {
				ui.Text("$").Style(s.Font(spec.FontFamily), s.FontSize(size), s.LineHeight(lh), s.TextColor(p.InkFaint), s.NoShrink(true)).Unselectable()
				renderSpansToggleable(spans, previewSpans, clipped, expanded, lh, true)
			})
			return
		}
		ui.Box().Style(s.Width(s.Fill), s.Padding(padTop, padRight, padBottom, padLeft)).Children(func() {
			renderSpansToggleable(spans, previewSpans, clipped, expanded, lh, false)
		})
	}
	renderToggle := func() {
		if !clipped {
			return
		}
		expandLabel := fmt.Sprintf(lb.ExpandAllFmt, totalLines)
		BuildExpandToggleBar(p, spec.Key+"-toggle", func() string {
			if expanded.Get() {
				return lb.Collapse
			}
			return expandLabel
		}, expanded, true, spec.Reduced, func() { expanded.Set(!expanded.Peek()) })
	}
	if spec.SoftFill {
		// 嵌入式轻量代码框（如审批弹窗命令/JSON 区）：省略冗余标题栏以保持紧凑高度，悬停或已复制时在右上角展示轻量复制图标。
		hovered := ui.NewSignal(false)
		copied := spec.Copied
		if copied == nil {
			copied = ui.NewSignal(false)
		}
		card.OnHover(func(in bool) { hovered.Set(in) })
		card.Children(func() {
			renderCodeBody(7, 30, 7, 10, 6, 1.45)
			ui.Show(func() bool { return hovered.Get() || copied.Get() }, func() {
				btn, _ := action.CopyButton(p, action.CopySpec{
					Key: spec.Key + "-copy", Label: copyLabel, Text: src, Copied: copied,
					Size: 22, IconSize: 12, Radius: p.RSM,
				})
				btn.Style(s.Position(s.Absolute), s.Top(5), s.Right(5))
			})
			renderToggle()
		})
		return card
	}
	card.Children(func() {
		buildSectionBar(p, spec.Key+"-hdr", title, "", false, src, copyLabel, lb.Copy, lb.Copied, spec.Copied, ink)
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(SectionDivider(p)))
		renderCodeBody(8, 12, 9, 12, 7, 1.48)
		renderToggle()
	})
	return card
}

func renderSpansToggleable(full, preview []ui.Span, clipped bool, expanded *ui.Signal[bool], lineHeight float32, grow bool) {
	attrs := []s.Attr{s.LineHeight(lineHeight)}
	if grow {
		attrs = append(attrs, s.Grow(1), s.MinWidth(0))
	}
	if !clipped {
		ui.Spans(preview).Style(attrs...).Selectable()
		return
	}
	ui.Spans(func() []ui.Span {
		if expanded.Get() {
			return full
		}
		return preview
	}).Style(attrs...).Selectable()
}

func renderExpandableSpans(p theme.Palette, key string, fmtOut FormattedOutput, lb Labels, maxLines, maxChars int, expanded *ui.Signal[bool], reduced bool) {
	preview, totalLines, clipped := ClipSpansForPreview(fmtOut.Spans, maxLines, maxChars, p.InkFaint)
	ui.Box().Style(s.Width(s.Fill), s.Padding(8, 14, 10, 12)).Children(func() {
		renderSpansToggleable(fmtOut.Spans, preview, clipped, expanded, 1.5, false)
	})
	if clipped {
		count := fmtOut.LineCount
		if count <= 0 {
			count = totalLines
		}
		expandLabel := fmt.Sprintf(lb.ExpandAllFmt, count)
		if fmtOut.Kind == KindDirectory {
			expandLabel = fmt.Sprintf(lb.ExpandAllItemsFmt, count)
		}
		BuildExpandToggleBar(p, key+"-toggle", func() string {
			if expanded.Get() {
				return lb.Collapse
			}
			return expandLabel
		}, expanded, true, reduced, func() {
			expanded.Set(!expanded.Peek())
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

func codeInkOf(ct *editor.Theme, p theme.Palette) s.Color {
	if ct != nil && ct.Text.A > 0 {
		return ct.Text
	}
	return p.Ink
}
