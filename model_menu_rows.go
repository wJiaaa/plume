// model_menu_rows.go 渲染模型菜单分组标题与单条可选/可收藏模型行。
package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

// buildModelSectionHead 对齐 Plume SectionHead：收藏列表是一行带实心星的小标题；供应商的标题也是它的折叠开关，
// 折起来时数量仍然显示，只有箭头会动。显式高度保证虚拟列表行偏移计算精确无抖动。
func (a *app) buildModelSectionHead(c *ui.Context, section modelMenuSection, folded bool, rowRadius float32, p palette) {
	count := fmt.Sprintf("%d", len(section.models))
	if !section.foldable {
		ui.Row(c).FillWidth().Height(modelMenuFavHeadHeight).Padding(2, 8, 0, 8).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconStarFilled).Size(10, 10).TextColor(p.inkFaint).Shrink(0)
			ui.Text(c, section.title).FontSize(12).TextColor(p.inkFaint)
			ui.Text(c, count).FontSize(12).TextColor(p.inkFaint.Alpha(0.7)).FontFeatures("tnum")
		})
		return
	}

	head := ui.ButtonBase(c.Key("model-section-"+section.key)).FillWidth().Height(modelMenuSectionHeadHeight).Padding(0, 8).Gap(6).Radius(rowRadius).
		AlignItems(ui.Center).Cursor(ui.CursorPointer)
	color := p.inkFaint
	background := ui.Transparent
	if head.Hovered() {
		color = p.inkMuted
		background = p.cardHover
	}
	reduced := a.reduceMotion(c)
	color = p.animateColor(head, "color", color, hoverFadeAnimation())
	p.hover(head.Background(background))
	head.Children(func() {
		rotatingChevron(c, !folded, 11, color, 0, reduced)
		ui.Text(c, section.title).FontSize(12).TextColor(color).SingleLine().Grow(1).MinWidth(0)
		ui.Text(c, count).FontSize(12).TextColor(color).FontFeatures("tnum").Shrink(0)
	})
	if head.Clicked() {
		if a.modelMenuCollapsed == nil {
			a.modelMenuCollapsed = map[string]bool{}
		}
		a.modelMenuCollapsed[section.key] = !folded
	}
}

// buildModelMenuRow 对齐 Plume ModelItem + models.css：28px 一行，厂商标 · 名字（渐隐+悬停滚读）· 可选数字 · 上下文/收藏星。
// 返回这一行有没有被选中（点在星上不算）。
func (a *app) buildModelMenuRow(
	c *ui.Context,
	sectionKey string,
	modelIndex int,
	flatIdx int,
	activeIdx int,
	topGap float32,
	searchable bool,
	pointerMoved bool,
	clashes map[string]bool,
	shortcut int,
	rowRadius float32,
	p palette,
) bool {
	m := locales.In(c.Locale())
	model := a.models[modelIndex]
	selected := a.modelIdx == modelIndex
	key := fmt.Sprintf("model-row-%s-%d", sectionKey, modelIndex)

	row := ui.Row(c.Key(key)).FillWidth().Height(modelMenuRowHeight).Radius(rowRadius).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if topGap > 0 {
		row.Margin(topGap, 0, 0, 0)
	}
	hovered := row.Hovered()
	if pointerMoved && hovered {
		if a.modelMenuActive != flatIdx {
			a.modelMenuActive = flatIdx
			c.Invalidate()
		}
		a.modelMenuKeyed = false
		activeIdx = flatIdx
	}
	isActive := (searchable || a.modelMenuKeyed) && flatIdx == activeIdx

	background := ui.Transparent
	if searchable || a.modelMenuKeyed {
		switch {
		case selected && isActive:
			background = p.accent.Alpha(0.20)
		case selected:
			background = p.accent.Alpha(0.12)
		case isActive:
			background = p.cardHover
		}
	} else {
		switch {
		case selected && hovered:
			background = p.accent.Alpha(0.20)
		case selected:
			background = p.accent.Alpha(0.12)
		case hovered:
			background = p.cardHover
		}
	}

	p.hover(row.Background(background))
	reduced := a.reduceMotion(c)
	// 悬停时上下文窗口往上淡出、收藏星从下面浮进来；用姿态做，只重绘。
	swapAnim := hoverFadeAnimation()
	windowPose := ui.Pose{}
	starPose := ui.Pose{Y: 4, Fade: 1}
	if hovered {
		windowPose = ui.Pose{Y: -4, Fade: 1}
		starPose = ui.Pose{}
	}

	displayLabel := model.name
	if clashes[modelLowerName(model)] {
		displayLabel = model.name + " · " + model.provider
	}
	brand := modelBrandOf(model)
	starred := a.isModelStarred(model.id)

	starClicked := false
	row.Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).FillHeight().Padding(0, 4, 0, 8).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(18).Shrink(0).Center().Children(func() {
				buildModelBrandIcon(c, brand, 14, p)
			})
			plumeScrollText(c, key+"-name", displayLabel, 14, 400, p.ink, hovered, reduced)
		})

		if !searchable && a.modelMenuQuery == "" {
			digit := ""
			if shortcut > 0 {
				digit = fmt.Sprintf("%d", shortcut)
			}
			ui.Box(c).Width(13).FillHeight().Shrink(0).Center().Children(func() {
				if digit != "" {
					ui.Text(c, digit).Font("monospace").FontSize(12).TextColor(p.inkFaint)
				}
			})
		}

		// 一格两用：宽度由窗口那几个字决定，星叠在上面，每行右边缘仍在一条线上。
		ui.Box(c).FillHeight().Shrink(0).Padding(0, 12, 0, 10).Justify(ui.Center).Children(func() {
			animatePoseOrInstant(
				ui.Text(c, model.window).Font("monospace").FontSize(12).TextColor(p.inkFaint).IgnoreInput(true),
				windowPose, swapAnim, reduced,
			)

			tip := m.ModelMenuFavoriteTooltip()
			if starred {
				tip = m.ModelMenuUnfavoriteTooltip()
			}
			star := ui.ButtonBase(c.Key(key+"-star")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Radius(p.rSM).
				Padding(0, 12, 0, 0).AlignItems(ui.Center).Justify(ui.End).Cursor(ui.CursorPointer).
				Label(tip + " " + model.name).Tooltip(tip)
			animatePoseOrInstant(star, starPose, swapAnim, reduced)
			if !hovered {
				star.IgnoreInput(true)
			}
			starColor := p.inkFaint
			if starred {
				starColor = p.accent
			} else if star.Hovered() {
				starColor = p.ink
			}
			starIcon := iconStar
			if starred {
				starIcon = iconStarFilled
			}
			star.Children(func() {
				ui.Icon(c, starIcon).Size(12.5, 12.5).TextColor(starColor)
			})
			if star.Clicked() {
				a.toggleModelStar(model.id)
				starClicked = true
			}
		})
	})
	return row.Clicked() && !starClicked
}
