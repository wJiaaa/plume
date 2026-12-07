// panel_skin_studio_popover.go 渲染左侧栏「换肤工坊」按钮悬停触发的快捷切换浮层：
// 支持 120ms 移入延迟、200ms 移出跨隙保活、系统外观三态快切、全皮肤双色预览卡网格与一键打开完整弹窗。
package skinstudio

import (
	"fmt"
	"time"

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
		a.Workspace.ProjectMenu != nil || a.SessionList.ProjectSortMenuOpen || a.SessionList.Shortcuts.PickerOpen || a.SessionList.Shortcuts.ContextMenu != nil ||
		a.Overlays.PermMenuOpen || a.Overlays.ModelMenuOpen ||
		a.Overlays.ThinkingMenuOpen || a.Overlays.ContextMenuOpen || a.Panels.PanelAddMenuOpen
}

func (a *view) buildSkinStudioQuickPopover(c *ui.Context, p theme.Palette) {
	st := &a.SkinStudio
	if !st.RailHovered {
		st.QuickSuppressed = false
	}
	if a.hasQuickPopoverBlocker() || !c.Resolve(st.RailBtnHandle).Valid() {
		st.DismissQuickPopover()
		return
	}

	now := c.Now()
	if st.QuickPopoverOpen {
		if !st.RailHovered && !st.QuickLeaveSince.IsZero() && now.Sub(st.QuickLeaveSince) >= skinStudioPopoverCloseDelay {
			st.DismissQuickPopover()
			return
		}
	} else {
		if !st.RailHovered || st.QuickSuppressed {
			st.QuickHoverSince = time.Time{}
			return
		}
		if st.QuickHoverSince.IsZero() {
			st.QuickHoverSince = now
			c.After(skinStudioPopoverOpenDelay)
			return
		}
		if elapsed := now.Sub(st.QuickHoverSince); elapsed < skinStudioPopoverOpenDelay {
			c.After(skinStudioPopoverOpenDelay - elapsed)
			return
		}
		a.CloseTransientPopovers()
		st.QuickPopoverOpen = true
		st.QuickLeaveSince = time.Time{}
	}

	m := locales.In(c.Locale())
	activeSkin, hasActive := a.activeStudioSkin()
	ready := st.LoadErr == nil
	_, winH := c.Size()
	scrollMaxH := float32(268)
	if winH > 0 {
		scrollMaxH = min(scrollMaxH, max(float32(120), winH-180))
	}

	dismiss := func() {
		st.DismissQuickPopover()
		if st.RailHovered {
			st.QuickSuppressed = true
		}
		c.Invalidate()
	}

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "skin-studio-quick-popover",
		AnchorHandle: st.RailBtnHandle,
		Placement:    kit.PopoverRight,
		Align:        kit.PopoverAlignEnd,
		Width:        kit.PopoverWidthPanel,
		MaxHeight:    420,
		Surface:      kit.PopoverSurfacePanel,
		NoScroll:     true,
		Role:         ui.RoleDialog,
		Label:        m.SkinStudioTitle(),
		OnClose:      dismiss,
		OnCard: func(card ui.Element) {
			if st.RailHovered || card.Hovered() {
				st.QuickLeaveSince = time.Time{}
				return
			}
			if st.QuickLeaveSince.IsZero() {
				st.QuickLeaveSince = now
				c.After(skinStudioPopoverCloseDelay)
				return
			}
			if elapsed := now.Sub(st.QuickLeaveSince); elapsed < skinStudioPopoverCloseDelay {
				c.After(skinStudioPopoverCloseDelay - elapsed)
			} else {
				st.DismissQuickPopover()
				c.Invalidate()
			}
		},
		Header: func() {
			ui.Row(c.Key("skin-quick-header")).FillWidth().Padding(8, 8, 8, 12).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, icons.Palette).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, m.SkinStudioTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).
					TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
				moreBtn := ui.ButtonBase(c.Key("skin-quick-open-modal")).Height(24).Padding(0, 6).Radius(p.RSM).
					Center().Cursor(ui.CursorPointer).Label(m.SkinStudioOpenPanel())
				bg := ui.Transparent
				fg := p.InkMuted
				if moreBtn.Pressed() {
					bg = p.Elevated
					fg = p.Ink
				} else if moreBtn.Hovered() {
					bg = p.CardHover
					fg = p.Ink
				}
				p.Hover(moreBtn.Background(bg))
				moreBtn.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
						ui.Text(c, m.CommonMore()).FontSize(theme.FontCaption).TextColor(fg).SingleLine()
						ui.Icon(c, icons.Chevron).Size(12, 12).TextColor(fg).Shrink(0)
					})
				})
				moreBtn.OnClick(func() {
					a.openSkinStudio(c)
				})
			})
		},
		Body: func(_ ui.Element) {
			ui.Column(c.Key("skin-quick-body")).FillWidth().Padding(10).Gap(10).Children(func() {
				a.buildQuickSystemThemeSeg(c, p, m, ready, hasActive)

				if !ready {
					ui.Text(c, skinStudioErrorText(m, st.LoadErr)).FontSize(theme.FontCaption).TextColor(p.Danger)
					return
				}

				anim.NativeScroll(c, p, "skin-quick-scroll", &st.QuickScroll, anim.NativeScrollOptions{
					MaxHeight:     scrollMaxH,
					Shrink:        true,
					DisableBounce: true,
					Reduced:       a.ReduceMotion(c),
					TopInset:      2,
					BottomInset:   2,
				}, func() {
					skins := st.View.Skins
					ui.Column(c.Key("skin-quick-grid")).FillWidth().Gap(6).Children(func() {
						for start := 0; start < len(skins); start += 2 {
							ui.Row(c.Key(fmt.Sprintf("skin-quick-row-%d", start))).FillWidth().Gap(6).AlignItems(ui.Stretch).Children(func() {
								for col := 0; col < 2; col++ {
									idx := start + col
									if idx < len(skins) {
										sk := skins[idx]
										selected := hasActive && sk.ID == activeSkin.ID
										a.buildQuickSkinChip(c, p, m, sk, selected)
									} else {
										ui.Box(c).Grow(1).MinWidth(0)
									}
								}
							})
						}
					})
				})
			})
		},
	})
}

