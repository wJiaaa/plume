// panel_skin_studio_popover.go 渲染左侧栏「换肤工坊」按钮悬停触发的快捷切换浮层（纯 MyGo 1.0 Retained Mode）：
// 支持 120ms 移入延迟、200ms 移出跨隙保活、系统外观三态快切、全皮肤双色预览卡网格与一键打开完整弹窗，
// 通过 theme.Reader() 原地响应式更新样式，切换皮肤与明暗期间零销毁重建。
package skinstudio

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	skinStudioPopoverOpenDelay  = 120 * time.Millisecond
	skinStudioPopoverCloseDelay = 200 * time.Millisecond
)

type quickSelectionSnap struct {
	ready        bool
	hasActive    bool
	activeSkinID string
	prefTheme    string
}

type quickGridKey struct {
	loc     string
	ready   bool
	errText string
	skinSig string
}

func (a *view) hasQuickPopoverBlocker() bool {
	if a.SkinStudio.DialogOpen || a.hasSkinStudioChildDialog() {
		return true
	}
	if a.host != nil && a.host.HasModalBackdropOpen != nil && a.host.HasModalBackdropOpen() {
		return true
	}
	if a.Host.IsWindowFocused != nil && !a.Host.IsWindowFocused() {
		return true
	}
	return a.Settings.SettingsOpen || a.Overlays.CmdKOpen || a.Overlays.Lightbox != nil ||
		a.Overlays.NotifyMenuOpen || a.SessionList.Menu != nil ||
		a.Workspace.ProjectMenu != nil || a.SessionList.ProjectSortMenuOpen || a.SessionList.Shortcuts.HasOverlay() ||
		a.Overlays.PermMenuOpen || a.Overlays.ModelMenuOpen ||
		a.Overlays.ThinkingMenuOpen || a.Overlays.ContextMenuOpen || a.Panels.PanelAddMenuOpen
}

func (a *view) ensureRailHoverSig() *ui.Signal[bool] {
	if a.SkinStudio.RailHoverSig == nil {
		a.SkinStudio.RailHoverSig = ui.NewSignal(a.SkinStudio.RailHovered)
	}
	return a.SkinStudio.RailHoverSig
}

func (a *view) bindQuickPopoverTrigger(btn ui.Element) {
	hoverSig := a.ensureRailHoverSig()
	btn.Ref(&a.SkinStudio.RailBtnHandle)
	btn.OnHover(func(in bool) {
		a.SkinStudio.RailHovered = in
		if !in {
			a.SkinStudio.QuickSuppressed = false
		}
		hoverSig.Set(in)
	})
	btn.OnPress(func(down bool) {
		if down {
			a.SkinStudio.RailHovered = false
			hoverSig.Set(false)
		}
	})
}

