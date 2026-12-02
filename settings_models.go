// settings_models.go 渲染模型设置页主布局（对齐 Electron ModelSettings.tsx）：顶栏动作区、左供应商列表、右编辑器分栏卡及浮层菜单。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/ui/action"
	"plume/internal/ui/data"
	"plume/internal/ui/feedback"
	"plume/internal/ui/theme"
)

func (a *app) buildModelsPage(c *ui.Context, p palette, m locales.Messages) {
	providers := a.allDisplayProviders()
	st := &a.settingsModels

	var selected *llm.ProviderConfig
	for i := range providers {
		if providers[i].ID == st.selectedID {
			cand := providers[i]
			selected = &cand
			break
		}
	}
	if selected == nil && len(providers) > 0 {
		cand := providers[0]
		selected = &cand
		st.selectedID = cand.ID
	}
	if selected != nil && st.draftForID != selected.ID {
		st.syncEditorDraft(selected)
	}

	// 顶部页面头：左侧当前默认模型切换器，右侧导入导出菜单与「+ 添加供应商」主按钮。
	ui.Row(c.Key("models-page-header")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
		if _, ok := a.activeModel(); ok {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).MinWidth(0).Children(func() {
				ui.Text(c, m.SettingsModelsCurrentTitle()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
					TextColor(p.inkMuted).SingleLine().Shrink(0)
				a.buildSettingsModelSelect(c, p)
			})
		} else {
			ui.Text(c, m.SettingsModelsGroupTitle()).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).
				TextColor(p.ink).SingleLine()
		}
		ui.Spacer(c)
		action.IconButton(c, p.core, action.IconSpec{
			Key:         "models-transfer-more",
			Icon:        iconMoreHorizontal,
			Label:       m.CommonMore(),
			Size:        theme.HeightForm,
			IconSize:    16,
			Radius:      p.rBtn,
			Tone:        action.IconToneMuted,
			Active:      st.transferMenuOpen,
			HasExpanded: true,
			Expanded:    st.transferMenuOpen,
			Handle:      &st.transferBtnH,
			OnClick:     func() { st.transferMenuOpen = !st.transferMenuOpen },
		})
		action.Button(c, p.core, action.ButtonSpec{
			Key:     "models-add-provider",
			Label:   m.ModelSettingsAddProvider(),
			Icon:    iconPlus,
			Tone:    action.TonePrimary,
			Size:    action.SizeLG,
			OnClick: func() { st.openAddModal() },
		})
	})

	a.buildModelCatalogStatus(c, p, m)

	// 主从分栏设置卡片（对齐 Electron ModelSettings.tsx：左侧供应商列表 + 右侧选中供应商编辑器）。
	winW, _ := c.Size()
	narrow := winW < 780

	var shell ui.Element
	if narrow {
		shell = ui.Column(c.Key("models-master-detail-col"))
	} else {
		shell = ui.Row(c.Key("models-master-detail"))
	}
	shell.Grow(1).MinHeight(0).FillWidth().
		Radius(p.rCard).Background(p.shell).Border(1, p.lineSoft).Clip()

	shell.Children(func() {
		if len(providers) > 0 {
			a.buildProviderListPane(c, providers, selected, narrow, p, m)
		}
		a.buildProviderDetailPane(c, selected, p, m)
	})
}

