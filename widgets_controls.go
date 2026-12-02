// widgets_controls.go 是根包对 internal/ui/{layout,form} 分栏拖拽、开关与旋钮原语的轻量适配层。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/form"
	"plume/internal/ui/layout"
)

type edgeResizerState = layout.EdgeResizerState

type edgeResizerSpec struct {
	key          string
	label        string
	enabled      bool
	topInset     float32
	curWidth     float32
	minWidth     float32
	maxWidth     float32
	defaultWidth float32
	prefWidth    *float32
	invertDelta  bool
	leftX        func(width float32) float32
	recompute    func() float32
	onReset      func()
	onCommit     func()
}

func buildEdgeResizer(c *ui.Context, st *edgeResizerState, spec edgeResizerSpec) (width float32, active bool) {
	return layout.EdgeResizer(c, st, layout.EdgeResizerSpec{
		Key:          spec.key,
		Label:        spec.label,
		Enabled:      spec.enabled,
		TopInset:     spec.topInset,
		BottomInset:  cardInset,
		CurWidth:     spec.curWidth,
		MinWidth:     spec.minWidth,
		MaxWidth:     spec.maxWidth,
		DefaultWidth: spec.defaultWidth,
		PrefWidth:    spec.prefWidth,
		InvertDelta:  spec.invertDelta,
		LeftX:        spec.leftX,
		Recompute:    spec.recompute,
		OnReset:      spec.onReset,
		OnCommit:     spec.onCommit,
	})
}

func splitPaneToggleButton(c *ui.Context, key, label, tip string, open, rightSide, reduced bool, p palette, onClick func()) ui.Element {
	return layout.SplitPaneToggle(c, p.core, key, label, tip, open, rightSide, reduced, onClick)
}

func plumeSwitch(c *ui.Context, key, label string, checked, reduced bool, p palette, onChange func(bool)) {
	form.Switch(c, p.core, key, label, checked, reduced, onChange)
}

func drawWhiteKnob(painter *ui.Painter, rect ui.Rect, radius float32, darkMix float32) {
	form.DrawWhiteKnob(painter, rect, radius, darkMix)
}
