// settings_appearance_theme.go 渲染外观页主题缩略图卡片、配色预设、自定义三色（强调色/背景/前景）、安全取色浮层与皮肤只读态。
package appearance

import (
	"fmt"
	"math"
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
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
	preview s.Color
}

var lightAppearancePresets = []appearanceColorPreset{
	{id: "plume-light", label: "Plume", accent: "#007AFF", bg: "#FFFFFF", fg: "#262626", preview: s.Hex("#007AFF")},
	{id: "paper", label: "Paper", accent: "#6E6E73", bg: "#FAF9F6", fg: "#242424", preview: s.Hex("#6E6E73")},
	{id: "sage", label: "Sage", accent: "#1F9D6B", bg: "#F4F9F6", fg: "#1B2B23", preview: s.Hex("#1F9D6B")},
	{id: "apricot", label: "Apricot", accent: "#E06D2B", bg: "#FBF7F4", fg: "#2D211B", preview: s.Hex("#E06D2B")},
}

var darkAppearancePresets = []appearanceColorPreset{
	{id: "plume", label: "Plume", accent: "#339CFF", bg: "#191919", fg: "#EEEEEE", preview: s.Hex("#339CFF")},
	{id: "graphite", label: "Graphite", accent: "#8E8E93", bg: "#1C1C1E", fg: "#F2F2F7", preview: s.Hex("#8E8E93")},
	{id: "moss", label: "Moss", accent: "#3ECF8E", bg: "#121614", fg: "#E6F2EC", preview: s.Hex("#3ECF8E")},
	{id: "ember", label: "Ember", accent: "#FF8B3D", bg: "#1A1412", fg: "#F5E9E2", preview: s.Hex("#FF8B3D")},
}

type themeSectionGroupKey struct {
	darkMode bool
	hasSkin  bool
	skinName string
}

func (a *view) buildThemeAndColorsSections(p theme.Palette, m locales.Messages) {
	// 1. 主题缩略图卡片组（跟随系统 / 浅色 / 深色）。
	ui.Dynamic(func() {
		_ = a.appearanceRevision()
		a.buildThemeSourceCards(p, m)
	})

	// 2. 当前浅色/深色主题独立配色卡片：仅在浅/深模式或皮肤切换时重建结构，
	// 常规调色、拖滑块、输入字体均走局部信号，不打断焦点或拖拽态。
	ui.DynamicOn(func() themeSectionGroupKey {
		_ = a.appearanceRevision()
		skinName, _, hasSkin := a.activeStudioSkinInfo(m)
		return themeSectionGroupKey{
			darkMode: a.effectiveDarkMode(),
			hasSkin:  hasSkin,
			skinName: skinName,
		}
	}, func(k themeSectionGroupKey) {
		a.buildModeColorSection(p, m, k.darkMode, k.hasSkin, k.skinName)
	})
}

