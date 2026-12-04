// websearch_page.go 渲染「设置 › 网页搜索」页面主体：
// 精确 6 大搜索源卡片、点击选源/再点取消选源回自动模式、多 Key 自动模式歧义提醒 Banner、
// 4 个需 Key 源的脱敏掩码显示 + FocusBind 真失焦输入保存与显式清除按钮。
package searchindex

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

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
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	configuredNames := make([]string, 0, len(websearch.KeyIDs))
	for _, id := range websearch.KeyIDs {
		if st.View.Keys[id] {
			configuredNames = append(configuredNames, providerDisplayName(string(id)))
		}
	}
	isAutoMode := strings.TrimSpace(st.View.Provider) == ""
	isAmbiguous := isAutoMode && len(configuredNames) > 1

	ui.Column(c.Key("websearch-settings-page")).FillWidth().Gap(theme.Space16).Children(func() {
		ui.Column(c).FillWidth().Gap(theme.Space4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				ui.Icon(c, ic.Globe).Size(17, 17).TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, lbl.WebTitle).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				if isAutoMode {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.ModeAutoBadge, Tone: display.BadgeInfo})
				} else {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.ModePinnedBadge(providerDisplayName(st.View.Provider)), Tone: display.BadgeSuccess, Dot: true})
				}
			})
			ui.Text(c, lbl.WebSubtitle).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
		})

		// 多 Key 且处于自动模式时顶部高亮提醒 Banner（与 SEARCH_PROVIDER_AMBIGUOUS 一致）
		if isAmbiguous {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "websearch-ambiguous-banner",
				Tone:   feedback.BannerWarning,
				Icon:   ic.Alert,
				Title:  lbl.AmbiguousTitle,
				Detail: lbl.AmbiguousDetail(configuredNames),
			})
		} else {
			modeDetail := lbl.ModeAutoDetail
			if !isAutoMode {
				modeDetail = lbl.ModePinnedDetail(providerDisplayName(st.View.Provider))
			}
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "websearch-mode-banner",
				Tone:   feedback.BannerInfo,
				Icon:   ic.Globe,
				Detail: modeDetail,
			})
		}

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

		// 精确 6 大搜索源卡片（按 websearch.ProviderIDs 规范顺序）
		ui.Column(c.Key("websearch-provider-list")).FillWidth().Gap(theme.Space10).Children(func() {
			for _, spec := range allProviderSpecs {
				buildProviderCard(c, p, st, host, spec, lbl, ic)
			}
		})
	})
}

func buildProviderCard(
	c *ui.Context,
	p theme.Palette,
	st *WebSearchState,
	host WebSearchHost,
	spec providerMeta,
	lbl Labels,
	ic Icons,
) {
	selected := st.View.Provider == spec.ID
	hasKey := spec.NeedsKey && st.View.Keys[spec.KeyID]

	borderCol := p.LineSoft
	cardBg := p.Card
	if selected {
		borderCol = p.Accent
		cardBg = p.AccentDim.Alpha(theme.Lerp(0.32, 0.42, p.DarkMix))
	}

	ui.Column(c.Key("websearch-card-"+spec.ID)).FillWidth().Radius(p.RCard).Background(cardBg).
		Border(1, borderCol).Clip().Children(func() {
		// 上半区：独立可点击选源按钮（点击设为默认，再次点击取消选择回自动模式）
		headerBtn := ui.ButtonBase(c.Key("websearch-select-"+spec.ID)).FillWidth().
			Padding(theme.Space12, theme.Space16).Cursor(ui.CursorPointer).Label(spec.Name)
		hBg := ui.Transparent
		if headerBtn.Hovered() {
			hBg = p.CardHover.Alpha(0.55)
		}
		p.Hover(headerBtn.Background(hBg))
		headerBtn.OnClick(func() {
			_ = ToggleSearchProvider(st, host, spec.ID) // 错误写入 st.ActionError 横幅。
		})
		headerBtn.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
						ui.Text(c, spec.Name).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
						ui.Text(c, spec.ID).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint)
						if selected {
							display.Badge(c, p, display.BadgeSpec{Text: lbl.SelectedBadge, Tone: display.BadgeInfo, Dot: true})
						}
						if spec.NeedsKey {
							if hasKey {
								display.Badge(c, p, display.BadgeSpec{Text: lbl.KeyConfiguredBadge, Tone: display.BadgeSuccess, Dot: true})
							} else {
								display.Badge(c, p, display.BadgeSpec{Text: lbl.KeyNotConfiguredBadge, Tone: display.BadgeNeutral})
							}
						} else if spec.KeylessMode == websearch.KeylessDefault {
							display.Badge(c, p, display.BadgeSpec{Text: lbl.KeylessDefaultBadge, Tone: display.BadgeSuccess})
						} else {
							display.Badge(c, p, display.BadgeSpec{Text: lbl.KeylessOptionalBadge, Tone: display.BadgeNeutral})
						}
					})
					ui.Text(c, spec.Description).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
				})

				hintText := lbl.ClickToSelectHint
				hintCol := p.InkFaint
				if selected {
					hintText = lbl.ClickToUnselectHint
					hintCol = p.Accent
				}
				ui.Text(c, hintText).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(hintCol).SingleLine().Shrink(0)
			})
		})

		if spec.NeedsKey {
			buildProviderKeyBar(c, p, st, host, spec, hasKey, lbl, ic)
		}
	})
}

