// status_island.go 实现纯正 L2 StatusIsland 恒高胶囊 + 正上方锚定极简浮层（对齐终稿需求 #008）：
// 1. 文档流中的胶囊高度恒定为 PillHeight(36px)，点击展开/收起文档流高度变化严格 0.0px，绝不顶飞对话上下文；
// 2. 点击胶囊在正上方以 ui.AttachTo 常驻稳定锚定极简轻浮层（纯 GPU 轻浮出入场、数据高频刷新零重建零 (24,26) 瞬移）；
// 3. 支持点击外部空白、再次点击胶囊（防反弹）与 Esc 优雅收起，ReduceMotion 单帧瞬切。
package status

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	islandWidthSpringDur  = 260 * time.Millisecond
	islandEdgeMargin      = float32(12)
	islandMinPillWidth    = float32(148)
	islandMaxPillWidth    = float32(520)
	islandPopoverMinWidth = float32(232)
	islandPopoverMaxWidth = float32(316)
	islandBorderWidth     = float32(1)
	islandHeaderHeight    = PillHeight - islandBorderWidth*2 // 外框 36px 扣除上下 1px 边框后的精确 34px 内容净高
	islandElapsedOpticalY = float32(-0.5)                    // 等宽计时数字光学垂直微调（2x Retina 实测校准，偏差 ≤ 0.5px）
	islandElapsedGapExtra = float32(3)                       // 活动短语右缘与计时文本之间的额外硬留白（总间距 10px）
)

