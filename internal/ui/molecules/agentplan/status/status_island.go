// status_island.go 实现纯正 L2 StatusIsland 文档流原地单一容器弹簧舒展组件（对齐 Arc UI agent-status 范式）：
// 彻底抛弃 ui.Overlay 弹出层，单一物理容器从收起态克制圆角胶囊原地宽高同步临界阻尼弹簧舒展至 p.RCard 展开卡片；
// 收起态与展开态完全共用同一精确净高 34px Header 行（0.0px 位移、零边框溢出下沉、全元素光学垂直居中、箭头对称旋转），
// 全程无坐标瞬移、无惨白空壳、支持随时点击折返、点击外部空白与 Esc 收拢、ReduceMotion 单帧瞬切。
package status

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

const (
	islandMorphDur        = 260 * time.Millisecond
	islandWidthSpringDur  = 260 * time.Millisecond
	islandEdgeMargin      = float32(12)
	islandMinPillWidth    = float32(148)
	islandMaxPillWidth    = float32(520)
	islandBorderWidth     = float32(1)
	islandHeaderHeight    = PillHeight - islandBorderWidth*2 // 外框 36px 扣除上下 1px 边框后的精确 34px 内容净高
	islandElapsedOpticalY = float32(-0.5)                    // 等宽计时数字光学垂直微调（2x Retina 实测校准，偏差 ≤ 0.5px）
)

