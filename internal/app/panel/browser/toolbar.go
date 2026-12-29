// toolbar.go 实现 Chrome Modern 风格原生浏览器常驻顶部工具栏：
// 38px 极简容器、圆形导航按钮、无硬边框柔雾胶囊地址栏（内嵌 Favicon/edgefade/单轨收藏星标）、
// 2dp 底部内缘零遮挡加载进度条与窄面板「更多」收纳入口（零整页重建、Tooltip 身份稳定）。
package browser

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/edgefade"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const browserToolbarCompactThreshold float32 = 380

func browserOmniboxBg(cur theme.Palette) s.Color {
	if cur.DarkMix > 0.5 {
		return cur.CardHover
	}
	return cur.Shell.MixOklab(cur.Ink, 0.048)
}

type toolbarMemos struct {
	loading       *ui.Memo[bool]
	locked        *ui.Memo[bool]
	bookmarked    *ui.Memo[bool]
	vpOpen        *ui.Memo[bool]
	inspectActive *ui.Memo[bool]
}

func (st *browserPanelState) newToolbarMemos(stateMemo *ui.Memo[*browserPanelSnap]) toolbarMemos {
	lockedMemo := ui.NewMemo(func() bool {
		snap := stateMemo.Get()
		return snap.activeTabLock.Locked || (snap.activeTab == nil && snap.agentLock.Locked)
	})
	return toolbarMemos{
		loading: ui.NewMemo(func() bool { return stateMemo.Get().loading }),
		locked:  lockedMemo,
		bookmarked: ui.NewMemo(func() bool {
			if st.startPage != nil {
				_ = st.startPage.revSig.Get()
			}
			u := stateMemo.Get().curURL
			if u == "" || st.startPage == nil {
				return false
			}
			return st.startPage.settings().IsBookmarked(u)
		}),
		vpOpen: ui.NewMemo(func() bool {
			_ = st.overlayRev.Get()
			return st.viewportMenuOpen && stateMemo.Get().activeTab != nil && !lockedMemo.Get()
		}),
		inspectActive: ui.NewMemo(func() bool {
			_ = st.inspectRev.Get()
			return stateMemo.Get().inspectActive && !lockedMemo.Get()
		}),
	}
}

func (st *browserPanelState) syncInitialAddrDraft(initSnap *browserPanelSnap, stateMemo *ui.Memo[*browserPanelSnap]) {
	if initSnap.curURL == "" || st.pendingNewTab || st.addrDraftSig.Peek() == initSnap.curURL {
		return
	}
	targetURL := initSnap.curURL
	st.postUI(func() {
		focused := st.addrEl != nil && st.addrEl.Valid() && ui.Untrack(st.addrEl.Focused)
		if !focused && !st.pendingNewTab && !st.addrDirty && stateMemo.Peek().curURL == targetURL {
			st.lastSyncedURL = targetURL
			st.addrDraftSig.Set(targetURL)
		}
	})
}

func (st *browserPanelState) buildToolbar(stateMemo *ui.Memo[*browserPanelSnap]) {
	r := st.r
	initSnap := stateMemo.Peek()
	autoFocus := st.addrFocused && initSnap.activeTab != nil
	if autoFocus {
		st.addrFocused = false
	}
	st.syncInitialAddrDraft(initSnap, stateMemo)
	st.bindToolbarWatchers(stateMemo)
	tm := st.newToolbarMemos(stateMemo)

	tb := ui.Row().Key(st.kp+"-toolbar").Style(
		s.Width(s.Fill), s.Height(38), s.NoShrink(true),
		s.Padding(0, theme.Space8), s.Gap(theme.Space4), s.Align(s.Center),
		s.Background(s.Palette.Background),
	)
	tbSize := tb.Size()
	compactMemo := ui.NewMemo(func() bool {
		w := tbSize.Get().Width
		if w <= 0 {
			w = st.readWidth()
		}
		return w > 0 && w < browserToolbarCompactThreshold
	})
	moreOpenMemo := ui.NewMemo(func() bool {
		_ = st.overlayRev.Get()
		return st.moreMenuOpen && compactMemo.Get() && stateMemo.Get().activeTab != nil && !tm.locked.Get()
	})
	firstCompactSync := true
	ui.Watch(compactMemo.Get, func(compact, _ bool) {
		if firstCompactSync {
			firstCompactSync = false
			return
		}
		if !compact && st.moreMenuOpen {
			st.moreMenuOpen = false
			st.bumpOverlay()
		}
	})

	tb.Children(func() {
		st.buildToolbarNavButtons(r, stateMemo, tm.loading, tm.locked)
		ui.Row().Key(st.kp+"-addr-wrap").Style(
			s.Grow(1), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				if compactMemo.Get() {
					return s.MinWidth(56)
				}
				return s.MinWidth(120)
			}),
		).Children(func() {
			urlDisabledFn := func() bool { return stateMemo.Get().curURL == "" || tm.locked.Get() }
			st.buildChromeOmnibox(autoFocus, stateMemo, tm.locked, tm.bookmarked, urlDisabledFn)
		})
		st.buildToolbarRightTools(r, stateMemo, tm.locked, compactMemo, moreOpenMemo, tm.vpOpen, tm.inspectActive)
		st.buildToolbarLoadingBar(stateMemo)
	})

	ui.Show(moreOpenMemo.Get, func() { st.buildMoreToolsPopover(stateMemo, tm.inspectActive) })
	ui.Show(tm.vpOpen.Get, func() { st.buildViewportPopover(compactMemo, stateMemo) })
	st.buildAddressSuggestRow(stateMemo, tm.locked)
}

