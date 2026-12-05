// settings_overlays.go 实现 SettingsOverlayContributor，承载设置 › 工作树页的删除确认模态弹窗。
package worktree

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// HasSettingsOverlay 报告工作树设置页当前是否有子浮层或模态弹窗处于打开状态。
func (p *Plugin) HasSettingsOverlay() bool {
	p.uiMu.Lock()
	open := p.settings.deleteConfirm != nil
	p.uiMu.Unlock()
	return open
}

// ResetSettingsOverlays 关闭工作树设置页全部子浮层与确认弹窗。
func (p *Plugin) ResetSettingsOverlays() {
	p.uiMu.Lock()
	p.settings.deleteConfirm = nil
	p.uiMu.Unlock()
}

// BuildSettingsOverlays 在宿主顶层 Overlay 槽位渲染工作树设置页的删除确认对话框。
func (p *Plugin) BuildSettingsOverlays(c *ui.Context, pal theme.Palette, m locales.Messages) {
	p.uiMu.Lock()
	target := p.settings.deleteConfirm
	p.uiMu.Unlock()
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
				if len(item.Probe.Uncommitted) > 0 {
					ui.Text(c, m.WtDeleteWarnUncommitted(len(item.Probe.Uncommitted))).
						FontSize(12).TextColor(pal.Danger)
				}
				if item.Probe.UnmergedCount > 0 {
					ui.Text(c, m.WtDeleteWarnUnmerged(item.Record.Branch, item.Probe.UnmergedCount)).
						FontSize(12).TextColor(pal.Warning)
				}
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Padding(4, 0, 0, 0).Children(func() {
					overlay.DialogActionButton(c, pal, "wt-del-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeDlg)
					overlay.DialogActionButton(c, pal, "wt-del-ok", m.CommonDelete(), overlay.DialogToneDanger, false, func() {
						closeDlg()
						p.runDeleteManagedWorktree(item)
					})
				})
			})
		},
	})
}
