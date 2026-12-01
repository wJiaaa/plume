package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/session"
)

// 会话列表分组、活动记号、操作动作与浮层（会话菜单、重命名、删除确认），
// 对齐旧 Plume 的 grouping.ts、activity.ts、SessionMenu.tsx、Dialog.tsx、Confirm.tsx。

type sessionActivity string

const (
	activityNone   sessionActivity = ""
	activityDone   sessionActivity = "done"
	activityFailed sessionActivity = "failed"
)

type groupActivityMark string

const (
	groupMarkNone    groupActivityMark = ""
	groupMarkRunning groupActivityMark = "running"
	groupMarkFailed  groupActivityMark = "failed"
	groupMarkDone    groupActivityMark = "done"
)

const (
	sectionKeyPinned = "§pinned"
	sectionKeyRecent = "§recent"

	sessionMenuWidth                 = popoverWidthCompact    // MENU_WIDTH.compact
	sessionMenuInset                 = popoverMenuInset       // --plume-menu-inset
	sessionMenuRowHeight             = popoverMenuRowH        // --plume-menu-row
	sessionRenameDialogW     float32 = 420                    // RENAME_DIALOG_WIDTH
	sessionDeleteDialogW     float32 = 400                    // CONFIRM_WIDTH
	sessionTimeRefreshStep           = 30 * time.Second       // TimeAgo TICK_MS
	sessionSubmenuLeaveDelay         = 160 * time.Millisecond // 对齐旧 Plume SessionMenu.tsx：离开后留 160ms 宽限，斜移进子菜单不误关
)

type sessionMenuState struct {
	sessionID         string
	fromPoint         bool
	belowAnchor       bool
	point             ui.Point
	moveAnchorHandle  ui.Handle
	moveLeaveAt       time.Time
	movePointerInside bool
	moveRowWasHovered bool
}

type sessionRenameState struct {
	sessionID string
	draft     string
	saving    bool
	errText   string
	input     ui.Handle
}

type sessionDeleteState struct {
	sessionID string
	title     string
	messages  int
}

type sessionListState struct {
	activity      map[string]sessionActivity
	menu          *sessionMenuState
	rename        *sessionRenameState
	confirmDelete *sessionDeleteState
}

func newSessionListState() sessionListState {
	return sessionListState{
		activity: map[string]sessionActivity{},
	}
}

func (a *app) hasSessionDialog() bool {
	return a.sessionList.rename != nil || a.sessionList.confirmDelete != nil
}

func (a *app) hasSessionOverlay() bool {
	return a.sessionList.menu != nil || a.hasSessionDialog()
}

func (a *app) findSession(id string) (session.Summary, bool) {
	for _, s := range a.sessions {
		if s.ID == id {
			return s, true
		}
	}
	return session.Summary{}, false
}

func (a *app) sessionActivity(id string) sessionActivity {
	if a.sessionList.activity == nil {
		return activityNone
	}
	return a.sessionList.activity[id]
}

func (a *app) setSessionActivity(id string, mark sessionActivity) {
	if id == "" {
		return
	}
	if a.sessionList.activity == nil {
		a.sessionList.activity = map[string]sessionActivity{}
	}
	if mark == activityNone {
		delete(a.sessionList.activity, id)
		return
	}
	a.sessionList.activity[id] = mark
}

// markSessionViewed 在用户主动打开某个会话时清除未查看记号与手动未读标记（对齐旧 Plume sessions.ts:select）。
func (a *app) markSessionViewed(id string) {
	if id == "" {
		return
	}
	a.setSessionActivity(id, activityNone)
	if s, ok := a.findSession(id); ok && s.Unread {
		a.setSessionUnread(id, false)
	}
}

func (a *app) isSectionCollapsed(key string) bool {
	return slices.Contains(a.prefs.CollapsedSections, key)
}

func (a *app) toggleSectionCollapsed(key string) {
	idx := slices.Index(a.prefs.CollapsedSections, key)
	if idx >= 0 {
		a.prefs.CollapsedSections = append(a.prefs.CollapsedSections[:idx], a.prefs.CollapsedSections[idx+1:]...)
	} else {
		a.prefs.CollapsedSections = append(a.prefs.CollapsedSections, key)
	}
	a.savePreferences()
}

