// panel_skin_studio_cards.go 渲染换肤工坊自适应画廊网格、皮肤预览卡（悬停操作钮与选中内环）、虚线保存卡及全出血缩略图。
package skinstudio

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/skinstudio"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildSkinStudioGrid(c *ui.Context, p theme.Palette, m locales.Messages, cols int, active skinstudio.StudioSkin, hasActive bool) {
	skins := a.SkinStudio.View.Skins
	totalItems := len(skins) + 1 // 最后一项为「保存当前皮肤」虚线卡
	ui.Column(c.Key("skin-studio-grid")).FillWidth().Gap(skinStudioGridGap).Children(func() {
		for start := 0; start < totalItems; start += cols {
			ui.Row(c.Key(fmt.Sprintf("skin-row-%d", start))).FillWidth().Gap(skinStudioGridGap).AlignItems(ui.Stretch).Children(func() {
				for col := 0; col < cols; col++ {
					idx := start + col
					if idx < len(skins) {
						sk := skins[idx]
						selected := hasActive && sk.ID == active.ID
						a.buildSkinStudioCard(c, p, m, sk, selected)
					} else if idx == len(skins) {
						a.buildSkinStudioAddCard(c, p, m, active, hasActive)
					} else {
						ui.Box(c).Grow(1).MinWidth(0)
					}
				}
			})
		}
	})
}

func (a *view) buildSkinStudioCard(c *ui.Context, p theme.Palette, m locales.Messages, skin skinstudio.StudioSkin, selected bool) {
	name := SkinStudioDisplayName(m, skin)
	card := ui.Box(c.Key("skin-card-" + skin.ID)).Grow(1).MinWidth(0).
		Radius(p.RCard).Background(p.Card).Clip()
	hovered := card.Hovered()
	reveal := hovered || card.FocusWithin()

	borderCol := p.Line
	if selected || hovered {
		borderCol = p.Accent
	}
	p.Hover(card.Border(1, borderCol))
	if selected {
		card.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			inner := ui.Rect{X: r.X + 2, Y: r.Y + 2, W: max(float32(0), r.W-4), H: max(float32(0), r.H-4)}
			painter.Stroke(inner, p.AccentDim, max(float32(0), p.RCard-2), 2)
		})
	}

	nameRightPad := float32(10)
	if reveal {
		actionsW := float32(20)
		if !skin.IsReadOnly() {
			actionsW = 44
		}
		nameRightPad = 10 + actionsW + 6
	}
	reduced := a.ReduceMotion(c)

	card.Children(func() {
		choice := ui.ButtonBase(c.Key("skin-pick-" + skin.ID)).FillWidth().
			Cursor(ui.CursorPointer).Label(m.SkinStudioApply(name))
		choice.Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				buildSkinThumb(c, "skin-thumb-"+skin.ID, skin.ToSkin(), skinStudioThumbHeight)
				ui.Row(c).FillWidth().MinHeight(skinStudioNameHeight).Padding(6, nameRightPad, 6, 10).Gap(5).AlignItems(ui.Center).Children(func() {
					if skin.PluginID != "" {
						ui.Box(c.Key("skin-plugin-badge-" + skin.ID)).Shrink(0).Tooltip(skin.PluginID).Children(func() {
							ui.Icon(c, icons.Puzzle).Size(12, 12).TextColor(p.InkFaint)
						})
					}
					ui.Text(c, name).FontSize(theme.FontControl).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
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
			ui.Box(c).Absolute().Top(6).Right(6).Size(18, 18).Radius(9).
				Background(p.Accent).Center().IgnoreInput(true).Children(func() {
				ui.Icon(c, icons.Check).Size(12, 12).TextColor(p.OnAccent)
			})
		}

		// 复制/删除迷你圆按钮：常态透明、悬停或聚焦卡片时淡入（保持挂载以支持键盘焦点与测试点击）。
		actionsWrap := ui.Row(c.Key("skin-actions-" + skin.ID)).Absolute().Right(10).Bottom(8).
			Height(20).Gap(4).AlignItems(ui.Center)
		targetAlpha := float32(0)
		if reveal {
			targetAlpha = 1
		}
		alpha := anim.AnimateToOrJump(actionsWrap, "skin-actions-alpha", targetAlpha, anim.HoverFadeAnimation(), reduced)
		actionsWrap.Opacity(alpha)
		actionsWrap.Children(func() {
			kit.IconButton(c, p, kit.IconButtonSpec{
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
				kit.IconButton(c, p, kit.IconButtonSpec{
					Key:        "skin-del-" + skin.ID,
					Icon:       icons.Trash2,
					Label:      m.SkinStudioRemoveNamed(name),
					Tooltip:    m.SkinStudioRemove(),
					Size:       20,
					IconSize:   11,
					Radius:     10,
					Tone:       kit.IconToneSubtle,
					ShrinkZero: true,
					OnClick:    func() { a.SkinStudio.RemoveConfirm = &target },
				})
			}
		})
	})
}

func (a *view) buildSkinStudioAddCard(c *ui.Context, p theme.Palette, m locales.Messages, active skinstudio.StudioSkin, hasActive bool) {
	btn := ui.ButtonBase(c.Key("skin-save-current")).Grow(1).MinWidth(0).MinHeight(skinStudioAddMinHeight).
		Padding(8).Radius(p.RCard).BorderStyle(ui.BorderDashed).Center().
		Label(m.SkinStudioSaveCurrent()).Disabled(!hasActive)

	borderCol := p.Line
	fg := p.InkFaint
	bg := ui.Transparent
	if !hasActive {
		btn.Border(1, borderCol).Background(bg).Tooltip(m.SkinStudioSaveNeedsSkin()).Opacity(0.45)
	} else {
		btn.Cursor(ui.CursorPointer)
		if btn.Hovered() {
			borderCol = p.Accent
			fg = p.Accent
			bg = p.CardHover
		}
		p.Hover(btn.Border(1, borderCol).Background(bg))
	}
	btn.Children(func() {
		ui.Column(c).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, icons.Plus).Size(20, 20).TextColor(fg)
			ui.Text(c, m.SkinStudioSaveCurrent()).FontSize(theme.FontControl).TextColor(fg).SingleLine()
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
	})
}

// buildSkinThumb 对齐 Electron .skin-studio-thumb：全出血 84px 双栏缩略图（左 30% 侧栏/160° 渐变，右 70% 两条文字条与一颗强调色胶囊）。
func buildSkinThumb(c *ui.Context, key string, skin skinstudio.Skin, height float32) {
	res := skinstudio.ResolveSkinTokens(skin)
	col := func(tok, fallbackHex string) ui.Color {
		if rgba, ok := res.Colors[tok]; ok {
			return studioRGBAToUI(rgba)
		}
		return ui.Hex(fallbackHex)
	}
	sideBg := col("sidebar", skin.Colors.BgSidebar)
	mainBg := col("shell", skin.Colors.BgMain)
	inkMuted := col("ink-muted", skin.Colors.TextSecondary)
	inkFaint := col("ink-faint", skin.Colors.TextTertiary)
	accent := col("accent", skin.Colors.Accent)
	hasBD := skin.Backdrop != nil
	var bdFrom, bdTo ui.Color
	if hasBD {
		bdFrom = ui.Hex(skin.Backdrop.From)
		bdTo = ui.Hex(skin.Backdrop.To)
	}

	ui.Box(c.Key(key)).FillWidth().Height(height).Draw(func(painter *ui.Painter, r ui.Rect) {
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
