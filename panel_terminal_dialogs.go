// panel_terminal_dialogs.go 渲染终端查找条、重命名弹窗与运行中前台进程关闭确认弹窗。
package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/form"
)

type terminalCloseConfirmState struct {
	tabID  int
	title  string
	popout *panelPopoutWindow
}

type terminalRenameState struct {
	tabID        int
	draft        string
	inputHandle  ui.Handle
	focusPending bool
}

func (a *app) buildTerminalSearchBar(c *ui.Context, tab *panelTab, p palette) {
	if tab == nil || !tab.searchOpen || tab.term == nil {
		return
	}
	m := locales.In(c.Locale())
	if tab.searchFocusPending {
		tab.searchFocusPending = false
		tab.searchHandle.Focus(c)
	}
	ui.Row(c.Key(fmt.Sprintf("term-search-%d", tab.id))).Shrink(0).FillWidth().
		Padding(6, 10).Gap(6).AlignItems(ui.Center).
		Background(p.card).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
		prev := tab.searchQuery
		box, _ := form.TextField(c, p.core, form.TextFieldSpec{
			InputKey:    fmt.Sprintf("term-search-inp-%d", tab.id),
			Value:       &tab.searchQuery,
			Handle:      &tab.searchHandle,
			Label:       m.PanelTerminalSearchPlaceholder(),
			Placeholder: m.PanelTerminalSearchPlaceholder(),
			Height:      26,
			FontSize:    12.5,
			OnTextKey: func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter {
					if k.Mods == ui.Shift || a.shiftHeld {
						tab.term.SearchPrevious()
					} else if k.Mods == 0 {
						tab.term.SearchNext()
					}
					return true
				}
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					a.closeTerminalSearch(c, tab)
					return true
				}
				return false
			},
		})
		box.Grow(1).MinWidth(0)
		if tab.searchQuery != prev {
			if tab.searchQuery == "" {
				tab.term.EndSearch()
			} else {
				tab.term.Search(tab.searchQuery)
			}
		}
		if tab.searchQuery != "" {
			st := tab.searchStatus
			countText := fmt.Sprintf("%d / %d", st.Selected, st.Total)
			ui.Text(c, countText).FontSize(11.5).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
		}
		iconButton(c, p, iconButtonSpec{
			key:      fmt.Sprintf("term-search-prev-%d", tab.id),
			icon:     iconChevronUp,
			label:    m.PanelTerminalSearchPrev(),
			tooltip:  m.PanelTerminalSearchPrev(),
			size:     24,
			iconSize: 13,
			radius:   p.rSM,
			onClick:  func() { tab.term.SearchPrevious() },
		})
		iconButton(c, p, iconButtonSpec{
			key:      fmt.Sprintf("term-search-next-%d", tab.id),
			icon:     iconChevronDown,
			label:    m.PanelTerminalSearchNext(),
			tooltip:  m.PanelTerminalSearchNext(),
			size:     24,
			iconSize: 13,
			radius:   p.rSM,
			onClick:  func() { tab.term.SearchNext() },
		})
		iconButton(c, p, iconButtonSpec{
			key:      fmt.Sprintf("term-search-close-%d", tab.id),
			icon:     iconClose,
			label:    m.PanelTerminalSearchClose(),
			tooltip:  m.PanelTerminalSearchClose(),
			size:     24,
			iconSize: 13,
			radius:   p.rSM,
			onClick:  func() { a.closeTerminalSearch(c, tab) },
		})
	})
}

func (a *app) buildTerminalCloseConfirmDialog(c *ui.Context, p palette) {
	st := a.terminalCloseConfirm
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "term-close-backdrop",
		dialogKey:    "term-close-dialog",
		width:        400,
		estHeight:    172,
		title:        m.PanelTerminalCloseConfirmTitle(),
		detail:       m.PanelTerminalCloseConfirmDetail(st.title),
		cancelKey:    "term-close-cancel",
		confirmKey:   "term-close-ok",
		confirmLabel: m.PanelTerminalCloseConfirmButton(),
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.terminalCloseConfirm = nil },
		onConfirm: func() {
			target := a.terminalCloseConfirm
			a.terminalCloseConfirm = nil
			if target.popout != nil {
				a.closePanelWindow(target.popout, true)
			} else if target.tabID != 0 {
				a.forceClosePanelTab(c, target.tabID)
			}
		},
	})
}

func (a *app) openTerminalRenameDialog(c *ui.Context, tab *panelTab) {
	if tab == nil || tab.kind != panelTerminal {
		return
	}
	a.terminalRename = &terminalRenameState{
		tabID:        tab.id,
		draft:        tab.customTitle,
		focusPending: true,
	}
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) findTerminalPanelTab(tabID int) *panelTab {
	for _, tab := range a.panelTabs {
		if tab != nil && tab.id == tabID {
			return tab
		}
	}
	for _, pw := range a.panelWindows {
		if pw != nil && pw.tab != nil && pw.tab.id == tabID {
			return pw.tab
		}
	}
	return nil
}

func (a *app) commitTerminalRename() {
	st := a.terminalRename
	if st == nil {
		return
	}
	a.terminalRename = nil
	if tab := a.findTerminalPanelTab(st.tabID); tab != nil && tab.kind == panelTerminal {
		tab.customTitle = strings.TrimSpace(st.draft)
		a.syncCurrentSessionPanelPersistence()
		a.notifyPopoutWindows()
	}
}

func (a *app) buildTerminalRenameDialog(c *ui.Context, p palette) {
	st := a.terminalRename
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	if st.focusPending {
		st.focusPending = false
		st.inputHandle.Focus(c)
	}
	a.buildModalDialog(c, p, modalDialogSpec{
		backdropKey: "term-ren-backdrop",
		dialogKey:   "term-ren-dialog",
		label:       m.TerminalRenameTitle(),
		width:       380,
		estHeight:   164,
		onClose:     func() { a.terminalRename = nil },
		body: func() {
			ui.Column(c).FillWidth().Padding(20).Gap(14).Children(func() {
				ui.Text(c, m.TerminalRenameTitle()).FontSize(14).FontWeight(500).TextColor(p.ink)
				box, _ := form.TextField(c, p.core, form.TextFieldSpec{
					BoxKey:      "term-ren-box",
					InputKey:    "term-ren-input",
					Value:       &st.draft,
					Handle:      &st.inputHandle,
					Label:       m.TerminalRenameTitle(),
					Placeholder: m.TerminalRenamePlaceholder(),
					Height:      32,
					FontSize:    13,
					OnTextKey: func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter {
							st.draft = k.Text()
							a.commitTerminalRename()
							return true
						}
						if k.Key == ui.KeyEscape {
							a.terminalRename = nil
							return true
						}
						return false
					},
				})
				box.FillWidth()
				ui.Row(c).FillWidth().Gap(8).Justify(ui.End).Children(func() {
					a.dialogActionButton(c, "term-ren-cancel", m.CommonCancel(), dialogToneSecondary, false, p, func() { a.terminalRename = nil })
					a.dialogActionButton(c, "term-ren-save", m.ProjectEditSave(), dialogTonePrimary, false, p, a.commitTerminalRename)
				})
			})
		},
	})
}
