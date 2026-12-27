// settings_appearance_theme.go 渲染外观页独立浅/深色配色预设、自定义三色（强调色/背景/前景）、安全取色浮层与皮肤只读态。
package appearance

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func presetAt(darkMode bool, idx int) theme.AppearancePreset {
	if darkMode {
		return theme.DarkAppearancePresets[idx]
	}
	return theme.LightAppearancePresets[idx]
}

func (a *view) buildThemeAndColorsSections(darkMemo *ui.Memo[bool], skinMemo *ui.Memo[skinBannerKey]) {
	// 1. 主题缩略图卡片组（跟随系统 / 浅色 / 深色）：零重建，局部样式与画布响应主题/取色变化。
	a.buildThemeSourceCards(darkMemo, skinMemo)

	// 2. 当前浅色/深色主题独立配色卡片：零外层 DynamicOn 重建，切浅/深主题、调色、拖滑块、输入字体均原位响应。
	a.buildModeColorSection(darkMemo, skinMemo)
}

func (a *view) readModeColors(r ui.Reader[theme.Palette], darkMode, hasSkin bool) (accentHex, bgHex, fgHex string) {
	if hasSkin {
		cur := r.Peek()
		return theme.ColorToHex(cur.Accent), theme.ColorToHex(cur.Shell), theme.ColorToHex(cur.Ink)
	}
	accentHex = a.app.Prefs.AccentHexFor(darkMode)
	if darkMode {
		return accentHex, a.app.Prefs.DarkBgHex(), a.app.Prefs.DarkFgHex()
	}
	return accentHex, a.app.Prefs.LightBgHex(), a.app.Prefs.LightFgHex()
}