// StatusIsland 渲染文档流恒高胶囊与正上方锚定极简子智能体列表浮层（0.0px 文档流高度变化）。
func StatusIsland(opts Options) ui.Element {
	c := ui.Current()
	pal := theme.Reader()
	readReduced := theme.ReducedOf(pal)
	scopedPal, hasScoped := theme.Scoped()
	key := opts.Key
	if key == "" {
		key = "agent-status-island"
	}
	labels := newLabelSource(opts)
	openSig := opts.Open
	if openSig == nil {
		openSig = ui.NewSignal(false)
	}
	scrollSt := opts.ScrollState
	if scrollSt == nil {
		scrollSt = ui.NewScrollState()
	}
	narrowBreak := opts.NarrowWidth
	if narrowBreak <= 0 {
		narrowBreak = DefaultNarrowWidth
	}
	snapFn := opts.Snapshot
	if snapFn == nil {
		snapFn = func() Snapshot { return Snapshot{} }
	}
	snapMemo := ui.NewMemoFunc(snapFn, snapshotEqual)

	setOpen := func(next bool) {
		if openSig.Peek() == next {
			return
		}
		openSig.Set(next)
		if opts.Callbacks.OnToggleOpen != nil {
			opts.Callbacks.OnToggleOpen(next)
		}
	}
	closeOnce := func() {
		if openSig.Peek() {
			setOpen(false)
		}
	}

	winSize := c.Size()
	slot := ui.Box().Key(key+"-slot").Style(s.Width(s.Fill), s.Height(PillHeight), s.Align(s.Start), s.NoShrink(true))
	slotSize := slot.Size()

	availWMemo := ui.NewMemo(func() float32 {
		snMax := snapMemo.Get().MaxWidth
		sw := slotSize.Get().Width
		ww := max(float32(200), winSize.Get().Width-islandEdgeMargin*2)
		avail := ww
		if sw > 0 && sw < avail {
			avail = sw
		}
		if snMax > 0 && snMax < avail {
			avail = snMax
		}
		return avail
	})
	narrowMemo := ui.NewMemo(func() bool {
		w := availWMemo.Get()
		return w > 0 && w < narrowBreak
	})

	// 收起态胶囊理想宽（沿 260ms 临界阻尼弹簧平滑变化，超宽不换行，右缘走精确裁剪 + 纯 GPU 渐隐）。
	targetPillWMemo := ui.NewMemo(func() float32 {
		sn := snapMemo.Get()
		avail := availWMemo.Get()
		narrow := narrowMemo.Get()
		phrase := composePillPhrase(sn.Headline, sn.Activity)
		phraseW := measureSingleLineWidth(c, phrase, theme.FontCaption, theme.WeightMedium)

		w := float32(34) + liveRingSize + 7 + 13 + 7
		if mw := pillMascotClusterWidth(sn.Items); mw > 0 {
			w += mw + 7
		}
		w += phraseW + 10
		if sn.Elapsed != "" && !(narrow && sn.QuickAction != nil) {
			w += measureSingleLineWidth(c, sn.Elapsed, theme.FontLabel, theme.WeightRegular) + 10 + islandElapsedGapExtra
		}
		if sn.QuickAction != nil {
			if narrow {
				w += 24 + 6
			} else {
				w += measureSingleLineWidth(c, sn.QuickAction.Label, theme.FontLabel, theme.WeightMedium) + 30 + 8
			}
		}
		maxW := min(islandMaxPillWidth, avail)
		minW := min(islandMinPillWidth, maxW)
		return max(minW, min(maxW, w))
	})

	pillWidthAnim := theme.AnimateToOrJump(targetPillWMemo.Get, ui.Animation{
		Spring:    ui.SpringOptions{Duration: islandWidthSpringDur, Bounce: 0},
		NonMotion: true,
	}, readReduced)

	// 统一消费 tokens/motion/overlay_motion.go：入场 150ms SatinOpen (0.97→1.0)，退场 110ms EaseIn (1.0→0.985)。
	initOpen := openSig.Peek()
	initPop := float32(0)
	if initOpen {
		initPop = 1
	}
	popAnim := ui.NewAnimated(initPop, motion.OverlayAnim(true, false))
	popEntering := ui.NewSignal(initOpen)
	firstPopWatch := true
	ui.Watch(func() struct{ open, reduced bool } {
		return struct{ open, reduced bool }{open: openSig.Get(), reduced: readReduced()}
	}, func(cur, prev struct{ open, reduced bool }) {
		if firstPopWatch {
			firstPopWatch = false
			return
		}
		if cur.open == prev.open && !cur.reduced {
			return
		}
		target := float32(0)
		if cur.open {
			target = 1
		}
		if cur.open != prev.open {
			popEntering.Set(cur.open)
		}
		if cur.reduced {
			popAnim.Jump(target)
			return
		}
		popAnim.Animate(target, motion.OverlayAnim(cur.open, false))
	})
	popMounted := ui.NewMemo(func() bool { return openSig.Get() || popAnim.Get() > 0.01 })

	headerHover := ui.NewSignal(false)
	pressedWhileOpen := false
	var pillEl ui.Element

	slot.Children(func() {
		pill := labels.setLabel(
			ui.Row().Key(key+"-card").Ref(&pillEl).Role(ui.RoleRegion),
			func(l Labels) string { return l.HeaderTitle },
		).Style(
			s.Width(func() s.Length { return s.Px(max(float32(100), pillWidthAnim.Get())) }),
			s.Height(PillHeight),
			s.Radius(func() float32 {
				pillR, _ := islandRadii(pal.Get())
				return pillR
			}),
			s.BorderWidth(islandBorderWidth),
			s.BorderColor(func() s.Color {
				return islandBorderColor(snapMemo.Get().State, openSig.Get() || headerHover.Get(), pal.Get())
			}),
			s.Background(func() s.Color {
				cur := pal.Get()
				if headerHover.Get() || openSig.Get() {
					return cur.Float.MixOklab(cur.CardHover, 0.55)
				}
				return cur.Float
			}),
			s.Align(s.Center), s.Overflow(s.Clip), s.NoShrink(true),
			theme.HoverOf(pal),
		)
		pill.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress {
				pressedWhileOpen = openSig.Peek()
			}
		})
		pill.Children(func() {
			buildSharedIslandHeader(
				key, pal, snapMemo, openSig, narrowMemo, headerHover,
				readReduced, opts.Paused, labels, opts.Callbacks,
				func() {
					if pressedWhileOpen {
						pressedWhileOpen = false
						setOpen(false)
						return
					}
					setOpen(!openSig.Peek())
				},
			)
		})

		// 正上方锚定极简浮层：仅由 popMounted 控制，数据高频刷新绝不重建或漂移，文档流高度变化严格 0.0px。
		ui.Show(popMounted, func() {
			if !pillEl.Valid() {
				return
			}
			ui.AttachTo(pillEl, ui.Placement{
				Side:       ui.SideTop,
				Align:      s.Start,
				Offset:     6,
				EdgeMargin: islandEdgeMargin,
			}, func(panel ui.Element) {
				panel.Key(key+"-pop-layer").Style(
					s.Direction(s.Vertical), s.Align(s.Stretch), s.Overflow(s.Visible),
				)
				// 外层非裁切变换框承载零位移透明度与锚定底边极微缩放，内层 popCard 独立圆角裁切（零 CPU ClipMask）。
				ox, oy := motion.AnchorOrigin(motion.AnchorTop)
				motionWrap := ui.Column().Key(key+"-pop-motion").Style(
					s.MinWidth(func() s.Length {
						return s.Px(min(islandPopoverMinWidth, max(float32(160), winSize.Get().Width-islandEdgeMargin*2)))
					}),
					s.MaxWidth(func() s.Length {
						return s.Px(min(islandPopoverMaxWidth, max(float32(160), winSize.Get().Width-islandEdgeMargin*2)))
					}),
					s.Overflow(s.Visible), s.Shrink(1), s.MinHeight(0),
					ui.LiveOpacity(popAnim),
					ui.LivePose(func() s.Transform {
						k := popAnim.Get()
						if k >= 0.999 {
							return s.Transform{}
						}
						minScale := motion.OverlayMenuScaleIn
						if !popEntering.Get() {
							minScale = motion.OverlayMenuScaleOut
						}
						sc := minScale + (1-minScale)*k
						return s.Transform{ScaleX: sc, ScaleY: sc, OriginX: s.Frac(ox), OriginY: s.Frac(oy)}
					}),
				).IgnoreInput(func() bool { return !openSig.Get() })

				motionWrap.Children(func() {
					popCard := labels.setLabel(
						ui.Column().Key(key+"-popover").Role(ui.RoleMenu),
						func(l Labels) string { return l.HeaderTitle },
					).Style(
						s.Width(s.Fill),
						s.Radius(func() float32 { return pal.Get().RCard }),
						s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Float })),
						s.BorderWidth(1),
						s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineFloat })),
						s.Overflow(s.Clip), s.Shrink(1), s.MinHeight(0),
						s.Dynamic(func() s.Attr { return theme.PopoverShadowAttr(pal.Get().DarkMix) }),
					)

					popCard.OnPressOutside(closeOnce)
					popCard.OverlayShortcut(0, ui.KeyEscape, closeOnce)

					popCard.Children(func() {
						renderBody := func() {
							buildMinimalPopoverBody(
								key+"-body", pal, snapMemo, scrollSt, readReduced, opts.Paused, labels,
								func(id string) {
									if opts.Callbacks.OnSelectAgent != nil {
										opts.Callbacks.OnSelectAgent(id)
									}
									setOpen(false)
								},
							)
						}
						if hasScoped {
							theme.With(scopedPal, renderBody)
							return
						}
						renderBody()
					})
				})
			})
		})
	})

	return slot
}

