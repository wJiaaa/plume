// startpage_view.go 装配 2bA 单轨内置浏览器起始页：
// 平滑交叉淡入丝绸波浪背景、居中通透毛玻璃搜索胶囊、单轨搜索引擎浮层、单一统一收藏/快捷网址网格
// （彻底移除旧底部兼容书签胶囊条）、右下角背景按钮与独立布尔 ui.Show 零闪烁浮层宿主。
package browser

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type startPageBuildParams struct {
	PanelKey   string
	InitPanelH float32
	InputEl    *ui.Element
	AutoFocus  bool
	OnSubmit   func(query string)
}

func (c *startPageController) build(r ui.Reader[theme.Palette], uiCtx *ui.Context, p startPageBuildParams) {
	if c == nil {
		return
	}
	emptyHost := ui.Box().Key("browser-empty-host-"+p.PanelKey).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
		s.Background(s.Palette.Background),
	)
	hostSize := emptyHost.Size()
	availHFn := func() float32 {
		if h := hostSize.Get().Height; h > 0 {
			return h
		}
		return max(float32(0), p.InitPanelH-38)
	}
	availWFn := func() float32 {
		if w := hostSize.Get().Width; w > 0 {
			return w
		}
		return 420
	}
	shortMemo := ui.NewMemo(func() bool {
		h := availHFn()
		return h > 0 && h < 210
	})
	compactWMemo := ui.NewMemo(func() bool {
		return availWFn() < 460
	})

	ui.OnCleanup(func() {
		c.cancelBgLongPress()
		c.cancelAppLongPress()
		c.cancelDrag()
	})

	spEscMemo := ui.NewMemo(func() bool {
		if c.delConfirmOpenSig.Get() || c.engineModalOpenSig.Get() || c.appModalOpenSig.Get() ||
			c.ctxMenuOpenSig.Get() || c.engineMenuOpenSig.Get() {
			return false
		}
		return c.bgPanelOpenSig.Get() || c.editSig.Get()
	})
	ui.Show(spEscMemo.Get, func() {
		ui.Shortcut(0, ui.KeyEscape, func() {
			_ = c.consumeEscape()
		})
	})

	emptyHost.Children(func() {
		c.buildBackgroundLayer(r, uiCtx, p.PanelKey)

		layout.NativeScroll("browser-empty-scroll-"+p.PanelKey, nil, layout.NativeScrollOptions{Grow: true, DisableBounce: true}, func() {
			stage := ui.Column().Key("browser-empty-"+p.PanelKey).Style(
				s.Width(s.Fill), s.Align(s.Center),
				s.MinHeight(func() s.Length { return s.Px(availHFn()) }),
				s.Dynamic(func() s.Attr {
					if shortMemo.Get() {
						return s.Of(s.Justify(s.Start), s.Padding(theme.Space12, theme.Space16, 44, theme.Space16), s.Gap(theme.Space16))
					}
					if compactWMemo.Get() {
						return s.Of(s.Justify(s.Center), s.Padding(theme.Space24, theme.Space16, 48, theme.Space16), s.Gap(theme.Space24))
					}
					return s.Of(s.Justify(s.Center), s.Padding(theme.Space24, theme.Space20, 56, theme.Space20), s.Gap(theme.Space24))
				}),
			)
			c.bindStagePointerHandlers(stage, emptyHost, uiCtx)
			stage.Children(func() {
				c.buildSearchCapsule(r, p.PanelKey, p.InputEl, p.AutoFocus, p.OnSubmit)
				c.buildAppsGrid(r, uiCtx, p.PanelKey, compactWMemo)
			})
		})

		c.buildBottomBgTrigger(r, p.PanelKey)
		// 每个浮层/弹窗各自以独立布尔 Signal 挂载 ui.Show，确保交互期间零重建闪烁。
		ui.Show(c.bgPanelOpenSig.Get, func() { c.buildBackgroundPopoverPanel(r, uiCtx, availWFn) })
		ui.Show(c.engineMenuOpenSig.Get, func() { c.buildEngineSwitcherPopover(r, p.PanelKey) })
		ui.Show(c.ctxMenuOpenSig.Get, func() {
			ui.DynamicOn(c.ctxMenuRevSig.Get, func(uint64) { c.buildContextMenu(p.PanelKey) })
		})
		ui.Show(c.appModalOpenSig.Get, func() { c.buildAppEditorDialog(r, uiCtx) })
		ui.Show(c.engineModalOpenSig.Get, func() { c.buildAddEngineDialog() })
		ui.Show(c.delConfirmOpenSig.Get, func() { c.buildDeleteConfirmDialog() })
	})
}