// groupedSidebarSessions 把未归档会话分成「置顶」、各「项目」分组和未归属项目的「聊天」三段，各自按最近更新倒序排。
func (a *app) groupedSidebarSessions() (pinned []session.Summary, byProject map[string][]session.Summary, loose []session.Summary) {
	validProjects := make(map[string]bool, len(a.projects))
	for _, proj := range a.projects {
		validProjects[proj.ID] = true
	}
	byProject = make(map[string][]session.Summary, len(a.projects))
	for _, s := range a.sessions {
		if s.Archived {
			continue
		}
		if s.Pinned {
			pinned = append(pinned, s)
			continue
		}
		if s.ProjectID != "" && validProjects[s.ProjectID] {
			byProject[s.ProjectID] = append(byProject[s.ProjectID], s)
			continue
		}
		loose = append(loose, s)
	}
	sort.SliceStable(pinned, func(i, j int) bool { return pinned[i].UpdatedAt > pinned[j].UpdatedAt })
	for pid := range byProject {
		list := byProject[pid]
		sort.SliceStable(list, func(i, j int) bool { return list[i].UpdatedAt > list[j].UpdatedAt })
		byProject[pid] = list
	}
	sort.SliceStable(loose, func(i, j int) bool { return loose[i].UpdatedAt > loose[j].UpdatedAt })
	return pinned, byProject, loose
}

// groupActivityOf 计算折叠分组标题右侧的状态摘要，次序对齐 activity.ts：在跑 > 失败 > 完成 > 无。
func (a *app) groupActivityOf(sessions []session.Summary) (mark groupActivityMark, runningCount int) {
	hasFailed := false
	hasDone := false
	for _, s := range sessions {
		if a.isRunning(s.ID) {
			runningCount++
		}
		switch a.sessionActivity(s.ID) {
		case activityFailed:
			hasFailed = true
		case activityDone:
			hasDone = true
		}
	}
	switch {
	case runningCount > 0:
		return groupMarkRunning, runningCount
	case hasFailed:
		return groupMarkFailed, 0
	case hasDone:
		return groupMarkDone, 0
	default:
		return groupMarkNone, 0
	}
}

func (a *app) replaceSessionSummary(updated session.Summary) {
	for i := range a.sessions {
		if a.sessions[i].ID == updated.ID {
			a.sessions[i] = updated
			return
		}
	}
}

func (a *app) closeSessionMenu() {
	a.sessionList.menu = nil
	a.sessionMoveSubmenu = false
}

func (a *app) openSessionMenuAtAnchor(sessionID string) {
	a.closeTransientPopovers()
	a.sessionList.menu = &sessionMenuState{
		sessionID: sessionID,
	}
}

func (a *app) openSessionMenuBelowAnchor(sessionID string) {
	a.closeTransientPopovers()
	a.sessionList.menu = &sessionMenuState{
		sessionID:   sessionID,
		belowAnchor: true,
	}
}

func (a *app) openSessionMenuAtPoint(sessionID string, pt ui.Point) {
	a.closeTransientPopovers()
	a.sessionList.menu = &sessionMenuState{
		sessionID: sessionID,
		fromPoint: true,
		point:     pt,
	}
}

func (a *app) openSessionRename(c *ui.Context, s session.Summary) {
	a.closeSessionMenu()
	state := &sessionRenameState{
		sessionID: s.ID,
		draft:     s.Title,
	}
	a.sessionList.rename = state
	state.input.SelectAll(c)
}

func (a *app) openSessionDeleteConfirm(s session.Summary) {
	a.closeSessionMenu()
	title := s.Title
	if title == "" {
		title = "新会话"
	}
	count := s.MessageCount
	if view := a.views[s.ID]; view != nil && len(view.messages) > count {
		count = len(view.messages)
	}
	a.sessionList.confirmDelete = &sessionDeleteState{
		sessionID: s.ID,
		title:     title,
		messages:  count,
	}
}