func (a *app) buildProviderListPane(
	c *ui.Context,
	providers []llm.ProviderConfig,
	selected *llm.ProviderConfig,
	narrow bool,
	p palette,
	m locales.Messages,
) {
	pane := ui.Column(c.Key("models-provider-pane")).Shrink(0).Background(p.sidebar)
	if narrow {
		pane.FillWidth().MaxHeight(152).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft)
	} else {
		pane.Width(220).FillHeight().BorderWidth(0, 1, 0, 0).BorderColor(p.lineSoft)
	}
	pane.Children(func() {
		ui.Scroll(c.Key("models-provider-scroll")).Grow(1).MinHeight(0).FillWidth().
			TrackScroll(&a.settingsModels.providerListScroll).Children(func() {
			ui.Column(c).FillWidth().Padding(theme.Space10).Gap(theme.Space2).Children(func() {
				for _, prov := range providers {
					item := prov
					isSelected := selected != nil && selected.ID == item.ID
					btn := ui.ButtonBase(c.Key("provider-item-"+item.ID)).FillWidth().Height(36).
						Padding(0, theme.Space8).Radius(p.rBtn).Gap(theme.Space8).
						AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(item.Name)
					bg := ui.Transparent
					switch {
					case btn.Pressed():
						bg = p.elevated
					case isSelected:
						bg = p.cardHover
					case btn.Hovered():
						bg = p.cardHover.Alpha(0.6)
					}
					p.hover(btn.Background(bg)).Children(func() {
						buildProviderAvatar(c, item.Name, 22, !item.Enabled, p)
						nameFg := p.ink
						if !item.Enabled {
							nameFg = p.inkMuted
						}
						ui.Text(c, item.Name).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
							TextColor(nameFg).SingleLine().Grow(1).MinWidth(0)
						if item.ManagedBy != "" {
							data.Badge(c, p.core, data.BadgeSpec{
								Text:     m.ModelSettingsPluginTag(),
								Tone:     data.BadgeNeutral,
								Outlined: true,
								FontSize: theme.FontMicro,
							})
						} else if item.Enabled {
							feedback.StatusDot(c, 6, p.ok, false)
						} else {
							ui.Text(c, m.ModelSettingsDisabled()).FontSize(theme.FontMicro).TextColor(p.inkFaint).Shrink(0)
						}
					})
					id := item.ID
					btn.OnClick(func() { a.selectSettingsProvider(id) })
				}
			})
		})
	})
}

func (a *app) buildProviderDetailPane(c *ui.Context, selected *llm.ProviderConfig, p palette, m locales.Messages) {
	ui.Column(c.Key("models-detail-pane")).Grow(1).MinWidth(0).FillHeight().Children(func() {
		if selected == nil {
			feedback.EmptyState(c, p.core, feedback.EmptySpec{
				Key:      "models-no-providers",
				Icon:     iconLayers,
				IconSize: 28,
				Title:    m.ModelSettingsNoProviders(),
				Subtitle: m.ModelSettingsNoProvidersHint(),
				Actions: func() {
					action.Button(c, p.core, action.ButtonSpec{
						Key:     "models-add-first",
						Label:   m.ModelSettingsAddFirst(),
						Icon:    iconPlus,
						Tone:    action.TonePrimary,
						Size:    action.SizeLG,
						OnClick: func() { a.settingsModels.openAddModal() },
					})
				},
			})
			return
		}
		if selected.ManagedBy != "" {
			a.buildMagpieManagedEditor(c, *selected, p, m)
			return
		}
		a.buildProviderEditor(c, *selected, p, m)
	})
}