func (st *browserPanelState) bindToolbarWatchers(stateMemo *ui.Memo[*browserPanelSnap]) {
	st.bindAddrFocusWatcher(stateMemo)
	st.bindAddrURLSyncWatcher(stateMemo)
	st.bindAgentLockWatcher(stateMemo)
}

func (st *browserPanelState) bindAddrFocusWatcher(stateMemo *ui.Memo[*browserPanelSnap]) {
	firstFocus := true
	ui.Watch(st.focusRev.Get, func(_, _ uint64) {
		if firstFocus {
			firstFocus = false
			return
		}
		if !st.addrFocused || stateMemo.Peek().activeTab == nil {
			return
		}
		st.addrFocused = false
		st.postUI(func() {
			if st.addrEl != nil && st.addrEl.Valid() {
				st.addrEl.Focus()
			}
		})
	})
}

func (st *browserPanelState) bindAddrURLSyncWatcher(stateMemo *ui.Memo[*browserPanelSnap]) {
	type addrSyncKey struct {
		tabID   string
		url     string
		loading bool
	}
	firstAddrSync := true
	ui.Watch(func() addrSyncKey {
		snap := stateMemo.Get()
		tid := ""
		if snap.activeTab != nil {
			tid = snap.activeTab.ID
		}
		return addrSyncKey{tabID: tid, url: snap.curURL, loading: snap.loading}
	}, func(next, prev addrSyncKey) {
		if firstAddrSync {
			firstAddrSync = false
			return
		}
		if next.tabID != prev.tabID && !st.pendingNewTab {
			st.setAddrDirty(false)
			st.awaitingNavSync = false
		}
		focused := st.addrEl != nil && st.addrEl.Valid() && ui.Untrack(st.addrEl.Focused)
		allowNavSync := st.awaitingNavSync && !st.addrDirty && !st.pendingNewTab &&
			(next.tabID != st.lastSyncedTabID || next.url != st.lastSyncedURL)
		if (!focused || allowNavSync) && !st.addrDirty && !st.pendingNewTab && next.url != "" {
			st.lastSyncedTabID = next.tabID
			st.lastSyncedURL = next.url
			if !next.loading {
				st.awaitingNavSync = false
			}
			if st.addrDraftSig.Peek() != next.url {
				st.addrDraftSig.Set(next.url)
			}
		} else if !next.loading && st.awaitingNavSync {
			st.awaitingNavSync = false
		}
	})
}