func (a *app) setSessionPinned(id string, pinned bool) {
	for i := range a.sessions {
		if a.sessions[i].ID == id {
			a.sessions[i].Pinned = pinned
			break
		}
	}
	if a.store == nil {
		return
	}
	store, update := a.store, a.update
	go func() {
		updated, err := store.SetPinned(context.Background(), id, pinned)
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				a.reloadSessions()
				return
			}
			a.replaceSessionSummary(updated)
		})
	}()
}

func (a *app) setSessionUnread(id string, unread bool) {
	for i := range a.sessions {
		if a.sessions[i].ID == id {
			a.sessions[i].Unread = unread
			break
		}
	}
	if a.store == nil {
		return
	}
	store, update := a.store, a.update
	go func() {
		updated, err := store.SetUnread(context.Background(), id, unread)
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				a.reloadSessions()
				return
			}
			a.replaceSessionSummary(updated)
		})
	}()
}

func (a *app) setSessionArchived(id string, archived bool) {
	wasArchived := false
	for i := range a.sessions {
		if a.sessions[i].ID == id {
			wasArchived = a.sessions[i].Archived
			a.sessions[i].Archived = archived
			break
		}
	}
	if archived {
		if view := a.views[id]; view != nil && view.cancel != nil {
			view.cancel()
		}
		a.syncKeepAwake()
		a.setSessionActivity(id, activityNone)
		if a.sessionList.menu != nil && a.sessionList.menu.sessionID == id {
			a.closeSessionMenu()
		}
		// 刚从未归档变成归档且正停在它上面：切回新对话（对齐旧 Plume sessions.ts）。
		if !wasArchived && a.currentID == id {
			a.currentID = ""
			a.welcomeShown++
			if a.historyIdx >= 0 && a.historyIdx < len(a.history) && a.history[a.historyIdx] == id {
				a.history[a.historyIdx] = ""
			}
		}
	}
	if a.store == nil {
		return
	}
	store, update := a.store, a.update
	go func() {
		updated, err := store.SetArchived(context.Background(), id, archived)
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				a.reloadSessions()
				return
			}
			a.replaceSessionSummary(updated)
		})
	}()
}

func (a *app) submitSessionRename() {
	st := a.sessionList.rename
	if st == nil || st.saving {
		return
	}
	trimmed := strings.TrimSpace(st.draft)
	if trimmed == "" {
		return
	}
	id := st.sessionID
	if a.store == nil {
		for i := range a.sessions {
			if a.sessions[i].ID == id {
				a.sessions[i].Title = trimmed
				a.sessions[i].TitleEdited = true
				break
			}
		}
		a.sessionList.rename = nil
		return
	}
	st.saving = true
	st.errText = ""
	store, update := a.store, a.update
	go func() {
		updated, err := store.Rename(context.Background(), id, trimmed)
		update(func() {
			if err != nil {
				if a.sessionList.rename == st {
					st.saving = false
					st.errText = err.Error()
				}
				return
			}
			a.replaceSessionSummary(updated)
			if a.sessionList.rename == st {
				a.sessionList.rename = nil
			}
		})
	}()
}

func (a *app) deleteSession(id string) {
	if view := a.views[id]; view != nil {
		if view.cancel != nil {
			view.cancel()
		}
		delete(a.views, id)
	}
	delete(a.drafts, id)
	a.syncKeepAwake()
	a.setSessionActivity(id, activityNone)
	if a.sessionList.menu != nil && a.sessionList.menu.sessionID == id {
		a.closeSessionMenu()
	}

	filtered := a.sessions[:0]
	for _, s := range a.sessions {
		if s.ID != id {
			filtered = append(filtered, s)
		}
	}
	a.sessions = filtered

	a.pruneHistorySession(id)
	if a.currentID == id {
		a.currentID = ""
		a.welcomeShown++
		if len(a.history) == 0 || a.history[a.historyIdx] != "" {
			if a.historyIdx < len(a.history)-1 {
				a.history = a.history[:a.historyIdx+1]
			}
			a.history = append(a.history, "")
			a.historyIdx = len(a.history) - 1
		}
	}

	if a.store == nil {
		return
	}
	store, update := a.store, a.update
	go func() {
		err := store.Delete(context.Background(), id)
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				a.reloadSessions()
			}
		})
	}()
}

