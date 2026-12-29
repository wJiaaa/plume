// startpage_dialogs.go 渲染零闪烁的内置浏览器起始页局部背景浮层与 Satin 极简弹窗：
// 全部由外层独立布尔 ui.Show 稳定保活，内部状态走细粒度 Signal 原地更新，写盘失败显式回传错误并提示。
package browser

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (c *startPageController) buildBackgroundPopoverPanel(
	r ui.Reader[theme.Palette],
	uiCtx *ui.Context,
	availWFn func() float32,
) {
	c.bgPanelMountCount++
	initBg := c.settings().StartPage.Background.Normalize()
	modeSig := ui.NewSignal(initBg.Mode)
	presetSig := ui.NewSignal(initBg.Preset)
	blurSig := ui.NewSignal(initBg.BlurEnabled())
	levelSig := ui.NewSignal(initBg.EffectiveBlurLevel() - 1)

	syncFromStore := func() {
		cur := c.settings().StartPage.Background.Normalize()
		modeSig.Set(cur.Mode)
		presetSig.Set(cur.Preset)
		blurSig.Set(cur.BlurEnabled())
		levelSig.Set(cur.EffectiveBlurLevel() - 1)
	}

	enterAnim := ui.NewAnimated(float32(0), ui.Animation{Duration: 150 * time.Millisecond, Ease: theme.EasePlumeOut})
	if ui.Untrack(theme.ReducedOf(r)) || uiCtx == nil {
		enterAnim.Jump(1)
	} else {
		uiCtx.Post(func() { enterAnim.Set(1) })
	}

	ui.Box().Key("sp-bg-popover-dismiss").Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.ZIndex(24),
		s.Background(s.Transparent),
	).OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress {
			c.bgPanelOpenSig.Set(false)
		}
	})

	card := ui.Box().Key("sp-bg-popover-card").Role(ui.RoleDialog).Label(locales.BrowserStartBgTitle).Style(
		s.Position(s.Absolute), s.Bottom(48), s.Right(12), s.ZIndex(26),
		s.Width(func() s.Length {
			w := min(max(availWFn()-24, 240), 332)
			return s.Px(w)
		}),
		s.Origin(1, 1), s.Overflow(s.Clip), s.BorderWidth(0.5),
		ui.LiveOpacity(enterAnim.Get),
		ui.LivePose(func() s.Transform {
			v := enterAnim.Get()
			return s.Transform{Y: (1 - v) * 6, Scale: 0.96 + 0.04*v}
		}),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(16), s.BorderColor(cur.LineFloat), theme.PopoverShadowAttr(cur.DarkMix))
		}),
	)
	primitive.AttachBackdropBlur(card, primitive.BackdropBlurSpec{
		Level: primitive.BlurStrong, Radius: primitive.RadiusDialog,
		Tint:     func(cur theme.Palette) s.Color { return cur.Float.Alpha(theme.Lerp(0.84, 0.80, cur.DarkMix)) },
		Fallback: func(cur theme.Palette) s.Color { return cur.Float.Alpha(theme.Lerp(0.95, 0.93, cur.DarkMix)) },
	})

	card.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space12), s.Gap(theme.Space12)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(locales.BrowserStartBgTitle).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text),
				)
				action.IconButton(action.IconSpec{
					Key: "sp-bg-close", Icon: icons.Close, Label: locales.BrowserStartArrangeDone,
					Size: 22, IconSize: 12, Radius: 999, NoTooltip: true,
					OnClick: func() { c.bgPanelOpenSig.Set(false) },
				})
			})
			c.buildBgPresetRow(r, modeSig, presetSig, syncFromStore)
			c.buildBgBlurControls(modeSig, blurSig, levelSig, syncFromStore)
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
				action.Button(action.ButtonSpec{
					Key: "sp-bg-upload", Label: locales.BrowserStartBgUpload, Icon: icons.Image,
					Tone: action.ToneSecondary, Size: action.SizeXS,
					OnClick: func() {
						c.pickImageAndStore(uiCtx, "bg", panelLocNow().BrowserStartBgUpload(), func(fileName string) {
							if err := c.updateBackground(browserdata.StartPageBgModeCustom, "", fileName, nil, 0); err != nil {
								return
							}
							syncFromStore()
							c.bgCacheKey = ""
							c.bumpLocal()
						})
					},
				})
				action.Button(action.ButtonSpec{
					Key: "sp-bg-reset", Label: locales.BrowserStartBgReset, Tone: action.ToneSecondary, Size: action.SizeXS,
					OnClick: func() {
						if err := c.resetBackground(); err != nil {
							return
						}
						syncFromStore()
						c.bgCacheKey = ""
						c.bumpLocal()
					},
				})
			})
		})
	})
}

