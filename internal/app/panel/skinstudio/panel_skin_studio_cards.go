// panel_skin_studio_cards.go 渲染换肤工坊自适应画廊网格、皮肤预览卡（悬停操作钮与选中内环）、虚线保存卡及全出血缩略图。
package skinstudio

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/skinstudio"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildSkinStudioGrid(p theme.Palette, m locales.Messages, cols int, active skinstudio.StudioSkin, hasActive bool) {
	skins := a.SkinStudio.View.Skins
	totalItems := len(skins) + 1 // 最后一项为「保存当前皮肤」虚线卡
	ui.Column().Key("skin-studio-grid").Style(s.Width(s.Fill), s.Gap(skinStudioGridGap)).Children(func() {
		for start := 0; start < totalItems; start += cols {
			ui.Row().Key(fmt.Sprintf("skin-row-%d", start)).Style(
				s.Width(s.Fill), s.Gap(skinStudioGridGap), s.Align(s.Stretch),
			).Children(func() {
				for col := 0; col < cols; col++ {
					idx := start + col
					if idx < len(skins) {
						sk := skins[idx]
						selected := hasActive && sk.ID == active.ID
						a.buildSkinStudioCard(p, m, sk, selected)
					} else if idx == len(skins) {
						a.buildSkinStudioAddCard(p, m, active, hasActive)
					} else {
						ui.Box().Style(s.Grow(1), s.MinWidth(0))
					}
				}
			})
		}
	})
}

func (a *view) buildSkinStudioCard(p theme.Palette, m locales.Messages, skin skinstudio.StudioSkin, selected bool) {
	name := SkinStudioDisplayName(m, skin)
	borderCol := p.Line
	if selected {
		borderCol = p.Accent
	}
	cardAttrs := []s.Attr{
		s.Grow(1), s.MinWidth(0),
		s.Radius(p.RCard), s.Background(p.Card), s.Overflow(s.Clip),
		s.BorderWidth(1), s.BorderColor(borderCol),
		theme.HoverAttr(p.Animating),
	}
	if !selected {
		cardAttrs = append(cardAttrs, s.Hover(s.BorderColor(p.Accent)))
	}
	card := ui.Box().Key("skin-card-" + skin.ID).Group().Style(cardAttrs...)
	if selected {
		card.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			inner := ui.Rect{X: r.X + 2, Y: r.Y + 2, W: max(float32(0), r.W-4), H: max(float32(0), r.H-4)}
			painter.Border(inner, p.AccentDim, 2, max(float32(0), p.RCard-2))
		})
	}

	actionsW := float32(20)
	if !skin.IsReadOnly() {
		actionsW = 44
	}
	revealRightPad := 10 + actionsW + 6

	card.Children(func() {
		choice := ui.ButtonBase().Key("skin-pick-"+skin.ID).Style(
			s.Width(s.Fill), s.Cursor(s.CursorPointer),
		).Label(m.SkinStudioApply(name))
		choice.Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				buildSkinThumb("skin-thumb-"+skin.ID, skin.ToSkin(), skinStudioThumbHeight)
				ui.Row().Style(
					s.Width(s.Fill), s.MinHeight(skinStudioNameHeight),
					s.Padding(6, 10, 6, 10),
					s.GroupHover(s.Padding(6, revealRightPad, 6, 10)),
					s.GroupFocusWithin(s.Padding(6, revealRightPad, 6, 10)),
					s.Gap(5), s.Align(s.Center),
				).Children(func() {
					if skin.PluginID != "" {
						ui.Box().Key("skin-plugin-badge-" + skin.ID).Style(s.NoShrink(true)).Tooltip(skin.PluginID).Children(func() {
							ui.Icon(icons.Puzzle).Style(s.Width(12), s.Height(12), s.TextColor(p.InkFaint))
						})
					}
					ui.Text(name).Style(s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
			})
		})
		choice.OnClick(func() {
			if !selected {
				id := skin.ID
				a.applySkinStudioID(&id)
			}
		})

		if selected {
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(6), s.Right(6), s.Width(18), s.Height(18), s.Radius(9),
				s.Background(p.Accent), s.Align(s.Center), s.Justify(s.Center),
			).IgnoreInput(true).Children(func() {
				ui.Icon(icons.Check).Style(s.Width(12), s.Height(12), s.TextColor(p.OnAccent))
			})
		}

		// 复制/删除迷你圆按钮：常态透明、悬停或聚焦卡片时淡入（保持挂载以支持键盘焦点与测试点击）。
		actionsWrap := ui.Row().Key("skin-actions-"+skin.ID).Style(
			s.Position(s.Absolute), s.Right(10), s.Bottom(8),
			s.Height(20), s.Gap(4), s.Align(s.Center),
			s.Opacity(0),
			s.GroupHover(s.Opacity(1)),
			s.GroupFocusWithin(s.Opacity(1)),
			theme.HoverAttr(p.Animating),
		)
		actionsWrap.Children(func() {
			kit.IconButton(p, kit.IconButtonSpec{
				Key:        "skin-copy-" + skin.ID,
				Icon:       icons.Copy,
				Label:      m.SkinStudioCopyNamed(name),
				Tooltip:    m.SkinStudioCopy(),
				Size:       20,
				IconSize:   11,
				Radius:     10,
				Tone:       kit.IconToneSubtle,
				ShrinkZero: true,
				OnClick:    func() { a.copySkinStudioJSON(m, skin) },
			})
			if !skin.IsReadOnly() {
				target := skin.Clone()
				kit.IconButton(p, kit.IconButtonSpec{
					Key:        "skin-del-" + skin.ID,
					Icon:       icons.Trash2,
					Label:      m.SkinStudioRemoveNamed(name),
					Tooltip:    m.SkinStudioRemove(),
					Size:       20,
					IconSize:   11,
					Radius:     10,
					Tone:       kit.IconToneSubtle,
					ShrinkZero: true,
					OnClick: func() {
						a.SkinStudio.RemoveConfirm = &target
						a.Signals.Notify(kit.DomainOverlays)
					},
				})
			}
		})
	})
}