func (a *app) pruneHistorySession(deletedID string) {
	cleaned := make([]string, 0, len(a.history))
	newIdx := 0
	for i, id := range a.history {
		if id == deletedID {
			continue
		}
		if len(cleaned) > 0 && cleaned[len(cleaned)-1] == id {
			if i <= a.historyIdx {
				newIdx = len(cleaned) - 1
			}
			continue
		}
		cleaned = append(cleaned, id)
		if i <= a.historyIdx {
			newIdx = len(cleaned) - 1
		}
	}
	if len(cleaned) == 0 {
		cleaned = []string{""}
		newIdx = 0
	}
	a.history = cleaned
	a.historyIdx = min(max(0, newIdx), len(cleaned)-1)
}

func (a *app) historyStepTarget(delta int) (idx int, ok bool) {
	if delta == 0 {
		return 0, false
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	for i := a.historyIdx + step; i >= 0 && i < len(a.history); i += step {
		id := a.history[i]
		if id == "" {
			return i, true
		}
		if _, exists := a.findSession(id); exists {
			return i, true
		}
	}
	return 0, false
}

func (a *app) canStepHistory(delta int) bool {
	_, ok := a.historyStepTarget(delta)
	return ok
}

// buildSessionMenu 画对齐旧 Plume SessionMenu.tsx + Popover.tsx 的 190px 动作菜单。
func (a *app) buildSessionMenu(c *ui.Context, p palette) {
	menu := a.sessionList.menu
	if menu == nil {
		return
	}
	summary, ok := a.findSession(menu.sessionID)
	if !ok {
		a.closeSessionMenu()
		return
	}

	hasMoveSubmenu := !summary.Archived && len(a.projects) > 0
	if !hasMoveSubmenu {
		a.sessionMoveSubmenu = false
		menu.moveLeaveAt = time.Time{}
		menu.movePointerInside = false
		menu.moveRowWasHovered = false
	} else if a.sessionMoveSubmenu && !menu.moveLeaveAt.IsZero() && c.Now().Sub(menu.moveLeaveAt) >= sessionSubmenuLeaveDelay {
		a.sessionMoveSubmenu = false
		menu.moveLeaveAt = time.Time{}
		menu.movePointerInside = false
	}

	spec := popoverSpec{
		key:       "session-menu-" + summary.ID,
		placement: popoverRight,
		align:     popoverAlignStart,
		width:     sessionMenuWidth,
		role:      ui.RoleMenu,
		label:     "会话选项",
		onClose:   func() { a.closeSessionMenu() },
	}
	switch {
	case menu.fromPoint:
		spec.fromPoint = true
		spec.point = menu.point
		spec.placement = popoverBottom
	case menu.belowAnchor:
		spec.anchorHandle = a.chatTitleMenuHandle
		spec.placement = popoverBottom
	default:
		spec.anchorHandle = a.sessionMenuAnchorHandle
	}

	var parentCardHovered bool
	prevOnCard := spec.onCard
	spec.onCard = func(card ui.Element) {
		parentCardHovered = card.Hovered()
		if prevOnCard != nil {
			prevOnCard(card)
		}
	}

	var moveRowHovered bool
	rowRadius := popoverRowRadius(p)
	spec.body = func(_ ui.Element) {
		if !summary.Archived {
			pinIcon, pinLabel := iconPin, "置顶"
			if summary.Pinned {
				pinIcon, pinLabel = iconPinOff, "取消置顶"
			}
			a.sessionMenuItem(c, "smenu-pin", pinIcon, pinLabel, false, rowRadius, p, func() {
				a.closeSessionMenu()
				a.setSessionPinned(summary.ID, !summary.Pinned)
			})
		}
		a.sessionMenuItem(c, "smenu-rename", iconPencil, "重命名", false, rowRadius, p, func() {
			a.openSessionRename(c, summary)
		})
		archiveIcon, archiveLabel := iconArchive, "归档"
		if summary.Archived {
			archiveIcon, archiveLabel = iconArchiveRestore, "取消归档"
		}
		a.sessionMenuItem(c, "smenu-archive", archiveIcon, archiveLabel, false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.setSessionArchived(summary.ID, !summary.Archived)
		})
		if !summary.Archived {
			readIcon, readLabel := iconMail, "标记为未读"
			if summary.Unread {
				readIcon, readLabel = iconMailOpen, "标记为已读"
			}
			a.sessionMenuItem(c, "smenu-unread", readIcon, readLabel, false, rowRadius, p, func() {
				a.closeSessionMenu()
				a.setSessionUnread(summary.ID, !summary.Unread)
			})
			if hasMoveSubmenu {
				moveBtn := a.sessionMenuItemEx(c, "smenu-move-toggle", iconFolderInput, "移到项目", rowRadius, p, sessionMenuItemOptions{
					active:        a.sessionMoveSubmenu,
					trailingIcon:  iconChevron,
					trailingSize:  13,
					trailingColor: p.inkFaint,
					anchor:        &menu.moveAnchorHandle,
				}, func() {
					a.sessionMoveSubmenu = true
					menu.moveLeaveAt = time.Time{}
					menu.movePointerInside = moveRowHovered
				})
				moveRowHovered = moveBtn.Hovered()
				if moveRowHovered {
					if !menu.moveRowWasHovered {
						a.sessionMoveSubmenu = true
					}
					if a.sessionMoveSubmenu {
						menu.moveLeaveAt = time.Time{}
						menu.movePointerInside = true
					}
				}
				menu.moveRowWasHovered = moveRowHovered
			}
		}

		a.sessionMenuSeparator(c, p)
		a.sessionMenuItem(c, "smenu-export-md", iconFileText, "导出为 Markdown", false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.exportSessionMarkdown(summary.ID)
		})
		a.sessionMenuItem(c, "smenu-export-db", iconDownload, "导出为 SQLite", false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.exportSessionSQLite(summary.ID)
		})
		a.sessionMenuItem(c, "smenu-copy-id", iconCopy, "复制会话 ID", false, rowRadius, p, func() {
			c.WriteClipboard(summary.ID)
			a.closeSessionMenu()
			a.pushToast(ui.Toast{Title: "已复制会话 ID", Type: "success"})
		})

		a.sessionMenuSeparator(c, p)
		a.sessionMenuItem(c, "smenu-delete", iconTrash2, "删除", true, rowRadius, p, func() {
			a.openSessionDeleteConfirm(summary)
		})
	}
	a.buildPopover(c, p, spec)

	if a.sessionList.menu != menu || !hasMoveSubmenu || !a.sessionMoveSubmenu {
		return
	}

	var submenuHovered bool
	a.buildPopover(c, p, popoverSpec{
		key:          "session-move-submenu-" + summary.ID,
		anchorHandle: menu.moveAnchorHandle,
		placement:    popoverRight,
		align:        popoverAlignStart,
		width:        sessionMenuWidth,
		maxHeight:    popoverMaxHeight,
		role:         ui.RoleMenu,
		label:        "选择目标项目",
		onClose: func() {
			a.sessionMoveSubmenu = false
			menu.moveLeaveAt = time.Time{}
			menu.movePointerInside = false
		},
		onCard: func(card ui.Element) {
			submenuHovered = card.Hovered()
		},
		body: func(_ ui.Element) {
			noneOpts := sessionMenuItemOptions{}
			if summary.ProjectID == "" {
				noneOpts.trailingIcon = iconCheck
				noneOpts.trailingSize = 14
				noneOpts.trailingColor = p.accent
			}
			a.sessionMenuItemEx(c, "smenu-move-none", iconMessagesSquare, "无项目", rowRadius, p, noneOpts, func() {
				a.closeSessionMenu()
				a.moveSessionToProject(summary.ID, "")
			})
			for _, proj := range a.projects {
				prj := proj
				opts := sessionMenuItemOptions{}
				if summary.ProjectID == prj.ID {
					opts.trailingIcon = iconCheck
					opts.trailingSize = 14
					opts.trailingColor = p.accent
				}
				a.sessionMenuItemEx(c, "smenu-move-"+prj.ID, iconFolderOpen, prj.Name, rowRadius, p, opts, func() {
					a.closeSessionMenu()
					a.moveSessionToProject(summary.ID, prj.ID)
				})
			}
		},
	})

	if a.sessionList.menu != menu || !a.sessionMoveSubmenu {
		return
	}
	if moveRowHovered || submenuHovered {
		menu.movePointerInside = true
		menu.moveLeaveAt = time.Time{}
	} else if menu.movePointerInside || parentCardHovered {
		if menu.moveLeaveAt.IsZero() {
			menu.moveLeaveAt = c.Now()
			c.After(sessionSubmenuLeaveDelay)
		} else if elapsed := c.Now().Sub(menu.moveLeaveAt); elapsed < sessionSubmenuLeaveDelay {
			c.After(sessionSubmenuLeaveDelay - elapsed)
		}
	}
}

