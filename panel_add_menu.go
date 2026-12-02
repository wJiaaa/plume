// panel_add_menu.go 渲染右侧面板顶栏“+”号新建面板弹出菜单。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

// buildPanelAddMenu 画点击「+」后贴在其下方的添加面板菜单（对齐旧 Plume PanelAddMenu）：
// 展示图标、名称与右侧快捷键，已打开的单实例面板置灰不可重复添加；支持方向键/Home/End/Enter/Esc 与快捷键尾键直达。
func (a *app) buildPanelAddMenu(c *ui.Context, p palette) {
	if !a.panelAddMenuOpen {
		return
	}
	if !a.panelOpen {
		a.closePanelAddMenu()
		return
	}
	m := locales.In(c.Locale())
	entries := listedPanelCatalog(m)
	enabled := make([]bool, len(entries))
	enabledIdx := make([]int, 0, len(entries))
	for i, entry := range entries {
		ok := entry.multiple || a.findPanelTabByKind(entry.kind) == nil
		enabled[i] = ok
		if ok {
			enabledIdx = append(enabledIdx, i)
		}
	}
	if len(enabledIdx) == 0 {
		a.closePanelAddMenu()
		return
	}
	if a.panelAddMenuIdx >= len(entries) || (a.panelAddMenuIdx >= 0 && !enabled[a.panelAddMenuIdx]) {
		a.panelAddMenuIdx = -1
	}

	a.buildPopover(c, p, popoverSpec{
		key:          "panel-add-menu",
		anchorHandle: a.panelAddBtnHandle,
		placement:    popoverBottom,
		align:        popoverAlignStart,
		width:        popoverWidthDefault,
		maxHeight:    popoverMaxHeight,
		surface:      popoverSurfaceMenu,
		role:         ui.RoleMenu,
		label:        m.PanelAddMenuLabel(),
		handleEscape: true,
		onClose:      func() { a.closePanelAddMenu() },
		onCard: func(card ui.Element) {
			card.Focusable().FocusRing(false).Bind(&a.panelAddMenuHandle)
			hitEscape := card.OverlayShortcut(0, ui.KeyEscape)
			hitHome := card.OverlayShortcut(0, ui.KeyHome)
			hitEnd := card.OverlayShortcut(0, ui.KeyEnd)
			hitDown := card.OverlayShortcut(0, ui.KeyDown)
			hitUp := card.OverlayShortcut(0, ui.KeyUp)
			hitEnter := card.OverlayShortcut(0, ui.KeyEnter)
			hitSpace := card.OverlayShortcut(0, ui.KeySpace)
			hitConfirm := hitEnter || hitSpace
			var quickKind panelTabKind
			for i, entry := range entries {
				if enabled[i] && entry.tailKey != 0 && card.OverlayShortcut(0, entry.tailKey) {
					quickKind = entry.kind
				}
			}
			posInEnabled := func(idx int) int {
				for pos, entryIdx := range enabledIdx {
					if entryIdx == idx {
						return pos
					}
				}
				return -1
			}
			switch {
			case hitEscape:
				a.closePanelAddMenu()
				a.panelAddBtnHandle.Focus(c)
			case quickKind != "":
				a.launchPanelKind(c, quickKind)
			case hitConfirm && a.panelAddMenuIdx >= 0 && enabled[a.panelAddMenuIdx]:
				a.launchPanelKind(c, entries[a.panelAddMenuIdx].kind)
			case hitHome:
				a.panelAddMenuIdx = enabledIdx[0]
			case hitEnd:
				a.panelAddMenuIdx = enabledIdx[len(enabledIdx)-1]
			case hitDown:
				pos := posInEnabled(a.panelAddMenuIdx)
				a.panelAddMenuIdx = enabledIdx[(pos+1)%len(enabledIdx)]
			case hitUp:
				pos := posInEnabled(a.panelAddMenuIdx)
				if pos <= 0 {
					a.panelAddMenuIdx = enabledIdx[len(enabledIdx)-1]
				} else {
					a.panelAddMenuIdx = enabledIdx[pos-1]
				}
			}
		},
		body: func(_ ui.Element) {
			for i, item := range entries {
				entry := item
				isEnabled := enabled[i]
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:          "panel-add-item-" + string(entry.kind),
					icon:         entry.icon,
					title:        entry.title,
					tooltip:      entry.description,
					active:       a.panelAddMenuIdx == i,
					disabled:     !isEnabled,
					trailingText: entry.shortcutHint,
					onClick:      func() { a.launchPanelKind(c, entry.kind) },
				})
			}
		},
	})
}
