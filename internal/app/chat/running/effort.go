// effort.go 渲染输入框推理强度触发按钮与 19×3 点阵滑杆弹层（含最高档紫色脉冲与可折叠档位说明）。
package running

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/modelmenu"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	effortSliderCols = 19
	effortSliderRows = 3
)

// effortThrustPulse 对齐旧 Plume models.css @keyframes plume-thrust：
// 周期 1.5s，起得陡（0%→18%）、拖得长（18%→70%），按离滑块远近错开让脉冲往回跑。
func effortThrustPulse(nowMs float64, col, row int, baseIntensity float32) (alpha, scale float32) {
	const periodMs = 1500.0
	delayMs := float64((effortSliderCols-1-col)*34 + row*60)
	phase := math.Mod(nowMs-delayMs, periodMs)
	if phase < 0 {
		phase += periodMs
	}
	t := float32(phase / periodMs)
	switch {
	case t < 0.18:
		k := anim.EasePlumeSoft(t / 0.18)
		return baseIntensity + (1-baseIntensity)*k, 1 + 0.35*k
	case t < 0.70:
		k := anim.EasePlumeSoft((t - 0.18) / 0.52)
		return 1 - (1-baseIntensity)*k, 1.35 - 0.35*k
	default:
		return baseIntensity, 1
	}
}

func (a *view) thinkingModelAndOptions(cp *state.ChatPane) ([]kit.ThinkingOption, int) {
	model, ok := modelmenu.ModelForPane(a.App, a.host.ModelMenu, cp)
	if !ok {
		model = a.CurrentComposerModel(a.ModelIdx)
	}
	options := kit.ThinkingOptionsForModel(model.SupportsThinking, model.ThinkingOptions)
	idx := kit.ThinkingOptionIndex(modelmenu.ThinkingEffortForPane(a.App, a.host.ModelMenu, cp), options)
	return options, idx
}

// buildThinkingTriggerFor 为指定 ChatPane 画输入框右侧与模型选择器成对的推理强度按钮。
func (a *view) buildThinkingTriggerFor(p theme.Palette, iconOnly bool, cp *state.ChatPane) {
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainSettings)
		return len(a.Models) > 0
	}, func() {
		m := locales.In(ui.Current().Locale())
		reduced, hoveredSig := a.ReduceMotion() || p.Reduced, ui.NewSignal(false)
		type triggerSnap struct {
			optVal, optLabel, tip string
			menuOpen              bool
		}
		scopeMemo := ui.NewMemo(func() string {
			_ = a.Signals.Watch(kit.DomainOverlays)
			_ = a.Signals.Watch(kit.DomainComposer)
			_ = a.Signals.Watch(kit.DomainSettings)
			_ = a.Signals.Watch(kit.DomainChat)
			return paneSessionMotionScope(a.App, cp)
		})
		snapMemo := ui.NewMemo(func() triggerSnap {
			_ = a.Signals.Watch(kit.DomainOverlays)
			_ = a.Signals.Watch(kit.DomainComposer)
			_ = a.Signals.Watch(kit.DomainSettings)
			_ = a.Signals.Watch(kit.DomainChat)
			options, idx := a.thinkingModelAndOptions(cp)
			opt := options[idx]
			lbl := opt.Label(m)
			menuOpen := a.Overlays.ThinkingMenuOpen && (a.Overlays.AnchorPaneID == "" || cp == nil || a.Overlays.AnchorPaneID == cp.ID)
			return triggerSnap{optVal: string(opt.Value), optLabel: lbl, tip: m.EffortTriggerTooltip(lbl), menuOpen: menuOpen}
		})
		activeHover := ui.NewMemo(func() bool { return snapMemo.Get().menuOpen || hoveredSig.Get() })

		attrs := []s.Attr{
			s.NoShrink(true), s.Radius(p.RBtn), s.Cursor(s.CursorPointer), theme.HoverAttr(p.Animating),
			s.Dynamic(func() s.Attr {
				if activeHover.Get() {
					return s.Background(p.CardHover)
				}
				return s.Background(s.Transparent)
			}),
		}
		if iconOnly {
			attrs = append(attrs, s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center))
		} else {
			attrs = append(attrs, s.Height(28), s.Padding(0, 6), s.Gap(3), s.Align(s.Center))
		}

		btn := ui.ButtonBase().Key(paneScopedKey(cp, "thinking-btn")).Style(attrs...).
			Label(func() string { return snapMemo.Get().tip }).
			Tooltip(func() string { return snapMemo.Get().tip }).
			OnHover(hoveredSig.Set)
		if cp != nil {
			cp.ThinkingBtnHandle = btn
		}
		if cp == nil || a.IsLegacyPrimaryPane(cp) {
			a.Overlays.ThinkingBtnHandle = btn
		}

		roll := anim.VerticalRollTransition()
		btn.Children(func() {
			textCol := func() s.Color {
				if activeHover.Get() {
					return p.Ink
				}
				return p.InkMuted
			}
			ui.DynamicOn(activeHover.Get, func(hot bool) {
				icFg := p.Icon
				if hot {
					icFg = p.Ink
				}
				kit.AnimatedIcon(paneScopedKey(cp, "effort-brain"), icons.Brain, 14, icFg, activeHover, reduced)
			})
			if !iconOnly {
				ui.DynamicOn(scopeMemo.Get, func(scope string) {
					ui.Box().Key(paneScopedKey(cp, "effort-trigger-slot:"+scope)).Style(
						s.Height(22), s.Justify(s.Center), s.Align(s.Center), s.Overflow(s.Clip),
					).Children(func() {
						ui.DynamicOn(func() string { return snapMemo.Get().optVal }, func(val string) {
							lblBox := ui.Box().Key(paneScopedKey(cp, "effort-trigger-label-"+val))
							if !reduced {
								p.Motion(lblBox, roll)
							}
							lblBox.Children(func() {
								ui.Text(func() string { return snapMemo.Get().optLabel }).Style(
									s.FontSize(theme.FontControl), s.FontWeight(theme.WeightRegular), s.TextColor(textCol), s.SingleLine(true),
								)
							})
						})
					})
				})
				kit.DropdownChevron(paneScopedKey(cp, "effort-chev"), func() bool { return snapMemo.Get().menuOpen }, 12, p.IconMuted, reduced)
			}
		})
		btn.OnClick(func() {
			open := !snapMemo.Peek().menuOpen
			a.CloseTransientPopovers()
			if open {
				options, idx := a.thinkingModelAndOptions(cp)
				_ = options
				a.Overlays.ThinkingMenuOpen = true
				a.Overlays.ThinkingHelpOpen = false
				a.SetAnchorPane(cp)
				a.Overlays.ThinkingSliderVal = float64(idx)
			} else {
				a.ClearAnchorPane()
			}
			a.Signals.Notify(kit.DomainOverlays)
		})
	})
}