type sessionMenuItemOptions struct {
	danger        bool
	active        bool
	trailingIcon  *ui.SVG
	trailingSize  float32
	trailingColor ui.Color
	anchor        *ui.Handle
}

func (a *app) sessionMenuItem(c *ui.Context, key string, icon *ui.SVG, label string, danger bool, radius float32, p palette, onClick func()) {
	a.sessionMenuItemEx(c, key, icon, label, radius, p, sessionMenuItemOptions{danger: danger}, onClick)
}

func (a *app) sessionMenuItemEx(c *ui.Context, key string, icon *ui.SVG, label string, radius float32, p palette, opts sessionMenuItemOptions, onClick func()) ui.Element {
	btn := ui.ButtonBase(c.Key(key)).FillWidth().Height(sessionMenuRowHeight).Padding(0, 8).Radius(radius).
		Cursor(ui.CursorPointer).Role(ui.RoleMenuItem).Label(label)
	if opts.anchor != nil {
		btn.Bind(opts.anchor)
	}
	hovered := btn.Hovered()
	pressed := btn.Pressed()
	bg := ui.Transparent
	textCol := p.ink
	iconCol := p.inkMuted
	if opts.danger {
		textCol = p.danger
		iconCol = p.danger
		if pressed {
			bg = p.danger.Alpha(0.16)
		} else if hovered {
			bg = p.danger.Alpha(0.12)
		}
	} else {
		if pressed {
			bg = p.elevated
			iconCol = p.ink
		} else if hovered || opts.active {
			bg = p.cardHover
			iconCol = p.ink
		}
	}
	btn.Background(bg).Transition(motion.HoverColors())
	btn.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(18).Shrink(0).Center().Children(func() {
				ui.Icon(c, icon).Size(15, 15).TextColor(iconCol)
			})
			ui.Text(c, label).FontSize(14).TextColor(textCol).SingleLine().Grow(1).MinWidth(0)
			if opts.trailingIcon != nil {
				sz := opts.trailingSize
				if sz <= 0 {
					sz = 13
				}
				col := opts.trailingColor
				if col == (ui.Color{}) {
					col = p.inkFaint
				}
				ui.Icon(c, opts.trailingIcon).Size(sz, sz).TextColor(col).Shrink(0)
			}
		})
	})
	btn.OnClick(onClick)
	return btn
}

