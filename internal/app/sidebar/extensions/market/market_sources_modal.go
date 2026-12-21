// market_sources_modal.go 实现「管理插件源」顶层模态弹窗：
// 支持添加静态 registry-v2.json 或 GitHub owner/repo 简写、启停/单源刷新/移除自定义源，以及配置或重置官方源镜像地址。
package market

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// SourcesModalCallbacks 聚合「管理插件源」弹窗触发的增删、启停、刷新与官方镜像更新回调。
type SourcesModalCallbacks struct {
	OnAdd            func(rawInput, displayName string)
	OnRemove         func(sourceID string)
	OnToggle         func(sourceID string, enabled bool)
	OnRefresh        func(sourceID string)
	OnSetOfficialURL func(rawURL string)
}

// BuildSourcesModal 渲染「管理插件源」顶层模态弹窗（须在顶层 Overlay 中调用）。
func BuildSourcesModal(st *stateext.HubState, cb SourcesModalCallbacks) {
	if st == nil {
		return
	}
	lc := NewLiveColors()
	sig, _ := AcquireHubSignals(st)
	closeModal := WithSync(st.Market.CloseSourcesModal, sig.SyncFromState)
	addingFn := OnRev(sig.Rev, func() bool { return st.Market.SourcesModal.Adding })

	ui.Show(sig.SourcesModalOpen, func() {
		urlSig := ui.NewSignal(st.Market.SourcesModal.InputURL)
		nameSig := ui.NewSignal(st.Market.SourcesModal.InputName)
		officialSig := ui.NewSignal(st.Market.SourcesModal.OfficialURLDraft)
		SyncSignalOnRev(sig.Rev, urlSig, func() string { return st.Market.SourcesModal.InputURL })
		SyncSignalOnRev(sig.Rev, nameSig, func() string { return st.Market.SourcesModal.InputName })
		SyncSignalOnRev(sig.Rev, officialSig, func() string { return st.Market.SourcesModal.OfficialURLDraft })

		submitAdd := func() {
			if st.Market.SourcesModal.Adding || cb.OnAdd == nil {
				return
			}
			raw := strings.TrimSpace(urlSig.Peek())
			if raw == "" {
				return
			}
			cb.OnAdd(raw, strings.TrimSpace(nameSig.Peek()))
		}

		overlay.ModalDialog(overlay.ModalDialogSpec{
			BackdropKey: "market-sources-backdrop",
			DialogKey:   "market-sources-dialog",
			Label:       locales.ExtMarketSourcesTitle,
			Width:       560,
			BlockClose:  addingFn,
			OnClose:     closeModal,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space16)).Children(func() {
					buildSourcesModalHeader(lc, closeModal, addingFn)
					buildSourcesAddForm(lc, st, sig, urlSig, nameSig, submitAdd)
					buildSourcesErrorBanner(st, sig)
					buildSourcesListSection(lc, st, sig, officialSig, cb)
					ui.Text(locales.ExtMarketSourcesRemoveHint).Style(
						s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(lc.InkFaint),
					)
				})
			},
		})
	})
}

func buildSourcesModalHeader(lc LiveColors, closeModal func(), addingFn func() bool) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space8), s.MinWidth(0)).Children(func() {
				ui.Icon(icons.Globe).Style(s.Width(18), s.Height(18), s.TextColor(lc.Accent), s.NoShrink(true))
				ui.Text(locales.ExtMarketSourcesTitle).Style(
					s.FontSize(theme.FontH2), s.FontWeight(s.Weight(theme.WeightSemibold)),
					s.TextColor(lc.Ink), s.SingleLine(true),
				)
			})
			action.IconButton(action.IconSpec{
				Key:      "market-sources-close",
				Icon:     icons.Close,
				Label:    locales.ExtClose,
				Size:     theme.HeightSM,
				IconSize: 15,
				Tone:     action.IconToneMuted,
				Disabled: addingFn,
				OnClick:  closeModal,
			})
		})
		ui.Text(locales.ExtMarketSourcesSubtitle).Style(
			s.FontSize(theme.FontCaption), s.LineHeight(1.5), s.TextColor(lc.InkMuted),
		)
	})
}