func (st *browserPanelState) bindAgentLockWatcher(stateMemo *ui.Memo[*browserPanelSnap]) {
	firstLockSync := true
	ui.Watch(func() string {
		snap := stateMemo.Get()
		if !snap.activeTabLock.Locked {
			return ""
		}
		return snap.curURL
	}, func(cur, _ string) {
		if firstLockSync {
			firstLockSync = false
			return
		}
		if cur != "" {
			st.setAddrDirty(false)
			st.pendingNewTab = false
			st.lastSyncedURL = cur
			if st.addrDraftSig.Peek() != cur {
				st.addrDraftSig.Set(cur)
			}
		}
		if !stateMemo.Peek().activeTabLock.Locked {
			return
		}
		if st.viewportMenuOpen || st.moreMenuOpen {
			st.viewportMenuOpen = false
			st.moreMenuOpen = false
			st.bumpOverlay()
		}
		if st.localSnap.InspectActive || st.localSnap.Inspect != nil {
			off := false
			st.toggleInspect(&off)
		}
	})
}

func (st *browserPanelState) buildToolbarNavButtons(
	r ui.Reader[theme.Palette],
	stateMemo *ui.Memo[*browserPanelSnap],
	loadingMemo, lockedMemo *ui.Memo[bool],
) {
	navDisabledFn := func() bool { return stateMemo.Get().activeTab == nil || lockedMemo.Get() }
	pillBtnRadius := theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Radius(cur.RPill) })

	action.IconButton(action.IconSpec{
		Key:        st.kp + "-back",
		Icon:       icons.ArrowLeft,
		Label:      locales.BrowserBack,
		Tooltip:    func() string { return panelLockAwareTip(lockedMemo.Get(), locales.BrowserBack()) },
		Size:       26,
		IconSize:   14,
		ShrinkZero: true,
		Disabled:   func() bool { return !stateMemo.Get().canBack || lockedMemo.Get() },
		OnClick: func() {
			if !lockedMemo.Peek() {
				st.navigate("back", "")
			}
		},
	}).Style(pillBtnRadius)

	action.IconButton(action.IconSpec{
		Key:        st.kp + "-fwd",
		Icon:       icons.ArrowRight,
		Label:      locales.BrowserForward,
		Tooltip:    func() string { return panelLockAwareTip(lockedMemo.Get(), locales.BrowserForward()) },
		Size:       26,
		IconSize:   14,
		ShrinkZero: true,
		Disabled:   func() bool { return !stateMemo.Get().canFwd || lockedMemo.Get() },
		OnClick: func() {
			if !lockedMemo.Peek() {
				st.navigate("forward", "")
			}
		},
	}).Style(pillBtnRadius)

	panelBuildReactiveToggleIconBtn(
		st.kp+"-reload",
		func() string {
			if loadingMemo.Get() {
				return panelLockAwareTip(lockedMemo.Get(), locales.BrowserStopLoading())
			}
			return panelLockAwareTip(lockedMemo.Get(), locales.BrowserReload())
		},
		loadingMemo.Get,
		func() bool { return false },
		navDisabledFn,
		icons.RefreshCw,
		icons.Close,
		func() {
			if lockedMemo.Peek() {
				return
			}
			if loadingMemo.Peek() {
				st.navigate("stop", "")
			} else {
				st.navigate("reload", "")
			}
		},
	)
}

