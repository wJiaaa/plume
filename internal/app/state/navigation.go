// navigation.go 定义侧栏共享状态容器 SessionListState、活动页/设置切换、插件面板借用作用域（PanelScope）与跨域路由协调入口。
package state

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/project"
)

// SessionListState 汇聚侧栏会话列表的待删除集合、角标、右键菜单、拖拽排序、悬停卡、快捷栏、分组与响应式信号。
type SessionListState struct {
	// PendingDeletes 在删库回包前隐藏侧栏行并阻止新轮次，保留原视图、草稿和历史供失败恢复。
	PendingDeletes map[string]bool
	Activity       map[string]statenav.SessionActivity
	Menu           *statenav.SessionMenuState
	rename         *statenav.SessionRenameState
	confirmDelete  *statenav.SessionDeleteState

	ProjectSortMenuOpen bool

	projDrag statenav.SidebarVerticalDragState
	sessDrag statenav.SidebarSessionDragState

	HoverCard  statenav.SidebarHoverCardState
	Shortcuts  statenav.SidebarShortcutsUIState
	RailMeter  kit.RailMeterPopoverState
	Groups     statenav.SessionGroupsState
	Reactive   *statenav.SidebarReactiveSignals
	sessionIdx sessionIndexCache
}

func (s *SessionListState) ensureReactive() *statenav.SidebarReactiveSignals {
	if s == nil {
		return nil
	}
	if s.Reactive == nil {
		s.Reactive = statenav.NewSidebarReactiveSignals()
	}
	return s.Reactive
}

// Rename 返回当前打开的会话重命名弹窗状态（主线程只读）。
func (s *SessionListState) Rename() *statenav.SessionRenameState {
	if s == nil {
		return nil
	}
	return s.rename
}

// OpenRename 在主线程打开会话重命名弹窗并递增侧栏菜单信号。
func (s *SessionListState) OpenRename(st *statenav.SessionRenameState) {
	if s == nil {
		return
	}
	s.rename = st
	s.ensureReactive().BumpMenus()
}

// CloseRename 在主线程关闭会话重命名弹窗并递增侧栏菜单信号。
func (s *SessionListState) CloseRename() {
	if s == nil || s.rename == nil {
		return
	}
	s.rename = nil
	s.ensureReactive().BumpMenus()
}

// CloseRenameIf 仅当当前重命名弹窗仍为 expected 实例时关闭并递增侧栏菜单信号。
func (s *SessionListState) CloseRenameIf(expected *statenav.SessionRenameState) bool {
	if s == nil || expected == nil || s.rename != expected {
		return false
	}
	s.rename = nil
	s.ensureReactive().BumpMenus()
	return true
}

// ConfirmDelete 返回当前打开的会话删除确认弹窗状态（主线程只读）。
func (s *SessionListState) ConfirmDelete() *statenav.SessionDeleteState {
	if s == nil {
		return nil
	}
	return s.confirmDelete
}

// OpenDeleteConfirm 在主线程打开会话删除确认弹窗并递增侧栏菜单信号。
func (s *SessionListState) OpenDeleteConfirm(st *statenav.SessionDeleteState) {
	if s == nil {
		return
	}
	s.confirmDelete = st
	s.ensureReactive().BumpMenus()
}

// CloseDeleteConfirm 在主线程关闭会话删除确认弹窗并递增侧栏菜单信号。
func (s *SessionListState) CloseDeleteConfirm() {
	if s == nil || s.confirmDelete == nil {
		return
	}
	s.confirmDelete = nil
	s.ensureReactive().BumpMenus()
}

// CloseDeleteConfirmIf 仅当当前删除确认弹窗仍为 expected 实例时关闭并递增侧栏菜单信号。
func (s *SessionListState) CloseDeleteConfirmIf(expected *statenav.SessionDeleteState) bool {
	if s == nil || expected == nil || s.confirmDelete != expected {
		return false
	}
	s.confirmDelete = nil
	s.ensureReactive().BumpMenus()
	return true
}

