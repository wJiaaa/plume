// toolbar_suggest.go 实现原生浏览器地址栏单轨收藏/历史联想建议条、窄面板「更多」收纳浮层，
// 以及非单顶栏模式下的内联多标签条（完整保留休眠标签月亮标识、休眠提示与点击唤醒）。
package browser

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (st *browserPanelState) buildInnerTabStrip(stateMemo *ui.Memo[*browserPanelSnap]) {
	r := st.r
	controlCursor := theme.ControlCursor()
	lockedMemo := ui.NewMemo(func() bool {
		snap := stateMemo.Get()
		return snap.activeTabLock.Locked || (snap.activeTab == nil && snap.agentLock.Locked)
	})
	tabIDsMemo := ui.NewMemoFunc(func() []string {
		tabs := stateMemo.Get().tabs
		ids := make([]string, len(tabs))
		for i, t := range tabs {
			ids[i] = t.ID
		}
		return ids
	}, slices.Equal)
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	ui.Row().Key(st.kp+"-tabs").Style(
		s.Width(s.Fill), s.Height(32), s.NoShrink(true),
		s.Padding(0, theme.Space8), s.Gap(theme.Space4), s.Align(s.Center), s.BorderWidth(0, 0, 0.5, 0),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.BorderColor(cur.LineSoft), s.Background(cur.Sidebar))
		}),
	).Children(func() {
		ui.For(tabIDsMemo, func(id string) string { return id }, func(tabID string) {
			st.buildInnerTabChip(r, stateMemo, lockedMemo, controlCursor, ink, inkFaint, tabID)
		})
		action.IconButton(action.IconSpec{
			Key:        st.kp + "-new-tab",
			Icon:       icons.Plus,
			Label:      locales.BrowserNewTab,
			Tooltip:    locales.BrowserNewTab,
			Size:       24,
			IconSize:   13,
			ShrinkZero: true,
			Disabled:   lockedMemo.Get,
			OnClick:    st.startNewBlankTab,
		})
	})
}

func (st *browserPanelState) buildInnerTabChip(
	r ui.Reader[theme.Palette],
	stateMemo *ui.Memo[*browserPanelSnap],
	lockedMemo *ui.Memo[bool],
	controlCursor func() s.CursorShape,
	ink, inkFaint func() s.Color,
	tabID string,
) {
	findTab := func(tabs []WebTab) (WebTab, bool) {
		for _, t := range tabs {
			if t.ID == tabID {
				return t, true
			}
		}
		return WebTab{}, false
	}
	isActiveMemo := ui.NewMemo(func() bool {
		snap := stateMemo.Get()
		return snap.activeTab != nil && snap.activeTab.ID == tabID
	})
	isSleepingMemo := ui.NewMemo(func() bool {
		if t, ok := findTab(stateMemo.Get().tabs); ok {
			return (t.Sleeping || (!t.Loaded && !t.Loading && !t.Creating)) && !isActiveMemo.Get()
		}
		return false
	})
	seg := panelSanitizeKey(tabID)
	pill := ui.Row().Key(st.kp+"-tab-"+seg).Tooltip(func() string {
		t, ok := findTab(stateMemo.Get().tabs)
		if !ok {
			return ""
		}
		title := panelTabTitle(t)
		if isSleepingMemo.Get() {
			return locales.BrowserTabSleeping() + " · " + title
		}
		return title
	}).Style(
		s.Height(24), s.MaxWidth(160), s.Padding(0, theme.Space6), s.Gap(theme.Space4),
		s.Align(s.Center), s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			cur, active, locked := r.Get(), isActiveMemo.Get(), lockedMemo.Get()
			bg, border := s.Transparent, s.Transparent
			if active {
				bg, border = cur.Card, cur.LineSoft
			}
			cursor := controlCursor()
			if locked {
				cursor = s.CursorDefault
			}
			parts := []s.Attr{
				s.Radius(cur.RBtn), s.BorderColor(border), s.Background(bg),
				s.Cursor(cursor), theme.HoverAttr(cur.Animating),
			}
			if !active && !locked {
				parts = append(parts, s.Hover(s.Background(cur.CardHover)))
			}
			return s.Of(parts...)
		}),
	)
	pill.Children(func() {
		ui.Show(isSleepingMemo.Get, func() {
			ui.Icon(icons.Moon).Key(st.kp+"-tab-sleeping-"+seg).Style(
				s.Width(10), s.Height(10), s.NoShrink(true), s.TextColor(inkFaint),
			)
		})
		ui.Text(func() string {
			if t, ok := findTab(stateMemo.Get().tabs); ok {
				return panelTabTitle(t)
			}
			return ""
		}).Style(
			s.FontSize(theme.FontLabel),
			s.TextColor(func() s.Color {
				if isSleepingMemo.Get() {
					return inkFaint()
				}
				return ink()
			}),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		action.IconButton(action.IconSpec{
			Key:        st.kp + "-tab-close-" + seg,
			Icon:       icons.Close,
			Label:      locales.BrowserCloseTab,
			Size:       16,
			IconSize:   10,
			NoTooltip:  true,
			ShrinkZero: true,
			Disabled:   lockedMemo.Get,
			OnClick:    func() { st.closeTab(tabID) },
		})
	})
	pill.OnClick(func() {
		if lockedMemo.Peek() {
			return
		}
		if t, ok := findTab(stateMemo.Peek().tabs); ok {
			st.switchTab(t)
		}
	})
}

