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
	CheckColor            s.Color // 零值时默认 cur.Accent
	NoHoverTransition     bool    // 键盘高频切项时可关闭背景色滞后
	Ref                   *ui.Element
	PointerGate           *PointerHoverGate
	OnHover               func()
	OnClick               func()
}

func resolveMenuShellColors(cur theme.Palette, spec MenuItemShellSpec) (activeBg, hoverBg, pressBg s.Color) {
	switch {
	case spec.Disabled:
		return s.Transparent, s.Color{}, s.Color{}
	case spec.Danger:
		activeBg = cur.Danger.Alpha(0.12)
		if !spec.DisableHoverHighlight {
			hoverBg = cur.Danger.Alpha(0.12)
		}
		pressBg = cur.Danger.Alpha(0.16)
		return activeBg, hoverBg, pressBg
	default:
		activeBg = cur.CardHover
		if !spec.DisableHoverHighlight {
			hoverBg = cur.CardHover
		}
		pressBg = cur.Elevated
		return activeBg, hoverBg, pressBg
	}
}

// MenuItemShell 渲染带统一交互底板与可选固定右勾占位槽的自定义菜单行。
// 选中行保持透明底（不与悬停态灰底粘连），悬停/键盘激活走 CardHover，按下走 Elevated。
func MenuItemShell(spec MenuItemShellSpec, body func()) ui.Element {
	r := theme.Reader()
	attrs := make([]s.Attr, 0, 14)
	attrs = append(attrs,
		s.Width(s.Fill),
		s.Radius(PopoverRowRadius()),
		s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			_, hoverBg, pressBg := resolveMenuShellColors(cur, spec)
			parts := make([]s.Attr, 0, 3)
			if !spec.NoHoverTransition {
				parts = append(parts, theme.HoverAttr(cur.Animating))
			}
			if !spec.Disabled {
				if hoverBg.IsSet() {
					parts = append(parts, s.Hover(s.Background(hoverBg)))
				}
				if pressBg.IsSet() {
					parts = append(parts, s.Pressed(s.Background(pressBg)))
				}
			}
			return s.Of(parts...)
		}),
	)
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
				activeBg, _, _ := resolveMenuShellColors(r.Get(), spec)
				return activeBg
			}
			return s.Transparent
		}))
	} else if spec.Active {
		attrs = append(attrs, s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color {
			activeBg, _, _ := resolveMenuShellColors(cur, spec)
			return activeBg
		})))
	} else {
		attrs = append(attrs, s.Background(s.Transparent))
	}

	if spec.Disabled {
		attrs = append(attrs, s.Opacity(0.45))
	} else {
		attrs = append(attrs, s.Cursor(s.CursorPointer))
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
	checkColFn := theme.ColorOf(r, func(cur theme.Palette) s.Color {
		if spec.CheckColor.IsSet() && spec.CheckColor.A > 0 {
			return spec.CheckColor
		}
		return cur.Accent
	})
	showCheckSlot := spec.ReserveCheckSlot || spec.Selected || spec.SelectedFunc != nil

	btn.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(align), s.Gap(gap)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				if body != nil {
					body()
				}
			})
			if showCheckSlot {
				renderMenuCheckSlot(spec.ReserveCheckSlot, spec.Selected, spec.SelectedFunc, checkSize, checkColFn)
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

func renderMenuCheckSlot(reserve bool, selected bool, selectedFn func() bool, size float32, col func() s.Color) {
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