func (a *app) sessionMenuSeparator(c *ui.Context, p palette) {
	ui.Box(c).FillWidth().Height(1).Margin(5, 8).Background(p.lineFloat.Alpha(0.60))
}

// buildSessionRenameDialog 画对齐旧 Plume SessionMenu.tsx + Dialog.tsx 的 420px 重命名弹窗。
func (a *app) buildSessionRenameDialog(c *ui.Context, p palette) {
	st := a.sessionList.rename
	if st == nil {
		return
	}
	winW, winH := c.Size()
	dialogW := min(sessionRenameDialogW, max(float32(300), winW-32))
	scrimAlpha := float32(0.40)
	if p.dark {
		scrimAlpha = 0.50
	}

	ui.Overlay(c, func() {
		ui.Box(c.Key("rename-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, scrimAlpha)).Transition(motion.BackdropFade())

		card := ui.Column(c.Key("rename-dialog")).Absolute().Width(dialogW).
			Radius(p.rDialog).Background(p.float).Border(1, p.lineFloat).Clip().
			Cache().Modal().Transition(motion.Dialog()).
			Role(ui.RoleDialog).Label("重命名会话")
		a.applyDialogShadow(card, p)

		estH := float32(196)
		if st.errText != "" {
			estH = 220
		}
		if h := card.Bounds().H; h > 40 {
			estH = h
		}
		card.Left((winW - dialogW) / 2).Top(max(float32(24), (winH-estH)/2))

		if !st.saving && (card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape)) {
			a.sessionList.rename = nil
		}

		canSave := !st.saving && strings.TrimSpace(st.draft) != ""
		card.Children(func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Children(func() {
				ui.Text(c, "重命名会话").FontSize(14).FontWeight(500).TextColor(p.ink)
			})
			ui.Column(c).FillWidth().Padding(16, 20, 0, 20).Gap(6).Children(func() {
				ui.Text(c, "会话标题").FontSize(13).FontWeight(500).TextColor(p.ink)
				field := ui.Row(c.Key("rename-input-box")).FillWidth().Height(34).Padding(0, 12).Radius(p.rBtn).AlignItems(ui.Center)
				borderCol := p.lineFloat
				if st.errText != "" {
					borderCol = p.danger
				} else if st.input.Focused(c) || field.Hovered() {
					borderCol = p.inkFaint.Alpha(0.55)
				}
				field.Border(1, borderCol).Transition(motion.FieldFocus()).Children(func() {
					prev := st.draft
					in := ui.TextInputBase(c.Key("rename-input"), &st.draft).
						Label("会话标题").Placeholder("输入会话标题").PlaceholderColor(p.inkFaint).
						FontSize(14).TextColor(p.ink).Grow(1).MinWidth(0).
						Disabled(st.saving).Bind(&st.input)
					in.OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							a.submitSessionRename()
							return true
						}
						if k.Mods == 0 && k.Key == ui.KeyEscape && !st.saving {
							a.sessionList.rename = nil
							return true
						}
						return false
					})
					if st.draft != prev && st.errText != "" {
						st.errText = ""
					}
				})
				if st.errText != "" {
					ui.Text(c, st.errText).FontSize(12).TextColor(p.danger)
				}
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				a.dialogActionButton(c, "rename-cancel", "取消", dialogToneSecondary, st.saving, p, func() {
					a.sessionList.rename = nil
				})
				a.dialogActionButton(c, "rename-save", "保存", dialogTonePrimary, !canSave, p, func() {
					a.submitSessionRename()
				})
			})
		})
	})
}

