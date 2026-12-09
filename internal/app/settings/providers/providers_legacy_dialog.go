// providers_legacy_dialog.go 实现旧版 Electron 数据目录（~/.plume）只读扫描预览、用户确认弹窗与重加密导入执行。
package providers

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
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
				a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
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
	a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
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
				a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
				return
			}
			a.Settings.SettingsModels.LegacyImportModal = nil
			_ = a.loadProviders() // 刷新内存供应商与模型选择器
			a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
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

func (a *view) buildLegacyPlumeImportDialog(m locales.Messages) {
	ui.DynamicOn(func() *state.LegacyImportModalState {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Settings.SettingsModels.LegacyImportModal
	}, func(d *state.LegacyImportModalState) {
		if d == nil {
			return
		}
		r := theme.Reader()
		ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
		inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
		closeModal := func() {
			if !d.Importing {
				a.Settings.SettingsModels.LegacyImportModal = nil
				a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			}
		}
		overwriteSig := ui.NewSignal(d.OverwriteExisting)
		reduced := a.ReduceMotion()

		overlay.ModalDialog(overlay.ModalDialogSpec{
			DialogKey:      "legacy-import-dialog",
			Label:          m.ProviderLegacyImportTitle(),
			Width:          480,
			EstHeight:      300,
			BlockCloseFunc: func() bool { return d.Importing },
			ReducedFn:      a.ReduceMotion,
			OnClose:        closeModal,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space16)).Children(func() {
					ui.Text(m.ProviderLegacyImportTitle()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(ink))
					ui.Text(m.ProviderLegacyImportSummary(d.Scan.Dir, d.Scan.ProviderCount, d.Scan.EncryptedKeyCount)).Style(
						s.FontSize(theme.FontControl), s.LineHeight(1.5), s.TextColor(inkMuted),
					)
					if d.Scan.IgnoredPlainKeyCount > 0 {
						feedback.Banner(feedback.BannerSpec{
							Key:    "legacy-import-plain-warn",
							Tone:   feedback.BannerWarning,
							Icon:   icons.CircleAlert,
							Detail: m.ProviderLegacyImportPlainWarning(d.Scan.IgnoredPlainKeyCount),
						})
					}
					ui.DynamicOn(func() string {
						_ = a.Signals.Watch(kit.DomainSettings)
						return d.ErrText
					}, func(errText string) {
						if errText == "" {
							return
						}
						feedback.Banner(feedback.BannerSpec{
							Key:    "legacy-import-err",
							Tone:   feedback.BannerDanger,
							Icon:   icons.CircleAlert,
							Detail: errText,
						})
					})
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
						ui.Text(m.ProviderLegacyImportOverwrite()).Style(s.FontSize(theme.FontControl), s.TextColor(ink), s.Grow(1), s.MinWidth(0))
						kit.SettingsSwitch("legacy-import-overwrite", m.ProviderLegacyImportOverwrite(), overwriteSig, reduced, func(on bool) {
							d.OverwriteExisting = on
						})
					})
					ui.DynamicOn(func() bool {
						_ = a.Signals.Watch(kit.DomainSettings)
						return d.Importing
					}, func(importing bool) {
						ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
							ui.Spacer()
							overlay.DialogActionButton("legacy-import-cancel", m.CommonCancel(), overlay.DialogToneSecondary, importing, closeModal)
							overlay.DialogActionButton("legacy-import-confirm", m.ProviderLegacyImportAction(), overlay.DialogTonePrimary, importing, a.confirmLegacyPlumeImport)
						})
					})
				})
			},
		})
	})
}
