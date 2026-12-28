// viewport_popover.go 实现内置浏览器工具栏视口预设/自定义分辨率/缩放浮层，
// 以及锚定在工具栏底部内缘的 2dp 零遮挡渐进式加载进度条（支持 Agent 分步色彩与 ReduceMotion 瞬切）。
package browser

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	vpMenuWidth    float32 = 256
	vpMenuIconSlot float32 = 18
	vpMenuIconSize float32 = 15
	vpInputHeight  float32 = 26

	loadingBarHeight     float32 = 2
	loadingBarRadius     float32 = 1
	loadingBarStartPct   float32 = 14
	loadingBarFastPct    float32 = 78
	loadingBarCreepPct   float32 = 92
	loadingBarReducedPct float32 = 68
	loadingBarFastDur            = 1400 * time.Millisecond
	loadingBarCreepDelay         = 1350 * time.Millisecond
	loadingBarCreepDur           = 3800 * time.Millisecond
	loadingBarStepDur            = 260 * time.Millisecond
	loadingBarFinishDur          = 180 * time.Millisecond
	loadingBarFadeDelay          = 160 * time.Millisecond
	loadingBarFadeInDur          = 120 * time.Millisecond
	loadingBarFadeOutDur         = 220 * time.Millisecond
)

func browserAgentColor(cur theme.Palette, idx int) s.Color {
	palette := [6]s.Color{
		cur.Accent,
		cur.Violet,
		cur.Ok,
		cur.Warning,
		cur.Chart5,
		cur.Chart2,
	}
	if idx < 0 {
		idx = -idx
	}
	return palette[idx%len(palette)]
}

func splitViewportPresetTitle(raw, dims string) string {
	trimmed := strings.TrimSpace(raw)
	if dims != "" && strings.HasSuffix(trimmed, dims) {
		if base := strings.TrimSpace(strings.TrimSuffix(trimmed, dims)); base != "" {
			return base
		}
	}
	return trimmed
}

func (st *browserPanelState) buildViewportPopover(
	compactMemo *ui.Memo[bool],
	stateMemo *ui.Memo[*browserPanelSnap],
) {
	anchor := st.viewportAnchor
	if compactMemo != nil && compactMemo.Peek() && st.moreAnchor.Valid() {
		anchor = st.moreAnchor
	}
	overlay.Popover(overlay.PopoverSpec{
		Key:       st.kp + "-vp-popover",
		Anchor:    anchor,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignEnd,
		Width:     vpMenuWidth,
		Label:     locales.BrowserViewportLabel,
		OnClose: func() {
			st.viewportMenuOpen = false
			st.bumpOverlay()
		},
		Body: func(_ ui.Element) {
			st.buildViewportPresetItems(stateMemo)
			st.buildViewportCustomSection(stateMemo)
			st.buildViewportZoomRow(stateMemo)
		},
	})
}

func (st *browserPanelState) buildViewportPresetItems(stateMemo *ui.Memo[*browserPanelSnap]) {
	curM := panelLocNow()
	presets := []struct {
		preset browserdata.ViewportPreset
		icon   *ui.SVG
		title  string
		dims   string
	}{
		{browserdata.ViewportResponsive, icons.Maximize2, curM.BrowserViewportResponsive(), ""},
		{browserdata.ViewportDesktop, icons.Monitor, splitViewportPresetTitle(curM.BrowserViewportDesktop(), "1280×800"), "1280×800"},
		{browserdata.ViewportTablet, icons.Tablet, splitViewportPresetTitle(curM.BrowserViewportTablet(), "768×1024"), "768×1024"},
		{browserdata.ViewportMobile, icons.Smartphone, splitViewportPresetTitle(curM.BrowserViewportMobile(), "390×844"), "390×844"},
	}
	for _, item := range presets {
		pr, title, dims := item.preset, item.title, item.dims
		overlay.MenuItem(overlay.MenuItemSpec{
			Key:              st.kp + "-vp-" + string(pr),
			Icon:             item.icon,
			IconSize:         vpMenuIconSize,
			IconSlotWidth:    vpMenuIconSlot,
			Title:            func() string { return title },
			TrailingText:     func() string { return dims },
			ReserveCheckSlot: true,
			Selected:         func() bool { return stateMemo.Get().curVP.Preset == pr },
			OnClick: func() {
				if snap := stateMemo.Peek(); snap.activeTab != nil {
					st.applyViewport(browserdata.ViewportSpec{
						Preset: pr,
						Zoom:   snap.curVP.Zoom,
					})
				}
				st.viewportMenuOpen = false
				st.bumpOverlay()
			},
		})
	}
}