func (c *startPageController) buildBgPresetRow(
	r ui.Reader[theme.Palette],
	modeSig, presetSig *ui.Signal[string],
	syncFromStore func(),
) {
	type bgPresetOpt struct {
		mode, preset string
		label        func() string
	}
	opts := []bgPresetOpt{
		{browserdata.StartPageBgModeNone, "", locales.BrowserStartBgNone},
		{browserdata.StartPageBgModePreset, browserdata.StartPageBgPresetMist, locales.BrowserStartBgMist},
		{browserdata.StartPageBgModePreset, browserdata.StartPageBgPresetAurora, locales.BrowserStartBgAurora},
		{browserdata.StartPageBgModePreset, browserdata.StartPageBgPresetDawn, locales.BrowserStartBgDawn},
		{browserdata.StartPageBgModePreset, browserdata.StartPageBgPresetForest, locales.BrowserStartBgForest},
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
		for _, item := range opts {
			it := item
			isSel := func() bool {
				m := modeSig.Get()
				if it.mode == browserdata.StartPageBgModeNone {
					return m == browserdata.StartPageBgModeNone
				}
				return m == browserdata.StartPageBgModePreset && presetSig.Get() == it.preset
			}
			ui.Column().Key("sp-bg-slot-"+it.mode+"-"+it.preset).Style(
				s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space4),
			).Children(func() {
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key: "sp-bg-opt-" + it.mode + "-" + it.preset, Label: it.label,
					Tone: primitive.ToneBare, Radius: primitive.RadiusBtn, FillWidth: true, Height: 38,
					OnClick: func() {
						if err := c.updateBackground(it.mode, it.preset, "", nil, 0); err != nil {
							syncFromStore()
							return
						}
						syncFromStore()
						c.bgCacheKey = ""
						c.bumpLocal()
					},
					ExtraStyle: []s.Attr{
						s.Overflow(s.Clip), theme.HoverOf(r),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							bw, bc := float32(0.5), cur.Line
							if isSel() {
								bw, bc = 2, cur.Accent
							}
							bg := cur.Shell
							if it.mode == browserdata.StartPageBgModeNone {
								bg = cur.CardHover
							}
							return s.Of(s.BorderWidth(bw), s.BorderColor(bc), s.Background(bg))
						}),
					},
					Children: func(_ primitive.InteractiveState) {
						if it.mode == browserdata.StartPageBgModePreset {
							ui.DynamicOn(func() bool { return r.Get().DarkMix >= 0.5 }, func(dark bool) {
								if bmp := c.presetPreviewBitmap(it.preset, dark); bmp != nil {
									ui.Image(bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
								}
							})
						}
					},
				})
				ui.Text(it.label).Style(
					s.FontSize(theme.FontMicro), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
						if isSel() {
							return cur.Accent
						}
						return cur.InkMuted
					})),
				)
			})
		}
	})
}

func (c *startPageController) buildBgBlurControls(
	modeSig *ui.Signal[string],
	blurSig *ui.Signal[bool],
	levelSig *ui.Signal[int],
	syncFromStore func(),
) {
	ui.Show(func() bool { return modeSig.Get() != browserdata.StartPageBgModeNone }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(locales.BrowserStartBgBlurToggle).Style(
					s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.TextMuted),
				)
				form.Switch("sp-bg-blur-sw", locales.BrowserStartBgBlurToggle, blurSig, func(on bool) {
					v := on
					if err := c.updateBackground("", "", "", &v, 0); err != nil {
						syncFromStore()
						return
					}
					c.bgCacheKey = ""
					c.bumpLocal()
				})
			})
			ui.Show(blurSig.Get, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
					ui.Text(locales.BrowserStartBgBlurLevel).Style(
						s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.TextMuted),
					)
					m := panelLocNow()
					form.Segmented("sp-bg-blur-lvl", levelSig, []string{
						m.BrowserStartBgBlurLight(),
						m.BrowserStartBgBlurMedium(),
						m.BrowserStartBgBlurHeavy(),
					}, true, func(idx int) {
						if err := c.updateBackground("", "", "", nil, idx+1); err != nil {
							syncFromStore()
							return
						}
						c.bgCacheKey = ""
						c.bumpLocal()
					})
				})
			})
		})
	})
}

