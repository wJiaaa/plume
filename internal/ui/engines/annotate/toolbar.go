// toolbar.go 提供可复用的 8 工具标注条、色盘、独立线宽/字号/马赛克块大小调节及撤销/清空按钮。
package annotate

import (
	"fmt"
	"image/color"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// ToolbarLabels 允许调用方注入多语言工具栏文案，保持本引擎零 locales 业务耦合。
type ToolbarLabels struct {
	Pen     string
	Arrow   string
	Line    string
	Rect    string
	Ellipse string
	Step    string
	Text    string
	Mosaic  string
	Undo    string
	Clear   string
}

func (l ToolbarLabels) toolLabel(k ToolKind) string {
	switch k {
	case ToolPen:
		return nonEmpty(l.Pen, "Pen")
	case ToolArrow:
		return nonEmpty(l.Arrow, "Arrow")
	case ToolLine:
		return nonEmpty(l.Line, "Line")
	case ToolRect:
		return nonEmpty(l.Rect, "Rect")
	case ToolEllipse:
		return nonEmpty(l.Ellipse, "Ellipse")
	case ToolStep:
		return nonEmpty(l.Step, "Step")
	case ToolText:
		return nonEmpty(l.Text, "Text")
	case ToolMosaic:
		return nonEmpty(l.Mosaic, "Mosaic")
	default:
		return string(k)
	}
}

func nonEmpty(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

// BuildToolbar 渲染紧凑的单行悬浮标注工具条（8 工具、6 色点、线宽/字号/马赛克尺寸档位、撤销与清空）。
func BuildToolbar(c *ui.Context, key string, doc *Document, p theme.Palette, labels ToolbarLabels) {
	if doc == nil {
		return
	}
	ui.Row(c.Key(key)).Padding(6, 10).Gap(6).Radius(p.RCard).
		Background(p.Float).Border(1, p.LineFloat).AlignItems(ui.Center).Wrap().Children(func() {
		// 8 工具切换按钮
		for _, tool := range AllTools {
			t := tool
			active := doc.ActiveTool == t
			label := labels.toolLabel(t)
			btn := ui.ButtonBase(c.Key(key+"-tool-"+string(t))).Height(28).Padding(0, 8).Radius(p.RBtn).
				Center().Cursor(ui.CursorPointer).Label(label).Tooltip(label)
			bg, fg := ui.Transparent, p.InkMuted
			switch {
			case active:
				bg, fg = p.AccentDim, p.Accent
			case btn.Hovered():
				bg, fg = p.CardHover, p.Ink
			}
			p.Hover(btn.Background(bg))
			btn.Children(func() {
				ui.Text(c, label).FontSize(theme.FontCaption).TextColor(fg).SingleLine()
			})
			btn.OnClick(func() { doc.ActiveTool = t })
		}

		// 分隔线
		ui.Box(c).Width(1).Height(18).Background(p.Line)

		// 6 色调色盘（同步更新当前工具色与选中笔独立颜色）
		ui.Row(c.Key(key + "-colors")).Gap(5).AlignItems(ui.Center).Children(func() {
			for i, col := range PresetColors {
				target := col
				selected := doc.Color == target
				swatch := ui.ButtonBase(c.Key(fmt.Sprintf("%s-col-%d", key, i))).Size(18, 18).Radius(9).
					Background(toUIColor(target)).Cursor(ui.CursorPointer).Label(fmt.Sprintf("color-%d", i))
				if selected {
					swatch.Border(2, p.Ink)
				} else {
					swatch.Border(1, p.LineFloat)
				}
				swatch.OnClick(func() {
					doc.Color = target
					if sel := doc.FindItem(doc.SelectedID); sel != nil {
						doc.PushUndo()
						sel.Color = target
					}
				})
			}
		})

		ui.Box(c).Width(1).Height(18).Background(p.Line)

		// 上下文感知尺寸调节（线宽 / 字号 / 马赛克块大小）
		buildSizeStepper(c, key+"-size", doc, p)

		ui.Box(c).Width(1).Height(18).Background(p.Line)

		// 撤销与清空
		undoLabel := nonEmpty(labels.Undo, "Undo")
		undoBtn := ui.ButtonBase(c.Key(key+"-undo")).Size(28, 28).Radius(p.RBtn).Center().
			Cursor(ui.CursorPointer).Label(undoLabel).Tooltip(undoLabel).Disabled(!doc.CanUndo())
		if !doc.CanUndo() {
			undoBtn.Opacity(0.4)
		} else if undoBtn.Hovered() {
			p.Hover(undoBtn.Background(p.CardHover))
		}
		undoBtn.Children(func() {
			ui.Icon(c, icons.RotateCcw).Size(14, 14).TextColor(p.Ink)
		})
		undoBtn.OnClick(func() { doc.Undo() })

		clearLabel := nonEmpty(labels.Clear, "Clear")
		clearBtn := ui.ButtonBase(c.Key(key+"-clear")).Size(28, 28).Radius(p.RBtn).Center().
			Cursor(ui.CursorPointer).Label(clearLabel).Tooltip(clearLabel).Disabled(len(doc.Items) == 0)
		if len(doc.Items) == 0 {
			clearBtn.Opacity(0.4)
		} else if clearBtn.Hovered() {
			p.Hover(clearBtn.Background(p.CardHover))
		}
		clearBtn.Children(func() {
			ui.Icon(c, icons.Trash2).Size(14, 14).TextColor(p.InkMuted)
		})
		clearBtn.OnClick(func() { doc.Clear() })
	})
}

func buildSizeStepper(c *ui.Context, key string, doc *Document, p theme.Palette) {
	var (
		valText string
		dec     func()
		inc     func()
	)
	activeKind := doc.ActiveTool
	if sel := doc.FindItem(doc.SelectedID); sel != nil {
		activeKind = sel.Kind
	}
	switch activeKind {
	case ToolText, ToolStep:
		cur := doc.FontSize
		if sel := doc.FindItem(doc.SelectedID); sel != nil && (sel.Kind == ToolText || sel.Kind == ToolStep) {
			cur = sel.FontSize
		}
		valText = fmt.Sprintf("%.0fpx", cur)
		dec = func() { adjustFontSize(doc, -4) }
		inc = func() { adjustFontSize(doc, +4) }
	case ToolMosaic:
		cur := doc.MosaicBlock
		if sel := doc.FindItem(doc.SelectedID); sel != nil && sel.Kind == ToolMosaic {
			cur = sel.MosaicBlock
		}
		valText = fmt.Sprintf("%dpx", cur)
		dec = func() { adjustMosaicBlock(doc, -4) }
		inc = func() { adjustMosaicBlock(doc, +4) }
	default:
		cur := doc.StrokeWidth
		if sel := doc.FindItem(doc.SelectedID); sel != nil {
			cur = sel.StrokeWidth
		}
		valText = fmt.Sprintf("%.0fpx", cur)
		dec = func() { adjustStrokeWidth(doc, -2) }
		inc = func() { adjustStrokeWidth(doc, +2) }
	}

	ui.Row(c.Key(key)).AlignItems(ui.Center).Gap(4).Children(func() {
		stepMiniBtn(c, key+"-dec", "-", p, dec)
		ui.Text(c, valText).FontSize(theme.FontCaption).TextColor(p.Ink).FontFeatures("tnum").SingleLine()
		stepMiniBtn(c, key+"-inc", "+", p, inc)
	})
}

func stepMiniBtn(c *ui.Context, key, label string, p theme.Palette, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(22, 22).Radius(p.RBtn).Center().
		Border(1, p.Line).Cursor(ui.CursorPointer).Label(label)
	bg := ui.Transparent
	if btn.Hovered() {
		bg = p.CardHover
	}
	p.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(p.Ink)
	})
	btn.OnClick(onClick)
}