// StatusIsland 渲染文档流原地单容器 Agent status 胶囊与共享头弹簧展开卡片（常驻零重建、零 ui.Overlay）。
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
	slot := ui.Box().Key(key+"-slot").Style(s.Width(s.Fill), s.Align(s.Start), s.NoShrink(true))
	slotSize := slot.Size()

	// 实时可用列宽：优先取 Snapshot.MaxWidth，其次取父槽实测宽与窗口安全宽。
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

	// 收起态胶囊理想宽（沿 260ms 临界阻尼弹簧平滑变化，超宽不换行，右缘走纯 GPU 渐隐）。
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
		w += phraseW + 8
		if sn.Elapsed != "" && !(narrow && sn.QuickAction != nil) {
			w += measureSingleLineWidth(c, sn.Elapsed, theme.FontLabel, theme.WeightRegular) + 10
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

	// 展开态目标宽：默认 ≥ max(384px, pillW)，上限 DefaultExpandedMaxWidth 且严格夹紧在可用列宽内。
	targetCardWMemo := ui.NewMemo(func() float32 {
		avail := availWMemo.Get()
		pillW := targetPillWMemo.Get()
		want := max(DefaultExpandedMinWidth, pillW)
		if avail >= DefaultExpandedMinWidth {
			return min(max(DefaultExpandedMaxWidth, pillW), min(avail, max(DefaultExpandedMaxWidth, want)))
		}
		return avail
	})

	morphAnim := theme.AnimateToOrJump(func() float32 {
		if openSig.Get() {
			return 1
		}
		return 0
	}, ui.Animation{
		Spring:    ui.SpringOptions{Duration: islandMorphDur, Bounce: 0},
		NonMotion: true,
	}, readReduced)

	bodyMounted := ui.NewMemo(func() bool {
		return openSig.Get() || morphAnim.Get() > 0.004
	})
	measuredBodyH := ui.NewSignal(float32(0))
	ui.Watch(bodyMounted.Get, func(mounted, _ bool) {
		if !mounted && measuredBodyH.Peek() != 0 {
			measuredBodyH.Set(0)
		}
	})

	targetBodyHMemo := ui.NewMemo(func() float32 {
		if m := measuredBodyH.Get(); m > 1 {
			return m
		}
		return estimateBodyHeight(snapMemo.Get())
	})

	curvesMemo := ui.NewMemo(func() morphCurves {
		return computeMorphCurves(morphAnim.Get(), openSig.Get())
	})
	progAlpha := ui.NewMemo(func() float32 { return curvesMemo.Get().progAlpha })
	bodyAlpha := ui.NewMemo(func() float32 { return curvesMemo.Get().bodyAlpha })
	bodyShiftY := ui.NewMemo(func() float32 { return curvesMemo.Get().bodyShiftY })

	type boxGeom struct {
		width, height, radius float32
	}
	geomMemo := ui.NewMemo(func() boxGeom {
		m := clamp01(morphAnim.Get())
		pillW := max(float32(100), pillWidthAnim.Get())
		cardW := max(pillW, targetCardWMemo.Get())
		curW := theme.Lerp(pillW, cardW, m)
		curH := PillHeight
		if bodyMounted.Get() {
			curH = PillHeight + theme.Lerp(0, targetBodyHMemo.Get(), m)
		}
		pillR, expandedR := islandRadii(pal.Get())
		curR := theme.Lerp(pillR, expandedR, m)
		return boxGeom{width: curW, height: curH, radius: curR}
	})

	headerHover := ui.NewSignal(false)

	// 文档流原地单一容器：始终占据同一左上角坐标，向下向右弹簧舒展，100% 消灭 (24,26) 坐标瞬移与双树硬切。
	slot.Children(func() {
		card := labels.setLabel(ui.Column().Key(key+"-card").Role(ui.RoleRegion), func(l Labels) string { return l.HeaderTitle }).Style(
			s.Width(func() s.Length { return s.Px(geomMemo.Get().width) }),
			s.Height(func() s.Length { return s.Px(geomMemo.Get().height) }),
			s.Radius(func() float32 { return geomMemo.Get().radius }),
			s.BorderWidth(islandBorderWidth),
			s.BorderColor(func() s.Color {
				return islandBorderColor(snapMemo.Get().State, openSig.Get() || headerHover.Get(), pal.Get())
			}),
			s.Background(func() s.Color {
				cur := pal.Get()
				if !openSig.Get() && headerHover.Get() {
					return cur.Float.MixOklab(cur.CardHover, 0.55)
				}
				return cur.Float
			}),
			s.Overflow(s.Clip), s.NoShrink(true),
			theme.HoverOf(pal),
		)
		card.OnPressOutside(closeOnce)

		card.Children(func() {
			// 仅在展开态挂载 Esc 快捷键钩子：收起时完全卸载零干扰，有更高层 Modal/Tooltip 时自动礼让。
			ui.Show(openSig.Get, func() {
				ui.Box().Key(key+"-esc").Style(s.Width(0), s.Height(0)).IgnoreInput(true).OverlayShortcut(0, ui.KeyEscape, closeOnce)
			})

			// 共享固定 36px Header 行：收起态与展开态 100% 共用同一 DOM 实例，物理坐标 0.0px 位移、零文案硬切。
			buildSharedIslandHeader(
				key, pal, snapMemo, openSig, narrowMemo, headerHover,
				readReduced, opts.Paused, labels, opts.Callbacks,
				func() { setOpen(!openSig.Peek()) },
			)

			// 展开态内容区：按目标展开宽度布局避免弹簧变形期间文本折行抖动，实测高度通过 Watch 零跳变回流。
			ui.Show(bodyMounted, func() {
				bodyInner := ui.Column().Key(key+"-body-inner").Style(
					s.Width(func() s.Length { return s.Px(max(float32(160), targetCardWMemo.Get()-2)) }),
					s.NoShrink(true),
				)
				innerSz := bodyInner.Size()
				ui.Watch(innerSz.Get, func(sz, _ ui.Size) {
					if sz.Height > 0 && sz.Height != measuredBodyH.Peek() {
						measuredBodyH.Set(sz.Height)
					}
				})
				bodyInner.Children(func() {
					renderBody := func() {
						buildExpandedCardBody(
							key+"-body", pal, snapMemo, scrollSt, progAlpha, bodyAlpha, bodyShiftY,
							readReduced, opts.Paused, labels, opts.Callbacks,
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
		s.Background(func() s.Color {
			if openSig.Get() && headerHover.Get() {
				return pal.Get().CardHover.Alpha(0.55)
			}
			return s.Transparent
		}),
		theme.HoverOf(pal),
	)
	headerRow.OnHover(headerHover.Set)
	headerRow.Children(func() {
		trigger := ui.ButtonBase().Key(key+"-trigger").Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
			s.Padding(0, 10, 0, 10), s.Align(s.Center), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Pressed(s.Background(cur.Elevated.Alpha(0.45)))
			}),
			theme.HoverOf(pal),
		).Label(func() string {
			sn := snapMemo.Get()
			if ph := composePillPhrase(sn.Headline, sn.Activity); ph != "" {
				return ph
			}
			l := labels.read()
			if openSig.Get() {
				return l.CollapseTip
			}
			return l.ExpandTip
		}).Tooltip(func() string {
			l := labels.read()
			if openSig.Get() {
				return l.CollapseTip
			}
			return l.ExpandTip
		}).Expanded(openSig)
		trigger.OnClick(onToggle)

		trigger.Children(func() {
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
						if headerHover.Get() {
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
						s.Y(islandElapsedOpticalY),
					)
				})

				action.DropdownChevron(key+"-chev", openSig, 13, theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.IconMuted }))
			})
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