func (a *view) buildSkinStudioQuickPopover() {
	c := ui.Current()
	pal := theme.Reader()
	st := &a.SkinStudio
	openSig := ui.NewSignal(st.QuickPopoverOpen && !a.hasQuickPopoverBlocker() && st.RailBtnHandle.Valid())

	disposed := false
	var openCancel, closeCancel func()
	stopOpen := func() {
		if openCancel != nil {
			openCancel()
			openCancel = nil
		}
	}
	stopClose := func() {
		if closeCancel != nil {
			closeCancel()
			closeCancel = nil
		}
	}
	ui.OnCleanup(func() {
		disposed = true
		stopOpen()
		stopClose()
	})

	var lastAnchorRect ui.Rect
	hasAnchor := func() bool {
		if st.RailBtnHandle.Valid() {
			if b := st.RailBtnHandle.Bounds(); b.W > 0 && b.H > 0 {
				lastAnchorRect = b
			}
			return true
		}
		return st.QuickPopoverOpen && pal.Peek().Animating && lastAnchorRect.W > 0 && lastAnchorRect.H > 0
	}

	reconcile := func() {
		if disposed {
			return
		}
		if !st.RailHovered {
			st.QuickSuppressed = false
		}
		if a.hasQuickPopoverBlocker() || !hasAnchor() {
			stopOpen()
			stopClose()
			a.host.quickCardHovered = false
			st.DismissQuickPopover()
			openSig.Set(false)
			return
		}

		now := c.Now()
		if st.QuickPopoverOpen {
			stopOpen()
			if st.RailHovered || a.host.quickCardHovered {
				stopClose()
				st.QuickLeaveSince = time.Time{}
				openSig.Set(true)
				return
			}
			if closeCancel != nil {
				return
			}
			rem := skinStudioPopoverCloseDelay
			if st.QuickLeaveSince.IsZero() {
				st.QuickLeaveSince = now
			} else if elapsed := now.Sub(st.QuickLeaveSince); elapsed >= skinStudioPopoverCloseDelay {
				a.host.quickCardHovered = false
				st.DismissQuickPopover()
				openSig.Set(false)
				return
			} else {
				rem = skinStudioPopoverCloseDelay - elapsed
			}
			expectedLeave := st.QuickLeaveSince
			closeCancel = c.After(rem, func() {
				closeCancel = nil
				if disposed || !st.QuickPopoverOpen || st.RailHovered || a.host.quickCardHovered || !st.QuickLeaveSince.Equal(expectedLeave) {
					return
				}
				a.host.quickCardHovered = false
				st.DismissQuickPopover()
				openSig.Set(false)
				a.Signals.Notify(kit.DomainOverlays)
			})
			return
		}

		stopClose()
		openSig.Set(false)
		if !st.RailHovered || st.QuickSuppressed {
			stopOpen()
			st.QuickHoverSince = time.Time{}
			return
		}
		if openCancel != nil {
			return
		}
		rem := skinStudioPopoverOpenDelay
		if st.QuickHoverSince.IsZero() {
			st.QuickHoverSince = now
		} else if elapsed := now.Sub(st.QuickHoverSince); elapsed >= skinStudioPopoverOpenDelay {
			rem = 0
		} else {
			rem = skinStudioPopoverOpenDelay - elapsed
		}
		if rem <= 0 {
			st.QuickPopoverOpen = true
			st.QuickLeaveSince = time.Time{}
			openSig.Set(true)
			return
		}
		expectedHover := st.QuickHoverSince
		openCancel = c.After(rem, func() {
			openCancel = nil
			if disposed || !st.RailHovered || st.QuickSuppressed || !st.QuickHoverSince.Equal(expectedHover) || a.hasQuickPopoverBlocker() || !hasAnchor() {
				return
			}
			a.CloseTransientPopovers()
			st.QuickPopoverOpen = true
			st.QuickLeaveSince = time.Time{}
			openSig.Set(true)
			a.Signals.Notify(kit.DomainOverlays)
		})
	}

	hoverSig := a.ensureRailHoverSig()
	type quickWatchKey struct {
		ovRev uint64
		hover bool
	}
	firstWatch := true
	ui.Watch(func() quickWatchKey {
		return quickWatchKey{ovRev: a.Signals.Watch(kit.DomainOverlays), hover: hoverSig.Get()}
	}, func(_, _ quickWatchKey) {
		if firstWatch {
			firstWatch = false
			return
		}
		reconcile()
	})
	if st.QuickPopoverOpen || (st.RailHovered && !st.QuickSuppressed) {
		c.Post(reconcile)
	}

	winSize := c.Size()
	readAnchorRect := func() ui.Rect {
		_ = winSize.Get()
		_ = a.Signals.Watch(kit.DomainLayout)
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = pal.Get()
		if st.RailBtnHandle.Valid() {
			if b := st.RailBtnHandle.Bounds(); b.W > 0 && b.H > 0 {
				lastAnchorRect = b
				return b
			}
		}
		return lastAnchorRect
	}

	ui.Show(openSig, func() {
		winH := winSize.Peek().Height
		scrollMaxH := float32(268)
		if winH > 0 {
			scrollMaxH = min(scrollMaxH, max(float32(120), winH-180))
		}
		initM := locales.In(ui.Untrack(c.Locale))
		dismiss := func() {
			stopOpen()
			stopClose()
			a.host.quickCardHovered = false
			st.DismissQuickPopover()
			if st.RailHovered {
				st.QuickSuppressed = true
			}
			openSig.Set(false)
			a.Signals.Notify(kit.DomainOverlays)
		}

		kit.Popover(kit.PopoverSpec{
			Key:          "skin-studio-quick-popover",
			AnchorRectFn: readAnchorRect,
			Placement:    kit.PopoverRight,
			Align:        kit.PopoverAlignEnd,
			Width:        kit.PopoverWidthPanel,
			MaxHeight:    420,
			Surface:      kit.PopoverSurfacePanel,
			NoScroll:     true,
			Role:         ui.RoleDialog,
			Label:        initM.SkinStudioTitle(),
			OnClose:      dismiss,
			OnCard: func(card ui.Element) {
				card.OnHover(func(in bool) {
					if disposed {
						return
					}
					a.host.quickCardHovered = in
					reconcile()
				})
			},
			Header: func() {
				ui.Row().Key("skin-quick-header").Style(
					s.Width(s.Fill), s.Padding(8, 8, 8, 12), s.Align(s.Center), s.Gap(6),
				).Children(func() {
					ui.Icon(icons.Palette).Style(
						s.Width(14), s.Height(14),
						s.TextColor(func() s.Color { return pal.Get().InkMuted }), s.NoShrink(true),
					)
					ui.Text(func() string { return locales.In(c.Locale()).SkinStudioTitle() }).Style(
						s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold),
						s.TextColor(func() s.Color { return pal.Get().Ink }),
						s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					)
					moreBtn := ui.ButtonBase().Key("skin-quick-open-modal").Group().Style(
						s.Height(24), s.Padding(0, 6), s.Radius(func() float32 { return pal.Get().RSM }),
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent),
						s.Dynamic(func() s.Attr {
							cur := pal.Get()
							return s.Of(s.Hover(s.Background(cur.CardHover)), s.Pressed(s.Background(cur.Elevated)), theme.HoverAttr(cur.Animating))
						}),
					).Label(initM.SkinStudioOpenPanel())
					moreBtn.Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
							fgDyn := s.Dynamic(func() s.Attr {
								cur := pal.Get()
								return s.Of(s.TextColor(cur.InkMuted), s.GroupHover(s.TextColor(cur.Ink)), s.GroupPressed(s.TextColor(cur.Ink)))
							})
							ui.Text(func() string { return locales.In(c.Locale()).CommonMore() }).Style(s.FontSize(theme.FontCaption), s.SingleLine(true), fgDyn)
							ui.Icon(icons.Chevron).Style(s.Width(12), s.Height(12), s.NoShrink(true), fgDyn)
						})
					})
					moreBtn.OnClick(func() { a.openSkinStudio() })
				})
			},
			Body: func(_ ui.Element) {
				selMemo := ui.NewMemo(func() quickSelectionSnap {
					_ = a.Signals.Watch(kit.DomainTheme)
					_ = a.Signals.Watch(kit.DomainOverlays)
					activeSkin, hasActive := a.activeStudioSkin()
					return quickSelectionSnap{
						ready: st.LoadErr == nil, hasActive: hasActive,
						activeSkinID: activeSkin.ID, prefTheme: a.Prefs.Theme,
					}
				})
				gridKeyMemo := ui.NewMemo(func() quickGridKey {
					_ = a.Signals.Watch(kit.DomainTheme)
					_ = a.Signals.Watch(kit.DomainOverlays)
					loc := c.Locale()
					errText := ""
					if st.LoadErr != nil {
						errText = skinStudioErrorText(locales.In(loc), st.LoadErr)
					}
					var sig strings.Builder
					for _, sk := range st.View.Skins {
						sig.WriteString(sk.ID)
						sig.WriteByte('|')
						sig.WriteString(sk.Name)
						sig.WriteByte('\n')
					}
					return quickGridKey{loc: loc, ready: st.LoadErr == nil, errText: errText, skinSig: sig.String()}
				})

				ui.DynamicOn(gridKeyMemo.Get, func(gk quickGridKey) {
					m := locales.In(gk.loc)
					ui.Column().Key("skin-quick-body").Style(s.Width(s.Fill), s.Padding(10), s.Gap(10)).Children(func() {
						a.buildQuickSystemThemeSeg(pal, m, gk.ready, selMemo)
						if !gk.ready {
							ui.Text(gk.errText).Style(s.FontSize(theme.FontCaption), s.TextColor(func() s.Color { return pal.Get().Danger }))
							return
						}
						anim.NativeScroll("skin-quick-scroll", kit.EnsureScroll(&st.QuickScroll), anim.NativeScrollOptions{
							MaxHeight: scrollMaxH, Shrink: true, DisableBounce: true,
							ReducedFn: func() bool { return a.ReduceMotion() || pal.Get().Reduced },
							TopInset:  2, BottomInset: 2,
						}, func() {
							skins := st.View.Skins
							ui.Column().Key("skin-quick-grid").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
								for start := 0; start < len(skins); start += 2 {
									ui.Row().Key(fmt.Sprintf("skin-quick-row-%d", start)).Style(
										s.Width(s.Fill), s.Gap(6), s.Align(s.Stretch),
									).Children(func() {
										for col := 0; col < 2; col++ {
											if idx := start + col; idx < len(skins) {
												a.buildQuickSkinChip(pal, m, skins[idx], selMemo)
											} else {
												ui.Box().Style(s.Grow(1), s.MinWidth(0))
											}
										}
									})
								}
							})
						})
					})
				})
			},
		})
	})
}
