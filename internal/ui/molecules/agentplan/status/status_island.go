// status_island.go 实现纯正 L2 StatusIsland 灵动岛入口与收起态紧凑胶囊：
// 自适应 260ms 临界阻尼弹簧宽、5 态活体环 + AI Mascot + 180ms 垂直错峰滚词 + tnum 计时 + <400px 窄宽自适应，
// 展开期间隐身保留精确 footprint，交由 status_morph.go 在顶层原地弹簧舒展，零顶开抖动输入框与消息流。
package status

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	islandMorphDur       = 260 * time.Millisecond
	islandWidthSpringDur = 260 * time.Millisecond
	islandEdgeMargin     = float32(12)
	islandMinPillWidth   = float32(148)
	islandMaxPillWidth   = float32(520)
)

// StatusIsland 渲染纯正 Agent status 灵动岛胶囊与原地弹簧变形展开卡片（常驻零重建）。
func StatusIsland(opts Options) ui.Element {
	c := ui.Current()
	pal := theme.Reader()
	readReduced := theme.ReducedOf(pal)
	scopedPal, hasScoped := theme.Scoped()
	key := opts.Key
	if key == "" {
		key = "agent-status-island"
	}
	labels := opts.Labels.withDefaults()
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

	winSize := c.Size()
	slot := ui.Box().Key(key+"-slot").Style(s.Width(s.Fill), s.Align(s.Start), s.NoShrink(true))
	slotSize := slot.Size()

	// 实时可用列宽：优先取 Snapshot.MaxWidth，其次取容器实测宽与窗口安全宽。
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

	// 计算收起态胶囊的理想内容宽度，沿 260ms 临界阻尼弹簧平滑变化，绝不换行撑坏胶囊。
	targetPillWMemo := ui.NewMemo(func() float32 {
		sn := snapMemo.Get()
		avail := availWMemo.Get()
		narrow := narrowMemo.Get()
		phrase := composePillPhrase(sn.Headline, sn.Activity)
		phraseW := measureSingleLineWidth(c, phrase, theme.FontCaption, theme.WeightMedium)

		w := float32(22) + liveRingSize + 7 + 12 + 6
		if mw := pillMascotClusterWidth(sn.Items); mw > 0 {
			w += mw + 8
		}
		w += phraseW + 4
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

	morphAnim := theme.AnimateToOrJump(func() float32 {
		if openSig.Get() {
			return 1
		}
		return 0
	}, ui.Animation{
		Spring:    ui.SpringOptions{Duration: islandMorphDur, Bounce: 0},
		NonMotion: true,
	}, readReduced)

	overlayMounted := ui.NewMemo(func() bool {
		return openSig.Get() || morphAnim.Get() > 0.004
	})

	var anchorEl ui.Element
	pillHover := ui.NewSignal(false)

	// 文档流收起态胶囊锚点（高度恒定为 PillHeight，展开期间隐身保留精确 footprint，零抖动下方输入框与消息流）。
	slot.Children(func() {
		pill := ui.Row().Key(key+"-pill").Ref(&anchorEl).Style(
			s.Height(PillHeight),
			s.Width(func() s.Length { return s.Px(pillWidthAnim.Get()) }),
			s.Radius(PillHeight*0.5),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color { return islandBorderColor(snapMemo.Get().State, pillHover.Get(), pal.Get()) }),
			s.Background(func() s.Color {
				cur := pal.Get()
				if pillHover.Get() {
					return cur.Float.MixOklab(cur.CardHover, 0.55)
				}
				return cur.Float
			}),
			s.Align(s.Center), s.Overflow(s.Clip), s.NoShrink(true),
			s.Opacity(func() float32 {
				if overlayMounted.Get() {
					return 0
				}
				return 1
			}),
			theme.HoverOf(pal),
		).IgnoreInput(overlayMounted.Get)
		pill.OnHover(pillHover.Set)

		pill.Children(func() {
			trigger := ui.ButtonBase().Key(key+"-trigger").Style(
				s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
				s.Padding(0, 10, 0, 10), s.Align(s.Center), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent),
			).Label(func() string {
				sn := snapMemo.Get()
				if ph := composePillPhrase(sn.Headline, sn.Activity); ph != "" {
					return ph
				}
				return labels.ExpandTip
			}).Tooltip(labels.ExpandTip).Expanded(openSig)
			trigger.OnClick(func() { setOpen(!openSig.Peek()) })

			trigger.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(7)).Children(func() {
					buildLiveRing(key+"-pill-ring", pal, func() State { return snapMemo.Get().State }, readReduced, opts.Paused)
					buildPillMascotCluster(key+"-pill-mascots", pal, snapMemo, pillHover, opts.Paused)

					buildRollingPhrase(rollingPhraseOpts{
						key: key + "-pill-phrase",
						pal: pal,
						textFn: func() string {
							sn := snapMemo.Get()
							return composePillPhrase(sn.Headline, sn.Activity)
						},
						shimmerFn: func() bool { return snapMemo.Get().State == StateWorking },
						reducedFn: readReduced,
						paused:    opts.Paused,
						fontSize:  theme.FontCaption,
						weight:    theme.WeightMedium,
						baseColFn: theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink }),
						litColFn: theme.ColorOf(pal, func(cur theme.Palette) s.Color {
							return cur.Ink.MixOklab(cur.Float, theme.Lerp(0.56, 0.45, cur.DarkMix))
						}),
						fadeBgFn: func() s.Color {
							cur := pal.Get()
							if pillHover.Get() {
								return cur.Float.MixOklab(cur.CardHover, 0.55)
							}
							return cur.Float
						},
					})

					// 右侧 tnum 计时（窄宽 <400px 且存在内联快捷钮时自动礼让隐藏）。
					showElapsed := ui.NewMemo(func() bool {
						sn := snapMemo.Get()
						if sn.Elapsed == "" {
							return false
						}
						return !(narrowMemo.Get() && sn.QuickAction != nil)
					})
					ui.Show(showElapsed, func() {
						ui.Text(func() string { return snapMemo.Get().Elapsed }).Key(key+"-pill-elapsed").Style(
							s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
							s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
							s.SingleLine(true), s.NoShrink(true),
						)
					})

					ui.Icon(icons.ChevronsUpDown).Key(key+"-pill-chev").Style(
						s.Width(11), s.Height(11),
						s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
						s.NoShrink(true),
					)
				})
			})

			// 胶囊右侧可选内联快捷钮（与主触发器同级，不嵌套；<400px 自动缩纯图标钮）。
			ui.Show(func() bool { return snapMemo.Get().QuickAction != nil }, func() {
				ui.Box().Style(s.Padding(0, 6, 0, 0), s.NoShrink(true)).Children(func() {
					buildQuickActionChip(
						key+"-pill-qa",
						pal,
						func() *QuickAction { return snapMemo.Get().QuickAction },
						narrowMemo.Get,
						opts.Callbacks.OnQuickAction,
					)
				})
			})
		})
	})

	// 原地弹簧变形展开浮层：从胶囊精确 footprint 宽高同步弹簧舒展为 384px+ 详情卡片，零顶开下方输入框。
	ui.Show(overlayMounted, func() {
		ui.Overlay(func() {
			build := func() {
				buildMorphingOverlayCard(
					key+"-morph", pal, anchorEl, winSize, availWMemo, pillWidthAnim, morphAnim,
					snapMemo, openSig, scrollSt, readReduced, opts.Paused, labels, opts.Callbacks,
					func() { setOpen(false) },
				)
			}
			if hasScoped {
				theme.With(scopedPal, build)
				return
			}
			build()
		})
	})

	return slot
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

