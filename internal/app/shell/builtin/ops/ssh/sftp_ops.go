// sftp_ops.go 管理 SFTP 会话状态、受插件生命周期约束的异步上传/下载/取消、安全改名校验与删除操作。
package ssh

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
)

type pendingSFTPDelete struct {
	sessionID string
	client    *domain.SFTPClient
	entry     domain.SFTPEntry
}

type sftpUIState struct {
	sessionID     string
	client        *domain.SFTPClient
	cwd           string
	entries       []domain.SFTPEntry
	selectedPath  string
	renamingPath  string
	renameDraft   string
	renameEl      ui.Element
	pendingDelete *pendingSFTPDelete
	busy          bool
	transferring  bool
	errText       string
	opCancel      context.CancelFunc
	opGen         uint64
}

const sftpTransferTimeout = 30 * time.Minute

func (p *Plugin) pluginBaseCtx() context.Context {
	if st := p.life.Load(); st != nil && st.runCtx != nil {
		return st.runCtx
	}
	return context.Background()
}

func (p *Plugin) cancelSFTPOperation() {
	if p.sftpState.opCancel != nil {
		p.sftpState.opCancel()
		p.sftpState.opCancel = nil
	}
	p.sftpState.transferring = false
	p.sftpState.opGen++
	p.notifySFTP()
}

func (p *Plugin) beginSFTPTransfer() (context.Context, context.CancelFunc, uint64) {
	p.cancelSFTPOperation()
	ctx, cancel := context.WithTimeout(p.pluginBaseCtx(), sftpTransferTimeout)
	p.sftpState.opCancel = cancel
	p.sftpState.transferring = true
	p.sftpState.opGen++
	p.notifySFTP()
	return ctx, cancel, p.sftpState.opGen
}

func (p *Plugin) closeSFTPClient() {
	hadPendingDelete := p.sftpState.pendingDelete != nil
	p.cancelSFTPOperation()
	if p.sftpState.client != nil {
		_ = p.sftpState.client.Close()
		p.sftpState.client = nil
	}
	p.sftpState.sessionID = ""
	p.sftpState.cwd = ""
	p.sftpState.entries = nil
	p.sftpState.selectedPath = ""
	p.sftpState.renamingPath = ""
	p.sftpState.renameDraft = ""
	p.sftpState.pendingDelete = nil
	p.sftpState.busy = false
	p.sftpState.errText = ""
	p.notifySFTP()
	if hadPendingDelete {
		p.notifyModals()
	}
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
	p.notifySFTP()
	live := tab.Live
	sid := tab.SessionID

	baseCtx := p.pluginBaseCtx()
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		cli, err := live.OpenSFTP(ctx)
		if err != nil {
			p.dispatchUI(func() {
				if p.sftpState.sessionID == sid {
					p.sftpState.busy = false
					p.sftpState.errText = err.Error()
					p.notifySFTP()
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
			if !p.enabled.Load() || p.sftpState.sessionID != sid {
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
			p.notifySFTP()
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
	p.notifySFTP()
	baseCtx := p.pluginBaseCtx()
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		entries, err := cli.ListDir(ctx, dir)
		p.dispatchUI(func() {
			if !p.enabled.Load() || p.sftpState.sessionID != sid {
				return
			}
			p.sftpState.busy = false
			if err != nil {
				p.sftpState.errText = err.Error()
				p.notifySFTP()
				return
			}
			p.sftpState.cwd = dir
			p.sftpState.entries = entries
			p.notifySFTP()
		})
	}()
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
	if p.app == nil || p.app.Host.OpenFileDialog == nil {
		return
	}
	openFn := p.app.Host.OpenFileDialog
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
	if cli == nil || !p.enabled.Load() {
		return
	}
	ctx, cancel, gen := p.beginSFTPTransfer()
	go func() {
		defer cancel()
		defer p.dispatchUI(func() {
			if p.sftpState.opGen == gen {
				p.sftpState.opCancel = nil
				p.sftpState.transferring = false
				p.notifySFTP()
			}
		})
		for _, lp := range localPaths {
			if ctx.Err() != nil {
				break
			}
			if _, err := cli.UploadFile(ctx, lp, cwd, nil); err != nil {
				p.notifyToast(err.Error(), true)
				continue
			}
		}
		if ctx.Err() == nil {
			p.dispatchUI(func() { p.refreshSFTPDir(cwd) })
		}
	}()
}

func (p *Plugin) downloadSFTPEntryAsync(ent domain.SFTPEntry) {
	cli := p.sftpState.client
	if cli == nil || ent.IsDir || !p.enabled.Load() {
		return
	}
	ctx, cancel, gen := p.beginSFTPTransfer()
	go func() {
		defer cancel()
		defer p.dispatchUI(func() {
			if p.sftpState.opGen == gen {
				p.sftpState.opCancel = nil
				p.sftpState.transferring = false
				p.notifySFTP()
			}
		})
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
	if cli == nil || newName == "" || newName == ent.Name {
		p.notifySFTP()
		return
	}
	if !domain.IsSafeEntryName(newName) {
		p.sftpState.errText = domain.ErrUnsafePath.Error()
		p.notifySFTP()
		p.notifyToast(domain.ErrUnsafePath.Error(), true)
		return
	}
	p.notifySFTP()
	newPath := path.Join(path.Dir(ent.Path), newName)
	baseCtx := p.pluginBaseCtx()
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		if err := cli.Rename(ctx, ent.Path, newPath); err != nil {
			p.notifyToast(err.Error(), true)
			return
		}
		p.dispatchUI(func() { p.refreshSFTPDir(cwd) })
	}()
}

func (p *Plugin) deleteSFTPEntryAsync(sid string, cli *domain.SFTPClient, ent domain.SFTPEntry) {
	if cli == nil || p.sftpState.sessionID != sid || p.sftpState.client != cli {
		return
	}
	cwd := p.sftpState.cwd
	baseCtx := p.pluginBaseCtx()
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		if err := cli.Delete(ctx, ent.Path, ent.IsDir); err != nil {
			p.notifyToast(err.Error(), true)
			return
		}
		p.dispatchUI(func() {
			if p.sftpState.sessionID == sid && p.sftpState.client == cli {
				p.refreshSFTPDir(cwd)
			}
		})
	}()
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
