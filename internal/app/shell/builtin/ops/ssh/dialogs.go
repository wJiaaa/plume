// dialogs.go 实现 Excel 批量导入预览弹窗（含公式行禁用勾选）与批量多机二次核验弹窗。
package ssh

import (
	"context"
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type importPreviewModal struct {
	Gen     uint64
	Loaded  bool
	Preview domain.ImportPreview
	Scroll  *ui.ScrollState
	ErrText string
}

type batchExecModal struct {
	SelectedHostIDs map[string]bool
	Command         string
	Snapshot        *domain.BatchSnapshot
	Running         bool
	Results         []domain.BatchResult
	ErrText         string
	Scroll          *ui.ScrollState
}

func (p *Plugin) openBatchModal() {
	sel := map[string]bool{}
	for _, t := range p.tabs {
		if !t.Disconnected {
			sel[t.HostID] = true
		}
	}
	p.batchModal = &batchExecModal{SelectedHostIDs: sel}
	p.notifyModals()
}

func (p *Plugin) buildImportModal(m locales.Messages) {
	d := p.importModal
	if d == nil {
		return
	}
	c := ui.Current()
	r := theme.Reader()
	selRev := ui.NewSignal[uint64](0)
	errSig := ui.NewSignal(d.ErrText)
	countSelected := func() int {
		n := 0
		for i := range d.Preview.Rows {
			row := &d.Preview.Rows[i]
			if row.Selected && row.Selectable && !row.HasFormula {
				n++
			}
		}
		return n
	}
	closeFn := func() {
		p.importGen++
		p.importModal = nil
		p.notifyModals()
	}

	render := func(lm locales.Messages) {
		overlay.ModalDialog(overlay.ModalDialogSpec{
			DialogKey: "ssh-import-dialog",
			Label:     func() string { return lm.SshImportTitle() },
			Width:     620,
			OnClose:   closeFn,
			Body: func() {
				ui.Column().Key("ssh-import-body").Style(s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space10)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						ui.Text(lm.SshImportTitle()).Style(
							s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
							s.Grow(1), s.MinWidth(0),
						)
						action.Button(action.ButtonSpec{
							Key:     "ssh-import-repick",
							Label:   func() string { return lm.SshImportPickFile() },
							Icon:    icons.FileSpreadsheet,
							Tone:    action.ToneOutline,
							Size:    action.SizeSM,
							OnClick: func() { p.openImportDialog(peekMessages(c, lm)) },
						})
					})
					if d.Preview.FormulaCount > 0 {
						ui.Text(lm.SshImportFormulaWarn()).Style(
							s.FontSize(theme.FontCaption),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })),
						)
					}
					ui.Show(func() bool { return errSig.Get() != "" }, func() {
						ui.Text(errSig).Style(
							s.FontSize(theme.FontCaption),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
						)
					})

					if d.Loaded {
						ui.Box().Key("ssh-import-list-wrap").Style(
							s.Width(s.Fill), s.Height(240), s.BorderWidth(1), s.Overflow(s.Clip),
							theme.StyleOf(r, func(cur theme.Palette) s.Attr {
								return s.Of(s.Radius(cur.RBtn), s.BorderColor(cur.LineSoft))
							}),
						).Children(func() {
							layout.NativeScroll("ssh-import-scroll", kit.EnsureScroll(&d.Scroll), layout.NativeScrollOptions{}, func() {
								ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space6), s.Gap(theme.Space4)).Children(func() {
									for i := range d.Preview.Rows {
										p.buildImportPreviewRow(i, &d.Preview.Rows[i], selRev)
									}
								})
							})
						})
					}

					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space8)).Children(func() {
						overlay.DialogActionButton("ssh-imp-cancel", lm.CommonCancel(), overlay.DialogToneSecondary, false, closeFn)
						ui.DynamicOn(func() int {
							_ = selRev.Get()
							return countSelected()
						}, func(selectedCount int) {
							overlay.DialogActionButton("ssh-imp-confirm", fmt.Sprintf("%s (%d)", lm.SshImportConfirm(), selectedCount),
								overlay.DialogTonePrimary, selectedCount == 0, func() {
									n, _, err := domain.CommitImport(p.Store(), d.Preview)
									if err != nil {
										d.ErrText = err.Error()
										errSig.Set(d.ErrText)
										return
									}
									p.notifyToast(fmt.Sprintf("%s: %d", peekMessages(c, lm).SshImportConfirm(), n), false)
									p.importGen++
									p.importModal = nil
									p.notifyModals()
									p.notifyHosts()
								})
						})
					})
				})
			},
		})
	}
	if c != nil {
		ui.DynamicOn(c.Locale, func(loc string) { render(locales.In(loc)) })
		return
	}
	render(m)
}