// CloseDialogsForWindow 清理归属指定窗口的会话重命名与删除确认弹窗，并统一递增一次侧栏菜单信号。
func (s *SessionListState) CloseDialogsForWindow(win *WindowScope) bool {
	if s == nil || win == nil {
		return false
	}
	closed := false
	if s.rename != nil && win.OwnsSharedConfirm(s.rename.WindowID) {
		s.rename = nil
		closed = true
	}
	if s.confirmDelete != nil && win.OwnsSharedConfirm(s.confirmDelete.WindowID) {
		s.confirmDelete = nil
		closed = true
	}
	if closed {
		s.ensureReactive().BumpMenus()
	}
	return closed
}

// ProjDrag 返回项目行垂直拖拽状态的值快照（主线程只读）。
func (s *SessionListState) ProjDrag() statenav.SidebarVerticalDragState {
	if s == nil {
		return statenav.SidebarVerticalDragState{}
	}
	return s.projDrag
}

// ProjDragRef 返回项目行垂直拖拽状态指针，供侧栏手势绑定与 DragY 信号复用。
func (s *SessionListState) ProjDragRef() *statenav.SidebarVerticalDragState {
	if s == nil {
		return nil
	}
	return &s.projDrag
}

// SessDrag 返回会话行拖拽状态的值快照（主线程只读）。
func (s *SessionListState) SessDrag() statenav.SidebarSessionDragState {
	if s == nil {
		return statenav.SidebarSessionDragState{}
	}
	return s.sessDrag
}

// SessDragRef 返回会话行拖拽状态指针，供侧栏会话拖拽手势绑定与 DragY 信号复用。
func (s *SessionListState) SessDragRef() *statenav.SidebarSessionDragState {
	if s == nil {
		return nil
	}
	return &s.sessDrag
}

// ResetSessDrag 清空会话行拖拽瞬态并保留复用的 DragY 信号指针。
func (s *SessionListState) ResetSessDrag() {
	if s == nil {
		return
	}
	s.sessDrag.ResetPreservingSignal()
}

// CancelAllDrags 安全清空项目、会话与逻辑分组三路侧栏拖拽态（完整保留复用的 DragY 信号指针）并统一递增拖拽信号。
func (s *SessionListState) CancelAllDrags() {
	if s == nil {
		return
	}
	s.projDrag.ResetPreservingSignal()
	s.sessDrag.ResetPreservingSignal()
	s.Groups.Drag.ResetPreservingSignal()
	s.ensureReactive().BumpDrag()
}

// SidebarSignals 惰性创建并返回侧栏域细粒度主线程响应式信号集合。
func (a *App) SidebarSignals() *statenav.SidebarReactiveSignals {
	if a == nil {
		return nil
	}
	return a.SessionList.ensureReactive()
}

// IsSidebarResizerDragging 响应式返回侧栏边缘分隔条是否正处于拖拽调宽态。
func (a *App) IsSidebarResizerDragging() bool {
	if l := a.LayoutSignals(); l != nil {
		return l.IsSidebarResizerDragging()
	}
	return false
}

// SetSidebarResizerDragging 更新侧栏边缘分隔条拖拽态信号（仅由侧栏所有者调用）。
func (a *App) SetSidebarResizerDragging(dragging bool) {
	if l := a.LayoutSignals(); l != nil {
		l.SetSidebarResizerDragging(dragging)
	}
}