func (c *startPageController) bindStagePointerHandlers(stage, emptyHost ui.Element, uiCtx *ui.Context) {
	openBlankCtxMenu := func(at ui.Point) {
		c.cancelBgLongPress()
		if (at.X != 0 || at.Y != 0) && c.pointHitsApp(at) {
			return
		}
		if at.X == 0 && at.Y == 0 && emptyHost.Valid() {
			b := emptyHost.Bounds()
			at = ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
		}
		c.openContextMenu(spCtxMenuState{point: at})
	}
	stage.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 1 {
				openBlankCtxMenu(ev.Window)
				return
			}
			if ev.Button != 0 || c.hasAnyOverlay() || c.pointHitsForeground(ev.Window) {
				return
			}
			c.bgPressStart = ev.Window
			c.cancelBgLongPress()
			gen := c.bgPressGen
			if uiCtx != nil {
				c.bgPressCancel = uiCtx.After(spLongPressDuration, func() {
					if c.bgPressGen != gen {
						return
					}
					if c.editSig.Peek() {
						c.setEditMode(false)
						return
					}
					c.openBackgroundPanel()
				})
			}
		case ui.PointerMove:
			if c.bgPressCancel != nil {
				dx := ev.Window.X - c.bgPressStart.X
				dy := ev.Window.Y - c.bgPressStart.Y
				if dx*dx+dy*dy >= spDragStartThreshold*spDragStartThreshold {
					c.cancelBgLongPress()
				}
			}
		case ui.PointerRelease:
			wasWaiting := c.bgPressCancel != nil
			c.cancelBgLongPress()
			if wasWaiting && c.editSig.Peek() {
				c.setEditMode(false)
			}
		case ui.PointerCancel:
			c.cancelBgLongPress()
		}
	})
	stage.OnMenuPress(openBlankCtxMenu)
}

func (c *startPageController) buildBackgroundLayer(r ui.Reader[theme.Palette], uiCtx *ui.Context, panelKey string) {
	reducedFn := theme.ReducedOf(r)
	keyMemo := ui.NewMemo(func() spBgRenderKey {
		_ = c.revSig.Get()
		bg := c.settings().StartPage.Background.Normalize()
		bucket := 0
		if r.Get().DarkMix >= 0.5 {
			bucket = 1
		}
		return spBgRenderKey{
			mode:       bg.Mode,
			preset:     bg.Preset,
			file:       bg.CustomFile,
			blur:       bg.BlurEnabled(),
			blurLevel:  bg.EffectiveBlurLevel(),
			darkBucket: bucket,
		}
	})

	initKey := ui.Untrack(keyMemo.Get)
	prevBmpSig := ui.NewSignal[*ui.Bitmap](nil)
	curBmpSig := ui.NewSignal(c.resolveBackgroundBitmap(initKey))
	isCustomSig := ui.NewSignal(initKey.mode == browserdata.StartPageBgModeCustom)
	isBlurSig := ui.NewSignal(initKey.blur)
	fadeAnim := ui.NewAnimated(float32(1), ui.Animation{Duration: 200 * time.Millisecond, Ease: theme.EasePlumeOut, NonMotion: true})

	var cancelClearPrev func()
	stopPrevTimer := func() {
		if cancelClearPrev != nil {
			cancelClearPrev()
			cancelClearPrev = nil
		}
	}
	ui.OnCleanup(stopPrevTimer)

	first := true
	ui.Watch(keyMemo.Get, func(next, _ spBgRenderKey) {
		if first {
			first = false
			return
		}
		stopPrevTimer()
		oldBmp := curBmpSig.Peek()
		newBmp := c.resolveBackgroundBitmap(next)
		isCustomSig.Set(next.mode == browserdata.StartPageBgModeCustom)
		isBlurSig.Set(next.blur)
		if oldBmp == newBmp {
			return
		}
		if ui.Untrack(reducedFn) || uiCtx == nil {
			prevBmpSig.Set(nil)
			curBmpSig.Set(newBmp)
			fadeAnim.Jump(1)
			return
		}
		prevBmpSig.Set(oldBmp)
		curBmpSig.Set(newBmp)
		fadeAnim.Jump(0)
		fadeAnim.Set(1)
		cancelClearPrev = uiCtx.After(230*time.Millisecond, func() {
			cancelClearPrev = nil
			prevBmpSig.Set(nil)
		})
	})

	ui.Box().Key("sp-bg-layer-"+panelKey).Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Overflow(s.Clip),
	).IgnoreInput(true).Children(func() {
		ui.DynamicOn(prevBmpSig.Get, func(bmp *ui.Bitmap) {
			if bmp != nil {
				ui.Image(bmp).Fit(ui.Cover).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
			}
		})
		ui.DynamicOn(curBmpSig.Get, func(bmp *ui.Bitmap) {
			if bmp != nil {
				ui.Image(bmp).Fit(ui.Cover).Style(
					s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
					ui.LiveOpacity(fadeAnim.Get),
				)
			}
		})
		ui.Show(isCustomSig.Get, func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
				s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color {
					alpha := theme.Lerp(0.14, 0.30, cur.DarkMix)
					if isBlurSig.Get() {
						alpha = theme.Lerp(0.10, 0.24, cur.DarkMix)
					}
					return cur.Shell.Alpha(alpha)
				})),
			)
		})
	})
}

