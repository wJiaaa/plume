// sftp_drawer.go 实现 SFTP 抽屉面板（双击进目录、F2 原位改名、Delete 删文件与空目录、上传覆盖禁目录、下载重名加序号、拖入上传）。
package ssh

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type sftpUIState struct {
	sessionID    string
	client       *domain.SFTPClient
	cwd          string
	entries      []domain.SFTPEntry
	selectedPath string
	renamingPath string
	renameDraft  string
	renameH      ui.Handle
	busy         bool
	errText      string
	opCancel     context.CancelFunc
}

func (p *Plugin) closeSFTPClient() {
	if p.sftpState.opCancel != nil {
		p.sftpState.opCancel()
		p.sftpState.opCancel = nil
	}
	if p.sftpState.client != nil {
		_ = p.sftpState.client.Close()
		p.sftpState.client = nil
	}
	p.sftpState.sessionID = ""
	p.sftpState.entries = nil
	p.sftpState.selectedPath = ""
	p.sftpState.renamingPath = ""
}

func (p *Plugin) openSFTPForActiveTab() {
	tab := p.activeTab()
	if tab == nil || tab.Live == nil || tab.Disconnected {
		p.closeSFTPClient()
		return
	}
	if p.sftpState.sessionID == tab.SessionID && p.sftpState.client != nil {
		p.refreshSFTPDir(p.sftpState.cwd)
		return
	}
	p.closeSFTPClient()
	p.sftpState.sessionID = tab.SessionID
	p.sftpState.busy = true
	p.sftpState.errText = ""
	live := tab.Live
	sid := tab.SessionID

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cli, err := live.OpenSFTP(ctx)
		if err != nil {
			p.dispatchUI(func() {
				if p.sftpState.sessionID == sid {
					p.sftpState.busy = false
					p.sftpState.errText = err.Error()
				}
			})
			return
		}
		home, herr := cli.HomeDir(ctx)
		if herr != nil || strings.TrimSpace(home) == "" {
			home = "/"
		}
		entries, lerr := cli.ListDir(ctx, home)
		p.dispatchUI(func() {
			if p.sftpState.sessionID != sid {
				_ = cli.Close()
				return
			}
			p.sftpState.client = cli
			p.sftpState.cwd = home
			p.sftpState.entries = entries
			p.sftpState.busy = false
			if lerr != nil {
				p.sftpState.errText = lerr.Error()
			}
		})
	}()
}

func (p *Plugin) refreshSFTPDir(dir string) {
	cli := p.sftpState.client
	sid := p.sftpState.sessionID
	if cli == nil {
		return
	}
	if dir == "" {
		dir = p.sftpState.cwd
	}
	p.sftpState.busy = true
	p.sftpState.errText = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		entries, err := cli.ListDir(ctx, dir)
		p.dispatchUI(func() {
			if p.sftpState.sessionID != sid {
				return
			}
			p.sftpState.busy = false
			if err != nil {
				p.sftpState.errText = err.Error()
				return
			}
			p.sftpState.cwd = dir
			p.sftpState.entries = entries
		})
	}()
}

func (p *Plugin) buildSFTPDrawer(c *ui.Context, pal theme.Palette, m locales.Messages, totalH float32) {
	drawerH := float32(236)
	if totalH > 0 {
		drawerH = min(float32(280), max(float32(180), totalH*0.36))
	}
	reduced := p.app != nil && p.app.ReduceMotion(c)

	drawer := ui.Column(c.Key("ssh-sftp-drawer")).FillWidth().Height(drawerH).Shrink(0).
		Background(pal.Sidebar).BorderWidth(1, 0, 0, 0).BorderColor(pal.Line).Clip()

	// 支持从本地文件系统直接拖入文件上传（覆盖远端同名文件，拒绝文件夹）。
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
			p.deleteSFTPEntryAsync(sel)
		}
	}

	drawer.Children(func() {
		// 1. 顶部工具栏
		ui.Row(c.Key("ssh-sftp-bar")).FillWidth().Height(34).Padding(0, theme.Space10).Gap(theme.Space6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Text(c, m.SshSftpTitle()).FontSize(theme.FontLabel).FontWeight(theme.WeightSemibold).TextColor(pal.Ink).NoWrap()
			ui.Text(c, p.sftpState.cwd).FontSize(theme.FontMicro).TextColor(pal.InkMuted).Grow(1).MinWidth(0).NoWrap().Clip()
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
			ui.Text(c, ent.Name).FontSize(theme.FontSmall).TextColor(pal.Ink).Grow(1).MinWidth(0).NoWrap().Clip()
		}
		if !ent.IsDir {
			ui.Text(c, formatBytes(ent.Size)).FontSize(theme.FontMicro).TextColor(pal.InkFaint).NoWrap()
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
			OnClick: func() { p.deleteSFTPEntryAsync(ent) },
		})
	})
}

func (p *Plugin) selectedSFTPEntry() (domain.SFTPEntry, bool) {
	for _, e := range p.sftpState.entries {
		if e.Path == p.sftpState.selectedPath {
			return e, true
		}
	}
	return domain.SFTPEntry{}, false
}

func (p *Plugin) pickAndUploadSFTP(m locales.Messages) {
	if p.app == nil || p.app.OpenFileDialog == nil {
		return
	}
	openFn := p.app.OpenFileDialog
	go func() {
		paths, err := openFn(mygo.OpenDialogOptions{Title: m.SshSftpUpload(), Multiple: true})
		if err != nil || len(paths) == 0 {
			return
		}
		p.dispatchUI(func() { p.uploadLocalPathsAsync(paths) })
	}()
}

func (p *Plugin) uploadLocalPathsAsync(localPaths []string) {
	cli, cwd := p.sftpState.client, p.sftpState.cwd
	if cli == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		for _, lp := range localPaths {
			if _, err := cli.UploadFile(ctx, lp, cwd, nil); err != nil {
				p.notifyToast(err.Error(), true)
				continue
			}
		}
		p.dispatchUI(func() { p.refreshSFTPDir(cwd) })
	}()
}

func (p *Plugin) downloadSFTPEntryAsync(ent domain.SFTPEntry) {
	cli := p.sftpState.client
	if cli == nil || ent.IsDir {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		saved, err := cli.DownloadFile(ctx, ent.Path, domain.DefaultDownloadsDir(), nil)
		if err != nil {
			p.notifyToast(err.Error(), true)
			return
		}
		p.notifyToast(saved, false)
	}()
}

func (p *Plugin) commitSFTPRename(ent domain.SFTPEntry) {
	cli, cwd := p.sftpState.client, p.sftpState.cwd
	newName := strings.TrimSpace(p.sftpState.renameDraft)
	p.sftpState.renamingPath = ""
	if cli == nil || newName == "" || newName == ent.Name || strings.Contains(newName, "/") {
		return
	}
	newPath := path.Join(path.Dir(ent.Path), newName)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := cli.Rename(ctx, ent.Path, newPath); err != nil {
			p.notifyToast(err.Error(), true)
			return
		}
		p.dispatchUI(func() { p.refreshSFTPDir(cwd) })
	}()
}

func (p *Plugin) deleteSFTPEntryAsync(ent domain.SFTPEntry) {
	cli, cwd := p.sftpState.client, p.sftpState.cwd
	if cli == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := cli.Delete(ctx, ent.Path, ent.IsDir); err != nil {
			p.notifyToast(err.Error(), true)
			return
		}
		p.dispatchUI(func() { p.refreshSFTPDir(cwd) })
	}()
}
