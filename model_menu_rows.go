// 模型选择器列表渲染：左侧厂商过滤栏、供应商折叠标题与单模型行。
package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// buildModelRail 对齐 Plume ModelRail：左侧一列厂商筛选标（全部、可选收藏、分隔线、各厂商标），隐藏滚动条仍支持滚轮。
func (a *app) buildModelRail(c *ui.Context, houses []modelBrand, hasStarred bool, view modelRailPick, p palette) {
	ui.Box(c.Key("model-rail-aside")).Shrink(0).FillHeight().BorderWidth(0, 1, 0, 0).BorderColor(p.lineFloat).Children(func() {
		ui.Scroll(c.Key("model-rail-scroll")).FillHeight().Scrollbars(false).Children(func() {
			ui.Column(c).Padding(6).Gap(2).AlignItems(ui.Center).Children(func() {
				a.buildModelRailButton(c, "rail-all", "全部模型", view == railPickAll, p, func(fg ui.Color) {
					ui.Icon(c, iconGrid2x2).Size(15, 15).TextColor(fg)
				}, func() {
					a.modelMenuPick = railPickAll
				})
				if hasStarred {
					a.buildModelRailButton(c, "rail-fav", "收藏", view == railPickFavourites, p, func(fg ui.Color) {
						ui.Icon(c, iconStar).Size(15, 15).TextColor(fg)
					}, func() {
						a.modelMenuPick = railPickFavourites
					})
				}
				// 分隔线：my-1 h-px w-5 shrink-0 bg-line-float
				ui.Box(c).Margin(4, 0).Size(20, 1).Shrink(0).Background(p.lineFloat)

				for _, house := range houses {
					h := house
					a.buildModelRailButton(c, "rail-"+string(h), brandDisplayName(h), view == modelRailPick(h), p, func(_ ui.Color) {
						buildModelBrandIcon(c, h, 16, p)
					}, func() {
						a.modelMenuPick = modelRailPick(h)
					})
				}
			})
		})
	})
}

func (a *app) buildModelRailButton(c *ui.Context, key, label string, active bool, p palette, icon func(fg ui.Color), onPress func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(26, 26).Radius(p.rBtn).Center().
		Cursor(ui.CursorPointer).Label(label).Tooltip(label)
	bg := ui.Transparent
	fg := p.inkFaint
	if active {
		bg = p.cardHover
		fg = p.ink
	} else if btn.Hovered() {
		bg = p.cardHover
		fg = p.ink
	}
	p.hover(btn.Background(bg))
	fg = p.animateColor(btn, "fg", fg, hoverFadeAnimation(a.reduceMotion(c)))
	btn.Children(func() {
		icon(fg)
	})
	if btn.Clicked() {
		onPress()
		a.modelMenuActive = 0
		a.modelMenuScroll.Y = 0
		a.modelSearchHandle.Focus(c)
	}
}

// buildModelSectionHead 对齐 Plume SectionHead：收藏列表是一行带实心星的小标题；供应商的标题也是它的折叠开关，
// 折起来时数量仍然显示，只有箭头会动。
func (a *app) buildModelSectionHead(c *ui.Context, section modelMenuSection, folded bool, rowRadius float32, p palette) {
	count := fmt.Sprintf("%d", len(section.models))
	if !section.foldable {
		ui.Row(c).FillWidth().Padding(6, 8, 4, 8).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconStarFilled).Size(10, 10).TextColor(p.inkFaint).Shrink(0)
			ui.Text(c, section.title).FontSize(12).TextColor(p.inkFaint)
			ui.Text(c, count).FontSize(12).TextColor(p.inkFaint.Alpha(0.7)).FontFeatures("tnum")
		})
		return
	}

	head := ui.ButtonBase(c.Key("model-section-"+section.key)).FillWidth().Padding(4, 8).Gap(6).Radius(rowRadius).
		AlignItems(ui.Center).Cursor(ui.CursorPointer)
	color := p.inkFaint
	background := ui.Transparent
	if head.Hovered() {
		color = p.inkMuted
		background = p.cardHover
	}
	reduced := a.reduceMotion(c)
	color = p.animateColor(head, "color", color, hoverFadeAnimation(reduced))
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
	searchable bool,
	pointerMoved bool,
	clashes map[string]bool,
	shortcut int,
	rowRadius float32,
	p palette,
) bool {
	model := a.models[modelIndex]
	selected := a.modelIdx == modelIndex
	key := fmt.Sprintf("model-row-%s-%d", sectionKey, modelIndex)

	row := ui.Row(c.Key(key)).FillWidth().Height(modelMenuRowHeight).Radius(rowRadius).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	hovered := row.Hovered()
	if searchable && pointerMoved && hovered {
		a.modelMenuActive = flatIdx
		activeIdx = flatIdx
	}
	isActive := searchable && flatIdx == activeIdx
	if searchable && a.modelMenuKeyed && isActive {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
		a.modelMenuKeyed = false
	}

	background := ui.Transparent
	if searchable {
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
	swapAnim := hoverFadeAnimation(reduced)
	windowPose := ui.Pose{}
	starPose := ui.Pose{Y: 4, Fade: 1}
	if hovered {
		windowPose = ui.Pose{Y: -4, Fade: 1}
		starPose = ui.Pose{}
	}

	displayLabel := model.name
	if clashes[strings.ToLower(strings.TrimSpace(model.name))] {
		displayLabel = model.name + " · " + model.provider
	}
	brand := brandOfModel(model.modelID, model.name)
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
			ui.Text(c, model.window).Font("monospace").FontSize(12).TextColor(p.inkFaint).
				AnimatePose(windowPose, swapAnim).IgnoreInput(true)

			tip := "收藏"
			if starred {
				tip = "取消收藏"
			}
			star := ui.ButtonBase(c.Key(key+"-star")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Radius(p.rSM).
				Padding(0, 12, 0, 0).AlignItems(ui.Center).Justify(ui.End).Cursor(ui.CursorPointer).
				Label(tip+" "+model.name).Tooltip(tip).
				AnimatePose(starPose, swapAnim)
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
