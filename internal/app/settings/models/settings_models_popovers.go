// settings_models_popovers.go 渲染模型设置页的两个锚点浮层菜单（顶栏导入导出菜单与单模型行更多菜单）。
package models

import (
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
)

func (a *view) buildSettingsModelsPopovers() {
	st := a.modelsState()

	overlay.PopoverHost(st.WatchTransferMenuOpen, func() {
		closeTransfer := func() {
			st.SetTransferMenuOpen(false)
		}
		overlay.Popover(overlay.PopoverSpec{
			Key:       "models-transfer-menu",
			Anchor:    st.TransferBtnH,
			Placement: overlay.PlacementBottom,
			Align:     overlay.AlignEnd,
			Width:     overlay.PopoverWidthCompact,
			Role:      ui.RoleMenu,
			Label:     locales.CommonMore,
			OnClose:   closeTransfer,
			Body: func(_ ui.Element) {
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:   "models-import",
					Icon:  icons.Download,
					Title: locales.ProviderTransferImport,
					OnClick: func() {
						closeTransfer()
						setproviders.OpenProviderImportPicker(a.app, a.providersHost())
					},
				})
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:      "models-export",
					Icon:     icons.ArrowUpRight,
					Title:    locales.ProviderTransferExport,
					Disabled: len(a.app.Providers) == 0,
					OnClick: func() {
						st.SetTransferMenuOpen(false)
						st.SetExportConfirm(true)
					},
				})
			},
		})
	})

	overlay.PopoverHostKeyed(st.WatchRowMenuKey, func(string) {
		providerID := st.RowMenuProviderID
		modelID := st.RowMenuModelID
		prov := setproviders.FindDisplayProvider(a.app, providerID)
		var mod *llm.ProviderModel
		if prov != nil {
			for i := range prov.Models {
				if prov.Models[i].ModelID == modelID {
					cand := prov.Models[i]
					mod = &cand
					break
				}
			}
		}
		if prov == nil || mod == nil {
			return
		}
		fullID := prov.ID + "/" + mod.ModelID
		isImage := llm.IsImageModel(*mod)
		closeMenu := func() {
			st.SetRowMenu("", "")
		}

		overlay.Popover(overlay.PopoverSpec{
			Key:       "provider-model-row-menu",
			Anchor:    *st.RowMenuHandleFor(providerID, modelID),
			Placement: overlay.PlacementBottom,
			Align:     overlay.AlignEnd,
			Width:     overlay.PopoverWidthCompact,
			Role:      ui.RoleMenu,
			Label:     func() string { return mod.ModelID },
			OnClose:   closeMenu,
			Body: func(_ ui.Element) {
				type rowMenuPrefKey struct {
					isDefault bool
					isStarred bool
				}
				ui.DynamicOn(func() rowMenuPrefKey {
					activeModel, hasActive := a.app.ActiveModel()
					isDefault := (isImage && setproviders.EffectiveImageModelID(a.app, a.providersHost()) == fullID) || (!isImage && hasActive && activeModel.Id == fullID)
					return rowMenuPrefKey{
						isDefault: isDefault,
						isStarred: a.app.IsModelStarred(fullID),
					}
				}, func(k rowMenuPrefKey) {
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:      "pm-menu-default",
						Icon:     icons.Check,
						Title:    locales.ProviderModelsMakeDefault,
						Selected: func() bool { return k.isDefault },
						Disabled: k.isDefault || !prov.Enabled,
						OnClick: func() {
							closeMenu()
							if isImage {
								setproviders.SetImageModelID(a.app, a.providersHost(), fullID)
							} else {
								setproviders.SetDefaultModelID(a.app, a.providersHost(), fullID)
							}
						},
					})
					starLbl, starIc := locales.ModelMenuFavoriteTooltip, icons.Star
					if k.isStarred {
						starLbl, starIc = locales.ModelMenuUnfavoriteTooltip, icons.StarFilled
					}
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:              "pm-menu-star",
						Icon:             starIc,
						Title:            starLbl,
						Selected:         func() bool { return k.isStarred },
						AccentIconActive: k.isStarred,
						OnClick: func() {
							closeMenu()
							if a.host.ToggleModelStar != nil {
								a.host.ToggleModelStar(fullID)
							}
							st.BumpPageRev()
						},
					})
				})
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:   "pm-menu-edit",
					Icon:  icons.Pencil,
					Title: locales.ProviderModelsEdit,
					OnClick: func() {
						st.SetRowMenu("", "")
						st.OpenModelModal(*prov, mod)
					},
				})
				overlay.MenuSeparator()
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:    "pm-menu-del",
					Icon:   icons.Trash2,
					Title:  locales.ProviderModelsDelete,
					Danger: true,
					OnClick: func() {
						st.SetRowMenu("", "")
						st.SetDeleteModelsConf(&setproviders.ModelDeleteConfirmState{ProviderID: prov.ID, ModelIDs: []string{mod.ModelID}})
					},
				})
			},
		})
	})
}