func (p *Plugin) buildImportPreviewRow(idx int, row *domain.ImportRow, selRev *ui.Signal[uint64]) {
	r := theme.Reader()
	disabled := !row.Selectable || row.HasFormula
	attrs := []s.Attr{
		s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.Gap(theme.Space8), s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RSM), s.Background(cur.Card))
		}),
	}
	if disabled {
		attrs = append(attrs, s.Opacity(0.55))
	}
	ui.Row().Key(fmt.Sprintf("ssh-imp-r-%d", idx)).Style(attrs...).Children(func() {
		ui.DynamicOn(func() bool {
			_ = selRev.Get()
			return row.Selected && !disabled
		}, func(checked bool) {
			checkIcon := icons.Square
			if checked {
				checkIcon = icons.CheckSquare
			}
			action.IconButton(action.IconSpec{
				Key:      fmt.Sprintf("ssh-imp-chk-%d", idx),
				Icon:     checkIcon,
				Label:    func() string { return row.Name },
				Size:     20,
				IconSize: 14,
				Disabled: func() bool { return disabled },
				OnClick: func() {
					if !disabled {
						row.Selected = !row.Selected
						bumpRev(selRev)
					}
				},
			})
		})
		ui.Text(fmt.Sprintf("#%d %s (%s@%s)", row.RowNum, row.Name, row.User, domain.JoinEndpoint(row.Address, row.Port))).Style(
			s.FontSize(theme.FontCaption), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		)
		if row.Reason != "" {
			tone := display.BadgeDanger
			if row.Duplicate {
				tone = display.BadgeWarning
			}
			display.Badge(display.BadgeSpec{
				Key:  fmt.Sprintf("ssh-imp-rsn-%d", idx),
				Text: func() string { return row.Reason },
				Tone: tone,
			})
		}
	})
}

func (p *Plugin) buildBatchModal(m locales.Messages) {
	d := p.batchModal
	if d == nil {
		return
	}
	c := ui.Current()
	r := theme.Reader()
	selRev := ui.NewSignal[uint64](0)
	cmdSig := ui.NewSignal(d.Command)
	errSig := ui.NewSignal(d.ErrText)
	closeFn := func() {
		if !d.Running {
			p.batchModal = nil
			p.notifyModals()
		}
	}

	render := func(lm locales.Messages) {
		overlay.ModalDialog(overlay.ModalDialogSpec{
			DialogKey:  "ssh-batch-dialog",
			Label:      func() string { return lm.SshBatchTitle() },
			Width:      640,
			BlockClose: func() bool { return d.Running },
			OnClose:    closeFn,
			Body: func() {
				ui.Column().Key("ssh-batch-body").Style(s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space10)).Children(func() {
					ui.Text(lm.SshBatchTitle()).Style(
						s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
					)
					ui.Text(lm.SshBatchHint()).Style(
						s.FontSize(theme.FontCaption),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					)

					if d.Snapshot == nil {
						p.buildBatchStageSelect(lm, d, selRev, cmdSig)
					} else {
						p.buildBatchStageSnapshot(d)
					}

					ui.Show(func() bool { return errSig.Get() != "" }, func() {
						ui.Text(errSig).Style(
							s.FontSize(theme.FontCaption),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
						)
					})

					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space8)).Children(func() {
						overlay.DialogActionButton("ssh-batch-cancel", lm.CommonCancel(), overlay.DialogToneSecondary, d.Running, closeFn)
						if d.Snapshot == nil {
							overlay.DialogActionButton("ssh-batch-preview", lm.SshBatchPreview(), overlay.DialogTonePrimary, false, func() {
								var ids []string
								for id, on := range d.SelectedHostIDs {
									if on {
										ids = append(ids, id)
									}
								}
								snap, err := domain.PrepareBatchSnapshot(p.Store(), p.Pool(), ids, d.Command)
								if err != nil {
									d.ErrText = err.Error()
									errSig.Set(d.ErrText)
									return
								}
								d.Snapshot = &snap
								d.ErrText = ""
								p.notifyModals()
							})
						} else {
							overlay.DialogActionButton("ssh-batch-run", lm.SshBatchConfirm(), overlay.DialogToneDanger, d.Running, func() {
								snap := *d.Snapshot
								d.Running = true
								p.notifyModals()
								st, pool := p.Store(), p.Pool()
								baseCtx := p.pluginBaseCtx()
								go func() {
									ctx, cancel := context.WithTimeout(baseCtx, 2*time.Minute)
									defer cancel()
									res := domain.ExecuteBatch(ctx, st, pool, snap, 30*time.Second)
									p.dispatchUI(func() {
										if !p.enabled.Load() || p.batchModal == nil {
											return
										}
										p.batchModal.Results = res
										p.batchModal.Running = false
										p.notifyModals()
									})
								}()
							})
						}
					})
				})
			},
		})
	}
	if c != nil {
		ui.DynamicOn(c.Locale, func(loc string) { render(locales.In(loc)) })
		return
	}
	render(m)
}

