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
func BuildWebSearchPage(st *WebSearchState, host WebSearchHost) {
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

	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ic := host.Icons.Resolve()
	reducedFn := func() bool { return host.Reduced || theme.ReducedOf(r)() }

	var keyedSpecs, keylessSpecs []providerMeta
	for _, spec := range allProviderSpecs {
		if spec.NeedsKey {
			keyedSpecs = append(keyedSpecs, spec)
		} else {
			keylessSpecs = append(keylessSpecs, spec)
		}
	}

	ui.DynamicOn(c.Locale, func(locale string) {
		en := isEnglishLocale(locale)
		lbl := host.Labels.ResolveForLocale(locale)
		ui.Column().Key("websearch-settings-page").Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
			ui.Column().Key("websearch-header").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
				ui.Text(lbl.WebTitle).Style(s.FontSize(theme.FontH2), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(ink))
				ui.Text(lbl.WebSubtitle).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(inkMuted))
			})

			ui.DynamicOn(st.rev.Get, func(_ uint64) {
				ensureWebSearchLoaded(st, host)
				routing := resolveWebSearchRouting(st.View, en)
				buildWebSearchStatus(st, host, routing, en, lbl, ic)
				if st.LoadError != "" {
					feedback.Banner(feedback.BannerSpec{
						Key:    "websearch-load-error",
						Tone:   feedback.BannerDanger,
						Icon:   ic.Alert,
						Detail: func() string { return st.LoadError },
					})
				}
				if st.ActionError != "" {
					feedback.Banner(feedback.BannerSpec{
						Key:    "websearch-action-error",
						Tone:   feedback.BannerDanger,
						Icon:   ic.Alert,
						Detail: func() string { return st.ActionError },
					})
				}
			})

			buildWebSearchSection("websearch-group-keyed", lbl.KeyedGroupTitle, func() {
				for _, spec := range keyedSpecs {
					buildProviderRow(st, host, spec, en, reducedFn, lbl, ic)
				}
			})

			buildWebSearchSection("websearch-group-keyless", lbl.KeylessGroupTitle, func() {
				for _, spec := range keylessSpecs {
					buildProviderRow(st, host, spec, en, reducedFn, lbl, ic)
				}
			})

			ui.Row().Key("websearch-trust-note").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space6), s.Padding(0, theme.Space2)).Children(func() {
				ui.Icon(ic.Info).Style(s.Width(13), s.Height(13), s.TextColor(inkFaint), s.Margin(2, 0, 0, 0), s.NoShrink(true))
				ui.Text(lbl.TrustNote).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(inkFaint), s.Grow(1), s.MinWidth(0))
			})
		})
	})
}

func buildWebSearchSection(key, title string, rows func()) {
	r := theme.Reader()
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		buildSectionTitle(r, title)
		ui.Column().Style(
			s.Width(s.Fill), s.BorderWidth(1), s.Gap(1), s.Overflow(s.Clip),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
			}),
		).Dividers(s.Rule{Width: 1, Color: s.Palette.Border}).Children(rows)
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

func buildWebSearchStatus(st *WebSearchState, host WebSearchHost, routing webSearchRouting, en bool, lbl Labels, ic Icons) {
	r := theme.Reader()
	if routing.isAmbiguous {
		buildWarningNotice("websearch-ambiguous-banner", ic.Alert, lbl.AmbiguousTitle, lbl.AmbiguousDetail(routing.configuredNames), func() {
			for _, kid := range routing.configuredKeys {
				id := string(kid)
				name := providerDisplayNameLocale(id, en)
				action.Button(action.ButtonSpec{
					Key:     "websearch-quick-pick-" + id,
					Label:   func() string { return lbl.QuickUseProvider(name) },
					Tone:    action.ToneCard,
					Size:    action.SizeSM,
					OnClick: func() { _ = SetSearchProvider(st, host, id) }, // 错误写入 st.ActionError 横幅。
				})
			}
		})
		return
	}

	if routing.pinnedMissingKey {
		name := providerDisplayNameLocale(routing.effectiveID, en)
		keyID := routing.pinnedKeyID
		buildWarningNotice("websearch-missing-key-banner", ic.Alert, lbl.MissingKeyTitle(name), lbl.MissingKeyDetail, func() {
			ui.Show(func() bool { return st.expandedSig.Get() != keyID }, func() {
				action.Button(action.ButtonSpec{
					Key:   "websearch-fill-missing-key",
					Label: func() string { return lbl.FillKeyAction },
					Tone:  action.TonePrimary,
					Size:  action.SizeSM,
					OnClick: func() {
						st.setExpanded(keyID)
						st.setFocus("key-" + string(keyID))
					},
				})
			})
			action.Button(action.ButtonSpec{
				Key:     "websearch-missing-reset-auto",
				Label:   func() string { return lbl.ResetAutoAction },
				Tone:    action.ToneCard,
				Size:    action.SizeSM,
				OnClick: func() { _ = SetSearchProvider(st, host, "") }, // 错误写入 st.ActionError 横幅。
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

	ui.Row().Key("websearch-status-bar").Style(
		s.Width(s.Fill), s.Wrap(true), s.Padding(theme.Space12, theme.Space16), s.GapX(theme.Space12), s.GapY(theme.Space8), s.Align(s.Center), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.Basis(200), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Wrap(true), s.Align(s.Center), s.GapX(theme.Space8), s.GapY(theme.Space4)).Children(func() {
			buildStatusDot(7, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ok }))
			ui.Text(lbl.ActiveProviderLabel).Style(
				s.FontSize(theme.FontCaption),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				s.SingleLine(true),
			)
			ui.Text(activeName).Style(
				s.FontSize(theme.FontBody),
				s.FontWeight(s.Weight(theme.WeightMedium)),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				s.SingleLine(true),
			)
			display.Badge(display.BadgeSpec{
				Text:     func() string { return modeTag },
				Tone:     display.BadgeNeutral,
				FontSize: theme.FontMicro,
			})
		})
		if !routing.isAuto {
			action.Button(action.ButtonSpec{
				Key:     "websearch-reset-auto",
				Label:   func() string { return lbl.ResetAutoAction },
				Tone:    action.ToneGhost,
				Size:    action.SizeSM,
				OnClick: func() { _ = SetSearchProvider(st, host, "") }, // 错误写入 st.ActionError 横幅。
			})
		}
	})
}

func buildWarningNotice(key string, icon *ui.SVG, title, detail string, actions func()) {
	r := theme.Reader()
	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space10), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			bg := cur.Warning.Alpha(theme.Lerp(0.08, 0.14, cur.DarkMix))
			border := cur.Warning.Alpha(theme.Lerp(0.26, 0.36, cur.DarkMix))
			return s.Of(s.Radius(cur.RCard), s.Background(bg), s.BorderColor(border))
		}),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space8)).Children(func() {
			ui.Icon(icon).Style(s.Width(15), s.Height(15), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })), s.Margin(2, 0, 0, 0), s.NoShrink(true))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(title).Style(
					s.FontSize(theme.FontSmall),
					s.FontWeight(s.Weight(theme.WeightMedium)),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
				if detail != "" {
					ui.Text(detail).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })))
				}
			})
		})
		if actions != nil {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6), s.Padding(0, 0, 0, 23), s.Align(s.Center)).Children(actions)
		}
	})
}

