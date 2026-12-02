// panel_skin_studio.go 渲染右侧「换肤工坊」原生面板（系统外观三态、2 列缩略图画廊与动作工具条）。
package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/skinstudio"
	"plume/internal/ui/action"
	"plume/internal/ui/theme"
)

// openSkinStudioPanel 单实例打开或聚焦右侧「换肤工坊」面板；若已弹出为独立窗口则直接聚焦它。
func (a *app) openSkinStudioPanel(c *ui.Context) {
	a.closePanelAddMenu()
	for _, pw := range a.panelWindows {
		if pw != nil && pw.tab != nil && pw.tab.kind == panelSkinStudio && pw.win != nil {
			pw.win.Focus()
			return
		}
	}
	if existing := a.findPanelTabByKind(panelSkinStudio); existing != nil {
		a.dropActiveStartTab()
		a.panelOpen = true
		a.activePanelTabID = existing.id
		a.syncCurrentSessionPanelPersistence()
		if c != nil {
			c.Invalidate()
		}
		return
	}
	a.nextPanelTabID++
	tab := &panelTab{
		id:   a.nextPanelTabID,
		kind: panelSkinStudio,
	}
	a.panelOpen = true
	a.insertPanelTab(tab)
	a.syncCurrentSessionPanelPersistence()
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) buildSkinStudioPane(c *ui.Context, _ *panelTab, p palette) {
	m := locales.In(c.Locale())
	activeSkin, hasActive := a.activeStudioSkin()
	ready := a.skinStudio.loadErr == nil

	scroll := ui.Scroll(c.Key("skin-studio-scroll")).Grow(1).MinHeight(0).FillWidth().
		TrackScroll(&a.skinStudio.scroll).
		ScrollbarStyle(plumeSubtleScrollbarStyle(p, 8))
	scrollW := scroll.Bounds().W
	cols := 2
	if scrollW > 0 && scrollW < 290 {
		cols = 1
	}

	scroll.Children(func() {
		ui.Column(c.Key("skin-studio-content")).FillWidth().Padding(16, 16, 24, 16).Gap(14).Children(func() {
			ui.Column(c).FillWidth().Gap(3).Children(func() {
				ui.Text(c, m.SkinStudioTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.ink)
				ui.Text(c, m.SkinStudioDesc()).FontSize(theme.FontCaption).TextColor(p.inkMuted)
			})

			// 主区块卡片：标题操作条 + 系统外观三态 + 画廊网格。
			ui.Column(c.Key("skin-studio-card")).FillWidth().Padding(14).Gap(12).
				Radius(p.rCard).Border(1, p.line).Background(p.card).Children(func() {
				// 标题与右上角操作图标（AI 设计、导入、恢复原外观）。
				ui.Row(c.Key("skin-studio-head")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, m.SkinStudioSkinsTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).TextColor(p.inkMuted)
					ui.Spacer(c)
					ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
						iconButton(c, p, iconButtonSpec{
							key:      "skin-act-ai",
							icon:     iconPaintbrush,
							label:    m.SkinStudioAi(),
							tooltip:  m.SkinStudioAi(),
							size:     26,
							iconSize: 14,
							radius:   p.rBtn,
							onClick:  func() { a.draftAISkinDesign(c, m) },
						})
						iconButton(c, p, iconButtonSpec{
							key:      "skin-act-import",
							icon:     iconClipboardPaste,
							label:    m.SkinStudioImport(),
							tooltip:  m.SkinStudioImport(),
							size:     26,
							iconSize: 14,
							radius:   p.rBtn,
							disabled: !ready,
							onClick: func() {
								a.skinStudio.actionErr = nil
								a.skinStudio.importSource = ""
								a.skinStudio.importDialogOpen = true
								a.skinStudio.importFocusPend = true
							},
						})
						iconButton(c, p, iconButtonSpec{
							key:      "skin-act-restore",
							icon:     iconRotateCcw,
							label:    m.SkinStudioRestore(),
							tooltip:  m.SkinStudioRestore(),
							size:     26,
							iconSize: 14,
							radius:   p.rBtn,
							disabled: !ready || !hasActive,
							onClick:  func() { a.applySkinStudioID(nil) },
						})
					})
				})

				// 系统外观三态行（未应用工坊皮肤时高亮当前系统偏好，应用工坊皮肤时三态均不选中）。
				a.buildSkinStudioSystemThemeRow(c, p, m, ready, hasActive)

				// 坏库错误与重试卡片。
				if a.skinStudio.loadErr != nil {
					a.buildSkinStudioProblemBanner(c, p, m)
				}
				if a.skinStudio.actionErr != nil && !a.hasSkinStudioDialog() {
					ui.Text(c, skinStudioErrorText(m, a.skinStudio.actionErr)).
						FontSize(theme.FontCaption).TextColor(p.danger)
				}

				// 2 列（窄窗 1 列）缩略图画廊 + 末尾「保存当前皮肤」虚线卡。
				if ready {
					a.buildSkinStudioGrid(c, p, m, cols, activeSkin, hasActive)
				}
			})
		})
	})
}

