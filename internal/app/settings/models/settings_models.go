// settings_models.go 渲染模型设置页主布局（对齐 Electron ModelSettings.tsx）：顶栏动作区、左供应商列表与右编辑器分栏卡。
package models

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type detailPaneKey struct {
	id        string
	connected bool
	hasAny    bool
}

func (a *view) resolveSelectedProvider() ([]llm.ProviderConfig, *llm.ProviderConfig) {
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
		st.SelectedID = cand.ID
	}
	if selected != nil && st.DraftForID != selected.ID {
		st.SyncEditorDraft(selected)
	}
	return providers, selected
}

func (a *view) buildModelsPage(p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	a.resolveSelectedProvider()

	ui.Row().Key("models-page-header").Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSettings)
			a.buildModelCatalogStatus(p, m)
		})
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSettings)
			_ = a.Signals.Watch(kit.DomainOverlays)
			action.IconButton(p, action.IconSpec{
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
				Ref:         &st.TransferBtnH,
				OnClick: func() {
					st.TransferMenuOpen = !st.TransferMenuOpen
					a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
				},
			})
		})
		action.Button(p, action.ButtonSpec{
			Key:   "models-add-provider",
			Label: m.ModelSettingsAddProvider(),
			Icon:  icons.Plus,
			Tone:  action.TonePrimary,
			Size:  action.SizeLG,
			OnClick: func() {
				st.OpenAddModal()
				a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			},
		})
	})

	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSettings)
		if store := setproviders.EnsureProviderStore(a.App); store != nil {
			if uerr := store.UnreadableError(); uerr != nil {
				feedback.Banner(p, feedback.BannerSpec{
					Key:    "models-vault-unreadable",
					Tone:   feedback.BannerWarning,
					Icon:   icons.CircleAlert,
					Detail: m.ProviderVaultUnreadableBanner(uerr.Error()),
				})
			}
		}
	})

	// 主从分栏设置卡片（按扣除弹窗外边距、导航栏与页内边距后的实际净宽判定，避免 760–1040px 下编辑器被压窄）。
	winSize := ui.Current().Size()
	ui.DynamicOn(func() bool {
		_, _, narrow := kit.SettingsModelsLayoutWidths(winSize.Get().Width)
		return narrow
	}, func(narrow bool) {
		var shell ui.Element
		if narrow {
			shell = ui.Column().Key("models-master-detail-col")
		} else {
			shell = ui.Row().Key("models-master-detail")
		}
		shell.Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
			s.Radius(p.RCard), s.Background(p.Shell),
			s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
		)
		shell.Children(func() {
			ui.DynamicOn(func() bool {
				_ = a.Signals.Watch(kit.DomainSettings)
				return len(setproviders.AllDisplayProviders(a.App)) > 0
			}, func(hasProviders bool) {
				if hasProviders {
					a.buildProviderListPane(narrow, p, m)
				}
			})
			a.buildProviderDetailPane(p, m)
		})
	})
}