func (c *startPageController) buildAppEditorDialog(r ui.Reader[theme.Palette], uiCtx *ui.Context) {
	c.appModalMountCount++
	isEdit := c.appModal.editID != ""
	titleFn := locales.BrowserStartAppAddTitle
	if isEdit {
		titleFn = locales.BrowserStartAppEditTitle
	}
	overlay.ModalDialog(overlay.ModalDialogSpec{
		DialogKey: "sp-app-editor-dialog",
		Label:     titleFn,
		Width:     420,
		OnClose:   c.closeAppModal,
		Body: func() {
			saveApp := func() {
				rawURL := strings.TrimSpace(c.appModal.urlSig.Peek())
				name := strings.TrimSpace(c.appModal.nameSig.Peek())
				if name == "" && rawURL != "" {
					if norm, err := browserdata.NormalizeStartPageURL(rawURL); err == nil {
						name = browserdata.DeriveAppNameFromURL(norm)
					}
				}
				app := browserdata.StartPageApp{
					ID:        c.appModal.editID,
					Name:      name,
					URL:       rawURL,
					IconMode:  spModeFromIndex(c.appModal.modeSig.Peek()),
					IconText:  strings.TrimSpace(c.appModal.textSig.Peek()),
					IconColor: c.appModal.colorSig.Peek(),
					IconFile:  c.appModal.iconFileSig.Peek(),
				}
				if err := c.saveApp(app); err != nil {
					c.appModal.errSig.Set(locales.BrowserStartAppInvalid())
					c.reportSaveError(err)
					return
				}
				c.closeAppModal()
				c.bumpLocal()
			}
			c.buildAppEditorBody(r, uiCtx, isEdit, titleFn, saveApp)
		},
	})
}

