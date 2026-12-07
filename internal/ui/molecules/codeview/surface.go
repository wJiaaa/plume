// surface.go 提供工具执行卡与输出卡统一表面色、细腻顶栏与稳态复制按钮原语。
package codeview

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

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
func CardSurface(p theme.Palette, _ *editor.Theme) ui.Color {
	return p.Shell
}

// CardBorder 返回工具详情卡片细腻的 1px 外描边色。
func CardBorder(p theme.Palette) ui.Color {
	return p.LineSoft
}

// SectionDivider 返回一体化卡片内分区间的 1px 细腻横线色。
func SectionDivider(p theme.Palette) ui.Color {
	return p.LineSoft.Alpha(theme.Lerp(0.85, 0.78, p.DarkMix))
}

// buildSectionBar 渲染卡片顶部或分区标题栏（左端语义标题与计数微标，右端稳态复制按钮）。
func buildSectionBar(
	c *ui.Context,
	p theme.Palette,
	key string,
	title, meta string,
	isErr bool,
	copyText, copyLabel, copyCaption, copiedCaption string,
	copiedUntil *time.Time,
	ink ui.Color,
) {
	if ink.A == 0 {
		ink = p.Ink
	}
	titleCol := p.InkFaint
	if isErr {
		titleCol = p.Danger
	}
	ui.Row(c.Key(key+"-bar")).FillWidth().Height(28).Padding(0, 6, 0, 12).Gap(6).AlignItems(ui.Center).Children(func() {
		if isErr {
			ui.Box(c).Size(6, 6).Radius(3).Background(p.Danger).Shrink(0)
		}
		if title != "" {
			ui.Text(c, title).Font("monospace").FontSize(11.5).FontWeight(500).TextColor(titleCol).SingleLine().Unselectable().Shrink(0)
		}
		if meta != "" {
			ui.Text(c, meta).FontSize(11).TextColor(p.InkFaint.Alpha(0.82)).FontFeatures("tnum").SingleLine().Unselectable().Shrink(1).MinWidth(0)
		}
		ui.Spacer(c)
		if copyText != "" {
			action.CopyPillButton(c, p, action.CopyPillSpec{
				Key:        key + "-copy",
				Label:      copyLabel,
				CopyText:   copyCaption,
				CopiedText: copiedCaption,
				Text:       copyText,
				Until:      copiedUntil,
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
func ClipSpansForPreview(spans []ui.Span, maxLines, maxChars int, ellipsisColor ui.Color) (preview []ui.Span, totalLines int, clipped bool) {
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
	if ellipsisColor.A == 0 {
		ellipsisColor = ui.RGBA(130, 130, 130, 0.75)
	}
	preview = append(preview, ui.Span{Text: " …", Size: previewFontSize(spans), Color: ellipsisColor})
	return preview, totalLines, true
}

func previewFontSize(spans []ui.Span) float32 {
	for _, sp := range spans {
		if sp.Size > 0 {
			return sp.Size
		}
	}
	return 12
}

// BuildExpandToggleBar 渲染卡片或列表底部的极简「展开全部 / 收起」切换行（零灰底重框，与主画布清爽融合）。
func BuildExpandToggleBar(c *ui.Context, p theme.Palette, key, label string, expanded, withTopBorder, reduced bool, onToggle func()) {
	if withTopBorder {
		ui.Box(c).FillWidth().Height(1).Background(SectionDivider(p))
	}
	btn := ui.ButtonBase(c.Key(key)).FillWidth().Height(28).Padding(0, 10).Gap(4).
		Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(label).Expanded(expanded)
	if !withTopBorder {
		btn.Radius(p.RSM)
	}
	bg, fg := ui.Transparent, p.InkMuted
	if btn.Pressed() {
		bg, fg = p.Elevated, p.Ink
	} else if btn.Hovered() {
		bg, fg = p.CardHover, p.Ink
	}
	p.Hover(btn.Background(bg)).Children(func() {
		ui.Text(c, label).FontSize(11.5).TextColor(fg).SingleLine()
		deg := float32(0)
		if expanded {
			deg = 180
		}
		ic := ui.Icon(c, icons.ChevronDown).Size(12, 12).TextColor(fg).Shrink(0)
		theme.AnimatePoseOrInstant(ic, ui.Pose{Rotate: deg}, ui.Animation{
			Duration: 120 * time.Millisecond,
			Ease:     theme.EasePlumeOut,
		}, reduced || p.Reduced)
	})
	if onToggle != nil {
		btn.OnClick(onToggle)
	}
}