func (st *browserPanelState) buildViewportCustomSection(stateMemo *ui.Memo[*browserPanelSnap]) {
	r := st.r
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	iconCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Icon })
	accentCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })

	applyCustom := func() {
		w, wErr := strconv.Atoi(strings.TrimSpace(st.vpCustomWSig.Peek()))
		h, hErr := strconv.Atoi(strings.TrimSpace(st.vpCustomHSig.Peek()))
		if wErr != nil || hErr != nil || w <= 0 || h <= 0 {
			return
		}
		snap := stateMemo.Peek()
		if snap.activeTab == nil {
			return
		}
		norm := browserdata.NormalizeViewport(browserdata.ViewportSpec{
			Preset: browserdata.ViewportCustom,
			Width:  w,
			Height: h,
			Zoom:   snap.curVP.Zoom,
		})
		st.vpCustomWSig.Set(strconv.Itoa(norm.Width))
		st.vpCustomHSig.Set(strconv.Itoa(norm.Height))
		st.applyViewport(norm)
		st.viewportMenuOpen = false
		st.bumpOverlay()
	}
	isCustomFn := func() bool { return stateMemo.Get().curVP.Preset == browserdata.ViewportCustom }

	ui.Column().Key(st.kp+"-vp-custom-box").Style(
		s.Width(s.Fill), s.Margin(theme.Space6, 0, 0, 0),
		s.Padding(theme.Space6, theme.Space8, theme.Space8, theme.Space8), s.Gap(theme.Space6),
		s.Radius(overlay.PopoverRowRadius()),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Background(cur.CardHover.Alpha(0.58)) }),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Box().Style(s.Width(vpMenuIconSlot), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Icon(icons.Sliders).Style(
					s.Width(vpMenuIconSize), s.Height(vpMenuIconSize),
					s.TextColor(func() s.Color {
						if isCustomFn() {
							return ink()
						}
						return iconCol()
					}),
				)
			})
			ui.Text(locales.BrowserViewportCustom).Style(
				s.FontSize(theme.FontTitle), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.FontWeight(func() s.Weight {
					if isCustomFn() {
						return theme.WeightMedium
					}
					return theme.WeightRegular
				}),
				s.TextColor(func() s.Color {
					if isCustomFn() {
						return ink()
					}
					return inkMuted()
				}),
			)
			ui.Text(func() string {
				vp := stateMemo.Get().curVP
				if vp.Preset == browserdata.ViewportCustom && vp.Width > 0 && vp.Height > 0 {
					return fmt.Sprintf("%d×%d", vp.Width, vp.Height)
				}
				return ""
			}).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true))
			ui.Box().Style(
				s.Width(overlay.MenuCheckSlotWidth), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Show(isCustomFn, func() {
					ui.Icon(icons.Check).Style(s.Width(13.5), s.Height(13.5), s.TextColor(accentCol))
				})
			})
		})

		softDimFieldStyle := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RSM), s.Background(cur.Shell), s.BorderWidth(0.5),
				s.BorderColor(cur.LineSoft.Alpha(0.45)),
				s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.45))),
				s.FocusWithin(s.BorderWidth(1), s.BorderColor(cur.Accent.Alpha(0.75))),
			)
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			buildDimInput := func(keySuffix, lbl, ph string, sig *ui.Signal[string]) {
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					box, in := form.TextField(form.TextFieldSpec{
						BoxKey: st.kp + "-vp-" + keySuffix + "-box", InputKey: st.kp + "-vp-" + keySuffix + "-in",
						Value: sig, Label: func() string { return lbl }, Placeholder: func() string { return ph },
						Height: vpInputHeight, FontSize: theme.FontCaption, PadX: theme.Space6,
						BorderWidth: 0.5, CardBg: true, FocusAccent: true,
						OnTextKey: func(k ui.TextKey) bool {
							if k.Key == ui.KeyEnter {
								applyCustom()
								return true
							}
							return false
						},
					})
					box.Style(softDimFieldStyle)
					in.Style(s.TextAlign(s.Center), s.Font("monospace"))
				})
			}
			buildDimInput("w", "W", "1280", st.vpCustomWSig)
			ui.Text("×").Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint), s.NoShrink(true))
			buildDimInput("h", "H", "800", st.vpCustomHSig)
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        st.kp + "-vp-apply",
				Label:      locales.BrowserViewportApply,
				Tooltip:    locales.BrowserViewportApply,
				Tone:       primitive.ToneBare,
				Radius:     primitive.RadiusBtn,
				Width:      vpInputHeight,
				Height:     vpInputHeight,
				ShrinkZero: true,
				ExtraStyle: []s.Attr{
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.Radius(cur.RSM), s.Background(cur.Shell), s.BorderWidth(0.5),
							s.BorderColor(cur.LineSoft.Alpha(0.50)), s.TextColor(cur.InkMuted),
							theme.HoverAttr(cur.Animating),
							s.Hover(s.Background(cur.Accent.Alpha(0.18)), s.BorderColor(cur.Accent.Alpha(0.42)), s.TextColor(cur.Accent)),
							s.Pressed(s.Background(cur.Accent.Alpha(0.26)), s.TextColor(cur.Accent)),
						)
					}),
				},
				OnClick: applyCustom,
				Children: func(primitive.InteractiveState) {
					ui.Icon(icons.Check).Style(s.Width(13.5), s.Height(13.5))
				},
			})
		})
	})
}

