// panel_terminal_dialogs.go 渲染终端查找条、重命名弹窗与运行中前台进程关闭确认弹窗。
package terminal

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildTerminalSearchBar(tab *state.PanelTab, panelRev *ui.Signal[uint64], p theme.Palette) {
	if tab == nil || tab.Term == nil {
		return
	}
	m := locales.In(ui.Current().Locale())
	querySig := ui.NewSignal(tab.SearchQuery)
	tab.SearchFocusPending = false

	ui.Watch(panelRev.Get, func(_, _ uint64) {
		if tab.SearchQuery != querySig.Peek() {
			querySig.Set(tab.SearchQuery)
		}
		if tab.SearchFocusPending {
			tab.SearchFocusPending = false
			if tab.SearchHandle.Valid() {
				tab.SearchHandle.Focus()
			}
		}
	})

	ui.Row().Key(fmt.Sprintf("term-search-%d", tab.Id)).Style(
		s.NoShrink(true), s.Width(s.Fill),
		s.Padding(6, 10), s.Gap(6), s.Align(s.Center),
		s.Background(p.Card), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
	).Children(func() {
		box, _ := form.TextField(p, form.TextFieldSpec{
			InputKey:    fmt.Sprintf("term-search-inp-%d", tab.Id),
			Value:       querySig,
			Ref:         &tab.SearchHandle,
			Label:       m.PanelTerminalSearchPlaceholder(),
			Placeholder: m.PanelTerminalSearchPlaceholder(),
			Height:      26,
			FontSize:    12.5,
			AutoFocus:   true,
			OnChange: func(v string) {
				tab.SearchQuery = v
				if tab.Term == nil {
					return
				}
				if v == "" {
					tab.Term.EndSearch()
				} else {
					tab.Term.Search(v)
				}
			},
			OnTextKey: func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter {
					if tab.Term != nil {
						if k.Mods == ui.Shift || a.Overlays.ShiftHeld {
							tab.Term.SearchPrevious()
						} else if k.Mods == 0 {
							tab.Term.SearchNext()
						}
					}
					return true
				}
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					a.closeTerminalSearch(tab)
					return true
				}
				return false
			},
		})
		box.Style(s.Grow(1), s.MinWidth(0))

		ui.Show(func() bool { return querySig.Get() != "" }, func() {
			ui.Text(func() string {
				_ = panelRev.Get()
				st := tab.SearchStatus
				return fmt.Sprintf("%d / %d", st.Selected, st.Total)
			}).Style(s.FontSize(11.5), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
		})

		kit.IconButton(p, kit.IconButtonSpec{
			Key:      fmt.Sprintf("term-search-prev-%d", tab.Id),
			Icon:     icons.ChevronUp,
			Label:    m.PanelTerminalSearchPrev(),
			Tooltip:  m.PanelTerminalSearchPrev(),
			Size:     24,
			IconSize: 13,
			Radius:   p.RSM,
			OnClick: func() {
				if tab.Term != nil {
					tab.Term.SearchPrevious()
				}
			},
		})
		kit.IconButton(p, kit.IconButtonSpec{
			Key:      fmt.Sprintf("term-search-next-%d", tab.Id),
			Icon:     icons.ChevronDown,
			Label:    m.PanelTerminalSearchNext(),
			Tooltip:  m.PanelTerminalSearchNext(),
			Size:     24,
			IconSize: 13,
			Radius:   p.RSM,
			OnClick: func() {
				if tab.Term != nil {
					tab.Term.SearchNext()
				}
			},
		})
		kit.IconButton(p, kit.IconButtonSpec{
			Key:      fmt.Sprintf("term-search-close-%d", tab.Id),
			Icon:     icons.Close,
			Label:    m.PanelTerminalSearchClose(),
			Tooltip:  m.PanelTerminalSearchClose(),
			Size:     24,
			IconSize: 13,
			Radius:   p.RSM,
			OnClick:  func() { a.closeTerminalSearch(tab) },
		})
	})
}