func (st *browserPanelState) buildAddressSuggestRow(
	stateMemo *ui.Memo[*browserPanelSnap],
	lockedMemo *ui.Memo[bool],
) {
	r := st.r
	type suggestKey struct {
		hasTab, locked, editing bool
		draft, curURL           string
		spRev                   uint64
		histCount               int
	}
	ui.DynamicOn(func() suggestKey {
		snap := stateMemo.Get()
		var spRev uint64
		if st.startPage != nil {
			spRev = st.startPage.revSig.Get()
		}
		return suggestKey{
			hasTab:    snap.activeTab != nil,
			locked:    lockedMemo.Get(),
			editing:   st.addrDirtySig.Get(),
			draft:     st.addrDraftSig.Get(),
			curURL:    snap.curURL,
			spRev:     spRev,
			histCount: len(st.history),
		}
	}, func(sk suggestKey) {
		if !sk.hasTab || sk.locked || !sk.editing || sk.draft == "" ||
			panelCanonicalHistoryKey(sk.draft) == panelCanonicalHistoryKey(sk.curURL) {
			return
		}
		var favApps []browserdata.StartPageApp
		if st.startPage != nil {
			favApps = browserdata.MatchStartPageApps(st.startPage.settings().StartPage.Apps, sk.draft, 5)
		}
		seenURLs := make(map[string]bool, len(favApps)+1)
		if curCanon := panelCanonicalHistoryKey(sk.curURL); curCanon != "" {
			seenURLs[curCanon] = true
		}
		for _, app := range favApps {
			if ck := panelCanonicalHistoryKey(app.URL); ck != "" {
				seenURLs[ck] = true
			}
			seenURLs[strings.ToLower(strings.TrimSpace(app.URL))] = true
		}
		var histHits []panelHistoryEntry
		if remain := 5 - len(favApps); remain > 0 {
			histHits = st.matchHistory(sk.draft, remain, seenURLs)
		}
		if len(favApps) == 0 && len(histHits) == 0 {
			return
		}

		titleCount := make(map[string]int, len(histHits))
		for _, item := range histHits {
			lbl := strings.ToLower(panelFirstNonEmpty(item.Title, item.URL))
			titleCount[lbl]++
		}

		ui.Row().Key(st.kp+"-addr-suggest").Style(
			s.Width(s.Fill), s.Padding(theme.Space4, theme.Space8), s.Gap(theme.Space6),
			s.Align(s.Center), s.Wrap(true), s.BorderWidth(0, 0, 0.5, 0),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Background(cur.Shell), s.BorderColor(cur.LineFloat.Alpha(0.55)))
			}),
		).Children(func() {
			for i, app := range favApps {
				a := app
				action.Button(action.ButtonSpec{
					Key:     fmt.Sprintf("%s-sug-fav-%d-%s", st.kp, i, panelSanitizeKey(a.ID)),
					Label:   func() string { return panelFirstNonEmpty(a.Name, a.URL) },
					Icon:    icons.StarFilled,
					Tone:    action.ToneGhost,
					Size:    action.SizeXS,
					OnClick: func() { st.navigateFromOmnibox(a.URL, st.consumePendingNewTab()) },
				})
			}
			for i, item := range histHits {
				h := item
				lbl := panelFirstNonEmpty(h.Title, h.URL)
				if titleCount[strings.ToLower(lbl)] > 1 {
					lbl = h.URL
				}
				displayLbl := lbl
				action.Button(action.ButtonSpec{
					Key:     fmt.Sprintf("%s-sug-hist-%d-%s", st.kp, i, panelSanitizeKey(h.URL)),
					Label:   func() string { return displayLbl },
					Icon:    icons.Clock,
					Tone:    action.ToneGhost,
					Size:    action.SizeXS,
					OnClick: func() { st.navigateFromOmnibox(h.URL, st.consumePendingNewTab()) },
				})
			}
		})
	})
}

