// toolbar_bubble.go 渲染主工具条上方/下方独立悬浮的属性气泡：
// 3 档圆点粗细、5 色调色盘（马赛克隐藏）、4 档文字底色（仅文字显示）以及对准当前激活工具按钮的尖角指针。
package annotate

import (
	"fmt"
	"image/color"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

var (
	bubbleWeightIdleStyle = s.Of(
		s.Background(s.Transparent), s.Hover(s.Background(bubbleBtnHover)),
	)
	bubbleWeightActiveStyle = s.Background(bubbleBtnActive)
	swatchSelectedStyle     = s.Of(
		s.BorderWidth(1.5), s.BorderColor(s.RGBA(255, 255, 255, 0.85)), s.Opacity(1),
	)
	swatchIdleStyle = s.Of(
		s.BorderWidth(0), s.Opacity(0.84), s.Hover(s.Opacity(1)),
	)
)

type bubbleMetrics struct {
	left       float32
	top        float32
	arrowX     float32
	side       BubbleSide
	showColors bool
	showTextBg bool
}

func computeBubbleMetrics(doc *Document, cfg ToolbarConfig) bubbleMetrics {
	_ = doc.Rev()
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
	left := anchorCenter - bubbleW/2
	vw := cfg.viewportW()
	barLeft := cfg.barLeft()
	if vw > 0 {
		const margin float32 = 8
		absLeft := barLeft + left
		if absLeft < margin {
			left = margin - barLeft
		} else if absLeft+bubbleW > vw-margin {
			left = (vw - margin - bubbleW) - barLeft
		}
	}
	// 尖角始终指向原激活按钮中心，限制在气泡内侧圆角之间。
	arrowX := min(bubbleW-14, max(14, anchorCenter-left))
	side := cfg.bubbleSide()
	top := -(bubbleHeight + bubbleGap)
	if side == BubbleBelow {
		top = toolbarHeight + bubbleGap
	}
	return bubbleMetrics{
		left:       left,
		top:        top,
		arrowX:     arrowX,
		side:       side,
		showColors: showColors,
		showTextBg: showTextBg,
	}
}

func buildPropertiesBubble(key string, doc *Document, pal ui.Reader[theme.Palette], cfg ToolbarConfig) {
	metrics := ui.NewMemo(func() bubbleMetrics {
		return computeBubbleMetrics(doc, cfg)
	})

	var curArrowX float32
	var curSide BubbleSide
	var bubble ui.Element
	bubble = ui.Row().Key(key).Ref(&bubble).Style(
		s.Position(s.Absolute),
		s.Left(func() s.Length { return s.Offset(metrics.Get().left) }),
		s.Top(func() s.Length { return s.Offset(metrics.Get().top) }),
		s.Height(bubbleHeight), s.Padding(6, 10), s.Gap(6), s.Radius(12),
		s.Background(bubbleGlassBg), s.BorderWidth(1), s.BorderColor(glassBorder),
		s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 32, Spread: 0, Color: glassShadow}),
		s.Align(s.Center),
	).KeepFocus()

	ui.Effect(func() {
		m := metrics.Get()
		curArrowX = m.arrowX
		curSide = m.side
		bubble.Repaint()
	})
	bubble.Draw(func(painter *ui.Painter, r ui.Rect) {
		drawBubbleArrow(painter, r, curArrowX, curSide)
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

	curColor := func() color.NRGBA {
		_ = doc.Rev()
		if sel := doc.FindItem(doc.SelectedID); sel != nil && sel.Kind != ToolMosaic {
			return sel.Color
		}
		return doc.Color
	}
	curTextBg := func() color.NRGBA {
		_ = doc.Rev()
		if sel := doc.FindItem(doc.SelectedID); sel != nil && sel.Kind == ToolText {
			return sel.TextBg
		}
		return doc.TextBg
	}

	bubble.Children(func() {
		// 1. 3 档圆点粗细 / 字号 / 标号大小 / 马赛克大小
		ui.Row().Key(key+"-weights").Style(s.Gap(2), s.Align(s.Center)).KeepFocus().Children(func() {
			for i, w := range WeightPresets {
				wt := w
				dot := dotSizes[i]
				sizeName := sizeNames[i]
				isSelected := func() bool {
					_ = doc.Rev()
					return math.Abs(activeWeightFor(doc)-wt) < 0.15
				}
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:          fmt.Sprintf("%s-w-%d", key, i),
					Label:        func() string { return sizeName },
					Tooltip:      func() string { return sizeName },
					Tone:         primitive.ToneBare,
					CustomRadius: 6,
					Width:        28,
					Height:       28,
					Justify:      s.Center,
					ExtraStyle: []s.Attr{
						theme.HoverOf(pal),
						s.Dynamic(func() s.Attr {
							if isSelected() {
								return bubbleWeightActiveStyle
							}
							return bubbleWeightIdleStyle
						}),
					},
					OnClick: func() { doc.SetWeight(wt) },
					Children: func(st primitive.InteractiveState) {
						ui.Box().Style(
							s.Width(dot), s.Height(dot), s.Radius(dot/2),
							s.Background(func() s.Color {
								if isSelected() || st.Hovered() {
									return glassIconHover
								}
								return bubbleDotIdle
							}),
						)
					},
				}).KeepFocus()
			}
		})

		// 2. 5 色圆点调色盘（马赛克隐藏）
		ui.Show(func() bool { return metrics.Get().showColors }, func() {
			ui.Box().Style(s.Width(1), s.Height(16), s.Margin(0, 4), s.Background(glassDivider))
			ui.Row().Key(key+"-colors").Style(s.Gap(6), s.Align(s.Center)).KeepFocus().Children(func() {
				for i, col := range PresetColors {
					target := col
					lbl := colorNames[min(i, len(colorNames)-1)]
					buildColorSwatch(fmt.Sprintf("%s-col-%d", key, i), target, lbl,
						func() bool { return curColor() == target }, true,
						func() { doc.SetColor(target) },
					)
				}
			})
		})

		// 3. 4 档文字背景色（仅文字工具/选中文字项显示）
		ui.Show(func() bool { return metrics.Get().showTextBg }, func() {
			ui.Box().Style(s.Width(1), s.Height(16), s.Margin(0, 4), s.Background(glassDivider))
			ui.Row().Key(key+"-textbg").Style(s.Gap(6), s.Align(s.Center)).KeepFocus().Children(func() {
				for i, bgCol := range TextBgPresets {
					target := bgCol
					lbl := bgNames[min(i, len(bgNames)-1)]
					buildColorSwatch(fmt.Sprintf("%s-bg-%d", key, i), target, lbl,
						func() bool { return curTextBg() == target }, false,
						func() { doc.SetTextBg(target) },
					)
				}
			})
		})
	})
}

