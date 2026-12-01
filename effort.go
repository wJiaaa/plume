package main

import (
	"math"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/llm"
	"plume/internal/locales"
)

// effort.go 对齐旧 Plume EffortTrigger.tsx / EffortMenu.tsx / models.css：
// - 输入框里和 ModelTrigger 成对排在右侧：Brain 图标 + 翻滚档位字 + 下拉箭头；
// - 弹出面板为 224px 宽点阵滑杆（19 列 × 3 行），左边快、右边聪明，下方显示当前档位说明；
// - 最高一档切紫色并播从滑块往回跑的脉冲；右上角「?」按钮可展开/收起各档位说明。

const (
	effortSliderCols = 19
	effortSliderRows = 3
)

type thinkingOption struct {
	value  llm.ThinkingEffort
	label  func(locales.Messages) string
	detail func(locales.Messages) string
}

// thinkingOptions 对齐旧 Plume DEFAULT_THINKING_OPTIONS 与 zh-CN.ts 文案。
var thinkingOptions = []thinkingOption{
	{
		value:  llm.ThinkingOff,
		label:  func(m locales.Messages) string { return m.SettingsThinkingOff() },
		detail: func(m locales.Messages) string { return m.EffortOffDetail() },
	},
	{
		value:  llm.ThinkingLow,
		label:  func(m locales.Messages) string { return m.SettingsThinkingLow() },
		detail: func(m locales.Messages) string { return m.EffortLowDetail() },
	},
	{
		value:  llm.ThinkingMedium,
		label:  func(m locales.Messages) string { return m.SettingsThinkingMedium() },
		detail: func(m locales.Messages) string { return m.EffortMediumDetail() },
	},
	{
		value:  llm.ThinkingHigh,
		label:  func(m locales.Messages) string { return m.SettingsThinkingHigh() },
		detail: func(m locales.Messages) string { return m.EffortHighDetail() },
	},
}

func thinkingEffortIndex(e llm.ThinkingEffort) int {
	norm := llm.NormalizeThinkingEffort(e)
	for i, opt := range thinkingOptions {
		if opt.value == norm {
			return i
		}
	}
	return 0
}

func thinkingEffortOption(e llm.ThinkingEffort) thinkingOption {
	return thinkingOptions[thinkingEffortIndex(e)]
}

func thinkingEffortLabel(e llm.ThinkingEffort) string {
	return thinkingEffortOption(e).label(locales.In(i18n.Locale()))
}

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
		k := easePlumeSoft(t / 0.18)
		return baseIntensity + (1-baseIntensity)*k, 1 + 0.35*k
	case t < 0.70:
		k := easePlumeSoft((t - 0.18) / 0.52)
		return 1 - (1-baseIntensity)*k, 1.35 - 0.35*k
	default:
		return baseIntensity, 1
	}
}

// buildThinkingTrigger 画输入框右侧与模型选择器成对的推理强度按钮。
func (a *app) buildThinkingTrigger(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	opt := thinkingEffortOption(a.prefs.thinkingEffort())
	optLabel := opt.label(m)
	tip := m.EffortTriggerTooltip(optLabel)
	btn := ui.ButtonBase(c.Key("thinking-btn")).Height(28).Padding(0, 6).Radius(p.rBtn).Gap(4).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(tip).Tooltip(tip).
		Bind(&a.thinkingBtnHandle)
	bg := ui.Transparent
	if a.thinkingMenuOpen || btn.Hovered() {
		bg = p.cardHover
	}
	btn.Background(bg).Transition(motion.HoverColors())

	roll := verticalRollTransition()
	btn.Children(func() {
		ui.Icon(c, iconBrain).Size(16, 16).TextColor(p.ink).Shrink(0)
		ui.Box(c.Key("effort-trigger-label-" + string(opt.value))).Transition(roll).Children(func() {
			ui.Text(c, optLabel).FontSize(14).FontWeight(400).TextColor(p.ink).SingleLine()
		})
		ui.Icon(c, iconChevronDown).Size(14, 14).TextColor(p.inkMuted).Shrink(0)
	})
	btn.OnClick(func() {
		open := !a.thinkingMenuOpen
		a.closeTransientPopovers()
		if open {
			a.thinkingMenuOpen = true
			a.thinkingHelpOpen = false
			a.thinkingSliderVal = float64(thinkingEffortIndex(a.prefs.thinkingEffort()))
		}
	})
}

