// overlays.go 实现浏览器原生设置页的 Chrome 配置目录 MenuBase 下拉菜单、自定义搜索引擎增改弹窗
// 与 Chrome 同步/清理站点数据二次确认弹窗（全响应式双语零重建）。
package browser

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (st *settingsViewState) buildOverlays(r ui.Reader[theme.Palette]) {
	st.buildEngineEditorDialog()
	st.buildSyncConfirmDialog(r)
	st.buildClearConfirmDialog(r)
}

func (st *settingsViewState) buildProfileSelect() {
	sel := form.Select(form.SelectSpec{
		Key:   "browser-set-chrome-profile-sel",
		Value: st.selectedProfileDisplayLabel,
		Width: 168,
		Open:  st.profileMenuOpenSig.Get,
	})
	m := sel.MenuBase(st.profileMenuOpenSig)
	// 因为 MenuBase 会将 RoleButton 改写为 RoleMenuButton，所以显式保持 RoleButton + HasPopup(PopupMenu)。
	sel.Role(ui.RoleButton).HasPopup(ui.PopupMenu)

	renderPopup := func(panel ui.Element) {
		panel.Label(locales.BrowserSettingsChromeProfileTitle)
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key:    "browser-profile-popover",
			Anchor: sel,
			Align:  overlay.AlignEnd,
			Width:  210,
		}, func() {
			ui.DynamicOn(st.revSig.Get, func(uint64) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
						Key:              "browser-prof-auto",
						Title:            locales.BrowserSettingsChromeProfileAuto,
						Selected:         func() bool { return st.chromeProfileSig.Get() == "" },
						ReserveCheckSlot: true,
						OnClick:          func() { st.setChromeProfile("") },
					})
					for _, prof := range st.snap.ChromeProfiles {
						dir := prof.Dir
						name := firstNonEmpty(prof.DisplayName, dir)
						subtitle := ""
						if name != dir {
							subtitle = dir
						}
						overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
							Key:              "browser-prof-" + dir,
							Title:            func() string { return name },
							Subtitle:         func() string { return subtitle },
							Selected:         func() bool { return st.chromeProfileSig.Get() == dir },
							ReserveCheckSlot: true,
							OnClick:          func() { st.setChromeProfile(dir) },
						})
					}
				})
			})
		})
	}
	m.Popup(renderPopup, overlay.MenuPopupPlacement(overlay.AlignEnd, false))
}

func (st *settingsViewState) buildEngineEditorDialog() {
	ui.Show(st.engineModalOpenSig.Get, func() {
		titleFn := locales.BrowserSettingsEngineAdd
		if strings.TrimSpace(st.editingEngineID) != "" {
			titleFn = locales.BrowserSettingsEngineEdit
		}
		overlay.ModalDialog(overlay.ModalDialogSpec{
			BackdropKey: "browser-eng-editor-backdrop",
			DialogKey:   "browser-eng-editor-dialog",
			Label:       titleFn,
			Width:       400,
			OnClose:     st.closeEngineModal,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
					ui.Text(titleFn).Style(
						s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold),
						s.TextColor(s.Palette.Text),
					)
					ui.Column().Key("browser-set-eng-name-field").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
						ui.Text(locales.BrowserStartEngineNameLabel).Style(
							s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
						)
						_, _ = form.TextField(form.TextFieldSpec{
							BoxKey:      "browser-set-eng-name-box",
							InputKey:    "browser-set-eng-name-in",
							Value:       st.engNameSig,
							Label:       locales.BrowserStartEngineNameLabel,
							Placeholder: locales.BrowserStartEngineNamePlaceholder,
							AutoFocus:   true,
						})
					})
					ui.Column().Key("browser-set-eng-url-field").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
						ui.Text(locales.BrowserStartEngineURLTitle).Style(
							s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
						)
						_, _ = form.TextField(form.TextFieldSpec{
							BoxKey:      "browser-set-eng-url-box",
							InputKey:    "browser-set-eng-url-in",
							Value:       st.engTemplateSig,
							Label:       locales.BrowserStartEngineURLTitle,
							Placeholder: locales.BrowserStartEngineURLPlaceholder,
							OnTextKey: func(k ui.TextKey) bool {
								if k.Mods == 0 && k.Key == ui.KeyEnter {
									st.submitEngineModal()
									return true
								}
								return false
							},
						})
						ui.Show(func() bool { return st.engErrSig.Get() != "" }, func() {
							ui.Text(st.engErrSig.Get).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger))
						}, func() {
							ui.Text(locales.BrowserStartEngineURLHint).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted))
						})
					})
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space8)).Children(func() {
						action.Button(action.ButtonSpec{
							Key:     "browser-set-eng-cancel",
							Label:   locales.CommonCancel,
							Tone:    action.ToneSecondary,
							Size:    action.SizeSM,
							OnClick: st.closeEngineModal,
						})
						action.Button(action.ButtonSpec{
							Key:     "browser-set-eng-save",
							Label:   locales.CommonSave,
							Tone:    action.TonePrimary,
							Size:    action.SizeSM,
							OnClick: st.submitEngineModal,
						})
					})
				})
			},
		})
	})
}