func (st *browserPanelState) buildViewportZoomRow(stateMemo *ui.Memo[*browserPanelSnap]) {
	r := st.r
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	iconCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Icon })
	accentCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })

	ui.Row().Key(st.kp+"-zoom-row").Style(
		s.Width(s.Fill), s.Margin(theme.Space6, 0, 0, 0), s.Padding(theme.Space4, theme.Space8),
		s.Align(s.Center), s.Gap(theme.Space8),
	).Children(func() {
		ui.Box().Style(s.Width(vpMenuIconSlot), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(icons.ZoomIn).Style(s.Width(vpMenuIconSize), s.Height(vpMenuIconSize), s.TextColor(iconCol))
		})
		ui.Text(locales.BrowserZoomLabel).Style(
			s.FontSize(theme.FontTitle), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
		)
		setZoom := func(next float64) {
			if snap := stateMemo.Peek(); snap.activeTab != nil {
				st.applyViewport(browserdata.ViewportSpec{
					Preset: snap.curVP.Preset, Width: snap.curVP.Width, Height: snap.curVP.Height, Zoom: next,
				})
			}
		}
		updateZoom := func(delta float64) {
			if snap := stateMemo.Peek(); snap.activeTab != nil {
				setZoom(snap.curVP.Zoom + delta)
			}
		}
		ui.Row().Key(st.kp+"-zoom-stepper").Style(
			s.Height(vpInputHeight), s.Padding(2, 2), s.Align(s.Center), s.Gap(2), s.NoShrink(true),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RPill), s.Background(cur.CardHover.Alpha(0.75)))
			}),
		).Children(func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key: st.kp + "-zoom-out", Label: func() string { return "-" },
				Tone: primitive.ToneGhost, Radius: primitive.RadiusPill, Width: 22, Height: 22, ShrinkZero: true,
				OnClick: func() { updateZoom(-0.1) },
				Children: func(ist primitive.InteractiveState) {
					ui.Icon(icons.Minus).Style(s.Width(12), s.Height(12), s.TextColor(ist.Fg))
				},
			})
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        st.kp + "-zoom-reset",
				Label:      func() string { return locales.BrowserZoomLabel() + " " + panelZoomPercent(stateMemo.Get().curVP) },
				Tooltip:    func() string { return locales.BrowserZoomLabel() + " 100%" },
				Tone:       primitive.ToneGhost,
				Radius:     primitive.RadiusPill,
				Height:     22,
				Padding:    s.Padding(0, theme.Space6),
				ShrinkZero: true,
				ExtraStyle: []s.Attr{s.MinWidth(44)},
				OnClick:    func() { setZoom(1.0) },
				Children: func(primitive.InteractiveState) {
					ui.Text(func() string { return panelZoomPercent(stateMemo.Get().curVP) }).Style(
						s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.Font("monospace"), s.SingleLine(true),
						s.TextColor(func() s.Color {
							if math.Abs(stateMemo.Get().curVP.Zoom-1.0) > 0.005 {
								return accentCol()
							}
							return ink()
						}),
					)
				},
			})
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key: st.kp + "-zoom-in", Label: func() string { return "+" },
				Tone: primitive.ToneGhost, Radius: primitive.RadiusPill, Width: 22, Height: 22, ShrinkZero: true,
				OnClick: func() { updateZoom(0.1) },
				Children: func(ist primitive.InteractiveState) {
					ui.Icon(icons.Plus).Style(s.Width(12), s.Height(12), s.TextColor(ist.Fg))
				},
			})
		})
	})
}