// buildThinkingMenu 画点开推理强度按钮后的点阵滑杆弹层。
func (a *app) buildThinkingMenu(c *ui.Context, p palette) {
	if !a.thinkingMenuOpen {
		return
	}
	m := locales.In(c.Locale())
	curIdx := thinkingEffortIndex(a.prefs.thinkingEffort())
	curOpt := thinkingOptions[curIdx]
	maxIdx := len(thinkingOptions) - 1
	atMax := len(thinkingOptions) > 0 && curIdx == maxIdx

	// 滑杆绑定持久化字段 a.thinkingSliderVal；若档位从外部（如设置页）改动则先对齐。
	if int(math.Round(a.thinkingSliderVal)) != curIdx {
		a.thinkingSliderVal = float64(curIdx)
	}

	roll := verticalRollTransition()
	const contentW float32 = popoverWidthDefault - 2 - 24 // 224 卡片宽 - 2px 边框 - 左右各 12px 内衬

	// 预先量出所有档位说明的最大高度，换档时下面高度不变、滑杆不上下跳动。
	_, singleLineH := c.MeasureText(0, ui.Span{Text: "Ag", Size: 13})
	if singleLineH <= 0 {
		singleLineH = 13
	}
	const detailLineH float32 = 13 * 1.5
	detailMinH := detailLineH
	for _, opt := range thinkingOptions {
		_, h := c.MeasureText(contentW, ui.Span{Text: opt.detail(m), Size: 13})
		lines := max(1, int(math.Ceil(float64(h)/float64(singleLineH)-0.1)))
		if need := float32(lines) * detailLineH; need > detailMinH {
			detailMinH = need
		}
	}

	a.buildPopover(c, p, popoverSpec{
		key:          "thinking-menu",
		anchorHandle: a.thinkingBtnHandle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignCenter,
		width:        popoverWidthDefault,
		surface:      popoverSurfacePanel,
		role:         ui.RoleGroup,
		label:        m.EffortTitle(),
		onClose: func() {
			a.thinkingMenuOpen = false
			a.thinkingHelpOpen = false
		},
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Padding(10, 12).Children(func() {
				// 标题行：推理强度 + 当前档位（普通蓝 / 最高档紫）+ 右侧「?」帮助按钮。
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, m.EffortTitle()).FontSize(14).TextColor(p.inkMuted).SingleLine()
					valColor := p.accent
					if atMax {
						valColor = p.violet
					}
					ui.Box(c.Key("effort-menu-val-" + string(curOpt.value))).Transition(roll).Children(func() {
						ui.Text(c, curOpt.label(m)).FontSize(14).FontWeight(500).TextColor(valColor).SingleLine()
					})
					ui.Spacer(c)

					iconButton(c, p, iconButtonSpec{
						key:      "effort-help-btn",
						icon:     iconCircleHelp,
						label:    m.EffortHelpButton(),
						size:     22,
						iconSize: 13,
						radius:   p.rBtn,
						active:   a.thinkingHelpOpen,
						onClick: func() {
							a.thinkingHelpOpen = !a.thinkingHelpOpen
						},
					})
				})

				// 方向标注：更快 ↔ 更聪明。
				ui.Row(c).FillWidth().Margin(8, 0, 6, 0).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.EffortFaster()).FontSize(13).TextColor(p.inkFaint).SingleLine()
					ui.Text(c, m.EffortSmarter()).FontSize(13).TextColor(p.inkFaint).SingleLine()
				})

				// 点阵分档滑杆（19 列 × 3 行，支持点击、拖拽与方向键切档）。
				a.buildEffortDotSlider(c, m, curIdx, maxIdx, atMax, p)

				// 当前档位说明，固定为最大说明高度避免换档抖动。
				ui.Box(c).FillWidth().Margin(8, 0, 0, 0).MinHeight(detailMinH).Children(func() {
					ui.Box(c.Key("effort-detail-" + string(curOpt.value))).FillWidth().Transition(roll).Children(func() {
						ui.Text(c, curOpt.detail(m)).FontSize(13).LineHeight(1.5).TextColor(p.inkFaint)
					})
				})

				// 可折叠的各档位说明（点击右上角「?」展开/收起）。
				plumeCollapsibleBlock(c, "effort-help", a.thinkingHelpOpen, a.reduceMotion(c), func() {
					ui.Column(c).FillWidth().Margin(10, 0, 0, 0).Padding(10, 0, 0, 0).
						BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Gap(4).Children(func() {
						for _, entry := range thinkingOptions {
							entryCol := p.inkFaint
							if entry.value == curOpt.value {
								entryCol = p.ink
							}
							ui.Row(c.Key("effort-help-" + string(entry.value))).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
								ui.Text(c, entry.label(m)).MinWidth(28).Shrink(0).FontSize(12).LineHeight(1.5).TextColor(entryCol)
								ui.Text(c, entry.detail(m)).Grow(1).MinWidth(0).FontSize(12).LineHeight(1.5).TextColor(p.inkFaint)
							})
						}
						ui.Text(c, m.EffortProviderNote()).
							Padding(4, 0, 0, 0).FontSize(12).LineHeight(1.5).TextColor(p.inkFaint)
					})
				})
			})
		},
	})
}

func (a *app) buildEffortDotSlider(c *ui.Context, m locales.Messages, curIdx, maxIdx int, atMax bool, p palette) {
	slider := ui.SliderBase(c.Key("effort-slider"), &a.thinkingSliderVal, 0, float64(maxIdx)).
		Step(1).FillWidth().Height(24).Padding(0, 8).
		Cursor(ui.CursorPointer).Label(m.EffortSliderLabel())

	reduced := a.reduceMotion(c)
	targetRatio := float32(0)
	if maxIdx > 0 {
		targetRatio = float32(curIdx) / float32(maxIdx)
	}
	animRatio := slider.AnimateTo("effort-knob-ratio", targetRatio, animOrInstant(ui.Animation{
		Duration: plumeDurationBase,
		Ease:     easePlumeOut,
	}, reduced))
	litCols := int(math.Round(float64(animRatio) * effortSliderCols))

	slider.Draw(func(painter *ui.Painter, r ui.Rect) {
		// 1. 轨道底色（bg-card + rounded-md）。
		painter.Fill(r, p.card, p.rSM)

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

		litColor := p.accent
		if atMax {
			litColor = p.violet
		}
		dimColor := p.inkFaint.Alpha(0.30)
		animateThrust := atMax && litCols > 0 && !reduced
		var nowMs float64
		if animateThrust {
			painter.AnimationFrameRate(decorativeFrameRate)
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
		drawWhiteKnob(painter, knobRect, p.rXS, p.dark)
	})

	slider.OnChange(func() {
		nextIdx := min(max(0, int(math.Round(a.thinkingSliderVal))), maxIdx)
		a.thinkingSliderVal = float64(nextIdx)
		nextEffort := thinkingOptions[nextIdx].value
		if a.prefs.thinkingEffort() != nextEffort {
			a.prefs.ThinkingEffort = string(nextEffort)
			a.savePreferences()
		}
	})
}