func buildProviderKeyBar(
	c *ui.Context,
	p theme.Palette,
	st *WebSearchState,
	host WebSearchHost,
	spec providerMeta,
	hasKey bool,
	lbl Labels,
	ic Icons,
) {
	keyID := spec.KeyID
	focusVal := "key-" + string(keyID)
	handle := st.KeyHandles[keyID]
	draft := st.DraftKeys[keyID]

	ui.Column(c.Key("websearch-keybar-"+spec.ID)).FillWidth().Padding(theme.Space10, theme.Space16).Gap(theme.Space8).
		BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Icon(c, ic.Lock).Size(12.5, 12.5).TextColor(p.InkFaint).Shrink(0)
				if hasKey {
					ui.Text(c, lbl.MaskedKeyToken).Font("monospace").FontSize(theme.FontCaption).TextColor(p.InkMuted)
				} else {
					ui.Text(c, lbl.KeyNotConfiguredBadge).FontSize(theme.FontLabel).TextColor(p.InkFaint)
				}
			})
			ui.Spacer(c)
			if signup := websearch.SignupURLs[keyID]; signup != "" && host.OnOpenURL != nil {
				action.Button(c, p, action.ButtonSpec{
					Key:   "websearch-signup-" + spec.ID,
					Label: lbl.GetKeyAction,
					Icon:  ic.ExternalLink,
					Tone:  action.ToneGhost,
					Size:  action.SizeXS,
					OnClick: func() {
						host.OnOpenURL(signup)
					},
				})
			}
		})

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			box := ui.Row(c.Key("websearch-keybox-"+spec.ID)).Grow(1).MinWidth(0).Height(theme.HeightDefault).
				Padding(0, theme.Space10).Gap(theme.Space6).Radius(p.RBtn).Background(p.Input).AlignItems(ui.Center)
			focused := handle.Focused(c)
			p.HoverWith(box.Border(1, fieldBorder(p, focused, box.Hovered())), motion.FieldFocus())
			box.Children(func() {
				ph := lbl.EmptyKeyPlaceholder
				if hasKey {
					ph = lbl.MaskedKeyPlaceholder
				}
				in := ui.TextInputBase(c.Key("websearch-keyin-"+spec.ID), &draft).
					Bind(handle).
					FocusBind(&st.FocusField, focusVal).
					Label(spec.Name + " API Key").
					Placeholder(ph).PlaceholderColor(p.InkFaint).
					Font("monospace").FontSize(theme.FontSmall).TextColor(p.Ink).Grow(1).MinWidth(0).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				if !st.ShowPlain[keyID] {
					in.Password()
				}
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						st.FocusField = ""
						return true
					}
					if k.Mods == 0 && k.Key == ui.KeyEnter {
						st.DraftKeys[keyID] = draft
						_ = SaveProviderKey(st, host, keyID) // 错误写入 st.ActionError 横幅。
						return true
					}
					return false
				})
				if in.Changed() {
					st.DraftKeys[keyID] = draft
					st.ActionError = ""
				}
				action.IconButton(c, p, action.IconSpec{
					Key:      "websearch-eye-" + spec.ID,
					Icon:     ic.Eye,
					Label:    "切换显示 " + spec.Name + " 输入内容",
					Size:     20,
					IconSize: 12,
					Tone:     action.IconToneMuted,
					OnClick: func() {
						st.ShowPlain[keyID] = !st.ShowPlain[keyID]
					},
				})
			})

			buildCompactActionBtn(c, p, "websearch-save-"+spec.ID, lbl.SaveKeyAction, lbl.SaveKeyNamed(spec.Name),
				action.TonePrimary, strings.TrimSpace(st.DraftKeys[keyID]) == "", func() {
					_ = SaveProviderKey(st, host, keyID) // 错误写入 st.ActionError 横幅。
				})
			if hasKey {
				buildCompactActionBtn(c, p, "websearch-clear-"+spec.ID, lbl.ClearKeyAction, lbl.ClearKeyNamed(spec.Name),
					action.ToneDangerOutline, false, func() {
						_ = ClearProviderKey(st, host, keyID) // 错误写入 st.ActionError 横幅。
					})
			}
		})
	})
}
