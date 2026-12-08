// sidebar_show_more.go 实现项目内会话分页状态（「展开显示（N）」与「收起」）及三种形态的翻页行渲染。
package projects

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const sidebarSessionPage = 5

func (a *view) projectShownCount(projectID string) int {
	if a.SessionList.ShownByProject == nil {
		return sidebarSessionPage
	}
	if n := a.SessionList.ShownByProject[projectID]; n > sidebarSessionPage {
		return n
	}
	return sidebarSessionPage
}

func (a *view) expandProjectSessions(projectID string) {
	if a.SessionList.ShownByProject == nil {
		a.SessionList.ShownByProject = map[string]int{}
	}
	a.SessionList.ShownByProject[projectID] = a.projectShownCount(projectID) + sidebarSessionPage
	a.Signals.Notify(kit.DomainSidebar)
}

func (a *view) collapseProjectSessions(projectID string) {
	if a.SessionList.ShownByProject == nil {
		return
	}
	a.SessionList.ShownByProject[projectID] = sidebarSessionPage
	a.Signals.Notify(kit.DomainSidebar)
}

// buildProjectShowMore 对齐旧版 ProjectList.tsx 的 ShowMore：
// 只有文字、不铺底色、悬停字色加深一档；三种形态使用不同 key 避免悬停态串到切换后的按钮上。
func (a *view) buildProjectShowMore(
	keyPrefix string,
	hidden int,
	canCollapse, reduced bool,
	p theme.Palette,
	onShowMore, onCollapse func(),
) {
	if hidden <= 0 && !canCollapse {
		return
	}
	m := locales.In(ui.Current().Locale())
	moreText := m.ShowMoreExpand(hidden)
	rollKey := fmt.Sprintf("%d", hidden)
	collapseText := m.CommonCollapse()

	renderMoreContent := func(hovered *ui.Signal[bool]) {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
				ui.Icon(icons.ChevronDown).Style(s.Width(12), s.Height(12))
			})
			ui.Dynamic(func() {
				fg := p.InkFaint
				if hovered.Get() {
					fg = p.InkMuted
				}
				anim.PlumeRollText(keyPrefix+"-more-roll", rollKey, moreText, 13, fg, fg, false, reduced)
			})
		})
	}

	if hidden > 0 && !canCollapse {
		hov := ui.NewSignal(false)
		btn := ui.ButtonBase().Key(keyPrefix+"-more").Style(
			s.Width(s.Fill), s.Height(32), s.Padding(0, 8, 0, 10), s.Radius(p.RBtn),
			s.Cursor(s.CursorPointer), s.TextColor(p.InkFaint), s.Hover(s.TextColor(p.InkMuted)),
			theme.HoverAttr(p.Animating),
		).Label(moreText)
		btn.OnHover(func(in bool) { hov.Set(in) })
		btn.Children(func() { renderMoreContent(hov) })
		btn.OnClick(onShowMore)
		return
	}

	if hidden <= 0 {
		btn := ui.ButtonBase().Key(keyPrefix+"-collapse").Style(
			s.Width(s.Fill), s.Height(32), s.Padding(0, 8, 0, 10), s.Radius(p.RBtn),
			s.Cursor(s.CursorPointer), s.TextColor(p.InkFaint), s.Hover(s.TextColor(p.InkMuted)),
			theme.HoverAttr(p.Animating),
		).Label(collapseText)
		btn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
					ui.Icon(icons.ChevronUp).Style(s.Width(12), s.Height(12))
				})
				ui.Text(collapseText).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			})
		})
		btn.OnClick(onCollapse)
		return
	}

	ui.Row().Key(keyPrefix+"-split").Style(s.Width(s.Fill), s.Height(32), s.Gap(4), s.Align(s.Center)).Children(func() {
		hov := ui.NewSignal(false)
		moreBtn := ui.ButtonBase().Key(keyPrefix+"-split-more").Style(
			s.Grow(1), s.MinWidth(0), s.Height(32), s.Padding(0, 6, 0, 10), s.Radius(p.RBtn),
			s.Cursor(s.CursorPointer), s.TextColor(p.InkFaint), s.Hover(s.TextColor(p.InkMuted)),
			theme.HoverAttr(p.Animating),
		).Label(moreText)
		moreBtn.OnHover(func(in bool) { hov.Set(in) })
		moreBtn.Children(func() { renderMoreContent(hov) })
		moreBtn.OnClick(onShowMore)

		colBtn := ui.ButtonBase().Key(keyPrefix+"-split-collapse").Style(
			s.NoShrink(true), s.Height(32), s.Padding(0, 6), s.Radius(p.RSM),
			s.Cursor(s.CursorPointer), s.TextColor(p.InkFaint), s.Hover(s.TextColor(p.InkMuted)),
			theme.HoverAttr(p.Animating),
		).Label(collapseText)
		colBtn.Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				ui.Icon(icons.ChevronUp).Style(s.Width(12), s.Height(12))
				ui.Text(collapseText).Style(s.FontSize(13), s.SingleLine(true))
			})
		})
		colBtn.OnClick(onCollapse)
	})
}
