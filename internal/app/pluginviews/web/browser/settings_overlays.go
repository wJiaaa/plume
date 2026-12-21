// settings_overlays.go 实现 V24 浏览器设置页的 Chrome 配置目录 MenuBase 下拉菜单
// 与二次确认模态弹窗（Chrome 登录态同步确认、清除内置浏览器站点数据确认，全响应式双语零重建）。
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

func (st *browserSettingsState) buildOverlays(r ui.Reader[theme.Palette]) {
	st.buildSyncConfirmDialog(r)
	st.buildClearConfirmDialog(r)
}

func (st *browserSettingsState) buildProfileSelect() {
	scopedPal, hasScoped := theme.Scoped()
	sel := form.Select(form.SelectSpec{
		Key:   "browser-set-chrome-profile-sel",
		Value: st.selectedProfileDisplayLabel,
		Width: 168,
		Open:  st.profileMenuOpenSig.Get,
	})
	m := sel.MenuBase(st.profileMenuOpenSig)
	// 因为 MenuBase 会将 RoleButton 改写为 RoleMenuButton，所以显式保持 RoleButton + HasPopup(PopupMenu) 以兼容既有无障碍契约。
	sel.Role(ui.RoleButton).HasPopup(ui.PopupMenu)

	type profileMenuKey struct {
		rev uint64
		loc string
	}
	renderPopup := func(panel ui.Element) {
		panel.Label(locales.BrowserSettingsChromeProfileTitle)
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key:    "browser-profile-popover",
			Anchor: sel,
			Align:  overlay.AlignEnd,
			Width:  210,
		}, func() {
			ui.DynamicOn(func() profileMenuKey {
				loc := ""
				if st.uiCtx != nil {
					loc = st.uiCtx.Locale()
				}
				return profileMenuKey{rev: st.revSig.Get(), loc: loc}
			}, func(pk profileMenuKey) {
				autoTitle := locales.In(pk.loc).BrowserSettingsChromeProfileAuto()
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
						Key:              "browser-prof-auto",
						Title:            autoTitle,
						Selected:         func() bool { return st.chromeProfileSig.Get() == "" },
						ReserveCheckSlot: true,
						OnClick:          func() { st.setChromeProfile("") },
					})
					for _, prof := range st.settings.ChromeProfiles {
						dir := prof.Dir
						name := strings.TrimSpace(prof.DisplayName)
						if name == "" {
							name = dir
						}
						subtitle := ""
						if name != dir {
							subtitle = dir
						}
						overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
							Key:              "browser-prof-" + dir,
							Title:            name,
							Subtitle:         subtitle,
							Selected:         func() bool { return st.chromeProfileSig.Get() == dir },
							ReserveCheckSlot: true,
							OnClick:          func() { st.setChromeProfile(dir) },
						})
					}
				})
			})
		})
	}
	m.Popup(func(panel ui.Element) {
		// 因为 MenuBase 弹层回调在独立 layer 根执行、脱离外层 theme.With 作用域，所以这里透传局部主题快照。
		if hasScoped {
			theme.With(scopedPal, func() { renderPopup(panel) })
			return
		}
		renderPopup(panel)
	}, overlay.MenuPopupPlacement(overlay.AlignEnd, false))
}

func (st *browserSettingsState) buildSyncConfirmDialog(r ui.Reader[theme.Palette]) {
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

func (st *browserSettingsState) buildClearConfirmDialog(r ui.Reader[theme.Palette]) {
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

// buildSettingsConfirmModal 与 overlay.ConfirmDialog 保持像素一致的排版与按钮布局，
// 但全部标题、说明与按钮文案均走响应式 func() string，确保打开弹窗期间切换语言零重建。
func buildSettingsConfirmModal(r ui.Reader[theme.Palette], spec settingsConfirmModalSpec) {
	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	mutedCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })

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
						s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.TextColor(inkCol),
					)
				})
				ui.Text(spec.detail).Style(
					s.FontSize(theme.FontControl), s.LineHeight(1.5), s.TextColor(mutedCol),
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
