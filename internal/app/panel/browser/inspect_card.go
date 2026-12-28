// inspect_card.go 实现浏览器视口底部居中悬浮控制胶囊：
// Agent 独占操作期间的极简红色「停止」胶囊，以及元素检视提示条与已捕获元素单行摘要浮囊（零杂乱 outerHTML）。
package browser

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type browserBottomDockKey struct {
	locked        bool
	inspectActive bool
	hasCard       bool
	cardTabID     string
	cardSelector  string
	cardTag       string
	cardDims      string
}

func (st *browserPanelState) buildBottomActionDock(stateMemo *ui.Memo[*browserPanelSnap]) {
	r := st.r
	dockMemo := ui.NewMemo(func() browserBottomDockKey {
		snap := stateMemo.Get()
		locked := snap.activeTabLock.Locked || (snap.activeTab == nil && snap.agentLock.Locked)
		_ = st.inspectRev.Get()
		if locked {
			return browserBottomDockKey{locked: true}
		}
		card := snap.inspect
		dk := browserBottomDockKey{
			inspectActive: snap.inspectActive,
			hasCard:       card != nil,
		}
		if card != nil {
			dk.cardTabID = card.TabID
			dk.cardSelector = card.Selector
			dk.cardTag = card.Tag
			dk.cardDims = panelFormatInspectDimensions(card.Styles)
		}
		return dk
	})

	ui.DynamicOn(dockMemo.Get, func(dk browserBottomDockKey) {
		if !dk.locked && !dk.inspectActive && !dk.hasCard {
			return
		}
		ui.Row().Key(st.kp+"-bottom-dock").Style(
			s.Width(s.Fill), s.NoShrink(true),
			s.Justify(s.Center), s.Align(s.Center),
			s.Padding(theme.Space8, theme.Space12, theme.Space16, theme.Space12),
			s.Background(s.Palette.Background),
		).Children(func() {
			if dk.locked {
				pillWrap := ui.Box().Key(st.kp + "-agent-stop-wrap").Style(
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RPill), theme.DialogShadowAttr(cur.DarkMix))
					}),
				)
				theme.ApplyMotion(pillWrap, motion.ToastSpec())
				pillWrap.Children(func() {
					action.Button(action.ButtonSpec{
						Key:      st.kp + "-agent-stop",
						Label:    locales.CommonStop,
						Tooltip:  locales.BrowserAgentStopTakeover,
						Icon:     icons.Stop,
						IconSize: 15,
						Tone:     action.ToneDanger,
						Size:     action.SizeLG,
						Pill:     true,
						OnClick:  st.stopTakeover,
					})
				})
				return
			}
			st.buildInspectDockPill(dk.inspectActive, stateMemo.Peek().inspect)
		})
	})
}

func (st *browserPanelState) buildInspectDockPill(active bool, card *InspectCard) {
	r := st.r
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	pillStyle := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(
			s.Radius(cur.RPill), s.Background(cur.Elevated),
			s.BorderWidth(1), s.BorderColor(cur.Line),
			theme.DialogShadowAttr(cur.DarkMix),
		)
	})

	if active {
		pill := ui.Row().Key(st.kp+"-inspect-banner").Style(
			s.Height(34), s.MaxWidth(s.Percent(92)),
			s.Padding(0, theme.Space6, 0, theme.Space12), s.Gap(theme.Space8), s.Align(s.Center), pillStyle,
		)
		theme.ApplyMotion(pill, motion.ToastSpec())
		pill.Children(func() {
			ui.Icon(icons.Telescope).Style(s.Width(13.5), s.Height(13.5), s.TextColor(accent), s.NoShrink(true))
			ui.Text(locales.BrowserInspectActive).Style(
				s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Text),
				s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
			action.IconButton(action.IconSpec{
				Key:        st.kp + "-inspect-cancel",
				Icon:       icons.Close,
				Label:      locales.BrowserInspectCancel,
				Tooltip:    locales.BrowserInspectCancel,
				Size:       24,
				IconSize:   13,
				ShrinkZero: true,
				OnClick: func() {
					off := false
					st.toggleInspect(&off)
				},
			})
		})
		return
	}

	if card == nil {
		return
	}

	dimText := panelFormatInspectDimensions(card.Styles)
	pill := ui.Row().Key(st.kp+"-inspect-card").Style(
		s.Height(36), s.MaxWidth(s.Percent(94)),
		s.Padding(0, theme.Space8, 0, theme.Space12), s.Gap(theme.Space8), s.Align(s.Center), pillStyle,
	)
	theme.ApplyMotion(pill, motion.ToastSpec())
	pill.Children(func() {
		ui.Icon(icons.Telescope).Style(s.Width(13), s.Height(13), s.TextColor(accent), s.NoShrink(true))
		ui.Text(panelFirstNonEmpty(card.Selector, card.Tag)).Style(
			s.Font("monospace"), s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium),
			s.TextColor(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
		)
		if dimText != "" {
			ui.Text(dimText).Style(
				s.Font("monospace"), s.FontSize(theme.FontMicro), s.TextColor(inkFaint), s.NoShrink(true),
			)
		}
		action.Button(action.ButtonSpec{
			Key:      st.kp + "-inspect-send",
			Label:    locales.BrowserInspectSendToAgent,
			Icon:     icons.Send,
			IconSize: 11.5,
			Tone:     action.ToneAccent,
			Size:     action.SizeSM,
			Pill:     true,
			OnClick:  st.sendInspectToAgent,
		})
		action.IconButton(action.IconSpec{
			Key:        st.kp + "-inspect-dismiss",
			Icon:       icons.Close,
			Label:      locales.BrowserInspectCancel,
			Tooltip:    locales.BrowserInspectCancel,
			Size:       24,
			IconSize:   13,
			ShrinkZero: true,
			OnClick:    st.dismissInspect,
		})
	})
}

func panelFormatInspectDimensions(styles map[string]string) string {
	if len(styles) == 0 {
		return ""
	}
	w := strings.TrimSuffix(strings.TrimSpace(styles["width"]), "px")
	h := strings.TrimSuffix(strings.TrimSpace(styles["height"]), "px")
	if w == "" || h == "" || w == "0" || h == "0" {
		return ""
	}
	return w + "×" + h
}
