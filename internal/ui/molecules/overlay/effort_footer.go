// effort_footer.go 提供模型选择器共用的触发器内联 4 格递增强度柱与浮层底部 25×3 分档点阵滑杆组件。
package overlay

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

const (
	// EffortFootHeight 是模型弹层底部推理强度滑杆区（含 1px 顶部分隔线）的标准高度，供虚拟列表扣减视口。
	EffortFootHeight float32 = 62
	// EffortHintHeight 是推理强度区底部补充提示行（含 4px 顶间距）的高度增量，供虚拟列表扣减视口。
	EffortHintHeight float32 = 18

	// effortSliderCols 选用 25 列（24 等分间隔），确保 2/3/4/5/7 档的每个档位锚点都落在精确整数列上。
	effortSliderCols           = 25
	effortSliderRows           = 3
	effortSliderInsetX float32 = 11

	effortDecorativeFPS = 60
	effortAnimDuration  = 200 * time.Millisecond
)

var effortPulseEase = ui.CubicBezier(0.4, 0, 0.2, 1)

// EffortStop 描述推理强度点阵滑杆中的单个离散档位。
type EffortStop struct {
	ID    string        // 档位稳定标识（如 "off"、"low"、"medium"、"high"、"xhigh"、"max"）
	Label func() string // 响应式展示名称读取器
	IsOff bool          // 为 true 时不点亮轨道前段点阵，刻度激活态使用常规前景色
}

// EffortFooterSpec 配置模型选择浮层底部的「推理强度 + 25×3 点阵分档滑杆 + 可直点刻度」区域。
type EffortFooterSpec struct {
	Key          string        // 组件树稳定键前缀（空串默认 "menu-effort"）
	Title        func() string // 左侧标题文案读取器（如「推理强度」）
	SliderLabel  func() string // 滑杆无障碍标签读取器（如「调整推理强度」）
	ShowHint     func() bool   // 可选：补充提示行显隐读取器；为 nil 且 Hint 非空时常显
	Hint         func() string // 可选：底栏次要文字提示读取器（隐藏时不占位置）
	Stops        []EffortStop  // 离散档位列表（少于 2 档时不渲染）
	CurrentIndex func() int    // 当前生效档位下标响应式读取器
	Reduced      func() bool   // 减弱动效读取器（nil 时读取 theme.ReducedOf）
	OnSelect     func(index int, id string)
}

// EffortInlineBarLitCount 计算内联 4 格信号柱应点亮的格数（关闭态返回 0，其余至少点亮 1 格）。
func EffortInlineBarLitCount(idx, total int, isOff bool) int {
	if total <= 0 || isOff {
		return 0
	}
	ratio := float64(idx+1) / float64(total)
	return max(1, int(math.Round(ratio*4)))
}

// InlineEffortBars 在模型选择触发器或只读徽章内绘制 4 格静态递增强度柱（非独立按钮，稳态 0fps）。
func InlineEffortBars(pal ui.Reader[theme.Palette], litCountFn func() int, isMaxFn func() bool) {
	heights := [4]float32{4, 6, 8, 10}
	ui.Row().Style(s.Height(10), s.Gap(1.5), s.Align(s.End), s.NoShrink(true)).Children(func() {
		for idx, h := range heights {
			barIdx := idx
			ui.Box().Style(
				s.Width(2), s.Height(h), s.Radius(1),
				s.Background(func() s.Color {
					cur := pal.Get()
					if litCountFn != nil && barIdx < litCountFn() {
						if isMaxFn != nil && isMaxFn() {
							return cur.Violet
						}
						return cur.Accent
					}
					return cur.InkMuted.Alpha(0.26)
				}),
			)
		}
	})
}

func effortIdxFromPointerX(x, width float32, maxIdx int) int {
	if width <= effortSliderInsetX*2 || maxIdx <= 0 {
		return 0
	}
	ratio := min(float32(1), max(float32(0), (x-effortSliderInsetX)/(width-effortSliderInsetX*2)))
	return min(max(0, int(math.Round(float64(ratio)*float64(maxIdx)))), maxIdx)
}

func effortThrustPulse(nowMs float64, col, row int, baseIntensity float32) (alpha, scale float32) {
	const periodMs = 1500.0
	delayMs := float64((effortSliderCols-1-col)*26 + row*60)
	phase := math.Mod(nowMs-delayMs, periodMs)
	if phase < 0 {
		phase += periodMs
	}
	t := float32(phase / periodMs)
	switch {
	case t < 0.18:
		k := effortPulseEase(t / 0.18)
		return baseIntensity + (1-baseIntensity)*k, 1 + 0.35*k
	case t < 0.70:
		k := effortPulseEase((t - 0.18) / 0.52)
		return 1 - (1-baseIntensity)*k, 1.35 - 0.35*k
	default:
		return baseIntensity, 1
	}
}