func (c *startPageController) buildBottomBgTrigger(r ui.Reader[theme.Palette], panelKey string) {
	btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: "sp-bg-fab-" + panelKey, Label: locales.BrowserStartBgTitle,
		Tooltip: locales.BrowserStartBgTitle, Tone: primitive.ToneBare,
		Radius: primitive.RadiusPill, Height: 28, Padding: s.Padding(0, theme.Space10, 0, theme.Space8),
		Align: s.Center, Ref: &c.bgBtnAnchor,
		OnClick: func() {
			if c.bgPanelOpenSig.Peek() {
				c.bgPanelOpenSig.Set(false)
			} else {
				c.openBackgroundPanel()
			}
		},
		ExtraStyle: []s.Attr{
			s.Position(s.Absolute), s.Bottom(12), s.Right(12), s.ZIndex(18), s.BorderWidth(0.5), theme.HoverOf(r),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				open := c.bgPanelOpenSig.Get()
				bg := cur.Float.Alpha(theme.Lerp(0.68, 0.62, cur.DarkMix))
				bc := cur.Ink.Alpha(theme.Lerp(0.08, 0.14, cur.DarkMix))
				if open {
					bg = cur.Float.Alpha(theme.Lerp(0.92, 0.88, cur.DarkMix))
					bc = cur.Accent.Alpha(0.55)
				}
				return s.Of(
					s.Background(bg), s.BorderColor(bc),
					s.Hover(s.Background(cur.Float.Alpha(theme.Lerp(0.90, 0.84, cur.DarkMix)))),
					theme.PopoverShadowAttr(cur.DarkMix),
				)
			}),
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
				ui.Icon(icons.Sliders).Style(s.Width(12), s.Height(12), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
					if c.bgPanelOpenSig.Get() {
						return cur.Accent
					}
					return cur.InkMuted
				})))
				ui.Text(locales.BrowserStartBgBtn).Style(
					s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
						if c.bgPanelOpenSig.Get() {
							return cur.Accent
						}
						return cur.Ink
					})),
				)
			})
		},
	})
	primitive.AttachBackdropBlur(btn, primitive.BackdropBlurSpec{
		Level: primitive.BlurSubtle, Radius: primitive.RadiusPill,
		Tint:     func(cur theme.Palette) s.Color { return cur.Float.Alpha(theme.Lerp(0.68, 0.62, cur.DarkMix)) },
		Fallback: func(cur theme.Palette) s.Color { return cur.Float.Alpha(theme.Lerp(0.86, 0.82, cur.DarkMix)) },
	})
}

