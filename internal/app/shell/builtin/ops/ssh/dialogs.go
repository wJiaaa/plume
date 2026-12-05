// dialogs.go 实现 TOFU 首次指纹确认弹窗、Excel 批量导入预览弹窗（含公式行禁用勾选）与批量多机二次核验弹窗。
package ssh

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type tofuConfirmModal struct {
	HostID      string
	Addr        string
	KeyType     string
	Fingerprint string
	Pal         theme.Palette
}

type importPreviewModal struct {
	Gen     uint64
	Loaded  bool
	Preview domain.ImportPreview
	Scroll  ui.ScrollState
	ErrText string
}

type batchExecModal struct {
	SelectedHostIDs map[string]bool
	Command         string
	Snapshot        *domain.BatchSnapshot
	Running         bool
	Results         []domain.BatchResult
	ErrText         string
	Scroll          ui.ScrollState
}

func (p *Plugin) openBatchModal() {
	sel := map[string]bool{}
	for _, t := range p.tabs {
		if !t.Disconnected {
			sel[t.HostID] = true
		}
	}
	p.batchModal = &batchExecModal{SelectedHostIDs: sel}
}

func (p *Plugin) buildTofuModal(c *ui.Context, pal theme.Palette, m locales.Messages) {
	d := p.tofuModal
	if d == nil {
		return
	}
	overlay.ConfirmDialog(c, pal, overlay.ConfirmDialogSpec{
		DialogKey:    "ssh-tofu-dialog",
		Label:        m.SshTofuTitle(),
		Icon:         icons.ShieldCheck,
		IconColor:    pal.Accent,
		Title:        m.SshTofuTitle(),
		Detail:       m.SshTofuDetail(),
		CancelKey:    "ssh-tofu-cancel",
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   "ssh-tofu-trust",
		ConfirmLabel: m.SshTofuTrust(),
		ConfirmTone:  overlay.DialogTonePrimary,
		Body: func() {
			ui.Column(c.Key("ssh-tofu-fp-box")).FillWidth().Padding(theme.Space10).Gap(theme.Space4).
				Radius(pal.RBtn).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
				ui.Text(c, fmt.Sprintf("%s (%s)", d.Addr, d.KeyType)).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
				ui.Text(c, d.Fingerprint).FontSize(theme.FontCaption).TextColor(pal.Accent)
			})
		},
		OnCancel: func() {
			p.tofuModal = nil
			c.Invalidate()
		},
		OnConfirm: func() {
			st := p.Store()
			if st != nil {
				if err := st.TrustHostKeyIfAbsent(d.Addr, d.KeyType, d.Fingerprint); err != nil {
					p.notifyToast(err.Error(), true)
					p.tofuModal = nil
					c.Invalidate()
					return
				}
			}
			hostID := d.HostID
			p.tofuModal = nil
			p.connectHostAsync(hostID, pal)
			c.Invalidate()
		},
	})
}

func (p *Plugin) buildImportModal(c *ui.Context, pal theme.Palette, m locales.Messages) {
	d := p.importModal
	if d == nil {
		return
	}
	reduced := p.app != nil && p.app.ReduceMotion(c)
	closeFn := func() {
		p.importGen++
		p.importModal = nil
		c.Invalidate()
	}

	overlay.ModalDialog(c, pal, overlay.ModalDialogSpec{
		DialogKey: "ssh-import-dialog",
		Label:     m.SshImportTitle(),
		Width:     620,
		OnClose:   closeFn,
		Body: func() {
			ui.Column(c.Key("ssh-import-body")).FillWidth().Padding(theme.Space16).Gap(theme.Space10).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Text(c, m.SshImportTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(pal.Ink).Grow(1).MinWidth(0)
					action.Button(c, pal, action.ButtonSpec{
						Key: "ssh-import-repick", Label: m.SshImportPickFile(), Icon: icons.FileSpreadsheet, Tone: action.ToneOutline, Size: action.SizeSM,
						OnClick: func() { p.openImportDialog(c, m) },
					})
				})
				if d.Preview.FormulaCount > 0 {
					ui.Text(c, m.SshImportFormulaWarn()).FontSize(theme.FontCaption).TextColor(pal.Warning)
				}
				if d.ErrText != "" {
					ui.Text(c, d.ErrText).FontSize(theme.FontCaption).TextColor(pal.Danger)
				}

				selectedCount := 0
				if d.Loaded {
					ui.Box(c.Key("ssh-import-list-wrap")).FillWidth().Height(240).Radius(pal.RBtn).Border(1, pal.LineSoft).Clip().Children(func() {
						anim.NativeScroll(c, pal, "ssh-import-scroll", &d.Scroll, anim.NativeScrollOptions{Reduced: reduced}, func() {
							ui.Column(c).FillWidth().Padding(theme.Space6).Gap(theme.Space4).Children(func() {
								for i := range d.Preview.Rows {
									row := &d.Preview.Rows[i]
									if row.Selected && row.Selectable && !row.HasFormula {
										selectedCount++
									}
									p.buildImportPreviewRow(c, pal, i, row)
								}
							})
						})
					})
				}

				ui.Row(c).FillWidth().Justify(ui.End).Gap(theme.Space8).Children(func() {
					overlay.DialogActionButton(c, pal, "ssh-imp-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeFn)
					overlay.DialogActionButton(c, pal, "ssh-imp-confirm", fmt.Sprintf("%s (%d)", m.SshImportConfirm(), selectedCount),
						overlay.DialogTonePrimary, selectedCount == 0, func() {
							n, _, err := domain.CommitImport(p.Store(), d.Preview)
							if err != nil {
								d.ErrText = err.Error()
								return
							}
							p.notifyToast(fmt.Sprintf("%s: %d", m.SshImportConfirm(), n), false)
							p.importGen++
							p.importModal = nil
							c.Invalidate()
						})
				})
			})
		},
	})
}

