// settings_appearance_theme.go 渲染外观页主题缩略图卡片、配色预设、自定义三色（强调色/背景/前景）、安全取色浮层与皮肤只读态。
package main

import (
	"fmt"
	"math"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/form"
	"plume/internal/ui/overlay"
)

type appearanceColorPreset struct {
	id      string
	label   string
	accent  string
	darkBg  string
	darkFg  string
	preview ui.Color
}

var appearanceColorPresets = []appearanceColorPreset{
	{id: "plume", label: "Plume", accent: "#339CFF", darkBg: "#191919", darkFg: "#EEEEEE", preview: ui.Hex("#339CFF")},
	{id: "graphite", label: "Graphite", accent: "#8E8E93", darkBg: "#1C1C1E", darkFg: "#F2F2F7", preview: ui.Hex("#8E8E93")},
	{id: "moss", label: "Moss", accent: "#3ECF8E", darkBg: "#121614", darkFg: "#E6F2EC", preview: ui.Hex("#3ECF8E")},
	{id: "ember", label: "Ember", accent: "#FF8B3D", darkBg: "#1A1412", darkFg: "#F5E9E2", preview: ui.Hex("#FF8B3D")},
}

type activeColorPickerSpec struct {
	key      string
	label    string
	hex      string
	onChange func(string)
}