func (c *startPageController) buildSearchCapsule(
	r ui.Reader[theme.Palette],
	panelKey string,
	inputEl *ui.Element,
	autoFocus bool,
	onSubmit func(query string),
) {
	submitNow := func() {
		q := strings.TrimSpace(c.querySig.Peek())
		if q == "" {
			return
		}
		c.querySig.Set("")
		if onSubmit != nil {
			onSubmit(q)
		}
	}

	capsule := ui.Row().Key("sp-search-capsule-"+panelKey).Ref(&c.engineAnchor).Style(
		s.Width(s.Fill), s.MaxWidth(400), s.MinWidth(0), s.Height(44),
		s.Padding(0, theme.Space8, 0, theme.Space6), s.Gap(theme.Space6), s.Align(s.Center),
		s.BorderWidth(1), theme.HoverOf(r),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RPill), s.BorderColor(cur.LineFloat),
				s.FocusWithin(s.BorderColor(cur.Accent.Alpha(0.72))),
				theme.PopoverShadowAttr(cur.DarkMix),
			)
		}),
	)
	primitive.AttachBackdropBlur(capsule, primitive.BackdropBlurSpec{
		Level: primitive.BlurMedium, Radius: primitive.RadiusPill,
		Tint:     func(cur theme.Palette) s.Color { return cur.Float.Alpha(theme.Lerp(0.84, 0.72, cur.DarkMix)) },
		Fallback: func(cur theme.Palette) s.Color { return cur.Float.Alpha(theme.Lerp(0.94, 0.88, cur.DarkMix)) },
	})

	capsule.Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: "sp-engine-trigger-" + panelKey, Label: locales.BrowserStartEngineTitle,
			Tooltip: locales.BrowserStartEngineTitle, TooltipPlacement: theme.TooltipBottom,
			Tone: primitive.ToneGhost, Radius: primitive.RadiusPill, Height: 32,
			Padding: s.Padding(0, theme.Space6, 0, theme.Space8), Align: s.Center, ShrinkZero: true,
			OnClick: func() {
				c.ctxMenuOpenSig.Set(false)
				c.bgPanelOpenSig.Set(false)
				c.engineMenuOpenSig.Set(!c.engineMenuOpenSig.Peek())
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
					ui.DynamicOn(func() string {
						_ = c.revSig.Get()
						return c.settings().SearchEngine
					}, func(string) {
						cur := c.currentSearchEngine(panelLocNow())
						renderStartPageEngineGlyph(r, cur.ID, 18)
					})
					ui.Icon(icons.ChevronDown).Style(s.Width(11), s.Height(11), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
				})
			},
		})

		ui.Box().Style(
			s.Width(1), s.Height(16), s.NoShrink(true),
			s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		)

		ti := ui.TextInputBase(c.querySig).Placeholder(locales.BrowserAddressPlaceholder).OnSubmit(submitNow)
		ti.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEnter {
				submitNow()
				return true
			}
			return false
		})
		in := ti.Key("sp-search-input-"+panelKey).Label(locales.BrowserAddressPlaceholder).
			ContextMenu(theme.EditContextMenu).
			Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(theme.FontSmall),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.Ink))
				}),
			)
		if inputEl != nil {
			in.Ref(inputEl)
		}
		if autoFocus {
			in.AutoFocus()
		}

		action.IconButton(action.IconSpec{
			Key: "sp-search-submit-" + panelKey, Icon: icons.Search, Label: locales.RailSearch,
			Size: 30, IconSize: 15, Radius: 999, NoTooltip: true, ShrinkZero: true, OnClick: submitNow,
		})
	})
}

func (c *startPageController) buildEngineSwitcherPopover(r ui.Reader[theme.Palette], panelKey string) {
	const (
		cellW float32 = 64
		gapX  float32 = 6
		padX  float32 = 10
	)
	initEngines := c.startPageSearchEngines(panelLocNow())
	cols := min(len(initEngines)+1, 5)
	wantW := float32(cols)*cellW + float32(max(0, cols-1))*gapX + padX*2 + 6

	overlay.Popover(overlay.PopoverSpec{
		Key: "sp-engine-popover-" + panelKey, Anchor: c.engineAnchor, Placement: overlay.PlacementBottom,
		Align: overlay.AlignStart, Width: wantW, NoScroll: true, CustomChrome: true,
		Label:   locales.BrowserStartEngineTitle,
		OnClose: func() { c.engineMenuOpenSig.Set(false) },
		OnCard: func(card ui.Element) {
			card.Style(s.Radius(20), s.BorderWidth(0.5), theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.BorderColor(cur.LineFloat), theme.PopoverShadowAttr(cur.DarkMix))
			}))
			primitive.AttachBackdropBlur(card, primitive.BackdropBlurSpec{
				Level: primitive.BlurStrong, Radius: primitive.RadiusDialog,
				Tint:     func(cur theme.Palette) s.Color { return cur.Float.Alpha(theme.Lerp(0.76, 0.72, cur.DarkMix)) },
				Fallback: func(cur theme.Palette) s.Color { return cur.Float.Alpha(theme.Lerp(0.92, 0.88, cur.DarkMix)) },
			})
		},
		Body: func(_ ui.Element) {
			ui.DynamicOn(c.revSig.Get, func(uint64) {
				engines, activeID := c.startPageSearchEngines(panelLocNow()), c.settings().SearchEngine
				ui.Row().Key("sp-engine-row-"+panelKey).Style(
					s.Width(s.Fill), s.Wrap(true), s.Padding(theme.Space8, padX), s.Gap(gapX), s.Align(s.Start),
				).Children(func() {
					for _, eng := range engines {
						c.buildEngineTile(r, cellW, eng, eng.ID == activeID)
					}
					c.buildEngineAddTile(r, cellW)
				})
			})
		},
	})
}