// buildThinkingMenu 画点开推理强度按钮后的点阵滑杆弹层。
func (a *view) buildThinkingMenu(p theme.Palette) {
	kit.PopoverHost(p, func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSettings)
		return a.Overlays.ThinkingMenuOpen
	}, kit.PopoverHostOptions{}, func() {
		if len(a.Models) == 0 {
			a.Overlays.ThinkingMenuOpen = false
			return
		}
		c := ui.Current()
		m, reduced := locales.In(c.Locale()), a.ReduceMotion() || p.Reduced
		targetPane := state.AnchorPane(a.App)
		options, initIdx := a.thinkingModelAndOptions(targetPane)
		maxIdx := len(options) - 1
		if int(math.Round(a.Overlays.ThinkingSliderVal)) != initIdx {
			a.Overlays.ThinkingSliderVal = float64(initIdx)
		}

		roll := anim.VerticalRollTransition()
		const contentW float32 = kit.PopoverWidthDefault - 2 - 24
		singleLineH := c.ShapeText("Ag", s.FontSize(13), 0).Height
		if singleLineH <= 0 {
			singleLineH = 13
		}
		const detailLineH float32 = 13 * 1.5
		detailMinH := detailLineH
		for _, opt := range options {
			h := c.ShapeText(opt.Detail(m), s.FontSize(13), contentW).Height
			lines := max(1, int(math.Ceil(float64(h)/float64(singleLineH)-0.1)))
			detailMinH = max(detailMinH, float32(lines)*detailLineH)
		}

		curIdxMemo := ui.NewMemo(func() int {
			_ = a.Signals.Watch(kit.DomainOverlays)
			_ = a.Signals.Watch(kit.DomainSettings)
			_ = a.Signals.Watch(kit.DomainChat)
			_, idx := a.thinkingModelAndOptions(targetPane)
			return min(max(0, idx), maxIdx)
		})
		helpOpenMemo := ui.NewMemo(func() bool {
			_ = a.Signals.Watch(kit.DomainOverlays)
			return a.Overlays.ThinkingHelpOpen
		})

		anchorBtn := state.AnchorButtonHandle(a.App, func(cp *state.ChatPane) ui.Element { return cp.ThinkingBtnHandle }, a.Overlays.ThinkingBtnHandle)
		kit.Popover(p, kit.PopoverSpec{
			Key: "thinking-menu", Anchor: anchorBtn, Column: state.AnchorPaneHandle(a.App),
			Placement: kit.PopoverTop, Align: kit.PopoverAlignCenter, Width: kit.PopoverWidthDefault,
			Surface: kit.PopoverSurfacePanel, ClosePolicy: kit.PopoverKeepOpen, Role: ui.RoleGroup, Label: m.EffortTitle(),
			OnClose: func() {
				a.Overlays.ThinkingMenuOpen = false
				a.Overlays.ThinkingHelpOpen = false
				a.ClearAnchorPane()
				a.Signals.Notify(kit.DomainOverlays)
			},
			Body: func(_ ui.Element) {
				ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12)).Children(func() {
					// 标题行：推理强度 + 当前档位（普通蓝 / 最高档紫）+ 右侧「?」帮助按钮。
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.Text(m.EffortTitle()).Style(s.FontSize(14), s.TextColor(p.InkMuted), s.SingleLine(true))
						ui.DynamicOn(curIdxMemo.Get, func(idx int) {
							opt, atMax := options[idx], len(options) > 1 && idx == maxIdx
							valCol := p.Accent
							if atMax {
								valCol = p.Violet
							}
							box := ui.Box().Key("effort-menu-val-" + string(opt.Value))
							p.Motion(box, roll).Children(func() {
								ui.Text(opt.Label(m)).Style(s.FontSize(14), s.FontWeight(500), s.TextColor(valCol), s.SingleLine(true))
							})
						})
						ui.Spacer()
						ui.DynamicOn(helpOpenMemo.Get, func(helpOpen bool) {
							kit.IconButton(p, kit.IconButtonSpec{
								Key: "effort-help-btn", Icon: icons.CircleHelp, Label: m.EffortHelpButton(),
								Size: 22, IconSize: 13, Radius: p.RBtn, Active: helpOpen,
								OnClick: func() {
									a.Overlays.ThinkingHelpOpen = !a.Overlays.ThinkingHelpOpen
									a.Signals.Notify(kit.DomainOverlays)
								},
							})
						})
					})

					// 方向标注：更快 ↔ 更聪明。
					ui.Row().Style(s.Width(s.Fill), s.Margin(8, 0, 6, 0), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
						ui.Text(m.EffortFaster()).Style(s.FontSize(13), s.TextColor(p.InkFaint), s.SingleLine(true))
						ui.Text(m.EffortSmarter()).Style(s.FontSize(13), s.TextColor(p.InkFaint), s.SingleLine(true))
					})

					// 点阵分档滑杆（19 列 × 3 行，支持点击、拖拽与方向键切档）。
					a.buildEffortDotSlider(m, targetPane, curIdxMemo, maxIdx, options, reduced, p)

					// 当前档位说明，固定为最大说明高度避免换档抖动。
					ui.Box().Style(s.Width(s.Fill), s.Margin(8, 0, 0, 0), s.MinHeight(detailMinH)).Children(func() {
						ui.DynamicOn(curIdxMemo.Get, func(idx int) {
							opt := options[idx]
							box := ui.Box().Key("effort-detail-" + string(opt.Value)).Style(s.Width(s.Fill))
							p.Motion(box, roll).Children(func() {
								ui.Text(opt.Detail(m)).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(p.InkFaint))
							})
						})
					})

					// 可折叠的各档位说明（点击右上角「?」展开/收起）。
					anim.PlumeCollapsibleBlock("effort-help", helpOpenMemo, reduced, func() {
						ui.Column().Style(
							s.Width(s.Fill), s.Margin(10, 0, 0, 0), s.Padding(10, 0, 0, 0),
							s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft), s.Gap(4),
						).Children(func() {
							for idx, entry := range options {
								eIdx, eOpt := idx, entry
								ui.Row().Key("effort-help-"+string(eOpt.Value)).Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
									ui.Text(eOpt.Label(m)).Style(
										s.MinWidth(28), s.NoShrink(true), s.FontSize(12), s.LineHeight(1.5),
										s.TextColor(func() s.Color {
											if curIdxMemo.Get() == eIdx {
												return p.Ink
											}
											return p.InkFaint
										}),
									)
									ui.Text(eOpt.Detail(m)).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.LineHeight(1.5), s.TextColor(p.InkFaint))
								})
							}
							ui.Text(m.EffortProviderNote()).Style(s.Padding(4, 0, 0, 0), s.FontSize(12), s.LineHeight(1.5), s.TextColor(p.InkFaint))
						})
					})
				})
			},
		})
	})
}

