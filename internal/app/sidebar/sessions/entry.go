// entry.go 定义 sessions 原子业务包的控制器视图壳与对外公开入口。
package sessions

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BeginSidebarHoverCardFrame(a *state.App) {
	(&view{App: a}).beginSidebarHoverCardFrame()
}

func BuildGroupActivity(a *state.App, c *ui.Context, sessions []session.Summary, count int, countColor ui.Color, p theme.Palette) {
	(&view{App: a}).buildGroupActivity(c, sessions, count, countColor, p)
}

func BuildProjectSortMenu(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildProjectSortMenu(c, p)
}

func BuildSessionDeleteDialog(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildSessionDeleteDialog(c, p)
}

func BuildSessionMenu(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildSessionMenu(c, p)
}

func BuildSessionRenameDialog(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildSessionRenameDialog(c, p)
}

func BuildSidebarHoverCard(a *state.App, c *ui.Context, p theme.Palette, topInset float32) {
	(&view{App: a}).buildSidebarHoverCard(c, p, topInset)
}

func BuildThreadFoldButton(a *state.App, c *ui.Context, key, sessionID, title string, collapsed, reduced bool, p theme.Palette, onRightClick func(ui.Element)) (focusVisible, pressed bool) {
	return (&view{App: a}).buildThreadFoldButton(c, key, sessionID, title, collapsed, reduced, p, onRightClick)
}

func BuildThreadFoldedBadge(a *state.App, c *ui.Context, children []session.Summary, p theme.Palette, reduced bool) {
	(&view{App: a}).buildThreadFoldedBadge(c, children, p, reduced)
}

func CanStepHistory(a *state.App, delta int) bool {
	return (&view{App: a}).canStepHistory(delta)
}

func DeleteSession(a *state.App, id string) {
	(&view{App: a}).deleteSession(id)
}

func EnsureSessionCardStats(a *state.App, summary session.Summary) (session.Stats, session.SpendSummary, bool, bool) {
	return (&view{App: a}).ensureSessionCardStats(summary)
}

func ExpandParentForSession(a *state.App, sessionID string) {
	(&view{App: a}).expandParentForSession(sessionID)
}

func GroupActivityOf(a *state.App, sessions []session.Summary) (mark GroupActivityMark, activeCount int) {
	return (&view{App: a}).groupActivityOf(sessions)
}

func GroupedSidebarSessions(a *state.App) (pinned []session.Summary, byProject map[string][]session.Summary, loose []session.Summary) {
	return (&view{App: a}).groupedSidebarSessions()
}

func HistoryStepTarget(a *state.App, delta int) (idx int, ok bool) {
	return (&view{App: a}).historyStepTarget(delta)
}

func IsParentSessionCollapsed(a *state.App, parentID string) bool {
	return (&view{App: a}).isParentSessionCollapsed(parentID)
}

func IsSectionCollapsed(a *state.App, key string) bool {
	return (&view{App: a}).isSectionCollapsed(key)
}

func IsSidebarDragging(a *state.App) bool {
	return (&view{App: a}).isSidebarDragging()
}

func MarkSessionViewed(a *state.App, id string) {
	(&view{App: a}).markSessionViewed(id)
}

func OpenSessionDeleteConfirm(a *state.App, s session.Summary) {
	(&view{App: a}).openSessionDeleteConfirm(s)
}

func OpenSessionMenuAtAnchor(a *state.App, sessionID, anchorKey string) {
	(&view{App: a}).openSessionMenuAtAnchor(sessionID, anchorKey)
}

func OpenSessionMenuAtPoint(a *state.App, sessionID string, pt ui.Point) {
	(&view{App: a}).openSessionMenuAtPoint(sessionID, pt)
}

func OpenSessionMenuAtPointForRow(a *state.App, sessionID, anchorKey string, pt ui.Point) {
	(&view{App: a}).openSessionMenuAtPointForRow(sessionID, anchorKey, pt)
}

func OpenSessionMenuBelowAnchor(a *state.App, sessionID string) {
	(&view{App: a}).openSessionMenuBelowAnchor(sessionID)
}

func ProjectNameForSession(a *state.App, s session.Summary) string {
	return (&view{App: a}).projectNameForSession(s)
}

func PruneHistorySession(a *state.App, deletedID string) {
	(&view{App: a}).pruneHistorySession(deletedID)
}

func RemoveCollapsedThread(a *state.App, ids ...string) {
	(&view{App: a}).removeCollapsedThread(ids...)
}

func ReplaceSessionSummary(a *state.App, updated session.Summary) {
	(&view{App: a}).replaceSessionSummary(updated)
}

func ResolveComposerModelPricing(a *state.App, model state.ComposerModel) *llm.ModelPricing {
	return (&view{App: a}).resolveComposerModelPricing(model)
}

func SessionIsActivelyRunningOrWaiting(a *state.App, id string) bool {
	return (&view{App: a}).sessionIsActivelyRunningOrWaiting(id)
}

// HasRunningSessionOrSubsessions 校验目标会话或其名下全部隐藏子会话（含子 Agent / 侧边聊天）是否有任意活跃轮次。
func HasRunningSessionOrSubsessions(a *state.App, id string) bool {
	return (&view{App: a}).hasRunningSessionOrSubsessions(id)
}

// SessionStatusRollup 返回指定会话及其隐藏子会话树的聚合状态（waiting > running > failed > done）。
func SessionStatusRollup(a *state.App, id string) SessionRollupStatus {
	return (&view{App: a}).sessionStatusRollup(id)
}

func SessionMenuItem(a *state.App, c *ui.Context, key string, icon *ui.SVG, label string, danger bool, arg0 float32, p theme.Palette, onClick func()) {
	(&view{App: a}).sessionMenuItem(c, key, icon, label, danger, arg0, p, onClick)
}

func SetSessionActivity(a *state.App, id string, mark state.SessionActivity) {
	(&view{App: a}).setSessionActivity(id, mark)
}

func SetSessionArchived(a *state.App, id string, archived bool) {
	(&view{App: a}).setSessionArchived(id, archived)
}

func SetSessionPinned(a *state.App, id string, pinned bool) {
	(&view{App: a}).setSessionPinned(id, pinned)
}

func SetSessionUnreadWithToast(a *state.App, id string, unread, notifySuccess bool) {
	(&view{App: a}).setSessionUnreadWithToast(id, unread, notifySuccess)
}

func ShouldShowSessionInSidebar(a *state.App, s session.Summary) bool {
	return (&view{App: a}).shouldShowSessionInSidebar(s)
}

func SidebarGroups(a *state.App) *state.SidebarGroupsCache {
	return (&view{App: a}).sidebarGroups()
}

func ToggleParentSessionCollapsed(a *state.App, parentID string) {
	(&view{App: a}).toggleParentSessionCollapsed(parentID)
}

func ToggleSectionCollapsed(a *state.App, key string) {
	(&view{App: a}).toggleSectionCollapsed(key)
}

func TrackSidebarHoverCard(a *state.App, c *ui.Context, kind state.SidebarHoverCardKind, id string, rect ui.Rect) {
	(&view{App: a}).trackSidebarHoverCard(c, kind, id, rect)
}
