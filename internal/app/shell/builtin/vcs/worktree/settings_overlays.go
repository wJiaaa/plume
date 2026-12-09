// settings_overlays.go 实现 SettingsOverlayContributor，承载设置 › 工作树页的删除确认模态弹窗。
package worktree

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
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
	p.notifyOverlayUI()
}

// BuildSettingsOverlays 在宿主顶层 Overlay 槽位渲染工作树设置页的删除确认对话框。
func (p *Plugin) BuildSettingsOverlays(_ locales.Messages) {
	c, r := ui.Current(), theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	danger := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })
	warn := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })

	ui.DynamicOn(func() string {
		_ = p.watchOverlay()
		if p.settings.deleteConfirm == nil {
			return ""
		}
		return p.settings.deleteConfirm.SessionID
	}, func(targetID string) {
		target := p.settings.deleteConfirm
		if targetID == "" || target == nil {
			return
		}
		item := *target
		curM := wtLocNow(c)
		closeDlg := func() { p.ResetSettingsOverlays() }

		overlay.ModalDialog(overlay.ModalDialogSpec{
			DialogKey: "wt-settings-del-dlg-" + item.SessionID,
			Label:     curM.WtSettingsDeleteConfirmTitle(),
			Width:     440,
			ReducedFn: p.wtReducedFn(r),
			OnClose:   closeDlg,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(12)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Icon(icons.TriangleAlert).Style(s.Width(16), s.Height(16), s.TextColor(danger), s.NoShrink(true))
						ui.Text(wtLocFn(c, locales.Messages.WtSettingsDeleteConfirmTitle)).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(ink))
					})
					ui.Text(func() string {
						return locales.In(c.Locale()).WtSettingsDeleteConfirmDetail(item.Record.Root, item.Record.Branch)
					}).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(inkMuted))
					isDirty := item.Probe.Dirty || item.Probe.Conflicted || len(item.Probe.Uncommitted) > 0
					if isDirty {
						cnt := len(item.Probe.Uncommitted)
						if cnt == 0 {
							cnt = len(item.Probe.ConflictFiles)
						}
						ui.Text(func() string {
							if strings.HasPrefix(strings.ToLower(locales.In(c.Locale()).CommonCancel()), "cancel") {
								return fmt.Sprintf("%d uncommitted changes or conflicts found; safe delete will refuse until committed or cleaned.", cnt)
							}
							return fmt.Sprintf("存在 %d 处未提交改动或冲突，安全删除会拒绝执行；请先提交或清理后再删。", cnt)
						}).Style(s.FontSize(12), s.TextColor(danger))
					}
					if !isDirty && item.Probe.UnmergedCount > 0 {
						ui.Text(func() string {
							if strings.HasPrefix(strings.ToLower(locales.In(c.Locale()).CommonCancel()), "cancel") {
								return fmt.Sprintf("Branch %s has %d unmerged commits; only the worktree directory will be removed and the branch will be kept.", item.Record.Branch, item.Probe.UnmergedCount)
							}
							return fmt.Sprintf("分支 %s 还有 %d 个未合并提交；本次仅移除工作树目录，分支将保留。", item.Record.Branch, item.Probe.UnmergedCount)
						}).Style(s.FontSize(12), s.TextColor(warn))
					}
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
						overlay.DialogActionButton("wt-del-cancel", curM.CommonCancel(), overlay.DialogToneSecondary, false, closeDlg)
						overlay.DialogActionButton("wt-del-ok", curM.CommonDelete(), overlay.DialogToneDanger, isDirty, func() {
							closeDlg()
							p.runDeleteManagedWorktree(item)
						})
					})
				})
			},
		})
	})
}