// DismissSidebarHoverCard 安全收起侧栏会话/项目悬停预览卡（用于失焦、滚动、弹窗/菜单打开与拖拽打断等场景）。
// 仅清空展示与待打开身份并通过 SidebarSignals 卸载卡片节点；
// 严禁清零 ShownRect、严禁重置 MeasuredHSig 为 0、严禁将 LeavingSig 反转回 false，
// 避免节点尚未卸载前坐标跳回左上角 (0,0) 或已淡出旧卡复活闪现。
func (a *App) DismissSidebarHoverCard() {
	hc := &a.SessionList.HoverCard
	hadHover := hc.HoverKind != statenav.HoverCardNone || hc.HoverID != "" ||
		hc.ShownKind != statenav.HoverCardNone || hc.ShownID != "" || hc.Leaving
	hc.HoverGen++
	hc.LeaveGen++
	hc.DismissGen++
	hc.HoverKind = statenav.HoverCardNone
	hc.HoverID = ""
	hc.HoverRect = ui.Rect{}
	hc.HoverSince = time.Time{}
	hc.ShownKind = statenav.HoverCardNone
	hc.ShownID = ""
	hc.Leaving = false
	hc.LeaveSince = time.Time{}
	hc.SeenThisFrame = false

	rm := &a.SessionList.RailMeter
	hadRail := rm.ShownID != ""
	rm.ShownID = ""

	if hadHover {
		a.SidebarSignals().ApplyHoverCard(hc.ShownKind, hc.ShownID, hc.ShownRect)
	}
	if hadRail {
		a.SidebarSignals().BumpRailMeter()
	}
}

// CloseSessionMenu 关闭侧栏会话右键菜单。
func (a *App) CloseSessionMenu() {
	a.SessionList.Menu = nil
	a.SidebarSignals().BumpMenus()
}

// HasSessionDialog 判断是否存在打开中的会话重命名或删除确认框。
func (a *App) HasSessionDialog() bool {
	return a.SessionList.rename != nil || a.SessionList.confirmDelete != nil
}

// HasProjectDialog 判断是否存在打开中的项目文件夹管理、移除确认或新建项目对话框。
func (a *App) HasProjectDialog() bool {
	return a.Workspace.ProjectFoldersModal != "" ||
		a.Workspace.ProjectRemoveConfirm != nil ||
		a.Workspace.ProjectCreate != nil
}

// CurrentView 返回当前激活会话对应的视图；处于新对话空白页时返回草稿视图。
func (a *App) CurrentView() *SessionView {
	if a.CurrentID == "" {
		return a.draft
	}
	return a.Views[a.CurrentID]
}

// IsRunning 报告指定会话当前是否有正在执行的模型轮次。
func (a *App) IsRunning(sessionID string) bool {
	view := a.Views[sessionID]
	return view != nil && view.Cancel != nil
}

// FindSession 按会话 ID 只读查询摘要副本，与集合变更入口共用定位逻辑且不暴露底层切片元素地址。
func (a *App) FindSession(id string) (session.Summary, bool) {
	idx := a.sessionIndexByID(id)
	if idx < 0 {
		return session.Summary{}, false
	}
	return a.Sessions[idx], true
}

// SessionActivity 返回会话的完成/失败角标状态。
func (a *App) SessionActivity(id string) statenav.SessionActivity {
	if a.SessionList.Activity == nil {
		return statenav.ActivityNone
	}
	return a.SessionList.Activity[id]
}

// OpenSettings 在主窗口打开设置并同步互斥浮层；空分组保留上次浏览位置。
func (a *App) OpenSettings(section statenav.SettingsSectionID) {
	mainWin := a.MainWindow()
	mainWin.CloseTransientPopovers()
	mainWin.CmdK.Close()
	if section != "" {
		a.Settings.SetSection(section)
	}
	a.Settings.SetOpen(true)
}

// CloseSettings 关闭设置及主窗口内打开的模型菜单，同步细粒度信号和浮层可见性。
func (a *App) CloseSettings() {
	if !a.Settings.IsOpen() {
		return
	}
	a.MainWindow().CloseAllModelMenus()
	a.Settings.SetOpen(false)
}

