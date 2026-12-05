// panel_terminal_dialogs.go 渲染终端查找条、重命名弹窗与运行中前台进程关闭确认弹窗。
package terminal

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildTerminalSearchBar(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	if tab == nil || !tab.SearchOpen || tab.Term == nil {
		return
	}
	m := locales.In(c.Locale())
	if tab.SearchFocusPending {
		tab.SearchFocusPending = false
		tab.SearchHandle.Focus(c)
	}
	ui.Row(c.Key(fmt.Sprintf("term-search-%d", tab.Id))).Shrink(0).FillWidth().
		Padding(6, 10).Gap(6).AlignItems(ui.Center).
		Background(p.Card).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		prev := tab.SearchQuery
		box, _ := form.TextField(c, p, form.TextFieldSpec{
			InputKey:    fmt.Sprintf("term-search-inp-%d", tab.Id),
			Value:       &tab.SearchQuery,
			Handle:      &tab.SearchHandle,
			Label:       m.PanelTerminalSearchPlaceholder(),
			Placeholder: m.PanelTerminalSearchPlaceholder(),
			Height:      26,
			FontSize:    12.5,
			OnTextKey: func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter {
					if k.Mods == ui.Shift || a.Overlays.ShiftHeld {
						tab.Term.SearchPrevious()
					} else if k.Mods == 0 {
						tab.Term.SearchNext()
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
		if tab.SearchQuery != prev {
			if tab.SearchQuery == "" {
				tab.Term.EndSearch()
			} else {
				tab.Term.Search(tab.SearchQuery)
			}
		}
		if tab.SearchQuery != "" {
			st := tab.SearchStatus
			countText := fmt.Sprintf("%d / %d", st.Selected, st.Total)
			ui.Text(c, countText).FontSize(11.5).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
		}
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:      fmt.Sprintf("term-search-prev-%d", tab.Id),
			Icon:     icons.ChevronUp,
			Label:    m.PanelTerminalSearchPrev(),
			Tooltip:  m.PanelTerminalSearchPrev(),
			Size:     24,
			IconSize: 13,
			Radius:   p.RSM,
			OnClick:  func() { tab.Term.SearchPrevious() },
		})
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:      fmt.Sprintf("term-search-next-%d", tab.Id),
			Icon:     icons.ChevronDown,
			Label:    m.PanelTerminalSearchNext(),
			Tooltip:  m.PanelTerminalSearchNext(),
			Size:     24,
			IconSize: 13,
			Radius:   p.RSM,
			OnClick:  func() { tab.Term.SearchNext() },
		})
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:      fmt.Sprintf("term-search-close-%d", tab.Id),
			Icon:     icons.Close,
			Label:    m.PanelTerminalSearchClose(),
			Tooltip:  m.PanelTerminalSearchClose(),
			Size:     24,
			IconSize: 13,
			Radius:   p.RSM,
			OnClick:  func() { a.closeTerminalSearch(c, tab) },
		})
	})
}

func (a *view) buildTerminalCloseConfirmDialog(c *ui.Context, p theme.Palette) {
	st := a.Overlays.TerminalCloseConfirm
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
		BackdropKey:  "term-close-backdrop",
		DialogKey:    "term-close-dialog",
		Width:        400,
		EstHeight:    172,
		Title:        m.PanelTerminalCloseConfirmTitle(),
		Detail:       m.PanelTerminalCloseConfirmDetail(st.Title),
		CancelKey:    "term-close-cancel",
		ConfirmKey:   "term-close-ok",
		ConfirmLabel: m.PanelTerminalCloseConfirmButton(),
		ConfirmTone:  kit.DialogToneDanger,
		OnCancel:     func() { a.Overlays.TerminalCloseConfirm = nil },
		OnConfirm: func() {
			target := a.Overlays.TerminalCloseConfirm
			a.Overlays.TerminalCloseConfirm = nil
			if target.Popout != nil {
				a.host.ClosePanelWindow(target.Popout, true)
			} else if target.TabID != 0 {
				a.host.ForceClosePanelTab(c, target.TabID)
			}
		},
	})
}

func (a *view) openTerminalRenameDialog(c *ui.Context, tab *state.PanelTab) {
	if tab == nil || tab.Kind != state.PanelTerminal {
		return
	}
	a.Overlays.TerminalRename = &state.TerminalRenameState{
		TabID:        tab.Id,
		Draft:        tab.CustomTitle,
		FocusPending: true,
	}
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) findTerminalPanelTab(tabID int) *state.PanelTab {
	for _, tab := range a.Panels.PanelTabs {
		if tab != nil && tab.Id == tabID {
			return tab
		}
	}
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && pw.Tab != nil && pw.Tab.Id == tabID {
			return pw.Tab
		}
	}
	return nil
}

func (a *view) commitTerminalRename() {
	st := a.Overlays.TerminalRename
	if st == nil {
		return
	}
	a.Overlays.TerminalRename = nil
	if tab := a.findTerminalPanelTab(st.TabID); tab != nil && tab.Kind == state.PanelTerminal {
		tab.CustomTitle = strings.TrimSpace(st.Draft)
		a.host.SyncCurrentSessionPanelPersistence()
		a.host.NotifyPopoutWindows()
	}
}

func (a *view) buildTerminalRenameDialog(c *ui.Context, p theme.Palette) {
	st := a.Overlays.TerminalRename
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	if st.FocusPending {
		st.FocusPending = false
		st.InputHandle.Focus(c)
	}
	kit.ModalDialog(c, p, kit.ModalDialogSpec{
		BackdropKey: "term-ren-backdrop",
		DialogKey:   "term-ren-dialog",
		Label:       m.TerminalRenameTitle(),
		Width:       380,
		EstHeight:   164,
		OnClose:     func() { a.Overlays.TerminalRename = nil },
		Body: func() {
			ui.Column(c).FillWidth().Padding(20).Gap(14).Children(func() {
				ui.Text(c, m.TerminalRenameTitle()).FontSize(14).FontWeight(500).TextColor(p.Ink)
				box, _ := form.TextField(c, p, form.TextFieldSpec{
					BoxKey:      "term-ren-box",
					InputKey:    "term-ren-input",
					Value:       &st.Draft,
					Handle:      &st.InputHandle,
					Label:       m.TerminalRenameTitle(),
					Placeholder: m.TerminalRenamePlaceholder(),
					Height:      32,
					FontSize:    13,
					OnTextKey: func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter {
							st.Draft = k.Text()
							a.commitTerminalRename()
							return true
						}
						if k.Key == ui.KeyEscape {
							a.Overlays.TerminalRename = nil
							return true
						}
						return false
					},
				})
				box.FillWidth()
				ui.Row(c).FillWidth().Gap(8).Justify(ui.End).Children(func() {
					kit.DialogActionButton(c, "term-ren-cancel", m.CommonCancel(), kit.DialogToneSecondary, false, p, func() { a.Overlays.TerminalRename = nil })
					kit.DialogActionButton(c, "term-ren-save", m.ProjectEditSave(), kit.DialogTonePrimary, false, p, a.commitTerminalRename)
				})
			})
		},
	})
}
