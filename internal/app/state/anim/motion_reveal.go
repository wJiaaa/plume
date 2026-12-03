// motion_reveal.go 是应用层对 internal/ui/molecules/form.Segmented 与 internal/ui/atoms/display 折叠/行露出组件的轻量适配层。
package anim

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func PlumeSegmented(c *ui.Context, key string, selected *int, labels []string, compact, reduced bool, p theme.Palette) (changed bool) {
	return form.Segmented(c, p, key, selected, labels, compact, reduced)
}

func PlumeCollapseTransition() ui.ElementTransition {
	return display.CollapseTransition()
}

func PlumeCollapsibleBlock(c *ui.Context, key string, open, reduced bool, body func()) {
	display.CollapsibleBlock(c, key, open, reduced, body)
}

func PlumeCollapse(c *ui.Context, key string, open, reduced bool, fn func()) float32 {
	return display.Collapse(c, key, open, reduced, fn)
}

func PlumeRevealRows(c *ui.Context, key string, rowCount int, live, reduced bool, fn func()) {
	display.RevealRows(c, key, rowCount, live, reduced, fn)
}
