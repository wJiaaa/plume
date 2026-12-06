// panel_skin_studio.go 渲染居中的「换肤工坊」模态弹窗壳层、配色皮肤标题工具条、系统外观分段器与异常提示。
package skinstudio

import (
	"math"
	"runtime"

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
func (a *view) openSkinStudio(c *ui.Context) {
	a.CloseTransientPopovers()
	a.ClosePanelAddMenu()
	a.SkinStudio.DismissQuickPopover()
	a.Overlays.CmdKOpen = false
	a.Settings.SettingsOpen = false
	a.SkinStudio.DialogOpen = true
	if c != nil {
		c.Invalidate()
	}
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
func (a *view) buildSkinStudioOverlay(c *ui.Context, p theme.Palette) {
	winW, winH := c.Size()
	reduced := a.ReduceMotion(c)
	track, progress, moving := kit.DialogOverlayMotion(c, "skin-studio-overlay-open", a.SkinStudio.DialogOpen, reduced)
	if a.SkinStudio.DialogOpen && winW > 0 && winW < kit.CompactWindowWidth && a.SidebarOpen {
		a.SidebarOpen = false
	}
	if !a.SkinStudio.DialogOpen && !moving && progress <= kit.DialogOverlayEpsilon {
		a.SkinStudio.SuppressBackdropPress = false
		return
	}

	leaving := !a.SkinStudio.DialogOpen
	m := locales.In(c.Locale())
	dialogW, dialogH := skinStudioModalSize(winW, winH)
	scrimAlpha := kit.LerpFloat32(0.40, 0.50, p.DarkMix)

	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("skin-studio-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0)
		backdropPressed := false
		if leaving {
			backdrop.IgnoreInput(true).AccessHidden(true)
		} else {
			backdropPressed = backdrop.Pressed()
		}
		backdrop.Draw(func(painter *ui.Painter, r ui.Rect) {
			cur, animating, _ := track.Sample(painter.Now())
			if animating {
				painter.AnimationFrame()
			}
			if cur <= kit.DialogOverlayEpsilon {
				return
			}
			painter.Fill(r, ui.RGBA(0, 0, 0, scrimAlpha*cur), 0)
		})

		left := float32(math.Round(float64((winW - dialogW) / 2)))
		top := float32(math.Round(float64((winH - dialogH) / 2)))
		card := ui.Column(c.Key("skin-studio-dialog")).Absolute().Left(left).Top(top).
			Size(dialogW, dialogH).Radius(p.RDialog).Background(p.Shell).Border(1, p.LineSoft).Clip().
			Role(ui.RoleDialog).Label(m.SkinStudioTitle())
		if leaving {
			card.IgnoreInput(true).AccessHidden(true)
		} else {
			card.Modal()
		}
		fx := kit.DialogOverlayEffect(track, progress, moving)
		p.CacheLayerIf(card, fx != nil)
		kit.ApplyDialogShadow(card, p)
		card.Effect(fx)

		// backdrop 覆盖整屏拦截卡片外点击；不用 card.PressedOutside()，避免点击浮在更上层的 Toast 时误关弹窗。
		// 当保存/导入/删除确认子弹窗开启时锁存 SuppressBackdropPress 至松手，避免子弹窗关闭同一次按压穿透关闭主弹窗。
		hasChild := a.hasSkinStudioChildDialog()
		if hasChild && backdropPressed {
			a.SkinStudio.SuppressBackdropPress = true
		} else if !backdropPressed {
			a.SkinStudio.SuppressBackdropPress = false
		}
		if !leaving && !hasChild {
			if (backdropPressed && !a.SkinStudio.SuppressBackdropPress) || card.OverlayShortcut(0, ui.KeyEscape) {
				a.SkinStudio.DialogOpen = false
				c.Invalidate()
			}
		}

		card.Children(func() {
			header := ui.Row(c.Key("skin-studio-modal-header")).Height(skinStudioModalHeaderH).Shrink(0).FillWidth().
				AlignItems(ui.Center).Padding(0, 10, 0, 16).Gap(8).
				BorderWidth(0, 0, 1, 0).BorderColor(p.Line)
			if runtime.GOOS == "darwin" {
				header.DragWindow()
			}
			header.Children(func() {
				ui.Icon(c, icons.Palette).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, m.SkinStudioTitle()).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).
					TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
				ui.Spacer(c)
				kit.IconButton(c, p, kit.IconButtonSpec{
					Key:      "skin-studio-close",
					Icon:     icons.Close,
					Label:    m.SettingsCloseTooltip(),
					Tooltip:  m.SettingsCloseTooltip(),
					Size:     30,
					IconSize: 15,
					Radius:   p.RBtn,
					Tone:     kit.IconToneMuted,
					OnClick: func() {
						if leaving {
							return
						}
						a.SkinStudio.DialogOpen = false
					},
				})
			})
			a.buildSkinStudioBody(c, p, max(float32(0), dialogW-2))
		})
	})
}