func (a *view) buildSkinStudioAddCard(p theme.Palette, m locales.Messages, active skinstudio.StudioSkin, hasActive bool) {
	attrs := []s.Attr{
		s.Grow(1), s.MinWidth(0), s.MinHeight(skinStudioAddMinHeight),
		s.Padding(8), s.Radius(p.RCard),
		s.BorderWidth(1), s.BorderColor(p.Line), s.BorderStyle(s.Dashed),
		s.Background(s.Transparent),
		s.Align(s.Center), s.Justify(s.Center),
	}
	if !hasActive {
		attrs = append(attrs, s.Opacity(0.45))
	} else {
		attrs = append(attrs,
			s.Cursor(s.CursorPointer),
			s.Hover(s.BorderColor(p.Accent), s.Background(p.CardHover)),
			theme.HoverAttr(p.Animating),
		)
	}
	btn := ui.ButtonBase().Key("skin-save-current").Group().Style(attrs...).
		Label(m.SkinStudioSaveCurrent()).Disabled(!hasActive)
	if !hasActive {
		btn.Tooltip(m.SkinStudioSaveNeedsSkin())
	}
	btn.Children(func() {
		fgAttrs := []s.Attr{s.TextColor(p.InkFaint)}
		if hasActive {
			fgAttrs = append(fgAttrs, s.GroupHover(s.TextColor(p.Accent)))
		}
		ui.Column().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(icons.Plus).Style(append([]s.Attr{s.Width(20), s.Height(20)}, fgAttrs...)...)
			ui.Text(m.SkinStudioSaveCurrent()).Style(append([]s.Attr{s.FontSize(theme.FontControl), s.SingleLine(true)}, fgAttrs...)...)
		})
	})
	btn.OnClick(func() {
		if !hasActive {
			return
		}
		a.SkinStudio.ActionErr = nil
		baseName := SkinStudioDisplayName(m, active)
		if strings.TrimSpace(baseName) == "" {
			a.SkinStudio.SaveName = m.SkinStudioCurrentCopyName()
		} else {
			a.SkinStudio.SaveName = m.SkinStudioCopyName(baseName)
		}
		a.SkinStudio.SaveDialogOpen = true
		a.SkinStudio.SaveFocusPending = true
		a.Signals.Notify(kit.DomainOverlays)
	})
}