func (st *settingsViewState) buildSyncConfirmDialog(r ui.Reader[theme.Palette]) {
	ui.Show(st.syncConfirmOpenSig.Get, func() {
		buildSettingsConfirmModal(r, settingsConfirmModalSpec{
			backdropKey:  "browser-sync-backdrop",
			dialogKey:    "browser-sync-dialog",
			icon:         icons.ShieldAlert,
			iconColor:    theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning }),
			title:        locales.BrowserSettingsChromeSyncTitle,
			detail:       locales.BrowserSettingsChromeConfirm,
			cancelKey:    "browser-sync-cancel",
			cancelLabel:  locales.CommonCancel,
			confirmKey:   "browser-sync-ok",
			confirmLabel: locales.BrowserSettingsChromeAllow,
			confirmTone:  overlay.DialogTonePrimary,
			onCancel:     func() { st.setSyncConfirmOpen(false) },
			onConfirm:    st.confirmEnableChromeSync,
		})
	})
}

func (st *settingsViewState) buildClearConfirmDialog(r ui.Reader[theme.Palette]) {
	ui.Show(st.clearConfirmOpenSig.Get, func() {
		buildSettingsConfirmModal(r, settingsConfirmModalSpec{
			backdropKey:  "browser-clear-backdrop",
			dialogKey:    "browser-clear-dialog",
			icon:         icons.Trash2,
			iconColor:    theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger }),
			title:        locales.BrowserSettingsClearDataConfirmTitle,
			detail:       locales.BrowserSettingsClearDataConfirmBody,
			cancelKey:    "browser-clear-cancel",
			cancelLabel:  locales.CommonCancel,
			confirmKey:   "browser-clear-ok",
			confirmLabel: locales.BrowserSettingsClearDataConfirmOk,
			confirmTone:  overlay.DialogToneDanger,
			onCancel:     func() { st.setClearConfirmOpen(false) },
			onConfirm:    st.confirmClearSiteData,
		})
	})
}

type settingsConfirmModalSpec struct {
	backdropKey  string
	dialogKey    string
	icon         *ui.SVG
	iconColor    func() s.Color
	title        func() string
	detail       func() string
	cancelKey    string
	cancelLabel  func() string
	confirmKey   string
	confirmLabel func() string
	confirmTone  overlay.DialogActionTone
	onCancel     func()
	onConfirm    func()
}

func buildSettingsConfirmModal(r ui.Reader[theme.Palette], spec settingsConfirmModalSpec) {
	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: spec.backdropKey,
		DialogKey:   spec.dialogKey,
		Label:       spec.title,
		OnClose:     spec.onCancel,
		Body: func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(theme.Space20, theme.Space20, 0, theme.Space20),
				s.Gap(theme.Space12),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
					ui.Icon(spec.icon).Style(
						s.Width(18), s.Height(18), s.TextColor(spec.iconColor), s.NoShrink(true),
					)
					ui.Text(spec.title).Style(
						s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
					)
				})
				ui.Text(spec.detail).Style(
					s.FontSize(theme.FontControl), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted),
				)
			})
			ui.Row().Style(
				s.Width(s.Fill), s.Wrap(true), s.Justify(s.End),
				s.Padding(theme.Space20), s.Gap(theme.Space8), s.Align(s.Center),
			).Children(func() {
				action.Button(action.ButtonSpec{
					Key:     spec.cancelKey,
					Label:   spec.cancelLabel,
					Tone:    action.ToneSecondary,
					Size:    action.SizeXL,
					OnClick: spec.onCancel,
				})
				overlay.DialogActionButton(
					spec.confirmKey,
					spec.confirmLabel,
					spec.confirmTone,
					false,
					spec.onConfirm,
				)
			})
		},
	})
}
