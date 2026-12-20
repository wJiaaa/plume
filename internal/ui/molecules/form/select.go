// select.go 提供扁平克制的标准下拉选择触发器（Select），组合 primitive.ClickableBox、primitive.Text
// 与全站统一 DropdownChevron（0°↔180° 对称旋转），与 overlay.Popover 组合承载选项菜单。
package form

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// SelectSpec 描述下拉选择框触发按钮的展示与交互状态。
type SelectSpec struct {
	Key              string
	Label            string
	Value            func() string // 当前展示文案读取器（nil 或返回空串时回退 Placeholder）
	Placeholder      string
	LeadingImage     ui.ImageSource // 可选前置应用/品牌图标，nil 时不占宽
	LeadingImageSize float32        // 0 时默认 15
	Width            float32        // >0 固定宽，否则按内容自适应或填满父容器
	FillWidth        bool
	Height           float32     // 0 时默认 HeightDefault (30)
	Open             func() bool // 可选弹层展开态读取器（nil 表示未展开）
	Disabled         bool
	Ref              *ui.Element // 可选触发按钮元素引用捕获
	OnClick          func()
}

func hasValidImage(src ui.ImageSource) bool {
	if src == nil {
		return false
	}
	switch img := src.(type) {
	case *ui.Bitmap:
		return img != nil
	case *ui.SVG:
		return img != nil
	default:
		w, h := ui.ImageSize(src)
		return w > 0 && h > 0
	}
}

// Select 渲染标准单行下拉选择触发器，组合 primitive.ClickableBox 统一悬停/按下/展开态反馈与 DropdownChevron 旋转。
func Select(spec SelectSpec) ui.Element {
	r := theme.Reader()
	h := spec.Height
	if h <= 0 {
		h = theme.HeightDefault
	}
	readValue := func() string {
		if spec.Value != nil {
			return spec.Value()
		}
		return ""
	}
	displayText := func() string {
		if v := readValue(); v != "" {
			return v
		}
		return spec.Placeholder
	}
	labelFn := displayText
	if spec.Label != "" {
		lbl := spec.Label
		labelFn = func() string { return lbl }
	}

	var disFn func() bool
	if spec.Disabled {
		disFn = func() bool { return true }
	}
	var extra []style.Attr
	if spec.Disabled {
		extra = append(extra, style.Opacity(0.45))
	} else if spec.Open != nil {
		extra = append(extra, style.Dynamic(func() style.Attr {
			if !spec.Open() {
				return style.Attr{}
			}
			cur := r.Get()
			return style.BorderColor(cur.Accent.Alpha(theme.Lerp(0.45, 0.55, cur.DarkMix)))
		}))
	}

	return primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        spec.Key,
		Label:      labelFn,
		Tone:       primitive.ToneInput,
		Radius:     primitive.RadiusBtn,
		Height:     h,
		Width:      spec.Width,
		FillWidth:  spec.FillWidth,
		Padding:    style.Padding(0, theme.Space8, 0, theme.Space10),
		Active:     spec.Open,
		Expanded:   spec.Open,
		Disabled:   disFn,
		ExtraStyle: extra,
		Ref:        spec.Ref,
		OnClick:    spec.OnClick,
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(theme.Space6), style.MinWidth(0)).Children(func() {
				if hasValidImage(spec.LeadingImage) {
					imgSize := spec.LeadingImageSize
					if imgSize <= 0 {
						imgSize = 15
					}
					src := spec.LeadingImage
					ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain).Style(style.Width(imgSize), style.Height(imgSize), style.NoShrink(true))
				}
				primitive.Text(primitive.TextSpec{
					Value:      displayText,
					Size:       primitive.SizeControl,
					Tone:       primitive.TextCustom,
					SingleLine: true,
					Grow:       true,
					Color: func() style.Color {
						cur := r.Get()
						if readValue() == "" {
							return cur.InkFaint
						}
						return cur.Ink
					},
				})
				chevKey := spec.Key
				if chevKey == "" {
					chevKey = spec.Label
				}
				iconMuted := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.IconMuted })
				if !spec.Disabled && spec.Open != nil {
					action.DropdownChevron(chevKey+"-chev", spec.Open, 14, iconMuted)
				} else {
					action.DropdownChevron(chevKey+"-chev", false, 14, iconMuted)
				}
			})
		},
	})
}