func (a *view) buildModeColorSection(darkMemo *ui.Memo[bool], skinMemo *ui.Memo[skinBannerKey]) {
	r := theme.Reader()
	type colorSyncKey struct {
		dark   bool
		colors state.AppearanceColorsSnap
		skin   skinBannerKey
	}
	colorSyncMemo := ui.NewMemo(func() colorSyncKey {
		return colorSyncKey{dark: darkMemo.Get(), colors: a.app.Prefs.AppearanceColorsSnap(), skin: skinMemo.Get()}
	})
	type contrastSyncKey struct {
		dark  bool
		prefs state.AppearanceModeSnap
	}
	contrastSyncMemo := ui.NewMemo(func() contrastSyncKey {
		return contrastSyncKey{dark: darkMemo.Get(), prefs: a.app.Prefs.AppearanceModeSnap()}
	})

	table.SectionBlock(func() string {
		if darkMemo.Get() {
			return locales.SettingsAppearanceDarkThemeGroup()
		}
		return locales.SettingsAppearanceLightThemeGroup()
	}, nil, func() {
		table.SettingRow(icons.Sparkles, func() string {
			if skinMemo.Get().hasSkin {
				return locales.SettingsAppearanceCurrentSkin()
			}
			return locales.SettingsAppearancePresetLabel()
		}, nil, func() {
			ui.Show(func() bool { return skinMemo.Get().hasSkin }, func() {
				ui.Text(func() string { return skinMemo.Get().skinName }).Style(s.FontSize(12.5), s.TextColor(s.Palette.Text))
			}, func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					for i := range theme.LightAppearancePresets {
						idx := i
						labelFn := func() string { return presetAt(darkMemo.Get(), idx).Label }
						primitive.ClickableBox(primitive.ClickableBoxSpec{
							Key:          fmt.Sprintf("color-preset-slot-%d", idx),
							Label:        labelFn,
							Tooltip:      labelFn,
							Tone:         primitive.ToneBare,
							CustomRadius: 999,
							Width:        24,
							Height:       24,
							Justify:      s.Center,
							Align:        s.Center,
							ExtraStyle: []s.Attr{
								s.Dynamic(func() s.Attr {
									dark := darkMemo.Get()
									cur := r.Get()
									pr := presetAt(dark, idx)
									accentHex, bgHex, fgHex := a.readModeColors(r, dark, false)
									accentMatch := accentHex == pr.Accent || (!dark && idx == 0 && (accentHex == "#339CFF" || accentHex == "#007AFF"))
									if accentMatch && bgHex == pr.Bg && fgHex == pr.Fg {
										return s.Of(s.BorderWidth(2), s.BorderColor(cur.Accent))
									}
									return s.BorderWidth(0)
								}),
							},
							OnClick: func() {
								dark := darkMemo.Peek()
								pr := presetAt(dark, idx)
								if dark {
									a.app.Prefs.SetDarkAccentColor(pr.Accent)
									a.app.Prefs.SetDarkBackground(pr.Bg)
									a.app.Prefs.SetDarkForeground(pr.Fg)
								} else {
									a.app.Prefs.SetLightAccentColor(pr.Accent)
									a.app.Prefs.SetLightBackground(pr.Bg)
									a.app.Prefs.SetLightForeground(pr.Fg)
								}
								a.savePreferences()
							},
							Children: func(_ primitive.InteractiveState) {
								ui.Box().Style(
									s.Width(16), s.Height(16), s.Radius(999), s.BorderWidth(1),
									s.Background(func() s.Color { return presetAt(darkMemo.Get(), idx).Preview }),
									theme.StyleOf(r, func(cur theme.Palette) s.Attr {
										return s.BorderColor(cur.Ink.Alpha(0.14))
									}),
								)
							},
						})
					}
				})
			})
		})

		colorReader := func(slot int) func() string {
			return func() string {
				accent, bg, fg := a.readModeColors(r, darkMemo.Peek(), skinMemo.Peek().hasSkin)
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
		buildColorRow := func(icon *ui.SVG, key string, titleFn func() string, slot int) {
			table.SettingRow(icon, titleFn, nil, func() {
				ui.Show(func() bool { return skinMemo.Get().hasSkin }, func() {
					buildColorFieldWithPicker(a, key+"-ro", titleFn, colorSyncMemo, colorReader(slot), true, nil)
				}, func() {
					buildColorFieldWithPicker(a, key, titleFn, colorSyncMemo, colorReader(slot), false, func(hex string) {
						a.setModeColor(darkMemo.Peek(), slot, hex)
					})
				})
			})
		}
		buildColorRow(icons.Paintbrush, "set-color-accent", locales.SettingsAccentTitle, 0)
		buildColorRow(icons.Sun, "set-color-bg", locales.SettingsAppearanceBackground, 1)
		buildColorRow(icons.Layers, "set-color-fg", locales.SettingsAppearanceForeground, 2)

		a.buildUIFontRow(darkMemo)

		table.SettingRow(icons.Sliders, locales.SettingsContrastTitle, locales.SettingsContrastDetail, func() {
			contrastSig := kit.WatchDerivedSignal(func() float64 {
				ck := contrastSyncMemo.Get()
				if ck.dark {
					return ck.prefs.DarkContrast
				}
				return ck.prefs.LightContrast
			})
			dragDark := darkMemo.Peek()
			applyContrast := func(dark bool, v float64) {
				rounded := math.Round(v*100) / 100
				if dark {
					a.app.Prefs.SetDarkContrast(&rounded)
				} else {
					a.app.Prefs.SetLightContrast(&rounded)
				}
			}
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Show(func() bool { return !skinMemo.Get().hasSkin }, func() {
					form.Slider(form.SliderSpec{
						Key:   "set-contrast",
						Label: locales.SettingsContrastTitle(),
						Value: contrastSig,
						Min:   0,
						Max:   1,
						Step:  0.01,
						OnDragState: func(dragging bool) {
							if dragging {
								// 锁定按下瞬间的明暗槽位，避免拖动中途切换系统外观误写另一槽位。
								dragDark = darkMemo.Peek()
							}
						},
						OnPreview: func(next float64) {
							applyContrast(dragDark, next)
							a.app.Appearance.BumpContrastPreview()
						},
						OnCommit: func(next float64) {
							applyContrast(dragDark, next)
							a.savePreferences()
						},
					})
				})
				ui.Text(func() string {
					return fmt.Sprintf("%d%%", int(math.Round(contrastSig.Get()*100)))
				}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.FontFeatures("tnum"), s.Width(34))
			})
		})

		ui.Show(a.app.WatchWindowVibrancySupported, func() {
			table.SettingRow(icons.Eye, locales.SettingsVibrancyTitle, locales.SettingsVibrancyDetail, func() {
				vibrancySig := kit.WatchDerivedSignal(a.app.Prefs.VibrancyEnabled)
				form.Switch("set-vibrancy", locales.SettingsVibrancyTitle, vibrancySig, func(on bool) {
					if a.host.SetWindowVibrancy != nil {
						a.host.SetWindowVibrancy(on)
					}
				})
			})
		}, nil)
	})
}

