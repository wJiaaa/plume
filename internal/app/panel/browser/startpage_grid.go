// startpage_grid.go 渲染 2bA 单轨收藏/快捷网址网格：
// 使用按键索引的 ui.For 保持全部卡片常驻（彻底消除拖拽重排整网重建隐患），
// 拖拽过程在内存中原地调序并于松手时一次性原子落盘，失败自动回滚并提示错误。
package browser

import (
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	spAppTileWidth  float32 = 76
	spAppIconSize   float32 = 56
	spAppIconRadius float32 = 14
)

func (c *startPageController) buildAppsGrid(
	r ui.Reader[theme.Palette],
	uiCtx *ui.Context,
	panelKey string,
	compactWMemo *ui.Memo[bool],
) {
	reducedFn := theme.ReducedOf(r)
	jigglePhase := ui.NewSignal[float64](0)
	dragRev := ui.NewSignal[uint64](0)

	jiggleLoop := ui.OnFrame(func(f ui.Frame) bool {
		if !c.editSig.Peek() || ui.Untrack(reducedFn) {
			jigglePhase.Set(0)
			return false
		}
		dt := f.Delta.Seconds()
		if dt <= 0 {
			return true
		}
		if dt > 0.08 {
			dt = 0.08
		}
		jigglePhase.Set(jigglePhase.Peek() + dt)
		return true
	})
	if !c.editSig.Peek() || ui.Untrack(reducedFn) {
		jiggleLoop.Stop()
	}

	firstJiggle := true
	ui.Watch(func() [2]bool {
		return [2]bool{c.editSig.Get(), reducedFn()}
	}, func(cur, _ [2]bool) {
		if firstJiggle {
			firstJiggle = false
			return
		}
		if cur[0] && !cur[1] {
			jiggleLoop.Start()
		} else {
			jiggleLoop.Stop()
			jigglePhase.Set(0)
		}
	})
	ui.OnCleanup(func() {
		jiggleLoop.Stop()
		c.cancelAppLongPress()
		c.cancelDrag()
	})

	// 通过结构等值 appIDsMemo + ui.For 稳定承载每个应用节点，拖拽重排时仅移动现有节点，绝不整网销毁重建。
	appIDsMemo := ui.NewMemoFunc(func() []string {
		_ = c.revSig.Get()
		_ = c.dragOrderRev.Get()
		if c.drag.active && len(c.drag.orderIDs) > 0 {
			return append([]string(nil), c.drag.orderIDs...)
		}
		apps := c.settings().StartPage.Apps
		ids := make([]string, len(apps))
		for i, a := range apps {
			ids[i] = a.ID
		}
		return ids
	}, slices.Equal)

	ui.Show(func() bool { return len(appIDsMemo.Get()) > 0 }, func() {
		ui.Row().Key("sp-apps-grid-"+panelKey).Style(
			s.Width(s.Fill), s.Wrap(true), s.Justify(s.Center), s.Padding(theme.Space4, 0, theme.Space4, 0),
			s.Dynamic(func() s.Attr {
				if compactWMemo != nil && compactWMemo.Get() {
					return s.Of(s.MaxWidth(368), s.Gap(theme.Space12))
				}
				return s.Of(s.MaxWidth(520), s.Gap(theme.Space16))
			}),
		).Children(func() {
			ui.For(appIDsMemo, func(id string) string { return id }, func(appID string) {
				c.buildAppTile(r, uiCtx, panelKey, appID, reducedFn, jigglePhase, dragRev)
			})
		})
	})
}

func (c *startPageController) findAppByID(appID string) (browserdata.StartPageApp, int, bool) {
	apps := c.settings().StartPage.Apps
	for i, a := range apps {
		if a.ID == appID {
			return a, i, true
		}
	}
	return browserdata.StartPageApp{}, -1, false
}