func (a *view) buildProviderListPane(narrow bool, p theme.Palette, m locales.Messages) {
	paneAttrs := []s.Attr{s.NoShrink(true), s.Background(p.Sidebar), s.BorderColor(p.LineSoft)}
	if narrow {
		paneAttrs = append(paneAttrs, s.Width(s.Fill), s.MaxHeight(152), s.BorderWidth(0, 0, 1, 0))
	} else {
		paneAttrs = append(paneAttrs, s.Width(220), s.Height(s.Fill), s.BorderWidth(0, 1, 0, 0))
	}
	scrollSt := kit.EnsureScroll(&a.Settings.SettingsModels.ProviderListScroll)
	ui.Column().Key("models-provider-pane").Style(paneAttrs...).Children(func() {
		anim.NativeScroll(p, "models-provider-scroll", scrollSt, anim.NativeScrollOptions{
			Reduced:     a.ReduceMotion(),
			TopInset:    4,
			BottomInset: 4,
		}, func() {
			ui.Dynamic(func() {
				_ = a.Signals.Watch(kit.DomainSettings)
				providers, selected := a.resolveSelectedProvider()
				ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space10), s.Gap(theme.Space2)).Children(func() {
					for _, prov := range providers {
						item := prov
						isSelected := selected != nil && selected.ID == item.ID
						baseBg := s.Transparent
						hoverBg := p.CardHover.Alpha(0.6)
						if isSelected {
							baseBg = p.CardHover
							hoverBg = p.CardHover
						}
						btn := ui.ButtonBase().Key("provider-item-"+item.ID).Style(
							s.Width(s.Fill), s.Height(36), s.Padding(0, theme.Space8),
							s.Radius(p.RBtn), s.Gap(theme.Space8), s.Align(s.Center), s.Cursor(s.CursorPointer),
							s.Background(baseBg),
							s.Hover(s.Background(hoverBg)),
							s.Pressed(s.Background(p.Elevated)),
							theme.HoverAttr(p.Animating),
						).Label(item.Name)
						btn.Children(func() {
							buildProviderAvatar(item.Name, 22, !item.Enabled, p)
							nameFg := p.Ink
							if !item.Enabled {
								nameFg = p.InkMuted
							}
							ui.Text(item.Name).Style(
								s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium),
								s.TextColor(nameFg), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
							)
							if item.ManagedBy != "" {
								if !item.Enabled {
									ui.Text(m.ModelSettingsDisabled()).Style(s.FontSize(theme.FontMicro), s.TextColor(p.InkFaint), s.NoShrink(true))
								}
								display.Badge(p, display.BadgeSpec{
									Text:     m.ModelSettingsPluginTag(),
									Tone:     display.BadgeNeutral,
									Outlined: true,
									FontSize: theme.FontMicro,
								})
							} else if item.Enabled {
								feedback.StatusDot(6, p.Ok, false)
							} else {
								ui.Text(m.ModelSettingsDisabled()).Style(s.FontSize(theme.FontMicro), s.TextColor(p.InkFaint), s.NoShrink(true))
							}
						})
						id := item.ID
						btn.OnClick(func() { setproviders.SelectSettingsProvider(a.App, id) })
					}
				})
			})
		})
	})
}

func (a *view) buildProviderDetailPane(p theme.Palette, m locales.Messages) {
	ui.Column().Key("models-detail-pane").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(func() detailPaneKey {
			_ = a.Signals.Watch(kit.DomainSettings)
			_, selected := a.resolveSelectedProvider()
			if selected == nil {
				return detailPaneKey{}
			}
			return detailPaneKey{
				id:        selected.ID,
				connected: selected.ID == setproviders.MagpieVirtualProviderID && a.Gateway.Connected,
				hasAny:    true,
			}
		}, func(k detailPaneKey) {
			if !k.hasAny {
				a.buildEmptyProvidersPane(p, m)
				return
			}
			if k.id == setproviders.MagpieVirtualProviderID {
				a.buildMagpieManagedEditor(p, m)
				return
			}
			a.buildProviderEditor(k.id, p, m)
		})
	})
}

func (a *view) buildEmptyProvidersPane(p theme.Palette, m locales.Messages) {
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSettings)
		feedback.EmptyState(p, feedback.EmptySpec{
			Key:      "models-no-providers",
			Icon:     icons.Layers,
			IconSize: 28,
			Title:    m.ModelSettingsNoProviders(),
			Subtitle: m.ModelSettingsNoProvidersHint(),
			Actions: func() {
				ui.Row().Style(s.Wrap(true), s.Justify(s.Center), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
					action.Button(p, action.ButtonSpec{
						Key:   "models-add-first",
						Label: m.ModelSettingsAddFirst(),
						Icon:  icons.Plus,
						Tone:  action.TonePrimary,
						Size:  action.SizeLG,
						OnClick: func() {
							a.Settings.SettingsModels.OpenAddModal()
							a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
						},
					})
					connectLabel := m.ProviderChatGPTConnect()
					if a.Settings.SettingsModels.ChatgptAuthorizing {
						connectLabel = m.ProviderChatGPTConnecting()
					}
					action.Button(p, action.ButtonSpec{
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
	})
}

// buildModelCatalogStatus 显示模型目录的来源、版本日期与条目数，并给出手动更新入口：上限、能力和价格都从这份目录来。
func (a *view) buildModelCatalogStatus(p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	doc := catalog.ActiveCatalog()
	ui.Row().Key("models-catalog-status").Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
		ui.Text(m.ModelSettingsCatalogStatus(doc.Source.Name, doc.UpdatedTime().Local().Format("2006-01-02"), doc.ModelCount())).Style(
			s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(p.InkFaint), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
		)
		updateLabel := m.ModelSettingsCatalogUpdate()
		if st.UpdatingCatalog {
			updateLabel = m.ModelSettingsCatalogUpdating()
		}
		action.Button(p, action.ButtonSpec{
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
			ui.Text(text).Style(s.FontSize(theme.FontCaption), s.TextColor(col), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		}
	})
}
