// inline_chips.go 提供带交互式行内附件芯片的纯 UI 富文本段落与选区纯文本还原工具（零业务依赖）。
package display

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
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

// InlineChipItem 描述嵌入只读富文本段落中的一枚交互式内联芯片（附件或会话引用）。
type InlineChipItem struct {
	Key     string
	Label   string
	Tooltip string
	// CopyText 可选：选区复制该芯片时写入剪贴板的还原文本；为空时回退为「【Label】」。
	CopyText string
	// TruncateTail 为 true 时始终按尾部省略截断，避免把会话标题里的点号误判为文件扩展名。
	TruncateTail bool
	Icon         *ui.SVG
	// IconColor 可选：按当前主题色板实时解析图标颜色；为空或返回零色时回退当前主题 InkMuted。
	IconColor     func(theme.Palette) s.Color
	Muted         bool
	OnClick       func()
	ContextMenu   func(*ui.Menu)
	OnContextMenu func(ui.Point) // 优先于 ContextMenu，由调用方以 overlay.Popover(FromPoint: true) 渲染右键菜单
}

// InlineChipSegment 表示段落中的一段纯文本或一枚内联芯片（二选一）。
type InlineChipSegment struct {
	Text string
	Chip *InlineChipItem
}

// InlineChipParagraphSpec 配置内联芯片段落的排版与动效参数；文字与芯片前景统一随当前主题色板实时响应。
type InlineChipParagraphSpec struct {
	Key          string
	FontSize     float32
	LineHeight   float32
	MaxChipW     float32
	ReduceMotion bool
	Segments     []InlineChipSegment
}

// InlineChipBoxSpec 配置嵌入外部 ui.RichText（如 Markdown 段落）的单枚交互式内联芯片参数。
type InlineChipBoxSpec struct {
	Chip         *InlineChipItem
	FontSize     float32
	LineHeight   float32
	MaxChipW     float32
	ReduceMotion bool
}

type drawnInlineChip struct {
	vis      inlineChipVisual
	bg       s.Color
	ink      s.Color
	inkMuted s.Color
	iconCol  s.Color
	radius   float32
}

func inlineChipBgColor(cur theme.Palette, hovered bool) s.Color {
	if hovered {
		return cur.InkFaint.Alpha(theme.Lerp(0.22, 0.34, cur.DarkMix))
	}
	return cur.InkFaint.Alpha(theme.Lerp(0.13, 0.22, cur.DarkMix))
}

// InlineChipBox 在当前 ui.RichText 构建上下文中渲染单枚共基线交互式内联芯片，
// 供 Markdown 引擎在保留完整富文本排版的同时原位嵌入附件、会话、技能与文件引用芯片。
func InlineChipBox(spec InlineChipBoxSpec) ui.Element {
	if spec.Chip == nil {
		return ui.Element{}
	}
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontTitle
	}
	lineHeight := spec.LineHeight
	if lineHeight <= 0 {
		lineHeight = 24.0 / 14.0
	}
	vis := measureInlineChip(spec.Chip, spec.MaxChipW, fontSize, lineHeight)
	return buildInlineChipBox(spec.Chip, vis, spec.Chip.Key, spec.ReduceMotion, theme.Reader())
}

