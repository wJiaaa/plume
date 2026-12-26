// settings_models.go 渲染模型设置页主布局（对齐 Electron ModelSettings.tsx）：顶栏动作区、左供应商列表与右编辑器分栏卡。
package models

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type detailPaneKey struct {
	id     string
	hasAny bool
}

func (a *view) resolveSelectedProvider(curID string) ([]llm.ProviderConfig, *llm.ProviderConfig) {
	providers := setproviders.AllDisplayProviders(a.app)
	for i := range providers {
		if providers[i].ID == curID {
			cand := providers[i]
			return providers, &cand
		}
	}
	if len(providers) > 0 {
		cand := providers[0]
		return providers, &cand
	}
	return providers, nil
}

type catalogStatusKey struct {
	source   string
	updated  int64
	count    int
	updating bool
	hasRes   bool
	status   catalog.CatalogSyncStatus
	errText  string
}

func providerListSignature(providers []llm.ProviderConfig) uint64 {
	h := uint64(14695981039346656037)
	h = kit.FnvMixUint64(h, uint64(len(providers)))
	for i := range providers {
		p := &providers[i]
		h = kit.FnvMixBool(kit.FnvMixString(kit.FnvMixString(kit.FnvMixString(h, p.ID), p.Name), p.ManagedBy), p.Enabled)
		h = kit.FnvMixString(kit.FnvMixString(h, string(p.API)), string(providerBrand(*p)))
	}
	return h
}

func (a *view) buildModelsPage() {
	st := &a.app.Settings.SettingsModels
	c, r := ui.Current(), theme.Reader()
	effectiveSelectedID := ui.NewMemo(func() string {
		_ = st.WatchPageRev()
		curID := st.WatchSelectedID()
		_, selected := a.resolveSelectedProvider(curID)
		if selected == nil {
			return ""
		}
		return selected.ID
	})
	syncDraftFor := func(id string) {
		if id == "" || st.DraftForID == id {
			return
		}
		if prov := setproviders.FindDisplayProvider(a.app, id); prov != nil {
			st.SyncEditorDraft(prov)
		}
	}
	initID := ui.Untrack(effectiveSelectedID.Get)
	syncDraftFor(initID)
	alive := true
	ui.OnCleanup(func() { alive = false })
	// 因为构建体内严禁直接写信号触发 OwnedWrites，所以挂载期发现默认回落或失效选中项时，
	// 经 c.Post 延后调用 SetSelectedID，确保 SelectedID 与 WatchSelectedID() 永不失步。
	if initID != st.SelectedID || ui.Untrack(st.WatchSelectedID) != initID {
		if c != nil {
			c.Post(func() {
				if !alive {
					return
				}
				next := ui.Untrack(effectiveSelectedID.Get)
				if next != st.SelectedID || ui.Untrack(st.WatchSelectedID) != next {
					st.SetSelectedID(next)
				}
			})
		}
	}
	firstSelWatch := true
	ui.Watch(effectiveSelectedID.Get, func(next, _ string) {
		if firstSelWatch {
			firstSelWatch = false
			return
		}
		syncDraftFor(next)
		if next != st.SelectedID || ui.Untrack(st.WatchSelectedID) != next {
			st.SetSelectedID(next)
		}
	})

	// 模型设置是主从分栏工作台，顶部保持单行整合（左侧目录同步状态，右侧导入导出与添加供应商），
	// 避免额外叠加页头挤占 760px 高度下的编辑器首屏与模型列表，并保持「立即更新」与「添加供应商」同行对齐。
	ui.Row().Key("models-page-header").Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
		a.buildModelCatalogStatus()
		transferOpenFn := st.WatchTransferMenuOpen
		action.IconButton(action.IconSpec{
			Key:         "models-transfer-more",
			Icon:        icons.MoreHorizontal,
			Label:       locales.CommonMore,
			Size:        theme.HeightForm,
			IconSize:    16,
			Tone:        action.IconToneMuted,
			Active:      transferOpenFn,
			HasExpanded: true,
			Expanded:    transferOpenFn,
			Ref:         &st.TransferBtnH,
			OnClick: func() {
				st.SetTransferMenuOpen(!st.TransferMenuOpen)
			},
		})
		action.Button(action.ButtonSpec{
			Key:   "models-add-provider",
			Label: locales.ModelSettingsAddProvider,
			Icon:  icons.Plus,
			Tone:  action.TonePrimary,
			Size:  action.SizeLG,
			OnClick: func() {
				st.OpenAddModal()
			},
		})
	})

	ui.DynamicOn(func() string {
		_ = st.WatchPageRev()
		if store := setproviders.EnsureProviderStore(a.app); store != nil {
			if uerr := store.UnreadableError(); uerr != nil {
				return uerr.Error()
			}
		}
		return ""
	}, func(errText string) {
		if errText == "" {
			return
		}
		feedback.Banner(feedback.BannerSpec{
			Key:    "models-vault-unreadable",
			Tone:   feedback.BannerWarning,
			Icon:   icons.CircleAlert,
			Detail: func() string { return locales.ProviderVaultUnreadableBanner(errText) },
		})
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
			s.BorderWidth(1), s.Overflow(s.Clip),
			table.SectionCardStyle(r),
		)
		shell.Children(func() {
			ui.DynamicOn(func() bool {
				_ = st.WatchPageRev()
				return len(setproviders.AllDisplayProviders(a.app)) > 0
			}, func(hasProviders bool) {
				if hasProviders {
					a.buildProviderListPane(narrow, effectiveSelectedID)
				}
			})
			a.buildProviderDetailPane(effectiveSelectedID, syncDraftFor)
		})
	})
}