func (c *startPageController) buildAppTile(
	r ui.Reader[theme.Palette],
	uiCtx *ui.Context,
	panelKey string,
	appID string,
	reducedFn func() bool,
	jigglePhase *ui.Signal[float64],
	dragRev *ui.Signal[uint64],
) {
	elRef := c.appEls[appID]
	if elRef == nil {
		elRef = new(ui.Element)
		c.appEls[appID] = elRef
	}
	hoveredSig := ui.NewSignal(false)
	pressedSig := ui.NewSignal(false)
	hoverAnim := ui.NewAnimated(float32(0), ui.Animation{Duration: 150 * time.Millisecond, Ease: theme.EasePlumeOut})
	pressAnim := ui.NewAnimated(float32(0), ui.Animation{Duration: 110 * time.Millisecond, Ease: theme.EasePlumeOut})

	firstHover := true
	ui.Watch(hoveredSig.Get, func(on, _ bool) {
		if firstHover {
			firstHover = false
			return
		}
		target := float32(0)
		if on && !c.editSig.Peek() {
			target = 1
		}
		theme.JumpOrAnimate(hoverAnim, target, ui.Animation{Duration: 150 * time.Millisecond, Ease: theme.EasePlumeOut}, ui.Untrack(reducedFn))
	})
	firstPress := true
	ui.Watch(pressedSig.Get, func(on, _ bool) {
		if firstPress {
			firstPress = false
			return
		}
		target := float32(0)
		if on && !c.editSig.Peek() {
			target = 1
		}
		theme.JumpOrAnimate(pressAnim, target, ui.Animation{Duration: 110 * time.Millisecond, Ease: theme.EasePlumeOut}, ui.Untrack(reducedFn))
	})

	readApp := func() browserdata.StartPageApp {
		_ = c.revSig.Get()
		app, _, _ := c.findAppByID(appID)
		return app
	}
	peekApp := func() browserdata.StartPageApp {
		app, _, _ := c.findAppByID(appID)
		return app
	}

	tile := ui.Box().Key(fmt.Sprintf("sp-app-tile-%s-%s", panelKey, appID)).Ref(elRef).Style(
		s.Width(spAppTileWidth), s.NoShrink(true), s.Align(s.Center), s.Overflow(s.Visible),
		s.Origin(0.5, 0.42),
		ui.LivePose(func() s.Transform {
			_ = dragRev.Get()
			if c.drag.active && c.drag.moved && c.drag.appID == appID {
				return s.Transform{X: c.drag.offsetX, Y: c.drag.offsetY, Scale: 1.07}
			}
			return s.Transform{}
		}),
	)

	iconPose := ui.LivePose(func() s.Transform {
		_ = dragRev.Get()
		if c.drag.active && c.drag.moved && c.drag.appID == appID {
			return s.Transform{}
		}
		if c.editSig.Get() {
			if reducedFn() {
				return s.Transform{}
			}
			_, idx, _ := c.findAppByID(appID)
			ph := jigglePhase.Get()
			wave := math.Sin(ph*11.0 + float64(idx)*1.47)
			bob := math.Cos(ph*11.0 + float64(idx)*1.47)
			return s.Transform{Y: float32(0.55 * bob), Rotate: float32(1.85 * wave)}
		}
		hv, pv := hoverAnim.Get(), pressAnim.Get()
		return s.Transform{Y: -2.5*hv + 0.8*pv, Scale: 1.0 + 0.04*hv - 0.05*pv}
	})

	openAppCtxMenu := func(at ui.Point) {
		c.cancelAppLongPress()
		c.cancelBgLongPress()
		if at.X == 0 && at.Y == 0 && elRef.Valid() {
			b := elRef.Bounds()
			at = ui.Point{X: b.X + b.W/2, Y: b.Y + b.H}
		}
		cur := peekApp()
		c.openContextMenu(spCtxMenuState{point: at, appID: appID, appURL: cur.URL})
	}

	tile.Children(func() {
		btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:              fmt.Sprintf("sp-app-btn-%s-%s", panelKey, appID),
			Label:            func() string { return readApp().Name },
			Tooltip:          func() string { return readApp().URL },
			TooltipPlacement: theme.TooltipBottom,
			Tone:             primitive.ToneBare,
			Radius:           primitive.RadiusCard,
			OnHover:          hoveredSig.Set,
			OnClick: func() {
				if c.drag.suppressC || c.appLongFired {
					c.drag.suppressC = false
					c.appLongFired = false
					return
				}
				c.closeLightPopovers()
				cur := peekApp()
				if c.editSig.Peek() {
					c.openEditAppModal(cur)
					return
				}
				if c.openInput != nil && cur.URL != "" {
					c.openInput(cur.URL)
				}
			},
			ExtraStyle: []s.Attr{s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0)},
		})
		c.bindAppPointerHandlers(btn, uiCtx, appID, pressedSig, dragRev, openAppCtxMenu)

		ui.Column().Style(
			s.Width(s.Fill), s.Align(s.Center), s.Padding(theme.Space4, theme.Space2), s.Gap(theme.Space6), s.Overflow(s.Visible),
		).PassThrough(true).Children(func() {
			ui.Box().Style(
				s.Width(spAppIconSize), s.Height(spAppIconSize), s.Origin(0.5, 0.5), s.Overflow(s.Visible), iconPose,
			).PassThrough(true).Children(func() {
				ui.Box().Style(s.Width(spAppIconSize), s.Height(spAppIconSize)).IgnoreInput(true).Children(func() {
					ui.DynamicOn(readApp, func(cur browserdata.StartPageApp) {
						c.renderAppIconBox(r, cur, spAppIconSize, spAppIconRadius)
					})
				})
				c.buildTileDeleteBadge(r, panelKey, appID, readApp, peekApp)
			})
			ui.Text(func() string { return readApp().Name }).Style(
				s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium),
				s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(spAppTileWidth-2), s.TextAlign(s.Center),
				s.TextColor(s.Palette.Text),
			).IgnoreInput(true)
		})
	})
}

