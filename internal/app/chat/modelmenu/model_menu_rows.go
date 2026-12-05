// model_menu_rows.go 渲染模型菜单分组标题与单条可选/可收藏模型行。
package modelmenu

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildModelSectionHead 对齐 Plume SectionHead：收藏列表是一行带实心星的小标题；供应商的标题也是它的折叠开关，
// 折起来时数量仍然显示，只有箭头会动。显式高度保证虚拟列表行偏移计算精确无抖动。
func (a *view) buildModelSectionHead(c *ui.Context, section modelMenuSection, folded bool, rowRadius float32, p theme.Palette) {
	count := fmt.Sprintf("%d", len(section.models))
	if !section.foldable {
		ui.Row(c).FillWidth().Height(modelMenuFavHeadHeight).Padding(2, 8, 0, 8).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icons.StarFilled).Size(10, 10).TextColor(p.InkFaint).Shrink(0)
			ui.Text(c, section.title).FontSize(12).TextColor(p.InkFaint)
			ui.Text(c, count).FontSize(12).TextColor(p.InkFaint.Alpha(0.7)).FontFeatures("tnum")
		})
		return
	}

	head := ui.ButtonBase(c.Key("model-section-"+section.key)).FillWidth().Height(modelMenuSectionHeadHeight).Padding(0, 8).Gap(6).Radius(rowRadius).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Expanded(!folded)
	color := p.InkFaint
	background := ui.Transparent
	if head.Hovered() {
		color = p.InkMuted
		background = p.CardHover
	}
	reduced := a.ReduceMotion(c)
	color = p.AnimateColor(head, "color", color, anim.HoverFadeAnimation())
	p.Hover(head.Background(background))
	head.Children(func() {
		anim.RotatingChevron(c, !folded, 11, color, 0, reduced)
		ui.Text(c, section.title).FontSize(12).TextColor(color).SingleLine().Grow(1).MinWidth(0)
		ui.Text(c, count).FontSize(12).TextColor(color).FontFeatures("tnum").Shrink(0)
	})
	if head.Clicked() {
		if a.Overlays.ModelMenuCollapsed == nil {
			a.Overlays.ModelMenuCollapsed = map[string]bool{}
		}
		a.Overlays.ModelMenuCollapsed[section.key] = !folded
	}
}

// buildModelMenuRow 对齐 Plume ModelItem + models.css：28px 一行，厂商标 · 名字（渐隐+悬停滚读）· 可选数字 · 上下文/收藏星。
// 返回这一行有没有被选中（点在星上不算）。
func (a *view) buildModelMenuRow(
	c *ui.Context,
	sectionKey string,
	modelIndex int,
	selectedIdx int,
	flatIdx int,
	activeIdx int,
	topGap float32,
	searchable bool,
	pointerMoved bool,
	clashes map[string]bool,
	shortcut int,
	rowRadius float32,
	p theme.Palette,
) bool {
	m := locales.In(c.Locale())
	model := a.Models[modelIndex]
	selected := selectedIdx == modelIndex
	key := fmt.Sprintf("model-row-%s-%d", sectionKey, modelIndex)

	row := ui.Row(c.Key(key)).FillWidth().Height(modelMenuRowHeight).Radius(rowRadius).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if topGap > 0 {
		row.Margin(topGap, 0, 0, 0)
	}
	hovered := row.Hovered()
	if pointerMoved && hovered {
		if a.Overlays.ModelMenuActive != flatIdx {
			a.Overlays.ModelMenuActive = flatIdx
			c.Invalidate()
		}
		a.Overlays.ModelMenuKeyed = false
		activeIdx = flatIdx
	}
	isActive := (searchable || a.Overlays.ModelMenuKeyed) && flatIdx == activeIdx

	background := ui.Transparent
	if searchable || a.Overlays.ModelMenuKeyed {
		switch {
		case selected && isActive:
			background = p.Accent.Alpha(0.20)
		case selected:
			background = p.Accent.Alpha(0.12)
		case isActive:
			background = p.CardHover
		}
	} else {
		switch {
		case selected && hovered:
			background = p.Accent.Alpha(0.20)
		case selected:
			background = p.Accent.Alpha(0.12)
		case hovered:
			background = p.CardHover
		}
	}

	p.Hover(row.Background(background))
	reduced := a.ReduceMotion(c)
	// 悬停时上下文窗口往上淡出、收藏星从下面浮进来；用姿态做，只重绘。
	swapAnim := anim.HoverFadeAnimation()
	windowPose := ui.Pose{}
	starPose := ui.Pose{Y: 4, Fade: 1}
	if hovered {
		windowPose = ui.Pose{Y: -4, Fade: 1}
		starPose = ui.Pose{}
	}

	displayLabel := model.Name
	if clashes[modelLowerName(model)] {
		displayLabel = model.Name + " · " + model.Provider
	}
	brand := modelBrandOf(model)
	starred := a.IsModelStarred(model.Id)

	starClicked := false
	row.Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).FillHeight().Padding(0, 4, 0, 8).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(18).Shrink(0).Center().Children(func() {
				kit.BuildModelBrandIcon(c, brand, 14, p)
			})
			anim.PlumeScrollText(c, key+"-name", displayLabel, 14, 400, p.Ink, hovered, reduced)
		})

		if !searchable && a.Overlays.ModelMenuQuery == "" {
			digit := ""
			if shortcut > 0 {
				digit = fmt.Sprintf("%d", shortcut)
			}
			ui.Box(c).Width(13).FillHeight().Shrink(0).Center().Children(func() {
				if digit != "" {
					ui.Text(c, digit).Font("monospace").FontSize(12).TextColor(p.InkFaint)
				}
			})
		}

		// 一格两用：宽度由窗口那几个字决定，星叠在上面，每行右边缘仍在一条线上。
		ui.Box(c).FillHeight().Shrink(0).Padding(0, 12, 0, 10).Justify(ui.Center).Children(func() {
			anim.AnimatePoseOrInstant(
				ui.Text(c, model.Window).Font("monospace").FontSize(12).TextColor(p.InkFaint).IgnoreInput(true),
				windowPose, swapAnim, reduced,
			)

			tip := m.ModelMenuFavoriteTooltip()
			if starred {
				tip = m.ModelMenuUnfavoriteTooltip()
			}
			star := ui.ButtonBase(c.Key(key+"-star")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Radius(p.RSM).
				Padding(0, 12, 0, 0).AlignItems(ui.Center).Justify(ui.End).Cursor(ui.CursorPointer).
				Label(tip + " " + model.Name).Tooltip(tip)
			anim.AnimatePoseOrInstant(star, starPose, swapAnim, reduced)
			if !hovered {
				star.IgnoreInput(true)
			}
			starColor := p.InkFaint
			if starred {
				starColor = p.Accent
			} else if star.Hovered() {
				starColor = p.Ink
			}
			starIcon := icons.Star
			if starred {
				starIcon = icons.StarFilled
			}
			star.Children(func() {
				ui.Icon(c, starIcon).Size(12.5, 12.5).TextColor(starColor)
			})
			if star.Clicked() {
				a.toggleModelStar(model.Id)
				starClicked = true
			}
		})
	})
	return row.Clicked() && !starClicked
}