func (p *Plugin) buildImportPreviewRow(c *ui.Context, pal theme.Palette, idx int, row *domain.ImportRow) {
	disabled := !row.Selectable || row.HasFormula
	checkIcon := icons.Square
	if row.Selected && !disabled {
		checkIcon = icons.CheckSquare
	}
	rEl := ui.Row(c.Key(fmt.Sprintf("ssh-imp-r-%d", idx))).FillWidth().Padding(theme.Space6, theme.Space8).
		Gap(theme.Space8).Radius(pal.RSM).Background(pal.Card).AlignItems(ui.Center)
	if disabled {
		rEl.Opacity(0.55)
	}
	rEl.Children(func() {
		action.IconButton(c, pal, action.IconSpec{
			Key:      fmt.Sprintf("ssh-imp-chk-%d", idx),
			Icon:     checkIcon,
			Label:    row.Name,
			Size:     20,
			IconSize: 14,
			Disabled: disabled,
			OnClick: func() {
				if !disabled {
					row.Selected = !row.Selected
					c.Invalidate()
				}
			},
		})
		ui.Text(c, fmt.Sprintf("#%d %s (%s@%s)", row.RowNum, row.Name, row.User, domain.JoinEndpoint(row.Address, row.Port))).
			FontSize(theme.FontCaption).TextColor(pal.Ink).Grow(1).MinWidth(0).NoWrap().Clip()
		if row.Reason != "" {
			tone := display.BadgeDanger
			if row.Duplicate {
				tone = display.BadgeWarning
			}
			display.Badge(c, pal, display.BadgeSpec{Key: fmt.Sprintf("ssh-imp-rsn-%d", idx), Text: row.Reason, Tone: tone})
		}
	})
}

