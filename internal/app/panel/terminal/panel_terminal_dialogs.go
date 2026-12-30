// panel_terminal_dialogs.go 渲染终端查找条、重命名弹窗与运行中前台进程关闭确认弹窗。
package terminal

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildTerminalSearchBar(st *TabState, panelRev *ui.Signal[uint64]) {
	if st == nil || st.Term == nil {
		return
	}
	bar := form.FindBar(form.FindBarSpec{
		Variant:     form.FindBarDocked,
		BarKey:      fmt.Sprintf("term-search-%d", st.ID),
		InputKey:    fmt.Sprintf("term-search-inp-%d", st.ID),
		PrevKey:     fmt.Sprintf("term-search-prev-%d", st.ID),
		NextKey:     fmt.Sprintf("term-search-next-%d", st.ID),
		CloseKey:    fmt.Sprintf("term-search-close-%d", st.ID),
		Query:       st.SearchQuerySignal(),
		Placeholder: locales.PanelTerminalSearchPlaceholder,
		PrevLabel:   locales.PanelTerminalSearchPrev,
		NextLabel:   locales.PanelTerminalSearchNext,
		CloseLabel:  locales.PanelTerminalSearchClose,
		AutoFocus:   true,
		Count: func() (int, int) {
			_ = panelRev.Get()
			return st.SearchStatus.Selected, st.SearchStatus.Total
		},
		ShiftHeld: func() bool {
			win := a.app.CurrentWindow()
			return win != nil && win.ShiftHeld
		},
		OnChange: func(v string) {
			if st.Term == nil {
				return
			}
			if v == "" {
				st.Term.EndSearch()
			} else {
				st.Term.Search(v)
			}
		},
		OnPrev: func() {
			if st.Term != nil {
				st.Term.SearchPrevious()
			}
		},
		OnNext: func() {
			if st.Term != nil {
				st.Term.SearchNext()
			}
		},
		OnClose: func() { a.closeTerminalSearch(st) },
	})
	st.SearchBar = bar
	ui.OnCleanup(func() {
		if st.SearchBar == bar {
			st.SearchBar = nil
		}
	})
}

func (a *view) buildTerminalCloseConfirmDialog(win *state.WindowScope) {
	if win == nil {
		win = a.app.MainWindow()
	}
	if win == nil {
		return
	}

	ui.Show(func() bool {
		return win.Confirms.WatchTerminalClose() != nil
	}, func() {
		st := win.Confirms.PeekTerminalClose()
		if st == nil {
			return
		}
		termTitle := st.Title
		kit.ConfirmDialog(overlay.ConfirmDialogSpec{
			BackdropKey:  "term-close-backdrop",
			DialogKey:    "term-close-dialog",
			Width:        400,
			EstHeight:    172,
			Title:        locales.PanelTerminalCloseConfirmTitle,
			Detail:       func() string { return locales.PanelTerminalCloseConfirmDetail(termTitle) },
			CancelKey:    "term-close-cancel",
			ConfirmKey:   "term-close-ok",
			ConfirmLabel: locales.PanelTerminalCloseConfirmButton,
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel: func() {
				win.Confirms.SetTerminalClose(nil)
			},
			OnConfirm: func() {
				target := win.Confirms.PeekTerminalClose()
				win.Confirms.SetTerminalClose(nil)
				if target != nil && target.TabID != 0 && a.host.ForceClosePanelTab != nil {
					a.host.ForceClosePanelTab(target.TabID)
				}
				a.notifyTerminalMetaAndFrame()
			},
		})
	})
}

func (a *view) openTerminalRenameDialog(st *TabState) {
	if st == nil {
		return
	}
	win := a.app.CurrentWindow()
	if win == nil {
		win = a.app.MainWindow()
	}
	if win == nil {
		return
	}
	win.Confirms.SetTerminalRename(&stateoverlay.TerminalRenameState{
		TabID: st.ID,
		Draft: st.CustomTitle,
	})
}

func (a *view) commitTerminalRename() {
	a.commitTerminalRenameFor(a.app.MainWindow())
}

func (a *view) commitTerminalRenameFor(win *state.WindowScope) {
	if win == nil {
		win = a.app.MainWindow()
	}
	if win == nil {
		return
	}
	st := win.Confirms.PeekTerminalRename()
	if st == nil {
		return
	}
	win.Confirms.SetTerminalRename(nil)
	if tab := a.host.tab(st.TabID); tab != nil {
		tab.CustomTitle = strings.TrimSpace(st.Draft)
		a.notifyPersist(tab.ID)
		a.notifyPopoutWindows()
	}
	a.notifyTerminalMetaAndFrame()
}

func (a *view) buildTerminalRenameDialog(win *state.WindowScope) {
	if win == nil {
		win = a.app.MainWindow()
	}
	if win == nil {
		return
	}

	ui.Show(func() bool {
		return win.Confirms.WatchTerminalRename() != nil
	}, func() {
		st := win.Confirms.PeekTerminalRename()
		if st == nil {
			return
		}
		draftSig := ui.NewSignal(st.Draft)

		closeDialog := func() {
			win.Confirms.SetTerminalRename(nil)
		}

		overlay.ModalDialog(overlay.ModalDialogSpec{
			BackdropKey: "term-ren-backdrop",
			DialogKey:   "term-ren-dialog",
			Label:       locales.TerminalRenameTitle,
			Width:       380,
			EstHeight:   164,
			OnClose:     closeDialog,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(14)).Children(func() {
					ui.Text(locales.TerminalRenameTitle).Style(
						s.FontSize(14), s.FontWeight(theme.WeightMedium),
						s.TextColor(s.Palette.Text),
					)
					box, _ := form.TextField(form.TextFieldSpec{
						BoxKey:      "term-ren-box",
						InputKey:    "term-ren-input",
						Value:       draftSig,
						Ref:         &st.InputHandle,
						Label:       locales.TerminalRenameTitle,
						Placeholder: locales.TerminalRenamePlaceholder,
						Height:      32,
						FontSize:    13,
						AutoFocus:   true,
						OnChange:    func(v string) { st.Draft = v },
						OnTextKey: func(k ui.TextKey) bool {
							if k.Key == ui.KeyEnter {
								st.Draft = k.Text()
								a.commitTerminalRenameFor(win)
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
						overlay.DialogActionButton("term-ren-cancel", locales.CommonCancel, overlay.DialogToneSecondary, false, closeDialog)
						overlay.DialogActionButton("term-ren-save", locales.ProjectEditSave, overlay.DialogTonePrimary, false, func() { a.commitTerminalRenameFor(win) })
					})
				})
			},
		})
	})
}