func (a *view) buildProviderListPane(narrow bool, effectiveSelectedID *ui.Memo[string]) {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	paneAttrs := []s.Attr{
		s.NoShrink(true),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.SettingsBg), s.BorderColor(cur.SettingsCardBorder))
		}),
	}
	if narrow {
		paneAttrs = append(paneAttrs, s.Width(s.Fill), s.MaxHeight(152), s.BorderWidth(0, 0, 1, 0))
	} else {
		paneAttrs = append(paneAttrs, s.Width(220), s.Height(s.Fill), s.BorderWidth(0, 1, 0, 0))
	}
	scrollSt := kit.EnsureScroll(&a.app.Settings.SettingsModels.ProviderListScroll)
	ui.Column().Key("models-provider-pane").Style(paneAttrs...).Children(func() {
		layout.NativeScroll("models-provider-scroll", scrollSt, layout.NativeScrollOptions{
			TopInset:    4,
			BottomInset: func() float32 { return 4 },
		}, func() {
			st := &a.app.Settings.SettingsModels
			ui.DynamicOn(func() uint64 {
				_ = st.WatchPageRev()
				return providerListSignature(setproviders.AllDisplayProviders(a.app))
			}, func(uint64) {
				providers := setproviders.AllDisplayProviders(a.app)
				ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space10), s.Gap(theme.Space2)).Children(func() {
					for _, prov := range providers {
						item := prov
						id := item.ID
						isSelected := func() bool {
							return effectiveSelectedID.Get() == id
						}
						action.RowSurface(primitive.ClickableBoxSpec{
							Key:      "provider-item-" + id,
							Label:    func() string { return item.Name },
							Tone:     primitive.ToneBare,
							Radius:   primitive.RadiusBtn,
							Height:   36,
							Padding:  s.Padding(0, theme.Space8),
							Gap:      theme.Space8,
							Selected: isSelected,
							ExtraStyle: []s.Attr{
								s.BorderWidth(1),
								theme.StyleOf(r, func(cur theme.Palette) s.Attr {
									if isSelected() {
										return s.Of(
											s.Background(cur.SettingsNavActive),
											s.BorderColor(cur.SettingsCardBorder),
											theme.PillShadowAttr(cur.DarkMix),
											s.Hover(s.Background(cur.SettingsNavActive)),
										)
									}
									return s.Of(
										s.BorderColor(s.Transparent),
										s.Hover(s.Background(cur.SettingsNavHover)),
										s.Pressed(s.Background(cur.Elevated)),
										theme.HoverAttr(cur.Animating),
									)
								}),
							},
							OnClick: func() { setproviders.SelectSettingsProvider(a.app, id) },
							Children: func(_ primitive.InteractiveState) {
								buildProviderBrandBadge(item, 22)
								nameFg := s.Palette.Text
								if !item.Enabled {
									nameFg = s.Palette.TextMuted
								}
								ui.Text(item.Name).Style(
									s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium),
									s.TextColor(nameFg), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
								)
								if item.ManagedBy != "" {
									if !item.Enabled {
										ui.Text(locales.ModelSettingsDisabled).Style(s.FontSize(theme.FontMicro), s.TextColor(inkFaint), s.NoShrink(true))
									}
									display.Badge(display.BadgeSpec{
										Text:     locales.ModelSettingsPluginTag,
										Tone:     display.BadgeNeutral,
										Outlined: true,
										FontSize: theme.FontMicro,
									})
								} else if !item.Enabled {
									ui.Text(locales.ModelSettingsDisabled).Style(s.FontSize(theme.FontMicro), s.TextColor(inkFaint), s.NoShrink(true))
								}
							},
						})
					}
				})
			})
		})
	})
}