func buildSourcesAddForm(
	lc LiveColors,
	st *stateext.HubState,
	sig *HubSignals,
	urlSig, nameSig *ui.Signal[string],
	submitAdd func(),
) {
	addingFn := OnRev(sig.Rev, func() bool { return st.Market.SourcesModal.Adding })
	canSubmitFn := func() bool {
		return !addingFn() && strings.TrimSpace(urlSig.Get()) != ""
	}
	ui.Column().Key("market-sources-add-card").Style(
		s.Width(s.Fill), s.Padding(theme.Space12), s.Gap(theme.Space8), s.BorderWidth(1), lc.CardBox(),
	).Children(func() {
		ui.Text(locales.ExtMarketSourcesAddTitle).Style(
			s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink),
		)
		form.TextField(form.TextFieldSpec{
			BoxKey:      "market-sources-url-box",
			InputKey:    "market-sources-url-input",
			Value:       urlSig,
			Placeholder: locales.ExtMarketSourcesURLPlaceholder,
			PrefixIcon:  icons.Globe,
			Height:      theme.HeightForm,
			Clearable:   true,
			OnChange: func(v string) {
				st.Market.SourcesModal.InputURL = v
				st.Market.SourcesModal.Error = ""
			},
			OnSubmit: submitAdd,
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				form.TextField(form.TextFieldSpec{
					BoxKey:      "market-sources-name-box",
					InputKey:    "market-sources-name-input",
					Value:       nameSig,
					Placeholder: locales.ExtMarketSourcesNamePlaceholder,
					Height:      theme.HeightForm,
					Clearable:   true,
					OnChange: func(v string) {
						st.Market.SourcesModal.InputName = v
					},
					OnSubmit: submitAdd,
				})
			})
			action.Button(action.ButtonSpec{
				Key: "market-sources-add-btn",
				Label: func() string {
					if addingFn() {
						return locales.ExtMarketSourcesAdding()
					}
					return locales.ExtMarketSourcesAddAction()
				},
				Icon:     icons.Plus,
				Tone:     action.TonePrimary,
				Size:     action.SizeMD,
				Disabled: func() bool { return !canSubmitFn() },
				OnClick:  submitAdd,
			})
		})
	})
}

func buildSourcesErrorBanner(st *stateext.HubState, sig *HubSignals) {
	ui.DynamicOn(func() string {
		_ = sig.Rev.Get()
		return strings.TrimSpace(st.Market.SourcesModal.Error)
	}, func(errMsg string) {
		if errMsg == "" {
			return
		}
		feedback.Banner(feedback.BannerSpec{
			Key:    "market-sources-err",
			Tone:   feedback.BannerDanger,
			Icon:   icons.CircleAlert,
			Detail: func() string { return errMsg },
		})
	})
}

func buildSourcesListSection(
	lc LiveColors,
	st *stateext.HubState,
	sig *HubSignals,
	officialSig *ui.Signal[string],
	cb SourcesModalCallbacks,
) {
	scrollSt := ui.NewScrollState()
	layout.NativeScroll("market-sources-scroll", scrollSt, layout.NativeScrollOptions{
		MaxHeight:   280,
		GuardNested: true,
	}, func() {
		ui.DynamicOn(func() string {
			_ = sig.Rev.Get()
			var b strings.Builder
			for i, src := range st.Market.Catalog.Sources {
				if i > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(src.ID)
				b.WriteByte('|')
				b.WriteString(src.URL)
				b.WriteByte('|')
				if src.Enabled {
					b.WriteByte('1')
				} else {
					b.WriteByte('0')
				}
				b.WriteByte('|')
				b.WriteString(strconv.Itoa(src.EntryCount))
				b.WriteByte('|')
				b.WriteString(src.Error)
			}
			b.WriteByte('#')
			b.WriteString(st.Market.SourcesModal.RefreshingID)
			if st.Market.SourcesModal.EditingOfficial {
				b.WriteString("|edit")
			}
			return b.String()
		}, func(_ string) {
			sources := append([]coremarket.SourceStatus(nil), st.Market.Catalog.Sources...)
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
				for _, src := range sources {
					buildSourceRow(lc, st, sig, src, officialSig, cb)
				}
			})
		})
	})
}

