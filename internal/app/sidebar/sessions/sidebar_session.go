// sidebar_session.go 定义侧栏会话活动态、菜单/弹窗/拖拽状态与分组折叠控制。
package sessions

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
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

// SidebarSessionReq 构造侧栏行角标与上下文菜单共用的插件请求快照。
func SidebarSessionReq(a *state.App, s session.Summary, inTitleBar bool) stateplugins.SidebarSessionReq {
	parentID := s.ParentID()
	return stateplugins.SidebarSessionReq{
		SessionID:  s.ID,
		ParentID:   parentID,
		ProjectID:  s.ProjectID,
		Title:      s.Title,
		Archived:   s.Archived,
		Pinned:     s.Pinned,
		Running:    a != nil && a.IsRunning(s.ID),
		IsChild:    parentID != "" || s.Kind == "subagent" || s.Kind == "sidechat",
		InTitleBar: inTitleBar,
	}
}

func (a *view) publishSessionLifecycleEvent(kind stateplugins.SessionEventKind, id string, deleted, archived bool) {
	if a.AgentRuntime.Plugins == nil || id == "" {
		return
	}
	ev := stateplugins.SessionEvent{
		Kind:      kind,
		SessionID: id,
		CWD:       a.SessionCWD(id),
		Deleted:   deleted,
		Archived:  archived,
	}
	if s, ok := a.FindSession(id); ok {
		ev.ParentID = s.ParentID()
		ev.ProjectID = s.ProjectID
	}
	a.AgentRuntime.Plugins.PublishEvent(ev)
}

func (a *view) notifySessionArchivedOrDeleted(id string, deleted, wasArchived bool) {
	if a.Bus.OnSessionArchivedOrDeleted != nil {
		a.Bus.OnSessionArchivedOrDeleted(id, deleted, wasArchived)
		return
	}
	if deleted {
		a.publishSessionLifecycleEvent(stateplugins.EventSessionDeleted, id, true, false)
	} else if !wasArchived {
		a.publishSessionLifecycleEvent(stateplugins.EventSessionArchived, id, false, true)
	}
}

func (a *view) notifySessionUnarchivedIfUnwired(id string) {
	if a.Bus.OnSessionArchivedOrDeleted == nil {
		a.publishSessionLifecycleEvent(stateplugins.EventSessionArchived, id, false, false)
	}
}

func (a *view) clearActivePaneIfMatch(id string) {
	if ap := a.Panes.Active(); ap != nil && ap.SessionID == id {
		ap.SessionID = ""
	}
}

// BuildSidebarBadges 在侧栏会话行右侧渲染插件贡献的紧凑语义角标；无角标时零额外节点。
func BuildSidebarBadges(c *ui.Context, rowKey string, badges []stateplugins.SidebarBadge, p theme.Palette) {
	for idx, b := range badges {
		if b.Label == "" && b.Icon == nil {
			continue
		}
		key := b.Key
		if key == "" {
			key = fmt.Sprintf("b%d", idx)
		}
		fg := b.Color
		if fg == (ui.Color{}) {
			fg = p.InkMuted
			if b.Muted {
				fg = p.InkFaint
			}
		}
		bg := p.Ink.Alpha(0.08)
		if !b.Muted && b.Color != (ui.Color{}) {
			bg = b.Color.Alpha(0.14)
		}
		pill := ui.Row(c.Key(rowKey+"-badge-"+key)).Height(16).MinWidth(16).Padding(0, 5).Radius(4).Shrink(0).
			AlignItems(ui.Center).Gap(3).Background(bg)
		if b.Tooltip != "" {
			pill.Tooltip(b.Tooltip)
		}
		pill.Children(func() {
			if b.Icon != nil {
				ui.Icon(c, b.Icon).Size(10, 10).TextColor(fg).Shrink(0)
			}
			if b.Label != "" {
				ui.Text(c, b.Label).FontSize(10.5).FontWeight(500).TextColor(fg).SingleLine()
			}
		})
	}
}

func (a *view) isSessionVisibleInStage(id string) bool {
	if id == "" {
		return false
	}
	if id == a.CurrentID || slices.Contains(a.Panes.VisibleSessionIDs(), id) {
		return true
	}
	return a.AgentRuntime.Plugins != nil && slices.Contains(a.AgentRuntime.Plugins.VisibleStageSessionIDs(), id)
}

// shouldShowSessionInSidebar 过滤掉 0 消息且无标题的孤儿空壳会话（已命名、有消息、置顶、屏上可见、运行中或有草稿的会话保留显示）。
func (a *view) shouldShowSessionInSidebar(s session.Summary) bool {
	if s.MessageCount > 0 || s.TitleEdited || strings.TrimSpace(s.Title) != "" || s.Pinned || a.isSessionVisibleInStage(s.ID) || a.sessionIsActivelyRunningOrWaiting(s.ID) {
		return true
	}
	if d, ok := a.Drafts[s.ID]; ok && (strings.TrimSpace(d.Text) != "" || len(d.Attachments) > 0 || len(d.Quotes) > 0) {
		return true
	}
	return false
}
