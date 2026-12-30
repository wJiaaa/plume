// sidebar_groups_actions.go 处理侧栏纯逻辑分组的创建、重命名、安全删除、排序持久化与会话移入/移出。
package sessions

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func (a *view) groupSaveBlockedErr() error {
	if a.app.RT == nil || a.app.RT.Data == nil {
		return nil
	}
	return a.app.RT.Data.GroupSaveBlockedErr()
}

func (a *view) ensureGroupSaveAllowed() bool {
	if blockedErr := a.groupSaveBlockedErr(); blockedErr != nil {
		// 因为启动加载 session_groups.json 失败且原文件未被隔离备份，所以在变更入口提前阻断，避免内存与 SQLite 产生悬空分组引用。
		a.app.PushToast(ui.Toast{Title: locales.GroupSaveFailedToast(blockedErr.Error()), Type: "error"})
		return false
	}
	return true
}

func (a *view) saveGroups() {
	if a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.GroupWriter == nil {
		return
	}
	if !a.ensureGroupSaveAllowed() {
		return
	}
	rt := a.app.RT
	dataDir := a.app.DataDir
	snap := session.CloneGroups(a.app.SessionList.Groups.Items)
	rt.Data.GroupWriter.Submit(func() {
		if err := session.SaveGroups(dataDir, snap); err != nil {
			msg := locales.GroupSaveFailedToast(err.Error())
			rt.Dispatch(func() { a.app.PushToast(ui.Toast{Title: msg, Type: "error"}) })
		}
	})
}

func (a *view) openGroupMenuAtAnchor(groupID string) {
	if !a.app.IsSessionGroupsEnabled() {
		return
	}
	a.app.MainWindow().CloseTransientPopovers()
	a.app.SessionList.Groups.Menu = &statenav.SessionGroupMenuState{GroupID: groupID}
	a.app.SidebarSignals().BumpMenus()
}

func (a *view) openGroupMenuAtPoint(groupID string, pt ui.Point) {
	if !a.app.IsSessionGroupsEnabled() {
		return
	}
	a.app.MainWindow().CloseTransientPopovers()
	a.app.SessionList.Groups.Menu = &statenav.SessionGroupMenuState{GroupID: groupID, FromPoint: true, Point: pt}
	a.app.SidebarSignals().BumpMenus()
}

func (a *view) openGroupCreateDialog(attachSessionID string) {
	if !a.app.IsSessionGroupsEnabled() {
		return
	}
	a.app.MainWindow().CloseTransientPopovers()
	a.app.SessionList.Groups.Dialog = &statenav.SessionGroupDialogState{
		AttachSessionID: strings.TrimSpace(attachSessionID),
	}
	sb := a.app.SidebarSignals()
	sb.BumpGroups()
	sb.BumpMenus()
}

func (a *view) openGroupRenameDialog(groupID string) {
	if !a.app.IsSessionGroupsEnabled() {
		return
	}
	grp, _ := a.app.FindGroup(groupID)
	if grp == nil {
		return
	}
	a.app.MainWindow().CloseTransientPopovers()
	a.app.SessionList.Groups.Dialog = &statenav.SessionGroupDialogState{
		GroupID: grp.ID,
		Draft:   grp.Name,
	}
	sb := a.app.SidebarSignals()
	sb.BumpGroups()
	sb.BumpMenus()
}

func (a *view) openGroupDeleteConfirm(groupID string) {
	if !a.app.IsSessionGroupsEnabled() {
		return
	}
	grp, _ := a.app.FindGroup(groupID)
	if grp == nil {
		return
	}
	a.app.MainWindow().CloseTransientPopovers()
	count := 0
	for _, s := range a.app.Sessions {
		if !s.Archived && s.GroupID == grp.ID {
			count++
		}
	}
	a.app.SessionList.Groups.DeleteConfirm = &statenav.SessionGroupDeleteState{
		GroupID:      grp.ID,
		Name:         grp.Name,
		SessionCount: count,
	}
	sb := a.app.SidebarSignals()
	sb.BumpGroups()
	sb.BumpMenus()
}

func (a *view) submitGroupDialog() {
	st := a.app.SessionList.Groups.Dialog
	if st == nil {
		return
	}
	trimmed := strings.TrimSpace(st.Draft)
	if trimmed == "" {
		return
	}
	gid, attachID := st.GroupID, st.AttachSessionID
	a.app.SessionList.Groups.Dialog = nil
	a.app.SidebarSignals().BumpGroups()
	if gid != "" {
		a.renameGroup(gid, trimmed)
		return
	}
	a.createGroup(trimmed, attachID)
}

