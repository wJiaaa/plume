// settings_appearance_theme.go 渲染外观页主题缩略图卡片、配色预设、自定义三色（强调色/背景/前景）、安全取色浮层与皮肤只读态。
package appearance

import (
	"fmt"
	"math"
	"plume/internal/app/state/kit"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

type appearanceColorPreset struct {
	id      string
	label   string
	accent  string
	bg      string
	fg      string
	preview ui.Color
}

var lightAppearancePresets = []appearanceColorPreset{
	{id: "plume-light", label: "Plume", accent: "#007AFF", bg: "#FFFFFF", fg: "#262626", preview: ui.Hex("#007AFF")},
	{id: "paper", label: "Paper", accent: "#6E6E73", bg: "#FAF9F6", fg: "#242424", preview: ui.Hex("#6E6E73")},
	{id: "sage", label: "Sage", accent: "#1F9D6B", bg: "#F4F9F6", fg: "#1B2B23", preview: ui.Hex("#1F9D6B")},
	{id: "apricot", label: "Apricot", accent: "#E06D2B", bg: "#FBF7F4", fg: "#2D211B", preview: ui.Hex("#E06D2B")},
}

var darkAppearancePresets = []appearanceColorPreset{
	{id: "plume", label: "Plume", accent: "#339CFF", bg: "#191919", fg: "#EEEEEE", preview: ui.Hex("#339CFF")},
	{id: "graphite", label: "Graphite", accent: "#8E8E93", bg: "#1C1C1E", fg: "#F2F2F7", preview: ui.Hex("#8E8E93")},
	{id: "moss", label: "Moss", accent: "#3ECF8E", bg: "#121614", fg: "#E6F2EC", preview: ui.Hex("#3ECF8E")},
	{id: "ember", label: "Ember", accent: "#FF8B3D", bg: "#1A1412", fg: "#F5E9E2", preview: ui.Hex("#FF8B3D")},
}

type activeColorPickerSpec struct {
	key      string
	label    string
	hex      string
	onChange func(string)
}

func (a *view) buildThemeAndColorsSections(c *ui.Context, p theme.Palette, m locales.Messages) {
	skinName, skinBase, hasSkin := a.activeStudioSkinInfo(m)
	darkMode := a.effectiveDarkMode(c)

	selectedTheme := mygo.ThemeSource(a.Prefs.Theme)
	if selectedTheme != mygo.ThemeLight && selectedTheme != mygo.ThemeDark {
		selectedTheme = mygo.ThemeSystem
	}
	if hasSkin {
		if skinBase == "dark" {
			selectedTheme = mygo.ThemeDark
		} else {
			selectedTheme = mygo.ThemeLight
		}
	}

	previewAccent := a.Prefs.ResolvedAccentColorFor(darkMode)
	if hasSkin {
		previewAccent = p.Accent
	}

	// 1. 主题缩略图卡片组（跟随系统 / 浅色 / 深色）。
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, m.SettingsThemeTitle()).FontSize(12).FontWeight(500).TextColor(p.InkMuted).Padding(0, 2)
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Stretch).Children(func() {
			themeLabels := kit.ThemeOptionLabels(m)
			for i, src := range kit.ThemeSources {
				source := src
				label := themeLabels[i]
				selected := selectedTheme == source
				borderCol := p.Line
				if selected {
					borderCol = p.Ink
				}
				card := ui.ButtonBase(c.Key("set-theme-card-"+string(source))).Grow(1).MinWidth(0).
					Padding(6, 6, 8, 6).Radius(p.RCard).Background(p.Card).
					Border(1, borderCol).Disabled(hasSkin).Label(label)
				if !hasSkin {
					card.Cursor(ui.CursorPointer)
					if !selected && card.Hovered() {
						borderCol = p.InkFaint
					}
					p.Hover(card.Border(1, borderCol))
				} else {
					card.Opacity(0.75)
				}
				card.Children(func() {
					ui.Column(c).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
						canvas := ui.Box(c).FillWidth().Height(74).Radius(p.RSM).Clip()
						canvas.Draw(func(painter *ui.Painter, r ui.Rect) {
							drawThemePreviewMini(painter, r, source, previewAccent)
						})
						ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(p.Ink)
					})
				})
				if !hasSkin {
					card.OnClick(func() {
						a.host.SetThemeSource(source)
					})
				}
			}
		})
	})

	// 2. 当前浅色/深色主题独立配色卡片（独立预设 + 强调色/背景/前景 + UI 字体 + 对比度 + 毛玻璃）。
	groupTitle := m.SettingsAppearanceLightThemeGroup()
	presets := lightAppearancePresets
	if darkMode {
		groupTitle = m.SettingsAppearanceDarkThemeGroup()
		presets = darkAppearancePresets
	}
	accentHex := a.Prefs.AccentHexFor(darkMode)
	bgHex, fgHex := a.Prefs.LightBgHex(), a.Prefs.LightFgHex()
	if darkMode {
		bgHex, fgHex = a.Prefs.DarkBgHex(), a.Prefs.DarkFgHex()
	}
	if hasSkin {
		accentHex = form.ColorToHex(p.Accent)
		bgHex = form.ColorToHex(p.Shell)
		fgHex = form.ColorToHex(p.Ink)
	}

	kit.SettingsSectionBlock(c, groupTitle, p, func() {
		presetTitle := m.SettingsAppearancePresetLabel()
		if hasSkin {
			presetTitle = m.SettingsAppearanceCurrentSkin()
		}
		kit.SettingsRow(c, presetTitle, "", p, func() {
			if hasSkin {
				ui.Text(c, skinName).FontSize(12.5).TextColor(p.Ink)
				return
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				for _, preset := range presets {
					pr := preset
					active := accentHex == pr.accent && bgHex == pr.bg && fgHex == pr.fg
					dot := ui.ButtonBase(c.Key("color-preset-"+pr.id)).Size(24, 24).Radius(p.RSM).Center().
						Cursor(ui.CursorPointer).Label(pr.label).Tooltip(pr.label)
					if active {
						dot.Border(2, p.Ink)
					}
					dot.Children(func() {
						ui.Box(c).Size(16, 16).Radius(p.RXS).Background(pr.preview).Border(1, p.Ink.Alpha(0.15))
					})
					dot.OnClick(func() {
						if darkMode {
							a.Prefs.DarkAccentColor = pr.accent
							a.Prefs.DarkBackground = pr.bg
							a.Prefs.DarkForeground = pr.fg
						} else {
							a.Prefs.LightAccentColor = pr.accent
							a.Prefs.LightBackground = pr.bg
							a.Prefs.LightForeground = pr.fg
						}
						a.SavePreferences()
						a.host.NotifyPopoutWindows()
					})
				}
			})
		})

		kit.SettingsRow(c, m.SettingsAccentTitle(), "", p, func() {
			a.buildColorFieldWithPicker(c, p, "set-color-accent", m.SettingsAccentTitle(), accentHex, hasSkin, func(hex string) {
				if darkMode {
					a.Prefs.DarkAccentColor = hex
				} else {
					a.Prefs.LightAccentColor = hex
				}
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
			})
		})

		kit.SettingsRow(c, m.SettingsAppearanceBackground(), "", p, func() {
			a.buildColorFieldWithPicker(c, p, "set-color-bg", m.SettingsAppearanceBackground(), bgHex, hasSkin, func(hex string) {
				if darkMode {
					a.Prefs.DarkBackground = hex
				} else {
					a.Prefs.LightBackground = hex
				}
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
			})
		})

		kit.SettingsRow(c, m.SettingsAppearanceForeground(), "", p, func() {
			a.buildColorFieldWithPicker(c, p, "set-color-fg", m.SettingsAppearanceForeground(), fgHex, hasSkin, func(hex string) {
				if darkMode {
					a.Prefs.DarkForeground = hex
				} else {
					a.Prefs.LightForeground = hex
				}
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
			})
		})

		a.buildUIFontRow(c, p, m, darkMode)

		kit.SettingsRow(c, m.SettingsContrastTitle(), m.SettingsContrastDetail(), p, func() {
			val := a.Prefs.ContrastValueFor(darkMode)
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				if !hasSkin {
					form.Slider(c, p, form.SliderSpec{
						Key:   "set-contrast",
						Label: m.SettingsContrastTitle(),
						Value: val,
						Min:   0,
						Max:   1,
						OnChange: func(next float64) {
							rounded := math.Round(next*100) / 100
							if darkMode {
								a.Prefs.DarkContrast = &rounded
							} else {
								a.Prefs.LightContrast = &rounded
							}
							a.SavePreferences()
							a.host.NotifyPopoutWindows()
						},
					})
				}
				ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(val*100)))).FontSize(12).TextColor(p.InkMuted).FontFeatures("tnum").Width(34)
			})
		})

		if runtime.GOOS == "darwin" {
			kit.SettingsRow(c, m.SettingsVibrancyTitle(), m.SettingsVibrancyDetail(), p, func() {
				kit.SettingsSwitch(c, "set-vibrancy", m.SettingsVibrancyTitle(), a.Prefs.VibrancyEnabled(), a.ReduceMotion(c), p, a.host.SetWindowVibrancy)
			})
		}
	})
}

