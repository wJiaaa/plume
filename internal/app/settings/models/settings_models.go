// settings_models.go 渲染模型设置页主布局（对齐 Electron ModelSettings.tsx）：顶栏动作区、左供应商列表、右编辑器分栏卡及浮层菜单。
package models

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildModelsPage(c *ui.Context, p theme.Palette, m locales.Messages) {
	providers := setproviders.AllDisplayProviders(a.App)
	st := &a.Settings.SettingsModels

	var selected *llm.ProviderConfig
	for i := range providers {
		if providers[i].ID == st.SelectedID {
			cand := providers[i]
			selected = &cand
			break
		}
	}
	if selected == nil && len(providers) > 0 {
		cand := providers[0]
		selected = &cand
		setproviders.SelectSettingsProvider(a.App, cand.ID)
	}
	if selected != nil && st.DraftForID != selected.ID {
		st.SyncEditorDraft(selected)
	}

	ui.Row(c.Key("models-page-header")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
		a.buildModelCatalogStatus(c, p, m)
		action.IconButton(c, p, action.IconSpec{
			Key:         "models-transfer-more",
			Icon:        icons.MoreHorizontal,
			Label:       m.CommonMore(),
			Size:        theme.HeightForm,
			IconSize:    16,
			Radius:      p.RBtn,
			Tone:        action.IconToneMuted,
			Active:      st.TransferMenuOpen,
			HasExpanded: true,
			Expanded:    st.TransferMenuOpen,
			Handle:      &st.TransferBtnH,
			OnClick:     func() { st.TransferMenuOpen = !st.TransferMenuOpen },
		})
		action.Button(c, p, action.ButtonSpec{
			Key:     "models-add-provider",
			Label:   m.ModelSettingsAddProvider(),
			Icon:    icons.Plus,
			Tone:    action.TonePrimary,
			Size:    action.SizeLG,
			OnClick: func() { st.OpenAddModal() },
		})
	})

	if store := setproviders.EnsureProviderStore(a.App); store != nil {
		if uerr := store.UnreadableError(); uerr != nil {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "models-vault-unreadable",
				Tone:   feedback.BannerWarning,
				Icon:   icons.CircleAlert,
				Detail: m.ProviderVaultUnreadableBanner(uerr.Error()),
			})
		}
	}

	// 主从分栏设置卡片（按扣除弹窗外边距、导航栏与页内边距后的实际净宽判定，避免 760–1040px 下编辑器被压窄）。
	winW, _ := c.Size()
	_, _, narrow := kit.SettingsModelsLayoutWidths(winW)

	var shell ui.Element
	if narrow {
		shell = ui.Column(c.Key("models-master-detail-col"))
	} else {
		shell = ui.Row(c.Key("models-master-detail"))
	}
	shell.Grow(1).MinHeight(0).FillWidth().
		Radius(p.RCard).Background(p.Shell).Border(1, p.LineSoft).Clip()

	shell.Children(func() {
		if len(providers) > 0 {
			a.buildProviderListPane(c, providers, selected, narrow, p, m)
		}
		a.buildProviderDetailPane(c, selected, p, m)
	})
}

func (a *view) buildProviderListPane(
	c *ui.Context,
	providers []llm.ProviderConfig,
	selected *llm.ProviderConfig,
	narrow bool,
	p theme.Palette,
	m locales.Messages,
) {
	pane := ui.Column(c.Key("models-provider-pane")).Shrink(0).Background(p.Sidebar)
	if narrow {
		pane.FillWidth().MaxHeight(152).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft)
	} else {
		pane.Width(220).FillHeight().BorderWidth(0, 1, 0, 0).BorderColor(p.LineSoft)
	}
	pane.Children(func() {
		anim.NativeScroll(c, p, "models-provider-scroll", &a.Settings.SettingsModels.ProviderListScroll, anim.NativeScrollOptions{Reduced: a.ReduceMotion(c), TopInset: 4, BottomInset: 4}, func() {
			ui.Column(c).FillWidth().Padding(theme.Space10).Gap(theme.Space2).Children(func() {
				for _, prov := range providers {
					item := prov
					isSelected := selected != nil && selected.ID == item.ID
					btn := ui.ButtonBase(c.Key("provider-item-"+item.ID)).FillWidth().Height(36).
						Padding(0, theme.Space8).Radius(p.RBtn).Gap(theme.Space8).
						AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(item.Name)
					bg := ui.Transparent
					switch {
					case btn.Pressed():
						bg = p.Elevated
					case isSelected:
						bg = p.CardHover
					case btn.Hovered():
						bg = p.CardHover.Alpha(0.6)
					}
					p.Hover(btn.Background(bg)).Children(func() {
						buildProviderAvatar(c, item.Name, 22, !item.Enabled, p)
						nameFg := p.Ink
						if !item.Enabled {
							nameFg = p.InkMuted
						}
						ui.Text(c, item.Name).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
							TextColor(nameFg).SingleLine().Grow(1).MinWidth(0)
						if item.ManagedBy != "" {
							if !item.Enabled {
								ui.Text(c, m.ModelSettingsDisabled()).FontSize(theme.FontMicro).TextColor(p.InkFaint).Shrink(0)
							}
							display.Badge(c, p, display.BadgeSpec{
								Text:     m.ModelSettingsPluginTag(),
								Tone:     display.BadgeNeutral,
								Outlined: true,
								FontSize: theme.FontMicro,
							})
						} else if item.Enabled {
							feedback.StatusDot(c, 6, p.Ok, false)
						} else {
							ui.Text(c, m.ModelSettingsDisabled()).FontSize(theme.FontMicro).TextColor(p.InkFaint).Shrink(0)
						}
					})
					id := item.ID
					btn.OnClick(func() { setproviders.SelectSettingsProvider(a.App, id) })
				}
			})
		})
	})
}

