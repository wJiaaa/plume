// navigator.go 实现跨越原生角色、本体文件与外部插件分节的统一键盘导航与 IME 组合态礼让状态机。
package mentions

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/pane"
)

// NavAction 表示单次键盘事件在 @ 提及浮层上的处理结果。
type NavAction struct {
	Handled   bool
	Dismissed bool
	Accepted  *pane.AcItem
	Active    int
}

// Navigator 维护 @ 提及浮层跨所有分区的统一活动下标与循环上下导航状态（主线程独占，零锁）。
type Navigator struct {
	items  []pane.AcItem
	active int
	open   bool
}

// NewNavigator 构造初始关闭态的提及键盘导航器。
func NewNavigator() *Navigator {
	return &Navigator{}
}

// Sync 更新当前聚合候选项并保持合法活动下标；当 resetActive 为 true 时重置高亮到首项。
func (n *Navigator) Sync(items []pane.AcItem, open, resetActive bool) {
	if n == nil {
		return
	}
	n.items = items
	n.open = open && len(items) > 0
	if !n.open {
		n.active = 0
		return
	}
	if resetActive {
		n.active = 0
		return
	}
	n.active = min(max(n.active, 0), len(items)-1)
}

// Open 报告导航浮层当前是否处于可拦截按键的展开态。
func (n *Navigator) Open() bool {
	return n != nil && n.open && len(n.items) > 0
}

// Active 返回当前高亮条目的展平下标。
func (n *Navigator) Active() int {
	if n == nil {
		return 0
	}
	return n.active
}

// SetActive 在鼠标悬停同步时按边界钳制设置当前高亮下标。
func (n *Navigator) SetActive(idx int) bool {
	if !n.Open() || idx < 0 || idx >= len(n.items) || n.active == idx {
		return false
	}
	n.active = idx
	return true
}

// Selected 返回当前高亮条目指针，列表为空或关闭时返回 nil。
func (n *Navigator) Selected() *pane.AcItem {
	if !n.Open() || n.active < 0 || n.active >= len(n.items) {
		return nil
	}
	cp := n.items[n.active]
	return &cp
}

// HandleKey 统一处理 Up/Down 跨分节循环移动、Enter/Tab 确认与 Escape 关闭；
// 当 IME 处于组合态（composing=true）或携带修饰键时完全礼让系统输入法。
func (n *Navigator) HandleKey(key ui.Key, mods ui.Modifiers, composing bool) NavAction {
	if !n.Open() || mods != 0 || composing {
		return NavAction{}
	}
	count := len(n.items)
	switch key {
	case ui.KeyEscape:
		n.open = false
		return NavAction{Handled: true, Dismissed: true, Active: n.active}
	case ui.KeyUp:
		n.active = (n.active + count - 1) % count
		return NavAction{Handled: true, Active: n.active}
	case ui.KeyDown:
		n.active = (n.active + 1) % count
		return NavAction{Handled: true, Active: n.active}
	case ui.KeyTab, ui.KeyEnter:
		picked := n.Selected()
		n.open = false
		return NavAction{Handled: true, Accepted: picked, Active: n.active}
	default:
		return NavAction{}
	}
}
