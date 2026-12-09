// panel_skin_studio.go 渲染居中的「换肤工坊」模态弹窗壳层、配色皮肤标题工具条、系统外观分段器与异常提示。
package skinstudio

import (
	"math"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	skinStudioThumbHeight   float32 = 84
	skinStudioNameHeight    float32 = 36
	skinStudioAddMinHeight  float32 = 122
	skinStudioGridGap       float32 = 12
	skinStudioCardMinWidth  float32 = 120
	skinStudioContentPadX   float32 = 16
	skinStudioModalMaxWidth float32 = 660
	skinStudioModalMaxH     float32 = 760
	skinStudioModalHeaderH  float32 = 48
)

// openSkinStudio 打开「换肤工坊」居中模态弹窗，并收起设置页、命令面板与瞬态弹层。
func (a *view) openSkinStudio() {
	a.CloseTransientPopovers()
	a.ClosePanelAddMenu()
	a.SkinStudio.DismissQuickPopover()
	a.Overlays.CmdKOpen = false
	a.Settings.SettingsOpen = false
	a.SkinStudio.DialogOpen = true
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
}

// SkinStudioGridCols 按 Electron CSS `repeat(auto-fill, minmax(min(100%, 120px), 1fr))` 与 12px 间距推导列数。
func SkinStudioGridCols(scrollW float32) int {
	if scrollW <= 0 {
		return 2
	}
	avail := scrollW - skinStudioContentPadX*2
	if avail < skinStudioCardMinWidth {
		return 1
	}
	cols := int((avail + skinStudioGridGap) / (skinStudioCardMinWidth + skinStudioGridGap))
	if cols < 1 {
		return 1
	}
	return cols
}

func skinStudioModalSize(winW, winH float32) (width, height float32) {
	margin := float32(64)
	switch {
	case winW < 520:
		margin = 16
	case winW < 760:
		margin = 24
	}
	width = min(winW-margin, skinStudioModalMaxWidth)
	if minW := min(winW, float32(320)); width < minW {
		width = minW
	}
	maxAvailH := max(float32(0), winH-32)
	if maxAvailH <= 0 {
		maxAvailH = winH
	}
	height = min(winH*0.86, skinStudioModalMaxH)
	if height > maxAvailH {
		height = maxAvailH
	}
	if minH := min(maxAvailH, float32(300)); height < minH {
		height = minH
	}
	return width, height
}

