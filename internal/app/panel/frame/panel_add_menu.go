// panel_add_menu.go 渲染右侧面板顶栏“+”号新建面板弹出菜单。
package frame

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// buildPanelAddMenu 画点击「+」后贴在其下方的添加面板菜单（对齐旧 Plume PanelAddMenu）：
// 展示图标、名称与右侧快捷键，已打开的单实例面板置灰不可重复添加；支持方向键/Home/End/Enter/Esc 与快捷键尾键直达。
func (a *view) buildPanelAddMenu(c *ui.Context, p theme.Palette) {
	if !a.Panels.PanelAddMenuOpen {
		return
	}
	if !a.Panels.PanelOpen {
		a.ClosePanelAddMenu()
		return
	}
	m := locales.In(c.Locale())
	entries := a.availablePanelCatalog(a.currentPanelSessionID(), m)
	enabled := make([]bool, len(entries))
	enabledIdx := make([]int, 0, len(entries))
	for i, entry := range entries {
		ok := entry.multiple || a.FindPanelTabByKind(entry.kind) == nil
		enabled[i] = ok
		if ok {
			enabledIdx = append(enabledIdx, i)
		}
	}
	if len(enabledIdx) == 0 {
		a.ClosePanelAddMenu()
		return
	}
	if a.Panels.PanelAddMenuIdx >= len(entries) || (a.Panels.PanelAddMenuIdx >= 0 && !enabled[a.Panels.PanelAddMenuIdx]) {
		a.Panels.PanelAddMenuIdx = -1
	}

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "panel-add-menu",
		AnchorHandle: a.Panels.PanelAddBtnHandle,
		Placement:    kit.PopoverBottom,
		Align:        kit.PopoverAlignStart,
		Width:        kit.PopoverWidthDefault,
		MaxHeight:    kit.PopoverMaxHeight,
		Surface:      kit.PopoverSurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        m.PanelAddMenuLabel(),
		HandleEscape: true,
		OnClose:      func() { a.ClosePanelAddMenu() },
		OnCard: func(card ui.Element) {
			card.Focusable().FocusRing(false).Bind(&a.Panels.PanelAddMenuHandle)
			hitEscape := card.OverlayShortcut(0, ui.KeyEscape)
			hitHome := card.OverlayShortcut(0, ui.KeyHome)
			hitEnd := card.OverlayShortcut(0, ui.KeyEnd)
			hitDown := card.OverlayShortcut(0, ui.KeyDown)
			hitUp := card.OverlayShortcut(0, ui.KeyUp)
			hitEnter := card.OverlayShortcut(0, ui.KeyEnter)
			hitSpace := card.OverlayShortcut(0, ui.KeySpace)
			hitConfirm := hitEnter || hitSpace
			var quickKind state.PanelTabKind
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
				a.ClosePanelAddMenu()
				a.Panels.PanelAddBtnHandle.Focus(c)
			case quickKind != "":
				a.launchPanelKind(c, quickKind)
			case hitConfirm && a.Panels.PanelAddMenuIdx >= 0 && enabled[a.Panels.PanelAddMenuIdx]:
				a.launchPanelKind(c, entries[a.Panels.PanelAddMenuIdx].kind)
			case hitHome:
				a.Panels.PanelAddMenuIdx = enabledIdx[0]
			case hitEnd:
				a.Panels.PanelAddMenuIdx = enabledIdx[len(enabledIdx)-1]
			case hitDown:
				pos := posInEnabled(a.Panels.PanelAddMenuIdx)
				a.Panels.PanelAddMenuIdx = enabledIdx[(pos+1)%len(enabledIdx)]
			case hitUp:
				pos := posInEnabled(a.Panels.PanelAddMenuIdx)
				if pos <= 0 {
					a.Panels.PanelAddMenuIdx = enabledIdx[len(enabledIdx)-1]
				} else {
					a.Panels.PanelAddMenuIdx = enabledIdx[pos-1]
				}
			}
		},
		Body: func(_ ui.Element) {
			for i, item := range entries {
				entry := item
				isEnabled := enabled[i]
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:          "panel-add-item-" + string(entry.kind),
					Icon:         entry.icon,
					Title:        entry.title,
					Tooltip:      entry.description,
					Active:       a.Panels.PanelAddMenuIdx == i,
					Disabled:     !isEnabled,
					TrailingText: entry.shortcutHint,
					OnClick:      func() { a.launchPanelKind(c, entry.kind) },
				})
			}
		},
	})
}