func buildInlineChipBox(
	chip *InlineChipItem,
	vis inlineChipVisual,
	chipKey string,
	reduceMotion bool,
	palReader ui.Reader[theme.Palette],
) ui.Element {
	controlCursor := theme.ControlCursor()
	hovered := ui.NewSignal(false)
	var bgAnim *ui.AnimatedColor
	if !reduceMotion {
		bgAnim = theme.AnimateColorTo(palReader, func() s.Color {
			return inlineChipBgColor(palReader.Get(), hovered.Get())
		}, ui.Animation{
			Duration: inlineChipHoverTime,
			Ease:     ui.EaseOut,
		})
	}

	var chipEl ui.Element
	chipEl = ui.Box()
	if chipKey != "" {
		chipEl.Key(chipKey)
	}
	chipEl.Role(ui.RoleButton).Label(chip.Label).Focusable().
		Style(
			s.Width(vis.width),
			s.Height(vis.height),
			s.BaselineShift(-vis.descent),
			s.Cursor(controlCursor),
		).
		OnHover(hovered.Set).
		Draw(func(pa *ui.Painter, rect ui.Rect) {
			cur := palReader.Peek()
			rad := cur.RXS
			if rad <= 0 {
				rad = 4
			}
			bg := inlineChipBgColor(cur, hovered.Peek())
			if bgAnim != nil {
				bg = bgAnim.Peek()
			}
			var iconCol s.Color
			if vis.iconColor != nil {
				iconCol = vis.iconColor(cur)
			}
			paintInlineChip(pa, rect, drawnInlineChip{
				vis:      vis,
				bg:       bg,
				ink:      cur.Ink,
				inkMuted: cur.InkMuted,
				iconCol:  iconCol,
				radius:   rad,
			})
		})
	if bgAnim != nil {
		ui.Watch(bgAnim.Get, func(_, _ s.Color) { chipEl.Repaint() })
	} else {
		ui.Watch(hovered.Get, func(_, _ bool) { chipEl.Repaint() })
	}
	theme.RepaintOn(chipEl, palReader)

	if chip.OnClick != nil {
		chipEl.OnClick(chip.OnClick)
	}
	if chip.OnContextMenu != nil {
		onCtx := chip.OnContextMenu
		c := ui.Current()
		var pressedAt ui.Point
		hasPressedAt := false
		// 因为 MyGo 在 pointerDown 中先于 OnPointer 派发 ContextMenu，且芯片常位于可选区祖先内，
		// 所以走 OnMenuPress 记录窗口坐标并挂空 ContextMenu 截断冒泡；atoms 层不可依赖 molecules/overlay。
		chipEl.OnMenuPress(func(at ui.Point) {
			pressedAt = at
			hasPressedAt = true
			if c != nil {
				c.Post(func() { hasPressedAt = false })
			}
		}).ContextMenu(func(*ui.Menu) {
			pt := pressedAt
			if !hasPressedAt {
				r := ui.Untrack(chipEl.Bounds)
				pt = ui.Point{X: r.X + r.W/2, Y: r.Y + min(r.H, 32)}
			}
			hasPressedAt = false
			if c != nil {
				// 因为 ContextMenu 回调运行在 MyGo 内部 reactive.NewWatch 计算阶段，延后到 c.Post 避免计算期写信号。
				c.Post(func() {
					if chipEl.Valid() {
						onCtx(pt)
					}
				})
				return
			}
			ui.Untrack(func() struct{} {
				onCtx(pt)
				return struct{}{}
			})
		})
	} else if chip.ContextMenu != nil {
		chipEl.ContextMenu(chip.ContextMenu)
	}
	if chip.Tooltip != "" {
		chipEl.Tooltip(chip.Tooltip)
	} else if vis.display != chip.Label && chip.Label != "" {
		chipEl.Tooltip(chip.Label)
	}
	return chipEl
}

// InlineChipParagraph 渲染包含行内附件芯片的只读富文本段落，支持自动折行、悬停平滑底色、左键点击与右键菜单。
// 返回段落元素及「对象 rune 偏移 -> 【label】」映射，供外层容器在 CopyData 与划词引用中还原干净文本。
func InlineChipParagraph(spec InlineChipParagraphSpec) (ui.Element, map[int]string) {
	palReader := theme.Reader()
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontTitle
	}
	lineHeight := spec.LineHeight
	if lineHeight <= 0 {
		lineHeight = 24.0 / 14.0
	}

	var chipCache inlineChipCache
	var copyMap map[int]string
	runeOffset := 0

	para := ui.RichText(func() {
		for idx, seg := range spec.Segments {
			if seg.Chip == nil {
				if seg.Text == "" {
					continue
				}
				ui.Text(seg.Text)
				runeOffset += utf8.RuneCountInString(seg.Text)
				continue
			}
			chip := seg.Chip
			vis := chipCache.get(chip, spec.MaxChipW, fontSize, lineHeight)
			chipKey := chip.Key
			if chipKey == "" {
				chipKey = fmt.Sprintf("%s-chip-%d", spec.Key, idx)
			}
			buildInlineChipBox(chip, vis, chipKey, spec.ReduceMotion, palReader)

			if copyMap == nil {
				copyMap = make(map[int]string, 4)
			}
			copyText := chip.CopyText
			if copyText == "" {
				copyText = "【" + chip.Label + "】"
			}
			copyMap[runeOffset] = copyText
			runeOffset++
		}
	})
	if spec.Key != "" {
		para.Key(spec.Key)
	}
	para.Style(
		s.FontSize(fontSize),
		s.LineHeight(lineHeight),
		s.TextColor(theme.ColorOf(palReader, func(cur theme.Palette) s.Color { return cur.Ink })),
	)
	return para, copyMap
}

// FormatSelectedTexts 将容器选区切片整理为可读纯文本：
// 芯片占位符 U+FFFC 按 chipMap 还原为【label】，其余对象占位符与链接图标连接符 U+2060 统一剥离。
func FormatSelectedTexts(parts []ui.SelectedText, chipMap map[ui.Element]map[int]string) string {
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
		byIdx := chipMap[part.Element]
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
		if text := strings.TrimSpace(b.String()); text != "" {
			out = append(out, text)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// CopyDataForSelection 为 Selectable 容器生成带内联芯片文本还原能力的 CopyData 剪贴板数据。
func CopyDataForSelection(parts []ui.SelectedText, chipMap map[ui.Element]map[int]string) transfer.Data {
	return transfer.TextData(FormatSelectedTexts(parts, chipMap))
}