func (p *Plugin) buildBatchModal(c *ui.Context, pal theme.Palette, m locales.Messages) {
	d := p.batchModal
	if d == nil {
		return
	}
	reduced := p.app != nil && p.app.ReduceMotion(c)
	closeFn := func() {
		if !d.Running {
			p.batchModal = nil
			c.Invalidate()
		}
	}

	overlay.ModalDialog(c, pal, overlay.ModalDialogSpec{
		DialogKey:  "ssh-batch-dialog",
		Label:      m.SshBatchTitle(),
		Width:      640,
		BlockClose: d.Running,
		OnClose:    closeFn,
		Body: func() {
			ui.Column(c.Key("ssh-batch-body")).FillWidth().Padding(theme.Space16).Gap(theme.Space10).Children(func() {
				ui.Text(c, m.SshBatchTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(pal.Ink)
				ui.Text(c, m.SshBatchHint()).FontSize(theme.FontCaption).TextColor(pal.InkMuted)

				if d.Snapshot == nil {
					// 阶段 1：选择目标主机 + 输入批量命令
					var hosts []domain.PublicHost
					if st := p.Store(); st != nil {
						hosts = st.ListPublic("", "")
					}
					ui.Row(c.Key("ssh-batch-hosts")).FillWidth().Wrap().Gap(theme.Space6).Children(func() {
						for _, h := range hosts {
							hid := h.ID
							action.Chip(c, pal, action.ChipSpec{
								Key:      "ssh-bh-" + hid,
								Label:    fmt.Sprintf("%s (%s@%s)", h.Name, h.User, h.Address),
								Selected: d.SelectedHostIDs[hid],
								Accent:   true,
								OnClick: func() {
									d.SelectedHostIDs[hid] = !d.SelectedHostIDs[hid]
									c.Invalidate()
								},
							})
						}
					})
					form.TextField(c, pal, form.TextFieldSpec{
						InputKey: "ssh-batch-cmd", Value: &d.Command, Label: m.SshBatchCommandLabel(), Placeholder: "uptime && df -h /",
					})
				} else {
					// 阶段 2：展示冻结的身份快照（账号/地址/指纹/完整命令）与执行结果
					ui.Box(c.Key("ssh-batch-snap-wrap")).FillWidth().Height(220).Radius(pal.RBtn).Border(1, pal.LineSoft).Clip().Children(func() {
						anim.NativeScroll(c, pal, "ssh-batch-scroll", &d.Scroll, anim.NativeScrollOptions{Reduced: reduced}, func() {
							ui.Column(c).FillWidth().Padding(theme.Space8).Gap(theme.Space6).Children(func() {
								ui.Text(c, "$ "+d.Snapshot.Command).FontSize(theme.FontCaption).FontWeight(theme.WeightSemibold).TextColor(pal.Accent)
								for i, tgt := range d.Snapshot.Targets {
									ui.Column(c.Key(fmt.Sprintf("ssh-bs-t-%d", i))).FillWidth().Padding(theme.Space6).Gap(theme.Space2).
										Radius(pal.RSM).Background(pal.Card).Children(func() {
										ui.Text(c, fmt.Sprintf("%s · %s@%s · %s", tgt.Name, tgt.User, tgt.Addr, tgt.Fingerprint)).
											FontSize(theme.FontMicro).TextColor(pal.Ink)
										if i < len(d.Results) {
											r := d.Results[i]
											statusCol := pal.Ok
											if r.Status != "ok" {
												statusCol = pal.Danger
											}
											ui.Text(c, fmt.Sprintf("[%s] %s %s", r.Status, r.Err, clipRunes(r.Output, 160))).
												FontSize(theme.FontMicro).TextColor(statusCol)
										}
									})
								}
							})
						})
					})
				}

				if d.ErrText != "" {
					ui.Text(c, d.ErrText).FontSize(theme.FontCaption).TextColor(pal.Danger)
				}

				ui.Row(c).FillWidth().Justify(ui.End).Gap(theme.Space8).Children(func() {
					overlay.DialogActionButton(c, pal, "ssh-batch-cancel", m.CommonCancel(), overlay.DialogToneSecondary, d.Running, closeFn)
					if d.Snapshot == nil {
						overlay.DialogActionButton(c, pal, "ssh-batch-preview", m.SshBatchPreview(), overlay.DialogTonePrimary, false, func() {
							var ids []string
							for id, on := range d.SelectedHostIDs {
								if on {
									ids = append(ids, id)
								}
							}
							snap, err := domain.PrepareBatchSnapshot(p.Store(), p.Pool(), ids, d.Command)
							if err != nil {
								d.ErrText = err.Error()
								return
							}
							d.Snapshot = &snap
							d.ErrText = ""
							c.Invalidate()
						})
					} else {
						overlay.DialogActionButton(c, pal, "ssh-batch-run", m.SshBatchConfirm(), overlay.DialogToneDanger, d.Running, func() {
							snap := *d.Snapshot
							d.Running = true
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
								})
							}()
						})
					}
				})
			})
		},
	})
}

func (p *Plugin) SetTestImportPreview(prev domain.ImportPreview) {
	p.importGen++
	p.importModal = &importPreviewModal{Gen: p.importGen, Loaded: true, Preview: prev}
}

func (p *Plugin) HasAnyModal() bool {
	return p.hostModal != nil || p.tofuModal != nil || p.importModal != nil || p.batchModal != nil
}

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

func (p *Plugin) openImportDialog(c *ui.Context, m locales.Messages) {
	p.importGen++
	gen := p.importGen
	p.importModal = &importPreviewModal{Gen: gen}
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
					return
				}
				p.importModal.Preview = prev
				p.importModal.Loaded = true
				p.importModal.ErrText = ""
			})
		}()
	}
	if c != nil {
		c.Invalidate()
	}
}