type toolbarLoadingState struct {
	active      bool
	tabID       string
	agentLocked bool
	colorIndex  int
	stepIndex   int
	stepTotal   int
}

func sampleToolbarLoadingState(snap *browserPanelSnap, shown bool) toolbarLoadingState {
	if snap == nil || snap.activeTab == nil {
		return toolbarLoadingState{}
	}
	active := snap.loading || snap.creating || snap.sleeping || (!snap.loaded && shown) ||
		(snap.activeTabLock.Locked && snap.activeTabLock.Phase == browserdata.LockPhaseActing)
	if !active {
		return toolbarLoadingState{tabID: snap.activeTab.ID}
	}
	return toolbarLoadingState{
		active:      true,
		tabID:       snap.activeTab.ID,
		agentLocked: snap.activeTabLock.Locked,
		colorIndex:  snap.activeTabLock.ColorIndex,
		stepIndex:   snap.activeTabLock.StepIndex,
		stepTotal:   snap.activeTabLock.StepTotal,
	}
}

func agentLoadingTargetPct(stepIndex, stepTotal int) float32 {
	if stepTotal <= 0 {
		return loadingBarReducedPct
	}
	ratio := float32(stepIndex) / float32(stepTotal)
	return min(float32(88), max(float32(26), 24+62*ratio))
}

type loadingBarMotion struct {
	ctx          *ui.Context
	reducedFn    func() bool
	loadMemo     *ui.Memo[toolbarLoadingState]
	pctAnim      *ui.Animated
	opAnim       *ui.Animated
	lastLocked   bool
	lastColorIdx int
	cancelCreep  func()
	cancelHide   func()
}

func (m *loadingBarMotion) stopTimers() {
	if m.cancelCreep != nil {
		m.cancelCreep()
		m.cancelCreep = nil
	}
	if m.cancelHide != nil {
		m.cancelHide()
		m.cancelHide = nil
	}
}

func (m *loadingBarMotion) start(ls toolbarLoadingState, restart bool) {
	m.stopTimers()
	m.lastLocked = ls.agentLocked
	m.lastColorIdx = ls.colorIndex
	reduced := ui.Untrack(m.reducedFn)
	if ls.agentLocked && ls.stepTotal > 0 {
		target := agentLoadingTargetPct(ls.stepIndex, ls.stepTotal)
		if restart && !reduced {
			m.pctAnim.Jump(min(target, loadingBarStartPct))
		}
		theme.JumpOrAnimate(m.opAnim, 1, ui.Animation{Duration: loadingBarFadeInDur, Ease: theme.EasePlumeOut, NonMotion: true}, reduced)
		theme.JumpOrAnimate(m.pctAnim, target, ui.Animation{Duration: loadingBarStepDur, Ease: theme.EasePlumeOut}, reduced)
		return
	}
	if reduced {
		m.opAnim.Jump(1)
		m.pctAnim.Jump(loadingBarReducedPct)
		return
	}
	if restart {
		m.pctAnim.Jump(loadingBarStartPct)
	}
	theme.JumpOrAnimate(m.opAnim, 1, ui.Animation{Duration: loadingBarFadeInDur, Ease: theme.EasePlumeOut, NonMotion: true}, false)
	theme.JumpOrAnimate(m.pctAnim, loadingBarFastPct, ui.Animation{Duration: loadingBarFastDur, Ease: theme.EasePlumeOut}, false)
	if m.ctx == nil {
		return
	}
	tabID := ls.tabID
	m.cancelCreep = m.ctx.After(loadingBarCreepDelay, func() {
		m.cancelCreep = nil
		cur := ui.Untrack(m.loadMemo.Get)
		if !cur.active || cur.tabID != tabID || (cur.agentLocked && cur.stepTotal > 0) {
			return
		}
		theme.JumpOrAnimate(m.pctAnim, loadingBarCreepPct, ui.Animation{Duration: loadingBarCreepDur, Ease: theme.EasePlumeOut}, ui.Untrack(m.reducedFn))
	})
}

