// panel_skin_studio.go 渲染右侧「换肤工坊」原生面板框架、配色皮肤标题工具条、系统外观分段器与异常提示。
package skinstudio

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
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
func (a *view) openSkinStudioPanel(c *ui.Context) {
	a.ClosePanelAddMenu()
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && pw.Tab != nil && pw.Tab.Kind == state.PanelSkinStudio && pw.Win != nil {
			pw.Win.Focus()
			return
		}
	}
	if existing := a.FindPanelTabByKind(state.PanelSkinStudio); existing != nil {
		a.DropActiveStartTab()
		a.Panels.PanelOpen = true
		a.Panels.ActivePanelTabID = existing.Id
		a.host.SyncCurrentSessionPanelPersistence()
		if c != nil {
			c.Invalidate()
		}
		return
	}
	a.Panels.NextPanelTabID++
	tab := &state.PanelTab{
		Id:   a.Panels.NextPanelTabID,
		Kind: state.PanelSkinStudio,
	}
	a.Panels.PanelOpen = true
	a.InsertPanelTab(tab)
	a.host.SyncCurrentSessionPanelPersistence()
	if c != nil {
		c.Invalidate()
	}
}

// skinStudioGridCols 按 Electron CSS `repeat(auto-fill, minmax(min(100%, 120px), 1fr))` 与 12px 间距推导列数。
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

func (a *view) buildSkinStudioPane(c *ui.Context, _ *state.PanelTab, p theme.Palette) {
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
		if scrollW <= 0 && a.Panels.PanelRect.W > 0 {
			scrollW = a.Panels.PanelRect.W
		}
		cols := SkinStudioGridCols(scrollW)
		ui.Column(c.Key("skin-studio-content")).FillWidth().Padding(12, skinStudioContentPadX, 28, skinStudioContentPadX).Gap(12).Children(func() {
			ui.Text(c, m.SkinStudioTitle()).FontSize(17).FontWeight(theme.WeightSemibold).TextColor(p.Ink)

			// 顶部「首页背景与质感」独立卡片：全局背景图、7 滤镜、5 档浓度、位置开关与无偏色磨砂质感。
			a.buildSkinStudioBackdropCard(c, p, m)

			// 配色皮肤分区：无外层卡片框，直接铺在面板底色上（对齐 .skin-studio-skins）。
			ui.Column(c.Key("skin-studio-skins")).FillWidth().Gap(12).Children(func() {
				a.buildSkinStudioHead(c, p, m, ready, hasActive)
				a.buildSkinStudioSystemThemeRow(c, p, m, ready, hasActive)

				if a.SkinStudio.LoadErr != nil {
					a.buildSkinStudioProblemBanner(c, p, m)
				}
				if a.SkinStudio.ActionErr != nil && !a.hasSkinStudioDialog() {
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
