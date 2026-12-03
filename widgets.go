// widgets.go 是根包对 internal/ui/action 按钮原语的轻量适配层。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/action"
)

const copyFeedbackDuration = action.CopyFeedbackDuration

type iconButtonTone = action.IconTone

const (
	iconToneGhost        = action.IconToneGhost
	iconToneMuted        = action.IconToneMuted
	iconToneActiveAccent = action.IconToneActiveAccent
	iconToneDangerHover  = action.IconToneDangerHover
	iconToneAccent       = action.IconToneAccent
	iconToneSubtle       = action.IconToneSubtle
)

type iconButtonSpec struct {
	key          string
	icon         *ui.SVG
	label        string
	tooltip      string
	noTooltip    bool
	size         float32
	iconSize     float32
	radius       float32
	tone         iconButtonTone
	active       bool
	emphasis     bool
	badge        int
	disabled     bool
	expanded     bool
	hasExpanded  bool
	rotate90     bool
	shrinkZero   bool
	handle       *ui.Handle
	onClick      func()
	onRightClick func(ui.Element)
}

func iconButton(c *ui.Context, p palette, spec iconButtonSpec) ui.Element {
	return action.IconButton(c, p.core, action.IconSpec{
		Key:          spec.key,
		Icon:         spec.icon,
		Label:        spec.label,
		Tooltip:      spec.tooltip,
		NoTooltip:    spec.noTooltip,
		Size:         spec.size,
		IconSize:     spec.iconSize,
		Radius:       spec.radius,
		Tone:         spec.tone,
		Active:       spec.active,
		Emphasis:     spec.emphasis,
		Badge:        spec.badge,
		Disabled:     spec.disabled,
		Expanded:     spec.expanded,
		HasExpanded:  spec.hasExpanded,
		Rotate90:     spec.rotate90,
		ShrinkZero:   spec.shrinkZero,
		Handle:       spec.handle,
		OnClick:      spec.onClick,
		OnRightClick: spec.onRightClick,
	})
}

type actionButtonTone = action.ButtonTone

const (
	actionToneOutline       = action.ToneOutline
	actionToneCard          = action.ToneCard
	actionToneSecondary     = action.ToneSecondary
	actionTonePrimary       = action.TonePrimary
	actionToneDanger        = action.ToneDanger
	actionToneDangerOutline = action.ToneDangerOutline
	actionToneGhost         = action.ToneGhost
)

type actionButtonSize = action.ButtonSize

const (
	actionSizeMD = action.SizeMD
	actionSizeXS = action.SizeXS
	actionSizeSM = action.SizeSM
	actionSizeLG = action.SizeLG
	actionSizeXL = action.SizeXL
)

type actionButtonSpec struct {
	key        string
	label      string
	tooltip    string
	icon       *ui.SVG
	iconSize   float32
	tone       actionButtonTone
	size       actionButtonSize
	fontWeight int
	disabled   bool
	onClick    func()
}

func actionButton(c *ui.Context, p palette, spec actionButtonSpec) ui.Element {
	return action.Button(c, p.core, action.ButtonSpec{
		Key:        spec.key,
		Label:      spec.label,
		Tooltip:    spec.tooltip,
		Icon:       spec.icon,
		IconSize:   spec.iconSize,
		Tone:       spec.tone,
		Size:       spec.size,
		FontWeight: spec.fontWeight,
		Disabled:   spec.disabled,
		OnClick:    spec.onClick,
	})
}