// buildSkinThumb 对齐 Electron .skin-studio-thumb：全出血 84px 双栏缩略图（左 30% 侧栏/160° 渐变，右 70% 两条文字条与一颗强调色胶囊）。
func buildSkinThumb(key string, skin skinstudio.Skin, height float32) {
	res := skinstudio.ResolveSkinTokens(skin)
	col := func(tok, fallbackHex string) s.Color {
		if rgba, ok := res.Colors[tok]; ok {
			return studioRGBAToUI(rgba)
		}
		return s.Hex(fallbackHex)
	}
	sideBg := col("sidebar", skin.Colors.BgSidebar)
	mainBg := col("shell", skin.Colors.BgMain)
	inkMuted := col("ink-muted", skin.Colors.TextSecondary)
	inkFaint := col("ink-faint", skin.Colors.TextTertiary)
	accent := col("accent", skin.Colors.Accent)
	hasBD := skin.Backdrop != nil
	var bdFrom, bdTo s.Color
	if hasBD {
		bdFrom = s.Hex(skin.Backdrop.From)
		bdTo = s.Hex(skin.Backdrop.To)
	}

	ui.Box().Key(key).Style(s.Width(s.Fill), s.Height(height)).Draw(func(painter *ui.Painter, r ui.Rect) {
		painter.Fill(r, mainBg, 0)

		sideW := r.W * 0.30
		sideRect := ui.Rect{X: r.X, Y: r.Y, W: sideW, H: r.H}
		if hasBD {
			painter.FillGradient(sideRect, ui.LinearGradient{From: bdFrom, To: bdTo, Angle: 160, Oklab: true}, 0)
		} else {
			painter.Fill(sideRect, sideBg, 0)
		}

		mx := r.X + sideW + 8
		mw := max(float32(12), r.W-sideW-16)
		painter.Fill(ui.Rect{X: mx, Y: r.Y + 10, W: mw * 0.70, H: 5}, inkMuted.Alpha(0.55), 2.5)
		painter.Fill(ui.Rect{X: mx, Y: r.Y + 20, W: mw * 0.45, H: 5}, inkFaint.Alpha(0.55), 2.5)
		painter.Fill(ui.Rect{X: mx, Y: r.Y + 34, W: min(float32(26), mw), H: 8}, accent, 4)
	})
}

// buildQuickSkinSwatch 绘制 18×18 双栏迷你色块（左 42% 侧栏/渐变，右 58% 主底色与强调色点），直观区分浅/深与色调皮肤。
func buildQuickSkinSwatch(key string, skin skinstudio.Skin, border s.Color) {
	res := skinstudio.ResolveSkinTokens(skin)
	col := func(tok, fallbackHex string) s.Color {
		if rgba, ok := res.Colors[tok]; ok {
			return studioRGBAToUI(rgba)
		}
		return s.Hex(fallbackHex)
	}
	sideBg := col("sidebar", skin.Colors.BgSidebar)
	mainBg := col("shell", skin.Colors.BgMain)
	accent := col("accent", skin.Colors.Accent)
	hasBD := skin.Backdrop != nil
	var bdFrom, bdTo s.Color
	if hasBD {
		bdFrom = s.Hex(skin.Backdrop.From)
		bdTo = s.Hex(skin.Backdrop.To)
	}

	ui.Box().Key(key).Style(s.Width(18), s.Height(18), s.NoShrink(true), s.Radius(5), s.Overflow(s.Clip)).Draw(func(painter *ui.Painter, r ui.Rect) {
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
		painter.Border(ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: max(float32(0), r.W-1), H: max(float32(0), r.H-1)}, border, 1, 4.5)
	})
}
