// websearch_page.go 渲染「设置 › 网页搜索」页面壳层：
// 简洁页头、错误提示与两段式搜索源单选区块。
package searchindex

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildWebSearchPage 渲染「设置 › 网页搜索」主体页面。
func BuildWebSearchPage(st *WebSearchState, host WebSearchHost) {
	if st == nil {
		return
	}
	ensureWebSearchLoaded(st, host)
	st.ensureSignals()
	ui.OnCleanup(func() {
		st.cancelSavedTimer()
	})
	ui.Watch(st.focusSig.Get, func(cur, _ string) {
		st.FocusField = cur
	})

	r := theme.Reader()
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

	ui.Column().Key("websearch-settings-page").Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
		table.PageHeader(table.PageHeaderSpec{
			Key:      "websearch-header",
			Icon:     icons.Globe,
			Title:    locales.SidxWebTitle,
			Subtitle: locales.SidxWebSubtitle,
		})

		ui.DynamicOn(st.rev.Get, func(_ uint64) {
			ensureWebSearchLoaded(st, host)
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

		buildWebSearchSection("websearch-group-keyed", locales.SidxKeyedGroupTitle, func() {
			for i, spec := range keyedSpecs {
				buildProviderRow(st, host, spec, i > 0, reducedFn, ic)
			}
		})

		buildWebSearchSection("websearch-group-keyless", locales.SidxKeylessGroupTitle, func() {
			for i, spec := range keylessSpecs {
				buildProviderRow(st, host, spec, i > 0, reducedFn, ic)
			}
		})
	})
}

func buildWebSearchSection(key string, title func() string, rows func()) {
	r := theme.Reader()
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		buildSectionTitle(r, title)
		ui.Column().Style(
			s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
			table.SectionCardStyle(r),
		).Children(rows)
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

func buildRadioCircle(selected bool, ic Icons) {
	r := theme.Reader()
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	radioBase := s.Of(
		s.Width(18), s.Height(18), s.Radius(9),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	)
	if selected {
		ui.Box().Style(radioBase, s.Background(accent)).Children(func() {
			ui.Icon(ic.CheckBold).Style(s.Width(10), s.Height(10), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.OnAccent })))
		})
		return
	}
	ui.Box().Style(
		radioBase, s.BorderWidth(1.5),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.BorderColor(cur.InkFaint.Alpha(theme.Lerp(0.45, 0.55, cur.DarkMix))),
				s.GroupHover(s.BorderColor(cur.InkFaint)),
			)
		}),
	)
}

func buildKeyRowActions(st *WebSearchState, spec providerMeta, name string, rs providerRowState, ic Icons) {
	r := theme.Reader()
	okCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ok })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	ui.Row().Key("websearch-acts-"+spec.ID).Style(s.Align(s.Center), s.Gap(theme.Space8), s.NoShrink(true)).Children(func() {
		switch {
		case rs.showSaved:
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
				ui.Icon(ic.Check).Style(s.Width(12), s.Height(12), s.TextColor(okCol), s.NoShrink(true))
				ui.Text(locales.SidxKeySavedStatus).Style(s.FontSize(theme.FontLabel), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(okCol), s.SingleLine(true))
			})
		case rs.hasKey:
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
				ui.Icon(ic.Check).Style(s.Width(12), s.Height(12), s.TextColor(okCol), s.NoShrink(true))
				ui.Text(locales.SidxKeyConfiguredStatus).Style(s.FontSize(theme.FontLabel), s.TextColor(inkMuted), s.SingleLine(true))
			})
		}

		btnLabel := locales.SidxConfigureKeyAction
		accessLabel := func() string { return locales.SidxConfigureKeyNamed(name) }
		tone := action.ToneOutline
		icon := ic.ChevronDown
		if rs.hasKey {
			btnLabel = locales.SidxManageKeyAction
			accessLabel = func() string { return locales.SidxManageKeyNamed(name) }
			tone = action.ToneGhost
		}
		if rs.expanded {
			btnLabel, tone, icon = locales.SidxCollapseKeyAction, action.ToneSecondary, ic.ChevronUp
		}
		keyID := spec.KeyID
		action.Button(action.ButtonSpec{
			Key:      "websearch-key-toggle-" + spec.ID,
			Label:    btnLabel,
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

func buildSectionTitle(r ui.Reader[theme.Palette], title func() string) {
	ui.Text(title).Style(
		s.FontSize(theme.FontLabel),
		s.FontWeight(s.Weight(theme.WeightMedium)),
		s.LetterSpacing(0.32),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		s.Padding(0, theme.Space4),
	)
}