// buildSkinStudioOverlay 渲染「换肤工坊」模态弹窗：复用统一开关轨迹动效、半透明暗幕（保持底层换肤实时可见）与子弹窗关闭守卫。
func (a *view) buildSkinStudioOverlay(p theme.Palette) {
	c := ui.Current()
	winSize := c.Size()
	reducedFn := a.ReduceMotion
	openReader := func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.DialogOpen
	}
	track := &a.host.dialogTrack
	mounted, animating := theme.BindDialogMotion(track, openReader, reducedFn)
	ui.Watch(openReader, func(open, _ bool) {
		if open {
			sz := winSize.Peek()
			if sz.Width > 0 && sz.Width < kit.CompactWindowWidth && a.SidebarOpen {
				a.SidebarOpen = false
				a.Signals.Notify(kit.DomainLayout)
			}
		}
	})
	ui.Watch(mounted.Get, func(isMounted, _ bool) {
		if !isMounted {
			a.SkinStudio.SuppressBackdropPress = false
		}
	})

	ui.Show(mounted.Get, func() {
		m := locales.In(c.Locale())
		scrimAlpha := kit.LerpFloat32(0.40, 0.50, p.DarkMix)
		leavingReader := func() bool { return !openReader() }

		ui.Overlay(func() {
			backdrop := ui.Box().Key("skin-studio-backdrop").Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			).IgnoreInput(leavingReader).AccessHidden(leavingReader)
			backdrop.OnPress(func(down bool) {
				if !down {
					a.SkinStudio.SuppressBackdropPress = false
					return
				}
				if !a.SkinStudio.DialogOpen || a.hasSkinStudioChildDialog() {
					a.SkinStudio.SuppressBackdropPress = true
					return
				}
				if !a.SkinStudio.SuppressBackdropPress {
					a.SkinStudio.DialogOpen = false
					a.Signals.Notify(kit.DomainOverlays)
				}
			})
			backdrop.Draw(func(painter *ui.Painter, r ui.Rect) {
				cur, moving, _ := track.Sample(painter.Now())
				if moving {
					painter.RepaintNext()
				}
				if cur <= kit.DialogOverlayEpsilon {
					return
				}
				painter.Fill(r, s.RGBA(0, 0, 0, scrimAlpha*cur), 0)
			})
			theme.BindDialogBackdropRepaint(backdrop, openReader, animating)

			card := ui.Column().Key("skin-studio-dialog").Style(
				s.Position(s.Absolute),
				s.Left(func() s.Length {
					sz := winSize.Get()
					w, _ := skinStudioModalSize(sz.Width, sz.Height)
					return s.Px(float32(math.Round(float64((sz.Width - w) / 2))))
				}),
				s.Top(func() s.Length {
					sz := winSize.Get()
					_, h := skinStudioModalSize(sz.Width, sz.Height)
					return s.Px(float32(math.Round(float64((sz.Height - h) / 2))))
				}),
				s.Width(func() s.Length {
					sz := winSize.Get()
					w, _ := skinStudioModalSize(sz.Width, sz.Height)
					return s.Px(w)
				}),
				s.Height(func() s.Length {
					sz := winSize.Get()
					_, h := skinStudioModalSize(sz.Width, sz.Height)
					return s.Px(h)
				}),
				s.Radius(p.RDialog),
				s.Background(p.Shell),
				s.BorderWidth(1), s.BorderColor(p.LineSoft),
				s.Overflow(s.Clip),
				theme.DialogShadowAttr(p.DarkMix),
			).Role(ui.RoleDialog).Label(m.SkinStudioTitle()).
				IgnoreInput(leavingReader).AccessHidden(leavingReader)
			theme.BindDialogModalGate(leavingReader, backdrop, card)

			ui.Effect(func() {
				if animating.Get() || !openReader() {
					card.Effect(theme.DialogScaleFadeEffect(track, theme.DialogEffectMargin))
				} else {
					card.Effect(nil)
				}
			})

			// backdrop 覆盖整屏拦截卡片外点击；不用 card.OnPressOutside，避免点击浮在更上层的 Toast 时误关弹窗。
			card.OverlayShortcut(0, ui.KeyEscape, func() {
				if a.SkinStudio.DialogOpen && !a.hasSkinStudioChildDialog() {
					a.SkinStudio.DialogOpen = false
					a.Signals.Notify(kit.DomainOverlays)
				}
			})

			card.Children(func() {
				header := ui.Row().Key("skin-studio-modal-header").Style(
					s.Height(skinStudioModalHeaderH), s.NoShrink(true), s.Width(s.Fill),
					s.Align(s.Center), s.Padding(0, 10, 0, 16), s.Gap(8),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Line),
				)
				if runtime.GOOS == "darwin" {
					header.DragWindow()
				}
				header.Children(func() {
					ui.Icon(icons.Palette).Style(s.Width(16), s.Height(16), s.TextColor(p.InkMuted), s.NoShrink(true))
					ui.Text(m.SkinStudioTitle()).Style(
						s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold),
						s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					)
					ui.Spacer()
					kit.IconButton(p, kit.IconButtonSpec{
						Key:      "skin-studio-close",
						Icon:     icons.Close,
						Label:    m.SettingsCloseTooltip(),
						Tooltip:  m.SettingsCloseTooltip(),
						Size:     30,
						IconSize: 15,
						Radius:   p.RBtn,
						Tone:     kit.IconToneMuted,
						OnClick: func() {
							if !a.SkinStudio.DialogOpen {
								return
							}
							a.SkinStudio.DialogOpen = false
							a.Signals.Notify(kit.DomainOverlays)
						},
					})
				})
				a.buildSkinStudioBody(p, winSize)
			})
		})
	})
}

func (a *view) buildSkinStudioBody(p theme.Palette, winSize ui.Reader[ui.Size]) {
	c := ui.Current()
	m := locales.In(c.Locale())
	reduced := a.ReduceMotion() || p.Reduced

	var scrollSize ui.Reader[ui.Size]
	anim.NativeScroll(p, "skin-studio-scroll", kit.EnsureScroll(&a.SkinStudio.Scroll), anim.NativeScrollOptions{
		Reduced:     reduced,
		TopInset:    6,
		BottomInset: 6,
		OnScrollElement: func(sc ui.Element) {
			scrollSize = sc.Size()
		},
	}, func() {
		colsMemo := ui.NewMemo(func() int {
			var w float32
			if scrollSize != nil {
				w = scrollSize.Get().Width
			}
			if w <= 0 {
				sz := winSize.Get()
				dw, _ := skinStudioModalSize(sz.Width, sz.Height)
				w = max(float32(0), dw-2)
			}
			return SkinStudioGridCols(w)
		})
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainOverlays)
			_ = a.Signals.Watch(kit.DomainTheme)
			cols := colsMemo.Get()
			activeSkin, hasActive := a.activeStudioSkin()
			ready := a.SkinStudio.LoadErr == nil

			ui.Column().Key("skin-studio-content").Style(
				s.Width(s.Fill), s.Padding(14, skinStudioContentPadX, 24, skinStudioContentPadX), s.Gap(14),
			).Children(func() {
				// 顶部「首页背景与质感」独立卡片：全局背景图、7 滤镜、5 档浓度、位置开关与无偏色磨砂质感。
				a.buildSkinStudioBackdropCard(p, m)

				// 配色皮肤分区：无外层卡片框，直接铺在弹窗页面底色上（对齐 .skin-studio-skins）。
				ui.Column().Key("skin-studio-skins").Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
					a.buildSkinStudioHead(p, m, ready, hasActive)
					a.buildSkinStudioSystemThemeRow(p, m, ready, hasActive)

					if a.SkinStudio.LoadErr != nil {
						a.buildSkinStudioProblemBanner(p, m)
					}
					if a.SkinStudio.ActionErr != nil && !a.hasSkinStudioChildDialog() {
						ui.Text(skinStudioErrorText(m, a.SkinStudio.ActionErr)).Style(
							s.FontSize(theme.FontControl), s.TextColor(p.Danger),
						)
					}

					if ready {
						a.buildSkinStudioGrid(p, m, cols, activeSkin, hasActive)
					}
				})
			})
		})
	})
}

