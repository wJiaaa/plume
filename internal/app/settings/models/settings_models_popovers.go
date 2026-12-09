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
)

type transferMenuKey struct {
	open         bool
	hasChatGPT   bool
	authorizing  bool
	chatGPTBusy  bool
	hasProviders bool
}

type rowMenuKey struct {
	providerID string
	modelID    string
}

func (a *view) buildSettingsModelsPopovers(m locales.Messages) {
	st := &a.Settings.SettingsModels

	ui.DynamicOn(func() transferMenuKey {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSettings)
		if !st.TransferMenuOpen {
			return transferMenuKey{}
		}
		return transferMenuKey{
			open:         true,
			hasChatGPT:   len(a.ChatgptProviders) > 0,
			authorizing:  st.ChatgptAuthorizing,
			chatGPTBusy:  setproviders.ChatGPTBusy(a.App),
			hasProviders: len(a.Providers) > 0,
		}
	}, func(tk transferMenuKey) {
		if !tk.open {
			return
		}
		closeTransfer := func() {
			st.TransferMenuOpen = false
			a.Signals.Notify(kit.DomainOverlays)
		}
		kit.Popover(kit.PopoverSpec{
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
				if tk.hasChatGPT {
					chatGPTTitle = m.ProviderChatGPTSwitchAccount()
				}
				if tk.authorizing {
					chatGPTTitle = m.ProviderChatGPTConnecting()
				}
				kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
					Key:      "models-connect-chatgpt",
					Icon:     icons.Sparkles,
					Title:    chatGPTTitle,
					Disabled: tk.chatGPTBusy,
					OnClick: func() {
						closeTransfer()
						setproviders.StartChatGPTOAuth(a.App, a.host.Providers)
					},
				})
				kit.PopoverMenuSeparator()
				kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
					Key:   "models-import",
					Icon:  icons.Download,
					Title: m.ProviderTransferImport(),
					OnClick: func() {
						closeTransfer()
						setproviders.OpenProviderImportPicker(a.App)
					},
				})
				kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
					Key:   "models-import-legacy",
					Icon:  icons.Folder,
					Title: m.ProviderLegacyImport(),
					OnClick: func() {
						closeTransfer()
						setproviders.OpenLegacyPlumeImportPreview(a.App)
					},
				})
				kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
					Key:      "models-export",
					Icon:     icons.ArrowUpRight,
					Title:    m.ProviderTransferExport(),
					Disabled: !tk.hasProviders,
					OnClick: func() {
						st.TransferMenuOpen = false
						st.ExportConfirm = true
						a.Signals.Notify(kit.DomainOverlays)
					},
				})
			},
		})
	})

	ui.DynamicOn(func() rowMenuKey {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return rowMenuKey{providerID: st.RowMenuProviderID, modelID: st.RowMenuModelID}
	}, func(rk rowMenuKey) {
		if rk.modelID == "" || rk.providerID == "" {
			return
		}
		prov := setproviders.FindDisplayProvider(a.App, rk.providerID)
		var mod *llm.ProviderModel
		if prov != nil {
			for i := range prov.Models {
				if prov.Models[i].ModelID == rk.modelID {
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
			a.Signals.Notify(kit.DomainOverlays)
		}

		kit.Popover(kit.PopoverSpec{
			Key:       "provider-model-row-menu",
			Anchor:    *st.RowMenuHandleFor(rk.providerID, rk.modelID),
			Placement: kit.PopoverBottom,
			Align:     kit.PopoverAlignEnd,
			Width:     kit.PopoverWidthCompact,
			Role:      ui.RoleMenu,
			Label:     mod.ModelID,
			OnClose:   closeMenu,
			Body: func(_ ui.Element) {
				kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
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
				kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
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
				kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
					Key:   "pm-menu-edit",
					Icon:  icons.Pencil,
					Title: m.ProviderModelsEdit(),
					OnClick: func() {
						st.RowMenuModelID = ""
						st.RowMenuProviderID = ""
						st.OpenModelModal(*prov, mod)
						a.Signals.Notify(kit.DomainOverlays)
					},
				})
				kit.PopoverMenuSeparator()
				kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
					Key:    "pm-menu-del",
					Icon:   icons.Trash2,
					Title:  m.ProviderModelsDelete(),
					Danger: true,
					OnClick: func() {
						st.RowMenuModelID = ""
						st.RowMenuProviderID = ""
						st.DeleteModelsConf = &state.ModelDeleteConfirmState{ProviderID: prov.ID, ModelIDs: []string{mod.ModelID}}
						a.Signals.Notify(kit.DomainOverlays)
					},
				})
			},
		})
	})
}
