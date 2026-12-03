// popover_menu.go 是根包对 internal/ui/form.PopoverSearchBar 与 internal/ui/overlay 菜单套件的轻量适配层。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/form"
	"plume/internal/ui/overlay"
)

type popoverSearchBarSpec struct {
	barKey      string
	inputKey    string
	clearKey    string
	query       *string
	handle      *ui.Handle
	placeholder string
	clearLabel  string
	fontSize    float32
	autoFocus   bool
	onKey       func(ui.TextKey) bool
	onEscape    func()
	onClear     func()
}

func buildPopoverSearchBar(c *ui.Context, key string, query *string, handle *ui.Handle, placeholder string, p palette, onEscape func()) {
	buildPopoverSearchBarEx(c, p, popoverSearchBarSpec{
		barKey:      key + "-bar",
		inputKey:    key + "-input",
		clearKey:    key + "-clear",
		query:       query,
		handle:      handle,
		placeholder: placeholder,
		clearLabel:  locales.In(c.Locale()).CommonClearSearch(),
		fontSize:    13.5,
		autoFocus:   true,
		onEscape:    onEscape,
	})
}

func buildPopoverSearchBarEx(c *ui.Context, p palette, spec popoverSearchBarSpec) {
	clearLabel := spec.clearLabel
	if clearLabel == "" {
		clearLabel = locales.In(c.Locale()).CommonClearSearch()
	}
	form.PopoverSearchBar(c, p.core, form.PopoverSearchSpec{
		BarKey:      spec.barKey,
		InputKey:    spec.inputKey,
		ClearKey:    spec.clearKey,
		Query:       spec.query,
		Handle:      spec.handle,
		Placeholder: spec.placeholder,
		ClearLabel:  clearLabel,
		FontSize:    spec.fontSize,
		AutoFocus:   spec.autoFocus,
		OnKey:       spec.onKey,
		OnEscape:    spec.onEscape,
		OnClear:     spec.onClear,
	})
}

type popoverMenuItemSpec struct {
	key                   string
	title                 string
	subtitle              string
	multilineSubtitle     bool
	label                 string
	tooltip               string
	icon                  *ui.SVG
	iconSize              float32
	iconSlotWidth         float32
	iconColor             ui.Color
	titleSize             float32
	titleWeight           int
	monospace             bool
	selected              bool
	active                bool
	disableHoverHighlight bool
	accentIconActive      bool
	danger                bool
	disabled              bool
	trailingIcon          *ui.SVG
	trailingSize          float32
	trailingColor         ui.Color
	trailingText          string
	badge                 string
	anchor                *ui.Handle
	onHover               func()
	onClick               func()
}

func popoverMenuItem(c *ui.Context, p palette, spec popoverMenuItemSpec) ui.Element {
	return overlay.MenuItem(c, p.core, overlay.MenuItemSpec{
		Key:                   spec.key,
		Title:                 spec.title,
		Subtitle:              spec.subtitle,
		MultilineSubtitle:     spec.multilineSubtitle,
		Label:                 spec.label,
		Tooltip:               spec.tooltip,
		Icon:                  spec.icon,
		IconSize:              spec.iconSize,
		IconSlotWidth:         spec.iconSlotWidth,
		IconColor:             spec.iconColor,
		TitleSize:             spec.titleSize,
		TitleWeight:           spec.titleWeight,
		Monospace:             spec.monospace,
		Selected:              spec.selected,
		Active:                spec.active,
		DisableHoverHighlight: spec.disableHoverHighlight,
		AccentIconActive:      spec.accentIconActive,
		Danger:                spec.danger,
		Disabled:              spec.disabled,
		TrailingIcon:          spec.trailingIcon,
		TrailingSize:          spec.trailingSize,
		TrailingColor:         spec.trailingColor,
		TrailingText:          spec.trailingText,
		Badge:                 spec.badge,
		Anchor:                spec.anchor,
		OnHover:               spec.onHover,
		OnClick:               spec.onClick,
	})
}

func popoverMenuSeparator(c *ui.Context, p palette) {
	overlay.MenuSeparator(c, p.core)
}

func popoverMenuSectionLabel(c *ui.Context, key, title string, topPad float32, p palette) {
	overlay.MenuSection(c, p.core, key, title, topPad)
}

func popoverMenuEmpty(c *ui.Context, text string, p palette) {
	overlay.MenuEmpty(c, p.core, text)
}