func (a *view) buildQuickSystemThemeSeg(c *ui.Context, p theme.Palette, m locales.Messages, ready, hasActive bool) {
	themeLabels := kit.ThemeOptionLabels(m)
	ui.Row(c.Key("skin-quick-sys-seg")).FillWidth().AlignItems(ui.Center).
		Radius(p.RBtn).Border(1, p.Line).Clip().Children(func() {
		for i, source := range kit.ThemeSources {
			src := source
			label := themeLabels[i]
			selected := !hasActive && string(src) == a.Prefs.Theme
			btn := ui.ButtonBase(c.Key("skin-quick-sys-"+string(src))).Grow(1).MinWidth(0).Height(theme.HeightMD).
				Padding(0, 6).Center().Label(label).Disabled(!ready)
			if i > 0 {
				btn.BorderWidth(0, 0, 0, 1).BorderColor(p.Line)
			}
			bg := ui.Transparent
			fg := p.InkMuted
			weight := theme.WeightRegular
			switch {
			case !ready:
				btn.Opacity(0.45)
			case selected:
				bg = p.AccentDim
				fg = p.Accent
				weight = theme.WeightSemibold
				btn.Cursor(ui.CursorPointer)
			case btn.Pressed():
				bg = p.Elevated
				fg = p.Ink
				btn.Cursor(ui.CursorPointer)
			case btn.Hovered():
				bg = p.CardHover
				fg = p.Ink
				btn.Cursor(ui.CursorPointer)
			default:
				btn.Cursor(ui.CursorPointer)
			}
			p.Hover(btn.Background(bg))
			btn.Children(func() {
				ui.Text(c, label).FontSize(theme.FontCaption).FontWeight(weight).TextColor(fg).SingleLine()
			})
			if ready {
				btn.OnClick(func() { a.chooseSkinStudioSystemTheme(src) })
			}
		}
	})
}

func (a *view) buildQuickSkinChip(c *ui.Context, p theme.Palette, m locales.Messages, skin skinstudio.StudioSkin, selected bool) {
	name := SkinStudioDisplayName(m, skin)
	btn := ui.ButtonBase(c.Key("skin-quick-item-"+skin.ID)).Grow(1).MinWidth(0).Height(34).
		Padding(0, 7, 0, 7).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(m.SkinStudioApply(name))
	bg := ui.Transparent
	borderCol := ui.Transparent
	fg := p.Ink
	weight := theme.WeightRegular
	switch {
	case selected:
		bg = p.AccentDim
		borderCol = p.Accent
		fg = p.Accent
		weight = theme.WeightMedium
	case btn.Pressed():
		bg = p.Elevated
		borderCol = p.LineSoft
	case btn.Hovered():
		bg = p.CardHover
		borderCol = p.LineSoft
	}
	p.Hover(btn.Background(bg).Border(1, borderCol))
	btn.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).MinWidth(0).Children(func() {
			buildQuickSkinSwatch(c, "skin-quick-sw-"+skin.ID, skin.ToSkin(), p.Line)
			ui.Text(c, name).FontSize(theme.FontCaption).FontWeight(weight).TextColor(fg).SingleLine().Grow(1).MinWidth(0)
			if selected {
				ui.Icon(c, icons.Check).Size(12, 12).TextColor(p.Accent).Shrink(0)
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

// buildQuickSkinSwatch 绘制 18×18 双栏迷你色块（左 42% 侧栏/渐变，右 58% 主底色与强调色点），直观区分浅/深与色调皮肤。
func buildQuickSkinSwatch(c *ui.Context, key string, skin skinstudio.Skin, border ui.Color) {
	res := skinstudio.ResolveSkinTokens(skin)
	col := func(tok, fallbackHex string) ui.Color {
		if rgba, ok := res.Colors[tok]; ok {
			return studioRGBAToUI(rgba)
		}
		return ui.Hex(fallbackHex)
	}
	sideBg := col("sidebar", skin.Colors.BgSidebar)
	mainBg := col("shell", skin.Colors.BgMain)
	accent := col("accent", skin.Colors.Accent)
	hasBD := skin.Backdrop != nil
	var bdFrom, bdTo ui.Color
	if hasBD {
		bdFrom = ui.Hex(skin.Backdrop.From)
		bdTo = ui.Hex(skin.Backdrop.To)
	}

	ui.Box(c.Key(key)).Size(18, 18).Shrink(0).Radius(5).Clip().Draw(func(painter *ui.Painter, r ui.Rect) {
		painter.Clip(r, 5, func() {
			painter.Fill(r, mainBg, 0)
			sideW := r.W * 0.42
			sideRect := ui.Rect{X: r.X, Y: r.Y, W: sideW, H: r.H}
			if hasBD {
				painter.FillGradient(sideRect, ui.LinearGradient{From: bdFrom, To: bdTo, Angle: 160, Oklab: true}, 0)
			} else {
				painter.Fill(sideRect, sideBg, 0)
			}
			painter.Fill(ui.Rect{X: r.X + sideW + 2.5, Y: r.Y + r.H - 6.5, W: 5.5, H: 3.5}, accent, 1.75)
		})
		painter.Stroke(ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: max(float32(0), r.W-1), H: max(float32(0), r.H-1)}, border, 4.5, 1)
	})
}