// SelectOption 描述 SelectMenu 下拉菜单中的单个选项或分隔线。
type SelectOption struct {
	Key          string
	Title        string
	LeadingImage ui.ImageSource
	Selected     bool
	Disabled     bool
	Separator    bool
	OnClick      func()
}

// SelectMenuSpec 描述带自研 overlay.Popover 弹层的完整下拉选择器配置。
type SelectMenuSpec struct {
	Select    SelectSpec
	Open      *ui.Signal[bool]     // 可选外部受控开关；nil 时内部创建
	MenuWidth float32              // >0 使用固定宽，否则对齐触发器宽度（受 MinWidth 约束）
	MinWidth  float32              // <=0 时默认与触发器同宽
	MaxHeight float32              // <=0 时默认 overlay.PopoverMaxHeight
	Align     overlay.PopoverAlign // 默认 AlignStart
	Options   func() []SelectOption
}

func firstSelectableOption(opts []SelectOption) int {
	for i, opt := range opts {
		if !opt.Separator && !opt.Disabled {
			return i
		}
	}
	return -1
}

func lastSelectableOption(opts []SelectOption) int {
	for i := len(opts) - 1; i >= 0; i-- {
		if !opts[i].Separator && !opts[i].Disabled {
			return i
		}
	}
	return -1
}

func stepSelectableOption(opts []SelectOption, cur, delta int) int {
	n := len(opts)
	if n == 0 {
		return -1
	}
	idx := cur
	for range n {
		idx += delta
		if idx < 0 {
			idx = n - 1
		} else if idx >= n {
			idx = 0
		}
		if !opts[idx].Separator && !opts[idx].Disabled {
			return idx
		}
	}
	return -1
}