func (a *view) buildThemeSourceCards(p theme.Palette, m locales.Messages) {
	_, skinBase, hasSkin := a.activeStudioSkinInfo(m)
	darkMode := a.effectiveDarkMode()

	selectedTheme := mygo.ThemeSource(a.Prefs.Theme)
	if selectedTheme != mygo.ThemeLight && selectedTheme != mygo.ThemeDark {
		selectedTheme = mygo.ThemeSystem
	}
	if hasSkin {
		selectedTheme = mygo.ThemeLight
		if skinBase == "dark" {
			selectedTheme = mygo.ThemeDark
		}
	}

	previewAccent := a.Prefs.ResolvedAccentColorFor(darkMode)
	if hasSkin {
		previewAccent = p.Accent
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Text(m.SettingsThemeTitle()).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted), s.Padding(0, 2))
		ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Stretch)).Children(func() {
			themeLabels := kit.ThemeOptionLabels(m)
			for i, src := range kit.ThemeSources {
				source := src
				label := themeLabels[i]
				selected := selectedTheme == source
				borderCol := p.Line
				if selected {
					borderCol = p.Ink
				}
				attrs := []s.Attr{
					s.Grow(1), s.MinWidth(0),
					s.Padding(6, 6, 8, 6), s.Radius(p.RCard), s.Background(p.Card),
					s.BorderWidth(1), s.BorderColor(borderCol),
				}
				if hasSkin {
					attrs = append(attrs, s.Opacity(0.75))
				} else {
					attrs = append(attrs, s.Cursor(s.CursorPointer), theme.HoverAttr(p.Animating))
					if !selected {
						attrs = append(attrs, s.Hover(s.BorderColor(p.InkFaint)))
					}
				}
				card := ui.ButtonBase().Key("set-theme-card-" + string(source)).Style(attrs...).Disabled(hasSkin).Label(label)
				card.Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
						canvas := ui.Box().Style(s.Width(s.Fill), s.Height(74), s.Radius(p.RSM), s.Overflow(s.Clip))
						canvas.Draw(func(painter *ui.Painter, r ui.Rect) {
							drawThemePreviewMini(painter, r, source, previewAccent)
						})
						ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
					})
				})
				if !hasSkin {
					card.OnClick(func() {
						a.setThemeSource(source)
						a.Signals.Notify(kit.DomainSettings, kit.DomainTheme)
					})
				}
			}
		})
	})
}

func (a *view) readModeColors(p theme.Palette, darkMode, hasSkin bool) (accentHex, bgHex, fgHex string) {
	if hasSkin {
		return form.ColorToHex(p.Accent), form.ColorToHex(p.Shell), form.ColorToHex(p.Ink)
	}
	accentHex = a.Prefs.AccentHexFor(darkMode)
	if darkMode {
		return accentHex, a.Prefs.DarkBgHex(), a.Prefs.DarkFgHex()
	}
	return accentHex, a.Prefs.LightBgHex(), a.Prefs.LightFgHex()
}

