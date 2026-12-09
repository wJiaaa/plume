// panel_skin_studio_popover.go 渲染左侧栏「换肤工坊」按钮悬停触发的快捷切换浮层：
// 支持 120ms 移入延迟、200ms 移出跨隙保活、系统外观三态快切、全皮肤双色预览卡网格与一键打开完整弹窗。
package skinstudio

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/skinstudio"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	skinStudioPopoverOpenDelay  = 120 * time.Millisecond
	skinStudioPopoverCloseDelay = 200 * time.Millisecond
)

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

func (a *view) bindQuickPopoverTrigger(btn ui.Element) {
	btn.Ref(&a.SkinStudio.RailBtnHandle)
	btn.OnHover(func(in bool) {
		a.SkinStudio.RailHovered = in
		if !in {
			a.SkinStudio.QuickSuppressed = false
		}
		a.Signals.Notify(kit.DomainOverlays)
	})
	btn.OnPress(func(down bool) {
		if down {
			a.SkinStudio.RailHovered = false
			a.Signals.Notify(kit.DomainOverlays)
		}
	})
}

func (a *view) buildSkinStudioQuickPopover(p theme.Palette) {
	c := ui.Current()
	st := &a.SkinStudio
	openSig := ui.NewSignal(st.QuickPopoverOpen && !a.hasQuickPopoverBlocker() && st.RailBtnHandle.Valid())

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
		stopOpen()
		stopClose()
	})

	reconcile := func() {
		if !st.RailHovered {
			st.QuickSuppressed = false
		}
		if a.hasQuickPopoverBlocker() || !st.RailBtnHandle.Valid() {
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
			closeCancel = c.After(rem, func() {
				closeCancel = nil
				if st.RailHovered || a.host.quickCardHovered {
					st.QuickLeaveSince = time.Time{}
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
		openCancel = c.After(rem, func() {
			openCancel = nil
			if !st.RailHovered || st.QuickSuppressed || a.hasQuickPopoverBlocker() || !st.RailBtnHandle.Valid() {
				return
			}
			a.CloseTransientPopovers()
			st.QuickPopoverOpen = true
			st.QuickLeaveSince = time.Time{}
			openSig.Set(true)
			a.Signals.Notify(kit.DomainOverlays)
		})
	}

	ui.Watch(func() uint64 {
		return a.Signals.Watch(kit.DomainOverlays)
	}, func(_, _ uint64) {
		reconcile()
	})
	// 若外层因主题变化重建了组件但状态已处于打开/悬停中，投递到帧后续接计时器而不产生 OwnedWrites。
	if st.QuickPopoverOpen || (st.RailHovered && !st.QuickSuppressed) {
		c.Post(reconcile)
	}

	winSize := c.Size()
	kit.PopoverHost(p, openSig.Get, kit.PopoverHostOptions{}, func() {
		m := locales.In(c.Locale())
		winH := winSize.Peek().Height
		scrollMaxH := float32(268)
		if winH > 0 {
			scrollMaxH = min(scrollMaxH, max(float32(120), winH-180))
		}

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

		kit.Popover(p, kit.PopoverSpec{
			Key:       "skin-studio-quick-popover",
			Anchor:    st.RailBtnHandle,
			Placement: kit.PopoverRight,
			Align:     kit.PopoverAlignEnd,
			Width:     kit.PopoverWidthPanel,
			MaxHeight: 420,
			Surface:   kit.PopoverSurfacePanel,
			NoScroll:  true,
			Role:      ui.RoleDialog,
			Label:     m.SkinStudioTitle(),
			OnClose:   dismiss,
			OnCard: func(card ui.Element) {
				card.OnHover(func(in bool) {
					a.host.quickCardHovered = in
					reconcile()
				})
			},
			Header: func() {
				ui.Row().Key("skin-quick-header").Style(
					s.Width(s.Fill), s.Padding(8, 8, 8, 12), s.Align(s.Center), s.Gap(6),
				).Children(func() {
					ui.Icon(icons.Palette).Style(s.Width(14), s.Height(14), s.TextColor(p.InkMuted), s.NoShrink(true))
					ui.Text(m.SkinStudioTitle()).Style(
						s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold),
						s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					)
					moreBtn := ui.ButtonBase().Key("skin-quick-open-modal").Group().Style(
						s.Height(24), s.Padding(0, 6), s.Radius(p.RSM),
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent),
						s.Hover(s.Background(p.CardHover)),
						s.Pressed(s.Background(p.Elevated)),
						theme.HoverAttr(p.Animating),
					).Label(m.SkinStudioOpenPanel())
					moreBtn.Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
							fgAttrs := []s.Attr{s.TextColor(p.InkMuted), s.GroupHover(s.TextColor(p.Ink)), s.GroupPressed(s.TextColor(p.Ink))}
							ui.Text(m.CommonMore()).Style(append([]s.Attr{s.FontSize(theme.FontCaption), s.SingleLine(true)}, fgAttrs...)...)
							ui.Icon(icons.Chevron).Style(append([]s.Attr{s.Width(12), s.Height(12), s.NoShrink(true)}, fgAttrs...)...)
						})
					})
					moreBtn.OnClick(func() {
						a.openSkinStudio()
					})
				})
			},
			Body: func(_ ui.Element) {
				ui.Dynamic(func() {
					_ = a.Signals.Watch(kit.DomainTheme)
					_ = a.Signals.Watch(kit.DomainOverlays)
					activeSkin, hasActive := a.activeStudioSkin()
					ready := st.LoadErr == nil

					ui.Column().Key("skin-quick-body").Style(s.Width(s.Fill), s.Padding(10), s.Gap(10)).Children(func() {
						a.buildQuickSystemThemeSeg(p, m, ready, hasActive)

						if !ready {
							ui.Text(skinStudioErrorText(m, st.LoadErr)).Style(s.FontSize(theme.FontCaption), s.TextColor(p.Danger))
							return
						}

						anim.NativeScroll(p, "skin-quick-scroll", kit.EnsureScroll(&st.QuickScroll), anim.NativeScrollOptions{
							MaxHeight:     scrollMaxH,
							Shrink:        true,
							DisableBounce: true,
							Reduced:       a.ReduceMotion() || p.Reduced,
							TopInset:      2,
							BottomInset:   2,
						}, func() {
							skins := st.View.Skins
							ui.Column().Key("skin-quick-grid").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
								for start := 0; start < len(skins); start += 2 {
									ui.Row().Key(fmt.Sprintf("skin-quick-row-%d", start)).Style(
										s.Width(s.Fill), s.Gap(6), s.Align(s.Stretch),
									).Children(func() {
										for col := 0; col < 2; col++ {
											idx := start + col
											if idx < len(skins) {
												sk := skins[idx]
												selected := hasActive && sk.ID == activeSkin.ID
												a.buildQuickSkinChip(p, m, sk, selected)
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

func (a *view) buildQuickSystemThemeSeg(p theme.Palette, m locales.Messages, ready, hasActive bool) {
	themeLabels := kit.ThemeOptionLabels(m)
	ui.Row().Key("skin-quick-sys-seg").Style(
		s.Width(s.Fill), s.Align(s.Center),
		s.Radius(p.RBtn), s.BorderWidth(1), s.BorderColor(p.Line), s.Overflow(s.Clip),
	).Children(func() {
		for i, source := range kit.ThemeSources {
			src := source
			label := themeLabels[i]
			selected := !hasActive && string(src) == a.Prefs.Theme
			attrs := []s.Attr{
				s.Grow(1), s.MinWidth(0), s.Height(theme.HeightMD),
				s.Padding(0, 6), s.Align(s.Center), s.Justify(s.Center),
				theme.HoverAttr(p.Animating),
			}
			if i > 0 {
				attrs = append(attrs, s.BorderWidth(0, 0, 0, 1), s.BorderColor(p.Line))
			}
			fg := p.InkMuted
			weight := theme.WeightRegular
			switch {
			case !ready:
				attrs = append(attrs, s.Background(s.Transparent), s.Opacity(0.45))
			case selected:
				fg = p.Accent
				weight = theme.WeightSemibold
				attrs = append(attrs, s.Background(p.AccentDim), s.Cursor(s.CursorPointer))
			default:
				attrs = append(attrs,
					s.Background(s.Transparent), s.Cursor(s.CursorPointer),
					s.Hover(s.Background(p.CardHover)),
					s.Pressed(s.Background(p.Elevated)),
				)
			}
			btn := ui.ButtonBase().Key("skin-quick-sys-" + string(src)).Group().Style(attrs...).Label(label).Disabled(!ready)
			btn.Children(func() {
				textAttrs := []s.Attr{s.FontSize(theme.FontCaption), s.FontWeight(weight), s.TextColor(fg), s.SingleLine(true)}
				if ready && !selected {
					textAttrs = append(textAttrs, s.GroupHover(s.TextColor(p.Ink)), s.GroupPressed(s.TextColor(p.Ink)))
				}
				ui.Text(label).Style(textAttrs...)
			})
			if ready {
				btn.OnClick(func() { a.chooseSkinStudioSystemTheme(src) })
			}
		}
	})
}

func (a *view) buildQuickSkinChip(p theme.Palette, m locales.Messages, skin skinstudio.StudioSkin, selected bool) {
	name := SkinStudioDisplayName(m, skin)
	attrs := []s.Attr{
		s.Grow(1), s.MinWidth(0), s.Height(34),
		s.Padding(0, 7, 0, 7), s.Radius(p.RBtn), s.Cursor(s.CursorPointer),
		s.BorderWidth(1), theme.HoverAttr(p.Animating),
	}
	fg := p.Ink
	weight := theme.WeightRegular
	if selected {
		fg = p.Accent
		weight = theme.WeightMedium
		attrs = append(attrs, s.Background(p.AccentDim), s.BorderColor(p.Accent))
	} else {
		attrs = append(attrs,
			s.Background(s.Transparent), s.BorderColor(s.Transparent),
			s.Hover(s.Background(p.CardHover), s.BorderColor(p.LineSoft)),
			s.Pressed(s.Background(p.Elevated), s.BorderColor(p.LineSoft)),
		)
	}
	btn := ui.ButtonBase().Key("skin-quick-item-" + skin.ID).Style(attrs...).Label(m.SkinStudioApply(name))
	btn.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(7), s.MinWidth(0)).Children(func() {
			buildQuickSkinSwatch("skin-quick-sw-"+skin.ID, skin.ToSkin(), p.Line)
			ui.Text(name).Style(s.FontSize(theme.FontCaption), s.FontWeight(weight), s.TextColor(fg), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			if selected {
				ui.Icon(icons.Check).Style(s.Width(12), s.Height(12), s.TextColor(p.Accent), s.NoShrink(true))
			}
		})
	})
	btn.OnClick(func() {
		if !selected {
			id := skin.ID
			a.applySkinStudioID(&id)
		}
	})
}