func adjustStrokeWidth(doc *Document, delta float64) {
	next := min(24.0, max(2.0, doc.StrokeWidth+delta))
	doc.StrokeWidth = next
	if sel := doc.FindItem(doc.SelectedID); sel != nil {
		doc.PushUndo()
		sel.StrokeWidth = min(24.0, max(2.0, sel.StrokeWidth+delta))
	}
}

func adjustFontSize(doc *Document, delta float64) {
	next := min(56.0, max(12.0, doc.FontSize+delta))
	doc.FontSize = next
	if sel := doc.FindItem(doc.SelectedID); sel != nil && (sel.Kind == ToolText || sel.Kind == ToolStep) {
		doc.PushUndo()
		sel.FontSize = min(56.0, max(12.0, sel.FontSize+delta))
	}
}

func adjustMosaicBlock(doc *Document, delta int) {
	next := min(40, max(4, doc.MosaicBlock+delta))
	doc.MosaicBlock = next
	if sel := doc.FindItem(doc.SelectedID); sel != nil && sel.Kind == ToolMosaic {
		doc.PushUndo()
		sel.MosaicBlock = min(40, max(4, sel.MosaicBlock+delta))
	}
}

// ColorEquals 比较两个 NRGBA 颜色是否完全一致（辅助测试与状态对比）。
func ColorEquals(a, b color.NRGBA) bool { return a == b }
