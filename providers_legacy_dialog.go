// providers_legacy_dialog.go 实现旧版 Electron 数据目录（~/.plume）只读扫描预览、用户确认弹窗与重加密导入执行。
package main

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/providers"
	"plume/internal/ui/feedback"
	"plume/internal/ui/overlay"
	"plume/internal/ui/theme"
)

func (a *app) resolvedLegacyHomeDir() string {
	if strings.TrimSpace(a.legacyHomeDir) != "" {
		return a.legacyHomeDir
	}
	return providers.DefaultLegacyHome()
}

// openLegacyPlumeImportPreview 先只读扫描旧版 ~/.plume 并弹出摘要确认框，再由用户决定是否覆盖并执行导入。
func (a *app) openLegacyPlumeImportPreview() {
	store := a.ensureProviderStore()
	if store == nil {
		return
	}
	legacyDir := a.resolvedLegacyHomeDir()
	update := a.update
	go func() {
		scan, err := providers.ScanLegacyHome(legacyDir)
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
				return
			}
			if !scan.Exists || scan.ProviderCount == 0 {
				a.pushToast(ui.Toast{Title: locales.ProviderLegacyImportNone()})
				return
			}
			if a.settingsOpen && a.settingsSection == secModels {
				a.settingsModels.legacyImportModal = &legacyImportModalState{scan: scan}
			}
		})
	}()
}

func (a *app) confirmLegacyPlumeImport() {
	d := a.settingsModels.legacyImportModal
	store := a.ensureProviderStore()
	if d == nil || d.importing || store == nil {
		return
	}
	d.importing = true
	d.errText = ""
	legacyDir := d.scan.Dir
	opts := providers.LegacyImportOptions{OverwriteExisting: d.overwriteExisting}
	update := a.update
	go func() {
		res, err := providers.ImportLegacy(legacyDir, store, opts)
		update(func() {
			if cur := a.settingsModels.legacyImportModal; cur == d {
				cur.importing = false
			}
			if err != nil {
				if cur := a.settingsModels.legacyImportModal; cur == d {
					cur.errText = err.Error()
				}
				a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
				return
			}
			a.settingsModels.legacyImportModal = nil
			_ = a.loadProviders() // 刷新内存供应商与模型选择器
			if res.ImportedProviders == 0 && res.SkippedProviders > 0 {
				a.pushToast(ui.Toast{Title: locales.ProviderLegacyImportSkipped()})
				return
			}
			title := locales.ProviderLegacyImportDone(res.ImportedProviders, res.ReencryptedKeys)
			toastType := "success"
			if res.IgnoredPlainKeys > 0 {
				title += locales.ProviderLegacyImportPlainToast(res.IgnoredPlainKeys)
				toastType = "warning"
			}
			a.pushToast(ui.Toast{Title: title, Type: toastType})
			if len(res.Warnings) > 0 {
				a.pushToast(ui.Toast{Title: strings.Join(res.Warnings, "；"), Type: "warning"})
			}
		})
	}()
}

func (a *app) buildLegacyPlumeImportDialog(c *ui.Context, p palette, m locales.Messages) {
	d := a.settingsModels.legacyImportModal
	if d == nil {
		return
	}
	closeModal := func() {
		if !d.importing {
			a.settingsModels.legacyImportModal = nil
		}
	}

	overlay.ModalDialog(c, p.core, overlay.ModalDialogSpec{
		DialogKey: "legacy-import-dialog",
		Label:     m.ProviderLegacyImportTitle(),
		Width:     480,
		EstHeight: 300,
		OnClose:   closeModal,
		Body: func() {
			ui.Column(c).FillWidth().Padding(theme.Space20).Gap(theme.Space16).Children(func() {
				ui.Text(c, m.ProviderLegacyImportTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.ink)
				ui.Text(c, m.ProviderLegacyImportSummary(d.scan.Dir, d.scan.ProviderCount, d.scan.EncryptedKeyCount)).
					FontSize(theme.FontControl).LineHeight(1.5).TextColor(p.inkMuted)
				if d.scan.IgnoredPlainKeyCount > 0 {
					feedback.Banner(c, p.core, feedback.BannerSpec{
						Key:    "legacy-import-plain-warn",
						Tone:   feedback.BannerWarning,
						Icon:   iconCircleAlert,
						Detail: m.ProviderLegacyImportPlainWarning(d.scan.IgnoredPlainKeyCount),
					})
				}
				if d.errText != "" {
					feedback.Banner(c, p.core, feedback.BannerSpec{
						Key:    "legacy-import-err",
						Tone:   feedback.BannerDanger,
						Icon:   iconCircleAlert,
						Detail: d.errText,
					})
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
					ui.Text(c, m.ProviderLegacyImportOverwrite()).FontSize(theme.FontControl).TextColor(p.ink).Grow(1).MinWidth(0)
					a.settingsSwitch(c, "legacy-import-overwrite", m.ProviderLegacyImportOverwrite(), d.overwriteExisting, p, func(on bool) {
						d.overwriteExisting = on
					})
				})
				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Spacer(c)
					overlay.DialogActionButton(c, p.core, "legacy-import-cancel", m.CommonCancel(), overlay.DialogToneSecondary, d.importing, closeModal)
					overlay.DialogActionButton(c, p.core, "legacy-import-confirm", m.ProviderLegacyImportAction(), overlay.DialogTonePrimary, d.importing, a.confirmLegacyPlumeImport)
				})
			})
		},
	})
}