func (a *view) buildProviderDetailPane(c *ui.Context, selected *llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	ui.Column(c.Key("models-detail-pane")).Grow(1).MinWidth(0).FillHeight().Children(func() {
		if selected == nil {
			feedback.EmptyState(c, p, feedback.EmptySpec{
				Key:      "models-no-providers",
				Icon:     icons.Layers,
				IconSize: 28,
				Title:    m.ModelSettingsNoProviders(),
				Subtitle: m.ModelSettingsNoProvidersHint(),
				Actions: func() {
					ui.Row(c).Wrap().Justify(ui.Center).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
						action.Button(c, p, action.ButtonSpec{
							Key:     "models-add-first",
							Label:   m.ModelSettingsAddFirst(),
							Icon:    icons.Plus,
							Tone:    action.TonePrimary,
							Size:    action.SizeLG,
							OnClick: func() { a.Settings.SettingsModels.OpenAddModal() },
						})
						connectLabel := m.ProviderChatGPTConnect()
						if a.Settings.SettingsModels.ChatgptAuthorizing {
							connectLabel = m.ProviderChatGPTConnecting()
						}
						action.Button(c, p, action.ButtonSpec{
							Key:      "models-connect-chatgpt-empty",
							Label:    connectLabel,
							Icon:     icons.Sparkles,
							Tone:     action.ToneOutline,
							Size:     action.SizeLG,
							Disabled: setproviders.ChatGPTBusy(a.App),
							OnClick:  func() { setproviders.StartChatGPTOAuth(a.App, a.host.Providers) },
						})
					})
				},
			})
			return
		}
		if selected.ID == setproviders.MagpieVirtualProviderID {
			a.buildMagpieManagedEditor(c, *selected, p, m)
			return
		}
		a.buildProviderEditor(c, *selected, p, m)
	})
}

