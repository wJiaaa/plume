// settings_models_popovers.go 渲染模型设置页的两个锚点浮层菜单（顶栏导入导出/ChatGPT 菜单与单模型行更多菜单）。
package models

import (
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildSettingsModelsPopovers(p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels

	kit.PopoverHost(p, func() bool {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		return st.TransferMenuOpen
	}, kit.PopoverHostOptions{}, func() {
		closeTransfer := func() {
			st.TransferMenuOpen = false
			a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
		}
		kit.Popover(p, kit.PopoverSpec{
			Key:       "models-transfer-menu",
			Anchor:    st.TransferBtnH,
			Placement: kit.PopoverBottom,
			Align:     kit.PopoverAlignEnd,
			Width:     kit.PopoverWidthCompact,
			Role:      ui.RoleMenu,
			Label:     m.CommonMore(),
			OnClose:   closeTransfer,
			Body: func(_ ui.Element) {
				chatGPTTitle := m.ProviderChatGPTConnect()
				if len(a.ChatgptProviders) > 0 {
					chatGPTTitle = m.ProviderChatGPTSwitchAccount()
				}
				if st.ChatgptAuthorizing {
					chatGPTTitle = m.ProviderChatGPTConnecting()
				}
				kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
					Key:      "models-connect-chatgpt",
					Icon:     icons.Sparkles,
					Title:    chatGPTTitle,
					Disabled: setproviders.ChatGPTBusy(a.App),
					OnClick: func() {
						closeTransfer()
						setproviders.StartChatGPTOAuth(a.App, a.host.Providers)
					},
				})
				kit.PopoverMenuSeparator(p)
				kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
					Key:   "models-import",
					Icon:  icons.Download,
					Title: m.ProviderTransferImport(),
					OnClick: func() {
						closeTransfer()
						setproviders.OpenProviderImportPicker(a.App)
					},
				})
				kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
					Key:   "models-import-legacy",
					Icon:  icons.Folder,
					Title: m.ProviderLegacyImport(),
					OnClick: func() {
						closeTransfer()
						setproviders.OpenLegacyPlumeImportPreview(a.App)
					},
				})
				kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
					Key:      "models-export",
					Icon:     icons.ArrowUpRight,
					Title:    m.ProviderTransferExport(),
					Disabled: len(a.Providers) == 0,
					OnClick: func() {
						st.TransferMenuOpen = false
						st.ExportConfirm = true
						a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
					},
				})
			},
		})
	})

	kit.PopoverHostKeyed(p, func() string {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		if st.RowMenuModelID == "" || st.RowMenuProviderID == "" {
			return ""
		}
		return st.RowMenuProviderID + "/" + st.RowMenuModelID
	}, kit.PopoverHostOptions{}, func(string) {
		prov := setproviders.FindDisplayProvider(a.App, st.RowMenuProviderID)
		var mod *llm.ProviderModel
		if prov != nil {
			for i := range prov.Models {
				if prov.Models[i].ModelID == st.RowMenuModelID {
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
		activeModel, hasActive := a.ActiveModel()
		isImage := llm.IsImageModel(*mod)
		isDefault := (isImage && setproviders.EffectiveImageModelID(a.App, a.host.Providers) == fullID) || (!isImage && hasActive && activeModel.Id == fullID)
		isStarred := a.IsModelStarred(fullID)
		closeMenu := func() {
			st.RowMenuModelID = ""
			st.RowMenuProviderID = ""
			a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
		}

		kit.Popover(p, kit.PopoverSpec{
			Key:       "provider-model-row-menu",
			Anchor:    *st.RowMenuHandleFor(st.RowMenuProviderID, st.RowMenuModelID),
			Placement: kit.PopoverBottom,
			Align:     kit.PopoverAlignEnd,
			Width:     kit.PopoverWidthCompact,
			Role:      ui.RoleMenu,
			Label:     mod.ModelID,
			OnClose:   closeMenu,
			Body: func(_ ui.Element) {
				kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
					Key:      "pm-menu-default",
					Icon:     icons.Check,
					Title:    m.ProviderModelsMakeDefault(),
					Selected: isDefault,
					Disabled: isDefault || !prov.Enabled,
					OnClick: func() {
						closeMenu()
						if isImage {
							setproviders.SetImageModelID(a.App, fullID)
						} else {
							setproviders.SetDefaultModelID(a.App, a.host.Providers, fullID)
						}
					},
				})
				starLbl, starIc := m.ModelMenuFavoriteTooltip(), icons.Star
				if isStarred {
					starLbl, starIc = m.ModelMenuUnfavoriteTooltip(), icons.StarFilled
				}
				kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
					Key:              "pm-menu-star",
					Icon:             starIc,
					Title:            starLbl,
					Selected:         isStarred,
					AccentIconActive: isStarred,
					OnClick: func() {
						closeMenu()
						if a.host.ToggleModelStar != nil {
							a.host.ToggleModelStar(fullID)
						}
						a.Signals.Notify(kit.DomainSettings)
					},
				})
				kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
					Key:   "pm-menu-edit",
					Icon:  icons.Pencil,
					Title: m.ProviderModelsEdit(),
					OnClick: func() {
						st.RowMenuModelID = ""
						st.RowMenuProviderID = ""
						st.OpenModelModal(*prov, mod)
						a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
					},
				})
				kit.PopoverMenuSeparator(p)
				kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
					Key:    "pm-menu-del",
					Icon:   icons.Trash2,
					Title:  m.ProviderModelsDelete(),
					Danger: true,
					OnClick: func() {
						st.RowMenuModelID = ""
						st.RowMenuProviderID = ""
						st.DeleteModelsConf = &state.ModelDeleteConfirmState{ProviderID: prov.ID, ModelIDs: []string{mod.ModelID}}
						a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
					},
				})
			},
		})
	})
}