func drawEffortWhiteKnob(painter *ui.Painter, rect ui.Rect, radius, darkMix float32) {
	painter.Shadow(rect, radius, 0, 1, theme.Lerp(2.5, 3, darkMix), 0, s.RGBA(0, 0, 0, theme.Lerp(0.16, 0.55, darkMix)))
	painter.Fill(rect, s.RGB(255, 255, 255), radius)
	painter.Border(rect, s.RGBA(0, 0, 0, theme.Lerp(0.14, 0.32, darkMix)), 1, radius)
}

// BuildEffortFooter 渲染弹层底部的「推理强度 + 25×3 分档点阵滑杆 + 可直点刻度」（少于 2 档时零占位返回）。
func BuildEffortFooter(spec EffortFooterSpec) {
	if len(spec.Stops) <= 1 {
		return
	}
	pal := theme.Reader()
	readRed := spec.Reduced
	if readRed == nil {
		readRed = theme.ReducedOf(pal)
	}
	keyPrefix := strings.TrimSpace(spec.Key)
	if keyPrefix == "" {
		keyPrefix = "menu-effort"
	}
	maxIdx := len(spec.Stops) - 1

	curIdxMemo := ui.NewMemo(func() int {
		if spec.CurrentIndex == nil {
			return 0
		}
		return min(max(0, spec.CurrentIndex()), maxIdx)
	})
	hoverIdxSig := ui.NewSignal(-1)

	commitIdx := func(nextIdx int) {
		nextIdx = min(max(0, nextIdx), maxIdx)
		if spec.OnSelect != nil {
			spec.OnSelect(nextIdx, spec.Stops[nextIdx].ID)
		}
	}

	ui.Column().Key(keyPrefix+"-footer").Style(
		s.Width(s.Fill), s.Padding(8, 12, 7, 12), s.Gap(4),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.BorderStrong),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Start)).Children(func() {
			if spec.Title != nil {
				ui.Row().Style(s.Height(24), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					ui.Text(spec.Title).Style(
						s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
					)
				})
			}
			ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				buildSteppedEffortDotSlider(keyPrefix, spec.Stops, curIdxMemo, hoverIdxSig, maxIdx, spec.SliderLabel, readRed, pal, commitIdx)
				buildEffortStopLabels(keyPrefix, spec.Stops, curIdxMemo, hoverIdxSig, pal, func(idx int) {
					hoverIdxSig.Set(-1)
					commitIdx(idx)
				})
			})
		})
		if spec.Hint != nil {
			showHint := spec.ShowHint
			if showHint == nil {
				showHint = func() bool { return true }
			}
			ui.Show(showHint, func() {
				ui.Text(spec.Hint).Key(keyPrefix+"-hint").Style(
					s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			})
		}
	})
}

