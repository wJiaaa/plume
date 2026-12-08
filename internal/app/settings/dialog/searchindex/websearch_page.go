// websearch_page.go 渲染「设置 › 网页搜索」页面壳层：
// 简洁页头、当前生效路由状态条（含多 Key 歧义一键选源与缺密钥提醒）、两段式分组区块与底部隐私说明。
package searchindex

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/theme"
)

// BuildWebSearchPage 渲染「设置 › 网页搜索」主体页面。
func BuildWebSearchPage(p theme.Palette, st *WebSearchState, host WebSearchHost) {
	if st == nil {
		return
	}
	c := ui.Current()
	ensureWebSearchLoaded(st, host)
	st.ensureSignals()
	ui.OnCleanup(func() {
		st.cancelSavedTimer()
	})
	ui.Watch(st.focusSig.Get, func(cur, _ string) {
		st.FocusField = cur
	})

	locale := c.Locale()
	en := isEnglishLocale(locale)
	lbl := host.Labels.ResolveForLocale(locale)
	ic := host.Icons.Resolve()
	reduced := host.Reduced || p.Reduced

	var keyedSpecs, keylessSpecs []providerMeta
	for _, spec := range allProviderSpecs {
		if spec.NeedsKey {
			keyedSpecs = append(keyedSpecs, spec)
		} else {
			keylessSpecs = append(keylessSpecs, spec)
		}
	}

	ui.Column().Key("websearch-settings-page").Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
		ui.Column().Key("websearch-header").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
			ui.Text(lbl.WebTitle).Style(s.FontSize(theme.FontH2), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(p.Ink))
			ui.Text(lbl.WebSubtitle).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
		})

		ui.DynamicOn(st.rev.Get, func(_ uint64) {
			ensureWebSearchLoaded(st, host)
			routing := resolveWebSearchRouting(st.View, en)
			buildWebSearchStatus(p, st, host, routing, en, lbl, ic)
			if st.LoadError != "" {
				feedback.Banner(p, feedback.BannerSpec{
					Key:    "websearch-load-error",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Detail: st.LoadError,
				})
			}
			if st.ActionError != "" {
				feedback.Banner(p, feedback.BannerSpec{
					Key:    "websearch-action-error",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Detail: st.ActionError,
				})
			}
		})

		buildWebSearchSection(p, "websearch-group-keyed", lbl.KeyedGroupTitle, func() {
			for _, spec := range keyedSpecs {
				buildProviderRow(p, st, host, spec, en, reduced, lbl, ic)
			}
		})

		buildWebSearchSection(p, "websearch-group-keyless", lbl.KeylessGroupTitle, func() {
			for _, spec := range keylessSpecs {
				buildProviderRow(p, st, host, spec, en, reduced, lbl, ic)
			}
		})

		ui.Row().Key("websearch-trust-note").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space6), s.Padding(0, theme.Space2)).Children(func() {
			ui.Icon(ic.Info).Style(s.Width(13), s.Height(13), s.TextColor(p.InkFaint), s.Margin(2, 0, 0, 0), s.NoShrink(true))
			ui.Text(lbl.TrustNote).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkFaint), s.Grow(1), s.MinWidth(0))
		})
	})
}

func buildWebSearchSection(p theme.Palette, key, title string, rows func()) {
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Text(title).Style(s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.InkMuted), s.Padding(0, theme.Space2))
		ui.Column().Style(s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Gap(1), s.Overflow(s.Clip)).Dividers(s.Rule{Width: 1, Color: p.LineSoft}).Children(rows)
	})
}

func syncExpandedKeyFromFocus(st *WebSearchState) {
	if rest, ok := strings.CutPrefix(st.FocusField, "key-"); ok && rest != "" {
		kid := websearch.KeyID(rest)
		if websearch.IsValidKeyID(kid) {
			st.ExpandedKey = kid
		}
	}
}