func (a *app) buildSettingsModelsPopovers(c *ui.Context, p palette, m locales.Messages) {
	st := &a.settingsModels
	if st.transferMenuOpen {
		a.buildPopover(c, p, popoverSpec{
			key:          "models-transfer-menu",
			anchorHandle: st.transferBtnH,
			placement:    popoverBottom,
			align:        popoverAlignEnd,
			width:        popoverWidthCompact,
			role:         ui.RoleMenu,
			label:        m.CommonMore(),
			handleEscape: true,
			onClose:      func() { st.transferMenuOpen = false },
			body: func(_ ui.Element) {
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:   "models-import",
					icon:  iconDownload,
					title: m.ProviderTransferImport(),
					onClick: func() {
						st.transferMenuOpen = false
						a.openProviderImportPicker()
					},
				})
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:      "models-export",
					icon:     iconArrowUpRight,
					title:    m.ProviderTransferExport(),
					disabled: len(a.providers) == 0,
					onClick: func() {
						st.transferMenuOpen = false
						st.exportConfirm = true
					},
				})
			},
		})
	}

	if st.rowMenuModelID != "" && st.rowMenuProviderID != "" {
		prov := a.findDisplayProvider(st.rowMenuProviderID)
		var mod *llm.ProviderModel
		if prov != nil {
			for i := range prov.Models {
				if prov.Models[i].ModelID == st.rowMenuModelID {
					cand := prov.Models[i]
					mod = &cand
					break
				}
			}
		}
		if prov == nil || mod == nil {
			st.rowMenuModelID = ""
			st.rowMenuProviderID = ""
			return
		}
		fullID := prov.ID + "/" + mod.ModelID
		activeModel, hasActive := a.activeModel()
		isImage := llm.IsImageModel(*mod)
		isDefault := (isImage && a.effectiveImageModelID() == fullID) || (!isImage && hasActive && activeModel.id == fullID)
		isStarred := a.isModelStarred(fullID)
		closeMenu := func() { st.rowMenuModelID = ""; st.rowMenuProviderID = "" }

		a.buildPopover(c, p, popoverSpec{
			key:          "provider-model-row-menu",
			anchorHandle: st.rowMenuAnchorH,
			placement:    popoverBottom,
			align:        popoverAlignEnd,
			width:        popoverWidthCompact,
			role:         ui.RoleMenu,
			label:        mod.ModelID,
			handleEscape: true,
			onClose:      closeMenu,
			body: func(_ ui.Element) {
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:      "pm-menu-default",
					icon:     iconCheck,
					title:    m.ProviderModelsMakeDefault(),
					selected: isDefault,
					disabled: isDefault || !prov.Enabled,
					onClick: func() {
						closeMenu()
						if isImage {
							a.setImageModelID(fullID)
						} else {
							a.setDefaultModelID(fullID)
						}
					},
				})
				starLbl, starIc := m.ModelMenuFavoriteTooltip(), iconStar
				if isStarred {
					starLbl, starIc = m.ModelMenuUnfavoriteTooltip(), iconStarFilled
				}
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:              "pm-menu-star",
					icon:             starIc,
					title:            starLbl,
					selected:         isStarred,
					accentIconActive: isStarred,
					onClick: func() {
						closeMenu()
						a.toggleModelStar(fullID)
					},
				})
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:   "pm-menu-edit",
					icon:  iconPencil,
					title: m.ProviderModelsEdit(),
					onClick: func() {
						closeMenu()
						st.openModelModal(*prov, mod)
					},
				})
				popoverMenuSeparator(c, p)
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:    "pm-menu-del",
					icon:   iconTrash2,
					title:  m.ProviderModelsDelete(),
					danger: true,
					onClick: func() {
						closeMenu()
						st.deleteModelsConf = &modelDeleteConfirmState{providerID: prov.ID, modelIDs: []string{mod.ModelID}}
					},
				})
			},
		})
	}
}

// buildModelCatalogStatus 显示模型目录的来源、版本日期与条目数，并给出手动更新入口：上限、能力和价格都从这份目录来。
func (a *app) buildModelCatalogStatus(c *ui.Context, p palette, m locales.Messages) {
	st := &a.settingsModels
	doc := llm.ActiveCatalog()
	ui.Row(c.Key("models-catalog-status")).FillWidth().Shrink(0).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, m.ModelSettingsCatalogStatus(doc.Source.Name, doc.UpdatedTime().Local().Format("2006-01-02"), doc.ModelCount())).
			FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.inkFaint).SingleLine().MinWidth(0)
		updateLabel := m.ModelSettingsCatalogUpdate()
		if st.updatingCatalog {
			updateLabel = m.ModelSettingsCatalogUpdating()
		}
		action.Button(c, p.core, action.ButtonSpec{
			Key:      "models-catalog-update",
			Label:    updateLabel,
			Tone:     action.ToneGhost,
			Size:     action.SizeXS,
			Disabled: st.updatingCatalog,
			OnClick:  a.updateModelCatalogNow,
		})
		if res := st.catalogResult; res != nil && !st.updatingCatalog {
			text, col := m.ModelSettingsCatalogUnchanged(), p.inkFaint
			switch res.Status {
			case llm.CatalogFailed:
				text, col = m.ModelSettingsCatalogFailed(res.Error), p.danger
			case llm.CatalogUpdated:
				text = m.ModelSettingsCatalogUpdated()
			}
			ui.Text(c, text).FontSize(theme.FontCaption).TextColor(col).SingleLine().MinWidth(0)
		}
	})
}