func (a *view) buildModeColorSection(p theme.Palette, m locales.Messages, darkMode, hasSkin bool, skinName string) {
	groupTitle := m.SettingsAppearanceLightThemeGroup()
	presets := lightAppearancePresets
	if darkMode {
		groupTitle = m.SettingsAppearanceDarkThemeGroup()
		presets = darkAppearancePresets
	}
	reduced := a.ReduceMotion()

	kit.SettingsSectionBlock(groupTitle, p, func() {
		presetTitle := m.SettingsAppearancePresetLabel()
		if hasSkin {
			presetTitle = m.SettingsAppearanceCurrentSkin()
		}
		kit.SettingsRow(presetTitle, "", p, func() {
			if hasSkin {
				ui.Text(skinName).Style(s.FontSize(12.5), s.TextColor(p.Ink))
				return
			}
			ui.Dynamic(func() {
				_ = a.appearanceRevision()
				accentHex, bgHex, fgHex := a.readModeColors(p, darkMode, false)
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					for _, preset := range presets {
						pr := preset
						active := accentHex == pr.accent && bgHex == pr.bg && fgHex == pr.fg
						attrs := []s.Attr{
							s.Width(24), s.Height(24), s.Radius(p.RSM),
							s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer),
						}
						if active {
							attrs = append(attrs, s.BorderWidth(2), s.BorderColor(p.Ink))
						}
						dot := ui.ButtonBase().Key("color-preset-" + pr.id).Style(attrs...).Label(pr.label).Tooltip(pr.label)
						dot.Children(func() {
							ui.Box().Style(
								s.Width(16), s.Height(16), s.Radius(p.RXS),
								s.Background(pr.preview), s.BorderWidth(1), s.BorderColor(p.Ink.Alpha(0.15)),
							)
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
							a.saveAndNotify()
						})
					}
				})
			})
		})

		kit.SettingsRow(m.SettingsAccentTitle(), "", p, func() {
			a.buildColorFieldWithPicker(p, "set-color-accent", m.SettingsAccentTitle(),
				func() string { v, _, _ := a.readModeColors(p, darkMode, hasSkin); return v }, hasSkin,
				func(hex string) { a.setModeColor(darkMode, 0, hex) })
		})
		kit.SettingsRow(m.SettingsAppearanceBackground(), "", p, func() {
			a.buildColorFieldWithPicker(p, "set-color-bg", m.SettingsAppearanceBackground(),
				func() string { _, v, _ := a.readModeColors(p, darkMode, hasSkin); return v }, hasSkin,
				func(hex string) { a.setModeColor(darkMode, 1, hex) })
		})
		kit.SettingsRow(m.SettingsAppearanceForeground(), "", p, func() {
			a.buildColorFieldWithPicker(p, "set-color-fg", m.SettingsAppearanceForeground(),
				func() string { _, _, v := a.readModeColors(p, darkMode, hasSkin); return v }, hasSkin,
				func(hex string) { a.setModeColor(darkMode, 2, hex) })
		})

		a.buildUIFontRow(p, m, darkMode)

		kit.SettingsRow(m.SettingsContrastTitle(), m.SettingsContrastDetail(), p, func() {
			contrastSig := watchAppearanceSignal(a, func() float64 { return a.Prefs.ContrastValueFor(darkMode) })
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				if !hasSkin {
					form.Slider(p, form.SliderSpec{
						Key:   "set-contrast",
						Label: m.SettingsContrastTitle(),
						Value: contrastSig,
						Min:   0,
						Max:   1,
						OnChange: func(next float64) {
							rounded := math.Round(next*100) / 100
							if darkMode {
								a.Prefs.DarkContrast = &rounded
							} else {
								a.Prefs.LightContrast = &rounded
							}
							a.saveAndNotify()
						},
					})
				}
				ui.Text(func() string {
					return fmt.Sprintf("%d%%", int(math.Round(contrastSig.Get()*100)))
				}).Style(s.FontSize(12), s.TextColor(p.InkMuted), s.FontFeatures("tnum"), s.Width(34))
			})
		})

		if runtime.GOOS == "darwin" {
			kit.SettingsRow(m.SettingsVibrancyTitle(), m.SettingsVibrancyDetail(), p, func() {
				vibSig := watchAppearanceSignal(a, func() bool { return a.Prefs.VibrancyEnabled() })
				kit.SettingsSwitch("set-vibrancy", m.SettingsVibrancyTitle(), vibSig, reduced, p, func(on bool) {
					if a.host.SetWindowVibrancy != nil {
						a.host.SetWindowVibrancy(on)
					}
					a.Signals.Notify(kit.DomainSettings, kit.DomainTheme)
				})
			})
		}
	})
}

func (a *view) setModeColor(darkMode bool, slot int, hex string) {
	switch {
	case darkMode && slot == 0:
		a.Prefs.DarkAccentColor = hex
	case darkMode && slot == 1:
		a.Prefs.DarkBackground = hex
	case darkMode:
		a.Prefs.DarkForeground = hex
	case slot == 0:
		a.Prefs.LightAccentColor = hex
	case slot == 1:
		a.Prefs.LightBackground = hex
	default:
		a.Prefs.LightForeground = hex
	}
	a.saveAndNotify()
}

func (a *view) colorPickerAnchorFor(key string) *ui.Element {
	if a.Settings.ColorPickerAnchors == nil {
		a.Settings.ColorPickerAnchors = map[string]*ui.Element{}
	}
	h := a.Settings.ColorPickerAnchors[key]
	if h == nil {
		h = &ui.Element{}
		a.Settings.ColorPickerAnchors[key] = h
	}
	return h
}