func (a *app) buildThemeAndColorsSections(c *ui.Context, p palette, m locales.Messages) {
	activeSkin, hasSkin := a.activeStudioSkin()
	darkMode := a.effectiveDarkMode(c)
	skinName := ""
	if hasSkin {
		skinName = skinStudioDisplayName(m, activeSkin)
	}

	selectedTheme := mygo.ThemeSource(a.prefs.Theme)
	if selectedTheme != mygo.ThemeLight && selectedTheme != mygo.ThemeDark {
		selectedTheme = mygo.ThemeSystem
	}
	if hasSkin {
		if activeSkin.Base == "dark" {
			selectedTheme = mygo.ThemeDark
		} else {
			selectedTheme = mygo.ThemeLight
		}
	}

	previewAccent := a.prefs.accentColor()
	if hasSkin {
		previewAccent = p.accent
	}

	// 1. 主题缩略图卡片组（跟随系统 / 浅色 / 深色）。
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, m.SettingsThemeTitle()).FontSize(12).FontWeight(500).TextColor(p.inkMuted).Padding(0, 2)
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Stretch).Children(func() {
			themeLabels := themeOptionLabels(m)
			for i, src := range themeSources {
				source := src
				label := themeLabels[i]
				selected := selectedTheme == source
				borderCol := p.line
				if selected {
					borderCol = p.ink
				}
				card := ui.ButtonBase(c.Key("set-theme-card-"+string(source))).Grow(1).MinWidth(0).
					Padding(6, 6, 8, 6).Radius(p.rCard).Background(p.card).
					Border(1, borderCol).Disabled(hasSkin).Label(label)
				if !hasSkin {
					card.Cursor(ui.CursorPointer)
					if !selected && card.Hovered() {
						borderCol = p.inkFaint
					}
					p.hover(card.Border(1, borderCol))
				} else {
					card.Opacity(0.75)
				}
				card.Children(func() {
					ui.Column(c).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
						canvas := ui.Box(c).FillWidth().Height(74).Radius(p.rSM).Clip()
						canvas.Draw(func(painter *ui.Painter, r ui.Rect) {
							drawThemePreviewMini(painter, r, source, previewAccent)
						})
						ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(p.ink)
					})
				})
				if !hasSkin {
					card.OnClick(func() {
						a.setThemeSource(source)
					})
				}
			}
		})
	})

	// 2. 当前浅色/深色主题配色卡片（预设 + 强调色/背景/前景 + UI 字体 + 对比度 + 毛玻璃）。
	groupTitle := m.SettingsAppearanceLightThemeGroup()
	if darkMode {
		groupTitle = m.SettingsAppearanceDarkThemeGroup()
	}
	accentHex := a.prefs.accentHex()
	bgHex, fgHex := a.prefs.lightBgHex(), a.prefs.lightFgHex()
	if darkMode {
		bgHex, fgHex = a.prefs.darkBgHex(), a.prefs.darkFgHex()
	}
	if hasSkin {
		accentHex = form.ColorToHex(p.accent)
		bgHex = form.ColorToHex(p.shell)
		fgHex = form.ColorToHex(p.ink)
	}

	a.settingsSectionBlock(c, groupTitle, p, func() {
		presetTitle := m.SettingsAppearancePresetLabel()
		if hasSkin {
			presetTitle = m.SettingsAppearanceCurrentSkin()
		}
		a.settingsRow(c, presetTitle, "", p, func() {
			if hasSkin {
				ui.Text(c, skinName).FontSize(12.5).TextColor(p.ink)
				return
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				for _, preset := range appearanceColorPresets {
					pr := preset
					active := a.prefs.accentHex() == pr.accent && a.prefs.darkBgHex() == pr.darkBg
					dot := ui.ButtonBase(c.Key("color-preset-"+pr.id)).Size(24, 24).Radius(p.rSM).Center().
						Cursor(ui.CursorPointer).Label(pr.label).Tooltip(pr.label)
					if active {
						dot.Border(2, p.ink)
					}
					dot.Children(func() {
						ui.Box(c).Size(16, 16).Radius(p.rXS).Background(pr.preview).Border(1, p.ink.Alpha(0.15))
					})
					dot.OnClick(func() {
						a.prefs.AccentColor = pr.accent
						a.prefs.DarkBackground = pr.darkBg
						a.prefs.DarkForeground = pr.darkFg
						a.savePreferences()
						a.notifyPopoutWindows()
					})
				}
			})
		})

		a.settingsRow(c, m.SettingsAccentTitle(), "", p, func() {
			a.buildColorFieldWithPicker(c, p, "set-color-accent", m.SettingsAccentTitle(), accentHex, hasSkin, func(hex string) {
				a.prefs.AccentColor = hex
				a.savePreferences()
				a.notifyPopoutWindows()
			})
		})

		a.settingsRow(c, m.SettingsAppearanceBackground(), "", p, func() {
			a.buildColorFieldWithPicker(c, p, "set-color-bg", m.SettingsAppearanceBackground(), bgHex, hasSkin, func(hex string) {
				if darkMode {
					a.prefs.DarkBackground = hex
				} else {
					a.prefs.LightBackground = hex
				}
				a.savePreferences()
				a.notifyPopoutWindows()
			})
		})

		a.settingsRow(c, m.SettingsAppearanceForeground(), "", p, func() {
			a.buildColorFieldWithPicker(c, p, "set-color-fg", m.SettingsAppearanceForeground(), fgHex, hasSkin, func(hex string) {
				if darkMode {
					a.prefs.DarkForeground = hex
				} else {
					a.prefs.LightForeground = hex
				}
				a.savePreferences()
				a.notifyPopoutWindows()
			})
		})

		a.buildUIFontRow(c, p, m)

		a.settingsRow(c, m.SettingsContrastTitle(), m.SettingsContrastDetail(), p, func() {
			val := a.prefs.contrastValue()
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				if !hasSkin {
					form.Slider(c, p.core, form.SliderSpec{
						Key:   "set-contrast",
						Label: m.SettingsContrastTitle(),
						Value: val,
						Min:   0,
						Max:   1,
						OnChange: func(next float64) {
							rounded := math.Round(next*100) / 100
							a.prefs.Contrast = &rounded
							a.savePreferences()
							a.notifyPopoutWindows()
						},
					})
				}
				ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(val*100)))).FontSize(12).TextColor(p.inkMuted).FontFeatures("tnum").Width(34)
			})
		})

		if runtime.GOOS == "darwin" {
			a.settingsRow(c, m.SettingsVibrancyTitle(), m.SettingsVibrancyDetail(), p, func() {
				a.settingsSwitch(c, "set-vibrancy", m.SettingsVibrancyTitle(), a.prefs.vibrancyEnabled(), p, a.setWindowVibrancy)
			})
		}
	})
}

func (a *app) colorPickerAnchorFor(key string) *ui.Handle {
	if a.colorPickerAnchors == nil {
		a.colorPickerAnchors = map[string]*ui.Handle{}
	}
	h := a.colorPickerAnchors[key]
	if h == nil {
		h = &ui.Handle{}
		a.colorPickerAnchors[key] = h
	}
	return h
}

