// toolbar_bubble.go 渲染主工具条上方/下方独立悬浮的属性气泡：
// 3 档圆点粗细、5 色调色盘（马赛克隐藏）、4 档文字底色（仅文字显示）以及对准当前激活工具按钮的尖角指针。
package annotate

import (
	"fmt"
	"image/color"
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func buildPropertiesBubble(c *ui.Context, key string, doc *Document, p theme.Palette, cfg ToolbarConfig) {
	toolIdx := activeToolIndex(doc.ActiveTool)
	activeKind := doc.ActiveTool
	if sel := doc.FindItem(doc.SelectedID); sel != nil {
		activeKind = sel.Kind
	}
	showColors := activeKind != ToolMosaic
	showTextBg := activeKind == ToolText

	// 精确估算气泡宽度以便居中对准工具按钮并做视口左右 8px 防溢出钳制。
	bubbleW := estimateBubbleWidth(showColors, showTextBg)
	anchorCenter := float32(toolIdx)*40 + 26
	idealLeft := anchorCenter - bubbleW/2
	left := idealLeft
	if cfg.ViewportW > 0 {
		const margin float32 = 8
		absLeft := cfg.BarLeft + left
		if absLeft < margin {
			left = margin - cfg.BarLeft
		} else if absLeft+bubbleW > cfg.ViewportW-margin {
			left = (cfg.ViewportW - margin - bubbleW) - cfg.BarLeft
		}
	}
	// 尖角始终指向原激活按钮中心，限制在气泡内侧圆角之间。
	arrowX := min(bubbleW-14, max(14, anchorCenter-left))

	top := -(bubbleHeight + bubbleGap)
	if cfg.BubbleSide == BubbleBelow {
		top = toolbarHeight + bubbleGap
	}

	curWeight := activeWeightFor(doc)
	curColor := doc.Color
	curTextBg := doc.TextBg
	if sel := doc.FindItem(doc.SelectedID); sel != nil {
		if sel.Kind != ToolMosaic {
			curColor = sel.Color
		}
		if sel.Kind == ToolText {
			curTextBg = sel.TextBg
		}
	}

	bubble := ui.Row(c.Key(key)).Absolute().Left(left).Top(top).Height(bubbleHeight).
		Padding(6, 10).Gap(6).Radius(12).Background(bubbleGlassBg).Border(1, glassBorder).
		Shadow(0, 8, 32, 0, glassShadow).AlignItems(ui.Center).KeepFocus()
	bubble.Draw(func(painter *ui.Painter, r ui.Rect) {
		drawBubbleArrow(painter, r, arrowX, cfg.BubbleSide)
	})

	sizeNames := [3]string{
		nonEmpty(cfg.Labels.Thin, "Thin"),
		nonEmpty(cfg.Labels.Medium, "Medium"),
		nonEmpty(cfg.Labels.Thick, "Thick"),
	}
	dotSizes := [3]float32{4, 6, 9}
	colorNames := [5]string{
		nonEmpty(cfg.Labels.ColorRed, "Red"),
		nonEmpty(cfg.Labels.ColorBlue, "Blue"),
		nonEmpty(cfg.Labels.ColorGreen, "Green"),
		nonEmpty(cfg.Labels.ColorYellow, "Yellow"),
		nonEmpty(cfg.Labels.ColorBlack, "Black"),
	}
	bgNames := [4]string{
		nonEmpty(cfg.Labels.BgTransparent, "Transparent"),
		nonEmpty(cfg.Labels.BgWhite, "White"),
		nonEmpty(cfg.Labels.BgBlack, "Black"),
		nonEmpty(cfg.Labels.BgPaleYellow, "Pale yellow"),
	}

	bubble.Children(func() {
		// 1. 3 档圆点粗细 / 字号 / 标号大小 / 马赛克大小
		ui.Row(c.Key(key + "-weights")).Gap(2).AlignItems(ui.Center).KeepFocus().Children(func() {
			for i, w := range WeightPresets {
				wt := w
				dot := dotSizes[i]
				selected := math.Abs(curWeight-wt) < 0.15
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-w-%d", key, i))).Size(28, 28).Radius(6).Center().
					Cursor(ui.CursorPointer).KeepFocus().Label(sizeNames[i]).Tooltip(sizeNames[i])
				bg, fg := ui.Transparent, bubbleDotIdle
				switch {
				case selected:
					bg, fg = bubbleBtnActive, glassIconHover
				case btn.Hovered():
					bg, fg = bubbleBtnHover, glassIconHover
				}
				p.Hover(btn.Background(bg))
				btn.Children(func() {
					ui.Box(c).Size(dot, dot).Radius(dot / 2).Background(fg)
				})
				btn.OnClick(func() { doc.SetWeight(wt) })
			}
		})

		// 2. 5 色圆点调色盘（马赛克隐藏）
		if showColors {
			ui.Box(c).Width(1).Height(16).Margin(0, 4).Background(glassDivider)
			ui.Row(c.Key(key + "-colors")).Gap(6).AlignItems(ui.Center).KeepFocus().Children(func() {
				for i, col := range PresetColors {
					target := col
					selected := curColor == target
					lbl := colorNames[min(i, len(colorNames)-1)]
					buildColorSwatch(c, fmt.Sprintf("%s-col-%d", key, i), target, lbl, selected, true, func() {
						doc.SetColor(target)
					})
				}
			})
		}

		// 3. 4 档文字背景色（仅文字工具/选中文字项显示）
		if showTextBg {
			ui.Box(c).Width(1).Height(16).Margin(0, 4).Background(glassDivider)
			ui.Row(c.Key(key + "-textbg")).Gap(6).AlignItems(ui.Center).KeepFocus().Children(func() {
				for i, bgCol := range TextBgPresets {
					target := bgCol
					selected := curTextBg == target
					lbl := bgNames[min(i, len(bgNames)-1)]
					buildColorSwatch(c, fmt.Sprintf("%s-bg-%d", key, i), target, lbl, selected, false, func() {
						doc.SetTextBg(target)
					})
				}
			})
		}
	})
}

func buildColorSwatch(c *ui.Context, key string, col color.NRGBA, label string, selected, round bool, onClick func()) {
	rad := float32(3)
	if round {
		rad = 9
	}
	outer := ui.ButtonBase(c.Key(key)).Size(22, 22).Radius(rad + 2).Center().
		Cursor(ui.CursorPointer).KeepFocus().Label(label).Tooltip(label)
	if selected {
		outer.Border(1.5, ui.RGBA(255, 255, 255, 0.85))
	} else if !outer.Hovered() {
		outer.Opacity(0.84)
	}
	outer.Children(func() {
		inner := ui.Box(c).Size(16, 16).Radius(max(float32(2), rad-1))
		if col.A == 0 {
			// 透明底色画 8x8 亮白棋盘格，对齐旧版 .plume-image-checker。
			inner.Clip().Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, ui.RGBA(255, 255, 255, 0.16), 2)
				cell := r.W / 4
				for row := range 4 {
					for colIdx := range 4 {
						if (row+colIdx)%2 == 0 {
							painter.Fill(ui.Rect{
								X: r.X + float32(colIdx)*cell,
								Y: r.Y + float32(row)*cell,
								W: cell, H: cell,
							}, ui.RGBA(255, 255, 255, 0.55), 0)
						}
					}
				}
			})
		} else {
			inner.Background(toUIColor(col)).Border(1, ui.RGBA(255, 255, 255, 0.22))
		}
	})
	outer.OnClick(onClick)
}