func buildSharedIslandHeader(
	key string,
	pal ui.Reader[theme.Palette],
	snapMemo *ui.Memo[Snapshot],
	openSig *ui.Signal[bool],
	narrowMemo *ui.Memo[bool],
	headerHover *ui.Signal[bool],
	readReduced func() bool,
	paused bool,
	labels labelSource,
	cb Callbacks,
	onToggle func(),
) {
	headerRow := ui.Row().Key(key+"-header").Style(
		s.Width(s.Fill), s.Height(islandHeaderHeight), s.Align(s.Center), s.NoShrink(true),
		s.Background(s.Transparent),
	)
	headerRow.OnHover(headerHover.Set)
	headerRow.Children(func() {
		// 灵动岛主锚点使用 ToneBare 且禁止按压缩放（PressScale=0），防止正上方锚定浮层弹出抖动。
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:     key + "-trigger",
			Tone:    primitive.ToneBare,
			Padding: s.Padding(0, 10, 0, 10),
			Label: func() string {
				sn := snapMemo.Get()
				if ph := composePillPhrase(sn.Headline, sn.Activity); ph != "" {
					return ph
				}
				l := labels.read()
				if openSig.Get() {
					return l.CollapseTip
				}
				return l.ExpandTip
			},
			Tooltip: func() string {
				l := labels.read()
				if openSig.Get() {
					return l.CollapseTip
				}
				return l.ExpandTip
			},
			Expanded: openSig.Get,
			ExtraStyle: []s.Attr{
				s.Grow(1),
				s.MinWidth(0),
				s.Height(s.Fill),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Pressed(s.Background(cur.Elevated.Alpha(0.45)))
				}),
				theme.HoverOf(pal),
			},
			OnClick: onToggle,
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Gap(7)).Children(func() {
					buildLiveRing(key+"-ring", pal, func() State { return snapMemo.Get().State }, readReduced, paused)
					buildPillMascotCluster(key+"-mascots", pal, snapMemo, headerHover, paused)

					buildRollingPhrase(rollingPhraseOpts{
						key: key + "-phrase",
						pal: pal,
						textFn: func() string {
							sn := snapMemo.Get()
							return composePillPhrase(sn.Headline, sn.Activity)
						},
						shimmerFn: func() bool { return snapMemo.Get().State == StateWorking },
						reducedFn: readReduced,
						paused:    paused,
						fontSize:  theme.FontCaption,
						weight:    theme.WeightMedium,
						baseColFn: theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink }),
						litColFn: theme.ColorOf(pal, func(cur theme.Palette) s.Color {
							return cur.Ink.MixOklab(cur.Float, theme.Lerp(0.56, 0.45, cur.DarkMix))
						}),
						fadeBgFn: func() s.Color {
							cur := pal.Get()
							if headerHover.Get() || openSig.Get() {
								return cur.Float.MixOklab(cur.CardHover, 0.55)
							}
							return cur.Float
						},
					})

					showElapsed := ui.NewMemo(func() bool {
						sn := snapMemo.Get()
						if sn.Elapsed == "" {
							return false
						}
						return !(narrowMemo.Get() && sn.QuickAction != nil)
					})
					ui.Show(showElapsed, func() {
						ui.Text(func() string { return snapMemo.Get().Elapsed }).Key(key+"-elapsed").Style(
							s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
							s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
							s.SingleLine(true), s.NoShrink(true),
							s.Margin(0, 0, 0, islandElapsedGapExtra),
							s.Y(islandElapsedOpticalY),
						)
					})

					action.DropdownChevron(key+"-chev", openSig, 13, theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.IconMuted }))
				})
			},
		})

		// 右侧可选内联快捷钮（与主触发器同级兄弟，不嵌套；<400px 自动缩纯图标钮）。
		ui.Show(func() bool { return snapMemo.Get().QuickAction != nil }, func() {
			ui.Box().Style(s.Padding(0, 6, 0, 0), s.NoShrink(true)).Children(func() {
				buildQuickActionChip(
					key+"-qa",
					pal,
					func() *QuickAction { return snapMemo.Get().QuickAction },
					narrowMemo.Get,
					cb.OnQuickAction,
				)
			})
		})
	})
}

func islandBorderColor(st State, emphasized bool, p theme.Palette) s.Color {
	switch st {
	case StateNeedsInput:
		return p.Accent.Alpha(0.55)
	case StateFailed:
		return p.Danger.Alpha(0.50)
	default:
		if emphasized {
			return p.LineFloat
		}
		return p.Line
	}
}