func (st *browserPanelState) buildToolbarRightTools(
	r ui.Reader[theme.Palette],
	stateMemo *ui.Memo[*browserPanelSnap],
	lockedMemo, compactMemo, moreOpenMemo, vpOpenMemo, inspectActiveMemo *ui.Memo[bool],
) {
	navDisabledFn := func() bool { return stateMemo.Get().activeTab == nil || lockedMemo.Get() }
	urlDisabledFn := func() bool { return stateMemo.Get().curURL == "" || lockedMemo.Get() }
	pillBtnRadius := theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Radius(cur.RPill) })

	ui.Show(compactMemo.Get, func() {
		action.IconButton(action.IconSpec{
			Key:         st.kp + "-more-btn",
			Icon:        icons.MoreHorizontal,
			Label:       locales.CommonMore,
			Tooltip:     func() string { return panelLockAwareTip(lockedMemo.Get(), locales.CommonMore()) },
			Size:        26,
			IconSize:    14,
			RadiusToken: primitive.RadiusPill,
			ShrinkZero:  true,
			Ref:         &st.moreAnchor,
			Active:      func() bool { return moreOpenMemo.Get() || vpOpenMemo.Get() || inspectActiveMemo.Get() },
			Expanded:    moreOpenMemo.Get,
			HasExpanded: true,
			Disabled:    navDisabledFn,
			OnClick: func() {
				if lockedMemo.Peek() {
					return
				}
				st.viewportMenuOpen = false
				st.moreMenuOpen = !st.moreMenuOpen
				st.bumpOverlay()
			},
		})
	}, func() {
		action.IconButton(action.IconSpec{
			Key:         st.kp + "-vp-btn",
			Icon:        icons.Monitor,
			Label:       locales.BrowserViewportLabel,
			Tooltip:     func() string { return panelLockAwareTip(lockedMemo.Get(), locales.BrowserViewportLabel()) },
			Size:        26,
			IconSize:    14,
			RadiusToken: primitive.RadiusPill,
			ShrinkZero:  true,
			Ref:         &st.viewportAnchor,
			Active:      func() bool { return vpOpenMemo.Get() || stateMemo.Get().curVP.Preset != browserdata.ViewportResponsive },
			Expanded:    vpOpenMemo.Get,
			HasExpanded: true,
			Disabled:    navDisabledFn,
			OnClick: func() {
				if lockedMemo.Peek() {
					return
				}
				snap := stateMemo.Peek()
				st.moreMenuOpen = false
				st.viewportMenuOpen = !st.viewportMenuOpen
				if st.viewportMenuOpen {
					st.syncCustomViewportDraft(snap.curVP)
				}
				st.bumpOverlay()
			},
		})
		action.IconButton(action.IconSpec{
			Key:        st.kp + "-inspect-btn",
			Icon:       icons.Telescope,
			Label:      locales.BrowserInspect,
			Tooltip:    func() string { return panelLockAwareTip(lockedMemo.Get(), locales.BrowserInspect()) },
			Size:       26,
			IconSize:   14,
			ShrinkZero: true,
			Active:     inspectActiveMemo.Get,
			Disabled:   navDisabledFn,
			OnClick: func() {
				if !lockedMemo.Peek() {
					st.toggleInspect(nil)
				}
			},
		}).Style(pillBtnRadius)
		action.IconButton(action.IconSpec{
			Key:        st.kp + "-devtools",
			Icon:       icons.Code2,
			Label:      locales.BrowserDevTools,
			Tooltip:    func() string { return panelLockAwareTip(lockedMemo.Get(), locales.BrowserDevTools()) },
			Size:       26,
			IconSize:   14,
			ShrinkZero: true,
			Disabled:   navDisabledFn,
			OnClick: func() {
				if !lockedMemo.Peek() {
					st.openDevTools()
				}
			},
		}).Style(pillBtnRadius)
		action.IconButton(action.IconSpec{
			Key:        st.kp + "-ext-open",
			Icon:       icons.ExternalLink,
			Label:      locales.BrowserOpenExternal,
			Tooltip:    func() string { return panelLockAwareTip(lockedMemo.Get(), locales.BrowserOpenExternal()) },
			Size:       26,
			IconSize:   14,
			ShrinkZero: true,
			Disabled:   urlDisabledFn,
			OnClick:    st.openExternal,
		}).Style(pillBtnRadius)
	})
}

