// sidebar_session.go 定义侧栏会话活动态、菜单/弹窗/拖拽状态与分组折叠控制。
package sessions

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
)

// 会话列表分组、活动记号、操作动作与浮层（会话菜单、重命名、删除确认），
// 对齐旧 Plume 的 grouping.ts、activity.ts、SessionMenu.tsx、Dialog.tsx、Confirm.tsx。

type GroupActivityMark string

const (
	groupMarkNone     GroupActivityMark = ""
	GroupMarkApproval GroupActivityMark = "approval"
	groupMarkRunning  GroupActivityMark = "running"
	groupMarkFailed   GroupActivityMark = "failed"
	groupMarkDone     GroupActivityMark = "done"
)

const (
	SessionMenuWidth                 = kit.PopoverWidthCompact // MENU_WIDTH.compact
	sessionMenuInset                 = kit.PopoverMenuInset    // --plume-menu-inset
	sessionMenuRowHeight             = kit.PopoverMenuRowH     // --plume-menu-row
	SessionRenameDialogW     float32 = 420                     // RENAME_DIALOG_WIDTH
	SessionDeleteDialogW     float32 = 400                     // CONFIRM_WIDTH
	SessionTimeRefreshStep           = 30 * time.Second        // TimeAgo TICK_MS
	sessionSubmenuLeaveDelay         = 160 * time.Millisecond  // 对齐旧 Plume SessionMenu.tsx：离开后留 160ms 宽限，斜移进子菜单不误关
)

func NewSessionListState() state.SessionListState {
	return state.SessionListState{
		Activity:       map[string]state.SessionActivity{},
		ShownByProject: map[string]int{},
		ProjRects:      map[string]ui.Rect{},
		SessRects:      map[string]ui.Rect{},
	}
}

func (a *view) setSessionActivity(id string, mark state.SessionActivity) {
	if id == "" {
		return
	}
	if a.SessionList.Activity == nil {
		a.SessionList.Activity = map[string]state.SessionActivity{}
	}
	if mark == state.ActivityNone {
		delete(a.SessionList.Activity, id)
		return
	}
	a.SessionList.Activity[id] = mark
}

// markSessionViewed 在用户主动打开某个会话时清除未查看记号与手动未读标记（对齐旧 Plume sessions.ts:select）。
func (a *view) markSessionViewed(id string) {
	if id == "" {
		return
	}
	a.setSessionActivity(id, state.ActivityNone)
	if s, ok := a.FindSession(id); ok && s.Unread {
		a.setSessionUnread(id, false)
	}
}

func (a *view) isSectionCollapsed(key string) bool {
	return slices.Contains(a.Prefs.CollapsedSections, key)
}

func (a *view) toggleSectionCollapsed(key string) {
	idx := slices.Index(a.Prefs.CollapsedSections, key)
	if idx >= 0 {
		a.Prefs.CollapsedSections = append(a.Prefs.CollapsedSections[:idx], a.Prefs.CollapsedSections[idx+1:]...)
	} else {
		a.Prefs.CollapsedSections = append(a.Prefs.CollapsedSections, key)
	}
	a.SavePreferences()
}

func (a *view) sessionIsActivelyRunningOrWaiting(id string) bool {
	if id == "" {
		return false
	}
	return a.IsRunning(id) || a.Bus.HasPendingApprovalForSession(id)
}

func (a *view) projectNameForSession(s session.Summary) string {
	if s.ProjectID != "" {
		if pr, _ := a.FindProject(s.ProjectID); pr != nil && strings.TrimSpace(pr.Name) != "" {
			return pr.Name
		}
	}
	if s.CWD != "" {
		if pr, _ := a.FindProjectByPath(s.CWD); pr != nil && strings.TrimSpace(pr.Name) != "" {
			return pr.Name
		}
	}
	return ""
}

// shouldShowSessionInSidebar 过滤掉 0 消息且无标题的孤儿空壳会话（已命名、有消息、置顶、当前、运行中或有草稿的会话保留显示）。
func (a *view) shouldShowSessionInSidebar(s session.Summary) bool {
	if s.MessageCount > 0 || s.TitleEdited || strings.TrimSpace(s.Title) != "" || s.Pinned || s.ID == a.CurrentID || a.sessionIsActivelyRunningOrWaiting(s.ID) {
		return true
	}
	if d, ok := a.Drafts[s.ID]; ok && (strings.TrimSpace(d.Text) != "" || len(d.Attachments) > 0 || len(d.Quotes) > 0) {
		return true
	}
	return false
}
