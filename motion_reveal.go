// motion_reveal.go 是根包对 internal/ui/form.Segmented 与 internal/ui/data 折叠/行露出组件的轻量适配层。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/data"
	"plume/internal/ui/form"
)

func plumeSegmented(c *ui.Context, key string, selected *int, labels []string, compact, reduced bool, p palette) (changed bool) {
	return form.Segmented(c, p.core, key, selected, labels, compact, reduced)
}

func plumeCollapseTransition() ui.ElementTransition {
	return data.CollapseTransition()
}

func plumeCollapsibleBlock(c *ui.Context, key string, open, reduced bool, body func()) {
	data.CollapsibleBlock(c, key, open, reduced, body)
}

func plumeCollapse(c *ui.Context, key string, open, reduced bool, fn func()) float32 {
	return data.Collapse(c, key, open, reduced, fn)
}

func plumeRevealRows(c *ui.Context, key string, rowCount int, live, reduced bool, fn func()) {
	data.RevealRows(c, key, rowCount, live, reduced, fn)
}
