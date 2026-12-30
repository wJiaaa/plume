// rail_state.go 定义侧栏导航区私有 DOM 锚点句柄、快捷项活体元素缓存与退场保活状态容器。
// 核心入口为 ViewState。
package rail

import "github.com/egoist/mygo/ui"

// ViewState 持有侧栏导航区私有 DOM 句柄与拖拽/进退场布局缓存（全字段包内私有，经 Host.ViewState 懒初始化与跨重接线保活）。
type ViewState struct {
	topAnchorHandle    ui.Element
	topNavAnchorHandle ui.Element
	topMoreHandle      ui.Element
	listMoreHandle     ui.Element
	itemRects          map[string]ui.Rect
	topNavRects        map[string]ui.Rect
	itemEls            map[string]ui.Element
	topNavEls          map[string]ui.Element
	orderTrack         []string
	leavingCollapses   map[string]bool
}

// TopNavAnchorHandle 返回侧栏顶部横向胶囊导航栏的活体锚点句柄。
func (st *ViewState) TopNavAnchorHandle() ui.Element {
	if st == nil {
		return ui.Element{}
	}
	return st.topNavAnchorHandle
}

// OrderTrack 返回侧栏快捷列表区当前保序追踪（含退场保活项）的拷贝。
func (st *ViewState) OrderTrack() []string {
	if st == nil || len(st.orderTrack) == 0 {
		return nil
	}
	return append([]string(nil), st.orderTrack...)
}

// LeavingCollapseCount 返回当前处于退场收拢动画保活期的快捷项数量。
func (st *ViewState) LeavingCollapseCount() int {
	if st == nil {
		return 0
	}
	return len(st.leavingCollapses)
}

func (st *ViewState) ensureLeavingCollapses() map[string]bool {
	if st.leavingCollapses == nil {
		st.leavingCollapses = make(map[string]bool)
	}
	return st.leavingCollapses
}

func (st *ViewState) setItemEl(id string, el ui.Element) {
	if st == nil || id == "" {
		return
	}
	if st.itemEls == nil {
		st.itemEls = map[string]ui.Element{}
	}
	st.itemEls[id] = el
}

func (st *ViewState) deleteItemElIf(id string, expected ui.Element) {
	if st != nil && st.itemEls != nil && st.itemEls[id] == expected {
		delete(st.itemEls, id)
	}
}

func (st *ViewState) setTopNavEl(id string, el ui.Element) {
	if st == nil || id == "" {
		return
	}
	if st.topNavEls == nil {
		st.topNavEls = map[string]ui.Element{}
	}
	st.topNavEls[id] = el
}

func (st *ViewState) deleteTopNavElIf(id string, expected ui.Element) {
	if st != nil && st.topNavEls != nil && st.topNavEls[id] == expected {
		delete(st.topNavEls, id)
	}
}
