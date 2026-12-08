// settings_models_editor.go 渲染右侧供应商编辑器外壳与标题栏（重命名、启停、删除与模型区装配）。
package models

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setcatalog "plume/internal/app/settings/catalog"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildProviderEditor(providerID string, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	reduced := a.ReduceMotion()
	scrollSt := kit.EnsureScroll(&st.EditorScroll)
	winSize := ui.Current().Size()

	anim.NativeScroll(p, "provider-editor-scroll-"+providerID, scrollSt, anim.NativeScrollOptions{
		Reduced:     reduced,
		TopInset:    6,
		BottomInset: 6,
	}, func() {
		ui.Column().Key("provider-editor-"+providerID).Style(
			s.Width(s.Fill), s.Gap(theme.Space20),
			s.Dynamic(func() s.Attr {
				_, detailW, _ := kit.SettingsModelsLayoutWidths(winSize.Get().Width)
				padX := theme.Space24
				if detailW < 560 {
					padX = theme.Space16
				}
				return s.Padding(theme.Space20, padX)
			}),
		).Children(func() {
			ui.Dynamic(func() {
				_ = a.Signals.Watch(kit.DomainSettings)
				prov := setproviders.FindDisplayProvider(a.App, providerID)
				if prov == nil {
					return
				}
				a.buildProviderHeading(*prov, p, m)
				if st.SaveError != "" {
					feedback.Banner(p, feedback.BannerSpec{
						Key:    "provider-save-error",
						Tone:   feedback.BannerDanger,
						Icon:   icons.CircleAlert,
						Detail: st.SaveError,
					})
				}
			})

			ui.Column().Style(
				s.Width(s.Fill), s.Gap(theme.Space20),
				s.When(func() bool {
					_ = a.Signals.Watch(kit.DomainSettings)
					prov := setproviders.FindDisplayProvider(a.App, providerID)
					return prov != nil && !prov.Enabled
				}, s.Opacity(0.62)),
			).Children(func() {
				a.buildProviderConnectionCard(providerID, reduced, p, m)
				ui.Dynamic(func() {
					_ = a.Signals.Watch(kit.DomainSettings)
					prov := setproviders.FindDisplayProvider(a.App, providerID)
					if prov == nil {
						return
					}
					if prov.Route == llm.ProviderRoutePluginEngine {
						a.buildPluginEngineModelsSection(*prov, p, m)
					} else {
						setcatalog.BuildProviderModelsSection(a.App, a.host.catalogHost(), *prov, p, m)
					}
				})
			})
		})
	})
}

func (a *view) buildProviderHeading(prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	isEngine := prov.Route == llm.ProviderRoutePluginEngine
	ui.Row().Key("provider-heading-"+prov.ID).Style(
		s.Width(s.Fill), s.Wrap(true), s.GapX(theme.Space12), s.GapY(theme.Space8), s.Align(s.Center),
	).Children(func() {
		buildProviderAvatar(prov.Name, 36, !prov.Enabled, p)

		ui.Column().Style(s.Grow(1), s.Basis(160), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(theme.Space2)).Children(func() {
			if !isEngine && st.Renaming {
				nameSig := ui.NewSignal(st.DraftName)
				commit := func() {
					st.Renaming = false
					next := strings.TrimSpace(nameSig.Peek())
					st.DraftName = next
					if next != "" && next != prov.Name {
						setproviders.UpdateProvider(a.App, a.host.Providers, prov.ID, func(cfg *llm.ProviderConfig) { cfg.Name = next })
					} else {
						st.DraftName = prov.Name
						a.Signals.Notify(kit.DomainSettings)
					}
				}
				ti := ui.TextInputBase(nameSig).
					OnChange(func() { st.DraftName = nameSig.Peek() }).
					OnSubmit(commit).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEscape {
							st.Renaming = false
							st.DraftName = prov.Name
							a.Signals.Notify(kit.DomainSettings)
							return true
						}
						return false
					})
				ti.Key("provider-rename-input-"+prov.ID).
					Style(
						s.Width(s.Fill), s.MinWidth(0), s.Padding(theme.Space2, 0),
						s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink),
					).
					Label(m.ProviderRename()).Ref(&st.RenameH).AutoFocus()
			} else if isEngine {
				ui.Text(prov.Name).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			} else {
				ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center)).Children(func() {
					nameBtn := ui.ButtonBase().Key("provider-name-btn-"+prov.ID).Style(
						s.Radius(p.RSM), s.Padding(2, 6, 2, 0),
						s.Shrink(1), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Overflow(s.Clip),
						s.Justify(s.Start), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
					).Label(m.ProviderRename()).Tooltip(m.ProviderRename())
					nameBtn.Children(func() {
						ui.Text(prov.Name).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
					})
					nameBtn.OnClick(func() {
						st.DraftName = prov.Name
						st.Renaming = true
						a.Signals.Notify(kit.DomainSettings)
					})
				})
			}
			summaryLabel := llm.APIFormatLabel(prov.API)
			if isEngine {
				summaryLabel = "插件引擎"
			}
			ui.Text(m.ProviderSummary(summaryLabel, len(prov.Models))).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.SingleLine(true))
		})

		if isEngine {
			badgeTone := display.BadgeInfo
			if !prov.Enabled {
				badgeTone = display.BadgeNeutral
			}
			display.Badge(p, display.BadgeSpec{Text: m.ModelSettingsPluginTag(), Tone: badgeTone, Outlined: true, FontSize: theme.FontCaption})
			return
		}

		enabledSig := ui.NewSignal(prov.Enabled)
		kit.SettingsSwitch("provider-enable-"+prov.ID, m.ProviderEnable(), enabledSig, a.ReduceMotion(), p, func(on bool) {
			setproviders.UpdateProvider(a.App, a.host.Providers, prov.ID, func(cfg *llm.ProviderConfig) { cfg.Enabled = on })
		})

		ui.Row().Style(s.NoShrink(true), s.Gap(theme.Space2), s.Align(s.Center)).Children(func() {
			action.IconButton(p, action.IconSpec{
				Key:      "provider-rename-icon-" + prov.ID,
				Icon:     icons.Pencil,
				Label:    m.ProviderRename(),
				Size:     theme.HeightMD,
				IconSize: 14,
				Tone:     action.IconToneGhost,
				OnClick: func() {
					st.DraftName = prov.Name
					st.Renaming = true
					a.Signals.Notify(kit.DomainSettings)
				},
			})
			action.IconButton(p, action.IconSpec{
				Key:      "provider-delete-icon-" + prov.ID,
				Icon:     icons.Trash2,
				Label:    m.ProviderDelete(),
				Size:     theme.HeightMD,
				IconSize: 14,
				Tone:     action.IconToneDangerHover,
				Disabled: prov.Route == llm.ProviderRouteChatGPTPlan && setproviders.ChatGPTBusy(a.App),
				OnClick: func() {
					st.DeleteProviderConf = &state.ProviderDeleteConfirmState{
						ProviderID:   prov.ID,
						ProviderName: prov.Name,
						ModelCount:   len(prov.Models),
					}
					a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
				},
			})
		})
	})
}
