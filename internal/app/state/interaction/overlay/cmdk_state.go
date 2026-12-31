// cmdk_state.go 承载单窗口 Cmd+K 快速命令面板（CmdKUIState）的开关、搜索词与键盘高亮响应式状态。
package overlay

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

// CmdKUIState 封装单个窗口 Cmd+K 快速命令面板的开关、搜索词、键盘高亮下标与滚动状态（主线程独占）。
type CmdKUIState struct {
	open        bool
	Query       string
	PrevQuery   string
	Active      int
	InputHandle ui.Element
	Scroll      *ui.ScrollState
	openSig     *ui.Signal[bool]
	querySig    *ui.Signal[string]
	activeSig   *ui.Signal[int]
}

// IsOpen 非追踪报告本窗口 Cmd+K 快速命令面板是否处于展开态。
func (ck *CmdKUIState) IsOpen() bool {
	return ck != nil && ck.open
}

// WatchOpen 响应式订阅本窗口 Cmd+K 快速命令面板展开态。
func (ck *CmdKUIState) WatchOpen() bool {
	if ck == nil {
		return false
	}
	return kit.WatchLazySignal(&ck.openSig, ck.open)
}

// SetOpen 在主线程更新本窗口 Cmd+K 展开态并同步原生信号。
func (ck *CmdKUIState) SetOpen(open bool) {
	if ck != nil {
		kit.SetLazySignal(&ck.open, &ck.openSig, open)
	}
}

// WatchQuery 响应式订阅本窗口 Cmd+K 搜索词。
func (ck *CmdKUIState) WatchQuery() string {
	if ck == nil {
		return ""
	}
	return kit.WatchLazySignal(&ck.querySig, ck.Query)
}

// QuerySignal 惰性初始化并返回 Cmd+K 搜索词信号，供输入框双向绑定。
func (ck *CmdKUIState) QuerySignal() *ui.Signal[string] {
	if ck == nil {
		return nil
	}
	if ck.querySig == nil {
		ck.querySig = ui.NewSignal(ck.Query)
	}
	return ck.querySig
}

// SetQuery 在主线程更新本窗口 Cmd+K 搜索词并同步原生信号。
func (ck *CmdKUIState) SetQuery(q string) {
	if ck != nil {
		kit.SetLazySignal(&ck.Query, &ck.querySig, q)
	}
}

// WatchActive 响应式订阅本窗口 Cmd+K 高亮条目下标。
func (ck *CmdKUIState) WatchActive() int {
	if ck == nil {
		return 0
	}
	return kit.WatchLazySignal(&ck.activeSig, ck.Active)
}

// ActiveSignal 惰性初始化并返回 Cmd+K 高亮下标信号。
func (ck *CmdKUIState) ActiveSignal() *ui.Signal[int] {
	if ck == nil {
		return nil
	}
	if ck.activeSig == nil {
		ck.activeSig = ui.NewSignal(ck.Active)
	}
	return ck.activeSig
}

// SetActive 在主线程更新本窗口 Cmd+K 高亮条目下标并同步原生信号。
func (ck *CmdKUIState) SetActive(idx int) {
	if ck != nil {
		kit.SetLazySignal(&ck.Active, &ck.activeSig, idx)
	}
}

// OpenFresh 清空旧搜索词、高亮游标与滚动偏移后以安全顺序打开 Cmd+K 面板。
func (ck *CmdKUIState) OpenFresh() {
	if ck == nil {
		return
	}
	kit.EnsureScroll(&ck.Scroll).ScrollTo(0, 0)
	ck.PrevQuery = ""
	ck.SetQuery("")
	ck.SetActive(0)
	ck.SetOpen(true)
}

// Close 关闭本窗口 Cmd+K 快速命令面板并同步原生信号。
func (ck *CmdKUIState) Close() {
	ck.SetOpen(false)
}

// Reset 原地清空 Cmd+K 状态，保持底层信号指针稳定，严防结构体值覆写切断订阅。
func (ck *CmdKUIState) Reset() {
	if ck == nil {
		return
	}
	// 因为输入框与浮层可能已绑定信号指针，所以逐项推零值而非重置结构体。
	ck.SetOpen(false)
	ck.SetQuery("")
	ck.PrevQuery = ""
	ck.SetActive(0)
	ck.InputHandle = ui.Element{}
	ck.Scroll = nil
}