// OpenPluginRailPage 在主窗口打开指定插件活动栏独立页，并同步收起扩展中心页、设置弹窗与主窗临时浮层。
func (a *App) OpenPluginRailPage(pageID string) {
	if a == nil {
		return
	}
	if pageID == "" {
		a.LeavePluginRailPage()
		return
	}
	mainWin := a.MainWindow()
	mainWin.ActivePluginRailPage = pageID
	if fn := mainWin.OnRailPageChange; fn != nil {
		fn(pageID)
	}
	a.CloseSettings()
	mainWin.CmdK.Close()
	mainWin.CloseTransientPopovers()
	a.AgentRuntime.LeaveExtensions()
	a.SyncStageNav()
	a.SidebarSignals().BumpSessions()
	a.SidebarSignals().BumpShortcuts()
}

// LeavePluginRailPageQuiet 静默退出主窗口插件独立页并复位面板作用域，供复合事务阶段 1 清态，严禁触发信号通知或面板重算。
func (a *App) LeavePluginRailPageQuiet() {
	if a == nil {
		return
	}
	mainWin := a.MainWindow()
	mainWin.ActivePluginRailPage = ""
	a.SetPanelScope(nil)
	if fn := mainWin.OnRailPageResetQuiet; fn != nil {
		fn()
	}
}

// LeavePluginRailPage 退出主窗口当前插件活动栏独立页并回到聊天视图。
func (a *App) LeavePluginRailPage() {
	if a != nil {
		mainWin := a.MainWindow()
		mainWin.ActivePluginRailPage = ""
		if fn := mainWin.OnRailPageChange; fn != nil {
			fn("")
		}
		a.SyncStageNav()
		a.SidebarSignals().BumpSessions()
		a.SidebarSignals().BumpShortcuts()
	}
}

// PanelScope 是插件独立页借给右侧面板的作用域：面板按 Key 分开记住标签布局，文件、git 与预览以选中项目的目录为根。
type PanelScope struct {
	// Key 是 PanelScopeKey 合成的作用域键，在面板里代替会话 ID。
	Key string
	// Owner 是声明作用域的插件 ID：Sessions 里只有此刻属于它的会话算数，见 PanelScopeSessions。
	Owner string
	// Projects 是面板顶部能切换的项目，按显示顺序；Dir 是选中项目的目录，没有项目或用户选了「全部项目」时为空。
	Projects []PanelScopeProject
	Dir      string
	// Default 是页面给的默认项目目录。Manual 为真表示用户手动切过项目，之后面板不再跟着 Default 走。
	Default string
	Manual  bool
	// Sessions 是页面声明的会话，可能含还没进会话列表或不属于 Owner 的；读取走 PanelScopeSessions。
	Sessions []PanelScopeSession
	// AddProject 非 nil 时，面板顶部的项目菜单末尾给一项「添加工作项目」，点了调它（由页面自己选目录、加进去）。
	AddProject func()
}

// PanelScopeProject 是作用域里一个可切换的项目：ID 是对应的 Plume 项目（可为空），Dir 是绝对路径。
type PanelScopeProject struct {
	ID, Name, Dir string
}

// PanelScopeSession 是作用域里的一个会话：Label 给用户看（例如「拍档 · 项目」），Member 是它所属的成员，
// Dir 是它所在项目的目录（空表示不属于任何项目）；后台任务面板按成员或项目筛选时用后两者。
type PanelScopeSession struct {
	ID, Label, Member, Dir string
}

const panelScopeKeyPrefix = "scope:"

// PanelScopeKey 合成插件独立页 pageID 里 key 那个对象的面板作用域键；带固定前缀，不会与会话 ID 冲突。
func PanelScopeKey(pageID, key string) string { return panelScopeKeyPrefix + pageID + "#" + key }

// IsPanelScopeKey 报告 id 是 PanelScopeKey 合成的作用域键，而不是会话 ID。
func IsPanelScopeKey(id string) bool { return strings.HasPrefix(id, panelScopeKeyPrefix) }

// SetPanelScope 让右侧面板改为跟随插件独立页的作用域（组合根设置），从页面给的默认项目开始；传 nil 恢复跟随当前对话。
func (a *App) SetPanelScope(scope *PanelScope) {
	if a == nil {
		return
	}
	if scope == nil {
		a.panelScope = nil
		return
	}
	cp := *scope
	cp.Manual = false
	cp.Dir = cp.defaultDir()
	a.panelScope = &cp
}

