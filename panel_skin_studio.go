// panel_skin_studio.go 渲染右侧「换肤工坊」原生面板框架、配色皮肤标题工具条、系统外观分段器与异常提示。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/theme"
)

const (
	skinStudioThumbHeight  float32 = 84
	skinStudioNameHeight   float32 = 36
	skinStudioAddMinHeight float32 = 122
	skinStudioGridGap      float32 = 12
	skinStudioCardMinWidth float32 = 120
	skinStudioContentPadX  float32 = 16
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

// skinStudioGridCols 按 Electron CSS `repeat(auto-fill, minmax(min(100%, 120px), 1fr))` 与 12px 间距推导列数。
func skinStudioGridCols(scrollW float32) int {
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

func (a *app) buildSkinStudioPane(c *ui.Context, _ *panelTab, p palette) {
	m := locales.In(c.Locale())
	activeSkin, hasActive := a.activeStudioSkin()
	ready := a.skinStudio.loadErr == nil

	scroll := ui.Scroll(c.Key("skin-studio-scroll")).Grow(1).MinHeight(0).FillWidth().
		TrackScroll(&a.skinStudio.scroll).
		ScrollbarStyle(plumeSubtleScrollbarStyle(p, 8))
	scrollW := scroll.Bounds().W
	if scrollW <= 0 && a.panelRect.W > 0 {
		scrollW = a.panelRect.W
	}
	cols := skinStudioGridCols(scrollW)

	scroll.Children(func() {
		ui.Column(c.Key("skin-studio-content")).FillWidth().Padding(16, skinStudioContentPadX, 28, skinStudioContentPadX).Gap(20).Children(func() {
			ui.Text(c, m.SkinStudioTitle()).FontSize(17).FontWeight(theme.WeightSemibold).TextColor(p.ink)

			// 配色皮肤分区：无外层卡片框，直接铺在面板底色上（对齐 .skin-studio-skins）。
			ui.Column(c.Key("skin-studio-skins")).FillWidth().Gap(12).Children(func() {
				a.buildSkinStudioHead(c, p, m, ready, hasActive)
				a.buildSkinStudioSystemThemeRow(c, p, m, ready, hasActive)

				if a.skinStudio.loadErr != nil {
					a.buildSkinStudioProblemBanner(c, p, m)
				}
				if a.skinStudio.actionErr != nil && !a.hasSkinStudioDialog() {
					ui.Text(c, skinStudioErrorText(m, a.skinStudio.actionErr)).
						FontSize(theme.FontControl).TextColor(p.danger)
				}

				if ready {
					a.buildSkinStudioGrid(c, p, m, cols, activeSkin, hasActive)
				}
			})
		})
	})
}

func (a *app) buildSkinStudioHead(c *ui.Context, p palette, m locales.Messages, ready, hasActive bool) {
	ui.Row(c.Key("skin-studio-head")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, m.SkinStudioSkinsTitle()).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.inkMuted)
		ui.Spacer(c)
		ui.Row(c).AlignItems(ui.Center).Gap(2).Shrink(0).Children(func() {
			iconButton(c, p, iconButtonSpec{
				key:      "skin-act-ai",
				icon:     iconPaintbrush,
				label:    m.SkinStudioAi(),
				tooltip:  m.SkinStudioAi(),
				size:     theme.HeightMD,
				iconSize: 15,
				radius:   p.rCard,
				tone:     iconToneAccent,
				onClick:  func() { a.draftAISkinDesign(c, m) },
			})
			iconButton(c, p, iconButtonSpec{
				key:      "skin-act-import",
				icon:     iconClipboardPaste,
				label:    m.SkinStudioImport(),
				tooltip:  m.SkinStudioImport(),
				size:     theme.HeightMD,
				iconSize: 15,
				radius:   p.rCard,
				tone:     iconToneAccent,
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
				size:     theme.HeightMD,
				iconSize: 15,
				radius:   p.rCard,
				tone:     iconToneAccent,
				disabled: !ready || !hasActive,
				onClick:  func() { a.applySkinStudioID(nil) },
			})
		})
	})
}

// buildSkinStudioSystemThemeRow 渲染标签紧邻连通三态分段器（对齐 .skin-studio-row + .skin-studio-seg）。
func (a *app) buildSkinStudioSystemThemeRow(c *ui.Context, p palette, m locales.Messages, ready, hasActive bool) {
	themeLabels := themeOptionLabels(m)
	ui.Row(c.Key("skin-studio-default-row")).FillWidth().Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Text(c, m.SkinStudioSystemTheme()).FontSize(theme.FontControl).TextColor(p.inkFaint).SingleLine().Shrink(0)
		ui.Row(c.Key("skin-studio-seg")).AlignItems(ui.Center).Radius(p.rBtn).Border(1, p.line).Clip().Shrink(0).Children(func() {
			for i, source := range themeSources {
				src := source
				label := themeLabels[i]
				selected := !hasActive && string(src) == a.prefs.Theme
				btn := ui.ButtonBase(c.Key("skin-sys-theme-"+string(src))).Height(theme.HeightDefault).
					Padding(0, 12).Center().Label(label).Disabled(!ready)
				if i > 0 {
					btn.BorderWidth(0, 0, 0, 1).BorderColor(p.line)
				}
				bg := ui.Transparent
				fg := p.ink
				weight := theme.WeightRegular
				switch {
				case !ready:
					btn.Opacity(0.45)
				case selected:
					bg = p.accentDim
					fg = p.accent
					weight = theme.WeightSemibold
					btn.Cursor(ui.CursorPointer)
				case btn.Pressed():
					bg = p.elevated
					btn.Cursor(ui.CursorPointer)
				case btn.Hovered():
					bg = p.cardHover
					btn.Cursor(ui.CursorPointer)
				default:
					btn.Cursor(ui.CursorPointer)
				}
				p.hover(btn.Background(bg))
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

func (a *app) buildSkinStudioProblemBanner(c *ui.Context, p palette, m locales.Messages) {
	ui.Column(c.Key("skin-studio-problem")).FillWidth().Gap(10).AlignItems(ui.Start).Children(func() {
		ui.Text(c, m.SkinStudioLoadFailed()).FontSize(theme.FontControl).TextColor(p.danger)
		ui.Text(c, skinStudioErrorText(m, a.skinStudio.loadErr)).FontSize(theme.FontControl).TextColor(p.inkMuted)
		a.panelActionButton(c, "skin-studio-retry", m.SkinStudioRetry(), p, a.reloadSkinStudio)
	})
}