func (p *Plugin) buildBatchStageSelect(m locales.Messages, d *batchExecModal, selRev *ui.Signal[uint64], cmdSig *ui.Signal[string]) {
	var hosts []domain.PublicHost
	if st := p.Store(); st != nil {
		hosts = st.ListPublic("", "")
	}
	ui.Row().Key("ssh-batch-hosts").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6)).Children(func() {
		for _, h := range hosts {
			hid := h.ID
			action.Chip(action.ChipSpec{
				Key:   "ssh-bh-" + hid,
				Label: fmt.Sprintf("%s (%s@%s)", h.Name, h.User, h.Address),
				Selected: func() bool {
					_ = selRev.Get()
					return d.SelectedHostIDs[hid]
				},
				Accent: true,
				OnClick: func() {
					d.SelectedHostIDs[hid] = !d.SelectedHostIDs[hid]
					bumpRev(selRev)
				},
			})
		}
	})
	form.TextField(form.TextFieldSpec{
		InputKey:    "ssh-batch-cmd",
		Value:       cmdSig,
		Label:       func() string { return m.SshBatchCommandLabel() },
		Placeholder: func() string { return "uptime && df -h /" },
		OnChange:    func(v string) { d.Command = v },
	})
}

func (p *Plugin) buildBatchStageSnapshot(d *batchExecModal) {
	r := theme.Reader()
	ui.Box().Key("ssh-batch-snap-wrap").Style(
		s.Width(s.Fill), s.Height(220), s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		layout.NativeScroll("ssh-batch-scroll", kit.EnsureScroll(&d.Scroll), layout.NativeScrollOptions{}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space8), s.Gap(theme.Space6)).Children(func() {
				ui.Text("$ "+d.Snapshot.Command).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
				)
				for i, tgt := range d.Snapshot.Targets {
					idx := i
					ui.Column().Key(fmt.Sprintf("ssh-bs-t-%d", idx)).Style(
						s.Width(s.Fill), s.Padding(theme.Space6), s.Gap(theme.Space2),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RSM), s.Background(cur.Card))
						}),
					).Children(func() {
						ui.Text(fmt.Sprintf("%s · %s@%s · %s", tgt.Name, tgt.User, tgt.Addr, tgt.Fingerprint)).Style(
							s.FontSize(theme.FontMicro),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
						)
						if idx < len(d.Results) {
							res := d.Results[idx]
							ui.Text(fmt.Sprintf("[%s] %s %s", res.Status, res.Err, clipRunes(res.Output, 160))).Style(
								s.FontSize(theme.FontMicro),
								s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
									if res.Status != "ok" {
										return cur.Danger
									}
									return cur.Ok
								})),
							)
						}
					})
				}
			})
		})
	})
}
