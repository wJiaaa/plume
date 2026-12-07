// sftp_drawer.go 实现 SFTP 抽屉面板 UI（工具栏、取消按钮、文件列表、原位改名、快捷键与拖入上传）。
package ssh

import (
	"path"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildSFTPDrawer(pal theme.Palette, m locales.Messages, totalH float32) {
	drawerH := float32(236)
	if totalH > 0 {
		drawerH = min(float32(280), max(float32(180), totalH*0.36))
	}
	reduced := pal.Reduced || p.reduceMotion()
	dragOver := ui.NewSignal(false)

	drawer := ui.Column().Key("ssh-sftp-drawer").Style(
		s.Width(s.Fill), s.Height(drawerH), s.NoShrink(true),
		s.Background(pal.Sidebar), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.Line),
		s.Overflow(s.Clip),
	)

	// 支持从本地文件系统直接拖入文件上传（覆盖远端同名文件，拒绝文件夹与非常规文件）。
	drawer.OnFileDragOver(func(over bool) {
		dragOver.Set(over)
	}).OnFileDrop(func(files []string) {
		dragOver.Set(false)
		if len(files) > 0 {
			p.uploadLocalPathsAsync(files)
		}
	})

	// F2 触发选中条目原位改名；Delete / Backspace 删除选中文件或空目录。
	triggerDelete := func() {
		if p.sftpState.renamingPath != "" || p.sftpState.client == nil {
			return
		}
		if sel, ok := p.selectedSFTPEntry(); ok {
			p.sftpState.pendingDelete = &pendingSFTPDelete{
				sessionID: p.sftpState.sessionID,
				client:    p.sftpState.client,
				entry:     sel,
			}
			p.notifyModals()
		}
	}
	drawer.OnShortcut(0, ui.KeyF2, func() {
		if p.sftpState.renamingPath != "" {
			return
		}
		if sel, ok := p.selectedSFTPEntry(); ok {
			p.sftpState.renamingPath = sel.Path
			p.sftpState.renameDraft = sel.Name
			p.notifySFTP()
		}
	})
	drawer.OnShortcut(0, ui.KeyDelete, triggerDelete)
	drawer.OnShortcut(0, ui.KeyBackspace, triggerDelete)

	drawer.Children(func() {
		// 1. 顶部工具栏
		ui.Row().Key("ssh-sftp-bar").Style(
			s.Width(s.Fill), s.Height(34), s.NoShrink(true),
			s.Padding(0, theme.Space10), s.Gap(theme.Space6),
			s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.LineSoft),
		).Children(func() {
			ui.Text(m.SshSftpTitle()).Style(
				s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightSemibold),
				s.TextColor(pal.Ink), s.SingleLine(true), s.NoShrink(true),
			)
			cwdReader := func() string {
				_ = p.watchSFTP()
				return p.sftpState.cwd
			}
			ui.Text(cwdReader).Style(
				s.FontSize(theme.FontMicro), s.TextColor(pal.InkMuted),
				s.Grow(1), s.MinWidth(0), s.SingleLine(true),
			).TruncateStart().Tooltip(cwdReader)
			action.Button(pal, action.ButtonSpec{
				Key: "ssh-sftp-home", Label: m.SshSftpHome(), Tone: action.ToneGhost, Size: action.SizeXS,
				OnClick: func() { p.openSFTPForActiveTab() },
			})
			action.Button(pal, action.ButtonSpec{
				Key: "ssh-sftp-up", Label: m.SshSftpUp(), Tone: action.ToneGhost, Size: action.SizeXS,
				OnClick: func() {
					if p.sftpState.cwd != "" && p.sftpState.cwd != "/" {
						p.refreshSFTPDir(path.Dir(p.sftpState.cwd))
					}
				},
			})
			action.Button(pal, action.ButtonSpec{
				Key: "ssh-sftp-refresh", Label: m.SshSftpRefresh(), Icon: icons.RefreshCw, Tone: action.ToneGhost, Size: action.SizeXS,
				OnClick: func() { p.refreshSFTPDir(p.sftpState.cwd) },
			})
			action.Button(pal, action.ButtonSpec{
				Key: "ssh-sftp-upload", Label: m.SshSftpUpload(), Icon: icons.CloudUpload, Tone: action.ToneOutline, Size: action.SizeXS,
				OnClick: func() { p.pickAndUploadSFTP(m) },
			})
			ui.Show(func() bool {
				_ = p.watchSFTP()
				return p.sftpState.transferring && p.sftpState.opCancel != nil
			}, func() {
				action.Button(pal, action.ButtonSpec{
					Key: "ssh-sftp-cancel", Label: m.CommonCancel(), Icon: icons.Close,
					Tone: action.ToneDangerOutline, Size: action.SizeXS,
					OnClick: func() { p.cancelSFTPOperation() },
				})
			})
		})

		ui.Show(func() bool {
			_ = p.watchSFTP()
			return p.sftpState.errText != ""
		}, func() {
			ui.Text(func() string {
				_ = p.watchSFTP()
				return p.sftpState.errText
			}).Style(s.FontSize(theme.FontMicro), s.TextColor(pal.Danger), s.Padding(theme.Space4, theme.Space10))
		})

		ui.Show(dragOver, func() {
			ui.Row().Key("ssh-sftp-drop-banner").Style(
				s.Width(s.Fill), s.Padding(theme.Space6, theme.Space10), s.Background(pal.AccentDim),
			).Children(func() {
				ui.Text(m.SshSftpDropHint()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Accent))
			})
		})

		// 2. 文件列表
		anim.NativeScroll(pal, "ssh-sftp-scroll", kit.EnsureScroll(&p.sftpScroll), anim.NativeScrollOptions{Reduced: reduced}, func() {
			ui.Column().Key("ssh-sftp-list").Style(s.Width(s.Fill), s.Padding(theme.Space6, theme.Space10), s.Gap(theme.Space2)).Children(func() {
				ui.Dynamic(func() {
					_ = p.watchSFTP()
					if len(p.sftpState.entries) == 0 && !p.sftpState.busy {
						ui.Text(m.SshSftpEmpty()).Style(
							s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.Padding(theme.Space8, 0),
						)
						return
					}
					for _, ent := range p.sftpState.entries {
						p.buildSFTPRow(pal, m, ent)
					}
				})
			})
		})
	})
}