func (a *app) buildSkinStudioSystemThemeRow(c *ui.Context, p palette, m locales.Messages, ready, hasActive bool) {
	themeLabels := themeOptionLabels(m)
	ui.Row(c.Key("skin-studio-default-row")).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, m.SkinStudioSystemTheme()).FontSize(theme.FontCaption).TextColor(p.inkFaint)
		ui.Spacer(c)
		ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
			for i, source := range themeSources {
				src := source
				selected := !hasActive && string(src) == a.prefs.Theme
				action.Chip(c, p.core, action.ChipSpec{
					Key:      "skin-sys-theme-" + string(src),
					Label:    themeLabels[i],
					Selected: selected,
					Accent:   true,
					Disabled: !ready,
					OnClick:  func() { a.chooseSkinStudioSystemTheme(src) },
				})
			}
		})
	})
}

func (a *app) buildSkinStudioProblemBanner(c *ui.Context, p palette, m locales.Messages) {
	ui.Column(c.Key("skin-studio-problem")).FillWidth().Padding(10, 12).Gap(6).
		Radius(p.rBtn).Border(1, p.danger.Alpha(0.35)).Background(p.danger.Alpha(0.08)).Children(func() {
		ui.Text(c, m.SkinStudioLoadFailed()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.danger)
		ui.Text(c, skinStudioErrorText(m, a.skinStudio.loadErr)).FontSize(theme.FontCaption).TextColor(p.inkMuted)
		ui.Row(c).Children(func() {
			a.panelActionButton(c, "skin-studio-retry", m.SkinStudioRetry(), p, a.reloadSkinStudio)
		})
	})
}