func buildRadioCircle(selected, autoActive bool, hovered *ui.Signal[bool], ic Icons) {
	r := theme.Reader()
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	radioBase := s.Of(
		s.Width(18), s.Height(18), s.Radius(9),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	)
	switch {
	case selected:
		ui.Box().Style(radioBase, s.Background(accent)).Children(func() {
			ui.Icon(ic.CheckBold).Style(s.Width(10), s.Height(10), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.OnAccent })))
		})
	case autoActive:
		ui.Box().Style(
			radioBase,
			s.BorderWidth(1.5),
			s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent.Alpha(0.65) })),
		).Children(func() {
			buildStatusDot(6, accent)
		})
	default:
		ui.Box().Style(
			radioBase, s.BorderWidth(1.5),
			s.BorderColor(func() s.Color {
				cur := r.Get()
				if hovered.Get() {
					return cur.InkFaint
				}
				return cur.Line
			}),
		)
	}
}

func buildKeyRowActions(st *WebSearchState, spec providerMeta, name string, rs providerRowState, lbl Labels, ic Icons) {
	r := theme.Reader()
	okCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ok })
	warnCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	ui.Row().Key("websearch-acts-"+spec.ID).Style(s.Align(s.Center), s.Gap(theme.Space8), s.NoShrink(true)).Children(func() {
		switch {
		case rs.showSaved:
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(okCol), s.NoShrink(true))
				ui.Text(lbl.KeySavedStatus).Style(s.FontSize(theme.FontLabel), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(okCol), s.SingleLine(true))
			})
		case rs.hasKey:
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(okCol), s.NoShrink(true))
				ui.Text(lbl.KeyConfiguredStatus).Style(s.FontSize(theme.FontLabel), s.TextColor(inkMuted), s.SingleLine(true))
			})
		case rs.selected:
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(warnCol), s.NoShrink(true))
				ui.Text(lbl.KeyMissingStatus).Style(s.FontSize(theme.FontLabel), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(warnCol), s.SingleLine(true))
			})
		}

		btnLabel := lbl.ConfigureKeyAction
		accessLabel := lbl.ConfigureKeyNamed(name)
		tone := action.ToneOutline
		icon := ic.ChevronDown
		if rs.hasKey {
			btnLabel, accessLabel, tone = lbl.ManageKeyAction, lbl.ManageKeyNamed(name), action.ToneGhost
		}
		if rs.expanded {
			btnLabel, tone, icon = lbl.CollapseKeyAction, action.ToneSecondary, ic.ChevronUp
		}
		keyID := spec.KeyID
		action.Button(action.ButtonSpec{
			Key:      "websearch-key-toggle-" + spec.ID,
			Label:    func() string { return btnLabel },
			Icon:     icon,
			IconSize: 11,
			Tone:     tone,
			Size:     action.SizeSM,
			OnClick: func() {
				if st.ExpandedKey == keyID {
					st.setExpanded("")
					if st.FocusField == "key-"+string(keyID) {
						st.setFocus("")
					}
				} else {
					st.setExpanded(keyID)
					st.setFocus("key-" + string(keyID))
				}
			},
		}).Label(accessLabel).Expanded(rs.expanded)
	})
}
