// menu_shell.go 提供可供业务自由定制内部排布的统一菜单行壳层（MenuItemShell），
// 统一封装同心圆角、五态反馈、透明选中底、PointerHoverGate 防抢焦与固定右勾占位槽。
package overlay

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// MenuCheckSlotWidth 是菜单右侧勾选图标的固定占位槽宽，防止勾选态导致右侧元数据锯齿错位。
const MenuCheckSlotWidth float32 = 16

// MenuItemShellSpec 描述自定义菜单行壳层的交互态、间距、防抢焦与右勾槽配置。
type MenuItemShellSpec struct {
	Key                   string
	Label                 string
	LabelFunc             func() string // 可选响应式无障碍标签，非空时优先于 Label
	Tooltip               string
	Selected              bool
	SelectedFunc          func() bool // 可选响应式选中判定，非空时优先于 Selected
	Active                bool
	ActiveFunc            func() bool // 可选响应式键盘激活判定，非空时优先于 Active
	DisableHoverHighlight bool
	Danger                bool
	Disabled              bool
	Height                float32   // >0 时固定行高，否则按 Padding 与内容自适应
	Padding               []float32 // 为空时默认 (6, 8)
	Gap                   float32   // 正文与右勾槽间距，<=0 时默认 theme.Space8
	Align                 s.Alignment
	ReserveCheckSlot      bool    // 为 true 时右侧恒定预留 16px 蓝勾槽位，避免选中行挤压元数据
	CheckSize             float32 // <=0 时默认 13.5
	CheckColor            s.Color // 零值时默认 p.Accent
	NoHoverTransition     bool    // 键盘高频切项时可关闭背景色滞后
	Ref                   *ui.Element
	PointerGate           *PointerHoverGate
	OnHover               func()
	OnClick               func()
}

// MenuItemShell 渲染带统一交互底板与可选固定右勾占位槽的自定义菜单行。
// 选中行保持透明底（不与悬停态灰底粘连），悬停/键盘激活走 p.CardHover，按下走 p.Elevated。
func MenuItemShell(p theme.Palette, spec MenuItemShellSpec, body func()) ui.Element {
	rowRadius := PopoverRowRadius(p)
	hoverBg := s.Color{}
	pressBg := s.Color{}
	activeBg := p.CardHover
	switch {
	case spec.Disabled:
		activeBg = s.Transparent
	case spec.Danger:
		activeBg = p.Danger.Alpha(0.12)
		if !spec.DisableHoverHighlight {
			hoverBg = p.Danger.Alpha(0.12)
		}
		pressBg = p.Danger.Alpha(0.16)
	default:
		if !spec.DisableHoverHighlight {
			hoverBg = p.CardHover
		}
		pressBg = p.Elevated
	}

	attrs := make([]s.Attr, 0, 14)
	attrs = append(attrs,
		s.Width(s.Fill),
		s.Radius(rowRadius),
		s.Align(s.Center),
	)
	if !spec.NoHoverTransition {
		attrs = append(attrs, theme.HoverAttr(p.Animating))
	}
	if spec.Height > 0 {
		attrs = append(attrs, s.Height(spec.Height))
	}
	if len(spec.Padding) > 0 {
		attrs = append(attrs, s.Padding(spec.Padding[0], spec.Padding[1:]...))
	} else if spec.Height > 0 {
		attrs = append(attrs, s.Padding(0, theme.Space8))
	} else {
		attrs = append(attrs, s.Padding(theme.Space6, theme.Space8))
	}

	if spec.ActiveFunc != nil {
		readActive := spec.ActiveFunc
		attrs = append(attrs, s.Background(func() s.Color {
			if readActive() {
				return activeBg
			}
			return s.Transparent
		}))
	} else if spec.Active {
		attrs = append(attrs, s.Background(activeBg))
	} else {
		attrs = append(attrs, s.Background(s.Transparent))
	}

	if spec.Disabled {
		attrs = append(attrs, s.Opacity(0.45))
	} else {
		attrs = append(attrs, s.Cursor(s.CursorPointer))
		if hoverBg.IsSet() {
			attrs = append(attrs, s.Hover(s.Background(hoverBg)))
		}
		if pressBg.IsSet() {
			attrs = append(attrs, s.Pressed(s.Background(pressBg)))
		}
	}

	btn := ui.ButtonBase().Key(spec.Key).Style(attrs...).Role(ui.RoleMenuItem).Disabled(spec.Disabled)
	if spec.LabelFunc != nil {
		btn.Label(spec.LabelFunc)
	} else {
		btn.Label(spec.Label)
	}
	if !spec.Disabled {
		btn.Group()
		if spec.Tooltip != "" {
			btn.Tooltip(spec.Tooltip)
		}
		bindMenuItemHover(btn, spec.PointerGate, spec.OnHover)
	}
	if spec.Ref != nil {
		btn.Ref(spec.Ref)
	}

	gap := spec.Gap
	if gap <= 0 {
		gap = theme.Space8
	}
	align := spec.Align
	if align == 0 {
		align = s.Center
	}
	checkSize := spec.CheckSize
	if checkSize <= 0 {
		checkSize = 13.5
	}
	checkCol := spec.CheckColor
	if !checkCol.IsSet() || checkCol.A == 0 {
		checkCol = p.Accent
	}
	showCheckSlot := spec.ReserveCheckSlot || spec.Selected || spec.SelectedFunc != nil

	btn.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(align), s.Gap(gap)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				if body != nil {
					body()
				}
			})
			if showCheckSlot {
				renderMenuCheckSlot(spec.ReserveCheckSlot, spec.Selected, spec.SelectedFunc, checkSize, checkCol)
			}
		})
	})

	if !spec.Disabled && spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	return btn
}

func bindMenuItemHover(btn ui.Element, gate *PointerHoverGate, onHover func()) {
	if gate != nil {
		btn.OnHover(func(in bool) {
			if in && gate.CanHoverSelect() && onHover != nil {
				onHover()
			}
		})
		btn.OnPointerMove(func(lx, ly float32) {
			if gate.OnPointerMove(btn, lx, ly) && onHover != nil {
				onHover()
			}
		})
		return
	}
	if onHover != nil {
		btn.OnHover(func(in bool) {
			if in {
				onHover()
			}
		})
	}
}

func renderMenuCheckSlot(reserve bool, selected bool, selectedFn func() bool, size float32, col s.Color) {
	if selectedFn != nil {
		if reserve {
			ui.Box().Style(s.Width(MenuCheckSlotWidth), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Show(selectedFn, func() {
					ui.Icon(icons.Check).Style(s.Width(size), s.Height(size), s.TextColor(col), s.NoShrink(true))
				})
			})
			return
		}
		ui.Show(selectedFn, func() {
			ui.Icon(icons.Check).Style(s.Width(size), s.Height(size), s.TextColor(col), s.NoShrink(true))
		})
		return
	}
	if reserve {
		ui.Box().Style(s.Width(MenuCheckSlotWidth), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			if selected {
				ui.Icon(icons.Check).Style(s.Width(size), s.Height(size), s.TextColor(col), s.NoShrink(true))
			}
		})
		return
	}
	if selected {
		ui.Icon(icons.Check).Style(s.Width(size), s.Height(size), s.TextColor(col), s.NoShrink(true))
	}
}
