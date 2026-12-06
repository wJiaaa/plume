// sftp_drawer.go 实现 SFTP 抽屉面板 UI（工具栏、取消按钮、文件列表、原位改名、快捷键与拖入上传）。
package ssh

import (
	"path"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildSFTPDrawer(c *ui.Context, pal theme.Palette, m locales.Messages, totalH float32) {
	drawerH := float32(236)
	if totalH > 0 {
		drawerH = min(float32(280), max(float32(180), totalH*0.36))
	}
	reduced := p.app != nil && p.app.ReduceMotion(c)

	drawer := ui.Column(c.Key("ssh-sftp-drawer")).FillWidth().Height(drawerH).Shrink(0).
		Background(pal.Sidebar).BorderWidth(1, 0, 0, 0).BorderColor(pal.Line).Clip()

	// 支持从本地文件系统直接拖入文件上传（覆盖远端同名文件，拒绝文件夹与非常规文件）。
	if dropped := drawer.DroppedFiles(); len(dropped) > 0 {
		p.uploadLocalPathsAsync(dropped)
	}
	dragOver := drawer.FileDragOver()

	// F2 触发选中条目原位改名；Delete / Backspace 删除选中文件或空目录。
	if sel, ok := p.selectedSFTPEntry(); ok && p.sftpState.renamingPath == "" {
		if drawer.Shortcut(0, ui.KeyF2) {
			p.sftpState.renamingPath = sel.Path
			p.sftpState.renameDraft = sel.Name
			c.Invalidate()
		}
		if drawer.Shortcut(0, ui.KeyDelete) || drawer.Shortcut(0, ui.KeyBackspace) {
			if p.sftpState.client != nil {
				p.sftpState.pendingDelete = &pendingSFTPDelete{
					sessionID: p.sftpState.sessionID,
					client:    p.sftpState.client,
					entry:     sel,
				}
				c.Invalidate()
			}
		}
	}

	drawer.Children(func() {
		// 1. 顶部工具栏
		ui.Row(c.Key("ssh-sftp-bar")).FillWidth().Height(34).Padding(0, theme.Space10).Gap(theme.Space6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Text(c, m.SshSftpTitle()).FontSize(theme.FontLabel).FontWeight(theme.WeightSemibold).TextColor(pal.Ink).NoWrap().Shrink(0)
			ui.Text(c, p.sftpState.cwd).FontSize(theme.FontMicro).TextColor(pal.InkMuted).Grow(1).MinWidth(0).SingleLine().TruncateStart().Tooltip(p.sftpState.cwd)
			action.Button(c, pal, action.ButtonSpec{
				Key: "ssh-sftp-home", Label: m.SshSftpHome(), Tone: action.ToneGhost, Size: action.SizeXS,
				OnClick: func() { p.openSFTPForActiveTab() },
			})
			action.Button(c, pal, action.ButtonSpec{
				Key: "ssh-sftp-up", Label: m.SshSftpUp(), Tone: action.ToneGhost, Size: action.SizeXS,
				OnClick: func() {
					if p.sftpState.cwd != "" && p.sftpState.cwd != "/" {
						p.refreshSFTPDir(path.Dir(p.sftpState.cwd))
					}
				},
			})
			action.Button(c, pal, action.ButtonSpec{
				Key: "ssh-sftp-refresh", Label: m.SshSftpRefresh(), Icon: icons.RefreshCw, Tone: action.ToneGhost, Size: action.SizeXS,
				OnClick: func() { p.refreshSFTPDir(p.sftpState.cwd) },
			})
			action.Button(c, pal, action.ButtonSpec{
				Key: "ssh-sftp-upload", Label: m.SshSftpUpload(), Icon: icons.CloudUpload, Tone: action.ToneOutline, Size: action.SizeXS,
				OnClick: func() { p.pickAndUploadSFTP(m) },
			})
			if p.sftpState.transferring && p.sftpState.opCancel != nil {
				action.Button(c, pal, action.ButtonSpec{
					Key: "ssh-sftp-cancel", Label: m.CommonCancel(), Icon: icons.Close, Tone: action.ToneDangerOutline, Size: action.SizeXS,
					OnClick: func() {
						p.cancelSFTPOperation()
						c.Invalidate()
					},
				})
			}
		})

		if p.sftpState.errText != "" {
			ui.Text(c, p.sftpState.errText).FontSize(theme.FontMicro).TextColor(pal.Danger).Padding(theme.Space4, theme.Space10)
		}
		if dragOver {
			ui.Row(c.Key("ssh-sftp-drop-banner")).FillWidth().Padding(theme.Space6, theme.Space10).Background(pal.AccentDim).Children(func() {
				ui.Text(c, m.SshSftpDropHint()).FontSize(theme.FontCaption).TextColor(pal.Accent)
			})
		}

		// 2. 文件列表
		anim.NativeScroll(c, pal, "ssh-sftp-scroll", &p.sftpScroll, anim.NativeScrollOptions{Reduced: reduced}, func() {
			ui.Column(c.Key("ssh-sftp-list")).FillWidth().Padding(theme.Space6, theme.Space10).Gap(theme.Space2).Children(func() {
				if len(p.sftpState.entries) == 0 && !p.sftpState.busy {
					ui.Text(c, m.SshSftpEmpty()).FontSize(theme.FontCaption).TextColor(pal.InkFaint).Padding(theme.Space8, 0)
					return
				}
				for _, ent := range p.sftpState.entries {
					p.buildSFTPRow(c, pal, m, ent)
				}
			})
		})
	})
}

