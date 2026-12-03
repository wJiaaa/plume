// popover.go 是 internal/app 对 internal/ui/overlay.Popover 锚点浮层的轻量适配层。
package app

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/overlay"
)

const (
	popoverGap          = overlay.PopoverGap
	popoverEdgeMargin   = overlay.PopoverEdgeMargin
	popoverMenuInset    = overlay.PopoverMenuInset
	popoverMenuRowH     = overlay.PopoverMenuRowH
	popoverMaxHeight    = overlay.PopoverMaxHeight
	popoverWidthCompact = overlay.PopoverWidthCompact
	popoverWidthDefault = overlay.PopoverWidthDefault
	popoverWidthWide    = overlay.PopoverWidthWide
	popoverWidthPanel   = overlay.PopoverWidthPanel
)

type popoverPlacement = overlay.PopoverPlacement

const (
	popoverTop    = overlay.PlacementTop
	popoverBottom = overlay.PlacementBottom
	popoverRight  = overlay.PlacementRight
)

type popoverAlign = overlay.PopoverAlign

const (
	popoverAlignStart  = overlay.AlignStart
	popoverAlignCenter = overlay.AlignCenter
	popoverAlignEnd    = overlay.AlignEnd
)

type popoverSurface = overlay.PopoverSurface

const (
	popoverSurfaceMenu  = overlay.SurfaceMenu
	popoverSurfacePanel = overlay.SurfacePanel
)

type popoverSpec struct {
	key          string
	anchorHandle ui.Handle
	fromPoint    bool
	point        ui.Point
	placement    popoverPlacement
	align        popoverAlign
	noGap        bool
	width        float32
	height       float32
	maxHeight    float32
	columnHandle ui.Handle
	surface      popoverSurface
	role         ui.Role
	label        string
	scrollState  *ui.ScrollState
	header       func()
	aside        func()
	body         func(card ui.Element)
	footer       func()
	handleEscape bool
	onClose      func()
	onCard       func(card ui.Element)
}

func popoverRowRadius(p palette) float32 {
	return overlay.PopoverRowRadius(p.core)
}

func applyPopoverShadow(el ui.Element, p palette) {
	p.core.ApplyPopoverShadow(el)
}

func popoverMotion(placement popoverPlacement) ui.ElementTransition {
	return overlay.PopoverMotion(placement)
}

func (a *app) buildPopover(c *ui.Context, p palette, spec popoverSpec) {
	overlay.Popover(c, p.core, overlay.PopoverSpec{
		Key:          spec.key,
		AnchorHandle: spec.anchorHandle,
		FromPoint:    spec.fromPoint,
		Point:        spec.point,
		Placement:    spec.placement,
		Align:        spec.align,
		NoGap:        spec.noGap,
		Width:        spec.width,
		Height:       spec.height,
		MaxHeight:    spec.maxHeight,
		ColumnHandle: spec.columnHandle,
		Surface:      spec.surface,
		Role:         spec.role,
		Label:        spec.label,
		ScrollState:  spec.scrollState,
		Header:       spec.header,
		Aside:        spec.aside,
		Body:         spec.body,
		Footer:       spec.footer,
		HandleEscape: spec.handleEscape,
		OnClose:      spec.onClose,
		OnCard:       spec.onCard,
	})
}
