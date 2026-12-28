// overlays.go 实现工作树设置页的移除单个受管工作树与清理闲置工作树两个阻塞二次确认弹窗。
package worktree

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
)

func (st *settingsViewState) buildSettingsConfirmDialogs() {
	// 1. 移除单个受管工作树二次确认弹窗（严格锁定打开确认框时的目标记录与脏树保护）。
	ui.DynamicOn(func() string {
		_ = st.overlayRev.Get()
		if st.deleteConfirm == nil {
			return ""
		}
		return st.deleteConfirm.SessionID
	}, func(targetID string) {
		target := st.deleteConfirm
		if targetID == "" || target == nil {
			return
		}
		item := *target
		closeDlg := func() {
			st.deleteConfirm = nil
			st.bumpOverlay()
		}
		isDirty := isManagedItemDirty(item)

		overlay.ModalDialog(overlay.ModalDialogSpec{
			DialogKey: "wt-settings-del-dlg-" + item.SessionID,
			Label:     locales.WtSettingsDeleteConfirmTitle,
			Width:     440,
			OnClose:   closeDlg,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(12)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Icon(icons.TriangleAlert).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Danger), s.NoShrink(true))
						ui.Text(locales.WtSettingsDeleteConfirmTitle).Style(
							s.FontSize(15), s.FontWeight(600), s.TextColor(s.Palette.Text),
						)
					})
					ui.Text(func() string {
						return locales.WtSettingsDeleteConfirmDetail(
							firstNonEmpty(item.Record.Root, item.Record.CWD),
							firstNonEmpty(item.Record.Branch, item.SessionID),
						)
					}).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted))

					if isDirty {
						cnt := max(len(item.Probe.Uncommitted), len(item.Probe.ConflictFiles))
						if cnt == 0 {
							cnt = 1
						}
						ui.Text(func() string {
							if item.Probe.Conflicted {
								return locales.WtWhyConflicts()
							}
							return locales.WtWhyUncommitted(cnt)
						}).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
					} else if item.Probe.UnmergedCount > 0 {
						ui.Text(func() string {
							return locales.WtSettingsStatusUnmerged(item.Probe.UnmergedCount)
						}).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
					}

					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
						overlay.DialogActionButton(
							"wt-del-cancel",
							locales.CommonCancel,
							overlay.DialogToneSecondary,
							false,
							closeDlg,
						)
						overlay.DialogActionButton(
							"wt-del-ok",
							locales.CommonDelete,
							overlay.DialogToneDanger,
							isDirty,
							func() {
								if isDirty {
									return
								}
								closeDlg()
								st.runRemoveManaged(item)
							},
						)
					})
				})
			},
		})
	})

	// 2. 立即清理闲置工作树二次确认弹窗。
	ui.DynamicOn(func() bool {
		_ = st.overlayRev.Get()
		return st.cleanConfirm != nil
	}, func(open bool) {
		if !open || st.cleanConfirm == nil {
			return
		}
		snap := *st.cleanConfirm
		closeDlg := func() {
			st.cleanConfirm = nil
			st.bumpOverlay()
		}

		overlay.ModalDialog(overlay.ModalDialogSpec{
			DialogKey: "wt-settings-clean-dlg",
			Label:     locales.WtSettingsCleanNow,
			Width:     420,
			OnClose:   closeDlg,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(12)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Icon(icons.Trash2).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Warning), s.NoShrink(true))
						ui.Text(locales.WtSettingsCleanNow).Style(
							s.FontSize(15), s.FontWeight(600), s.TextColor(s.Palette.Text),
						)
					})
					ui.Text(locales.WtSettingsAutoCleanDesc).Style(
						s.FontSize(13), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted),
					)
					if snap.dirty > 0 {
						ui.Text(func() string {
							return locales.WtSettingsStatusDirty(snap.dirty)
						}).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
					}
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
						overlay.DialogActionButton(
							"wt-clean-cancel",
							locales.CommonCancel,
							overlay.DialogToneSecondary,
							false,
							closeDlg,
						)
						overlay.DialogActionButton(
							"wt-clean-ok",
							locales.WtSettingsCleanNow,
							overlay.DialogTonePrimary,
							false,
							func() {
								closeDlg()
								st.runManualClean()
							},
						)
					})
				})
			},
		})
	})
}
