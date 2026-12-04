// inline_chips.go 提供带交互式行内附件芯片的纯 UI 富文本段落与选区纯文本还原工具（零业务依赖）。
package display

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	inlineChipMaxWidth  float32 = 240
	inlineChipMinMaxW   float32 = 96
	inlineChipMarginX   float32 = 2
	inlineChipPadX      float32 = 6
	inlineChipPadY      float32 = 2
	inlineChipHoverTime         = 120 * time.Millisecond
)

// InlineChipItem 描述嵌入只读富文本段落中的一枚交互式附件芯片。
type InlineChipItem struct {
	Key         string
	Label       string
	Tooltip     string
	Icon        *ui.SVG
	IconColor   ui.Color
	Muted       bool
	OnClick     func()
	ContextMenu func(*ui.Menu)
}

// InlineChipSegment 表示段落中的一段纯文本或一枚内联芯片（二选一）。
type InlineChipSegment struct {
	Text string
	Chip *InlineChipItem
}

// InlineChipParagraphSpec 配置内联芯片段落的排版、主题与动效参数。
type InlineChipParagraphSpec struct {
	Key          string
	FontSize     float32
	LineHeight   float32
	MaxChipW     float32
	TextColor    ui.Color
	ReduceMotion bool
	Segments     []InlineChipSegment
}

type drawnInlineChip struct {
	vis      inlineChipVisual
	bg       ui.Color
	ink      ui.Color
	inkMuted ui.Color
	radius   float32
}

// InlineChipParagraph 渲染包含行内附件芯片的只读富文本段落，支持自动折行、悬停平滑底色、左键点击与右键菜单。
// 返回段落元素及「对象 rune 偏移 -> 【label】」映射，供外层容器在 CopyData 与划词引用中还原干净文本。
func InlineChipParagraph(c *ui.Context, p theme.Palette, spec InlineChipParagraphSpec) (ui.Element, map[int]string) {
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontTitle
	}
	lineHeight := spec.LineHeight
	if lineHeight <= 0 {
		lineHeight = 24.0 / 14.0
	}
	textColor := spec.TextColor
	if textColor.A == 0 {
		textColor = p.Ink
	}
	radius := p.RXS
	if radius <= 0 {
		radius = 4
	}

	var para ui.Element
	if spec.Key != "" {
		para = ui.RichText(c.Key(spec.Key))
	} else {
		para = ui.RichText(c)
	}
	para.FontSize(fontSize).LineHeight(lineHeight).TextColor(textColor)
	chipCache := ui.Local(para, "inline-chip-vis", func() inlineChipCache { return inlineChipCache{} })

	var objects map[int]drawnInlineChip
	var copyMap map[int]string
	runeOffset := 0

	para.Children(func() {
		for idx, seg := range spec.Segments {
			if seg.Chip == nil {
				if seg.Text == "" {
					continue
				}
				ui.Text(c, seg.Text)
				runeOffset += utf8.RuneCountInString(seg.Text)
				continue
			}
			chip := seg.Chip
			vis := chipCache.get(chip, spec.MaxChipW, fontSize, lineHeight)
			chipKey := chip.Key
			if chipKey == "" {
				chipKey = fmt.Sprintf("%s-chip-%d", spec.Key, idx)
			}
			el := ui.RichText(c.Key(chipKey), ui.Span{
				Text:          "\uFFFC",
				Size:          fontSize,
				ObjectWidth:   vis.width,
				ObjectHeight:  vis.ascent,
				ObjectDescent: vis.descent,
			}).Role(ui.RoleButton).Label(chip.Label).Cursor(ui.CursorPointer).Focusable()

			alpha := theme.Lerp(0.13, 0.22, p.DarkMix)
			if el.Hovered() {
				alpha = theme.Lerp(0.22, 0.34, p.DarkMix)
			}
			bgCol := p.InkFaint.Alpha(alpha)
			if !spec.ReduceMotion {
				bgCol = p.AnimateColor(el, "inline-chip-bg", bgCol, ui.Animation{
					Duration: inlineChipHoverTime,
					Ease:     ui.EaseOut,
				})
			}

			if chip.OnClick != nil && el.Clicked() {
				chip.OnClick()
			}
			if chip.ContextMenu != nil {
				el.ContextMenu(chip.ContextMenu)
			}
			if chip.Tooltip != "" {
				el.Tooltip(chip.Tooltip)
			} else if vis.display != chip.Label && chip.Label != "" {
				el.Tooltip(chip.Label)
			}

			if objects == nil {
				objects = make(map[int]drawnInlineChip, 4)
				copyMap = make(map[int]string, 4)
			}
			objects[runeOffset] = drawnInlineChip{
				vis:      vis,
				bg:       bgCol,
				ink:      textColor,
				inkMuted: p.InkMuted,
				radius:   radius,
			}
			copyMap[runeOffset] = "【" + chip.Label + "】"
			runeOffset++
		}
	})

	if len(objects) > 0 {
		para.DrawObjects(func(pa *ui.Painter, at int, r ui.Rect) {
			obj, ok := objects[at]
			if !ok {
				return
			}
			paintInlineChip(pa, r, obj)
		})
	}
	return para, copyMap
}

// FormatSelectedTexts 将容器选区切片整理为可读纯文本：
// 芯片占位符 U+FFFC 按 chipMap 还原为【label】，其余对象占位符与链接图标连接符 U+2060 统一剥离。
func FormatSelectedTexts(parts []ui.SelectedText, chipMap map[uint64]map[int]string) string {
	if len(parts) == 0 {
		return ""
	}
	var out []string
	for _, part := range parts {
		runes := []rune(part.Text)
		start := min(max(part.Start, 0), len(runes))
		end := min(max(part.End, start), len(runes))
		if end <= start {
			continue
		}
		byIdx := chipMap[part.ID]
		var b strings.Builder
		for idx := start; idx < end; idx++ {
			r := runes[idx]
			if r == '\uFFFC' {
				if rep, ok := byIdx[idx]; ok {
					b.WriteString(rep)
				}
				continue
			}
			if r == '\u2060' {
				continue
			}
			b.WriteRune(r)
		}
		if s := strings.TrimSpace(b.String()); s != "" {
			out = append(out, s)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// CopyDataForSelection 为 Selectable 容器生成带内联芯片文本还原能力的 CopyData 剪贴板数据。
func CopyDataForSelection(parts []ui.SelectedText, chipMap map[uint64]map[int]string) transfer.Data {
	return transfer.TextData(FormatSelectedTexts(parts, chipMap))
}