func (p *Plugin) buildSFTPRow(pal theme.Palette, m locales.Messages, ent domain.SFTPEntry) {
	selected := p.sftpState.selectedPath == ent.Path
	renaming := p.sftpState.renamingPath == ent.Path

	rowAttrs := []s.Attr{
		s.Width(s.Fill), s.Height(theme.HeightMD), s.Padding(0, theme.Space8),
		s.Gap(theme.Space8), s.Radius(pal.RSM), s.Align(s.Center), s.Cursor(s.CursorPointer),
		theme.HoverAttr(pal.Animating),
	}
	if selected {
		rowAttrs = append(rowAttrs, s.Background(pal.AccentDim))
	} else {
		rowAttrs = append(rowAttrs, s.Background(s.Transparent), s.Hover(s.Background(pal.CardHover)))
	}
	row := ui.Row().Key("ssh-sftp-row-" + ent.Path).Style(rowAttrs...)
	row.OnClick(func() {
		p.sftpState.selectedPath = ent.Path
		p.notifySFTP()
	})
	if ent.IsDir {
		row.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks == 2 {
				p.refreshSFTPDir(ent.Path)
			}
		})
	}

	row.Children(func() {
		ic := icons.File
		icCol := pal.InkMuted
		if ent.IsDir {
			ic = icons.Folder
			icCol = theme.FolderIconColor(pal.DarkMix)
		}
		ui.Icon(ic).Style(s.Width(14), s.Height(14), s.TextColor(icCol), s.NoShrink(true))
		if renaming {
			renSig := ui.NewSignal(p.sftpState.renameDraft)
			box, _ := form.TextField(pal, form.TextFieldSpec{
				InputKey:  "ssh-sftp-ren-in",
				Value:     renSig,
				Height:    theme.HeightXS,
				AutoFocus: true,
				Ref:       &p.sftpState.renameEl,
				OnChange:  func(v string) { p.sftpState.renameDraft = v },
				OnSubmit:  func() { p.commitSFTPRename(ent) },
				OnTextKey: func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						p.sftpState.renamingPath = ""
						p.notifySFTP()
						return true
					}
					return false
				},
			})
			box.Style(s.Grow(1), s.MinWidth(0))
		} else {
			ui.Text(ent.Name).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		}
		if !ent.IsDir {
			ui.Text(formatBytes(ent.Size)).Style(s.FontSize(theme.FontMicro), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
			action.IconButton(pal, action.IconSpec{
				Key: "ssh-sftp-dl-" + ent.Path, Icon: icons.Download, Label: m.SshSftpDownload(), Size: 20, IconSize: 12,
				OnClick: func() { p.downloadSFTPEntryAsync(ent) },
			})
		}
		action.IconButton(pal, action.IconSpec{
			Key: "ssh-sftp-ren-" + ent.Path, Icon: icons.Pencil, Label: m.SshSftpRename(), Size: 20, IconSize: 11.5,
			OnClick: func() {
				p.sftpState.renamingPath = ent.Path
				p.sftpState.renameDraft = ent.Name
				p.notifySFTP()
			},
		})
		action.IconButton(pal, action.IconSpec{
			Key: "ssh-sftp-del-" + ent.Path, Icon: icons.Trash2, Label: m.SshSftpDelete(), Size: 20, IconSize: 11.5, Tone: action.IconToneDangerHover,
			OnClick: func() {
				if p.sftpState.client != nil {
					p.sftpState.pendingDelete = &pendingSFTPDelete{
						sessionID: p.sftpState.sessionID,
						client:    p.sftpState.client,
						entry:     ent,
					}
					p.notifyModals()
				}
			},
		})
	})
}

func (p *Plugin) buildSFTPDeleteModal(pal theme.Palette, m locales.Messages) {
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
	overlay.ConfirmDialog(pal, overlay.ConfirmDialogSpec{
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
			p.notifyModals()
		},
		OnConfirm: func() {
			p.sftpState.pendingDelete = nil
			p.notifyModals()
			p.deleteSFTPEntryAsync(target.sessionID, target.client, target.entry)
		},
	})
}