func buildSourceRow(
	lc LiveColors,
	st *stateext.HubState,
	sig *HubSignals,
	src coremarket.SourceStatus,
	officialSig *ui.Signal[string],
	cb SourcesModalCallbacks,
) {
	rowID := src.ID
	refreshing := st.Market.SourcesModal.RefreshingID == rowID || st.Market.SourcesModal.RefreshingID == "__all__"
	swSig := ui.NewSignal(src.Enabled)

	ui.Column().Key("market-source-row-"+rowID).Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space6), s.BorderWidth(1), lc.CardBox(),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Text(src.Name).Style(
					s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)),
					s.TextColor(lc.Ink), s.SingleLine(true), s.Ellipsis("…"),
				)
				if src.Builtin {
					display.Badge(display.BadgeSpec{
						Key:      "market-src-badge-" + rowID,
						Text:     locales.ExtMarketSourcesOfficialBadge,
						Tone:     display.BadgeInfo,
						FontSize: theme.FontCaption,
					})
				} else {
					display.Badge(display.BadgeSpec{
						Key:      "market-src-badge-" + rowID,
						Text:     locales.ExtMarketSourcesThirdPartyBadge,
						Tone:     display.BadgeNeutral,
						Outlined: true,
						FontSize: theme.FontCaption,
					})
				}
				cnt := src.EntryCount
				if src.Enabled {
					ui.Text(func() string { return locales.ExtMarketSourcesEntryCount(cnt) }).Style(
						s.FontSize(theme.FontCaption), s.TextColor(lc.InkFaint), s.SingleLine(true),
					)
				}
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
				if src.Builtin && cb.OnSetOfficialURL != nil {
					action.Button(action.ButtonSpec{
						Key:   "market-src-mirror-toggle",
						Label: locales.ExtMarketSourcesMirrorEdit,
						Tone:  action.ToneGhost,
						Size:  action.SizeSM,
						OnClick: func() {
							st.Market.SourcesModal.EditingOfficial = !st.Market.SourcesModal.EditingOfficial
							sig.SyncFromState()
						},
					})
				}
				srcName := src.Name
				if cb.OnRefresh != nil && src.Enabled {
					action.IconButton(action.IconSpec{
						Key:      "market-src-refresh-" + rowID,
						Icon:     icons.RefreshCw,
						Label:    func() string { return locales.ExtMarketSourcesRefresh() + " " + srcName },
						Tooltip:  locales.ExtMarketSourcesRefresh,
						Size:     theme.HeightSM,
						IconSize: 13.5,
						Tone:     action.IconToneMuted,
						Disabled: func() bool { return refreshing },
						OnClick:  func() { cb.OnRefresh(rowID) },
					})
				}
				if !src.Builtin && cb.OnRemove != nil {
					action.IconButton(action.IconSpec{
						Key:      "market-src-remove-" + rowID,
						Icon:     icons.Trash2,
						Label:    func() string { return locales.ExtMarketSourcesRemove() + " " + srcName },
						Tooltip:  locales.ExtMarketSourcesRemove,
						Size:     theme.HeightSM,
						IconSize: 13.5,
						Tone:     action.IconToneDangerHover,
						OnClick:  func() { cb.OnRemove(rowID) },
					})
				}
				if cb.OnToggle != nil {
					form.Switch("market-src-sw-"+rowID, src.Name, swSig, func(next bool) {
						cb.OnToggle(rowID, next)
					})
				}
			})
		})

		ui.Text(src.URL).Style(
			s.Font("monospace"), s.FontSize(theme.FontCaption),
			s.TextColor(lc.InkFaint), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill),
		)
		if errText := strings.TrimSpace(src.Error); errText != "" && src.Enabled {
			ui.Text(errText).Style(
				s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(lc.Danger), s.MaxLines(2),
			)
		}
		if src.Builtin && st.Market.SourcesModal.EditingOfficial && cb.OnSetOfficialURL != nil {
			buildOfficialMirrorEditor(st, officialSig, refreshing, cb.OnSetOfficialURL)
		}
	})
}

func buildOfficialMirrorEditor(
	st *stateext.HubState,
	officialSig *ui.Signal[string],
	busy bool,
	onSet func(rawURL string),
) {
	ui.Column().Key("market-official-mirror-ed").Style(
		s.Width(s.Fill), s.Padding(theme.Space6, 0, 0, 0), s.Gap(theme.Space6),
	).Children(func() {
		form.TextField(form.TextFieldSpec{
			BoxKey:      "market-official-mirror-box",
			InputKey:    "market-official-mirror-input",
			Value:       officialSig,
			Placeholder: locales.ExtMarketSourcesMirrorPlaceholder,
			Height:      theme.HeightCompact,
			Clearable:   true,
			OnChange: func(v string) {
				st.Market.SourcesModal.OfficialURLDraft = v
			},
			OnSubmit: func() {
				if !busy {
					onSet(strings.TrimSpace(officialSig.Peek()))
				}
			},
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space6)).Children(func() {
			action.Button(action.ButtonSpec{
				Key:      "market-official-mirror-reset",
				Label:    locales.ExtMarketSourcesMirrorReset,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				Disabled: func() bool { return busy },
				OnClick: func() {
					st.Market.SourcesModal.OfficialURLDraft = ""
					onSet("")
				},
			})
			action.Button(action.ButtonSpec{
				Key:      "market-official-mirror-save",
				Label:    locales.ExtMarketSourcesMirrorSave,
				Tone:     action.TonePrimary,
				Size:     action.SizeSM,
				Disabled: func() bool { return busy },
				OnClick:  func() { onSet(strings.TrimSpace(officialSig.Peek())) },
			})
		})
	})
}