func (c *startPageController) buildEngineTile(r ui.Reader[theme.Palette], cellW float32, it startPageEngineItem, selected bool) {
	itemHover := ui.NewSignal(false)
	tile := ui.Box().Key("sp-eng-wrap-"+it.ID).Group().Style(s.Width(cellW), s.NoShrink(true)).OnHover(itemHover.Set)
	tile.Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: "sp-eng-item-" + it.ID, Label: func() string { return it.Name },
			Tone: primitive.ToneBare, Radius: primitive.RadiusCard, Padding: s.Padding(theme.Space8, theme.Space4),
			OnClick: func() {
				if err := c.setSearchEngine(it.ID); err != nil {
					return
				}
				c.engineMenuOpenSig.Set(false)
				c.bumpEngineChanged()
			},
			ExtraStyle: []s.Attr{s.Width(s.Fill), theme.HoverOf(r), theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				bg := s.Transparent
				if selected {
					bg = cur.Accent.Alpha(theme.Lerp(0.12, 0.18, cur.DarkMix))
				}
				return s.Of(s.Background(bg), s.Hover(s.Background(cur.CardHover)))
			})},
			Children: func(_ primitive.InteractiveState) {
				ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					ui.Box().Style(s.Width(26), s.Height(26), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						renderStartPageEngineGlyph(r, it.ID, 22)
					})
					ui.Text(it.Name).Style(
						s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(58),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
							if selected {
								return cur.Accent
							}
							return cur.Ink
						})),
					)
				})
			},
		})
		if it.Custom {
			ui.Show(itemHover.Get, func() {
				action.IconButton(action.IconSpec{
					Key: "sp-eng-del-" + it.ID, Icon: icons.Close,
					Label: locales.BrowserStartEngineRemoveTip, Tooltip: locales.BrowserStartEngineRemoveTip,
					Size: 16, IconSize: 10, Radius: 999, Tone: action.IconToneDangerHover,
					OnClick: func() {
						if err := c.removeSearchEngine(it.ID); err != nil {
							return
						}
						c.bumpEngineChanged()
					},
				}).Style(s.Position(s.Absolute), s.Top(2), s.Right(2), s.ZIndex(5))
			})
		}
	})
}

func (c *startPageController) buildEngineAddTile(r ui.Reader[theme.Palette], cellW float32) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: "sp-eng-add-btn", Label: locales.BrowserStartEngineAdd,
		Tone: primitive.ToneBare, Radius: primitive.RadiusCard, Padding: s.Padding(theme.Space8, theme.Space4),
		OnClick: c.openAddEngineModal,
		ExtraStyle: []s.Attr{s.Width(cellW), s.NoShrink(true), theme.HoverOf(r),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Hover(s.Background(cur.CardHover)) })},
		Children: func(_ primitive.InteractiveState) {
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Box().Style(s.Width(26), s.Height(26), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Box().Style(s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RPill), s.Background(cur.Accent.Alpha(0.11))) }),
					).Children(func() {
						ui.Icon(icons.Plus).Style(s.Width(13), s.Height(13), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })))
					})
				})
				ui.Text(locales.BrowserStartEngineAdd).Style(s.FontSize(theme.FontMicro), s.SingleLine(true), s.TextColor(s.Palette.TextMuted))
			})
		},
	})
}