func (a *view) setModeColor(darkMode bool, slot int, hex string) {
	switch {
	case darkMode && slot == 0:
		a.app.Prefs.SetDarkAccentColor(hex)
	case darkMode && slot == 1:
		a.app.Prefs.SetDarkBackground(hex)
	case darkMode:
		a.app.Prefs.SetDarkForeground(hex)
	case slot == 0:
		a.app.Prefs.SetLightAccentColor(hex)
	case slot == 1:
		a.app.Prefs.SetLightBackground(hex)
	default:
		a.app.Prefs.SetLightForeground(hex)
	}
	a.savePreferences()
}

func (a *view) colorPickerAnchorFor(key string) *ui.Element {
	if a.app.Settings.ColorPickerAnchors == nil {
		a.app.Settings.ColorPickerAnchors = map[string]*ui.Element{}
	}
	h := a.app.Settings.ColorPickerAnchors[key]
	if h == nil {
		h = &ui.Element{}
		a.app.Settings.ColorPickerAnchors[key] = h
	}
	return h
}

func buildColorFieldWithPicker[S comparable](
	a *view,
	key string,
	labelFn func() string,
	watchSrc ui.Reader[S],
	readHex func() string,
	readOnly bool,
	onChange func(string),
) {
	anchor := a.colorPickerAnchorFor(key)
	hexSig := kit.WatchDerivedSignal(func() string {
		_ = watchSrc.Get()
		return readHex()
	})
	_, trigger := form.ColorField(form.ColorFieldSpec{
		Key:      key,
		Label:    labelFn,
		Value:    hexSig,
		ReadOnly: readOnly,
		OnChange: onChange,
		OnPickClick: func() {
			if a.app.Settings.PeekColorPickerKey() == key {
				a.app.Settings.SetColorPickerKey("")
			} else {
				a.app.Settings.SetColorPickerKey(key)
			}
		},
	})
	trigger.Ref(anchor)
	if readOnly {
		return
	}
	overlay.PopoverHost(func() bool { return a.app.Settings.WatchColorPickerKey() == key }, func() {
		a.renderColorPickerPopover(*anchor, key, labelFn, hexSig, onChange)
	})
}

func (a *view) renderColorPickerPopover(anchor ui.Element, key string, labelFn func() string, hexSig *ui.Signal[string], onChange func(string)) {
	parseColor := func(raw string) s.Color {
		return theme.ParseHexOr(raw, theme.AccentBlue)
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
		Key:       "popover-" + key,
		Anchor:    anchor,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignEnd,
		Width:     260,
		Surface:   overlay.SurfacePanel,
		Role:      ui.RoleDialog,
		Label:     labelFn,
		OnClose: func() {
			if a.app.Settings.PeekColorPickerKey() == key {
				a.app.Settings.SetColorPickerKey("")
			}
		},
		Body: func(ui.Element) {
			ui.Box().Style(s.Width(s.Fill), s.Padding(10)).Children(func() {
				ui.ColorPicker(colSig).Key("cp-" + key).OnChange(func() {
					col := colSig.Peek()
					col.A = 255
					if nextHex := theme.ColorToHex(col); onChange != nil && nextHex != hexSig.Peek() {
						hexSig.Set(nextHex)
						onChange(nextHex)
					}
				})
			})
		},
	})
}