// PanelScope 返回插件独立页此刻借用面板的作用域；没借用时为 nil。调用方只读，改动走 RefreshPanelScope 与 SelectPanelScopeProject。
func (a *App) PanelScope() *PanelScope {
	if a == nil {
		return nil
	}
	return a.panelScope
}

// PanelScopeAllProjects 报告面板此刻是否借给 key 这个作用域、且选的是「全部项目」（有项目可选但没选中哪一个）：
// 这时文件和 Git 页没有目录可看，页面上提示去顶部选一个项目。
func (a *App) PanelScopeAllProjects(key string) bool {
	sc := a.PanelScope()
	return sc != nil && key != "" && sc.Key == key && sc.Dir == "" && len(sc.Projects) > 0
}

// RefreshPanelScope 用页面新声明的项目、默认项目与会话更新同一个作用域：没手动切过项目时跟着新的默认项目走，
// 手动选的项目被移出列表时退回默认。返回选中的目录是否变了；作用域不是 next.Key 时不动。
func (a *App) RefreshPanelScope(next PanelScope) bool {
	sc := a.PanelScope()
	if sc == nil || sc.Key != next.Key {
		return false
	}
	prev := sc.Dir
	sc.Owner, sc.AddProject = next.Owner, next.AddProject
	sc.Projects, sc.Default, sc.Sessions = next.Projects, next.Default, next.Sessions
	// 手动选了「全部项目」（Dir 为空）时保留；手动选的项目被移出列表时退回默认。
	if !sc.Manual || sc.Dir != "" && !sc.hasProject(sc.Dir) || len(sc.Projects) == 0 {
		sc.Manual = false
		sc.Dir = sc.defaultDir()
	}
	return sc.Dir != prev
}

// SelectPanelScopeProject 把借用面板的作用域切到项目 dir（须是作用域里的项目），并记为用户手动选择；切换了返回真。
// dir 为空表示「全部项目」：后台任务与终端汇总所有项目，文件与 git 没有单个项目可看。
func (a *App) SelectPanelScopeProject(dir string) bool {
	sc := a.PanelScope()
	if sc == nil || sc.Dir == dir || dir != "" && !sc.hasProject(dir) || dir == "" && len(sc.Projects) == 0 {
		return false
	}
	sc.Dir, sc.Manual = dir, true
	return true
}

// PanelScopeProjectOf 返回借用面板的作用域里包含 path 的项目目录：先按项目目录找最深的那个，
// 再按作用域会话实际所在的目录（例如会话自己的工作树）找；都不包含时返回空串。
func (a *App) PanelScopeProjectOf(path string) string {
	sc := a.PanelScope()
	if sc == nil || !filepath.IsAbs(path) {
		return ""
	}
	best, bestLen := "", -1
	consider := func(root, dir string) {
		if root != "" && len(root) > bestLen && workspace.WithinOrIs(root, path) {
			best, bestLen = dir, len(root)
		}
	}
	for _, p := range sc.Projects {
		consider(p.Dir, p.Dir)
	}
	if best == "" {
		for _, s := range a.PanelScopeSessions() {
			if s.Dir != "" {
				consider(a.SessionCWD(s.ID), s.Dir)
			}
		}
	}
	return best
}

// PanelScopeSessions 返回借用面板的作用域里此刻属于声明插件的会话，按声明顺序。每次现查会话列表：
// 会话刚开、还没进列表时先不算，进了列表就算，不用等页面重新声明；归档的、子会话和别人的会话不算。
func (a *App) PanelScopeSessions() []PanelScopeSession {
	sc := a.PanelScope()
	if sc == nil {
		return nil
	}
	var out []PanelScopeSession
	for _, s := range sc.Sessions {
		if _, ok := a.OwnedSession(sc.Owner, s.ID); ok {
			out = append(out, s)
		}
	}
	return out
}