func buildSteppedEffortDotSlider(
	keyPrefix string,
	stops []EffortStop,
	curIdxMemo *ui.Memo[int],
	hoverIdxSig *ui.Signal[int],
	maxIdx int,
	sliderLabel func() string,
	readRed func() bool,
	pal ui.Reader[theme.Palette],
	commitIdx func(int),
) {
	sliderSig := ui.NewSignal(float64(ui.Untrack(curIdxMemo.Get)))
	syncing := false
	dragging := false
	var wheelAccum float32

	stopCols := make(map[int]bool, len(stops))
	for i := range stops {
		col := int(math.Round(float64(i) / float64(maxIdx) * float64(effortSliderCols-1)))
		stopCols[col] = true
	}

	labelFn := sliderLabel
	if labelFn == nil {
		labelFn = func() string { return "" }
	}
	slider := ui.SliderBase(sliderSig, 0, float64(maxIdx), ui.SliderOptions{Step: 1}).Key(keyPrefix+"-slider").Style(
		s.Width(s.Fill), s.Height(24), s.Cursor(theme.ControlCursor()),
	).Label(labelFn).KeepFocus()

	syncSliderSignal := func(idx int) {
		if float64(idx) == sliderSig.Peek() {
			return
		}
		syncing = true
		sliderSig.Set(float64(idx))
		syncing = false
	}

	slider.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			dragging = true
			hoverIdxSig.Set(-1)
			nextIdx := effortIdxFromPointerX(ev.X, slider.LayoutBounds().W, maxIdx)
			syncSliderSignal(nextIdx)
			commitIdx(nextIdx)
		case ui.PointerMove:
			nextIdx := effortIdxFromPointerX(ev.X, slider.LayoutBounds().W, maxIdx)
			if dragging {
				if nextIdx != curIdxMemo.Peek() {
					syncSliderSignal(nextIdx)
					commitIdx(nextIdx)
				}
				return
			}
			if hoverIdxSig.Peek() != nextIdx {
				hoverIdxSig.Set(nextIdx)
			}
		case ui.PointerRelease, ui.PointerCancel:
			dragging = false
		}
	})
	slider.OnHover(func(in bool) {
		if !in && !dragging && hoverIdxSig.Peek() != -1 {
			hoverIdxSig.Set(-1)
		}
	})
	slider.OnChange(func() {
		if syncing || dragging {
			return
		}
		nextIdx := min(max(0, int(math.Round(sliderSig.Peek()))), maxIdx)
		commitIdx(nextIdx)
	})
	slider.OnScroll(func(ev ui.ScrollEvent) bool {
		if ev.Momentum {
			return true
		}
		delta := ev.DY
		if math.Abs(float64(ev.DX)) > math.Abs(float64(ev.DY)) {
			delta = -ev.DX
		}
		if delta == 0 {
			return false
		}
		step := 0
		if ev.Precise {
			wheelAccum += delta
			const threshold float32 = 18
			if wheelAccum >= threshold {
				step = 1
				wheelAccum = 0
			} else if wheelAccum <= -threshold {
				step = -1
				wheelAccum = 0
			}
		} else {
			if delta > 0 {
				step = 1
			} else {
				step = -1
			}
		}
		if step != 0 {
			nextIdx := min(max(0, curIdxMemo.Peek()+step), maxIdx)
			syncSliderSignal(nextIdx)
			commitIdx(nextIdx)
		}
		return true
	})

	ui.Watch(curIdxMemo.Get, func(idx, _ int) {
		syncSliderSignal(idx)
	})

	// 滑块始终直接朝离散目标档位平滑滑入，避免点击瞬间先跳原始指针坐标再回落。
	animRatio := theme.AnimateToOrJump(func() float32 {
		if maxIdx <= 0 {
			return 0
		}
		return float32(curIdxMemo.Get()) / float32(maxIdx)
	}, ui.Animation{Duration: effortAnimDuration, Ease: theme.EasePlumeOut}, readRed)
	atMaxMemo := ui.NewMemo(func() bool { return len(stops) > 1 && curIdxMemo.Get() == maxIdx })

	ui.Watch(animRatio.Get, func(_, _ float32) { slider.Repaint() })
	ui.Watch(atMaxMemo.Get, func(_, _ bool) { slider.Repaint() })
	ui.Watch(curIdxMemo.Get, func(_, _ int) { slider.Repaint() })
	theme.RepaintOn(slider, pal)

	slider.Draw(func(painter *ui.Painter, r ui.Rect) {
		cur := pal.Peek()
		idx := curIdxMemo.Peek()
		ratio := animRatio.Peek()
		atMax := atMaxMemo.Peek()
		isOff := stops[idx].IsOff

		painter.Fill(r, cur.Ink.Alpha(0.045), r.H/2)

		const (
			dotSize float32 = 3
			rowGap  float32 = 2.5
		)
		innerW := max(float32(1), r.W-effortSliderInsetX*2)
		gridH := float32(effortSliderRows)*dotSize + float32(effortSliderRows-1)*rowGap
		topY := r.Y + (r.H-gridH)/2

		litEndCol := int(math.Round(float64(ratio) * float64(effortSliderCols-1)))
		if isOff {
			litEndCol = -1
		}
		litColor := cur.Accent
		if atMax {
			litColor = cur.Violet
		}
		dimColor := cur.InkFaint.Alpha(0.24)
		stopColor := cur.Ink.Alpha(0.46)
		stopOuterColor := cur.Ink.Alpha(0.32)

		animateThrust := atMax && !isOff && !ui.Untrack(readRed)
		var nowMs float64
		if animateThrust {
			painter.AnimationFrameRate(effortDecorativeFPS)
			nowMs = float64(painter.Now().UnixMilli())
		}

		for col := range effortSliderCols {
			cx := r.X + effortSliderInsetX + (float32(col)/float32(effortSliderCols-1))*innerW
			lit := col <= litEndCol
			isStop := stopCols[col]
			intensity := float32(0.34) + (float32(col)/float32(effortSliderCols-1))*0.66
			for row := range effortSliderRows {
				cy := topY + float32(row)*(dotSize+rowGap) + dotSize/2
				sz, colPaint := dotSize, dimColor
				switch {
				case lit:
					alpha := intensity
					if animateThrust {
						var scale float32
						alpha, scale = effortThrustPulse(nowMs, col, row, intensity)
						sz = dotSize * scale
					} else if isStop {
						alpha = min(float32(1), alpha+0.18)
					}
					colPaint = litColor.Alpha(alpha)
				case isStop:
					if row == 1 {
						colPaint = stopColor
					} else {
						colPaint = stopOuterColor
					}
				}
				painter.Fill(ui.Rect{X: cx - sz/2, Y: cy - sz/2, W: sz, H: sz}, colPaint, 0)
			}
			if isStop {
				tickCol := stopColor.Alpha(0.40)
				if lit {
					tickCol = litColor.Alpha(0.55)
				}
				painter.Fill(ui.Rect{X: cx - 0.75, Y: r.Y + r.H - 2.5, W: 1.5, H: 2.5}, tickCol, 0)
			}
		}

		knobCX, knobCY := r.X+effortSliderInsetX+ratio*innerW, r.Y+r.H/2
		drawEffortWhiteKnob(painter, ui.Rect{X: knobCX - 7, Y: knobCY - 7, W: 14, H: 14}, 7, cur.DarkMix)
	})
}