func (a *view) buildProviderDetailPane(effectiveSelectedID *ui.Memo[string], syncDraftFor func(string)) {
	ui.Column().Key("models-detail-pane").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(func() detailPaneKey {
			id := effectiveSelectedID.Get()
			if id == "" {
				return detailPaneKey{}
			}
			return detailPaneKey{
				id:     id,
				hasAny: true,
			}
		}, func(k detailPaneKey) {
			if !k.hasAny {
				a.buildEmptyProvidersPane()
				return
			}
			syncDraftFor(k.id)
			a.buildProviderEditor(k.id)
		})
	})
}

func (a *view) buildEmptyProvidersPane() {
	feedback.EmptyState(feedback.EmptySpec{
		Key:      "models-no-providers",
		Icon:     icons.Layers,
		IconSize: 28,
		Title:    locales.ModelSettingsNoProviders,
		Subtitle: locales.ModelSettingsNoProvidersHint,
		Actions: func() {
			ui.Row().Style(s.Wrap(true), s.Justify(s.Center), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				action.Button(action.ButtonSpec{
					Key:   "models-add-first",
					Label: locales.ModelSettingsAddFirst,
					Icon:  icons.Plus,
					Tone:  action.TonePrimary,
					Size:  action.SizeLG,
					OnClick: func() {
						a.app.Settings.SettingsModels.OpenAddModal()
					},
				})
			})
		},
	})
}

// buildModelCatalogStatus 显示模型目录的来源、版本日期与条目数，并给出手动更新入口：上限、能力和价格都从这份目录来。
func (a *view) buildModelCatalogStatus() {
	st := &a.app.Settings.SettingsModels
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	danger := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })

	ui.DynamicOn(func() catalogStatusKey {
		_ = st.WatchCatalogRev()
		doc := catalog.ActiveCatalog()
		k := catalogStatusKey{
			source:   doc.Source.Name,
			updated:  doc.UpdatedTime().Unix(),
			count:    doc.ModelCount(),
			updating: st.UpdatingCatalog,
		}
		if res := st.CatalogResult; res != nil && !st.UpdatingCatalog {
			k.hasRes = true
			k.status = res.Status
			k.errText = res.Error
		}
		return k
	}, func(k catalogStatusKey) {
		doc := catalog.ActiveCatalog()
		dateStr := doc.UpdatedTime().Local().Format("2006-01-02")
		ui.Row().Key("models-catalog-status").Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				return locales.ModelSettingsCatalogStatus(k.source, dateStr, k.count)
			}).Style(
				s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(inkFaint), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			)
			updateLabel := locales.ModelSettingsCatalogUpdate
			if k.updating {
				updateLabel = locales.ModelSettingsCatalogUpdating
			}
			action.Button(action.ButtonSpec{
				Key:      "models-catalog-update",
				Label:    updateLabel,
				Tone:     action.ToneGhost,
				Size:     action.SizeXS,
				Disabled: func() bool { return k.updating },
				OnClick:  func() { setproviders.UpdateModelCatalogNow(a.app, a.host.Providers) },
			})
			if k.hasRes {
				textFn, col := locales.ModelSettingsCatalogUnchanged, inkFaint
				switch k.status {
				case catalog.CatalogFailed:
					errText := k.errText
					textFn, col = func() string { return locales.ModelSettingsCatalogFailed(errText) }, danger
				case catalog.CatalogUpdated:
					textFn = locales.ModelSettingsCatalogUpdated
				}
				ui.Text(textFn).Style(s.FontSize(theme.FontCaption), s.TextColor(col), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			}
		})
	})
}