func buildQuickActionChip(
	key string,
	pal ui.Reader[theme.Palette],
	readAction func() *QuickAction,
	iconOnlyFn func() bool,
	onClick func(actionID string),
) {
	isIconOnly := func() bool {
		return iconOnlyFn != nil && iconOnlyFn()
	}
	toneColors := func() (fg, bg, bgHover s.Color) {
		cur := pal.Get()
		fg, bg, bgHover = cur.InkMuted, cur.CardHover, cur.Elevated
		if a := readAction(); a != nil {
			switch a.Tone {
			case QuickToneAccent:
				return cur.Accent, cur.Accent.Alpha(0.14), cur.Accent.Alpha(0.22)
			case QuickToneDanger:
				return cur.Danger, cur.Danger.Alpha(0.12), cur.Danger.Alpha(0.20)
			}
		}
		return fg, bg, bgHover
	}
	labelFn := func() string {
		if a := readAction(); a != nil {
			return a.Label
		}
		return ""
	}
	tipFn := func() string {
		if a := readAction(); a != nil {
			if a.Tooltip != "" {
				return a.Tooltip
			}
			return a.Label
		}
		return ""
	}
	iconFn := func() *ui.SVG {
		if a := readAction(); a != nil && a.Icon != nil {
			return a.Icon
		}
		return icons.ArrowUpRight
	}

	chipHover := ui.NewSignal(false)
	btn := ui.ButtonBase().Key(key).Style(
		s.Height(22), s.Radius(11), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			_, bg, bh := toneColors()
			if chipHover.Get() {
				return bh
			}
			return bg
		}),
		s.TextColor(func() s.Color { fg, _, _ := toneColors(); return fg }),
		s.Dynamic(func() s.Attr {
			if isIconOnly() {
				return s.Of(s.Width(22), s.Padding(0))
			}
			return s.Of(s.Padding(0, 8), s.Gap(4))
		}),
		theme.HoverOf(pal),
	).Label(labelFn).Tooltip(tipFn)
	btn.OnHover(chipHover.Set)
	btn.Children(func() {
		ui.Icon(iconFn).Style(
			s.Width(11.5), s.Height(11.5), s.NoShrink(true),
			s.TextColor(func() s.Color { fg, _, _ := toneColors(); return fg }),
		)
		ui.Show(func() bool { return !isIconOnly() }, func() {
			ui.Text(labelFn).Style(
				s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium),
				s.TextColor(func() s.Color { fg, _, _ := toneColors(); return fg }),
				s.SingleLine(true),
			)
		})
	})
	btn.OnClick(func() {
		if a := ui.Untrack(readAction); a != nil && onClick != nil {
			onClick(a.ID)
		}
	})
}
