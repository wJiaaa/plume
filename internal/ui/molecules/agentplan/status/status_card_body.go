// status_card_body.go 渲染灵动岛展开态多智能体详情卡片内部结构：
// 顶部聚合 Header（与收起态无缝一体）、Header 底边 2px 临界阻尼弹簧进度条、
// 常驻增量更新的多智能体活体列表（22px AI Mascot 实时表情 + 动词小图标 + tnum 计时 + 快捷停止）与紧凑底栏。
package status

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const islandProgressSpringDur = 260 * time.Millisecond

func buildExpandedCardBody(
	key string,
	pal ui.Reader[theme.Palette],
	snapMemo *ui.Memo[Snapshot],
	openSig *ui.Signal[bool],
	scrollSt *ui.ScrollState,
	bodyOpacity, bodyShiftY *ui.Memo[float32],
	readReduced func() bool,
	paused bool,
	labels Labels,
	cb Callbacks,
	onClose func(),
) {
	buildExpandedHeader(key+"-hd", pal, snapMemo, openSig, readReduced, paused, labels, onClose)

	ui.Column().Key(key+"-content").Style(
		s.Width(s.Fill), s.Shrink(0),
		ui.LiveOpacity(bodyOpacity),
		ui.LivePose(func() s.Transform {
			dy := bodyShiftY.Get()
			if dy > -0.1 && dy < 0.1 {
				return s.Transform{}
			}
			return s.Transform{Y: dy}
		}),
	).Children(func() {
		buildIslandProgressBar(key+"-prog", pal, snapMemo, readReduced)
		buildExpandedAgentList(key+"-list", pal, snapMemo, scrollSt, paused, labels, cb)
		buildExpandedFooter(key+"-ft", pal, snapMemo, cb)
	})
}

func buildExpandedHeader(key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot], openSig *ui.Signal[bool], readReduced func() bool, paused bool, labels Labels, onClose func()) {
	hdHover := ui.NewSignal(false)
	titleFn := func() string {
		sn := snapMemo.Get()
		if sn.HeaderSummary != "" {
			return sn.HeaderSummary
		}
		if sn.Headline != "" {
			return sn.Headline
		}
		return labels.HeaderTitle
	}
	btn := ui.ButtonBase().Key(key).Style(
		s.Width(s.Fill), s.Height(38), s.Padding(0, 12), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Hover(s.Background(cur.CardHover.Alpha(0.65))), theme.HoverAttr(cur.Animating))
		}),
	).Label(labels.CollapseTip).Tooltip(labels.CollapseTip).Expanded(openSig)
	btn.OnHover(hdHover.Set)
	btn.OnClick(func() {
		if onClose != nil {
			onClose()
		}
	})
	btn.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			buildLiveRing(key+"-ring", pal, func() State { return snapMemo.Get().State }, readReduced, paused)
			buildPillMascotCluster(key+"-mascots", pal, snapMemo, hdHover, paused)
			ui.Text(titleFn).Key(key+"-title").Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
			ui.Show(func() bool { return snapMemo.Get().Elapsed != "" }, func() {
				ui.Text(func() string { return snapMemo.Get().Elapsed }).Key(key+"-elapsed").Style(
					s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					s.SingleLine(true), s.NoShrink(true),
				)
			})
			action.DropdownChevron(key+"-chev", openSig, 13, theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.IconMuted }))
		})
	})
}

func buildIslandProgressBar(key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot], readReduced func() bool) {
	springSpec := ui.Animation{Spring: ui.SpringOptions{Duration: islandProgressSpringDur, Bounce: 0}, NonMotion: true}
	progAnim := theme.AnimateToOrJump(func() float32 {
		sn := snapMemo.Get()
		if sn.State == StateDone {
			return 1
		}
		return min(float32(1), max(float32(0), sn.Progress))
	}, springSpec, readReduced)

	curState := ui.Untrack(func() State { return snapMemo.Get().State })
	bar := ui.Box().Key(key).Style(s.Width(s.Fill), s.Height(2), s.NoShrink(true))
	ui.Watch(progAnim.Get, func(_, _ float32) { bar.Repaint() })
	ui.Watch(func() State { return snapMemo.Get().State }, func(st, _ State) {
		curState = st
		bar.Repaint()
	})
	theme.RepaintOn(bar, pal)
	bar.Draw(func(painter *ui.Painter, r ui.Rect) {
		cur := pal.Peek()
		painter.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, cur.LineSoft, 0)
		frac := min(float32(1), max(float32(0), progAnim.Peek()))
		if frac <= 0.001 || r.W <= 0 {
			return
		}
		fillCol := cur.Accent
		switch curState {
		case StateDone:
			fillCol = cur.Ok
		case StateFailed:
			fillCol = cur.Danger
		case StatePaused:
			fillCol = cur.InkMuted
		}
		painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(float32(2), r.W*frac), H: r.H}, fillCol, 1)
	})
}

