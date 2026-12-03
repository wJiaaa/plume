// sidebar_session_thread.go 实现侧栏后续会话的折叠状态持久化、行首折叠按钮、折起条数胶囊与 L 形连接线。
package main

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
	"plume/internal/session"
)

func (a *app) isParentSessionCollapsed(parentID string) bool {
	return slices.Contains(a.prefs.CollapsedThreads, parentID)
}

func (a *app) toggleParentSessionCollapsed(parentID string) {
	if parentID == "" {
		return
	}
	idx := slices.Index(a.prefs.CollapsedThreads, parentID)
	if idx >= 0 {
		a.prefs.CollapsedThreads = append(a.prefs.CollapsedThreads[:idx], a.prefs.CollapsedThreads[idx+1:]...)
	} else {
		a.prefs.CollapsedThreads = append(a.prefs.CollapsedThreads, parentID)
	}
	a.savePreferences()
}

func (a *app) removeCollapsedThread(ids ...string) {
	if len(ids) == 0 || len(a.prefs.CollapsedThreads) == 0 {
		return
	}
	changed := false
	kept := a.prefs.CollapsedThreads[:0]
	for _, existing := range a.prefs.CollapsedThreads {
		if slices.Contains(ids, existing) {
			changed = true
			continue
		}
		kept = append(kept, existing)
	}
	if !changed {
		return
	}
	a.prefs.CollapsedThreads = kept
	a.savePreferences()
}

func (a *app) expandParentForSession(sessionID string) {
	if sessionID == "" || len(a.prefs.CollapsedThreads) == 0 {
		return
	}
	cur := sessionID
	visited := map[string]bool{cur: true}
	var toExpand []string
	for {
		s, ok := a.findSession(cur)
		if !ok {
			break
		}
		pid := s.ParentID()
		if pid == "" || visited[pid] {
			break
		}
		if slices.Contains(a.prefs.CollapsedThreads, pid) {
			toExpand = append(toExpand, pid)
		}
		visited[pid] = true
		cur = pid
	}
	a.removeCollapsedThread(toExpand...)
}

// drawThreadBranchConnector 在嵌套后续会话行的状态槽前绘制 L 形连接线（左外边距 5px、宽 14px，左下圆角）。
func drawThreadBranchConnector(c *ui.Context, col ui.Color) {
	ui.Box(c).Margin(0, 0, 0, 5).Width(14).Height(32).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
		x0 := r.X + 6.5
		y0 := r.Y + 5
		yMid := r.Y + r.H/2 - 0.5
		x1 := r.X + r.W
		const cornerRadius float32 = 4
		var path ui.Path
		path.MoveTo(x0, y0)
		path.LineTo(x0, yMid-cornerRadius)
		path.QuadTo(x0, yMid, x0+cornerRadius, yMid)
		path.LineTo(x1, yMid)
		painter.StrokePath(&path, 1, col)
	})
}

// buildThreadFoldedBadge 画后续会话折起时的条数胶囊（或有子会话在跑时的 14px 强调色转圈，不带底）。
func (a *app) buildThreadFoldedBadge(c *ui.Context, children []session.Summary, p palette, reduced bool) {
	if len(children) == 0 {
		return
	}
	anyRunning := false
	for _, child := range children {
		if a.isRunning(child.ID) {
			anyRunning = true
			break
		}
	}
	if anyRunning {
		ui.Box(c).Size(14, 16).Shrink(0).Center().Children(func() {
			drawActionSpinner(c, 14, p.accent, reduced)
		})
		return
	}
	ui.Box(c).Height(16).MinWidth(18).Padding(0, 6).Radius(8).Shrink(0).Center().
		Background(p.ink.Alpha(0.10)).Children(func() {
		ui.Text(c, fmt.Sprintf("%d", len(children))).FontSize(12).TextColor(p.inkMuted).SingleLine()
	})
}

// buildThreadFoldButton 画有后续会话的父行行首 20×20（size=xs）折叠箭头按钮，悬停或聚焦时盖在状态槽原位。
func (a *app) buildThreadFoldButton(
	c *ui.Context,
	key, sessionID, title string,
	collapsed, reduced bool,
	p palette,
	onRightClick func(ui.Element),
) (focusVisible, pressed bool) {
	m := locales.In(c.Locale())
	tip := m.SidebarCollapseFollowUps()
	ariaLabel := m.SidebarCollapseFollowUpsOne(title)
	if collapsed {
		tip = m.SidebarExpandFollowUps()
		ariaLabel = m.SidebarExpandFollowUpsOne(title)
	}
	wrap := p.motion(
		ui.Box(c.Key(key+"-wrap")).Absolute().Left(7).Top(6).Size(20, 20).Center(),
		hoverRevealTransition(),
	)
	wrap.Children(func() {
		btn := ui.ButtonBase(c.Key(key)).Size(20, 20).Radius(p.rSM).Center().
			Cursor(ui.CursorPointer).Label(ariaLabel).Tooltip(tip)
		focusVisible = btn.FocusVisible()
		pressed = btn.Pressed()
		bg := ui.Transparent
		fg := p.inkMuted
		if pressed {
			bg = p.elevated
			fg = p.ink
		} else if btn.Hovered() {
			bg = p.cardHover
			fg = p.ink
		}
		p.hover(btn.Background(bg)).TextColor(fg)
		if onRightClick != nil && btn.RightClicked() {
			onRightClick(btn)
		}
		btn.Children(func() {
			pose := ui.Pose{}
			if !collapsed {
				pose.Rotate = 90
			}
			ic := ui.Icon(c.Key(key+"-icon"), iconChevronBold).Size(12, 12).TextColor(fg).Shrink(0)
			animatePoseOrInstant(ic, pose, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, reduced)
		})
		sid := sessionID
		btn.OnClick(func() {
			a.toggleParentSessionCollapsed(sid)
		})
	})
	return focusVisible, pressed
}
