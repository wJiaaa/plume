// context_menu.go 提供基于指针坐标定位的通用右键上下文菜单壳层（ContextMenu），供文件树、输入框、终端与卡片复用。
package overlay

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/theme"
)

// ContextMenuSpec 描述在指定屏幕坐标弹出的右键菜单。
type ContextMenuSpec struct {
	Key     string
	Point   ui.Point
	Width   float32 // 0 时默认 PopoverWidthCompact
	Label   string
	OnClose func()
	Body    func()
}

// ContextMenu 在 spec.Point 处渲染右键上下文菜单，自动避让窗口边界并响应 Esc/点外关闭。
func ContextMenu(c *ui.Context, p theme.Palette, spec ContextMenuSpec) {
	if spec.Body == nil {
		return
	}
	w := spec.Width
	if w <= 0 {
		w = PopoverWidthCompact
	}
	Popover(c, p, PopoverSpec{
		Key:          spec.Key,
		FromPoint:    true,
		Point:        spec.Point,
		Placement:    PlacementBottom,
		Align:        AlignStart,
		Width:        w,
		MaxHeight:    PopoverMaxHeight,
		Role:         ui.RoleMenu,
		Label:        spec.Label,
		HandleEscape: true,
		OnClose:      spec.OnClose,
		Body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(spec.Body)
		},
	})
}