func (a *view) buildEffortDotSlider(m locales.Messages, targetPane *state.ChatPane, curIdxMemo *ui.Memo[int], maxIdx int, options []kit.ThinkingOption, reduced bool, p theme.Palette) {
	sliderSig := ui.NewSignal(float64(ui.Untrack(curIdxMemo.Get)))
	slider := ui.SliderBase(sliderSig, 0.0, float64(maxIdx), ui.SliderOptions{Step: 1}).Key("effort-slider").Style(
		s.Width(s.Fill), s.Height(24), s.Padding(0, 8), s.Cursor(s.CursorPointer),
	).Label(m.EffortSliderLabel())

	animRatio := anim.AnimateToOrJump(func() float32 {
		if maxIdx <= 0 {
			return 0
		}
		return float32(curIdxMemo.Get()) / float32(maxIdx)
	}, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut}, func() bool { return reduced })
	atMaxMemo := ui.NewMemo(func() bool { return len(options) > 1 && curIdxMemo.Get() == maxIdx })

	ui.Watch(animRatio.Get, func(_, _ float32) { slider.Repaint() })
	ui.Watch(atMaxMemo.Get, func(_, _ bool) { slider.Repaint() })

	slider.Draw(func(painter *ui.Painter, r ui.Rect) {
		ratio, atMax := animRatio.Peek(), atMaxMemo.Peek()
		litCols := int(math.Round(float64(ratio) * effortSliderCols))
		painter.Fill(r, p.Card, p.RSM)

		const (
			insetX  float32 = 6
			colGap  float32 = 1
			dotSize float32 = 3
			rowGap  float32 = 3
		)
		innerW := max(float32(1), r.W-insetX*2)
		colW := (innerW - float32(effortSliderCols-1)*colGap) / float32(effortSliderCols)
		gridH := float32(effortSliderRows)*dotSize + float32(effortSliderRows-1)*rowGap
		topY := r.Y + (r.H-gridH)/2

		litColor := p.Accent
		if atMax {
			litColor = p.Violet
		}
		dimColor := p.InkFaint.Alpha(0.30)
		animateThrust := atMax && litCols > 0 && !reduced
		var nowMs float64
		if animateThrust {
			painter.AnimationFrameRate(anim.DecorativeFrameRate)
			nowMs = float64(painter.Now().UnixMilli())
		}

		for col := range effortSliderCols {
			lit := col < litCols
			cx := r.X + insetX + float32(col)*(colW+colGap) + colW/2
			intensity := float32(0.32) + (float32(col)/float32(effortSliderCols-1))*0.68
			for row := range effortSliderRows {
				cy := topY + float32(row)*(dotSize+rowGap) + dotSize/2
				sz, colPaint := dotSize, dimColor
				if lit {
					alpha := intensity
					if animateThrust {
						var scale float32
						alpha, scale = effortThrustPulse(nowMs, col, row, intensity)
						sz = dotSize * scale
					}
					colPaint = litColor.Alpha(alpha)
				}
				painter.Fill(ui.Rect{X: cx - sz/2, Y: cy - sz/2, W: sz, H: sz}, colPaint, 0)
			}
		}

		knobCX, knobCY := r.X+8+ratio*max(float32(0), r.W-16), r.Y+r.H/2
		kit.DrawWhiteKnob(painter, ui.Rect{X: knobCX - 7.5, Y: knobCY - 7.5, W: 15, H: 15}, p.RXS, p.DarkMix)
	})

	slider.OnChange(func() {
		nextIdx := min(max(0, int(math.Round(sliderSig.Peek()))), maxIdx)
		a.Overlays.ThinkingSliderVal = float64(nextIdx)
		if float64(nextIdx) != sliderSig.Peek() {
			sliderSig.Set(float64(nextIdx))
		}
		nextEffort := options[nextIdx].Value
		if modelmenu.ThinkingEffortForPane(a.App, a.host.ModelMenu, targetPane) != nextEffort {
			modelmenu.ChooseThinkingEffortForPane(a.App, a.host.ModelMenu, targetPane, nextEffort)
		}
		a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings, kit.DomainChat)
	})
}