func (c *startPageController) bindAppPointerHandlers(
	btn ui.Element,
	uiCtx *ui.Context,
	appID string,
	pressedSig *ui.Signal[bool],
	dragRev *ui.Signal[uint64],
	openAppCtxMenu func(ui.Point),
) {
	btn.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 1 {
				openAppCtxMenu(ev.Window)
				return
			}
			if ev.Button != 0 {
				return
			}
			pressedSig.Set(true)
			c.cancelBgLongPress()
			c.appLongFired = false
			c.appPressStart = ev.Window
			if c.editSig.Peek() {
				c.beginDragReorder(appID, ev.Window)
				return
			}
			c.cancelAppLongPress()
			gen := c.appPressGen
			if uiCtx != nil {
				c.appPressCancel = uiCtx.After(spLongPressDuration, func() {
					if c.appPressGen != gen {
						return
					}
					pressedSig.Set(false)
					c.appLongFired = true
					c.drag.suppressC = true
					c.setEditMode(true)
				})
			}
		case ui.PointerMove:
			if c.appPressCancel != nil {
				dx, dy := ev.Window.X-c.appPressStart.X, ev.Window.Y-c.appPressStart.Y
				if dx*dx+dy*dy >= spDragStartThreshold*spDragStartThreshold {
					c.cancelAppLongPress()
				}
			}
			c.handleDragMove(appID, ev.Window, dragRev)
		case ui.PointerRelease:
			pressedSig.Set(false)
			c.cancelAppLongPress()
			if c.drag.active && c.drag.appID == appID {
				c.finishDragReorder(dragRev)
			}
		case ui.PointerCancel:
			pressedSig.Set(false)
			c.cancelAppLongPress()
			c.cancelDrag()
			dragRev.Set(dragRev.Peek() + 1)
		}
	})
	btn.OnMenuPress(openAppCtxMenu)
}

func (c *startPageController) beginDragReorder(appID string, startWin ui.Point) {
	apps := c.settings().StartPage.Apps
	ids := make([]string, len(apps))
	for i, a := range apps {
		ids[i] = a.ID
	}
	c.drag = spDragReorderState{
		active:   true,
		appID:    appID,
		origIDs:  ids,
		orderIDs: append([]string(nil), ids...),
		startWin: startWin,
		curWin:   startWin,
	}
}