// SelectMenu 组合 Select 触发器与 overlay.Popover 选项菜单，统一管理展开态、DropdownChevron 旋转、
// 再次点击触发器防重开、方向键/回车导航、Esc/外部点击关闭、ReserveCheckSlot 对齐与长列表滚动。
func SelectMenu(spec SelectMenuSpec) ui.Element {
	openSig := spec.Open
	if openSig == nil {
		openSig = ui.NewSignal(false)
	}
	activeIdx := ui.NewSignal(-1)
	var anchor ui.Element
	var pressedWhileOpen bool
	var curOpts []SelectOption
	gate := overlay.NewPointerHoverGate()

	closeMenu := func() {
		activeIdx.Set(-1)
		if openSig.Peek() {
			openSig.Set(false)
		}
	}
	pickOption := func(opt SelectOption) {
		if opt.Disabled || opt.Separator {
			return
		}
		closeMenu()
		if opt.OnClick != nil {
			opt.OnClick()
		}
	}

	selSpec := spec.Select
	selSpec.Open = openSig.Get
	selSpec.Ref = &anchor
	selSpec.OnClick = func() {
		if spec.Select.Disabled {
			return
		}
		// 因为 OnPressOutside 会在按钮释放触发 OnClick 之前先关闭弹层，
		// 所以按按下瞬间是否已展开决定此次点击是关闭还是打开，避免点触发器关闭时瞬间重开。
		if pressedWhileOpen {
			pressedWhileOpen = false
			closeMenu()
			return
		}
		activeIdx.Set(-1)
		gate.Reset()
		openSig.Set(true)
	}
	sel := Select(selSpec).HasPopup(ui.PopupMenu)
	if spec.Select.Ref != nil {
		*spec.Select.Ref = anchor
	}
	sel.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			pressedWhileOpen = openSig.Peek()
		}
	})
	sel.OnKey(func(k ui.KeyEvent) bool {
		if spec.Select.Disabled {
			return false
		}
		if !openSig.Peek() {
			if k.Mods == 0 && (k.Key == ui.KeyDown || k.Key == ui.KeyUp) {
				if spec.Options != nil {
					curOpts = spec.Options()
				}
				start := -1
				for i, opt := range curOpts {
					if opt.Selected && !opt.Disabled && !opt.Separator {
						start = i
						break
					}
				}
				if start < 0 {
					if k.Key == ui.KeyUp {
						start = lastSelectableOption(curOpts)
					} else {
						start = firstSelectableOption(curOpts)
					}
				}
				activeIdx.Set(start)
				gate.LockKeyboard()
				openSig.Set(true)
				return true
			}
			return false
		}
		switch {
		case k.Mods == 0 && k.Key == ui.KeyDown:
			gate.LockKeyboard()
			activeIdx.Set(stepSelectableOption(curOpts, activeIdx.Peek(), 1))
			return true
		case k.Mods == 0 && k.Key == ui.KeyUp:
			gate.LockKeyboard()
			cur := activeIdx.Peek()
			if cur < 0 {
				activeIdx.Set(lastSelectableOption(curOpts))
			} else {
				activeIdx.Set(stepSelectableOption(curOpts, cur, -1))
			}
			return true
		case k.Mods == 0 && k.Key == ui.KeyHome:
			gate.LockKeyboard()
			activeIdx.Set(firstSelectableOption(curOpts))
			return true
		case k.Mods == 0 && k.Key == ui.KeyEnd:
			gate.LockKeyboard()
			activeIdx.Set(lastSelectableOption(curOpts))
			return true
		case k.Mods == 0 && (k.Key == ui.KeyEnter || k.Key == ui.KeySpace):
			if idx := activeIdx.Peek(); idx >= 0 && idx < len(curOpts) {
				pickOption(curOpts[idx])
				return true
			}
		}
		return false
	})

	baseKey := spec.Select.Key
	if baseKey == "" {
		baseKey = "select-menu"
	}
	menuLabel := spec.Select.Label
	if menuLabel == "" {
		menuLabel = spec.Select.Placeholder
	}
	widthMode := overlay.WidthMatchAnchor
	if spec.MenuWidth > 0 {
		widthMode = overlay.WidthFixed
	}
	maxH := spec.MaxHeight
	if maxH <= 0 {
		maxH = overlay.PopoverMaxHeight
	}
	overlay.Popover(overlay.PopoverSpec{
		Key:         baseKey + "-popover",
		Open:        openSig.Get,
		Anchor:      anchor,
		Placement:   overlay.PlacementBottom,
		Align:       spec.Align,
		WidthMode:   widthMode,
		Width:       spec.MenuWidth,
		MinWidth:    spec.MinWidth,
		MaxHeight:   maxH,
		Surface:     overlay.SurfaceMenu,
		ClosePolicy: overlay.CloseOnSelect,
		Role:        ui.RoleMenu,
		Label:       func() string { return menuLabel },
		OnClose:     closeMenu,
		Body: func(ui.Element) {
			if spec.Options == nil {
				curOpts = nil
				return
			}
			curOpts = spec.Options()
			ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				for i, item := range curOpts {
					opt := item
					idx := i
					if opt.Separator {
						overlay.MenuSeparator()
						continue
					}
					itemKey := opt.Key
					if itemKey == "" {
						itemKey = fmt.Sprintf("%s-opt-%d", baseKey, idx)
					}
					selected := opt.Selected
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:              itemKey,
						Title:            opt.Title,
						LeadingImage:     opt.LeadingImage,
						Selected:         func() bool { return selected },
						ReserveCheckSlot: true,
						Disabled:         opt.Disabled,
						Active:           func() bool { return activeIdx.Get() == idx },
						PointerGate:      gate,
						OnHover:          func() { activeIdx.Set(idx) },
						OnClick:          func() { pickOption(opt) },
					})
				}
			})
		},
	})
	return sel
}
