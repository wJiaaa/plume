// context_menu.go 提供基于 overlay.Popover 的坐标点右键菜单触发器与 keyed 宿主控制器，
// 供文件树、交付浮层、面板标签页、附件芯片与生图卡片等纯业务右键菜单统一复用。
package overlay

import (
	"fmt"
	"runtime"

	"github.com/egoist/mygo/ui"
)

// IsContextMenuPress 判断指针事件是否为上下文菜单触发手势（鼠标右键，或 macOS 下 Ctrl+左键）。
func IsContextMenuPress(ev ui.PointerEvent) bool {
	if ev.Kind != ui.PointerPress {
		return false
	}
	if ev.Button == 1 {
		return true
	}
	return runtime.GOOS == "darwin" && ev.Button == 0 && ev.Mods == ui.Ctrl
}

// BindRightClick 通过 MyGo 原生右键通道（OnMenuPress + 空 ContextMenu）挂载触发回调：
// 既保留右键、macOS Ctrl+左键、触屏长按、Shift+F10/Menu 键与既有 OnMenuPress 链，
// 又以空菜单截断向祖先 ContextMenu（如可选区聊天流）的冒泡且不弹出空系统/自绘菜单。
func BindRightClick(el ui.Element, onOpen func(ui.Point)) ui.Element {
	if onOpen == nil {
		return el
	}
	c := ui.Current()
	var pressedAt ui.Point
	hasPressedAt := false
	return el.OnMenuPress(func(at ui.Point) {
		pressedAt = at
		hasPressedAt = true
		if c != nil {
			// 若本次右键被更内层子元素的 ContextMenu 截获，本轮结束后清掉残留坐标，
			// 避免后续在当前元素按 Shift+F10/Menu 键时误用旧指针位置。
			c.Post(func() { hasPressedAt = false })
		}
	}).ContextMenu(func(*ui.Menu) {
		pt := pressedAt
		if !hasPressedAt {
			r := ui.Untrack(el.Bounds)
			pt = ui.Point{X: r.X + r.W/2, Y: r.Y + min(r.H, 32)}
		}
		hasPressedAt = false
		if c != nil {
			// 因为 ContextMenu 回调运行在 MyGo 内部 reactive.NewWatch 计算阶段，
			// 延后到 c.Post 触发 onOpen 以避免在计算期写入状态信号。
			c.Post(func() {
				if el.Valid() {
					onOpen(pt)
				}
			})
			return
		}
		ui.Untrack(func() struct{} {
			onOpen(pt)
			return struct{}{}
		})
	})
}

// PointMenuState 保存当前展开坐标点右键菜单的序号、窗口锚点坐标、无障碍标签与业务载荷。
type PointMenuState[T any] struct {
	Seq   uint64
	Point ui.Point
	Label string
	Data  T
}

// PointMenuController 托管单个作用域内共享的坐标点右键菜单状态（如虚拟列表或卡片组共用 1 个宿主）。
type PointMenuController[T any] struct {
	sig *ui.Signal[*PointMenuState[T]]
	seq uint64
}

// NewPointMenuController 创建坐标点右键菜单控制器（须在视图构建期调用）。
func NewPointMenuController[T any]() *PointMenuController[T] {
	return &PointMenuController[T]{
		sig: ui.NewSignal[*PointMenuState[T]](nil),
	}
}

// Open 在指定窗口坐标处展开右键菜单；连续在不同目标上右键会递增序号并切换至新坐标。
func (c *PointMenuController[T]) Open(pt ui.Point, label string, data T) {
	if c == nil || c.sig == nil {
		return
	}
	c.seq++
	c.sig.Set(&PointMenuState[T]{
		Seq:   c.seq,
		Point: pt,
		Label: label,
		Data:  data,
	})
}

// Close 关闭当前展开的右键菜单。
func (c *PointMenuController[T]) Close() {
	if c == nil || c.sig == nil {
		return
	}
	if c.sig.Peek() != nil {
		c.sig.Set(nil)
	}
}

// IsOpen 返回当前是否处于展开态（不订阅信号）。
func (c *PointMenuController[T]) IsOpen() bool {
	return c != nil && c.sig != nil && c.sig.Peek() != nil
}

// Host 挂载共享的 PopoverHostKeyed 右键菜单宿主；width<=0 时默认使用 PopoverWidthCompact。
func (c *PointMenuController[T]) Host(key string, width float32, body func(data T, closeMenu func())) {
	if c == nil || c.sig == nil {
		return
	}
	if width <= 0 {
		width = PopoverWidthCompact
	}
	PopoverHostKeyed(func() string {
		st := c.sig.Get()
		if st == nil {
			return ""
		}
		return fmt.Sprintf("%s-%d", key, st.Seq)
	}, PopoverHostOptions{}, func(activeKey string) {
		st := c.sig.Peek()
		if st == nil {
			return
		}
		closeMenu := c.Close
		lbl := st.Label
		data := st.Data
		Popover(PopoverSpec{
			Key:       activeKey,
			FromPoint: true,
			Point:     st.Point,
			Placement: PlacementBottom,
			Align:     AlignStart,
			Width:     width,
			MaxHeight: PopoverMaxHeight,
			Surface:   SurfaceMenu,
			Role:      ui.RoleMenu,
			Label:     func() string { return lbl },
			OnClose:   closeMenu,
			Body: func(ui.Element) {
				if body != nil {
					body(data, closeMenu)
				}
			},
		})
	})
}