func (c *startPageController) handleDragMove(appID string, winPt ui.Point, dragRev *ui.Signal[uint64]) {
	if !c.drag.active || c.drag.appID != appID {
		return
	}
	dx, dy := winPt.X-c.drag.startWin.X, winPt.Y-c.drag.startWin.Y
	if !c.drag.moved && dx*dx+dy*dy >= spDragStartThreshold*spDragStartThreshold {
		c.drag.moved = true
		c.drag.suppressC = true
	}
	if !c.drag.moved {
		return
	}
	c.drag.curWin = winPt
	c.drag.offsetX = dx
	c.drag.offsetY = dy
	if targetID := c.hitTestOtherApp(appID, winPt); targetID != "" {
		if moveIDInSlice(c.drag.orderIDs, appID, targetID) {
			c.drag.startWin = winPt
			c.drag.offsetX = 0
			c.drag.offsetY = 0
			c.bumpDragOrder()
		}
	}
	dragRev.Set(dragRev.Peek() + 1)
}

func (c *startPageController) finishDragReorder(dragRev *ui.Signal[uint64]) {
	suppress := c.drag.moved || c.appLongFired
	appID := c.drag.appID
	origIDs := c.drag.origIDs
	orderIDs := c.drag.orderIDs
	c.drag = spDragReorderState{suppressC: suppress}

	origIdx := slices.Index(origIDs, appID)
	finalIdx := slices.Index(orderIDs, appID)
	if origIdx >= 0 && finalIdx >= 0 && origIdx != finalIdx && finalIdx < len(origIDs) {
		targetID := origIDs[finalIdx]
		if err := c.reorderApps(appID, targetID); err == nil {
			c.bumpLocal()
		}
	}
	c.bumpDragOrder()
	dragRev.Set(dragRev.Peek() + 1)
}

func moveIDInSlice(ids []string, fromID, toID string) bool {
	fromIdx := slices.Index(ids, fromID)
	toIdx := slices.Index(ids, toID)
	if fromIdx < 0 || toIdx < 0 || fromIdx == toIdx {
		return false
	}
	moved := ids[fromIdx]
	if fromIdx < toIdx {
		copy(ids[fromIdx:toIdx], ids[fromIdx+1:toIdx+1])
	} else {
		copy(ids[toIdx+1:fromIdx+1], ids[toIdx:fromIdx])
	}
	ids[toIdx] = moved
	return true
}

func (c *startPageController) buildTileDeleteBadge(
	r ui.Reader[theme.Palette],
	panelKey, appID string,
	readApp, peekApp func() browserdata.StartPageApp,
) {
	ui.Show(c.editSig.Get, func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:              fmt.Sprintf("sp-app-del-%s-%s", panelKey, appID),
			Label:            func() string { return locales.BrowserStartMenuDeleteApp() + " " + readApp().Name },
			Tooltip:          locales.BrowserStartMenuDeleteApp,
			TooltipPlacement: theme.TooltipTop,
			Tone:             primitive.ToneBare,
			Radius:           primitive.RadiusPill,
			Width:            20,
			Height:           20,
			Align:            s.Center,
			Justify:          s.Center,
			OnClick:          func() { c.requestDeleteApp(peekApp()) },
			ExtraStyle: []s.Attr{
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.X(6), s.Y(-6), s.ZIndex(8),
				s.BorderWidth(1.5), theme.HoverOf(r),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					badgeBg := cur.Ink.Alpha(theme.Lerp(0.72, 0.86, cur.DarkMix))
					return s.Of(
						s.Background(badgeBg),
						s.BorderColor(cur.Shell.Alpha(0.92)),
						s.Hover(s.Background(cur.Danger), s.BorderColor(cur.Danger)),
						theme.PopoverShadowAttr(cur.DarkMix),
					)
				}),
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Icon(icons.Close).Style(
					s.Width(10), s.Height(10),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.TextColor(cur.Shell), s.GroupHover(s.TextColor(s.RGB(255, 255, 255))))
					}),
				)
			},
		})
	})
}