func (a *view) buildSkinStudioHead(p theme.Palette, m locales.Messages, ready, hasActive bool) {
	ui.Row().Key("skin-studio-head").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(m.SkinStudioSkinsTitle()).Style(s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold), s.TextColor(p.InkMuted))
		ui.Spacer()
		ui.Row().Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
			kit.IconButton(p, kit.IconButtonSpec{
				Key:      "skin-act-ai",
				Icon:     icons.Paintbrush,
				Label:    m.SkinStudioAi(),
				Tooltip:  m.SkinStudioAi(),
				Size:     theme.HeightMD,
				IconSize: 15,
				Radius:   p.RCard,
				Tone:     kit.IconToneAccent,
				OnClick:  func() { a.draftAISkinDesign(m) },
			})
			kit.IconButton(p, kit.IconButtonSpec{
				Key:      "skin-act-import",
				Icon:     icons.ClipboardPaste,
				Label:    m.SkinStudioImport(),
				Tooltip:  m.SkinStudioImport(),
				Size:     theme.HeightMD,
				IconSize: 15,
				Radius:   p.RCard,
				Tone:     kit.IconToneAccent,
				Disabled: !ready,
				OnClick: func() {
					a.SkinStudio.ActionErr = nil
					a.SkinStudio.ImportSource = ""
					a.SkinStudio.ImportDialogOpen = true
					a.SkinStudio.ImportFocusPend = true
					a.Signals.Notify(kit.DomainOverlays)
				},
			})
			kit.IconButton(p, kit.IconButtonSpec{
				Key:      "skin-act-restore",
				Icon:     icons.RotateCcw,
				Label:    m.SkinStudioRestore(),
				Tooltip:  m.SkinStudioRestore(),
				Size:     theme.HeightMD,
				IconSize: 15,
				Radius:   p.RCard,
				Tone:     kit.IconToneAccent,
				Disabled: !ready || !hasActive,
				OnClick:  func() { a.applySkinStudioID(nil) },
			})
		})
	})
}

// buildSkinStudioSystemThemeRow 渲染标签紧邻连通三态分段器（对齐 .skin-studio-row + .skin-studio-seg）。
func (a *view) buildSkinStudioSystemThemeRow(p theme.Palette, m locales.Messages, ready, hasActive bool) {
	themeLabels := kit.ThemeOptionLabels(m)
	ui.Row().Key("skin-studio-default-row").Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(12)).Children(func() {
		ui.Text(m.SkinStudioSystemTheme()).Style(s.FontSize(theme.FontControl), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
		ui.Row().Key("skin-studio-seg").Style(
			s.Align(s.Center), s.Radius(p.RBtn), s.BorderWidth(1), s.BorderColor(p.Line),
			s.Overflow(s.Clip), s.NoShrink(true),
		).Children(func() {
			for i, source := range kit.ThemeSources {
				src := source
				label := themeLabels[i]
				selected := !hasActive && string(src) == a.Prefs.Theme
				attrs := []s.Attr{
					s.Height(theme.HeightDefault), s.Padding(0, 12),
					s.Align(s.Center), s.Justify(s.Center),
					theme.HoverAttr(p.Animating),
				}
				if i > 0 {
					attrs = append(attrs, s.BorderWidth(0, 0, 0, 1), s.BorderColor(p.Line))
				}
				fg := p.Ink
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
						s.Background(s.Transparent),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(p.CardHover)),
						s.Pressed(s.Background(p.Elevated)),
					)
				}
				btn := ui.ButtonBase().Key("skin-sys-theme-" + string(src)).Style(attrs...).Label(label).Disabled(!ready)
				btn.Children(func() {
					ui.Text(label).Style(s.FontSize(theme.FontTitle), s.FontWeight(weight), s.TextColor(fg), s.SingleLine(true))
				})
				if ready {
					btn.OnClick(func() { a.chooseSkinStudioSystemTheme(src) })
				}
			}
		})
	})
}

func (a *view) buildSkinStudioProblemBanner(p theme.Palette, m locales.Messages) {
	ui.Column().Key("skin-studio-problem").Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Start)).Children(func() {
		ui.Text(m.SkinStudioLoadFailed()).Style(s.FontSize(theme.FontControl), s.TextColor(p.Danger))
		ui.Text(skinStudioErrorText(m, a.SkinStudio.LoadErr)).Style(s.FontSize(theme.FontControl), s.TextColor(p.InkMuted))
		kit.PanelActionButton("skin-studio-retry", m.SkinStudioRetry(), p, a.reloadSkinStudio)
	})
}