func buildEffortStopLabels(
	keyPrefix string,
	stops []EffortStop,
	curIdxMemo *ui.Memo[int],
	hoverIdxSig *ui.Signal[int],
	pal ui.Reader[theme.Palette],
	onPick func(int),
) {
	c := ui.Current()
	maxIdx := len(stops) - 1
	labelFns := make([]func() string, len(stops))
	for i, opt := range stops {
		if opt.Label != nil {
			labelFns[i] = opt.Label
		} else {
			idText := opt.ID
			labelFns[i] = func() string { return idText }
		}
	}

	labelsBox := ui.Box().Key(keyPrefix+"-stop-labels").Style(s.Width(s.Fill), s.Height(18), s.Overflow(s.Clip))
	labelsSz := labelsBox.Size()
	// 统一按激活态 WeightMedium 测宽，避免切档加粗时额外多出 1–2px 触发邻档挤撞或抖动。
	measureStyle := s.Of(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium))
	layoutMemo := ui.NewMemoFunc(func() effortLabelLayout {
		w := labelsSz.Get().Width
		if w <= effortSliderInsetX*2 {
			w = 180
		}
		focusIdx := hoverIdxSig.Get()
		if focusIdx < 0 {
			focusIdx = curIdxMemo.Get()
		}
		widths := make([]float32, len(labelFns))
		for i, fn := range labelFns {
			widths[i] = c.ShapeText(fn(), measureStyle, 0).Width
		}
		return computeEffortStopLabelLayout(widths, w, focusIdx)
	}, sameEffortLabelLayout)

	labelsBox.Children(func() {
		for idx, entry := range stops {
			optIdx, opt := idx, entry
			labelFn := labelFns[optIdx]
			isActive := func() bool { return curIdxMemo.Get() == optIdx }
			isMax := optIdx == maxIdx
			isOff := opt.IsOff

			slotMemo := ui.NewMemo(func() effortLabelSlot {
				slots := layoutMemo.Get().slots
				if optIdx >= len(slots) {
					return effortLabelSlot{}
				}
				return slots[optIdx]
			})
			visibleMemo := ui.NewMemo(func() bool { return slotMemo.Get().visible })

			ui.Show(visibleMemo.Get, func() {
				extra := []s.Attr{
					s.Position(s.Absolute),
					s.Top(0),
					s.Overflow(s.Clip),
					s.Left(func() s.Length { return s.Px(slotMemo.Get().left) }),
					s.Width(func() s.Length { return s.Px(slotMemo.Get().width) }),
					s.Dynamic(func() s.Attr { return s.Justify(slotMemo.Get().justify) }),
				}
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:     keyPrefix + "-stop-label-" + opt.ID,
					Label:   labelFn,
					Tone:    primitive.ToneBare,
					Radius:  primitive.RadiusXS,
					Height:  18,
					Padding: s.Padding(0, 2),
					Tooltip: func() string {
						if slotMemo.Get().truncated {
							return labelFn()
						}
						return ""
					},
					ExtraStyle: extra,
					OnHover: func(in bool) {
						if in {
							if hoverIdxSig.Peek() != optIdx {
								hoverIdxSig.Set(optIdx)
							}
						} else if hoverIdxSig.Peek() == optIdx {
							hoverIdxSig.Set(-1)
						}
					},
					OnClick: func() { onPick(optIdx) },
					Children: func(st primitive.InteractiveState) {
						ui.Text(labelFn).Style(
							s.FontSize(theme.FontLabel),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.Shrink(1),
							s.MinWidth(0),
							s.FontWeight(func() s.Weight {
								if isActive() {
									return theme.WeightMedium
								}
								return theme.WeightRegular
							}),
							s.TextColor(func() s.Color {
								cur := pal.Get()
								if isActive() {
									if isMax {
										return cur.Violet
									}
									if isOff {
										return cur.Ink
									}
									return cur.Accent
								}
								if st.Hovered() || hoverIdxSig.Get() == optIdx {
									return cur.Ink
								}
								return cur.InkFaint
							}),
						)
					},
				}).KeepFocus()
			})
		}
	})
}
