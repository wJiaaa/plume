// websearch_page.go 渲染「设置 › 网页搜索」页面壳层：
// 简洁页头、当前生效路由状态条（含多 Key 歧义一键选源与缺密钥提醒）、两段式分组区块与底部隐私说明。
package searchindex

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/theme"
)

// BuildWebSearchPage 渲染「设置 › 网页搜索」主体页面。
func BuildWebSearchPage(c *ui.Context, p theme.Palette, st *WebSearchState, host WebSearchHost) {
	if st == nil {
		return
	}
	ensureWebSearchLoaded(st, host)
	syncExpandedKeyFromFocus(st)

	locale := c.Locale()
	en := isEnglishLocale(locale)
	lbl := host.Labels.ResolveForLocale(locale)
	ic := host.Icons.Resolve()
	reduced := host.Reduced || p.Reduced
	routing := resolveWebSearchRouting(st.View, en)

	var keyedSpecs, keylessSpecs []providerMeta
	for _, spec := range allProviderSpecs {
		if spec.NeedsKey {
			keyedSpecs = append(keyedSpecs, spec)
		} else {
			keylessSpecs = append(keylessSpecs, spec)
		}
	}

	ui.Column(c.Key("websearch-settings-page")).FillWidth().Gap(theme.Space20).Children(func() {
		ui.Column(c.Key("websearch-header")).FillWidth().Gap(theme.Space4).Children(func() {
			ui.Text(c, lbl.WebTitle).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, lbl.WebSubtitle).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
		})

		buildWebSearchStatus(c, p, st, host, routing, en, lbl, ic)

		if st.LoadError != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "websearch-load-error",
				Tone:   feedback.BannerDanger,
				Icon:   ic.Alert,
				Detail: st.LoadError,
			})
		}
		if st.ActionError != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "websearch-action-error",
				Tone:   feedback.BannerDanger,
				Icon:   ic.Alert,
				Detail: st.ActionError,
			})
		}

		buildWebSearchSection(c, p, "websearch-group-keyed", lbl.KeyedGroupTitle, func() {
			for _, spec := range keyedSpecs {
				buildProviderRow(c, p, st, host, spec, routing, en, reduced, lbl, ic)
			}
		})

		buildWebSearchSection(c, p, "websearch-group-keyless", lbl.KeylessGroupTitle, func() {
			for _, spec := range keylessSpecs {
				buildProviderRow(c, p, st, host, spec, routing, en, reduced, lbl, ic)
			}
		})

		ui.Row(c.Key("websearch-trust-note")).FillWidth().AlignItems(ui.Start).Gap(theme.Space6).Padding(0, theme.Space2).Children(func() {
			ui.Icon(c, ic.Info).Size(13, 13).TextColor(p.InkFaint).Margin(2, 0, 0, 0).Shrink(0)
			ui.Text(c, lbl.TrustNote).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkFaint).Grow(1).MinWidth(0)
		})
	})
}

func buildWebSearchSection(c *ui.Context, p theme.Palette, key, title string, rows func()) {
	ui.Column(c.Key(key)).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.InkMuted).Padding(0, theme.Space2)
		ui.Column(c).FillWidth().Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).
			Dividers(1, p.LineSoft).Gap(1).Clip().Children(rows)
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
	c *ui.Context,
	p theme.Palette,
	st *WebSearchState,
	host WebSearchHost,
	routing webSearchRouting,
	en bool,
	lbl Labels,
	ic Icons,
) {
	if routing.isAmbiguous {
		buildWarningNotice(c, p, "websearch-ambiguous-banner", ic.Alert, lbl.AmbiguousTitle, lbl.AmbiguousDetail(routing.configuredNames), func() {
			for _, kid := range routing.configuredKeys {
				id := string(kid)
				name := providerDisplayNameLocale(id, en)
				action.Button(c, p, action.ButtonSpec{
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
		buildWarningNotice(c, p, "websearch-missing-key-banner", ic.Alert, lbl.MissingKeyTitle(name), lbl.MissingKeyDetail, func() {
			if st.ExpandedKey != keyID {
				action.Button(c, p, action.ButtonSpec{
					Key:   "websearch-fill-missing-key",
					Label: lbl.FillKeyAction,
					Tone:  action.TonePrimary,
					Size:  action.SizeSM,
					OnClick: func() {
						st.ExpandedKey = keyID
						st.FocusField = "key-" + string(keyID)
					},
				})
			}
			action.Button(c, p, action.ButtonSpec{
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

	ui.Row(c.Key("websearch-status-bar")).FillWidth().Wrap().Padding(theme.Space12, theme.Space16).
		GapX(theme.Space12).GapY(theme.Space8).AlignItems(ui.Center).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Children(func() {
		ui.Row(c).Grow(1).Basis(200).MinWidth(0).MaxWidthPercent(100).Wrap().AlignItems(ui.Center).GapX(theme.Space8).GapY(theme.Space4).Children(func() {
			feedback.StatusDot(c, 7, p.Ok, false)
			ui.Text(c, lbl.ActiveProviderLabel).FontSize(theme.FontCaption).TextColor(p.InkMuted).SingleLine()
			ui.Text(c, activeName).FontSize(theme.FontBody).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
			display.Badge(c, p, display.BadgeSpec{
				Text:     modeTag,
				Tone:     display.BadgeNeutral,
				FontSize: theme.FontMicro,
			})
		})
		if !routing.isAuto {
			action.Button(c, p, action.ButtonSpec{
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

func buildWarningNotice(c *ui.Context, p theme.Palette, key string, icon *ui.SVG, title, detail string, actions func()) {
	bg := p.Warning.Alpha(theme.Lerp(0.08, 0.14, p.DarkMix))
	border := p.Warning.Alpha(theme.Lerp(0.26, 0.36, p.DarkMix))
	ui.Column(c.Key(key)).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space10).
		Radius(p.RCard).Background(bg).Border(1, border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(theme.Space8).Children(func() {
			ui.Icon(c, icon).Size(15, 15).TextColor(p.Warning).Margin(2, 0, 0, 0).Shrink(0)
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				if detail != "" {
					ui.Text(c, detail).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
				}
			})
		})
		if actions != nil {
			ui.Row(c).FillWidth().Wrap().Gap(theme.Space6).Padding(0, 0, 0, 23).AlignItems(ui.Center).Children(actions)
		}
	})
}