func (a *view) createGroup(name, attachSessionID string) *session.Group {
	if !a.ensureGroupSaveAllowed() {
		return nil
	}
	created, err := session.NewGroup(name)
	if err != nil {
		a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return nil
	}
	a.app.SessionList.Groups.Items = append(a.app.SessionList.Groups.Items, created)
	if a.isSectionCollapsed(statenav.SectionKeyGroups) {
		a.toggleSectionCollapsed(statenav.SectionKeyGroups)
	}
	a.saveGroups()
	a.app.SidebarSignals().BumpGroups()
	if sid := strings.TrimSpace(attachSessionID); sid != "" {
		a.moveSessionToGroup(sid, created.ID)
	} else {
		a.app.PushToast(ui.Toast{Title: locales.GroupCreatedToast(created.Name), Type: "success"})
	}
	return &a.app.SessionList.Groups.Items[len(a.app.SessionList.Groups.Items)-1]
}

func (a *view) renameGroup(groupID, newName string) {
	grp, _ := a.app.FindGroup(groupID)
	trimmed := strings.TrimSpace(newName)
	if grp == nil || trimmed == "" || grp.Name == trimmed || !a.ensureGroupSaveAllowed() {
		return
	}
	grp.Name = trimmed
	grp.UpdatedAt = time.Now().UnixMilli()
	a.saveGroups()
	a.app.PushToast(ui.Toast{Title: locales.GroupRenamedToast(trimmed), Type: "success"})
	a.app.SidebarSignals().BumpGroups()
}

func (a *view) moveGroup(from, to int) {
	items := a.app.SessionList.Groups.Items
	if from < 0 || from >= len(items) || to < 0 || to >= len(items) || from == to || !a.ensureGroupSaveAllowed() {
		return
	}
	moved := items[from]
	rest := make([]session.Group, 0, len(items)-1)
	rest = append(rest, items[:from]...)
	rest = append(rest, items[from+1:]...)
	next := make([]session.Group, 0, len(items))
	next = append(next, rest[:to]...)
	next = append(next, moved)
	next = append(next, rest[to:]...)
	a.app.SessionList.Groups.Items = next
	a.saveGroups()
	a.app.SidebarSignals().BumpGroups()
}

func (a *view) reorderGroupSession(groupID string, currentRootIDs []string, from, to int) {
	grp, idx := a.app.FindGroup(groupID)
	if grp == nil || idx < 0 || from < 0 || from >= len(currentRootIDs) || to < 0 || to >= len(currentRootIDs) || from == to {
		return
	}
	if !a.ensureGroupSaveAllowed() {
		return
	}
	order := append([]string(nil), currentRootIDs...)
	moved := order[from]
	order = append(order[:from], order[from+1:]...)
	next := make([]string, 0, len(currentRootIDs))
	next = append(next, order[:to]...)
	next = append(next, moved)
	next = append(next, order[to:]...)
	// 保留分页折叠在后面的同组顶层会话，防止拖拽前几条时把后续会话挤到手动排序最前。
	if fullIDs := a.sidebarGroups().GroupRootIDs[groupID]; len(fullIDs) > len(next) {
		seen := make(map[string]bool, len(next))
		for _, id := range next {
			seen[id] = true
		}
		for _, id := range fullIDs {
			if !seen[id] {
				next = append(next, id)
			}
		}
	}
	a.app.SessionList.Groups.Items[idx].SessionOrder = next
	a.app.SessionList.Groups.Items[idx].SortMode = "manual"
	a.app.SessionList.Groups.Items[idx].UpdatedAt = time.Now().UnixMilli()
	a.saveGroups()
	a.app.SidebarSignals().BumpGroups()
}

// deleteGroup 安全删除逻辑分组：仅解除该分组名下会话的逻辑归类（退回原项目或「聊天」），绝不删除或归档会话。
func (a *view) deleteGroup(groupID string) {
	grp, idx := a.app.FindGroup(groupID)
	if grp == nil || idx < 0 || !a.ensureGroupSaveAllowed() {
		return
	}
	name := grp.Name
	var affected []string
	for _, s := range a.app.Sessions {
		if s.GroupID == groupID {
			affected = append(affected, s.ID)
		}
	}
	for _, sid := range affected {
		nextMutationGen(&a.host.groupGen, sid)
		a.app.PatchSessionSummary(sid, func(cur *session.Summary) { cur.GroupID = "" })
	}
	items := a.app.SessionList.Groups.Items
	a.app.SessionList.Groups.Items = append(items[:idx], items[idx+1:]...)
	closedMenu := false
	if a.app.SessionList.Groups.Menu != nil && a.app.SessionList.Groups.Menu.GroupID == groupID {
		a.app.SessionList.Groups.Menu = nil
		closedMenu = true
	}
	secKey := statenav.GroupKeyPrefix + groupID
	collapsed := a.app.Prefs.CollapsedSections()
	if cIdx := slices.Index(collapsed, secKey); cIdx >= 0 {
		a.app.Prefs.SetCollapsedSections(append(collapsed[:cIdx], collapsed[cIdx+1:]...))
		a.app.SavePreferences()
	}
	a.host.ViewState().deleteGroupShownCount(groupID)
	a.saveGroups()
	a.app.DismissSidebarHoverCard()
	a.app.PushToast(ui.Toast{Title: locales.GroupDeletedToast(name)})
	sb := a.app.SidebarSignals()
	sb.BumpGroups()
	if closedMenu {
		sb.BumpMenus()
	}

	if a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.Store == nil {
		return
	}
	store := a.app.RT.Data.Store
	accepted := state.SubmitSessionWrite(a.app.RT, func() ([]string, error) {
		return store.ClearGroup(context.Background(), groupID)
	}, func(_ []string, err error) {
		if err != nil {
			a.reportSessionWriteErr(locales.GroupMoveSessionFailedToast(err.Error()), true)
		}
	})
	if !accepted {
		a.reportSessionWriteErr(locales.GroupMoveSessionFailedToast(context.Canceled.Error()), false)
	}
}

