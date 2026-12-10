// settings_appearance_theme.go 渲染外观页独立浅/深色配色预设、自定义三色（强调色/背景/前景）、安全取色浮层与皮肤只读态。
package appearance

import (
	"fmt"
	"math"
	"runtime"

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

func (a *view) buildThemeAndColorsSections(m locales.Messages) {
	// 1. 主题缩略图卡片组（跟随系统 / 浅色 / 深色）：零重建，局部样式与画布响应主题/取色变化。
	a.buildThemeSourceCards(m)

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
		a.buildModeColorSection(m, k.darkMode, k.hasSkin, k.skinName)
	})
}

func (a *view) readModeColors(r ui.Reader[theme.Palette], darkMode, hasSkin bool) (accentHex, bgHex, fgHex string) {
	if hasSkin {
		cur := r.Peek()
		return form.ColorToHex(cur.Accent), form.ColorToHex(cur.Shell), form.ColorToHex(cur.Ink)
	}
	accentHex = a.Prefs.AccentHexFor(darkMode)
	if darkMode {
		return accentHex, a.Prefs.DarkBgHex(), a.Prefs.DarkFgHex()
	}
	return accentHex, a.Prefs.LightBgHex(), a.Prefs.LightFgHex()
}

func (a *view) buildModeColorSection(m locales.Messages, darkMode, hasSkin bool, skinName string) {
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	groupTitle := m.SettingsAppearanceLightThemeGroup()
	presets := lightAppearancePresets
	if darkMode {
		groupTitle = m.SettingsAppearanceDarkThemeGroup()
		presets = darkAppearancePresets
	}

	kit.SettingsSectionBlock(groupTitle, func() {
		presetTitle := m.SettingsAppearancePresetLabel()
		if hasSkin {
			presetTitle = m.SettingsAppearanceCurrentSkin()
		}
		kit.SettingsRow(presetTitle, "", func() {
			if hasSkin {
				ui.Text(skinName).Style(s.FontSize(12.5), s.TextColor(ink))
				return
			}
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				for _, preset := range presets {
					pr := preset
					dot := ui.ButtonBase().Key("color-preset-"+pr.id).Style(
						s.Width(24), s.Height(24), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							_ = a.appearanceRevision()
							cur := r.Get()
							accentHex, bgHex, fgHex := a.readModeColors(r, darkMode, false)
							if accentHex == pr.accent && bgHex == pr.bg && fgHex == pr.fg {
								return s.Of(s.Radius(cur.RSM), s.BorderWidth(2), s.BorderColor(cur.Ink))
							}
							return s.Of(s.Radius(cur.RSM), s.BorderWidth(0))
						}),
					).Label(pr.label).Tooltip(pr.label)
					dot.Children(func() {
						ui.Box().Style(
							s.Width(16), s.Height(16), s.Background(pr.preview), s.BorderWidth(1),
							theme.StyleOf(r, func(cur theme.Palette) s.Attr {
								return s.Of(s.Radius(cur.RXS), s.BorderColor(cur.Ink.Alpha(0.15)))
							}),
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

		colorReader := func(slot int) func() string {
			return func() string {
				accent, bg, fg := a.readModeColors(r, darkMode, hasSkin)
				switch slot {
				case 0:
					return accent
				case 1:
					return bg
				default:
					return fg
				}
			}
		}
		kit.SettingsRow(m.SettingsAccentTitle(), "", func() {
			a.buildColorFieldWithPicker(
				"set-color-accent", m.SettingsAccentTitle(), colorReader(0), hasSkin,
				func(hex string) { a.setModeColor(darkMode, 0, hex) },
			)
		})
		kit.SettingsRow(m.SettingsAppearanceBackground(), "", func() {
			a.buildColorFieldWithPicker(
				"set-color-bg", m.SettingsAppearanceBackground(), colorReader(1), hasSkin,
				func(hex string) { a.setModeColor(darkMode, 1, hex) },
			)
		})
		kit.SettingsRow(m.SettingsAppearanceForeground(), "", func() {
			a.buildColorFieldWithPicker(
				"set-color-fg", m.SettingsAppearanceForeground(), colorReader(2), hasSkin,
				func(hex string) { a.setModeColor(darkMode, 2, hex) },
			)
		})

		a.buildUIFontRow(m, darkMode)

		kit.SettingsRow(m.SettingsContrastTitle(), m.SettingsContrastDetail(), func() {
			contrastSig := watchAppearanceSignal(a, func() float64 { return a.Prefs.ContrastValueFor(darkMode) })
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				if !hasSkin {
					form.Slider(form.SliderSpec{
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
				}).Style(s.FontSize(12), s.TextColor(inkMuted), s.FontFeatures("tnum"), s.Width(34))
			})
		})

		if runtime.GOOS == "darwin" {
			kit.SettingsRow(m.SettingsVibrancyTitle(), m.SettingsVibrancyDetail(), func() {
				vibSig := watchAppearanceSignal(a, func() bool { return a.Prefs.VibrancyEnabled() })
				kit.SettingsSwitch("set-vibrancy", m.SettingsVibrancyTitle(), vibSig, func(on bool) {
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

func (a *view) buildColorFieldWithPicker(key, label string, readHex func() string, readOnly bool, onChange func(string)) {
	anchor := a.colorPickerAnchorFor(key)
	hexSig := watchAppearanceSignal(a, readHex)
	_, trigger := form.ColorField(form.ColorFieldSpec{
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
	overlay.PopoverHost(openSig.Get, overlay.PopoverHostOptions{}, func() {
		a.renderColorPickerPopover(*anchor, key, label, hexSig, onChange)
	})
}

func (a *view) renderColorPickerPopover(anchor ui.Element, key, label string, hexSig *ui.Signal[string], onChange func(string)) {
	parseColor := func(raw string) s.Color {
		if norm, ok := form.CanonicalHex(raw); ok {
			return s.Hex(norm)
		}
		return s.Hex("#339CFF")
	}
	colSig := ui.NewSignal(parseColor(hexSig.Peek()))
	firstSync := true
	ui.Watch(hexSig.Get, func(nextHex, _ string) {
		if firstSync {
			firstSync = false
			return
		}
		if nextCol := parseColor(nextHex); colSig.Peek() != nextCol {
			colSig.Set(nextCol)
		}
	})
	overlay.Popover(overlay.PopoverSpec{
		Key:         "popover-" + key,
		Anchor:      anchor,
		Placement:   overlay.PlacementBottom,
		Align:       overlay.AlignEnd,
		Width:       248,
		Surface:     overlay.SurfacePanel,
		ClosePolicy: overlay.KeepOpen,
		Role:        ui.RoleDialog,
		Label:       func() string { return label },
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