func (p *Plugin) buildSFTPRow(c *ui.Context, pal theme.Palette, m locales.Messages, ent domain.SFTPEntry) {
	selected := p.sftpState.selectedPath == ent.Path
	renaming := p.sftpState.renamingPath == ent.Path

	row := ui.Row(c.Key("ssh-sftp-row-"+ent.Path)).FillWidth().Height(theme.HeightMD).Padding(0, theme.Space8).
		Gap(theme.Space8).Radius(pal.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if selected {
		row.Background(pal.AccentDim)
	} else if row.Hovered() {
		row.Background(pal.CardHover)
	}
	pal.Hover(row)
	if row.Clicked() {
		p.sftpState.selectedPath = ent.Path
		c.Invalidate()
	}
	if row.DoubleClicked() && ent.IsDir {
		p.refreshSFTPDir(ent.Path)
	}

	row.Children(func() {
		ic := icons.File
		icCol := pal.InkMuted
		if ent.IsDir {
			ic = icons.Folder
			icCol = theme.FolderIconColor(pal.DarkMix)
		}
		ui.Icon(c, ic).Size(14, 14).TextColor(icCol).Shrink(0)
		if renaming {
			box, in := form.TextField(c, pal, form.TextFieldSpec{
				InputKey: "ssh-sftp-ren-in", Value: &p.sftpState.renameDraft, Height: theme.HeightXS, Handle: &p.sftpState.renameH,
			})
			box.Grow(1).MinWidth(0)
			if in.Submitted() {
				p.commitSFTPRename(ent)
			}
			if in.Shortcut(0, ui.KeyEscape) {
				p.sftpState.renamingPath = ""
			}
		} else {
			ui.Text(c, ent.Name).FontSize(theme.FontSmall).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine()
		}
		if !ent.IsDir {
			ui.Text(c, formatBytes(ent.Size)).FontSize(theme.FontMicro).TextColor(pal.InkFaint).NoWrap().Shrink(0)
			action.IconButton(c, pal, action.IconSpec{
				Key: "ssh-sftp-dl-" + ent.Path, Icon: icons.Download, Label: m.SshSftpDownload(), Size: 20, IconSize: 12,
				OnClick: func() { p.downloadSFTPEntryAsync(ent) },
			})
		}
		action.IconButton(c, pal, action.IconSpec{
			Key: "ssh-sftp-ren-" + ent.Path, Icon: icons.Pencil, Label: m.SshSftpRename(), Size: 20, IconSize: 11.5,
			OnClick: func() {
				p.sftpState.renamingPath = ent.Path
				p.sftpState.renameDraft = ent.Name
				c.Invalidate()
			},
		})
		action.IconButton(c, pal, action.IconSpec{
			Key: "ssh-sftp-del-" + ent.Path, Icon: icons.Trash2, Label: m.SshSftpDelete(), Size: 20, IconSize: 11.5, Tone: action.IconToneDangerHover,
			OnClick: func() {
				if p.sftpState.client != nil {
					p.sftpState.pendingDelete = &pendingSFTPDelete{
						sessionID: p.sftpState.sessionID,
						client:    p.sftpState.client,
						entry:     ent,
					}
					c.Invalidate()
				}
			},
		})
	})
}

func (p *Plugin) buildSFTPDeleteModal(c *ui.Context, pal theme.Palette, m locales.Messages) {
	pending := p.sftpState.pendingDelete
	if pending == nil {
		return
	}
	// 若期间连接切换或断开，立刻失效弹窗防止跨主机误删同名路径。
	if pending.client == nil || p.sftpState.sessionID != pending.sessionID || p.sftpState.client != pending.client {
		p.sftpState.pendingDelete = nil
		return
	}
	target := *pending
	overlay.ConfirmDialog(c, pal, overlay.ConfirmDialogSpec{
		DialogKey:    "ssh-sftp-delete-dialog",
		Width:        420,
		Title:        m.SshSftpDelete(),
		Detail:       target.entry.Path,
		CancelKey:    "ssh-sftp-delete-cancel",
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   "ssh-sftp-delete-confirm",
		ConfirmLabel: m.SshSftpDelete(),
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			p.sftpState.pendingDelete = nil
			c.Invalidate()
		},
		OnConfirm: func() {
			p.sftpState.pendingDelete = nil
			p.deleteSFTPEntryAsync(target.sessionID, target.client, target.entry)
		},
	})
}