func (a *view) buildTerminalCloseConfirmDialog(p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	overlayRev := a.Signals.Signal(kit.DomainOverlays)

	ui.Show(func() bool {
		_ = overlayRev.Get()
		return a.Overlays.TerminalCloseConfirm != nil
	}, func() {
		st := a.Overlays.TerminalCloseConfirm
		if st == nil {
			return
		}
		kit.ConfirmDialog(p, kit.ConfirmDialogSpec{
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
			OnCancel: func() {
				a.Overlays.TerminalCloseConfirm = nil
				a.Signals.Notify(kit.DomainOverlays)
			},
			OnConfirm: func() {
				target := a.Overlays.TerminalCloseConfirm
				a.Overlays.TerminalCloseConfirm = nil
				a.Signals.Notify(kit.DomainOverlays, kit.DomainPanel)
				if target == nil {
					return
				}
				if target.Popout != nil {
					if a.host.ClosePanelWindow != nil {
						a.host.ClosePanelWindow(target.Popout, true)
					}
				} else if target.TabID != 0 {
					if a.host.ForceClosePanelTab != nil {
						a.host.ForceClosePanelTab(target.TabID)
					}
				}
			},
		})
	})
}

func (a *view) openTerminalRenameDialog(tab *state.PanelTab) {
	if tab == nil || tab.Kind != state.PanelTerminal {
		return
	}
	a.Overlays.TerminalRename = &state.TerminalRenameState{
		TabID:        tab.Id,
		Draft:        tab.CustomTitle,
		FocusPending: true,
	}
	a.Signals.Notify(kit.DomainOverlays)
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
		if a.host.SyncCurrentSessionPanelPersistence != nil {
			a.host.SyncCurrentSessionPanelPersistence()
		}
		if a.host.NotifyPopoutWindows != nil {
			a.host.NotifyPopoutWindows()
		}
	}
	a.Signals.Notify(kit.DomainOverlays, kit.DomainPanel)
}

func (a *view) buildTerminalRenameDialog(p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	overlayRev := a.Signals.Signal(kit.DomainOverlays)

	ui.Show(func() bool {
		_ = overlayRev.Get()
		return a.Overlays.TerminalRename != nil
	}, func() {
		st := a.Overlays.TerminalRename
		if st == nil {
			return
		}
		draftSig := ui.NewSignal(st.Draft)
		st.FocusPending = false

		closeDialog := func() {
			a.Overlays.TerminalRename = nil
			a.Signals.Notify(kit.DomainOverlays)
		}

		kit.ModalDialog(p, kit.ModalDialogSpec{
			BackdropKey: "term-ren-backdrop",
			DialogKey:   "term-ren-dialog",
			Label:       m.TerminalRenameTitle(),
			Width:       380,
			EstHeight:   164,
			OnClose:     closeDialog,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(14)).Children(func() {
					ui.Text(m.TerminalRenameTitle()).Style(s.FontSize(14), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
					box, _ := form.TextField(p, form.TextFieldSpec{
						BoxKey:      "term-ren-box",
						InputKey:    "term-ren-input",
						Value:       draftSig,
						Ref:         &st.InputHandle,
						Label:       m.TerminalRenameTitle(),
						Placeholder: m.TerminalRenamePlaceholder(),
						Height:      32,
						FontSize:    13,
						AutoFocus:   true,
						OnChange:    func(v string) { st.Draft = v },
						OnTextKey: func(k ui.TextKey) bool {
							if k.Key == ui.KeyEnter {
								st.Draft = k.Text()
								a.commitTerminalRename()
								return true
							}
							if k.Key == ui.KeyEscape {
								closeDialog()
								return true
							}
							return false
						},
					})
					box.Style(s.Width(s.Fill))
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End)).Children(func() {
						kit.DialogActionButton("term-ren-cancel", m.CommonCancel(), kit.DialogToneSecondary, false, p, closeDialog)
						kit.DialogActionButton("term-ren-save", m.ProjectEditSave(), kit.DialogTonePrimary, false, p, a.commitTerminalRename)
					})
				})
			},
		})
	})
}