func (a *view) syncGroupManualOrderOnMove(sessionID, prevGroupID, nextGroupID string) {
	if a.groupSaveBlockedErr() != nil {
		return
	}
	changed := false
	if prevGroupID != "" && prevGroupID != nextGroupID {
		if prevGrp, idx := a.app.FindGroup(prevGroupID); prevGrp != nil && idx >= 0 && len(prevGrp.SessionOrder) > 0 {
			filtered := slices.DeleteFunc(slices.Clone(prevGrp.SessionOrder), func(id string) bool { return id == sessionID })
			if len(filtered) != len(prevGrp.SessionOrder) {
				a.app.SessionList.Groups.Items[idx].SessionOrder = filtered
				changed = true
			}
		}
	}
	if nextGroupID != "" {
		if nextGrp, idx := a.app.FindGroup(nextGroupID); nextGrp != nil && idx >= 0 && nextGrp.SortMode == "manual" {
			filtered := slices.DeleteFunc(slices.Clone(nextGrp.SessionOrder), func(id string) bool { return id == sessionID })
			a.app.SessionList.Groups.Items[idx].SessionOrder = append([]string{sessionID}, filtered...)
			changed = true
		}
	}
	if changed {
		a.saveGroups()
	}
}

// moveSessionToGroup 将任意会话（含运行中与项目内会话）挪入指定逻辑分组或移出分组，绝不修改其 ProjectID 与 CWD。
func (a *view) moveSessionToGroup(sessionID, groupID string) {
	targetID := strings.TrimSpace(groupID)
	var targetName string
	if targetID != "" {
		grp, _ := a.app.FindGroup(targetID)
		if grp == nil {
			return
		}
		targetName = grp.Name
	}
	prev, hadPrev := a.app.FindSession(sessionID)
	if !hadPrev || prev.GroupID == targetID {
		return
	}
	prevGroupID := prev.GroupID

	// 挪入有效分组时自动展开「分组」大区与目标分组，确保用户立刻看到挪入结果。
	if targetID != "" {
		if a.isSectionCollapsed(statenav.SectionKeyGroups) {
			a.toggleSectionCollapsed(statenav.SectionKeyGroups)
		}
		grpSecKey := statenav.GroupKeyPrefix + targetID
		if a.isSectionCollapsed(grpSecKey) {
			a.toggleSectionCollapsed(grpSecKey)
		}
	}
	a.app.PatchSessionSummary(sessionID, func(cur *session.Summary) { cur.GroupID = targetID })
	a.syncGroupManualOrderOnMove(sessionID, prevGroupID, targetID)
	a.app.DismissSidebarHoverCard()

	doneMsg := locales.GroupRemovedFromToast()
	if targetName != "" {
		doneMsg = locales.GroupMovedToToast(targetName)
	}
	if a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.Store == nil {
		a.app.SidebarSignals().BumpGroups()
		a.app.PushToast(ui.Toast{Title: doneMsg, Type: "success"})
		return
	}
	gen := nextMutationGen(&a.host.groupGen, sessionID)
	store := a.app.RT.Data.Store
	revert := func(errText string, reload bool) {
		if a.host.groupGen[sessionID] == gen {
			a.app.PatchSessionSummary(sessionID, func(cur *session.Summary) { cur.GroupID = prevGroupID })
		}
		a.app.SidebarSignals().BumpGroups()
		a.reportSessionWriteErr(locales.GroupMoveSessionFailedToast(errText), reload)
	}
	finish := func(updated session.Summary, err error) {
		if a.host.groupGen[sessionID] != gen {
			return
		}
		if err != nil {
			revert(err.Error(), true)
			return
		}
		if !a.app.PatchSessionSummary(updated.ID, func(cur *session.Summary) { cur.GroupID = updated.GroupID }) {
			return
		}
		a.app.SidebarSignals().BumpGroups()
		a.app.PushToast(ui.Toast{Title: doneMsg, Type: "success"})
	}
	accepted := state.SubmitSessionWrite(a.app.RT, func() (session.Summary, error) {
		return store.SetGroup(context.Background(), sessionID, targetID)
	}, finish)
	if !accepted {
		revert(context.Canceled.Error(), false)
		return
	}
	if a.app.RT.HasDispatch() {
		a.app.SidebarSignals().BumpGroups()
	}
}