func (a *view) buildSettingsModelsPopovers(c *ui.Context, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	if st.TransferMenuOpen {
		kit.Popover(c, p, kit.PopoverSpec{
			Key:          "models-transfer-menu",
			AnchorHandle: st.TransferBtnH,
			Placement:    kit.PopoverBottom,
			Align:        kit.PopoverAlignEnd,
			Width:        kit.PopoverWidthCompact,
			Role:         ui.RoleMenu,
			Label:        m.CommonMore(),
			OnClose:      func() { st.TransferMenuOpen = false },
			Body: func(_ ui.Element) {
				chatGPTTitle := m.ProviderChatGPTConnect()
				if len(a.ChatgptProviders) > 0 {
					chatGPTTitle = m.ProviderChatGPTSwitchAccount()
				}
				if st.ChatgptAuthorizing {
					chatGPTTitle = m.ProviderChatGPTConnecting()
				}
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:      "models-connect-chatgpt",
					Icon:     icons.Sparkles,
					Title:    chatGPTTitle,
					Disabled: setproviders.ChatGPTBusy(a.App),
					OnClick: func() {
						st.TransferMenuOpen = false
						setproviders.StartChatGPTOAuth(a.App, a.host.Providers)
					},
				})
				kit.PopoverMenuSeparator(c, p)
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:   "models-import",
					Icon:  icons.Download,
					Title: m.ProviderTransferImport(),
					OnClick: func() {
						st.TransferMenuOpen = false
						setproviders.OpenProviderImportPicker(a.App)
					},
				})
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:   "models-import-legacy",
					Icon:  icons.Folder,
					Title: m.ProviderLegacyImport(),
					OnClick: func() {
						st.TransferMenuOpen = false
						setproviders.OpenLegacyPlumeImportPreview(a.App)
					},
				})
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:      "models-export",
					Icon:     icons.ArrowUpRight,
					Title:    m.ProviderTransferExport(),
					Disabled: len(a.Providers) == 0,
					OnClick: func() {
						st.TransferMenuOpen = false
						st.ExportConfirm = true
					},
				})
			},
		})
	}

	if st.RowMenuModelID != "" && st.RowMenuProviderID != "" {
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
			st.RowMenuModelID = ""
			st.RowMenuProviderID = ""
			return
		}
		fullID := prov.ID + "/" + mod.ModelID
		activeModel, hasActive := a.ActiveModel()
		isImage := llm.IsImageModel(*mod)
		isDefault := (isImage && setproviders.EffectiveImageModelID(a.App, a.host.Providers) == fullID) || (!isImage && hasActive && activeModel.Id == fullID)
		isStarred := a.IsModelStarred(fullID)
		closeMenu := func() { st.RowMenuModelID = ""; st.RowMenuProviderID = "" }

		kit.Popover(c, p, kit.PopoverSpec{
			Key:          "provider-model-row-menu",
			AnchorHandle: *st.RowMenuHandleFor(st.RowMenuProviderID, st.RowMenuModelID),
			Placement:    kit.PopoverBottom,
			Align:        kit.PopoverAlignEnd,
			Width:        kit.PopoverWidthCompact,
			Role:         ui.RoleMenu,
			Label:        mod.ModelID,
			OnClose:      closeMenu,
			Body: func(_ ui.Element) {
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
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
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:              "pm-menu-star",
					Icon:             starIc,
					Title:            starLbl,
					Selected:         isStarred,
					AccentIconActive: isStarred,
					OnClick: func() {
						closeMenu()
						a.host.ToggleModelStar(fullID)
					},
				})
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:   "pm-menu-edit",
					Icon:  icons.Pencil,
					Title: m.ProviderModelsEdit(),
					OnClick: func() {
						closeMenu()
						st.OpenModelModal(*prov, mod)
					},
				})
				kit.PopoverMenuSeparator(c, p)
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:    "pm-menu-del",
					Icon:   icons.Trash2,
					Title:  m.ProviderModelsDelete(),
					Danger: true,
					OnClick: func() {
						closeMenu()
						st.DeleteModelsConf = &state.ModelDeleteConfirmState{ProviderID: prov.ID, ModelIDs: []string{mod.ModelID}}
					},
				})
			},
		})
	}
}

// buildModelCatalogStatus 显示模型目录的来源、版本日期与条目数，并给出手动更新入口：上限、能力和价格都从这份目录来。
func (a *view) buildModelCatalogStatus(c *ui.Context, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	doc := catalog.ActiveCatalog()
	ui.Row(c.Key("models-catalog-status")).Grow(1).MinWidth(0).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, m.ModelSettingsCatalogStatus(doc.Source.Name, doc.UpdatedTime().Local().Format("2006-01-02"), doc.ModelCount())).
			FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine().Shrink(1).MinWidth(0)
		updateLabel := m.ModelSettingsCatalogUpdate()
		if st.UpdatingCatalog {
			updateLabel = m.ModelSettingsCatalogUpdating()
		}
		action.Button(c, p, action.ButtonSpec{
			Key:      "models-catalog-update",
			Label:    updateLabel,
			Tone:     action.ToneGhost,
			Size:     action.SizeXS,
			Disabled: st.UpdatingCatalog,
			OnClick:  func() { setproviders.UpdateModelCatalogNow(a.App, a.host.Providers) },
		})
		if res := st.CatalogResult; res != nil && !st.UpdatingCatalog {
			text, col := m.ModelSettingsCatalogUnchanged(), p.InkFaint
			switch res.Status {
			case catalog.CatalogFailed:
				text, col = m.ModelSettingsCatalogFailed(res.Error), p.Danger
			case catalog.CatalogUpdated:
				text = m.ModelSettingsCatalogUpdated()
			}
			ui.Text(c, text).FontSize(theme.FontCaption).TextColor(col).SingleLine().Shrink(1).MinWidth(0)
		}
	})
}
