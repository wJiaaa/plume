// surface.go 提供工具执行卡与输出卡统一表面色、细腻顶栏与稳态复制按钮原语。
package codeview

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// Labels 提供可本地化的卡片头部与底部交互文案（未填时自动回落简洁英文）。
type Labels struct {
	Shell             string
	JSON              string
	Result            string
	Error             string
	Directory         string
	Matches           string
	Output            string
	Copy              string
	Copied            string
	CopyCommand       string
	CopyOutput        string
	ExpandAllFmt      string // 例如 "展开全部（共 %d 行）"
	ExpandAllItemsFmt string // 例如 "展开全部（共 %d 项）"
	Collapse          string
	LinesFmt          string // 例如 "%d 行"
	ItemsFmt          string // 例如 "%d 项"
	TruncatedNotice   string
}

func (l Labels) resolved() Labels {
	if l.Shell == "" {
		l.Shell = "shell"
	}
	if l.JSON == "" {
		l.JSON = "json"
	}
	if l.Result == "" {
		l.Result = "Result"
	}
	if l.Error == "" {
		l.Error = "Error"
	}
	if l.Directory == "" {
		l.Directory = "Directory"
	}
	if l.Matches == "" {
		l.Matches = "Matches"
	}
	if l.Output == "" {
		l.Output = "Output"
	}
	if l.Copy == "" {
		l.Copy = "Copy"
	}
	if l.Copied == "" {
		l.Copied = "Copied"
	}
	if l.CopyCommand == "" {
		l.CopyCommand = l.Copy
	}
	if l.CopyOutput == "" {
		l.CopyOutput = l.Copy
	}
	if l.ExpandAllFmt == "" {
		l.ExpandAllFmt = "Show all (%d lines)"
	}
	if l.ExpandAllItemsFmt == "" {
		l.ExpandAllItemsFmt = "Show all (%d items)"
	}
	if l.Collapse == "" {
		l.Collapse = "Collapse"
	}
	if l.LinesFmt == "" {
		l.LinesFmt = "%d lines"
	}
	if l.ItemsFmt == "" {
		l.ItemsFmt = "%d items"
	}
	return l
}

// CardSurface 返回与对话主画布一致的清爽纯净卡片底色（去除灰底填色，由外边框与细腻分区线界定层次）。
func CardSurface(p theme.Palette, _ *editor.Theme) s.Color {
	return p.Shell
}

// CardBorder 返回工具详情卡片细腻的 1px 外描边色。
func CardBorder(p theme.Palette) s.Color {
	return p.LineSoft
}

// SectionDivider 返回一体化卡片内分区间的 1px 细腻横线色。
func SectionDivider(p theme.Palette) s.Color {
	return p.LineSoft.Alpha(theme.Lerp(0.85, 0.78, p.DarkMix))
}

// buildSectionBar 渲染卡片顶部或分区标题栏（左端语义标题与计数微标，右端稳态复制按钮）。
func buildSectionBar(
	p theme.Palette,
	key string,
	title, meta string,
	isErr bool,
	copyText, copyLabel, copyCaption, copiedCaption string,
	copied *ui.Signal[bool],
	ink s.Color,
) {
	if !ink.IsSet() || ink.A == 0 {
		ink = p.Ink
	}
	titleCol := p.InkFaint
	if isErr {
		titleCol = p.Danger
	}
	ui.Row().Key(key+"-bar").Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 6, 0, 12), s.Gap(6), s.Align(s.Center)).Children(func() {
		if isErr {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(p.Danger), s.NoShrink(true))
		}
		if title != "" {
			ui.Text(title).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(500), s.TextColor(titleCol), s.SingleLine(true), s.NoShrink(true)).Unselectable()
		}
		if meta != "" {
			ui.Text(meta).Style(s.FontSize(11), s.TextColor(p.InkFaint.Alpha(0.82)), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).Unselectable()
		}
		ui.Spacer()
		if copyText != "" {
			action.CopyPillButton(p, action.CopyPillSpec{
				Key:        key + "-copy",
				Label:      copyLabel,
				CopyText:   copyCaption,
				CopiedText: copiedCaption,
				Text:       copyText,
				Copied:     copied,
				Height:     22,
				FontSize:   11.5,
				IconSize:   12,
				Radius:     p.RSM,
				Ink:        ink,
			})
		}
	})
}