func (st *browserPanelState) buildChromeOmnibox(
	autoFocus bool,
	stateMemo *ui.Memo[*browserPanelSnap],
	lockedMemo *ui.Memo[bool],
	bookmarkedMemo *ui.Memo[bool],
	urlActionDisabledFn func() bool,
) {
	r := st.r
	box := ui.Row().Key(st.kp+"-addr-box").Style(
		s.Width(s.Fill), s.Height(theme.HeightMD), s.Align(s.Center),
		s.Padding(0, theme.Space4, 0, theme.Space10), s.Gap(theme.Space6), s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			cur, locked := r.Get(), lockedMemo.Get()
			bg := browserOmniboxBg(cur)
			attrs := []s.Attr{
				s.Radius(cur.RPill), s.Background(bg), s.BorderColor(s.Transparent),
				theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
			}
			if locked {
				attrs = append(attrs, s.Opacity(0.72))
			} else {
				attrs = append(attrs,
					s.Hover(s.Background(cur.CardHover)),
					s.FocusWithin(s.Background(cur.Shell), s.BorderColor(cur.Accent.Alpha(0.68))),
				)
			}
			return s.Of(attrs...)
		}),
	)

	box.Children(func() {
		ui.DynamicOn(func() *ui.Bitmap {
			snap := stateMemo.Get()
			if st.host.Favicon != nil && snap.activeTab != nil {
				return st.host.Favicon(st.sessionID(), snap.activeTab.ID)
			}
			return nil
		}, func(fav *ui.Bitmap) {
			if fav != nil {
				ui.Image(fav).Key(st.kp+"-addr-fav").Style(s.Width(14), s.Height(14), s.Radius(3), s.NoShrink(true))
				return
			}
			ui.Icon(icons.Globe).Key(st.kp+"-addr-ico").Style(
				s.Width(13), s.Height(13), s.NoShrink(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		})

		inWrap := ui.Row().Key(st.kp+"-addr-in-wrap").Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center), s.Overflow(s.Clip),
		)
		inWrap.Children(func() {
			ti := ui.TextInputBase(st.addrDraftSig).
				Placeholder(locales.BrowserAddressPlaceholder).
				OnChange(func() {
					if !lockedMemo.Peek() {
						st.setAddrDirty(true)
						st.awaitingNavSync = false
					}
				}).
				OnTextKey(func(k ui.TextKey) bool {
					if lockedMemo.Peek() {
						return true
					}
					if k.Key == ui.KeyEnter {
						st.navigateFromOmnibox(st.addrDraftSig.Peek(), st.consumePendingNewTab())
						return true
					}
					if k.Key == ui.KeyEscape {
						curURL := stateMemo.Peek().curURL
						st.pendingNewTab = false
						st.setAddrDirty(false)
						st.awaitingNavSync = false
						if curURL != "" && st.addrDraftSig.Peek() != curURL {
							st.addrDraftSig.Set(curURL)
						}
						st.blurAddrInput()
						return true
					}
					return false
				})
			input := ti.Key(st.kp+"-addr-in").
				Label(locales.BrowserAddressPlaceholder).
				Disabled(lockedMemo.Get).
				ContextMenu(theme.EditContextMenu).
				Style(
					s.FontSize(theme.FontCaption), s.Width(s.Fill), s.MinWidth(0),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.Ink))
					}),
				)
			if st.addrEl != nil {
				input.Ref(st.addrEl)
			}
			if autoFocus && !lockedMemo.Peek() {
				input.AutoFocus()
			}
		})
		edgefade.Attach(inWrap, func() edgefade.Spec {
			if st.addrEl != nil && st.addrEl.Valid() && st.addrEl.Focused() {
				return edgefade.Spec{}
			}
			if st.addrDraftSig.Get() == "" {
				return edgefade.Spec{}
			}
			return edgefade.Spec{RightFade: 14}
		})

		starTip := func() string {
			if lockedMemo.Get() {
				return locales.BrowserAgentLockTooltip()
			}
			if bookmarkedMemo.Get() {
				return locales.BrowserBookmarkRemove()
			}
			return locales.BrowserBookmarkAdd()
		}
		panelBuildReactiveToggleIconBtn(
			st.kp+"-star",
			starTip,
			bookmarkedMemo.Get,
			bookmarkedMemo.Get,
			urlActionDisabledFn,
			icons.Star,
			icons.StarFilled,
			st.toggleFavorite,
		)
	})
}

func panelLockAwareTip(locked bool, normal string) string {
	if locked {
		return locales.BrowserAgentLockTooltip()
	}
	return normal
}

func panelBuildReactiveToggleIconBtn(
	key string, tipFn func() string,
	onFn, activeFn, disabledFn func() bool,
	offIcon, onIcon *ui.SVG, onClick func(),
) ui.Element {
	return primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:              key,
		Label:            tipFn,
		Tooltip:          tipFn,
		TooltipPlacement: theme.TooltipTop,
		Tone:             primitive.ToneGhost,
		Radius:           primitive.RadiusPill,
		Width:            24,
		Height:           24,
		Align:            s.Center,
		Justify:          s.Center,
		ShrinkZero:       true,
		PressScale:       theme.PressScaleDown,
		Active:           activeFn,
		Disabled:         disabledFn,
		OnClick:          onClick,
		Children: func(ist primitive.InteractiveState) {
			ui.DynamicOn(onFn, func(on bool) {
				ic := offIcon
				if on {
					ic = onIcon
				}
				ui.Icon(ic).Style(s.Width(13.5), s.Height(13.5), s.TextColor(ist.IconColor), s.NoShrink(true))
			})
		},
	})
}
