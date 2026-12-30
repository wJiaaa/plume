// sidebar_state.go 定义侧栏共享滚动状态、分组树缓存与会话列表私有视图缓存/元素句柄容器。
// 核心入口为 SidebarScrollState、SessionTreeNode、SidebarGroupsCache 与 ViewState。
package sessions

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/session"
)

// SidebarScrollState 持有常驻侧栏与窄窗抽屉侧栏的独立滚动状态，由 sessions.Host 与 rail.Host 经壳层装配共享同一指针。
type SidebarScrollState struct {
	main   *ui.ScrollState
	drawer *ui.ScrollState
}

// Main 返回常驻侧栏的滚动状态，首次访问时惰性创建。
func (s *SidebarScrollState) Main() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return kit.EnsureScroll(&s.main)
}

// Drawer 返回窄窗抽屉侧栏的滚动状态，首次访问时惰性创建。
func (s *SidebarScrollState) Drawer() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return kit.EnsureScroll(&s.drawer)
}

// PeekMain 非惰性读取常驻侧栏滚动状态，未初始化时返回 nil。
func (s *SidebarScrollState) PeekMain() *ui.ScrollState {
	if s == nil {
		return nil
	}
	return s.main
}

// PeekDrawer 非惰性读取窄窗抽屉侧栏滚动状态，未初始化时返回 nil。
func (s *SidebarScrollState) PeekDrawer() *ui.ScrollState {
	if s == nil {
		return nil
	}
	return s.drawer
}

// SessionTreeNode 描述侧栏分组内一个顶层会话及其同组分叉/派生子会话列表。
type SessionTreeNode struct {
	Summary  session.Summary
	Children []session.Summary
}

// SidebarGroupsCache 缓存侧栏分组、排序与父子会话树，签名未变时每帧零排序零重分配。
type SidebarGroupsCache struct {
	Valid              bool
	Sig                uint64
	SessionCount       int
	GroupCount         int
	ProjectCount       int
	Pinned             []session.Summary
	PinnedTree         []SessionTreeNode
	PinnedRootIDs      []string
	ByGroup            map[string][]session.Summary
	GroupTrees         map[string][]SessionTreeNode
	GroupRootIDs       map[string][]string
	AllGroupSessions   []session.Summary
	ByProject          map[string][]session.Summary
	ProjectTrees       map[string][]SessionTreeNode
	ProjectRootIDs     map[string][]string
	AllProjectSessions []session.Summary
	Loose              []session.Summary
	LooseTree          []SessionTreeNode
	LooseRootIDs       []string
}

// ViewState 持有侧栏会话域私有视图缓存与 DOM 元素句柄（全字段包内私有，经 Host.ViewState 懒初始化与跨重接线保活）。
type ViewState struct {
	groupsCache             SidebarGroupsCache
	shownByGroup            map[string]int
	looseShown              int
	projectSortBtnHandle    ui.Element
	sessionMenuAnchorHandle ui.Element
	sessEls                 map[string]ui.Element
	sessRects               map[string]ui.Rect
	groupMenuAnchor         ui.Element
	groupEls                map[string]ui.Element
	projectsDropEl          ui.Element
	looseDropEl             ui.Element
}

func (st *ViewState) invalidateGroupsCache() {
	if st != nil {
		st.groupsCache.Valid = false
	}
}

func (st *ViewState) groupShownCount(groupID string, minCount int) int {
	if st == nil || st.shownByGroup == nil {
		return minCount
	}
	if n := st.shownByGroup[groupID]; n > minCount {
		return n
	}
	return minCount
}

func (st *ViewState) setGroupShownCount(groupID string, count int) {
	if st == nil {
		return
	}
	if st.shownByGroup == nil {
		st.shownByGroup = map[string]int{}
	}
	st.shownByGroup[groupID] = count
}

func (st *ViewState) deleteGroupShownCount(groupID string) {
	if st == nil || st.shownByGroup == nil {
		return
	}
	delete(st.shownByGroup, groupID)
}

// LooseShownCount 返回侧栏「聊天」散聊区当前展开展示的顶层会话条数上限（至少为 minCount）。
func (st *ViewState) LooseShownCount(minCount int) int {
	if st == nil || st.looseShown < minCount {
		return minCount
	}
	return st.looseShown
}

// SetLooseShownCount 更新侧栏「聊天」散聊区的分页展开条数上限。
func (st *ViewState) SetLooseShownCount(count int) {
	if st != nil {
		st.looseShown = count
	}
}

// ProjectSortBtnHandle 返回「项目」分区标题栏排序按钮的活体元素句柄。
func (st *ViewState) ProjectSortBtnHandle() ui.Element {
	if st == nil {
		return ui.Element{}
	}
	return st.projectSortBtnHandle
}

