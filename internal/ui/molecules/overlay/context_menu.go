// context_menu.go 提供基于指针坐标定位的通用右键上下文菜单壳层（ContextMenu），供文件树、输入框、终端与卡片复用。
package overlay

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// ContextMenuSpec 描述在指定屏幕坐标弹出的右键菜单。
type ContextMenuSpec struct {
	Key          string
	Open         func() bool
	Point        ui.Point
	Width        float32 // 0 时默认 PopoverWidthCompact
	Label        string
	MotionPreset MotionPreset
	ClosePolicy  ClosePolicy
	OnClose      func()
	Body         func()
}

// ContextMenu 在 spec.Point 处渲染右键上下文菜单，自动避让窗口边界并响应 Esc/点外关闭。
func ContextMenu(p theme.Palette, spec ContextMenuSpec) {
	if spec.Body == nil {
		return
	}
	w := spec.Width
	if w <= 0 {
		w = PopoverWidthCompact
	}
	Popover(p, PopoverSpec{
		Key:          spec.Key,
		Open:         spec.Open,
		FromPoint:    true,
		Point:        spec.Point,
		Placement:    PlacementBottom,
		Align:        AlignStart,
		Width:        w,
		MaxHeight:    PopoverMaxHeight,
		Role:         ui.RoleMenu,
		Label:        spec.Label,
		MotionPreset: spec.MotionPreset,
		ClosePolicy:  spec.ClosePolicy,
		OnClose:      spec.OnClose,
		Body: func(_ ui.Element) {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(spec.Body)
		},
	})
}