// PanelScopeShownSessions 是面板此刻按顶部项目选择要汇总的会话：选了某个项目时只算在那个项目里的会话，
// 选「全部项目」（或作用域没有项目）时与 PanelScopeSessions 相同。
func (a *App) PanelScopeShownSessions() []PanelScopeSession {
	all := a.PanelScopeSessions()
	sc := a.PanelScope()
	if sc == nil || sc.Dir == "" {
		return all
	}
	var out []PanelScopeSession
	for _, s := range all {
		if s.Dir == sc.Dir {
			out = append(out, s)
		}
	}
	return out
}

// OwnedSession 返回插件 owner 自己的顶层会话摘要：会话已在列表里、没归档、不是子会话且归属 owner 时才为真。
// 只读校验，不补载任何状态；owner 为空时一律为假。
func (a *App) OwnedSession(owner, sessionID string) (session.Summary, bool) {
	owner, sessionID = strings.TrimSpace(owner), strings.TrimSpace(sessionID)
	if a == nil || owner == "" || sessionID == "" {
		return session.Summary{}, false
	}
	sum, ok := a.FindSession(sessionID)
	if !ok || sum.Archived || strings.TrimSpace(sum.ParentSessionID) != "" || !strings.EqualFold(strings.TrimSpace(sum.Owner), owner) {
		return session.Summary{}, false
	}
	return sum, true
}

func (sc *PanelScope) hasProject(dir string) bool {
	if dir == "" {
		return false
	}
	for _, p := range sc.Projects {
		if p.Dir == dir {
			return true
		}
	}
	return false
}

// defaultDir 返回作用域该选中的目录：默认项目在列表里就用它，否则用第一个项目；没有项目时为空。
func (sc *PanelScope) defaultDir() string {
	if sc.hasProject(sc.Default) {
		return sc.Default
	}
	if len(sc.Projects) > 0 {
		return sc.Projects[0].Dir
	}
	return ""
}

// scopeFor 返回 id 对应的借用作用域；id 不是此刻生效的作用域键时为 nil。
func (a *App) scopeFor(id string) *PanelScope {
	if sc := a.PanelScope(); sc != nil && id != "" && id == sc.Key {
		return sc
	}
	return nil
}

// scopeProject 返回作用域选中项目对应的 Plume 项目；选中的目录不是 Plume 项目时为 nil。
func (a *App) scopeProject(sc *PanelScope) *project.Project {
	for _, p := range sc.Projects {
		if p.Dir != sc.Dir {
			continue
		}
		if found, _ := a.FindProject(p.ID); p.ID != "" && found != nil {
			return found
		}
		break
	}
	if sc.Dir == "" {
		return nil
	}
	found, _ := a.FindProjectByPath(sc.Dir)
	return found
}

// PanelSessionID 返回右侧面板此刻跟随的会话：插件页借用面板时是作用域键，否则就是当前对话 CurrentID。
func (a *App) PanelSessionID() string {
	if a == nil {
		return ""
	}
	if a.panelScope != nil {
		return a.panelScope.Key
	}
	return a.CurrentID
}

// PanelActiveSessionID 与 PanelSessionID 相同，但未被插件页接管时按活动窗格取会话（分屏时即聚焦的那一侧）。
func (a *App) PanelActiveSessionID() string {
	if a != nil && a.panelScope != nil {
		return a.panelScope.Key
	}
	return a.ActiveSessionID()
}

// PanelSessionCWD 返回右侧面板跟随的会话（或借用作用域选中的项目）的目录，文件、git 与终端都以它为根。
func (a *App) PanelSessionCWD() string { return a.SessionCWD(a.PanelSessionID()) }

// PanelProject 返回右侧面板跟随的会话所属的项目；借用作用域时是选中项目对应的 Plume 项目。
func (a *App) PanelProject() *project.Project { return a.ProjectForSession(a.PanelSessionID()) }
