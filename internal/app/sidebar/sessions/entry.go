// entry.go 定义 sessions 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package sessions

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
)

// Host 定义侧栏会话列表与操作菜单所需的最小跨大域回调契约。
type Host struct {
	Worktree *wt.Coordinator

	AllDisplayProviders          func() []llm.ProviderConfig
	BuildSessionTreeNodes        func(keyPrefix, sourceKind, containerID string, nodes []state.SessionTreeNode, rootIDs []string, draggable bool, now time.Time)
	CleanupDeletedSessions       func(ids []string, settled map[string]bool)
	ExportSessionDiagnostic      func(sessionID string)
	ExportSessionMarkdown        func(sessionID string)
	ExportSessionSQLite          func(sessionID string)
	ForgetSessionScratchAsync    func(ids ...string)
	GarbageCollectMediaAsync     func()
	HasAnyOverlayOpen            func() bool
	HasPendingApprovalForSession func(sessionID string) bool
	MoveSessionToProject         func(sessionID, projectID string)
	OnSessionArchivedOrDeleted   func(sessionID string, deleted, wasArchived bool)
	OpenSessionWindow            func(sessionID string)
	OpenSplitSession             func(sessionID string)
	PublishSessionLifecycle      func(kind, sessionID, parentID, projectID, cwd string, deleted, archived bool)
	ReloadSessions               func()
	ResetActiveSession           func()
	SetAllProjectsCollapsed      func(collapsed bool)
	SetGlobalProjectSortMode     func(mode string)
	SidebarMenuItems             func(req stateplugins.SidebarSessionReq, m locales.Messages) []stateplugins.SidebarMenuItem
	PrepareDeleteWarning         func(sessionID string) (immediate stateplugins.SessionDeleteNote, hasImmediate bool, probeRPC func() (stateplugins.SessionDeleteNote, bool))

	pinnedGen        map[string]uint64
	unreadGen        map[string]uint64
	archivedGen      map[string]uint64
	renameGen        map[string]uint64
	stewardGen       map[string]uint64
	groupGen         map[string]uint64
	hoverOpenCancel  func()
	hoverLeaveCancel func()
	// rowCards 是插件侧栏行登记的悬停卡片内容，按行 Key 索引（见 RegisterRowCard）。
	rowCards map[string]*rowCardEntry
}

func (h *Host) cancelHoverOpen() {
	if h != nil && h.hoverOpenCancel != nil {
		h.hoverOpenCancel()
		h.hoverOpenCancel = nil
	}
}

func (h *Host) cancelHoverLeave() {
	if h != nil && h.hoverLeaveCancel != nil {
		h.hoverLeaveCancel()
		h.hoverLeaveCancel = nil
	}
}

func (h *Host) cancelHoverTimers() {
	h.cancelHoverOpen()
	h.cancelHoverLeave()
}

func nextMutationGen(m *map[string]uint64, id string) uint64 {
	if *m == nil {
		*m = map[string]uint64{}
	}
	(*m)[id]++
	return (*m)[id]
}

