// projects_state.go 定义侧栏项目域私有告警去重表、项目分页计数、拖拽元素句柄与项目/分支弹层句柄容器。
// 核心入口为 ViewState。
package projects

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

// ViewState 持有侧栏项目域私有视图缓存、告警去重表与 DOM 元素句柄（全字段包内私有，经 Host.ViewState 懒初始化与跨重接线保活）。
type ViewState struct {
	noticeSigs              map[string]string
	shownByProject          map[string]int
	projEls                 map[string]ui.Element
	projRects               map[string]ui.Rect
	projectMenuAnchorHandle ui.Element
	projectPickerQuery      string
	projectSearchHandle     ui.Element
	projectPickerScroll     *ui.ScrollState
	projectEditName         string
	projectEditInput        ui.Element
	branchChipHandle        ui.Element
	branchMenuQuery         string
	branchMenuScroll        *ui.ScrollState
	branchSearchHandle      ui.Element
}

// ResetNoticeSigs 清空按工作目录记录的项目配置告警去重签名，便于单测重新验证首进提醒。
func (st *ViewState) ResetNoticeSigs() {
	if st != nil {
		st.noticeSigs = nil
	}
}

func (st *ViewState) clearNoticeSig(cwd string) {
	if st != nil && st.noticeSigs != nil {
		delete(st.noticeSigs, cwd)
	}
}

func (st *ViewState) recordNoticeSigIfChanged(cwd, sig string) bool {
	if st == nil {
		return true
	}
	if st.noticeSigs == nil {
		st.noticeSigs = map[string]string{}
	}
	if st.noticeSigs[cwd] == sig {
		return false
	}
	st.noticeSigs[cwd] = sig
	return true
}

// ShownCount 返回指定项目当前的会话分页展示上限（不低于 minCount）。
func (st *ViewState) ShownCount(projectID string, minCount int) int {
	if st == nil || st.shownByProject == nil {
		return minCount
	}
	if n := st.shownByProject[projectID]; n > minCount {
		return n
	}
	return minCount
}

// SetShownCount 设置指定项目的会话分页展示上限。
func (st *ViewState) SetShownCount(projectID string, count int) {
	if st == nil || projectID == "" {
		return
	}
	if st.shownByProject == nil {
		st.shownByProject = map[string]int{}
	}
	st.shownByProject[projectID] = count
}

// ProjectEl 按项目 ID 读取侧栏项目分组容器的活体元素句柄。
func (st *ViewState) ProjectEl(id string) (ui.Element, bool) {
	if st == nil || st.projEls == nil {
		return ui.Element{}, false
	}
	el, ok := st.projEls[id]
	return el, ok
}

// ProjectFallbackRectCount 返回项目行回退几何表的当前条目数。
func (st *ViewState) ProjectFallbackRectCount() int {
	if st == nil {
		return 0
	}
	return len(st.projRects)
}

// ProjectPickerScroll 返回工作区项目选择器弹层的滚动状态，首次访问时惰性创建。
func (st *ViewState) ProjectPickerScroll() *ui.ScrollState {
	if st == nil {
		return ui.NewScrollState()
	}
	return kit.EnsureScroll(&st.projectPickerScroll)
}

// ProjectEditName 返回项目编辑弹窗当前输入的名称草稿。
func (st *ViewState) ProjectEditName() string {
	if st == nil {
		return ""
	}
	return st.projectEditName
}

// SetProjectEditName 更新项目编辑弹窗当前输入的名称草稿。
func (st *ViewState) SetProjectEditName(name string) {
	if st != nil {
		st.projectEditName = name
	}
}

// BranchMenuScroll 返回 Git 分支切换弹层的滚动状态，首次访问时惰性创建。
func (st *ViewState) BranchMenuScroll() *ui.ScrollState {
	if st == nil {
		return ui.NewScrollState()
	}
	return kit.EnsureScroll(&st.branchMenuScroll)
}
