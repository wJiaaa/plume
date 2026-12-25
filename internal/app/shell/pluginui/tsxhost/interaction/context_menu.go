// context_menu.go 实现原生右键上下文菜单容器 PlumeContextMenu 及其菜单项解析。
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
)

type plumeContextMenuProps struct {
	Key      string  `json:"key,omitempty"`
	Label    string  `json:"label,omitempty"`
	Items    string  `json:"items,omitempty"`
	Width    float64 `json:"width,omitempty"`
	Disabled bool    `json:"disabled,omitempty"`
}

type plumeContextMenuItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Subtitle  string `json:"subtitle,omitempty"`
	Icon      string `json:"icon,omitempty"`
	Danger    bool   `json:"danger,omitempty"`
	Disabled  bool   `json:"disabled,omitempty"`
	Separator bool   `json:"separator,omitempty"`
}

func parseContextMenuItems(raw string) []plumeContextMenuItem {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var items []plumeContextMenuItem
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		return nil
	}
	return items
}

func hasContextMenuAction(items []plumeContextMenuItem) bool {
	for _, it := range items {
		if !it.Separator && strings.TrimSpace(it.Title) != "" {
			return true
		}
	}
	return false
}

func mountPlumeContextMenu(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-ctx")
	}
	labelFn := p.StringFunc("label")
	itemsFn := p.StringFunc("items")
	disabledFn := p.BoolFunc("disabled", false)
	width := float32(p.Float("width", 0))
	onSelect := p.Callback("onSelect")
	onOpen := p.Callback("onOpen")
	onClose := p.Callback("onClose")

	ctrl := overlay.NewPointMenuController[[]plumeContextMenuItem]()

	wrap := ui.Box().Key(key).Style(s.Width(s.Fill))
	p.ApplyStyle(wrap)
	overlay.BindRightClick(wrap, func(pt ui.Point) {
		if ui.Untrack(disabledFn) {
			return
		}
		items := parseContextMenuItems(ui.Untrack(itemsFn))
		if !hasContextMenuAction(items) {
			return
		}
		h.markTrustedInput()
		ctrl.Open(pt, strings.TrimSpace(ui.Untrack(labelFn)), items)
		if onOpen != nil {
			onOpen()
		}
	})
	wrap.Children(func() {
		p.MountChildren()
	})

	ctrl.Host(key+"-menu", width, func(items []plumeContextMenuItem, closeMenu func()) {
		h.enterOverlay()
		ui.OnCleanup(func() {
			h.leaveOverlay()
			if onClose != nil {
				onClose()
			}
		})
		for i, it := range items {
			if it.Separator {
				overlay.MenuSeparator()
				continue
			}
			itemID := it.ID
			var icon *ui.SVG
			if iconName := strings.TrimSpace(it.Icon); iconName != "" {
				icon = icons.ByName(iconName)
			}
			itTitle, itSub := it.Title, it.Subtitle
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:      fmt.Sprintf("%s-item-%d", key, i),
				Title:    func() string { return itTitle },
				Subtitle: func() string { return itSub },
				Icon:     icon,
				Danger:   it.Danger,
				Disabled: it.Disabled,
				OnClick: func() {
					h.markTrustedInput()
					closeMenu()
					if onSelect != nil {
						onSelect(itemID)
					}
				},
			})
		}
	})
}