func (h *Host) clearMutationGens(ids []string) {
	if h == nil {
		return
	}
	for _, id := range ids {
		delete(h.pinnedGen, id)
		delete(h.unreadGen, id)
		delete(h.archivedGen, id)
		delete(h.renameGen, id)
		delete(h.stewardGen, id)
		delete(h.groupGen, id)
	}
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func BuildGroupActivity(a *state.App, h *Host, sessions []session.Summary, count int, countColor s.Color) {
	newView(a, h).buildGroupActivity(sessions, count, countColor)
}

// BuildGroupActivityResolved 直接按已解析的分组活动状态渲染徽章或计数，避免在 DynamicOn 内二次扫描分组。
func BuildGroupActivityResolved(a *state.App, mark GroupActivityMark, activeCount, count int, countColor s.Color) {
	newView(a, nil).buildGroupActivityResolved(mark, activeCount, count, countColor)
}

func BuildProjectSortMenu(a *state.App, h *Host) {
	newView(a, h).buildProjectSortMenu()
}

// BuildSessionDeleteDialog 在主窗口挂载会话删除二次确认弹窗。
func BuildSessionDeleteDialog(a *state.App, h *Host) {
	BuildSessionDeleteDialogFor(a, h, a.MainWindow())
}

// BuildSessionDeleteDialogFor 在指定窗口作用域挂载会话删除二次确认弹窗。
func BuildSessionDeleteDialogFor(a *state.App, h *Host, win *state.WindowScope) {
	newView(a, h).buildSessionDeleteDialog(win)
}

// BuildSessionMenu 在主窗口挂载会话右键与标题栏操作菜单。
func BuildSessionMenu(a *state.App, h *Host) {
	BuildSessionMenuFor(a, h, a.MainWindow())
}

// BuildSessionMenuFor 在指定窗口作用域挂载会话右键与标题栏操作菜单。
func BuildSessionMenuFor(a *state.App, h *Host, win *state.WindowScope) {
	newView(a, h).buildSessionMenu(win)
}

// BuildSessionRenameDialog 在主窗口挂载会话重命名弹窗。
func BuildSessionRenameDialog(a *state.App) {
	BuildSessionRenameDialogFor(a, nil, a.MainWindow())
}

// BuildSessionRenameDialogFor 在指定窗口作用域挂载会话重命名弹窗。
func BuildSessionRenameDialogFor(a *state.App, h *Host, win *state.WindowScope) {
	newView(a, h).buildSessionRenameDialog(win)
}

func BuildSidebarHoverCard(a *state.App, h *Host, topInset float32) {
	newView(a, h).buildSidebarHoverCard(topInset)
}

func BuildThreadFoldButton(a *state.App, key, sessionID, title string, collapsed, reduced bool, onRightClick func(ui.Element)) ui.Element {
	return newView(a, nil).buildThreadFoldButton(key, sessionID, title, collapsed, reduced, onRightClick)
}

func BuildThreadFoldedBadge(a *state.App, h *Host, children []session.Summary, reduced bool) {
	newView(a, h).buildThreadFoldedBadge(children, reduced)
}

func DeleteSession(a *state.App, h *Host, id string) {
	newView(a, h).deleteSession(id, "")
}

func EnsureSessionCardStats(a *state.App, summary session.Summary) (session.Stats, session.SpendSummary, bool, bool) {
	return newView(a, nil).ensureSessionCardStats(summary)
}

func ExpandParentForSession(a *state.App, sessionID string) {
	newView(a, nil).expandParentForSession(sessionID)
}

func GroupActivityOf(a *state.App, h *Host, sessions []session.Summary) (mark GroupActivityMark, activeCount int) {
	return newView(a, h).groupActivityOf(sessions)
}

func GroupedSidebarSessions(a *state.App, h *Host) (pinned []session.Summary, byProject map[string][]session.Summary, loose []session.Summary) {
	return newView(a, h).groupedSidebarSessions()
}

func IsParentSessionCollapsed(a *state.App, parentID string) bool {
	return newView(a, nil).isParentSessionCollapsed(parentID)
}

func IsSectionCollapsed(a *state.App, key string) bool {
	return newView(a, nil).isSectionCollapsed(key)
}

func IsSidebarDragging(a *state.App) bool {
	return newView(a, nil).isSidebarDragging()
}

func LeaveSidebarHoverCard(a *state.App, h *Host, kind state.SidebarHoverCardKind, id string) {
	newView(a, h).leaveSidebarHoverCard(kind, id)
}

// PressSidebarHoverCard 在按下或点击侧栏会话/项目行时平滑收起悬停卡并登记短冷却点击抑制，
// 杜绝 MouseDown 瞬移左上角、已淡出旧卡幽灵复活与点击瞬间卡片回弹遮挡点击反馈。
func PressSidebarHoverCard(a *state.App, h *Host, kind state.SidebarHoverCardKind, id string, hasPt bool, pt ui.Point) {
	newView(a, h).pressSidebarHoverCard(kind, id, hasPt, pt)
}

// MoveSidebarHoverCard 在侧栏行内未按压移动光标时做极轻量 O(1) 检查，
// 让点击收起或滚动/弹窗关闭后仍停留在行内的光标经轻微移动即可重新唤醒悬停卡。
func MoveSidebarHoverCard(a *state.App, h *Host, kind state.SidebarHoverCardKind, id string, rect ui.Rect, pt ui.Point) {
	newView(a, h).moveSidebarHoverCard(kind, id, rect, pt)
}

func MarkSessionViewed(a *state.App, h *Host, id string) {
	newView(a, h).markSessionViewed(id)
}

func OpenSessionDeleteConfirm(a *state.App, h *Host, sum session.Summary) {
	newView(a, h).openSessionDeleteConfirm(sum)
}

func OpenSessionMenuAtAnchor(a *state.App, sessionID, anchorKey string) {
	newView(a, nil).openSessionMenuAtAnchor(sessionID, anchorKey)
}

func OpenSessionMenuAtPoint(a *state.App, sessionID string, pt ui.Point) {
	newView(a, nil).openSessionMenuAtPoint(sessionID, pt)
}

func OpenSessionMenuAtPointForRow(a *state.App, sessionID, anchorKey string, pt ui.Point) {
	newView(a, nil).openSessionMenuAtPointForRow(sessionID, anchorKey, pt)
}

func OpenSessionMenuBelowAnchor(a *state.App, sessionID string) {
	newView(a, nil).openSessionMenuBelowAnchor(sessionID)
}

func ProjectNameForSession(a *state.App, sum session.Summary) string {
	return newView(a, nil).projectNameForSession(sum)
}

func RemoveDeletedSessions(a *state.App, h *Host, ids []string, removed map[string]bool) {
	newView(a, h).removeDeletedSessions(ids, removed)
}

func NotifySessionDeleted(a *state.App, h *Host, id string) {
	newView(a, h).notifySessionArchivedOrDeleted(id, true, false)
}

// ApplyAutoTitle 仅应用自动标题字段，保留异步回包之后的模型选择和手动命名。
func ApplyAutoTitle(a *state.App, updated session.Summary) {
	if a == nil {
		return
	}
	// 自动标题写库后，用户仍可能在主线程完成改名或删除会话，先核对现状避免无效推进列表修订号。
	cur, ok := a.FindSession(updated.ID)
	if !ok || cur.TitleEdited {
		return
	}
	if a.PatchSessionSummary(updated.ID, func(target *session.Summary) {
		if !target.TitleEdited {
			target.Title = updated.Title
			if target.TitleRefresh != nil {
				target.TitleRefresh.PendingOffer = nil
			}
		}
	}) {
		a.Signals.Notify(kit.DomainSidebar)
	}
}

// ApplyInitialTitle 仅在会话未被手动改名且当前标题仍为空时应用首条用户消息推导的初始标题，
// 避免并发派发乱序时把已到账的智能标题或手动命名倒覆盖回去。
func ApplyInitialTitle(a *state.App, sessionID, title string) bool {
	if a == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	trimmed := strings.TrimSpace(title)
	if sid == "" || trimmed == "" {
		return false
	}
	cur, ok := a.FindSession(sid)
	if !ok || cur.TitleEdited || strings.TrimSpace(cur.Title) != "" {
		return false
	}
	if !a.PatchSessionSummary(sid, func(target *session.Summary) {
		if !target.TitleEdited && strings.TrimSpace(target.Title) == "" {
			target.Title = trimmed
		}
	}) {
		return false
	}
	a.Signals.Notify(kit.DomainSidebar, kit.DomainChat)
	return true
}

func ResolveComposerModelPricing(a *state.App, h *Host, model state.ComposerModel) *llm.ModelPricing {
	return newView(a, h).resolveComposerModelPricing(model)
}

// HasRunningSessionOrSubsessions 校验目标会话或其名下全部隐藏子会话（含子 Agent / 侧边聊天）是否有任意活跃轮次。
func HasRunningSessionOrSubsessions(a *state.App, id string) bool {
	return newView(a, nil).hasRunningSessionOrSubsessions(id)
}

// SessionStatusRollup 返回指定会话及其隐藏子会话树的聚合状态（waiting > running > failed > done）。
func SessionStatusRollup(a *state.App, h *Host, id string) SessionRollupStatus {
	return newView(a, h).sessionStatusRollup(id)
}

func SetSessionActivity(a *state.App, id string, mark state.SessionActivity) {
	newView(a, nil).setSessionActivity(id, mark)
}

func SetSessionArchived(a *state.App, h *Host, id string, archived bool) {
	newView(a, h).setSessionArchived(id, archived)
}

func SetSessionPinned(a *state.App, h *Host, id string, pinned bool) {
	newView(a, h).setSessionPinned(id, pinned)
}

func SetSessionUnreadWithToast(a *state.App, h *Host, id string, unread, notifySuccess bool) {
	newView(a, h).setSessionUnreadWithToast(id, unread, notifySuccess)
}

func ShouldShowSessionInSidebar(a *state.App, h *Host, sum session.Summary) bool {
	return newView(a, h).shouldShowSessionInSidebar(sum)
}

func SidebarGroups(a *state.App, h *Host) *state.SidebarGroupsCache {
	return newView(a, h).sidebarGroups()
}

// SidebarTreeStructuralSig 对实际进入侧栏展示的分组树计算结构签名（不混入 CurrentID、标题、运行态、相对时间 tick 或 UpdatedAt），
// 避免点击切换会话、自动/手动改标题、每 30 秒时间跳动或会话时间戳刷新（未改变列表顺序时）销毁重建整棵侧栏树导致闪烁、打断标题动效与悬停态丢失。
func SidebarTreeStructuralSig(a *state.App, groups *state.SidebarGroupsCache) uint64 {
	h := uint64(14695981039346656037)
	mixNodes := func(nodes []state.SessionTreeNode) {
		h = kit.FnvMixUint64(h, uint64(len(nodes)))
		for _, n := range nodes {
			h = kit.FnvMixString(h, n.Summary.ID)
			h = kit.FnvMixString(h, n.Summary.GroupID)
			h = kit.FnvMixString(h, n.Summary.ProjectID)
			h = kit.FnvMixBool(h, n.Summary.Pinned)
			h = kit.FnvMixUint64(h, uint64(len(n.Children)))
			for _, ch := range n.Children {
				h = kit.FnvMixString(h, ch.ID)
			}
		}
	}
	mixNodes(groups.PinnedTree)
	groupsEnabled := a.IsSessionGroupsEnabled()
	h = kit.FnvMixBool(h, groupsEnabled)
	if groupsEnabled {
		h = kit.FnvMixUint64(h, uint64(len(a.SessionList.Groups.Items)))
		for _, grp := range a.SessionList.Groups.Items {
			h = kit.FnvMixString(h, grp.ID)
			h = kit.FnvMixString(h, grp.Name)
			if a.SessionList.ShownByProject != nil {
				h = kit.FnvMixUint64(h, uint64(a.SessionList.ShownByProject[state.GroupKeyPrefix+grp.ID]))
			}
			mixNodes(groups.GroupTrees[grp.ID])
		}
	}
	h = kit.FnvMixUint64(h, uint64(len(a.Projects)))
	for _, proj := range a.Projects {
		h = kit.FnvMixString(h, proj.ID)
		h = kit.FnvMixString(h, proj.Name)
		if a.SessionList.ShownByProject != nil {
			h = kit.FnvMixUint64(h, uint64(a.SessionList.ShownByProject[proj.ID]))
		}
		mixNodes(groups.ProjectTrees[proj.ID])
	}
	mixNodes(groups.LooseTree)
	return h
}

func ToggleParentSessionCollapsed(a *state.App, parentID string) {
	newView(a, nil).toggleParentSessionCollapsed(parentID)
}

func ToggleSectionCollapsed(a *state.App, key string) {
	newView(a, nil).toggleSectionCollapsed(key)
}

func TrackSidebarHoverCard(a *state.App, h *Host, kind state.SidebarHoverCardKind, id string, rect ui.Rect) {
	newView(a, h).trackSidebarHoverCard(kind, id, rect)
}

// EnsureDragY 懒初始化并返回拖拽垂直坐标信号，避免重置拖拽状态结构体时清空既有信号引用。
func EnsureDragY(sig **ui.Signal[float32], initial float32) *ui.Signal[float32] {
	if *sig == nil {
		*sig = ui.NewSignal(initial)
	}
	return *sig
}

// ComputeDropTargetFromEls 按挂载期登记的活体元素实时 Bounds 计算拖拽落点索引；仅当测试未挂载整列时回退 rects。
func ComputeDropTargetFromEls(ids []string, els map[string]ui.Element, fallbackRects map[string]ui.Rect, keyPrefix string, from int, pointerY float32) int {
	if len(ids) == 0 {
		return from
	}
	rects := make(map[string]ui.Rect, len(ids))
	for _, id := range ids {
		k := keyPrefix + id
		if el, ok := els[k]; ok && el.Valid() {
			if b := el.Bounds(); b.H > 0 {
				rects[k] = b
				continue
			}
		}
		if fallbackRects != nil {
			if r, ok := fallbackRects[k]; ok && r.H > 0 {
				rects[k] = r
			}
		}
	}
	return kit.ComputeDropTargetIndex(ids, rects, keyPrefix, from, pointerY)
}

// OpenGroupCreateDialog 打开新建逻辑分组弹窗；attachSessionID 非空时创建后自动将该会话移入新分组。
func OpenGroupCreateDialog(a *state.App, attachSessionID string) {
	newView(a, nil).openGroupCreateDialog(attachSessionID)
}

// OpenGroupRenameDialog 打开重命名指定逻辑分组的弹窗。
func OpenGroupRenameDialog(a *state.App, groupID string) {
	newView(a, nil).openGroupRenameDialog(groupID)
}

// CreateGroup 创建一个新的纯逻辑会话分组并按需将 attachSessionID 移入其中。
func CreateGroup(a *state.App, h *Host, name, attachSessionID string) *session.Group {
	return newView(a, h).createGroup(name, attachSessionID)
}

// RenameGroup 重命名指定逻辑分组并异步落盘。
func RenameGroup(a *state.App, groupID, newName string) {
	newView(a, nil).renameGroup(groupID, newName)
}

// DeleteGroup 安全删除指定逻辑分组，仅解散归类并将下属会话退回原项目或「聊天」。
func DeleteGroup(a *state.App, h *Host, groupID string) {
	newView(a, h).deleteGroup(groupID)
}

// MoveGroup 调整逻辑分组在侧栏「分组」区内的显示顺序并异步落盘。
func MoveGroup(a *state.App, from, to int) {
	newView(a, nil).moveGroup(from, to)
}

// ReorderGroupSession 在指定逻辑分组内手动重排顶层会话顺序并切换为手动排序模式。
func ReorderGroupSession(a *state.App, h *Host, groupID string, currentRootIDs []string, from, to int) {
	newView(a, h).reorderGroupSession(groupID, currentRootIDs, from, to)
}

// MoveSessionToGroup 将任意会话移入指定逻辑分组或移出分组（groupID 为空表示移出），不改动其项目与工作目录。
func MoveSessionToGroup(a *state.App, h *Host, sessionID, groupID string) {
	newView(a, h).moveSessionToGroup(sessionID, groupID)
}

// BuildSidebarGroupBlock 渲染侧栏中单个逻辑分组的折叠头、下属会话树与分页翻页行。
func BuildSidebarGroupBlock(
	a *state.App,
	h *Host,
	keyPrefix string,
	grpIdx int,
	grp session.Group,
	sessions []session.Summary,
	nodes []state.SessionTreeNode,
	rootIDs []string,
	now time.Time,
	sticky GroupStickyHooks,
) {
	newView(a, h).buildSidebarGroupBlock(keyPrefix, grpIdx, grp, sessions, nodes, rootIDs, now, sticky)
}

// BuildSidebarGroupStickyHeader 在侧栏顶层独立透明吸顶槽内渲染当前吸顶的逻辑分组头。
func BuildSidebarGroupStickyHeader(a *state.App, h *Host, keyPrefix string, grp session.Group, sessions []session.Summary, onToggle func()) {
	v := newView(a, h)
	secKey := state.GroupKeyPrefix + grp.ID
	open := func() bool {
		_ = v.app.Signals.Watch(kit.DomainSidebar)
		return !v.isSectionCollapsed(secKey)
	}
	v.buildGroupHeaderShell(keyPrefix+"sticky-grp-"+grp.ID, secKey, -1, grp, sessions, open, false, onToggle)
}

// BuildGroupMenu 在主窗口挂载逻辑分组的右键与更多操作弹出菜单。
func BuildGroupMenu(a *state.App, h *Host) {
	newView(a, h).buildGroupMenu()
}

// BuildGroupDialog 在主窗口挂载逻辑分组的新建/重命名模态弹窗。
func BuildGroupDialog(a *state.App, h *Host) {
	newView(a, h).buildGroupDialog()
}

// BuildGroupDeleteDialog 在主窗口挂载删除逻辑分组的安全二次确认框。
func BuildGroupDeleteDialog(a *state.App, h *Host) {
	newView(a, h).buildGroupDeleteDialog()
}