func buildColorSwatch(key string, col color.NRGBA, label string, selectedFn func() bool, round bool, onClick func()) {
	rad := float32(3)
	if round {
		rad = 9
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          key,
		Label:        func() string { return label },
		Tooltip:      func() string { return label },
		Tone:         primitive.ToneBare,
		CustomRadius: rad + 2,
		Width:        22,
		Height:       22,
		Justify:      s.Center,
		ExtraStyle: []s.Attr{
			s.Dynamic(func() s.Attr {
				if selectedFn != nil && selectedFn() {
					return swatchSelectedStyle
				}
				return swatchIdleStyle
			}),
		},
		OnClick: onClick,
		Children: func(primitive.InteractiveState) {
			inner := ui.Box().Style(s.Width(16), s.Height(16), s.Radius(max(float32(2), rad-1)))
			if col.A == 0 {
				// 透明底色画 8x8 亮白棋盘格，对齐旧版 .plume-image-checker。
				inner.Style(s.Overflow(s.Clip)).Draw(func(painter *ui.Painter, r ui.Rect) {
					painter.Fill(r, s.RGBA(255, 255, 255, 0.16), 2)
					cell := r.W / 4
					for row := range 4 {
						for colIdx := range 4 {
							if (row+colIdx)%2 == 0 {
								painter.Fill(ui.Rect{
									X: r.X + float32(colIdx)*cell,
									Y: r.Y + float32(row)*cell,
									W: cell, H: cell,
								}, s.RGBA(255, 255, 255, 0.55), 0)
							}
						}
					}
				})
			} else {
				inner.Style(s.Background(toUIColor(col)), s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, 0.22)))
			}
		},
	}).KeepFocus()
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
