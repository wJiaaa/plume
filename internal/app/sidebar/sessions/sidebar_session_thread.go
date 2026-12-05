// sidebar_session_thread.go 实现侧栏后续会话的折叠状态持久化、行首折叠按钮、折起条数胶囊与 L 形连接线。
package sessions

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state/anim"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) isParentSessionCollapsed(parentID string) bool {
	return slices.Contains(a.Prefs.CollapsedThreads, parentID)
}

func (a *view) toggleParentSessionCollapsed(parentID string) {
	if parentID == "" {
		return
	}
	idx := slices.Index(a.Prefs.CollapsedThreads, parentID)
	if idx >= 0 {
		a.Prefs.CollapsedThreads = append(a.Prefs.CollapsedThreads[:idx], a.Prefs.CollapsedThreads[idx+1:]...)
	} else {
		a.Prefs.CollapsedThreads = append(a.Prefs.CollapsedThreads, parentID)
	}
	a.SavePreferences()
}

func (a *view) removeCollapsedThread(ids ...string) {
	if len(ids) == 0 || len(a.Prefs.CollapsedThreads) == 0 {
		return
	}
	changed := false
	kept := a.Prefs.CollapsedThreads[:0]
	for _, existing := range a.Prefs.CollapsedThreads {
		if slices.Contains(ids, existing) {
			changed = true
			continue
		}
		kept = append(kept, existing)
	}
	if !changed {
		return
	}
	a.Prefs.CollapsedThreads = kept
	a.SavePreferences()
}

func (a *view) expandParentForSession(sessionID string) {
	if sessionID == "" || len(a.Prefs.CollapsedThreads) == 0 {
		return
	}
	cur := sessionID
	visited := map[string]bool{cur: true}
	var toExpand []string
	for {
		s, ok := a.FindSession(cur)
		if !ok {
			break
		}
		pid := s.ParentID()
		if pid == "" || visited[pid] {
			break
		}
		if slices.Contains(a.Prefs.CollapsedThreads, pid) {
			toExpand = append(toExpand, pid)
		}
		visited[pid] = true
		cur = pid
	}
	a.removeCollapsedThread(toExpand...)
}

// drawThreadBranchConnector 在嵌套后续会话行的状态槽前绘制 L 形连接线（左外边距 5px、宽 14px，左下圆角）。
func DrawThreadBranchConnector(c *ui.Context, col ui.Color) {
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

// buildThreadFoldedBadge 画后续会话折起时的状态摘要徽章（waiting > running > failed > done）或条数胶囊。
func (a *view) buildThreadFoldedBadge(c *ui.Context, children []session.Summary, p theme.Palette, reduced bool) {
	if len(children) == 0 {
		return
	}
	m := locales.In(c.Locale())
	mark, activeCount := a.groupActivityOf(children)
	switch mark {
	case GroupMarkApproval:
		a.groupActivityDot(c, m.SidebarGroupApproval(activeCount), p.Warning)
		return
	case GroupMarkRunning:
		tip := m.SidebarGroupRunning(activeCount)
		ui.Box(c).Size(14, 16).Shrink(0).Center().Label(tip).Tooltip(tip).Children(func() {
			anim.DrawActionSpinner(c, 14, p.Accent, reduced)
		})
		return
	case GroupMarkFailed:
		a.groupActivityDot(c, m.SidebarStatusFailedUnread(), p.Danger)
		return
	case GroupMarkDone:
		a.groupActivityDot(c, m.SidebarStatusDoneUnread(), p.Ok)
		return
	}
	ui.Box(c).Height(16).MinWidth(18).Padding(0, 6).Radius(8).Shrink(0).Center().
		Background(p.Ink.Alpha(0.10)).Children(func() {
		ui.Text(c, fmt.Sprintf("%d", len(children))).FontSize(12).TextColor(p.InkMuted).SingleLine()
	})
}

// buildThreadFoldButton 画有后续会话的父行行首 20×20（size=xs）折叠箭头按钮，悬停或聚焦时盖在状态槽原位。
func (a *view) buildThreadFoldButton(
	c *ui.Context,
	key, sessionID, title string,
	collapsed, reduced bool,
	p theme.Palette,
	onRightClick func(ui.Element),
) (focusVisible, pressed bool) {
	m := locales.In(c.Locale())
	tip := m.SidebarCollapseFollowUps()
	ariaLabel := m.SidebarCollapseFollowUpsOne(title)
	if collapsed {
		tip = m.SidebarExpandFollowUps()
		ariaLabel = m.SidebarExpandFollowUpsOne(title)
	}
	wrap := p.Motion(
		ui.Box(c.Key(key+"-wrap")).Absolute().Left(7).Top(6).Size(20, 20).Center(),
		anim.HoverRevealTransition(),
	)
	wrap.Children(func() {
		btn := ui.ButtonBase(c.Key(key)).Size(20, 20).Radius(p.RSM).Center().
			Cursor(ui.CursorPointer).Label(ariaLabel).Tooltip(tip)
		focusVisible = btn.FocusVisible()
		pressed = btn.Pressed()
		bg := ui.Transparent
		fg := p.InkMuted
		if pressed {
			bg = p.Elevated
			fg = p.Ink
		} else if btn.Hovered() {
			bg = p.CardHover
			fg = p.Ink
		}
		p.Hover(btn.Background(bg)).TextColor(fg)
		if onRightClick != nil && btn.RightClicked() {
			onRightClick(btn)
		}
		btn.Children(func() {
			pose := ui.Pose{}
			if !collapsed {
				pose.Rotate = 90
			}
			ic := ui.Icon(c.Key(key+"-icon"), icons.ChevronBold).Size(12, 12).TextColor(fg).Shrink(0)
			anim.AnimatePoseOrInstant(ic, pose, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, reduced)
		})
		sid := sessionID
		btn.OnClick(func() {
			a.toggleParentSessionCollapsed(sid)
		})
	})
	return focusVisible, pressed
}
