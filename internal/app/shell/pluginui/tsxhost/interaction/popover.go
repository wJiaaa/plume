// popover.go 实现通用受控锚点浮层组件 <PlumePopover> 及其分组、勾选与分隔菜单项渲染。
package interaction

import (
	"encoding/json"
	"fmt"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type plumePopoverProps struct {
	Key       string       `json:"key,omitempty"`
	Open      bool         `json:"open,omitempty"`
	Label     string       `json:"label,omitempty"`
	Placement string       `json:"placement,omitempty"`
	Align     string       `json:"align,omitempty"`
	Width     float64      `json:"width,omitempty"`
	MaxHeight float64      `json:"maxHeight,omitempty"`
	Items     string       `json:"items,omitempty"`
	OnClose   func()       `json:"onClose,omitempty"`
	OnSelect  func(string) `json:"onSelect,omitempty"`
}

type plumePopoverItem struct {
	ID           string `json:"id,omitempty"`
	Title        string `json:"title,omitempty"`
	Subtitle     string `json:"subtitle,omitempty"`
	TrailingText string `json:"trailingText,omitempty"`
	Icon         string `json:"icon,omitempty"`
	Kind         string `json:"kind,omitempty"`
	Checked      bool   `json:"checked,omitempty"`
	KeepOpen     bool   `json:"keepOpen,omitempty"`
	Danger       bool   `json:"danger,omitempty"`
	Disabled     bool   `json:"disabled,omitempty"`
}

func parsePopoverItems(raw string) []plumePopoverItem {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var items []plumePopoverItem
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		return nil
	}
	return items
}

func popoverHasCheckItems(items []plumePopoverItem) bool {
	for _, it := range items {
		if strings.EqualFold(strings.TrimSpace(it.Kind), "checkbox") || it.Checked {
			return true
		}
	}
	return false
}

func parsePopoverPlacement(raw string) overlay.PopoverPlacement {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "top":
		return overlay.PlacementTop
	case "right":
		return overlay.PlacementRight
	default:
		return overlay.PlacementBottom
	}
}

func parsePopoverAlign(raw string) overlay.PopoverAlign {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "start":
		return overlay.AlignStart
	case "center":
		return overlay.AlignCenter
	default:
		return overlay.AlignEnd
	}
}

func mountPlumePopover(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-pop")
	}
	openFn := p.BoolFunc("open", false)
	labelFn := p.StringFunc("label")
	itemsFn := p.StringFunc("items")
	placement := parsePopoverPlacement(p.String("placement"))
	align := parsePopoverAlign(p.String("align"))
	width := float32(p.Float("width", float64(overlay.PopoverWidthDefault)))
	if width <= 0 {
		width = overlay.PopoverWidthDefault
	}
	maxHeight := float32(p.Float("maxHeight", float64(overlay.PopoverMaxHeight)))
	if maxHeight <= 0 {
		maxHeight = overlay.PopoverMaxHeight
	}
	onClose := p.Callback("onClose")
	onSelect := p.Callback("onSelect")

	// 锚点包装盒默认 NoShrink(true)，防止与 Flex 弹性输入框同行排布时被压缩变形。
	wrap := ui.Box().Key(key).Style(s.NoShrink(true))
	p.ApplyStyle(wrap)
	wrap.Children(func() {
		p.MountChildren()
	})

	spec := overlay.PopoverSpec{
		Key:       key + "-popover",
		Open:      openFn,
		Anchor:    wrap,
		Placement: placement,
		Align:     align,
		WidthMode: overlay.WidthFixed,
		Width:     width,
		MaxHeight: maxHeight,
		Surface:   overlay.SurfaceMenu,
		Role:      ui.RoleMenu,
		Label:     labelFn,
		// 因为 overlay.Popover 在 HandleEscape=false 时才会注册 OverlayShortcut(KeyEscape)
		// 消费 Esc 并与 OnPressOutside 共享 closeOnce，所以此处保持 false。
		HandleEscape: false,
		Body: func(_ ui.Element) {
			h.enterOverlay()
			ui.OnCleanup(func() {
				h.leaveOverlay()
			})
			// 在 Body 内局部响应 items 变化，确保 keepOpen 勾选项切态时浮层不闪退且不重复触发 enterOverlay。
			ui.DynamicOn(itemsFn, func(raw string) {
				renderPopoverItems(key, raw, h, onClose, onSelect)
			})
		},
	}
	if onClose != nil {
		spec.OnClose = func() {
			h.markTrustedInput()
			onClose()
		}
	}
	overlay.Popover(spec)
}

func renderPopoverItems(key, raw string, h Hooks, onClose, onSelect func(...any)) {
	items := parsePopoverItems(raw)
	if len(items) == 0 {
		return
	}
	hasCheckSlot := popoverHasCheckItems(items)
	for i, it := range items {
		kind := strings.ToLower(strings.TrimSpace(it.Kind))
		switch kind {
		case "separator":
			overlay.MenuSeparator()
		case "header":
			title := strings.TrimSpace(it.Title)
			if title == "" {
				continue
			}
			topPad := theme.Space4
			if i > 0 {
				topPad = theme.Space6
			}
			overlay.MenuSection(fmt.Sprintf("%s-hdr-%d", key, i), title, topPad)
		case "", "item", "checkbox":
			title := strings.TrimSpace(it.Title)
			if title == "" {
				continue
			}
			itemID := it.ID
			keepOpen := it.KeepOpen
			checked := it.Checked
			isCheckbox := kind == "checkbox"
			var icon *ui.SVG
			if iconName := strings.TrimSpace(it.Icon); iconName != "" {
				icon = icons.ByName(iconName)
			}
			var selectedFn func() bool
			if isCheckbox || checked {
				selectedFn = func() bool { return checked }
			}
			subtitle, trailingText := it.Subtitle, it.TrailingText
			btn := overlay.MenuItem(overlay.MenuItemSpec{
				Key:              fmt.Sprintf("%s-item-%d", key, i),
				Title:            func() string { return title },
				Subtitle:         func() string { return subtitle },
				TrailingText:     func() string { return trailingText },
				Icon:             icon,
				Selected:         selectedFn,
				ReserveCheckSlot: hasCheckSlot,
				Danger:           it.Danger,
				Disabled:         it.Disabled,
				OnClick: func() {
					h.markTrustedInput()
					if !keepOpen && onClose != nil {
						onClose()
					}
					if onSelect != nil {
						onSelect(itemID)
					}
				},
			})
			if isCheckbox {
				btn.Checked(checked)
			}
		}
	}
}