func (a *view) buildSkinStudioBody(c *ui.Context, p theme.Palette, fallbackW float32) {
	m := locales.In(c.Locale())
	activeSkin, hasActive := a.activeStudioSkin()
	ready := a.SkinStudio.LoadErr == nil

	var scrollW float32
	anim.NativeScroll(c, p, "skin-studio-scroll", &a.SkinStudio.Scroll, anim.NativeScrollOptions{
		Reduced:     a.ReduceMotion(c),
		TopInset:    6,
		BottomInset: 6,
		OnScrollElement: func(sc ui.Element) {
			scrollW = sc.Bounds().W
		},
	}, func() {
		if scrollW <= 0 && fallbackW > 0 {
			scrollW = fallbackW
		}
		cols := SkinStudioGridCols(scrollW)
		ui.Column(c.Key("skin-studio-content")).FillWidth().Padding(14, skinStudioContentPadX, 24, skinStudioContentPadX).Gap(14).Children(func() {
			// 顶部「首页背景与质感」独立卡片：全局背景图、7 滤镜、5 档浓度、位置开关与无偏色磨砂质感。
			a.buildSkinStudioBackdropCard(c, p, m)

			// 配色皮肤分区：无外层卡片框，直接铺在弹窗页面底色上（对齐 .skin-studio-skins）。
			ui.Column(c.Key("skin-studio-skins")).FillWidth().Gap(12).Children(func() {
				a.buildSkinStudioHead(c, p, m, ready, hasActive)
				a.buildSkinStudioSystemThemeRow(c, p, m, ready, hasActive)

				if a.SkinStudio.LoadErr != nil {
					a.buildSkinStudioProblemBanner(c, p, m)
				}
				if a.SkinStudio.ActionErr != nil && !a.hasSkinStudioChildDialog() {
					ui.Text(c, skinStudioErrorText(m, a.SkinStudio.ActionErr)).
						FontSize(theme.FontControl).TextColor(p.Danger)
				}

				if ready {
					a.buildSkinStudioGrid(c, p, m, cols, activeSkin, hasActive)
				}
			})
		})
	})
}

func (a *view) buildSkinStudioHead(c *ui.Context, p theme.Palette, m locales.Messages, ready, hasActive bool) {
	ui.Row(c.Key("skin-studio-head")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, m.SkinStudioSkinsTitle()).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.InkMuted)
		ui.Spacer(c)
		ui.Row(c).AlignItems(ui.Center).Gap(2).Shrink(0).Children(func() {
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:      "skin-act-ai",
				Icon:     icons.Paintbrush,
				Label:    m.SkinStudioAi(),
				Tooltip:  m.SkinStudioAi(),
				Size:     theme.HeightMD,
				IconSize: 15,
				Radius:   p.RCard,
				Tone:     kit.IconToneAccent,
				OnClick:  func() { a.draftAISkinDesign(c, m) },
			})
			kit.IconButton(c, p, kit.IconButtonSpec{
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
				},
			})
			kit.IconButton(c, p, kit.IconButtonSpec{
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
func (a *view) buildSkinStudioSystemThemeRow(c *ui.Context, p theme.Palette, m locales.Messages, ready, hasActive bool) {
	themeLabels := kit.ThemeOptionLabels(m)
	ui.Row(c.Key("skin-studio-default-row")).FillWidth().Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Text(c, m.SkinStudioSystemTheme()).FontSize(theme.FontControl).TextColor(p.InkFaint).SingleLine().Shrink(0)
		ui.Row(c.Key("skin-studio-seg")).AlignItems(ui.Center).Radius(p.RBtn).Border(1, p.Line).Clip().Shrink(0).Children(func() {
			for i, source := range kit.ThemeSources {
				src := source
				label := themeLabels[i]
				selected := !hasActive && string(src) == a.Prefs.Theme
				btn := ui.ButtonBase(c.Key("skin-sys-theme-"+string(src))).Height(theme.HeightDefault).
					Padding(0, 12).Center().Label(label).Disabled(!ready)
				if i > 0 {
					btn.BorderWidth(0, 0, 0, 1).BorderColor(p.Line)
				}
				bg := ui.Transparent
				fg := p.Ink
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
					btn.Cursor(ui.CursorPointer)
				case btn.Hovered():
					bg = p.CardHover
					btn.Cursor(ui.CursorPointer)
				default:
					btn.Cursor(ui.CursorPointer)
				}
				p.Hover(btn.Background(bg))
				btn.Children(func() {
					ui.Text(c, label).FontSize(theme.FontTitle).FontWeight(weight).TextColor(fg).SingleLine()
				})
				if ready {
					btn.OnClick(func() { a.chooseSkinStudioSystemTheme(src) })
				}
			}
		})
	})
}

func (a *view) buildSkinStudioProblemBanner(c *ui.Context, p theme.Palette, m locales.Messages) {
	ui.Column(c.Key("skin-studio-problem")).FillWidth().Gap(10).AlignItems(ui.Start).Children(func() {
		ui.Text(c, m.SkinStudioLoadFailed()).FontSize(theme.FontControl).TextColor(p.Danger)
		ui.Text(c, skinStudioErrorText(m, a.SkinStudio.LoadErr)).FontSize(theme.FontControl).TextColor(p.InkMuted)
		kit.PanelActionButton(c, "skin-studio-retry", m.SkinStudioRetry(), p, a.reloadSkinStudio)
	})
}