func drawBubbleArrow(painter *ui.Painter, r ui.Rect, arrowX float32, side BubbleSide) {
	cx := r.X + arrowX
	const half float32 = 5
	var tri ui.Path
	if side == BubbleBelow {
		// 气泡在工具条下方，尖角朝上指向工具条。
		yBase := r.Y + 1
		tri.MoveTo(cx, yBase-half).LineTo(cx+half, yBase).LineTo(cx-half, yBase).Close()
	} else {
		// 气泡在工具条上方，尖角朝下指向工具条。
		yBase := r.Y + r.H - 1
		tri.MoveTo(cx, yBase+half).LineTo(cx+half, yBase).LineTo(cx-half, yBase).Close()
	}
	painter.FillPath(&tri, bubbleGlassBg)
}

func activeToolIndex(t ToolKind) int {
	for i, k := range AllTools {
		if k == t {
			return i
		}
	}
	return 0
}

func estimateBubbleWidth(showColors, showTextBg bool) float32 {
	// padding 20 + 3 个 28px 按钮 (2px gap) = 108
	w := float32(20 + 28*3 + 2*2)
	if showColors {
		// gap 6 + divider 9 + gap 6 + 5 个 22px 色块 (6px gap) = 155
		w += 6 + 9 + 6 + 22*5 + 6*4
	}
	if showTextBg {
		// gap 6 + divider 9 + gap 6 + 4 个 22px 底色块 (6px gap) = 127
		w += 6 + 9 + 6 + 22*4 + 6*3
	}
	return w
}

func activeWeightFor(doc *Document) float64 {
	if doc == nil {
		return 1.0
	}
	sel := doc.FindItem(doc.SelectedID)
	if sel == nil {
		return doc.Weight
	}
	bestW := doc.Weight
	bestDiff := math.MaxFloat64
	for _, w := range WeightPresets {
		var target, actual float64
		switch sel.Kind {
		case ToolText:
			target, actual = FontSizeForWeight(w, doc.Unit), sel.FontSize
		case ToolStep:
			target, actual = StepRadiusForWeight(w, doc.Unit), sel.EffectiveStepRadius()
		case ToolMosaic:
			target, actual = float64(MosaicBlockForWeight(w, doc.Unit)), float64(sel.MosaicBlock)
		default:
			target, actual = StrokeForWeight(w, doc.Unit), sel.StrokeWidth
		}
		if d := math.Abs(actual - target); d < bestDiff {
			bestDiff = d
			bestW = w
		}
	}
	return bestW
}