func (a *view) colorPickerAnchorFor(key string) *ui.Handle {
	if a.Settings.ColorPickerAnchors == nil {
		a.Settings.ColorPickerAnchors = map[string]*ui.Handle{}
	}
	h := a.Settings.ColorPickerAnchors[key]
	if h == nil {
		h = &ui.Handle{}
		a.Settings.ColorPickerAnchors[key] = h
	}
	return h
}

func (a *view) buildColorFieldWithPicker(c *ui.Context, p theme.Palette, key, label, hex string, readOnly bool, onChange func(string)) {
	anchor := a.colorPickerAnchorFor(key)
	_, trigger := form.ColorField(c, p, form.ColorFieldSpec{
		Key:      key,
		Label:    label,
		Value:    hex,
		ReadOnly: readOnly,
		OnChange: onChange,
		OnPickClick: func() {
			if a.Settings.ColorPickerKey == key {
				a.Settings.ColorPickerKey = ""
			} else {
				a.Settings.ColorPickerKey = key
			}
		},
	})
	// 每帧稳定绑定色块触发器句柄，确保首次点击打开 Popover 当帧即可解析到真实锚点坐标。
	trigger.Bind(anchor)
	if a.Settings.ColorPickerKey == key {
		if readOnly {
			a.Settings.ColorPickerKey = ""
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

func (a *view) renderColorPickerPopover(c *ui.Context, p theme.Palette, anchor ui.Handle, spec activeColorPickerSpec) {
	col := ui.Hex("#339CFF")
	if norm, ok := form.CanonicalHex(spec.hex); ok {
		col = ui.Hex(norm)
	}
	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "popover-" + spec.key,
		AnchorHandle: anchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        248,
		Surface:      overlay.SurfacePanel,
		Role:         ui.RoleDialog,
		Label:        spec.label,
		OnClose: func() {
			a.Settings.ColorPickerKey = ""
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