func buildWebSearchStatus(
	p theme.Palette,
	st *WebSearchState,
	host WebSearchHost,
	routing webSearchRouting,
	en bool,
	lbl Labels,
	ic Icons,
) {
	if routing.isAmbiguous {
		buildWarningNotice(p, "websearch-ambiguous-banner", ic.Alert, lbl.AmbiguousTitle, lbl.AmbiguousDetail(routing.configuredNames), func() {
			for _, kid := range routing.configuredKeys {
				id := string(kid)
				name := providerDisplayNameLocale(id, en)
				action.Button(p, action.ButtonSpec{
					Key:   "websearch-quick-pick-" + id,
					Label: lbl.QuickUseProvider(name),
					Tone:  action.ToneCard,
					Size:  action.SizeSM,
					OnClick: func() {
						_ = SetSearchProvider(st, host, id) // 错误写入 st.ActionError 横幅。
					},
				})
			}
		})
		return
	}

	if routing.pinnedMissingKey {
		name := providerDisplayNameLocale(routing.effectiveID, en)
		keyID := routing.pinnedKeyID
		buildWarningNotice(p, "websearch-missing-key-banner", ic.Alert, lbl.MissingKeyTitle(name), lbl.MissingKeyDetail, func() {
			ui.Show(func() bool { return st.expandedSig.Get() != keyID }, func() {
				action.Button(p, action.ButtonSpec{
					Key:   "websearch-fill-missing-key",
					Label: lbl.FillKeyAction,
					Tone:  action.TonePrimary,
					Size:  action.SizeSM,
					OnClick: func() {
						st.setExpanded(keyID)
						st.setFocus("key-" + string(keyID))
					},
				})
			})
			action.Button(p, action.ButtonSpec{
				Key:   "websearch-missing-reset-auto",
				Label: lbl.ResetAutoAction,
				Tone:  action.ToneCard,
				Size:  action.SizeSM,
				OnClick: func() {
					_ = SetSearchProvider(st, host, "") // 错误写入 st.ActionError 横幅。
				},
			})
		})
		return
	}

	modeTag := lbl.ModePinnedTag
	if routing.isAuto {
		if len(routing.configuredKeys) == 0 {
			modeTag = lbl.ModeAutoFallbackTag
		} else {
			modeTag = lbl.ModeAutoTag
		}
	}
	activeName := providerDisplayNameLocale(routing.effectiveID, en)

	ui.Row().Key("websearch-status-bar").Style(s.Width(s.Fill), s.Wrap(true), s.Padding(theme.Space12, theme.Space16), s.GapX(theme.Space12), s.GapY(theme.Space8), s.Align(s.Center), s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft)).Children(func() {
		ui.Row().Style(s.Grow(1), s.Basis(200), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Wrap(true), s.Align(s.Center), s.GapX(theme.Space8), s.GapY(theme.Space4)).Children(func() {
			feedback.StatusDot(7, p.Ok, false)
			ui.Text(lbl.ActiveProviderLabel).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.SingleLine(true))
			ui.Text(activeName).Style(s.FontSize(theme.FontBody), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink), s.SingleLine(true))
			display.Badge(p, display.BadgeSpec{
				Text:     modeTag,
				Tone:     display.BadgeNeutral,
				FontSize: theme.FontMicro,
			})
		})
		if !routing.isAuto {
			action.Button(p, action.ButtonSpec{
				Key:   "websearch-reset-auto",
				Label: lbl.ResetAutoAction,
				Tone:  action.ToneGhost,
				Size:  action.SizeSM,
				OnClick: func() {
					_ = SetSearchProvider(st, host, "") // 错误写入 st.ActionError 横幅。
				},
			})
		}
	})
}

func buildWarningNotice(p theme.Palette, key string, icon *ui.SVG, title, detail string, actions func()) {
	bg := p.Warning.Alpha(theme.Lerp(0.08, 0.14, p.DarkMix))
	border := p.Warning.Alpha(theme.Lerp(0.26, 0.36, p.DarkMix))
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space10), s.Radius(p.RCard), s.Background(bg), s.BorderWidth(1), s.BorderColor(border)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space8)).Children(func() {
			ui.Icon(icon).Style(s.Width(15), s.Height(15), s.TextColor(p.Warning), s.Margin(2, 0, 0, 0), s.NoShrink(true))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(title).Style(s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink))
				if detail != "" {
					ui.Text(detail).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
				}
			})
		})
		if actions != nil {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6), s.Padding(0, 0, 0, 23), s.Align(s.Center)).Children(actions)
		}
	})
}