// ClipSpansForPreview 按真实行数、估算视觉折行与字符预算安全截断词法高亮 spans，返回预览片段、总行数与是否被截断。
func ClipSpansForPreview(spans []ui.Span, maxLines, maxChars int, ellipsisColor s.Color) (preview []ui.Span, totalLines int, clipped bool) {
	if len(spans) == 0 {
		return nil, 0, false
	}
	const softWrapCols = 88
	totalLines = 1
	visualLines := 1
	col := 0
	runeCount := 0
	for _, sp := range spans {
		if clipped {
			totalLines += strings.Count(sp.Text, "\n")
			continue
		}
		var kept strings.Builder
		for _, r := range sp.Text {
			if r == '\n' {
				totalLines++
				visualLines++
				col = 0
				if visualLines > maxLines {
					clipped = true
					continue
				}
				kept.WriteRune(r)
				runeCount++
				continue
			}
			if clipped {
				continue
			}
			col++
			if col > softWrapCols {
				visualLines++
				col = 1
			}
			runeCount++
			if (maxLines > 0 && visualLines > maxLines) || (maxChars > 0 && runeCount > maxChars) {
				clipped = true
				continue
			}
			kept.WriteRune(r)
		}
		if kept.Len() > 0 {
			cp := sp
			cp.Text = kept.String()
			preview = append(preview, cp)
		}
	}
	if !clipped {
		return spans, totalLines, false
	}
	if !ellipsisColor.IsSet() || ellipsisColor.A == 0 {
		ellipsisColor = s.RGBA(130, 130, 130, 0.75)
	}
	preview = append(preview, ui.Span{Text: " …", Style: s.Of(s.FontSize(12), s.TextColor(ellipsisColor))})
	return preview, totalLines, true
}

func boolValueReader[V ui.BoolValue](v V) (read func() bool, staticVal bool, isStatic bool) {
	switch x := any(v).(type) {
	case bool:
		return func() bool { return x }, x, true
	case func() bool:
		if x == nil {
			return func() bool { return false }, false, true
		}
		return x, false, false
	case *ui.Signal[bool]:
		return x.Get, false, false
	case *ui.Memo[bool]:
		return x.Get, false, false
	case *ui.Async[bool]:
		return x.Get, false, false
	default:
		return func() bool { return false }, false, true
	}
}

var expandChevronMotion = theme.MotionAttr(motion.Spec{
	Transition: ui.Transition{
		Animation: ui.Animation{
			Duration: 120 * time.Millisecond,
			Ease:     theme.EasePlumeOut,
		},
		Pose: true,
	},
})

// BuildExpandToggleBar 渲染卡片或列表底部的极简「展开全部 / 收起」切换行（零灰底重框，与主画布清爽融合）。
// label 与 expanded 既可传静态值也可传函数/信号，便于 Retained 树中零重建原地切换与旋转。
func BuildExpandToggleBar[L ui.StringValue, E ui.BoolValue](
	p theme.Palette, key string, label L, expanded E, withTopBorder, reduced bool, onToggle func(),
) ui.Element {
	if withTopBorder {
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(SectionDivider(p)))
	}
	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Height(28),
		s.Padding(0, 10),
		s.Gap(4),
		s.Justify(s.Center),
		s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		s.TextColor(p.InkMuted),
		s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
		s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)),
		theme.HoverAttr(p.Animating),
	}
	if !withTopBorder {
		attrs = append(attrs, s.Radius(p.RSM))
	}

	readExp, staticExp, isStatic := boolValueReader(expanded)
	btn := ui.ButtonBase().Key(key).Style(attrs...).Label(label).Expanded(expanded)
	btn.Children(func() {
		ui.Text(label).Style(s.FontSize(11.5), s.SingleLine(true))
		icAttrs := []s.Attr{s.Width(12), s.Height(12), s.NoShrink(true)}
		if isStatic {
			if staticExp {
				icAttrs = append(icAttrs, s.Rotate(180))
			}
		} else {
			icAttrs = append(icAttrs, s.When(readExp, s.Rotate(180)))
			if !reduced && !p.Reduced {
				icAttrs = append(icAttrs, expandChevronMotion)
			}
		}
		ui.Icon(icons.ChevronDown).Style(icAttrs...)
	})
	if onToggle != nil {
		btn.OnClick(onToggle)
	}
	return btn
}