func (c *startPageController) hitTestOtherApp(dragID string, winPt ui.Point) string {
	for id, ref := range c.appEls {
		if id == dragID || ref == nil || !ref.Valid() {
			continue
		}
		if spRectContains(ref.Bounds(), winPt) {
			return id
		}
	}
	return ""
}

func resolveFullBleedBrandAppIcon(rawURL string) (*icons.BrandBadge, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, false
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "github.com" || strings.HasSuffix(host, ".github.com") || host == "github.io" || strings.HasSuffix(host, ".github.io"):
		return icons.AppIconGitHub, true
	case host == "gitlab.com" || strings.HasSuffix(host, ".gitlab.com") || strings.Contains(host, "gitlab"):
		return icons.AppIconGitLab, true
	case host == "google.com" || strings.HasSuffix(host, ".google.com"):
		return icons.GlyphGoogle, false
	case host == "bing.com" || strings.HasSuffix(host, ".bing.com"):
		return icons.GlyphBing, false
	default:
		return nil, false
	}
}

func (c *startPageController) renderAppIconBox(r ui.Reader[theme.Palette], app browserdata.StartPageApp, size, radius float32) {
	mode := app.IconMode
	if mode == "" {
		mode = browserdata.StartPageIconModeAuto
	}

	if (mode == browserdata.StartPageIconModeImage || mode == browserdata.StartPageIconModeAuto) && app.IconFile != "" {
		if bmp := c.loadIconBitmap(app.IconFile); bmp != nil {
			ui.Box().Style(
				s.Width(size), s.Height(size), s.Radius(radius), s.Overflow(s.Clip), s.BorderWidth(0.5),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Background(cur.Float), s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.08, 0.12, cur.DarkMix))), theme.PopoverShadowAttr(cur.DarkMix))
				}),
			).Children(func() {
				ui.Image(bmp).Fit(ui.Cover).Style(s.Width(size), s.Height(size))
			})
			return
		}
	}

	if mode == browserdata.StartPageIconModeAuto {
		if appIcon, fullBleed := resolveFullBleedBrandAppIcon(app.URL); appIcon != nil {
			ui.Box().Style(
				s.Width(size), s.Height(size), s.Radius(radius), s.Overflow(s.Clip),
				s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(0.5),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Background(cur.Float), s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.08, 0.12, cur.DarkMix))), theme.PopoverShadowAttr(cur.DarkMix))
				}),
			).Children(func() {
				if fullBleed {
					display.ThemedImage(display.ThemedImageSpec{Light: appIcon.Light, Dark: appIcon.Dark, Size: size, Fit: ui.Cover})
				} else {
					display.ThemedImage(display.ThemedImageSpec{Light: appIcon.Light, Dark: appIcon.Dark, Size: size * 0.64})
				}
			})
			return
		}
		if badge := icons.ResolveBrandBadgeForHost(app.URL); badge != nil && badge != icons.BadgeWeb {
			ui.Box().Style(
				s.Width(size), s.Height(size), s.Radius(radius), s.Overflow(s.Clip),
				s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(0.5),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Background(cur.Float), s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.08, 0.12, cur.DarkMix))), theme.PopoverShadowAttr(cur.DarkMix))
				}),
			).Children(func() {
				display.ThemedImage(display.ThemedImageSpec{Light: badge.Light, Dark: badge.Dark, Size: size * 0.72})
			})
			return
		}
	}

	text := strings.TrimSpace(app.IconText)
	showCustomText := mode == browserdata.StartPageIconModeText && text != ""
	ui.Box().Style(
		s.Width(size), s.Height(size), s.Radius(radius), s.Overflow(s.Clip), s.Align(s.Center), s.Justify(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			pair := resolveStartPageIconSwatch(cur, app.IconColor)
			return s.Of(s.Background(pair.bg), theme.PopoverShadowAttr(cur.DarkMix))
		}),
	).Children(func() {
		fgCol := theme.ColorOf(r, func(cur theme.Palette) s.Color {
			return resolveStartPageIconSwatch(cur, app.IconColor).fg
		})
		if showCustomText {
			fontSz := size * 0.36
			if len([]rune(text)) >= 3 {
				fontSz = size * 0.27
			}
			ui.Text(text).Style(s.FontSize(fontSz), s.FontWeight(theme.WeightSemibold), s.SingleLine(true), s.TextColor(fgCol))
			return
		}
		iconSize := size * 0.46
		ui.Icon(icons.Globe).Style(s.Width(iconSize), s.Height(iconSize), s.NoShrink(true), s.TextColor(fgCol))
	})
}