func (m *loadingBarMotion) finish() {
	m.stopTimers()
	if ui.Untrack(m.reducedFn) || m.ctx == nil {
		m.opAnim.Jump(0)
		m.pctAnim.Jump(0)
		return
	}
	theme.JumpOrAnimate(m.pctAnim, 100, ui.Animation{Duration: loadingBarFinishDur, Ease: theme.EasePlumeOut}, false)
	m.cancelHide = m.ctx.After(loadingBarFadeDelay, func() {
		m.cancelHide = nil
		if ui.Untrack(m.loadMemo.Get).active {
			return
		}
		theme.JumpOrAnimate(m.opAnim, 0, ui.Animation{Duration: loadingBarFadeOutDur, Ease: theme.EasePlumeOut, NonMotion: true}, ui.Untrack(m.reducedFn))
	})
}

func (st *browserPanelState) buildToolbarLoadingBar(stateMemo *ui.Memo[*browserPanelSnap]) {
	r, c := st.r, st.ctx
	reducedFn := theme.ReducedOf(r)
	loadMemo := ui.NewMemo(func() toolbarLoadingState {
		return sampleToolbarLoadingState(stateMemo.Get(), st.readShown())
	})

	initSt := ui.Untrack(loadMemo.Get)
	initReduced := ui.Untrack(reducedFn)
	initPct, initOp := initialLoadingBarValues(initSt, initReduced)
	mot := &loadingBarMotion{
		ctx:          c,
		reducedFn:    reducedFn,
		loadMemo:     loadMemo,
		pctAnim:      ui.NewAnimated(initPct, ui.Animation{Duration: loadingBarFastDur, Ease: theme.EasePlumeOut}),
		opAnim:       ui.NewAnimated(initOp, ui.Animation{Duration: loadingBarFadeOutDur, Ease: theme.EasePlumeOut, NonMotion: true}),
		lastLocked:   initSt.agentLocked,
		lastColorIdx: initSt.colorIndex,
	}
	ui.OnCleanup(mot.stopTimers)

	if initSt.active && !initReduced && !(initSt.agentLocked && initSt.stepTotal > 0) && c != nil {
		c.Post(func() {
			if cur := ui.Untrack(loadMemo.Get); cur.active {
				mot.start(cur, false)
			}
		})
	}

	firstWatch := true
	ui.Watch(loadMemo.Get, func(cur, prev toolbarLoadingState) {
		if firstWatch {
			firstWatch = false
			return
		}
		if cur.active {
			mot.start(cur, !prev.active || cur.tabID != prev.tabID)
			return
		}
		mot.finish()
	})

	ui.Show(func() bool { return mot.opAnim.Get() > 0.01 && mot.pctAnim.Get() > 0.5 }, func() {
		ui.Row().Key(st.kp+"-loading").Style(
			s.Position(s.Absolute), s.Bottom(0), s.Left(0),
			s.Height(loadingBarHeight), s.Radius(loadingBarRadius), s.ZIndex(12),
			s.Width(func() s.Length { return s.Percent(mot.pctAnim.Get()) }),
			s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color {
				ls := loadMemo.Get()
				locked, colorIdx := mot.lastLocked, mot.lastColorIdx
				if ls.active {
					locked, colorIdx = ls.agentLocked, ls.colorIndex
				}
				base := cur.Accent
				if locked {
					base = browserAgentColor(cur, colorIdx)
				}
				return base.Alpha(0.92 * mot.opAnim.Get())
			})),
		).IgnoreInput(true)
	})
}

func initialLoadingBarValues(st toolbarLoadingState, reduced bool) (pct, op float32) {
	if !st.active {
		return 0, 0
	}
	if st.agentLocked && st.stepTotal > 0 {
		return agentLoadingTargetPct(st.stepIndex, st.stepTotal), 1
	}
	if reduced {
		return loadingBarReducedPct, 1
	}
	return loadingBarStartPct, 1
}