// buildSessionDeleteDialog 画对齐旧 Plume Confirm.tsx + delete-session.tsx 的 400px 删除确认框。
func (a *app) buildSessionDeleteDialog(c *ui.Context, p palette) {
	st := a.sessionList.confirmDelete
	if st == nil {
		return
	}
	winW, winH := c.Size()
	dialogW := min(sessionDeleteDialogW, max(float32(300), winW-32))
	scrimAlpha := float32(0.40)
	if p.dark {
		scrimAlpha = 0.50
	}

	ui.Overlay(c, func() {
		ui.Box(c.Key("delete-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, scrimAlpha)).Transition(motion.BackdropFade())

		card := ui.Column(c.Key("delete-dialog")).Absolute().Width(dialogW).
			Radius(p.rDialog).Background(p.float).Border(1, p.lineFloat).Clip().
			Cache().Modal().Transition(motion.Dialog()).
			Role(ui.RoleDialog).Label("删除这个会话？")
		a.applyDialogShadow(card, p)

		estH := float32(168)
		if h := card.Bounds().H; h > 40 {
			estH = h
		}
		card.Left((winW - dialogW) / 2).Top(max(float32(24), (winH-estH)/2))

		if card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape) {
			a.sessionList.confirmDelete = nil
		}

		detail := fmt.Sprintf("「%s」的 %d 条消息会被永久删除，拿不回来。", st.title, st.messages)
		card.Children(func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Gap(12).Children(func() {
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconTriangleAlert).Size(20, 20).TextColor(p.danger).Shrink(0)
					ui.Text(c, "删除这个会话？").FontSize(14).FontWeight(500).TextColor(p.ink)
				})
				ui.Text(c, detail).FontSize(14).LineHeight(1.55).TextColor(p.inkMuted)
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				a.dialogActionButton(c, "delete-cancel", "取消", dialogToneSecondary, false, p, func() {
					a.sessionList.confirmDelete = nil
				})
				sessionID := st.sessionID
				a.dialogActionButton(c, "delete-confirm", "删除", dialogToneDanger, false, p, func() {
					a.sessionList.confirmDelete = nil
					a.deleteSession(sessionID)
				})
			})
		})
	})
}

