package running

import (
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/modelmenu"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// effort.go 对齐旧 Plume EffortTrigger.tsx / EffortMenu.tsx / models.css：
// - 输入框里和 ModelTrigger 成对排在右侧：Brain 图标 + 翻滚档位字 + 下拉箭头；
// - 弹出面板为 224px 宽点阵滑杆（19 列 × 3 行），左边快、右边聪明，下方显示当前档位说明；
// - 最高一档切紫色并播从滑块往回跑的脉冲；右上角「?」按钮可展开/收起各档位说明。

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

// buildThinkingTriggerFor 为指定 ChatPane 画输入框右侧与模型选择器成对的推理强度按钮。
func (a *view) buildThinkingTriggerFor(c *ui.Context, p theme.Palette, iconOnly bool, cp *state.ChatPane) {
	if len(a.Models) == 0 {
		return
	}
	m := locales.In(c.Locale())
	model, ok := modelmenu.ModelForPane(a.App, a.host.ModelMenu, cp)
	if !ok {
		model = a.CurrentComposerModel(a.ModelIdx)
	}
	options := kit.ThinkingOptionsForModel(model.SupportsThinking, model.ThinkingOptions)
	opt := options[kit.ThinkingOptionIndex(modelmenu.ThinkingEffortForPane(a.App, a.host.ModelMenu, cp), options)]
	optLabel := opt.Label(m)
	tip := m.EffortTriggerTooltip(optLabel)
	var btn ui.Element
	if iconOnly {
		btn = ui.ButtonBase(paneKey(cp, c, "thinking-btn")).Size(28, 28).Shrink(0).Radius(p.RBtn).Center().
			Cursor(ui.CursorPointer).Label(tip).Tooltip(tip)
	} else {
		btn = ui.ButtonBase(paneKey(cp, c, "thinking-btn")).Height(28).Shrink(0).Padding(0, 6).Radius(p.RBtn).Gap(3).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(tip).Tooltip(tip)
	}
	if cp != nil {
		btn.Bind(&cp.ThinkingBtnHandle)
	}
	if cp == nil || a.IsLegacyPrimaryPane(cp) {
		btn.Bind(&a.Overlays.ThinkingBtnHandle)
	}
	menuOpenHere := a.Overlays.ThinkingMenuOpen && (a.Overlays.AnchorPaneID == "" || cp == nil || a.Overlays.AnchorPaneID == cp.ID)
	bg := ui.Transparent
	iconFg := p.Icon
	fg := p.InkMuted
	if menuOpenHere || btn.Hovered() {
		bg = p.CardHover
		iconFg, fg = p.Ink, p.Ink
	}
	p.Hover(btn.Background(bg))
	reduced := a.ReduceMotion(c)
	activeHover := menuOpenHere || btn.Hovered()

	if iconOnly {
		btn.Children(func() {
			kit.AnimatedIcon(c, paneScopedKey(cp, "effort-brain"), icons.Brain, 14, iconFg, activeHover, reduced)
		})
	} else {
		roll := anim.VerticalRollTransition()
		slotKey := "effort-trigger-slot:" + paneSessionMotionScope(a.App, cp)
		btn.Children(func() {
			kit.AnimatedIcon(c, paneScopedKey(cp, "effort-brain"), icons.Brain, 14, iconFg, activeHover, reduced)
			ui.Box(paneKey(cp, c, slotKey)).Height(22).Justify(ui.Center).AlignItems(ui.Center).Clip().Children(func() {
				lblBox := ui.Box(paneKey(cp, c, "effort-trigger-label-"+string(opt.Value)))
				if !reduced {
					p.Motion(lblBox, roll)
				}
				lblBox.Children(func() {
					ui.Text(c, optLabel).FontSize(theme.FontControl).FontWeight(theme.WeightRegular).TextColor(fg).SingleLine()
				})
			})
			kit.AnimatedIcon(c, paneScopedKey(cp, "effort-chev"), icons.ChevronDown, 12, p.IconMuted, activeHover, reduced)
		})
	}
	btn.OnClick(func() {
		open := !menuOpenHere
		a.CloseTransientPopovers()
		if open {
			a.Overlays.ThinkingMenuOpen = true
			a.Overlays.ThinkingHelpOpen = false
			a.SetAnchorPane(cp)
			a.Overlays.ThinkingSliderVal = float64(kit.ThinkingOptionIndex(modelmenu.ThinkingEffortForPane(a.App, a.host.ModelMenu, cp), options))
		} else {
			a.ClearAnchorPane()
		}
	})
}

// buildThinkingMenu 画点开推理强度按钮后的点阵滑杆弹层。
func (a *view) buildThinkingMenu(c *ui.Context, p theme.Palette) {
	if !a.Overlays.ThinkingMenuOpen {
		return
	}
	if len(a.Models) == 0 {
		a.Overlays.ThinkingMenuOpen = false
		return
	}
	m := locales.In(c.Locale())
	targetPane := state.AnchorPane(a.App)
	model, ok := modelmenu.ModelForPane(a.App, a.host.ModelMenu, targetPane)
	if !ok {
		model = a.CurrentComposerModel(a.ModelIdx)
	}
	options := kit.ThinkingOptionsForModel(model.SupportsThinking, model.ThinkingOptions)
	curIdx := kit.ThinkingOptionIndex(modelmenu.ThinkingEffortForPane(a.App, a.host.ModelMenu, targetPane), options)
	curOpt := options[curIdx]
	maxIdx := len(options) - 1
	atMax := len(options) > 1 && curIdx == maxIdx

	// 滑杆绑定持久化字段 a.thinkingSliderVal；若档位从外部（如设置页）改动则先对齐。
	if int(math.Round(a.Overlays.ThinkingSliderVal)) != curIdx {
		a.Overlays.ThinkingSliderVal = float64(curIdx)
	}

	roll := anim.VerticalRollTransition()
	const contentW float32 = kit.PopoverWidthDefault - 2 - 24 // 224 卡片宽 - 2px 边框 - 左右各 12px 内衬

	// 预先量出所有档位说明的最大高度，换档时下面高度不变、滑杆不上下跳动。
	_, singleLineH := c.MeasureText(0, ui.Span{Text: "Ag", Size: 13})
	if singleLineH <= 0 {
		singleLineH = 13
	}
	const detailLineH float32 = 13 * 1.5
	detailMinH := detailLineH
	for _, opt := range options {
		_, h := c.MeasureText(contentW, ui.Span{Text: opt.Detail(m), Size: 13})
		lines := max(1, int(math.Ceil(float64(h)/float64(singleLineH)-0.1)))
		if need := float32(lines) * detailLineH; need > detailMinH {
			detailMinH = need
		}
	}

	anchorBtn := state.AnchorButtonHandle(a.App, func(cp *state.ChatPane) ui.Handle { return cp.ThinkingBtnHandle }, a.Overlays.ThinkingBtnHandle)
	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "thinking-menu",
		AnchorHandle: anchorBtn,
		ColumnHandle: state.AnchorPaneHandle(a.App),
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignCenter,
		Width:        kit.PopoverWidthDefault,
		Surface:      kit.PopoverSurfacePanel,
		Role:         ui.RoleGroup,
		Label:        m.EffortTitle(),
		OnClose: func() {
			a.Overlays.ThinkingMenuOpen = false
			a.Overlays.ThinkingHelpOpen = false
			a.ClearAnchorPane()
		},
		Body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Padding(10, 12).Children(func() {
				// 标题行：推理强度 + 当前档位（普通蓝 / 最高档紫）+ 右侧「?」帮助按钮。
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, m.EffortTitle()).FontSize(14).TextColor(p.InkMuted).SingleLine()
					valColor := p.Accent
					if atMax {
						valColor = p.Violet
					}
					p.Motion(ui.Box(c.Key("effort-menu-val-"+string(curOpt.Value))), roll).Children(func() {
						ui.Text(c, curOpt.Label(m)).FontSize(14).FontWeight(500).TextColor(valColor).SingleLine()
					})
					ui.Spacer(c)

					kit.IconButton(c, p, kit.IconButtonSpec{
						Key:      "effort-help-btn",
						Icon:     icons.CircleHelp,
						Label:    m.EffortHelpButton(),
						Size:     22,
						IconSize: 13,
						Radius:   p.RBtn,
						Active:   a.Overlays.ThinkingHelpOpen,
						OnClick: func() {
							a.Overlays.ThinkingHelpOpen = !a.Overlays.ThinkingHelpOpen
						},
					})
				})

				// 方向标注：更快 ↔ 更聪明。
				ui.Row(c).FillWidth().Margin(8, 0, 6, 0).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.EffortFaster()).FontSize(13).TextColor(p.InkFaint).SingleLine()
					ui.Text(c, m.EffortSmarter()).FontSize(13).TextColor(p.InkFaint).SingleLine()
				})

				// 点阵分档滑杆（19 列 × 3 行，支持点击、拖拽与方向键切档）。
				a.buildEffortDotSlider(c, m, targetPane, curIdx, maxIdx, atMax, options, p)

				// 当前档位说明，固定为最大说明高度避免换档抖动。
				ui.Box(c).FillWidth().Margin(8, 0, 0, 0).MinHeight(detailMinH).Children(func() {
					p.Motion(ui.Box(c.Key("effort-detail-"+string(curOpt.Value))).FillWidth(), roll).Children(func() {
						ui.Text(c, curOpt.Detail(m)).FontSize(13).LineHeight(1.5).TextColor(p.InkFaint)
					})
				})

				// 可折叠的各档位说明（点击右上角「?」展开/收起）。
				anim.PlumeCollapsibleBlock(c, "effort-help", a.Overlays.ThinkingHelpOpen, a.ReduceMotion(c), func() {
					ui.Column(c).FillWidth().Margin(10, 0, 0, 0).Padding(10, 0, 0, 0).
						BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Gap(4).Children(func() {
						for _, entry := range options {
							entryCol := p.InkFaint
							if entry.Value == curOpt.Value {
								entryCol = p.Ink
							}
							ui.Row(c.Key("effort-help-" + string(entry.Value))).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
								ui.Text(c, entry.Label(m)).MinWidth(28).Shrink(0).FontSize(12).LineHeight(1.5).TextColor(entryCol)
								ui.Text(c, entry.Detail(m)).Grow(1).MinWidth(0).FontSize(12).LineHeight(1.5).TextColor(p.InkFaint)
							})
						}
						ui.Text(c, m.EffortProviderNote()).
							Padding(4, 0, 0, 0).FontSize(12).LineHeight(1.5).TextColor(p.InkFaint)
					})
				})
			})
		},
	})
}