func (a *app) buildColorFieldWithPicker(c *ui.Context, p palette, key, label, hex string, readOnly bool, onChange func(string)) {
	anchor := a.colorPickerAnchorFor(key)
	_, trigger := form.ColorField(c, p.core, form.ColorFieldSpec{
		Key:      key,
		Label:    label,
		Value:    hex,
		ReadOnly: readOnly,
		OnChange: onChange,
		OnPickClick: func() {
			if a.colorPickerKey == key {
				a.colorPickerKey = ""
			} else {
				a.colorPickerKey = key
			}
		},
	})
	// 每帧稳定绑定色块触发器句柄，确保首次点击打开 Popover 当帧即可解析到真实锚点坐标。
	trigger.Bind(anchor)
	if a.colorPickerKey == key {
		if readOnly {
			a.colorPickerKey = ""
			return
		}
		a.renderColorPickerPopover(c, p, *anchor, activeColorPickerSpec{
			key:      key,
			label:    label,
			hex:      hex,
			onChange: onChange,
		})
	}
}

func (a *app) renderColorPickerPopover(c *ui.Context, p palette, anchor ui.Handle, spec activeColorPickerSpec) {
	col := ui.Hex("#339CFF")
	if norm, ok := form.CanonicalHex(spec.hex); ok {
		col = ui.Hex(norm)
	}
	overlay.Popover(c, p.core, overlay.PopoverSpec{
		Key:          "popover-" + spec.key,
		AnchorHandle: anchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        248,
		Surface:      overlay.SurfacePanel,
		Role:         ui.RoleDialog,
		Label:        spec.label,
		HandleEscape: true,
		OnClose: func() {
			a.colorPickerKey = ""
		},
		Body: func(ui.Element) {
			ui.Box(c).FillWidth().Padding(10).Children(func() {
				picker := ui.ColorPicker(c.Key("cp-"+spec.key), &col)
				if picker.Changed() {
					col.A = 255
					nextHex := form.ColorToHex(col)
					if spec.onChange != nil && nextHex != spec.hex {
						spec.onChange(nextHex)
					}
				}
			})
		},
	})
}

func drawThemePreviewMini(painter *ui.Painter, r ui.Rect, source mygo.ThemeSource, accent ui.Color) {
	type miniScheme struct {
		shell, card, bar, line ui.Color
	}
	light := miniScheme{shell: ui.Hex("#f5f5f5"), card: ui.Hex("#ffffff"), bar: ui.Hex("#e2e2e2"), line: ui.Hex("#d6d6d6")}
	dark := miniScheme{shell: ui.Hex("#2b2b2b"), card: ui.Hex("#1d1d1d"), bar: ui.Hex("#3a3a3a"), line: ui.Hex("#454545")}

	drawHalf := func(s miniScheme) {
		w, h := r.W, r.H
		painter.Fill(r, s.shell, 0)
		painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: w * 0.33, H: h}, s.bar, 0)
		painter.Fill(ui.Rect{X: r.X + w*0.38, Y: r.Y + h*0.13, W: w * 0.54, H: h * 0.06}, s.line, 2)
		painter.Fill(ui.Rect{X: r.X + w*0.38, Y: r.Y + h*0.28, W: w * 0.54, H: h * 0.60}, s.card, 4)
		painter.Fill(ui.Rect{X: r.X + w*0.43, Y: r.Y + h*0.38, W: w * 0.28, H: h * 0.05}, s.line, 2)
		painter.Fill(ui.Rect{X: r.X + w*0.43, Y: r.Y + h*0.50, W: w * 0.38, H: h * 0.05}, s.line, 2)
		painter.Fill(ui.Rect{X: r.X + w*0.43, Y: r.Y + h*0.63, W: w * 0.24, H: h * 0.05}, accent.Alpha(0.88), 2)
	}

	switch source {
	case mygo.ThemeLight:
		drawHalf(light)
	case mygo.ThemeDark:
		drawHalf(dark)
	default:
		drawHalf(dark)
		var diag ui.Path
		diag.MoveTo(r.X, r.Y)
		diag.LineTo(r.X+r.W, r.Y)
		diag.LineTo(r.X, r.Y+r.H)
		diag.Close()
		painter.ClipPath(&diag, func() {
			drawHalf(light)
		})
		painter.Line(r.X+r.W, r.Y, r.X, r.Y+r.H, 0.75, light.line.Alpha(0.55))
	}
}
