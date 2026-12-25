// select.go 提供扁平克制的标准下拉选择触发器（Select）与基于 MyGo 无头 MenuBase 的下拉选择菜单（SelectMenu），
// 组合 primitive.ClickableBox、primitive.Text 与全站统一 DropdownChevron（0°↔180° 对称旋转）。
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
	Monospace        bool        // 为真时触发器数字采用等宽对齐（tnum），适用于时间与数值下拉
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
				txtSpec := primitive.TextSpec{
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
				}
				if spec.Monospace {
					txtSpec.ExtraStyle = []style.Attr{style.FontFeatures("tnum")}
				}
				primitive.Text(txtSpec)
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
	Monospace    bool
	Selected     bool
	Disabled     bool
	Separator    bool
	OnClick      func()
}

// SelectMenuSpec 描述带 MyGo 无头 MenuBase 弹层的完整下拉选择器配置。
type SelectMenuSpec struct {
	Select    SelectSpec
	Open      *ui.Signal[bool]     // 可选外部受控开关；nil 时内部创建
	MenuWidth float32              // >0 使用固定宽，否则对齐触发器宽度（受 MinWidth 约束）
	MinWidth  float32              // <=0 时默认与触发器同宽
	MaxHeight float32              // <=0 时默认 overlay.PopoverMaxHeight
	Align     overlay.PopoverAlign // 默认 AlignStart
	Options   func() []SelectOption
}

// SelectMenu 组合 Select 触发器与 MyGo 无头 MenuBase 选项菜单，统一管理展开态、DropdownChevron 旋转、
// 触发器防重开、方向键/Home/End/首字母导航、Esc/Tab/外部点击关闭、ReserveCheckSlot 对齐与长列表滚动。
func SelectMenu(spec SelectMenuSpec) ui.Element {
	openSig := spec.Open
	if openSig == nil {
		openSig = ui.NewSignal(false)
	}
	scopedPal, hasScoped := theme.Scoped()

	var anchor ui.Element
	selSpec := spec.Select
	selSpec.Open = openSig.Get
	selSpec.Ref = &anchor
	selSpec.OnClick = nil
	sel := Select(selSpec)
	if spec.Select.Ref != nil {
		*spec.Select.Ref = anchor
	}

	m := sel.MenuBase(openSig)
	// 因为 MenuBase 会将 RoleButton 改写为 RoleMenuButton，所以显式保持 RoleButton + HasPopup(PopupMenu) 以兼容既有无障碍契约。
	sel.Role(ui.RoleButton).HasPopup(ui.PopupMenu)

	baseKey := spec.Select.Key
	if baseKey == "" {
		baseKey = "select-menu"
	}
	menuLabel := spec.Select.Label
	if menuLabel == "" {
		menuLabel = spec.Select.Placeholder
	}
	maxH := spec.MaxHeight
	if maxH <= 0 {
		maxH = overlay.PopoverMaxHeight
	}
	matchAnchorWidth := spec.MenuWidth <= 0 && spec.MinWidth <= 0
	var anchorSize ui.Reader[ui.Size]
	if spec.MenuWidth <= 0 && spec.MinWidth > 0 {
		anchorSize = sel.Size()
	}
	place := overlay.MenuPopupPlacement(spec.Align, matchAnchorWidth)

	renderPopup := func(panel ui.Element) {
		if menuLabel != "" {
			panel.Label(menuLabel)
		}
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key:        baseKey + "-popover",
			Anchor:     sel,
			AnchorSize: anchorSize,
			Align:      spec.Align,
			Width:      spec.MenuWidth,
			MinWidth:   spec.MinWidth,
			MaxHeight:  maxH,
			MatchWidth: matchAnchorWidth,
		}, func() {
			if spec.Options == nil {
				return
			}
			opts := spec.Options()
			ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				for i, item := range opts {
					opt := item
					if opt.Separator {
						overlay.StyleMenuSeparator(m.Separator())
						continue
					}
					itemKey := opt.Key
					if itemKey == "" {
						itemKey = fmt.Sprintf("%s-opt-%d", baseKey, i)
					}
					selected, optTitle := opt.Selected, opt.Title
					menuItem := overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
						Key:              itemKey,
						Title:            func() string { return optTitle },
						LeadingImage:     opt.LeadingImage,
						Monospace:        opt.Monospace,
						Selected:         func() bool { return selected },
						ReserveCheckSlot: true,
						Disabled:         opt.Disabled,
						OnClick:          opt.OnClick,
					})
					if selected {
						menuItem.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Center})
					}
				}
			})
		})
	}

	m.Popup(func(panel ui.Element) {
		// 因为 MenuBase 弹层回调在独立 layer 根执行、脱离外层 theme.With 作用域，所以这里透传局部主题快照。
		if hasScoped {
			theme.With(scopedPal, func() { renderPopup(panel) })
			return
		}
		renderPopup(panel)
	}, place)
	return sel
}