func (c *startPageController) buildAppEditorBody(
	r ui.Reader[theme.Palette],
	uiCtx *ui.Context,
	isEdit bool,
	titleFn func() string,
	saveApp func(),
) {
	m := panelLocNow()
	ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text(titleFn).Style(s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text))
			type previewKey struct {
				name, url, text, color, iconFile string
				modeIdx                          int
			}
			ui.DynamicOn(func() previewKey {
				return previewKey{
					name:     strings.TrimSpace(c.appModal.nameSig.Get()),
					url:      strings.TrimSpace(c.appModal.urlSig.Get()),
					text:     strings.TrimSpace(c.appModal.textSig.Get()),
					color:    c.appModal.colorSig.Get(),
					iconFile: c.appModal.iconFileSig.Get(),
					modeIdx:  c.appModal.modeSig.Get(),
				}
			}, func(pk previewKey) {
				c.renderAppIconBox(r, browserdata.StartPageApp{
					Name: pk.name, URL: pk.url, IconMode: spModeFromIndex(pk.modeIdx),
					IconText: pk.text, IconColor: pk.color, IconFile: pk.iconFile,
				}, 42, 11)
			})
		})

		ui.Column().Key("sp-app-url-field").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
			ui.Text(locales.BrowserStartAppURLLabel).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					_, _ = form.TextField(form.TextFieldSpec{
						BoxKey: "sp-app-url-box", InputKey: "sp-app-url-in",
						Value: c.appModal.urlSig, Label: locales.BrowserStartAppURLLabel,
						Placeholder: locales.BrowserStartAppURLPlaceholder, PrefixIcon: icons.Link2, AutoFocus: !isEdit,
						OnChange: func(v string) {
							c.appModal.errSig.Set("")
							if !c.appModal.nameTched {
								if norm, err := browserdata.NormalizeStartPageURL(v); err == nil {
									c.appModal.nameSig.Set(browserdata.DeriveAppNameFromURL(norm))
								}
							}
						},
					})
				})
				action.Button(action.ButtonSpec{
					Key: "sp-app-fetch-icon",
					Label: func() string {
						if c.appModal.fetchingSig.Get() {
							return locales.BrowserStartAppFetching()
						}
						return locales.BrowserStartAppFetchIcon()
					},
					Icon: icons.Globe, Tone: action.ToneSecondary, Size: action.SizeMD,
					Disabled: c.appModal.fetchingSig.Get,
					OnClick:  func() { c.triggerFetchFavicon(uiCtx) },
				})
			})
			ui.Show(func() bool { return c.appModal.errSig.Get() != "" }, func() {
				ui.Text(c.appModal.errSig.Get).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger))
			})
		})

		ui.Column().Key("sp-app-name-field").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
			ui.Text(locales.BrowserStartAppNameLabel).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
			_, _ = form.TextField(form.TextFieldSpec{
				BoxKey: "sp-app-name-box", InputKey: "sp-app-name-in",
				Value: c.appModal.nameSig, Label: locales.BrowserStartAppNameLabel,
				Placeholder: locales.BrowserStartAppNamePlaceholder, PrefixIcon: icons.Type,
				OnChange: func(string) { c.appModal.nameTched = true },
				OnTextKey: func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter {
						saveApp()
						return true
					}
					return false
				},
			})
		})

		ui.Column().Key("sp-app-icon-field").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
			ui.Text(locales.BrowserStartAppIconLabel).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				form.Segmented("sp-app-icon-mode", c.appModal.modeSig, []string{
					m.BrowserStartAppIconAuto(), m.BrowserStartAppIconText(), m.BrowserStartAppIconUpload(),
				}, true)
			})
		})

		c.buildAppIconOptions(r, uiCtx)

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Padding(theme.Space4, 0, 0, 0)).Children(func() {
			if isEdit {
				editID := c.appModal.editID
				editName := strings.TrimSpace(c.appModal.nameSig.Peek())
				action.Button(action.ButtonSpec{
					Key: "sp-app-edit-delete", Label: locales.CommonDelete, Icon: icons.Trash2,
					Tone: action.ToneGhost, Size: action.SizeSM,
					OnClick: func() {
						c.closeAppModal()
						c.delConfirm = spDeleteConfirmState{appID: editID, appName: editName}
						c.delConfirmOpenSig.Set(true)
					},
				})
			} else {
				ui.Box()
			}
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				action.Button(action.ButtonSpec{
					Key: "sp-app-cancel", Label: locales.CommonCancel, Tone: action.ToneSecondary, Size: action.SizeSM, OnClick: c.closeAppModal,
				})
				action.Button(action.ButtonSpec{
					Key: "sp-app-save", Label: locales.CommonSave, Tone: action.TonePrimary, Size: action.SizeSM, OnClick: saveApp,
				})
			})
		})
	})
}

