// sidebar_session_thread.go 实现侧栏后续会话的折叠状态持久化、行首折叠按钮、折起条数胶囊与 L 形连接线。
package sessions

import (
	"context"
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state"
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

// collectDirectTreeIDs 返回 rootID 及其全部内存已知的直接真子会话 ID（根会话位于首位）。
func (a *view) collectDirectTreeIDs(rootID string) []string {
	if rootID == "" {
		return nil
	}
	ids := []string{rootID}
	seen := map[string]bool{rootID: true}
	for _, s := range a.Sessions {
		if s.ID == "" || seen[s.ID] {
			continue
		}
		if s.ParentSessionID == rootID || (s.IsSubsession() && s.ParentID() == rootID) {
			seen[s.ID] = true
			ids = append(ids, s.ID)
		}
	}
	return ids
}

// cleanupDeletedSessionLocal 在 UI 线程同步停止视图、清空审批与协作运行态、修剪历史并广播删除事件。
func (a *view) cleanupDeletedSessionLocal(cid string) {
	if cid == "" {
		return
	}
	if view := a.Views[cid]; view != nil {
		if a.host.DisposeSessionView != nil {
			a.host.DisposeSessionView(view)
		} else if view.Cancel != nil {
			view.Cancel()
			view.Cancel = nil
		}
		delete(a.Views, cid)
	}
	a.DismissApprovalsForSession(cid)
	a.AgentRuntime.Workflow.CleanupSession(cid, "")
	a.RT.OnSessionDeleted(cid)
	delete(a.Drafts, cid)
	delete(a.Composer.SessionUIStore, cid)
	a.removeCollapsedThread(cid)
	a.setSessionActivity(cid, state.ActivityNone)
	if a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == cid {
		a.CloseSessionMenu()
	}
	if a.Overlays.RevertConfirm != nil && a.Overlays.RevertConfirm.SessionID == cid {
		a.Overlays.RevertConfirm = nil
	}
	a.notifySessionArchivedOrDeleted(cid, true, false)
	a.pruneHistorySession(cid)
}

func (a *view) removeSessionsFromSlice(removed map[string]bool) {
	if len(removed) == 0 {
		return
	}
	filtered := a.Sessions[:0]
	for _, s := range a.Sessions {
		if !removed[s.ID] {
			filtered = append(filtered, s)
		}
	}
	a.Sessions = filtered
}

// applyArchivedLocalForIDs 对归档树中的每个会话结清协作投递/未读来信并广播归档事件，绝不取消活跃轮次。
func (a *view) applyArchivedLocalForIDs(ids []string, wasArchived bool) map[string]bool {
	notified := make(map[string]bool, len(ids))
	for _, cid := range ids {
		if cid == "" || notified[cid] {
			continue
		}
		notified[cid] = true
		a.setSessionActivity(cid, state.ActivityNone)
		if a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == cid {
			a.CloseSessionMenu()
		}
		if a.Overlays.RevertConfirm != nil && a.Overlays.RevertConfirm.SessionID == cid {
			a.Overlays.RevertConfirm = nil
		}
		if !wasArchived {
			a.RT.OnSessionArchived(cid)
		}
		a.notifySessionArchivedOrDeleted(cid, false, wasArchived)
	}
	return notified
}

// persistArchiveWithChildrenAsync 异步持久化归档状态，并补齐仅存在于数据库中的直接子会话来信结清与归档事件。
func (a *view) persistArchiveWithChildrenAsync(id string, archived, wasArchived bool, notified map[string]bool) {
	rt, store := a.RT, a.RT.Store
	run := func(async bool) {
		var extraChildren []string
		if archived && !wasArchived {
			if listed, lErr := store.ListWithChildren(context.Background(), id); lErr == nil {
				for _, s := range listed {
					if !notified[s.ID] {
						rt.OnSessionArchived(s.ID)
						extraChildren = append(extraChildren, s.ID)
					}
				}
			}
		}
		updated, err := store.SetArchived(context.Background(), id, archived)
		apply := func() {
			if err != nil {
				a.ErrorText = err.Error()
				if a.host.ReloadSessions != nil {
					a.host.ReloadSessions()
				}
				return
			}
			a.replaceSessionSummary(updated)
			for _, cid := range extraChildren {
				a.notifySessionArchivedOrDeleted(cid, false, false)
			}
		}
		if async {
			rt.Dispatch(apply)
			return
		}
		apply()
	}
	if !rt.HasDispatch() {
		run(false)
		return
	}
	rt.Spawn(func() { run(true) })
}

// deleteSessionTreeAsync 异步查询全部直接子会话、先结清协作运行态再调用 Store.DeleteTree 并清理全部临时目录。
func (a *view) deleteSessionTreeAsync(id string, initialIDs []string, cleaned map[string]bool) {
	rt, store := a.RT, a.RT.Store
	run := func(async bool) {
		if listed, lErr := store.ListWithChildren(context.Background(), id); lErr == nil {
			for _, s := range listed {
				if !cleaned[s.ID] {
					rt.OnSessionDeleted(s.ID)
				}
			}
		}
		deletedIDs, err := store.DeleteTree(context.Background(), id)
		apply := func() {
			if err != nil {
				a.ErrorText = err.Error()
				if a.host.ReloadSessions != nil {
					a.host.ReloadSessions()
				}
				return
			}
			allIDs := append([]string(nil), initialIDs...)
			extra := map[string]bool{}
			for _, cid := range deletedIDs {
				if !cleaned[cid] {
					cleaned[cid] = true
					extra[cid] = true
					allIDs = append(allIDs, cid)
					a.cleanupDeletedSessionLocal(cid)
				}
			}
			if len(extra) > 0 {
				a.removeSessionsFromSlice(extra)
				a.SyncKeepAwake()
			}
			if a.host.ForgetSessionScratchAsync != nil {
				a.host.ForgetSessionScratchAsync(allIDs...)
			}
			if a.host.GarbageCollectMediaAsync != nil {
				a.host.GarbageCollectMediaAsync()
			}
		}
		if async {
			rt.Dispatch(apply)
			return
		}
		apply()
	}
	if !rt.HasDispatch() {
		run(false)
		return
	}
	rt.Spawn(func() { run(true) })
}