func (c *startPageController) buildContextMenu(panelKey string) {
	st := c.ctxMenu
	m := panelLocNow()
	addItem := func(key string, icon *ui.SVG, title string, danger bool, onClick func()) {
		titleFn := func() string { return title }
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: key, Icon: icon, Title: titleFn, Label: titleFn, Danger: danger,
			OnClick: func() {
				c.ctxMenuOpenSig.Set(false)
				onClick()
			},
		})
	}
	overlay.Popover(overlay.PopoverSpec{
		Key: "sp-ctx-menu-" + panelKey, FromPoint: true, Point: st.point,
		Placement: overlay.PlacementBottom, Align: overlay.AlignStart, Width: 168,
		MaxHeight: overlay.PopoverMaxHeight, Role: ui.RoleMenu, Label: locales.BrowserPluginName,
		OnClose: func() { c.ctxMenuOpenSig.Set(false) },
		Body: func(_ ui.Element) {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				if st.appID != "" {
					if target, _, found := c.findAppByID(st.appID); found {
						addItem("sp-ctx-open", icons.ExternalLink, m.BrowserStartMenuOpenApp(), false, func() {
							if c.openInput != nil {
								c.openInput(target.URL)
							}
						})
						addItem("sp-ctx-edit", icons.Pencil, m.BrowserStartMenuEditApp(), false, func() {
							c.openEditAppModal(target)
						})
						arrangeLbl := m.BrowserStartMenuArrange()
						if c.editSig.Peek() {
							arrangeLbl = m.BrowserStartMenuDoneArrange()
						}
						addItem("sp-ctx-arr", icons.Grid2x2, arrangeLbl, false, func() { c.setEditMode(!c.editSig.Peek()) })
						overlay.MenuSeparator()
						addItem("sp-ctx-del", icons.Trash2, m.BrowserStartMenuDeleteApp(), true, func() { c.requestDeleteApp(target) })
						return
					}
				}
				addItem("sp-ctx-add", icons.Plus, m.BrowserStartMenuAddApp(), false, c.openAddAppModal)
				arrangeLbl := m.BrowserStartMenuArrange()
				if c.editSig.Peek() {
					arrangeLbl = m.BrowserStartMenuDoneArrange()
				}
				addItem("sp-ctx-arrange", icons.Grid2x2, arrangeLbl, false, func() { c.setEditMode(!c.editSig.Peek()) })
				overlay.MenuSeparator()
				addItem("sp-ctx-bg", icons.Image, m.BrowserStartMenuBackground(), false, c.openBackgroundPanel)
			})
		},
	})
}

func (c *startPageController) buildDeleteConfirmDialog() {
	st := c.delConfirm
	appName := st.appName
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		DialogKey:    "sp-delete-confirm",
		Icon:         icons.Trash2,
		Title:        func() string { return locales.BrowserStartDeleteConfirmTitle(appName) },
		Detail:       locales.BrowserStartDeleteFavoriteDetail,
		Width:        360,
		CancelKey:    "sp-delete-cancel",
		CancelLabel:  locales.CommonCancel,
		ConfirmKey:   "sp-delete-ok",
		ConfirmLabel: locales.CommonDelete,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel:     func() { c.delConfirmOpenSig.Set(false) },
		OnConfirm: func() {
			targetID := st.appID
			c.delConfirmOpenSig.Set(false)
			if err := c.deleteApp(targetID); err != nil {
				return
			}
			delete(c.appEls, targetID)
			c.bumpLocal()
		},
	})
}