// SetProjectSortBtnHandle 更新「项目」分区标题栏排序按钮的活体元素句柄。
func (st *ViewState) SetProjectSortBtnHandle(el ui.Element) {
	if st != nil {
		st.projectSortBtnHandle = el
	}
}

// ProjectSortBtnHandleRef 返回供 ui.Element.Ref 绑定的排序按钮句柄指针。
func (st *ViewState) ProjectSortBtnHandleRef() *ui.Element {
	if st == nil {
		return nil
	}
	return &st.projectSortBtnHandle
}

// SessionMenuAnchorHandle 返回侧栏会话行「更多」菜单锚点元素的活体句柄。
func (st *ViewState) SessionMenuAnchorHandle() ui.Element {
	if st == nil {
		return ui.Element{}
	}
	return st.sessionMenuAnchorHandle
}

// SetSessionMenuAnchorHandle 更新侧栏会话行「更多」菜单锚点元素的活体句柄。
func (st *ViewState) SetSessionMenuAnchorHandle(el ui.Element) {
	if st != nil {
		st.sessionMenuAnchorHandle = el
	}
}

// ClearSessionMenuAnchorIf 仅在当前锚点仍等于 expected 时清空会话菜单锚点，防止旧行卸载误清现役锚点。
func (st *ViewState) ClearSessionMenuAnchorIf(expected ui.Element) {
	if st != nil && st.sessionMenuAnchorHandle == expected {
		st.sessionMenuAnchorHandle = ui.Element{}
	}
}

// SessionMenuAnchorHandleRef 返回供 ui.Element.Ref 绑定的会话菜单锚点句柄指针。
func (st *ViewState) SessionMenuAnchorHandleRef() *ui.Element {
	if st == nil {
		return nil
	}
	return &st.sessionMenuAnchorHandle
}

// SessionEl 按拖拽注册键读取侧栏会话行的活体元素句柄。
func (st *ViewState) SessionEl(key string) (ui.Element, bool) {
	if st == nil || st.sessEls == nil {
		return ui.Element{}, false
	}
	el, ok := st.sessEls[key]
	return el, ok
}

// SetSessionEl 登记侧栏会话行拖拽活体元素句柄。
func (st *ViewState) SetSessionEl(key string, el ui.Element) {
	if st == nil || key == "" {
		return
	}
	if st.sessEls == nil {
		st.sessEls = map[string]ui.Element{}
	}
	st.sessEls[key] = el
}

// DeleteSessionElIf 仅在映射槽位仍指向 expected 时注销会话行活体句柄。
func (st *ViewState) DeleteSessionElIf(key string, expected ui.Element) {
	if st != nil && st.sessEls != nil && st.sessEls[key] == expected {
		delete(st.sessEls, key)
	}
}

// SetSessionFallbackRects 设置无头单测未布局整列时使用的会话行回退几何表。
func (st *ViewState) SetSessionFallbackRects(rects map[string]ui.Rect) {
	if st != nil {
		st.sessRects = rects
	}
}

// SessionFallbackRectCount 返回会话行回退几何表的当前条目数。
func (st *ViewState) SessionFallbackRectCount() int {
	if st == nil {
		return 0
	}
	return len(st.sessRects)
}

// GroupEl 按逻辑分组 ID 读取对应侧栏分组容器的活体元素句柄。
func (st *ViewState) GroupEl(id string) (ui.Element, bool) {
	if st == nil || st.groupEls == nil {
		return ui.Element{}, false
	}
	el, ok := st.groupEls[id]
	return el, ok
}

// SetProjectsDropEl 登记侧栏「项目」大区的拖拽移出分组命中容器句柄。
func (st *ViewState) SetProjectsDropEl(el ui.Element) {
	if st != nil {
		st.projectsDropEl = el
	}
}

// ClearProjectsDropElIf 仅在当前句柄仍等于 expected 时注销「项目」大区拖拽命中容器。
func (st *ViewState) ClearProjectsDropElIf(expected ui.Element) {
	if st != nil && st.projectsDropEl == expected {
		st.projectsDropEl = ui.Element{}
	}
}

// SetLooseDropEl 登记侧栏「聊天」大区的拖拽移出分组命中容器句柄。
func (st *ViewState) SetLooseDropEl(el ui.Element) {
	if st != nil {
		st.looseDropEl = el
	}
}

// ClearLooseDropElIf 仅在当前句柄仍等于 expected 时注销「聊天」大区拖拽命中容器。
func (st *ViewState) ClearLooseDropElIf(expected ui.Element) {
	if st != nil && st.looseDropEl == expected {
		st.looseDropEl = ui.Element{}
	}
}
