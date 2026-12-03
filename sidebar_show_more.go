// sidebar_show_more.go 实现项目内会话分页状态（「展开显示（N）」与「收起」）及三种形态的翻页行渲染。
package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

const sidebarSessionPage = 5

func (a *app) projectShownCount(projectID string) int {
	if a.sessionList.shownByProject == nil {
		return sidebarSessionPage
	}
	if n := a.sessionList.shownByProject[projectID]; n > sidebarSessionPage {
		return n
	}
	return sidebarSessionPage
}

func (a *app) expandProjectSessions(projectID string) {
	if a.sessionList.shownByProject == nil {
		a.sessionList.shownByProject = map[string]int{}
	}
	a.sessionList.shownByProject[projectID] = a.projectShownCount(projectID) + sidebarSessionPage
}

func (a *app) collapseProjectSessions(projectID string) {
	if a.sessionList.shownByProject == nil {
		return
	}
	a.sessionList.shownByProject[projectID] = sidebarSessionPage
}

// buildProjectShowMore 对齐旧版 ProjectList.tsx 的 ShowMore：
// 只有文字、不铺底色、悬停字色加深一档；三种形态使用不同 key 避免悬停态串到切换后的按钮上。
func (a *app) buildProjectShowMore(
	c *ui.Context,
	keyPrefix string,
	hidden int,
	canCollapse, reduced bool,
	p palette,
	onShowMore, onCollapse func(),
) {
	if hidden <= 0 && !canCollapse {
		return
	}
	m := locales.In(c.Locale())
	moreText := m.ShowMoreExpand(hidden)
	rollKey := fmt.Sprintf("%d", hidden)
	collapseText := m.CommonCollapse()

	renderMoreContent := func(fg ui.Color) {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(14, 14).Shrink(0).Center().Children(func() {
				ui.Icon(c, iconChevronDown).Size(12, 12).TextColor(fg)
			})
			plumeRollText(c, keyPrefix+"-more-roll", rollKey, moreText, 13, fg, fg, false, reduced)
		})
	}

	if hidden > 0 && !canCollapse {
		btn := ui.ButtonBase(c.Key(keyPrefix+"-more")).FillWidth().Height(32).Padding(0, 8, 0, 10).Radius(p.rBtn).
			Cursor(ui.CursorPointer).Label(moreText)
		fg := p.inkFaint
		if btn.Hovered() {
			fg = p.inkMuted
		}
		p.hover(btn.TextColor(fg))
		btn.Children(func() { renderMoreContent(fg) })
		btn.OnClick(onShowMore)
		return
	}

	if hidden <= 0 {
		btn := ui.ButtonBase(c.Key(keyPrefix+"-collapse")).FillWidth().Height(32).Padding(0, 8, 0, 10).Radius(p.rBtn).
			Cursor(ui.CursorPointer).Label(collapseText)
		fg := p.inkFaint
		if btn.Hovered() {
			fg = p.inkMuted
		}
		p.hover(btn.TextColor(fg))
		btn.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(14, 14).Shrink(0).Center().Children(func() {
					ui.Icon(c, iconChevronUp).Size(12, 12).TextColor(fg)
				})
				ui.Text(c, collapseText).FontSize(13).TextColor(fg).SingleLine().Grow(1).MinWidth(0)
			})
		})
		btn.OnClick(onCollapse)
		return
	}

	ui.Row(c.Key(keyPrefix + "-split")).FillWidth().Height(32).Gap(4).AlignItems(ui.Center).Children(func() {
		moreBtn := ui.ButtonBase(c.Key(keyPrefix+"-split-more")).Grow(1).MinWidth(0).Height(32).Padding(0, 6, 0, 10).Radius(p.rBtn).
			Cursor(ui.CursorPointer).Label(moreText)
		moreFG := p.inkFaint
		if moreBtn.Hovered() {
			moreFG = p.inkMuted
		}
		p.hover(moreBtn.TextColor(moreFG))
		moreBtn.Children(func() { renderMoreContent(moreFG) })
		moreBtn.OnClick(onShowMore)

		colBtn := ui.ButtonBase(c.Key(keyPrefix+"-split-collapse")).Shrink(0).Height(32).Padding(0, 6).Radius(p.rSM).
			Cursor(ui.CursorPointer).Label(collapseText)
		colFG := p.inkFaint
		if colBtn.Hovered() {
			colFG = p.inkMuted
		}
		p.hover(colBtn.TextColor(colFG))
		colBtn.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Icon(c, iconChevronUp).Size(12, 12).TextColor(colFG)
				ui.Text(c, collapseText).FontSize(13).TextColor(colFG).SingleLine()
			})
		})
		colBtn.OnClick(onCollapse)
	})
}
