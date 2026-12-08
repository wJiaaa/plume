// dialogs.go 实现 Excel 批量导入预览弹窗（含公式行禁用勾选）与批量多机二次核验弹窗。
package ssh

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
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

func (p *Plugin) buildImportModal(pal theme.Palette, m locales.Messages) {
	d := p.importModal
	if d == nil {
		return
	}
	reduced := pal.Reduced || p.reduceMotion()
	selRev := ui.NewSignal[uint64](0)
	errSig := ui.NewSignal(d.ErrText)
	countSelected := func() int {
		n := 0
		for i := range d.Preview.Rows {
			r := &d.Preview.Rows[i]
			if r.Selected && r.Selectable && !r.HasFormula {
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

	overlay.ModalDialog(pal, overlay.ModalDialogSpec{
		DialogKey: "ssh-import-dialog",
		Label:     m.SshImportTitle(),
		Width:     620,
		OnClose:   closeFn,
		Body: func() {
			ui.Column().Key("ssh-import-body").Style(s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space10)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Text(m.SshImportTitle()).Style(
						s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold),
						s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0),
					)
					action.Button(pal, action.ButtonSpec{
						Key: "ssh-import-repick", Label: m.SshImportPickFile(), Icon: icons.FileSpreadsheet,
						Tone: action.ToneOutline, Size: action.SizeSM,
						OnClick: func() { p.openImportDialog(m) },
					})
				})
				if d.Preview.FormulaCount > 0 {
					ui.Text(m.SshImportFormulaWarn()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Warning))
				}
				ui.Show(func() bool { return errSig.Get() != "" }, func() {
					ui.Text(errSig).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Danger))
				})

				if d.Loaded {
					ui.Box().Key("ssh-import-list-wrap").Style(
						s.Width(s.Fill), s.Height(240), s.Radius(pal.RBtn),
						s.BorderWidth(1), s.BorderColor(pal.LineSoft), s.Overflow(s.Clip),
					).Children(func() {
						anim.NativeScroll(pal, "ssh-import-scroll", kit.EnsureScroll(&d.Scroll), anim.NativeScrollOptions{Reduced: reduced}, func() {
							ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space6), s.Gap(theme.Space4)).Children(func() {
								for i := range d.Preview.Rows {
									p.buildImportPreviewRow(pal, i, &d.Preview.Rows[i], selRev)
								}
							})
						})
					})
				}

				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space8)).Children(func() {
					overlay.DialogActionButton(pal, "ssh-imp-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeFn)
					ui.Dynamic(func() {
						_ = selRev.Get()
						selectedCount := countSelected()
						overlay.DialogActionButton(pal, "ssh-imp-confirm", fmt.Sprintf("%s (%d)", m.SshImportConfirm(), selectedCount),
							overlay.DialogTonePrimary, selectedCount == 0, func() {
								n, _, err := domain.CommitImport(p.Store(), d.Preview)
								if err != nil {
									d.ErrText = err.Error()
									errSig.Set(d.ErrText)
									return
								}
								p.notifyToast(fmt.Sprintf("%s: %d", m.SshImportConfirm(), n), false)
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

func (p *Plugin) buildImportPreviewRow(pal theme.Palette, idx int, row *domain.ImportRow, selRev *ui.Signal[uint64]) {
	disabled := !row.Selectable || row.HasFormula
	attrs := []s.Attr{
		s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.Gap(theme.Space8),
		s.Radius(pal.RSM), s.Background(pal.Card), s.Align(s.Center),
	}
	if disabled {
		attrs = append(attrs, s.Opacity(0.55))
	}
	ui.Row().Key(fmt.Sprintf("ssh-imp-r-%d", idx)).Style(attrs...).Children(func() {
		ui.Dynamic(func() {
			_ = selRev.Get()
			checkIcon := icons.Square
			if row.Selected && !disabled {
				checkIcon = icons.CheckSquare
			}
			action.IconButton(pal, action.IconSpec{
				Key: fmt.Sprintf("ssh-imp-chk-%d", idx), Icon: checkIcon, Label: row.Name,
				Size: 20, IconSize: 14, Disabled: disabled,
				OnClick: func() {
					if !disabled {
						row.Selected = !row.Selected
						bumpRev(selRev)
					}
				},
			})
		})
		ui.Text(fmt.Sprintf("#%d %s (%s@%s)", row.RowNum, row.Name, row.User, domain.JoinEndpoint(row.Address, row.Port))).Style(
			s.FontSize(theme.FontCaption), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
		)
		if row.Reason != "" {
			tone := display.BadgeDanger
			if row.Duplicate {
				tone = display.BadgeWarning
			}
			display.Badge(pal, display.BadgeSpec{Key: fmt.Sprintf("ssh-imp-rsn-%d", idx), Text: row.Reason, Tone: tone})
		}
	})
}

func (p *Plugin) buildBatchModal(pal theme.Palette, m locales.Messages) {
	d := p.batchModal
	if d == nil {
		return
	}
	reduced := pal.Reduced || p.reduceMotion()
	selRev := ui.NewSignal[uint64](0)
	cmdSig := ui.NewSignal(d.Command)
	errSig := ui.NewSignal(d.ErrText)
	closeFn := func() {
		if !d.Running {
			p.batchModal = nil
			p.notifyModals()
		}
	}

	overlay.ModalDialog(pal, overlay.ModalDialogSpec{
		DialogKey: "ssh-batch-dialog", Label: m.SshBatchTitle(), Width: 640, BlockClose: d.Running, OnClose: closeFn,
		Body: func() {
			ui.Column().Key("ssh-batch-body").Style(s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space10)).Children(func() {
				ui.Text(m.SshBatchTitle()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(pal.Ink))
				ui.Text(m.SshBatchHint()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted))

				if d.Snapshot == nil {
					p.buildBatchStageSelect(pal, m, d, selRev, cmdSig)
				} else {
					p.buildBatchStageSnapshot(pal, d, reduced)
				}

				ui.Show(func() bool { return errSig.Get() != "" }, func() {
					ui.Text(errSig).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Danger))
				})

				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space8)).Children(func() {
					overlay.DialogActionButton(pal, "ssh-batch-cancel", m.CommonCancel(), overlay.DialogToneSecondary, d.Running, closeFn)
					if d.Snapshot == nil {
						overlay.DialogActionButton(pal, "ssh-batch-preview", m.SshBatchPreview(), overlay.DialogTonePrimary, false, func() {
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
						overlay.DialogActionButton(pal, "ssh-batch-run", m.SshBatchConfirm(), overlay.DialogToneDanger, d.Running, func() {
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

func (p *Plugin) buildBatchStageSelect(pal theme.Palette, m locales.Messages, d *batchExecModal, selRev *ui.Signal[uint64], cmdSig *ui.Signal[string]) {
	var hosts []domain.PublicHost
	if st := p.Store(); st != nil {
		hosts = st.ListPublic("", "")
	}
	ui.Row().Key("ssh-batch-hosts").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6)).Children(func() {
		for _, h := range hosts {
			hid := h.ID
			action.Chip(pal, action.ChipSpec{
				Key:   "ssh-bh-" + hid,
				Label: fmt.Sprintf("%s (%s@%s)", h.Name, h.User, h.Address),
				SelectedFunc: func() bool {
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
	form.TextField(pal, form.TextFieldSpec{
		InputKey: "ssh-batch-cmd", Value: cmdSig, Label: m.SshBatchCommandLabel(), Placeholder: "uptime && df -h /",
		OnChange: func(v string) { d.Command = v },
	})
}

func (p *Plugin) buildBatchStageSnapshot(pal theme.Palette, d *batchExecModal, reduced bool) {
	ui.Box().Key("ssh-batch-snap-wrap").Style(
		s.Width(s.Fill), s.Height(220), s.Radius(pal.RBtn),
		s.BorderWidth(1), s.BorderColor(pal.LineSoft), s.Overflow(s.Clip),
	).Children(func() {
		anim.NativeScroll(pal, "ssh-batch-scroll", kit.EnsureScroll(&d.Scroll), anim.NativeScrollOptions{Reduced: reduced}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space8), s.Gap(theme.Space6)).Children(func() {
				ui.Text("$ "+d.Snapshot.Command).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold), s.TextColor(pal.Accent),
				)
				for i, tgt := range d.Snapshot.Targets {
					ui.Column().Key(fmt.Sprintf("ssh-bs-t-%d", i)).Style(
						s.Width(s.Fill), s.Padding(theme.Space6), s.Gap(theme.Space2),
						s.Radius(pal.RSM), s.Background(pal.Card),
					).Children(func() {
						ui.Text(fmt.Sprintf("%s · %s@%s · %s", tgt.Name, tgt.User, tgt.Addr, tgt.Fingerprint)).Style(
							s.FontSize(theme.FontMicro), s.TextColor(pal.Ink),
						)
						if i < len(d.Results) {
							r := d.Results[i]
							statusCol := pal.Ok
							if r.Status != "ok" {
								statusCol = pal.Danger
							}
							ui.Text(fmt.Sprintf("[%s] %s %s", r.Status, r.Err, clipRunes(r.Output, 160))).Style(
								s.FontSize(theme.FontMicro), s.TextColor(statusCol),
							)
						}
					})
				}
			})
		})
	})
}

// SetTestImportPreview 供测试直接注入 Excel 导入预览数据并打开预览弹窗。
func (p *Plugin) SetTestImportPreview(prev domain.ImportPreview) {
	p.importGen++
	p.importModal = &importPreviewModal{Gen: p.importGen, Loaded: true, Preview: prev}
	p.notifyModals()
}

// HasAnyModal 报告 SSH 运维台内是否打开任意模态弹窗。
func (p *Plugin) HasAnyModal() bool {
	return p.hostModal != nil || p.tofuModal != nil || p.importModal != nil || p.batchModal != nil || p.sftpState.pendingDelete != nil
}

// TestBatchModalOpen 报告批量执行弹窗当前是否打开（供测试查询）。
func (p *Plugin) TestBatchModalOpen() bool {
	return p.batchModal != nil && strings.TrimSpace(p.batchModal.Command) >= ""
}

func (p *Plugin) exportTemplateToDownloads(m locales.Messages) {
	dst := filepath.Join(domain.DefaultDownloadsDir(), fmt.Sprintf("plume-ssh-hosts-template-%s.xlsx", time.Now().Format("20060102")))
	if err := domain.ExportTemplate(dst); err != nil {
		p.notifyToast(err.Error(), true)
		return
	}
	p.notifyToast(m.SshHostsExportTemplate()+": "+dst, false)
}

func (p *Plugin) openImportDialog(m locales.Messages) {
	p.importGen++
	gen := p.importGen
	p.importModal = &importPreviewModal{Gen: gen}
	p.notifyModals()
	if p.app != nil && p.app.Host.OpenFileDialog != nil {
		openFn := p.app.Host.OpenFileDialog
		go func() {
			paths, err := openFn(mygo.OpenDialogOptions{
				Title:   m.SshImportPickFile(),
				Filters: []mygo.FileFilter{{Name: "Excel (.xlsx)", Extensions: []string{"xlsx"}}},
			})
			if err != nil || len(paths) == 0 {
				return
			}
			prev, perr := domain.ParseImportXLSX(paths[0], p.Store())
			p.dispatchUI(func() {
				// 校验插件仍在启用态且弹窗世代号匹配，严防关闭弹窗后后台回调复活模态框。
				if !p.enabled.Load() || p.importModal == nil || p.importModal.Gen != gen {
					return
				}
				if perr != nil {
					p.importModal.ErrText = perr.Error()
					p.notifyModals()
					return
				}
				p.importModal.Preview = prev
				p.importModal.Loaded = true
				p.importModal.ErrText = ""
				p.notifyModals()
			})
		}()
	}
}