func (st *browserPanelState) buildMoreToolsPopover(
	stateMemo *ui.Memo[*browserPanelSnap],
	inspectActiveMemo *ui.Memo[bool],
) {
	overlay.Popover(overlay.PopoverSpec{
		Key:       st.kp + "-more-popover",
		Anchor:    st.moreAnchor,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignEnd,
		Width:     204,
		Label:     locales.CommonMore,
		OnClose: func() {
			st.moreMenuOpen = false
			st.bumpOverlay()
		},
		Body: func(_ ui.Element) {
			snap := stateMemo.Peek()
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:   st.kp + "-more-vp",
				Title: locales.BrowserViewportLabel,
				Icon:  icons.Monitor,
				OnClick: func() {
					st.moreMenuOpen = false
					st.viewportMenuOpen = true
					st.syncCustomViewportDraft(stateMemo.Peek().curVP)
					st.bumpOverlay()
				},
			})
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:      st.kp + "-more-inspect",
				Title:    locales.BrowserInspect,
				Icon:     icons.Telescope,
				Selected: inspectActiveMemo.Get,
				OnClick: func() {
					st.moreMenuOpen = false
					st.bumpOverlay()
					st.toggleInspect(nil)
				},
			})
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:   st.kp + "-more-devtools",
				Title: locales.BrowserDevTools,
				Icon:  icons.Code2,
				OnClick: func() {
					st.moreMenuOpen = false
					st.bumpOverlay()
					st.openDevTools()
				},
			})
			overlay.MenuSeparator()
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:      st.kp + "-more-ext-open",
				Title:    locales.BrowserOpenExternal,
				Icon:     icons.ExternalLink,
				Disabled: snap.curURL == "",
				OnClick: func() {
					st.moreMenuOpen = false
					st.bumpOverlay()
					st.openExternal()
				},
			})
		},
	})
}

func panelCanonicalHistoryKey(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return strings.ToLower(strings.TrimRight(trimmed, "/"))
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	hostPort := host
	if port != "" {
		hostPort += ":" + port
	}
	p := u.EscapedPath()
	if p == "" || p == "/" {
		p = ""
	}
	out := scheme + "://" + hostPort + p
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out
}

func isBareURLTitle(title, rawURL string) bool {
	t := strings.TrimSpace(title)
	if t == "" {
		return true
	}
	low := strings.ToLower(t)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
		return true
	}
	return panelCanonicalHistoryKey(t) == panelCanonicalHistoryKey(rawURL)
}

func (st *browserPanelState) recordHistory(title, rawURL string) {
	u := strings.TrimSpace(rawURL)
	if u == "" || u == "about:blank" {
		return
	}
	canon := panelCanonicalHistoryKey(u)
	t := strings.TrimSpace(title)
	if t == "" {
		t = u
	}
	for i := range st.history {
		if panelCanonicalHistoryKey(st.history[i].URL) == canon {
			if !isBareURLTitle(t, u) || isBareURLTitle(st.history[i].Title, st.history[i].URL) {
				st.history[i].Title = t
			}
			st.history[i].URL = u
			if i > 0 {
				item := st.history[i]
				copy(st.history[1:i+1], st.history[0:i])
				st.history[0] = item
			}
			return
		}
	}
	st.history = append([]panelHistoryEntry{{Title: t, URL: u}}, st.history...)
	if len(st.history) > panelMaxHistory {
		st.history = st.history[:panelMaxHistory]
	}
}

func (st *browserPanelState) matchHistory(query string, limit int, excludeURLs map[string]bool) []panelHistoryEntry {
	if limit <= 0 || len(st.history) == 0 {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]panelHistoryEntry, 0, min(limit, len(st.history)))
	seen := make(map[string]bool, len(excludeURLs)+limit)
	for k := range excludeURLs {
		seen[k] = true
	}
	for _, h := range st.history {
		ck := panelCanonicalHistoryKey(h.URL)
		if seen[ck] || seen[strings.ToLower(h.URL)] {
			continue
		}
		if q == "" || strings.Contains(strings.ToLower(h.Title), q) || strings.Contains(strings.ToLower(h.URL), q) {
			seen[ck] = true
			out = append(out, h)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}