func (a *view) buildEffortDotSlider(c *ui.Context, m locales.Messages, targetPane *state.ChatPane, curIdx, maxIdx int, atMax bool, options []kit.ThinkingOption, p theme.Palette) {
	slider := ui.SliderBase(c.Key("effort-slider"), &a.Overlays.ThinkingSliderVal, 0, float64(maxIdx)).
		Step(1).FillWidth().Height(24).Padding(0, 8).
		Cursor(ui.CursorPointer).Label(m.EffortSliderLabel())

	reduced := a.ReduceMotion(c)
	targetRatio := float32(0)
	if maxIdx > 0 {
		targetRatio = float32(curIdx) / float32(maxIdx)
	}
	animRatio := anim.AnimateToOrJump(slider, "effort-knob-ratio", targetRatio, ui.Animation{
		Duration: anim.PlumeDurationBase,
		Ease:     anim.EasePlumeOut,
	}, reduced)
	litCols := int(math.Round(float64(animRatio) * effortSliderCols))

	slider.Draw(func(painter *ui.Painter, r ui.Rect) {
		// 1. 轨道底色（bg-card + rounded-md）。
		painter.Fill(r, p.Card, p.RSM)

		// 2. 19 × 3 点阵，左亮右暗，亮段自左向右渐强；最高档切紫色并播往回跑的脉冲。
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
				sz := dotSize
				colPaint := dimColor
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

		// 3. 白色圆角滑块旋钮（.plume-knob，15×15，落在亮与不亮的分界上）。
		knobCX := r.X + 8 + animRatio*max(float32(0), r.W-16)
		knobCY := r.Y + r.H/2
		knobRect := ui.Rect{X: knobCX - 7.5, Y: knobCY - 7.5, W: 15, H: 15}
		kit.DrawWhiteKnob(painter, knobRect, p.RXS, p.DarkMix)
	})

	slider.OnChange(func() {
		nextIdx := min(max(0, int(math.Round(a.Overlays.ThinkingSliderVal))), maxIdx)
		a.Overlays.ThinkingSliderVal = float64(nextIdx)
		nextEffort := options[nextIdx].Value
		if modelmenu.ThinkingEffortForPane(a.App, a.host.ModelMenu, targetPane) != nextEffort {
			modelmenu.ChooseThinkingEffortForPane(a.App, a.host.ModelMenu, targetPane, nextEffort)
		}
	})
}