func (a *app) buildSkinStudioGrid(c *ui.Context, p palette, m locales.Messages, cols int, active skinstudio.StudioSkin, hasActive bool) {
	skins := a.skinStudio.view.Skins
	totalItems := len(skins) + 1 // 最后一项为「保存当前皮肤」卡片
	ui.Column(c.Key("skin-studio-grid")).FillWidth().Gap(8).Children(func() {
		for start := 0; start < totalItems; start += cols {
			ui.Row(c.Key(fmt.Sprintf("skin-row-%d", start))).FillWidth().Gap(8).AlignItems(ui.Stretch).Children(func() {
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

func (a *app) buildSkinStudioCard(c *ui.Context, p palette, m locales.Messages, skin skinstudio.StudioSkin, selected bool) {
	name := skinStudioDisplayName(m, skin)
	borderCol := p.line
	if selected {
		borderCol = p.accent
	}
	card := ui.Column(c.Key("skin-card-"+skin.ID)).Grow(1).MinWidth(0).Padding(8).Gap(7).
		Radius(p.rBtn).Border(1, borderCol).Background(p.shell)
	if card.Hovered() && !selected {
		card.Border(1, p.ink.Alpha(0.22))
	}
	p.hover(card)

	card.Children(func() {
		// 上半部缩略图预览区作为切换皮肤的主点击目标，避免与底部复制/删除按钮嵌套冲突。
		choice := ui.ButtonBase(c.Key("skin-pick-" + skin.ID)).FillWidth().Cursor(ui.CursorPointer).
			Label(m.SkinStudioApply(name)).Tooltip(m.SkinStudioApply(name))
		choice.Children(func() {
			ui.Box(c).FillWidth().Children(func() {
				buildSkinThumb(c, "skin-thumb-"+skin.ID, skin.ToSkin(), 54, p.rSM)
				if selected {
					ui.Box(c).Absolute().Top(5).Right(5).Size(18, 18).Radius(p.rXS).
						Background(p.accent).Center().Children(func() {
						ui.Icon(c, iconCheck).Size(11, 11).TextColor(p.onAccent)
					})
				}
			})
		})
		choice.OnClick(func() {
			if !selected {
				id := skin.ID
				a.applySkinStudioID(&id)
			}
		})

		// 底部名称与迷你操作按钮（复制 / 自定义皮肤专属删除）。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			nameBtn := ui.ButtonBase(c.Key("skin-name-pick-" + skin.ID)).Grow(1).MinWidth(0).
				Cursor(ui.CursorPointer).Label(m.SkinStudioApply(name))
			nameBtn.Children(func() {
				ui.Text(c, name).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
					TextColor(p.ink).SingleLine()
			})
			nameBtn.OnClick(func() {
				if !selected {
					id := skin.ID
					a.applySkinStudioID(&id)
				}
			})

			iconButton(c, p, iconButtonSpec{
				key:        "skin-copy-" + skin.ID,
				icon:       iconCopy,
				label:      m.SkinStudioCopyNamed(name),
				tooltip:    m.SkinStudioCopy(),
				size:       20,
				iconSize:   11,
				radius:     p.rXS,
				shrinkZero: true,
				onClick:    func() { a.copySkinStudioJSON(m, skin) },
			})
			if !skin.Builtin {
				target := skin.Clone()
				iconButton(c, p, iconButtonSpec{
					key:        "skin-del-" + skin.ID,
					icon:       iconTrash2,
					label:      m.SkinStudioRemoveNamed(name),
					tooltip:    m.SkinStudioRemove(),
					size:       20,
					iconSize:   11,
					radius:     p.rXS,
					shrinkZero: true,
					onClick:    func() { a.skinStudio.removeConfirm = &target },
				})
			}
		})
	})
}

func (a *app) buildSkinStudioAddCard(c *ui.Context, p palette, m locales.Messages, active skinstudio.StudioSkin, hasActive bool) {
	btn := ui.ButtonBase(c.Key("skin-save-current")).Grow(1).MinWidth(0).MinHeight(92).
		Padding(10).Radius(p.rBtn).Border(1, p.line).Center().
		Label(m.SkinStudioSaveCurrent()).Disabled(!hasActive)
	if !hasActive {
		btn.Tooltip(m.SkinStudioSaveNeedsSkin()).Opacity(0.55)
	} else {
		btn.Cursor(ui.CursorPointer)
		if btn.Hovered() {
			btn.Background(p.cardHover)
		}
		p.hover(btn)
	}
	btn.Children(func() {
		ui.Column(c).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, iconPlus).Size(18, 18).TextColor(p.inkMuted)
			ui.Text(c, m.SkinStudioSaveCurrent()).FontSize(theme.FontCaption).TextColor(p.inkMuted).SingleLine()
		})
	})
	btn.OnClick(func() {
		if !hasActive {
			return
		}
		a.skinStudio.actionErr = nil
		baseName := skinStudioDisplayName(m, active)
		if strings.TrimSpace(baseName) == "" {
			a.skinStudio.saveName = m.SkinStudioCurrentCopyName()
		} else {
			a.skinStudio.saveName = m.SkinStudioCopyName(baseName)
		}
		a.skinStudio.saveDialogOpen = true
		a.skinStudio.saveFocusPending = true
	})
}

// buildSkinThumb 直接用该皮肤的真实色板与外圈渐变绘制微缩界面缩略图（独立于当前全局主题）。
func buildSkinThumb(c *ui.Context, key string, skin skinstudio.Skin, height, radius float32) {
	res := skinstudio.ResolveSkinTokens(skin)
	col := func(tok, fallbackHex string) ui.Color {
		if rgba, ok := res.Colors[tok]; ok {
			return studioRGBAToUI(rgba)
		}
		return ui.Hex(fallbackHex)
	}
	rootBg := col("root", skin.Colors.BgRoot)
	sideBg := col("sidebar", skin.Colors.BgSidebar)
	mainBg := col("shell", skin.Colors.BgMain)
	lineCol := col("line", skin.Colors.Border)
	ink1 := col("ink", skin.Colors.TextPrimary)
	ink2 := col("ink-muted", skin.Colors.TextSecondary)
	accent := col("accent", skin.Colors.Accent)
	hasBD := skin.Backdrop != nil
	var bdFrom, bdTo ui.Color
	if hasBD {
		bdFrom = ui.Hex(skin.Backdrop.From)
		bdTo = ui.Hex(skin.Backdrop.To)
	}

	ui.Box(c.Key(key)).FillWidth().Height(height).Radius(radius).Clip().Draw(func(painter *ui.Painter, r ui.Rect) {
		// 1. 外圈背景（有 backdrop 时画 160° Oklab 渐变，否则铺纯色 root）。
		if hasBD {
			painter.FillGradient(r, ui.LinearGradient{From: bdFrom, To: bdTo, Angle: 160, Oklab: true}, radius)
		} else {
			painter.Fill(r, rootBg, radius)
		}
		// 2. 内嵌微缩应用框：左侧窄侧栏 + 右侧正文区。
		pad := float32(4)
		inner := ui.Rect{X: r.X + pad, Y: r.Y + pad, W: max(float32(10), r.W-pad*2), H: max(float32(10), r.H-pad*2)}
		innerR := max(float32(2), radius-2)
		sideW := min(max(float32(20), inner.W*0.28), float32(44))

		painter.Clip(inner, innerR, func() {
			painter.Fill(ui.Rect{X: inner.X, Y: inner.Y, W: sideW, H: inner.H}, sideBg, 0)
			painter.Fill(ui.Rect{X: inner.X + sideW, Y: inner.Y, W: inner.W - sideW, H: inner.H}, mainBg, 0)
			painter.Fill(ui.Rect{X: inner.X + sideW, Y: inner.Y, W: 1, H: inner.H}, lineCol, 0)

			// 侧栏里的两条微缩会话占位条。
			sx := inner.X + 4
			sw := max(float32(6), sideW-8)
			painter.Fill(ui.Rect{X: sx, Y: inner.Y + 7, W: sw, H: 4}, ink2.Alpha(0.45), 2)
			painter.Fill(ui.Rect{X: sx, Y: inner.Y + 15, W: sw * 0.72, H: 3.5}, ink2.Alpha(0.28), 2)

			// 主区的两条文字条 + 一颗强调色小胶囊。
			mx := inner.X + sideW + 8
			mw := max(float32(16), inner.W-sideW-16)
			painter.Fill(ui.Rect{X: mx, Y: inner.Y + 8, W: mw * 0.82, H: 4.5}, ink1.Alpha(0.85), 2)
			painter.Fill(ui.Rect{X: mx, Y: inner.Y + 17, W: mw * 0.56, H: 4}, ink2.Alpha(0.75), 2)
			painter.Fill(ui.Rect{X: mx, Y: inner.Y + inner.H - 13, W: min(float32(28), mw*0.42), H: 7}, accent, 3.5)
		})
		painter.Stroke(inner, lineCol, innerR, 1)
		painter.Stroke(r, lineCol.Alpha(0.75), radius, 1)
	})
}