type dialogActionTone uint8

const (
	dialogToneSecondary dialogActionTone = iota
	dialogTonePrimary
	dialogToneDanger
)

func (a *app) dialogActionButton(c *ui.Context, key, label string, tone dialogActionTone, disabled bool, p palette, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Height(34).Padding(0, 16).Radius(p.rBtn).Center().Label(label).Disabled(disabled)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
	}
	hovered := btn.Hovered()
	pressed := btn.Pressed()
	var bg, fg ui.Color
	switch tone {
	case dialogTonePrimary:
		bg, fg = p.ink, p.shell
		if !disabled {
			if pressed {
				bg = p.ink.Mix(p.shell, 0.26)
			} else if hovered {
				bg = p.ink.Mix(p.shell, 0.16)
			}
		}
	case dialogToneDanger:
		bg, fg = p.danger, ui.Hex("#ffffff")
		if !disabled {
			if pressed {
				bg = p.danger.Mix(ui.RGB(0, 0, 0), 0.22)
			} else if hovered {
				bg = p.danger.Mix(ui.RGB(0, 0, 0), 0.12)
			}
		}
	default:
		bg, fg = p.cardHover, p.ink
		if !disabled {
			if pressed {
				alpha := float32(0.16)
				if p.dark {
					alpha = 0.22
				}
				bg = p.ink.Alpha(alpha)
			} else if hovered {
				bg = p.elevated
			}
		}
	}
	if disabled {
		btn.Opacity(0.40)
	}
	btn.Background(bg).Transition(motion.HoverColors())
	btn.Children(func() {
		ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(fg).SingleLine()
	})
	btn.OnClick(onClick)
}

func (a *app) applyDialogShadow(el ui.Element, p palette) {
	if p.dark {
		el.Shadow(0, 8, 22, -4, ui.RGBA(0, 0, 0, 0.28)).Shadow(0, 2, 6, -1, ui.RGBA(0, 0, 0, 0.16))
		return
	}
	el.Shadow(0, 8, 20, -4, ui.RGBA(0, 0, 0, 0.07)).Shadow(0, 2, 6, -1, ui.RGBA(0, 0, 0, 0.04))
}

func sessionExactTime(at time.Time) string {
	return at.Local().Format("2006/01/02 15:04")
}

// sessionAge 对齐旧 Plume relative-time.ts 的 shortRelativeTime：分钟/小时/天/个月/年，不带「前」。
func sessionAge(at, now time.Time) string {
	minutes := int(math.Round(now.Sub(at).Minutes()))
	if minutes < 1 {
		return "刚刚"
	}
	if minutes < 60 {
		return fmt.Sprintf("%d 分钟", minutes)
	}
	hours := int(math.Round(float64(minutes) / 60.0))
	if hours < 24 {
		return fmt.Sprintf("%d 小时", hours)
	}
	days := int(math.Round(float64(hours) / 24.0))
	if days < 30 {
		return fmt.Sprintf("%d 天", days)
	}
	months := int(math.Round(float64(days) / 30.0))
	if months < 12 {
		return fmt.Sprintf("%d 个月", months)
	}
	years := int(math.Round(float64(months) / 12.0))
	return fmt.Sprintf("%d 年", years)
}