func buildExpandedAgentList(key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot], scrollSt *ui.ScrollState, paused bool, labels Labels, cb Callbacks) {
	itemIDsMemo := ui.NewMemoFunc(func() []string {
		items := snapMemo.Get().Items
		ids := make([]string, len(items))
		for i, it := range items {
			ids[i] = it.ID
		}
		return ids
	}, slices.Equal)
	maxHAttr := func() s.Attr {
		mh := snapMemo.Get().ListMaxHeight
		if mh <= 0 {
			mh = DefaultListMaxHeight
		}
		return s.MaxHeight(mh)
	}
	anyCanStopMemo := ui.NewMemo(func() bool {
		for _, it := range snapMemo.Get().Items {
			if it.CanStop {
				return true
			}
		}
		return false
	})
	wrap := layout.NativeScroll(key+"-scroll", scrollSt, layout.NativeScrollOptions{
		FitContent: true, GuardNested: true, TopInset: 2, BottomInset: 2,
		OnScrollElement: func(sc ui.Element) { sc.Style(s.Dynamic(maxHAttr)) },
	}, func() {
		ui.Column().Key(key+"-items").Style(s.Width(s.Fill), s.Padding(6, 6), s.Gap(3)).Children(func() {
			ui.For(itemIDsMemo, func(id string) string { return id }, func(itemID string) {
				itemMemo := ui.NewMemoFunc(func() AgentItem {
					for _, it := range snapMemo.Get().Items {
						if it.ID == itemID {
							return it
						}
					}
					return AgentItem{ID: itemID}
				}, agentItemEqual)
				buildAgentListRow(key+"-row-"+itemID, itemID, pal, itemMemo, anyCanStopMemo, paused, labels, cb)
			})
		})
	})
	wrap.Style(s.Dynamic(maxHAttr))
}

func buildAgentListRow(rowKey, itemID string, pal ui.Reader[theme.Palette], itemMemo *ui.Memo[AgentItem], anyCanStopMemo *ui.Memo[bool], paused bool, labels Labels, cb Callbacks) {
	rowHover, initItem := ui.NewSignal(false), ui.Untrack(itemMemo.Get)
	rowR := func() float32 { return max(float32(6), pal.Get().RCard-4) }
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	wrap := ui.Row().Key(rowKey+"-wrap").Style(
		s.Width(s.Fill), s.Radius(rowR), s.Align(s.Center), s.Gap(4), s.Padding(0, 4, 0, 0),
		s.Background(func() s.Color {
			if itemMemo.Get().Selected || rowHover.Get() {
				return pal.Get().CardHover
			}
			return s.Transparent
		}),
		theme.HoverOf(pal),
	)
	wrap.OnHover(rowHover.Set)
	wrap.Children(func() {
		ui.Box().Key(rowKey+"-selbar").Style(
			s.Width(2.5), s.Height(26), s.Radius(1.5), s.NoShrink(true),
			s.Background(func() s.Color {
				if itemMemo.Get().Selected {
					return pal.Get().Accent
				}
				return s.Transparent
			}),
			theme.HoverOf(pal),
		)
		mainBtn := ui.ButtonBase().Key(rowKey).Style(
			s.Grow(1), s.MinWidth(0), s.Padding(7, 6, 7, 4), s.Radius(rowR),
			s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
		).Label(func() string {
			it := itemMemo.Get()
			if it.Role != "" {
				return "@" + it.Role + " " + it.Title
			}
			return it.Title
		}).Tooltip(labels.InspectTip)
		mainBtn.OnClick(func() {
			if cb.OnSelectAgent != nil {
				cb.OnSelectAgent(itemID)
			}
		})
		mainBtn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(9)).Children(func() {
				buildAvatarMascotRow(rowKey+"-mascot", initItem.Avatar, func() mascot.State {
					return mascot.NormalizeState(itemMemo.Get().MascotState)
				}, rowHover, paused)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.Text(func() string { return itemMemo.Get().Title }).Style(
							s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
							s.TextColor(inkCol), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
						)
						ui.Show(func() bool { return itemMemo.Get().Role != "" }, func() {
							ui.Text(func() string { return "@" + itemMemo.Get().Role }).Style(
								s.Font("monospace"), s.FontSize(theme.FontMicro),
								s.TextColor(mutedCol), s.SingleLine(true), s.NoShrink(true),
							)
						})
					})
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(5)).Children(func() {
						ui.Icon(func() *ui.SVG { return activityIconFor(itemMemo.Get().ActivityKind) }).Style(
							s.Width(11), s.Height(11), s.NoShrink(true),
							s.TextColor(func() s.Color { return itemAccentColor(itemMemo.Get(), pal.Get()) }),
						)
						ui.Text(func() string {
							it := itemMemo.Get()
							if it.Activity != "" {
								return it.Activity
							}
							return it.StatusBadge
						}).Style(
							s.FontSize(theme.FontLabel), s.SingleLine(true), s.Ellipsis("…"),
							s.Grow(1), s.MinWidth(0),
							s.TextColor(func() s.Color { return itemAccentColor(itemMemo.Get(), pal.Get()) }),
						)
					})
				})
				ui.Column().Style(s.Align(s.End), s.Gap(2), s.NoShrink(true)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
						ui.Show(func() bool { return itemMemo.Get().Elapsed != "" }, func() {
							ui.Text(func() string { return itemMemo.Get().Elapsed }).Style(
								s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
								s.TextColor(mutedCol), s.SingleLine(true), s.NoShrink(true),
							)
						})
						ui.Icon(icons.ArrowUpRight).Style(
							s.Width(12), s.Height(12), s.NoShrink(true),
							s.TextColor(func() s.Color {
								cur := pal.Get()
								if itemMemo.Get().Selected {
									return cur.Accent
								}
								if rowHover.Get() {
									return cur.InkMuted
								}
								return cur.InkFaint.Alpha(0.55)
							}),
							theme.HoverOf(pal),
						)
					})
					ui.Show(func() bool { return itemMemo.Get().CallsText != "" || itemMemo.Get().StatusBadge != "" }, func() {
						ui.Text(func() string {
							it := itemMemo.Get()
							if it.CallsText != "" {
								return it.CallsText
							}
							return it.StatusBadge
						}).Style(
							s.FontSize(theme.FontMicro), s.FontFeatures("tnum"),
							s.TextColor(func() s.Color {
								cur := pal.Get()
								it := itemMemo.Get()
								if it.CallsText != "" {
									return cur.InkFaint
								}
								return itemAccentColor(it, cur)
							}),
							s.SingleLine(true), s.NoShrink(true),
						)
					})
				})
			})
		})
		ui.Show(func() bool { return itemMemo.Get().CanStop }, func() {
			stopBtn := ui.ButtonBase().Key(rowKey+"-stop").Style(
				s.Width(24), s.Height(24), s.NoShrink(true),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RSM), s.TextColor(cur.InkFaint),
						s.Hover(s.Background(cur.Danger.Alpha(0.12)), s.TextColor(cur.Danger)),
						theme.HoverAttr(cur.Animating),
					)
				}),
			).Label(labels.StopTip).Tooltip(labels.StopTip).Disabled(func() bool { return itemMemo.Get().Stopping })
			stopBtn.Children(func() { ui.Icon(icons.CircleStop).Style(s.Width(13), s.Height(13), s.NoShrink(true)) })
			stopBtn.OnClick(func() {
				if cb.OnStopAgent != nil {
					cb.OnStopAgent(itemID)
				}
			})
		})
		ui.Show(func() bool { return !itemMemo.Get().CanStop && anyCanStopMemo.Get() }, func() {
			ui.Box().Key(rowKey+"-stop-pad").Style(s.Width(24), s.Height(24), s.NoShrink(true)).IgnoreInput(true)
		})
	})
}

