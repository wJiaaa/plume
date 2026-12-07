// settings_overlays.go 实现 SettingsOverlayContributor，承载设置 › 工作树页的删除确认模态弹窗。
package worktree

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// HasSettingsOverlay 报告工作树设置页当前是否有子浮层或模态弹窗处于打开状态。
func (p *Plugin) HasSettingsOverlay() bool {
	return p.settings.deleteConfirm != nil
}

// ResetSettingsOverlays 关闭工作树设置页全部子浮层与确认弹窗。
func (p *Plugin) ResetSettingsOverlays() {
	p.settings.deleteConfirm = nil
}

// BuildSettingsOverlays 在宿主顶层 Overlay 槽位渲染工作树设置页的删除确认对话框。
func (p *Plugin) BuildSettingsOverlays(c *ui.Context, pal theme.Palette, m locales.Messages) {
	target := p.settings.deleteConfirm
	if target == nil {
		return
	}
	item := *target
	closeDlg := func() {
		p.ResetSettingsOverlays()
		c.Invalidate()
	}

	overlay.ModalDialog(c, pal, overlay.ModalDialogSpec{
		DialogKey: "wt-settings-del-dlg-" + item.SessionID,
		Label:     m.WtSettingsDeleteConfirmTitle(),
		Width:     440,
		OnClose:   closeDlg,
		Body: func() {
			ui.Column(c).FillWidth().Padding(20).Gap(12).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, icons.TriangleAlert).Size(16, 16).TextColor(pal.Danger).Shrink(0)
					ui.Text(c, m.WtSettingsDeleteConfirmTitle()).FontSize(15).FontWeight(600).TextColor(pal.Ink)
				})
				ui.Text(c, m.WtSettingsDeleteConfirmDetail(item.Record.Root, item.Record.Branch)).
					FontSize(13).LineHeight(1.5).TextColor(pal.InkMuted)
				isEN := strings.HasPrefix(strings.ToLower(m.CommonCancel()), "cancel")
				isDirty := item.Probe.Dirty || item.Probe.Conflicted || len(item.Probe.Uncommitted) > 0
				if isDirty {
					cnt := len(item.Probe.Uncommitted)
					if cnt == 0 {
						cnt = len(item.Probe.ConflictFiles)
					}
					warn := fmt.Sprintf("存在 %d 处未提交改动或冲突，安全删除会拒绝执行；请先提交或清理后再删。", cnt)
					if isEN {
						warn = fmt.Sprintf("%d uncommitted changes or conflicts found; safe delete will refuse until committed or cleaned.", cnt)
					}
					ui.Text(c, warn).FontSize(12).TextColor(pal.Danger).Wrap()
				}
				if !isDirty && item.Probe.UnmergedCount > 0 {
					warn := fmt.Sprintf("分支 %s 还有 %d 个未合并提交；本次仅移除工作树目录，分支将保留。", item.Record.Branch, item.Probe.UnmergedCount)
					if isEN {
						warn = fmt.Sprintf("Branch %s has %d unmerged commits; only the worktree directory will be removed and the branch will be kept.", item.Record.Branch, item.Probe.UnmergedCount)
					}
					ui.Text(c, warn).FontSize(12).TextColor(pal.Warning).Wrap()
				}
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Padding(4, 0, 0, 0).Children(func() {
					overlay.DialogActionButton(c, pal, "wt-del-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeDlg)
					overlay.DialogActionButton(c, pal, "wt-del-ok", m.CommonDelete(), overlay.DialogToneDanger, isDirty, func() {
						closeDlg()
						p.runDeleteManagedWorktree(item)
					})
				})
			})
		},
	})
}
