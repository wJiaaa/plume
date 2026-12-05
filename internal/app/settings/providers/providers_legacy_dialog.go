// providers_legacy_dialog.go 实现旧版 Electron 数据目录（~/.plume）只读扫描预览、用户确认弹窗与重加密导入执行。
package providers

import (
	"plume/internal/app/state/kit"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/providers"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) resolvedLegacyHomeDir() string {
	if strings.TrimSpace(a.LegacyHomeDir) != "" {
		return a.LegacyHomeDir
	}
	return providers.DefaultLegacyHome()
}

// openLegacyPlumeImportPreview 先只读扫描旧版 ~/.plume 并弹出摘要确认框，再由用户决定是否覆盖并执行导入。
func (a *view) openLegacyPlumeImportPreview() {
	store := a.ensureProviderStore()
	if store == nil {
		return
	}
	legacyDir := a.resolvedLegacyHomeDir()
	update := a.RT.Dispatch
	go func() {
		scan, err := providers.ScanLegacyHome(legacyDir)
		update(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				return
			}
			if !scan.Exists || scan.ProviderCount == 0 {
				a.PushToast(ui.Toast{Title: locales.ProviderLegacyImportNone()})
				return
			}
			if a.Settings.SettingsOpen && a.Settings.SettingsSection == state.SecModels {
				a.Settings.SettingsModels.LegacyImportModal = &state.LegacyImportModalState{Scan: scan}
			}
		})
	}()
}

func (a *view) confirmLegacyPlumeImport() {
	d := a.Settings.SettingsModels.LegacyImportModal
	store := a.ensureProviderStore()
	if d == nil || d.Importing || store == nil {
		return
	}
	d.Importing = true
	d.ErrText = ""
	legacyDir := d.Scan.Dir
	opts := providers.LegacyImportOptions{OverwriteExisting: d.OverwriteExisting}
	update := a.RT.Dispatch
	go func() {
		res, err := providers.ImportLegacy(legacyDir, store, opts)
		update(func() {
			if cur := a.Settings.SettingsModels.LegacyImportModal; cur == d {
				cur.Importing = false
			}
			if err != nil {
				if cur := a.Settings.SettingsModels.LegacyImportModal; cur == d {
					cur.ErrText = err.Error()
				}
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				return
			}
			a.Settings.SettingsModels.LegacyImportModal = nil
			_ = a.loadProviders() // 刷新内存供应商与模型选择器
			if res.ImportedProviders == 0 && res.SkippedProviders > 0 {
				a.PushToast(ui.Toast{Title: locales.ProviderLegacyImportSkipped()})
				return
			}
			title := locales.ProviderLegacyImportDone(res.ImportedProviders, res.ReencryptedKeys)
			toastType := "success"
			if res.IgnoredPlainKeys > 0 {
				title += locales.ProviderLegacyImportPlainToast(res.IgnoredPlainKeys)
				toastType = "warning"
			}
			a.PushToast(ui.Toast{Title: title, Type: toastType})
			if len(res.Warnings) > 0 {
				a.PushToast(ui.Toast{Title: strings.Join(res.Warnings, "；"), Type: "warning"})
			}
		})
	}()
}

func (a *view) buildLegacyPlumeImportDialog(c *ui.Context, p theme.Palette, m locales.Messages) {
	d := a.Settings.SettingsModels.LegacyImportModal
	if d == nil {
		return
	}
	closeModal := func() {
		if !d.Importing {
			a.Settings.SettingsModels.LegacyImportModal = nil
		}
	}

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		DialogKey: "legacy-import-dialog",
		Label:     m.ProviderLegacyImportTitle(),
		Width:     480,
		EstHeight: 300,
		OnClose:   closeModal,
		Body: func() {
			ui.Column(c).FillWidth().Padding(theme.Space20).Gap(theme.Space16).Children(func() {
				ui.Text(c, m.ProviderLegacyImportTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				ui.Text(c, m.ProviderLegacyImportSummary(d.Scan.Dir, d.Scan.ProviderCount, d.Scan.EncryptedKeyCount)).
					FontSize(theme.FontControl).LineHeight(1.5).TextColor(p.InkMuted)
				if d.Scan.IgnoredPlainKeyCount > 0 {
					feedback.Banner(c, p, feedback.BannerSpec{
						Key:    "legacy-import-plain-warn",
						Tone:   feedback.BannerWarning,
						Icon:   icons.CircleAlert,
						Detail: m.ProviderLegacyImportPlainWarning(d.Scan.IgnoredPlainKeyCount),
					})
				}
				if d.ErrText != "" {
					feedback.Banner(c, p, feedback.BannerSpec{
						Key:    "legacy-import-err",
						Tone:   feedback.BannerDanger,
						Icon:   icons.CircleAlert,
						Detail: d.ErrText,
					})
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
					ui.Text(c, m.ProviderLegacyImportOverwrite()).FontSize(theme.FontControl).TextColor(p.Ink).Grow(1).MinWidth(0)
					kit.SettingsSwitch(c, "legacy-import-overwrite", m.ProviderLegacyImportOverwrite(), d.OverwriteExisting, a.ReduceMotion(c), p, func(on bool) {
						d.OverwriteExisting = on
					})
				})
				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Spacer(c)
					overlay.DialogActionButton(c, p, "legacy-import-cancel", m.CommonCancel(), overlay.DialogToneSecondary, d.Importing, closeModal)
					overlay.DialogActionButton(c, p, "legacy-import-confirm", m.ProviderLegacyImportAction(), overlay.DialogTonePrimary, d.Importing, a.confirmLegacyPlumeImport)
				})
			})
		},
	})
}