func buildExpandedFooter(key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot], cb Callbacks) {
	showFooter := ui.NewMemo(func() bool {
		sn := snapMemo.Get()
		return sn.FooterText != "" || sn.FooterAction != nil
	})
	ui.Show(showFooter, func() {
		ui.Column().Key(key).Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })))
			ui.Row().Style(s.Width(s.Fill), s.Padding(7, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return snapMemo.Get().FooterText }).Style(
					s.FontSize(theme.FontLabel), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
					s.TextColor(func() s.Color {
						cur := pal.Get()
						if snapMemo.Get().State == StateNeedsInput {
							return cur.Accent
						}
						if snapMemo.Get().State == StateFailed {
							return cur.Danger
						}
						return cur.InkFaint
					}),
				)
				ui.Show(func() bool { return snapMemo.Get().FooterAction != nil }, func() {
					buildQuickActionChip(key+"-act", pal, func() *QuickAction { return snapMemo.Get().FooterAction }, nil, cb.OnFooterAction)
				})
			})
		})
	})
}

func activityIconFor(kind ActivityKind) *ui.SVG {
	switch kind {
	case ActivityRead:
		return icons.FileText
	case ActivityEdit:
		return icons.Pencil
	case ActivitySearch:
		return icons.Search
	case ActivityRun:
		return icons.SquareTerminal
	case ActivityWait:
		return icons.ShieldAlert
	case ActivityDone:
		return icons.Check
	case ActivityFail:
		return icons.TriangleAlert
	default:
		return icons.Sparkles
	}
}

func itemAccentColor(it AgentItem, p theme.Palette) s.Color {
	switch {
	case it.State == StateFailed:
		return p.Danger
	case it.NeedsInput || it.State == StateNeedsInput:
		return p.Accent
	case it.State == StateDone:
		return p.Ok
	default:
		return p.InkFaint
	}
}