func (c *startPageController) buildAppIconOptions(r ui.Reader[theme.Palette], uiCtx *ui.Context) {
	ui.Show(func() bool { return c.appModal.modeSig.Get() == 1 }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(88)).Children(func() {
				_, _ = form.TextField(form.TextFieldSpec{
					BoxKey: "sp-app-icontext-box", InputKey: "sp-app-icontext-in",
					Value: c.appModal.textSig, Label: locales.BrowserStartAppIconTextLabel,
					Placeholder: locales.BrowserStartAppIconTextPlaceholder,
				})
			})
			ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
				for _, key := range browserdata.StartPageIconColors() {
					colKey := key
					isSel := func() bool { return c.appModal.colorSig.Get() == colKey }
					primitive.ClickableBox(primitive.ClickableBoxSpec{
						Key: "sp-app-color-" + colKey, Label: func() string { return colKey },
						Tone: primitive.ToneBare, Radius: primitive.RadiusPill, Width: 24, Height: 24,
						Align: s.Center, Justify: s.Center,
						OnClick: func() { c.appModal.colorSig.Set(colKey) },
						ExtraStyle: []s.Attr{
							s.BorderWidth(1.5),
							theme.StyleOf(r, func(cur theme.Palette) s.Attr {
								pair := resolveStartPageIconSwatch(cur, colKey)
								bc := s.Transparent
								if isSel() {
									bc = pair.bg
								}
								return s.BorderColor(bc)
							}),
						},
						Children: func(_ primitive.InteractiveState) {
							ui.Box().Style(
								s.Width(18), s.Height(18), s.Align(s.Center), s.Justify(s.Center),
								theme.StyleOf(r, func(cur theme.Palette) s.Attr {
									pair := resolveStartPageIconSwatch(cur, colKey)
									return s.Of(s.Radius(cur.RPill), s.Background(pair.bg))
								}),
							).Children(func() {
								ui.Show(isSel, func() {
									ui.Icon(icons.CheckBold).Style(
										s.Width(10), s.Height(10),
										s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
											return resolveStartPageIconSwatch(cur, colKey).fg
										})),
									)
								})
							})
						},
					})
				}
			})
		})
	})

	ui.Show(func() bool { return c.appModal.modeSig.Get() == 2 }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start)).Children(func() {
			action.Button(action.ButtonSpec{
				Key: "sp-app-upload-img", Label: locales.BrowserStartAppUploadBtn, Icon: icons.Image,
				Tone: action.ToneSecondary, Size: action.SizeSM,
				OnClick: func() {
					c.pickImageAndStore(uiCtx, "icons", panelLocNow().BrowserStartAppUploadBtn(), func(fileName string) {
						delete(c.iconMissing, fileName)
						delete(c.iconCache, fileName)
						c.appModal.iconFileSig.Set(fileName)
						c.appModal.modeSig.Set(2)
					})
				},
			})
		})
	})
}

func (c *startPageController) buildAddEngineDialog() {
	c.engineModalMountCount++
	overlay.ModalDialog(overlay.ModalDialogSpec{
		DialogKey: "sp-add-engine-dialog",
		Label:     locales.BrowserStartEngineAddTitle,
		Width:     400,
		OnClose:   c.closeAddEngineModal,
		Body: func() {
			submit := func() {
				name := strings.TrimSpace(c.engineModal.nameSig.Peek())
				tmpl := strings.TrimSpace(c.engineModal.urlSig.Peek())
				if err := c.addSearchEngine(name, tmpl); err != nil {
					c.engineModal.errSig.Set(locales.BrowserStartEngineInvalid())
					return
				}
				c.closeAddEngineModal()
				c.bumpEngineChanged()
			}

			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
				ui.Text(locales.BrowserStartEngineAddTitle).Style(
					s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text),
				)
				ui.Column().Key("sp-eng-name-field").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
					ui.Text(locales.BrowserStartEngineNameLabel).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
					_, _ = form.TextField(form.TextFieldSpec{
						BoxKey: "sp-eng-name-box", InputKey: "sp-eng-name-in",
						Value: c.engineModal.nameSig, Label: locales.BrowserStartEngineNameLabel,
						Placeholder: locales.BrowserStartEngineNamePlaceholder, AutoFocus: true,
					})
				})
				ui.Column().Key("sp-eng-url-field").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
					ui.Text(locales.BrowserStartEngineURLTitle).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
					_, _ = form.TextField(form.TextFieldSpec{
						BoxKey: "sp-eng-url-box", InputKey: "sp-eng-url-in",
						Value: c.engineModal.urlSig, Label: locales.BrowserStartEngineURLTitle,
						Placeholder: locales.BrowserStartEngineURLPlaceholder,
						OnTextKey: func(k ui.TextKey) bool {
							if k.Key == ui.KeyEnter {
								submit()
								return true
							}
							return false
						},
					})
					ui.Show(func() bool { return c.engineModal.errSig.Get() != "" }, func() {
						ui.Text(c.engineModal.errSig.Get).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger))
					}, func() {
						ui.Text(locales.BrowserStartEngineURLHint).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted))
					})
				})
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space8)).Children(func() {
					action.Button(action.ButtonSpec{
						Key: "sp-eng-cancel", Label: locales.CommonCancel, Tone: action.ToneSecondary, Size: action.SizeSM, OnClick: c.closeAddEngineModal,
					})
					action.Button(action.ButtonSpec{
						Key: "sp-eng-save", Label: locales.CommonSave, Tone: action.TonePrimary, Size: action.SizeSM, OnClick: submit,
					})
				})
			})
		},
	})
}
