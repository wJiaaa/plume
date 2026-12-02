// widgets_inputs.go 是根包对 internal/ui/{action,form,feedback,data} 基础原语的轻量适配层。
package main

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/action"
	"plume/internal/ui/data"
	"plume/internal/ui/feedback"
	"plume/internal/ui/form"
)

type copyButtonSpec struct {
	key      string
	label    string
	tooltip  string
	text     string
	until    *time.Time
	size     float32
	iconSize float32
	radius   float32
	idleBg   ui.Color
	hoverBg  ui.Color
	idleFg   ui.Color
	hoverFg  ui.Color
}

func copyIconButton(c *ui.Context, p palette, spec copyButtonSpec) (ui.Element, bool) {
	label := spec.label
	if label == "" {
		label = locales.In(c.Locale()).CommonCopy()
	}
	return action.CopyButton(c, p.core, action.CopySpec{
		Key:      spec.key,
		Label:    label,
		Tooltip:  spec.tooltip,
		Text:     spec.text,
		Until:    spec.until,
		Size:     spec.size,
		IconSize: spec.iconSize,
		Radius:   spec.radius,
		IdleBg:   spec.idleBg,
		HoverBg:  spec.hoverBg,
		IdleFg:   spec.idleFg,
		HoverFg:  spec.hoverFg,
	})
}

type searchInputSpec struct {
	boxKey      string
	inputKey    string
	clearKey    string
	query       *string
	label       string
	placeholder string
	clearLabel  string
	height      float32
	fontSize    float32
	iconSize    float32
	padX        float32
	handle      *ui.Handle
}

func searchInputBox(c *ui.Context, p palette, spec searchInputSpec) ui.Element {
	clearLabel := spec.clearLabel
	if clearLabel == "" {
		clearLabel = locales.In(c.Locale()).CommonClearSearch()
	}
	return form.SearchBox(c, p.core, form.SearchBoxSpec{
		BoxKey:      spec.boxKey,
		InputKey:    spec.inputKey,
		ClearKey:    spec.clearKey,
		Query:       spec.query,
		Label:       spec.label,
		Placeholder: spec.placeholder,
		ClearLabel:  clearLabel,
		Height:      spec.height,
		FontSize:    spec.fontSize,
		IconSize:    spec.iconSize,
		PadX:        spec.padX,
		Handle:      spec.handle,
	})
}

type placeholderSpec struct {
	key       string
	icon      *ui.SVG
	iconSize  float32
	iconColor ui.Color
	title     string
	subtitle  string
	subColor  ui.Color
	subSize   float32
	gap       float32
	padBottom float32
	actions   func()
}

func panelPlaceholder(c *ui.Context, p palette, spec placeholderSpec) {
	feedback.EmptyState(c, p.core, feedback.EmptySpec{
		Key:       spec.key,
		Icon:      spec.icon,
		IconSize:  spec.iconSize,
		IconColor: spec.iconColor,
		Title:     spec.title,
		Subtitle:  spec.subtitle,
		SubColor:  spec.subColor,
		SubSize:   spec.subSize,
		Gap:       spec.gap,
		PadBottom: spec.padBottom,
		Actions:   spec.actions,
	})
}

func diffStat(c *ui.Context, p palette, added, removed int, fontSize, gap float32, grouped, showZero bool) {
	data.DiffStat(c, p.core, added, removed, fontSize, gap, grouped, showZero)
}

func statusDot(c *ui.Context, size float32, col ui.Color, hollow bool) ui.Element {
	return feedback.StatusDot(c, size, col, hollow)
}