func (a *view) buildColorFieldWithPicker(p theme.Palette, key, label string, readHex func() string, readOnly bool, onChange func(string)) {
	anchor := a.colorPickerAnchorFor(key)
	hexSig := watchAppearanceSignal(a, readHex)
	_, trigger := form.ColorField(p, form.ColorFieldSpec{
		Key:      key,
		Label:    label,
		Value:    hexSig,
		ReadOnly: readOnly,
		OnChange: onChange,
		OnPickClick: func() {
			if a.Settings.ColorPickerKey == key {
				a.Settings.ColorPickerKey = ""
			} else {
				a.Settings.ColorPickerKey = key
			}
			a.Signals.Notify(kit.DomainSettings)
		},
	})
	trigger.Ref(anchor)
	if readOnly {
		return
	}
	openSig := watchAppearanceSignal(a, func() bool { return a.Settings.ColorPickerKey == key })
	overlay.PopoverHost(p, openSig.Get, overlay.PopoverHostOptions{}, func() {
		a.renderColorPickerPopover(p, *anchor, key, label, hexSig, onChange)
	})
}

func (a *view) renderColorPickerPopover(p theme.Palette, anchor ui.Element, key, label string, hexSig *ui.Signal[string], onChange func(string)) {
	parseColor := func(raw string) s.Color {
		if norm, ok := form.CanonicalHex(raw); ok {
			return s.Hex(norm)
		}
		return s.Hex("#339CFF")
	}
	colSig := ui.NewSignal(parseColor(hexSig.Peek()))
	ui.Watch(hexSig.Get, func(nextHex, _ string) {
		if nextCol := parseColor(nextHex); colSig.Peek() != nextCol {
			colSig.Set(nextCol)
		}
	})
	overlay.Popover(p, overlay.PopoverSpec{
		Key: "popover-" + key, Anchor: anchor,
		Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
		Width: 248, Surface: overlay.SurfacePanel, ClosePolicy: overlay.KeepOpen, Role: ui.RoleDialog, Label: label,
		OnClose: func() {
			if a.Settings.ColorPickerKey == key {
				a.Settings.ColorPickerKey = ""
				a.Signals.Notify(kit.DomainSettings)
			}
		},
		Body: func(ui.Element) {
			ui.Box().Style(s.Width(s.Fill), s.Padding(10)).Children(func() {
				ui.ColorPicker(colSig).Key("cp-" + key).OnChange(func() {
					col := colSig.Peek()
					col.A = 255
					if nextHex := form.ColorToHex(col); onChange != nil && nextHex != hexSig.Peek() {
						hexSig.Set(nextHex)
						onChange(nextHex)
					}
				})
			})
		},
	})
}

func drawThemePreviewMini(painter *ui.Painter, r ui.Rect, source mygo.ThemeSource, accent s.Color) {
	type miniScheme struct {
		shell, card, bar, line s.Color
	}
	light := miniScheme{shell: s.Hex("#f5f5f5"), card: s.Hex("#ffffff"), bar: s.Hex("#e2e2e2"), line: s.Hex("#d6d6d6")}
	dark := miniScheme{shell: s.Hex("#2b2b2b"), card: s.Hex("#1d1d1d"), bar: s.Hex("#3a3a3a"), line: s.Hex("#454545")}

	drawHalf := func(sc miniScheme) {
		w, h := r.W, r.H
		painter.Fill(r, sc.shell, 0)
		painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: w * 0.33, H: h}, sc.bar, 0)
		painter.Fill(ui.Rect{X: r.X + w*0.38, Y: r.Y + h*0.13, W: w * 0.54, H: h * 0.06}, sc.line, 2)
		painter.Fill(ui.Rect{X: r.X + w*0.38, Y: r.Y + h*0.28, W: w * 0.54, H: h * 0.60}, sc.card, 4)
		for _, bar := range [3]struct {
			y, bw float32
			c     s.Color
		}{{0.38, 0.28, sc.line}, {0.50, 0.38, sc.line}, {0.63, 0.24, accent.Alpha(0.88)}} {
			painter.Fill(ui.Rect{X: r.X + w*0.43, Y: r.Y + h*bar.y, W: w * bar.bw, H: h * 0.05}, bar.c, 2)
		}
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
