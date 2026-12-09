// plan_card.go 实现常驻零重建的 L2 Agent Plan 卡片壳：
// 420px 容器宽响应式内边距、品牌双行 Header、底边二合一 2px 临界阻尼弹簧进度条、
// 平滑折叠滚动步骤列表与底部轻量状态 Footer。
package agentplan

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

const (
	planHeadActionSize float32 = 22
	planHeadIconSize   float32 = 12
)

// Card 渲染对齐 Arc Agent Plan 规范的通用 L2 计划卡片（常驻挂载、响应式局部增量更新，零整卡销毁重建）。
func Card(p theme.Palette, opts Options) ui.Element {
	key := opts.Key
	if key == "" {
		key = "agent-plan"
	}
	labels := opts.Labels.withDefaults()
	openSig := opts.Open
	if openSig == nil {
		openSig = ui.NewSignal(true)
	}
	scrollSt := opts.ScrollState
	if scrollSt == nil {
		scrollSt = ui.NewScrollState()
	}
	readReduced := func() bool {
		return p.Reduced || (opts.Reduced != nil && opts.Reduced())
	}
	initReduced := ui.Untrack(readReduced)
	compactWidth := opts.CompactWidth
	if compactWidth <= 0 {
		compactWidth = DefaultCompactWidth
	}
	snapFn := opts.Snapshot
	if snapFn == nil {
		snapFn = func() Snapshot { return Snapshot{} }
	}
	snapMemo := ui.NewMemoFunc(snapFn, snapshotEqual)
	metricsMemo := ui.NewMemo(func() planMetrics { return computeMetrics(snapMemo.Get()) })

	// 记录首帧挂载时已存在的步骤 ID：历史会话里已有的 AddedByAgent 仅静态展示微标，
	// 仅卡片挂载之后新插入的步骤触发 260ms 临界阻尼滑入 + 1.6s 强调底光。
	initSnap := ui.Untrack(snapMemo.Get)
	initialIDs := make(map[string]bool, len(initSnap.Steps))
	for _, st := range initSnap.Steps {
		initialIDs[st.ID] = true
	}

	borderCol := p.LineSoft
	if opts.Floating {
		borderCol = p.LineFloat
	}
	card := ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Float),
		s.BorderWidth(1), s.BorderColor(borderCol), s.Overflow(s.Clip),
	)
	if opts.Floating {
		p.ApplyPopoverShadow(card)
	}
	cardSize := card.Size()
	compactMemo := ui.NewMemo(func() bool {
		if w := cardSize.Get().Width; w > 0 {
			return w < compactWidth
		}
		return snapMemo.Get().CompactHint
	})
	stepIDsMemo := ui.NewMemoFunc(func() []string {
		steps := snapMemo.Get().Steps
		ids := make([]string, len(steps))
		for i, st := range steps {
			ids[i] = st.ID
		}
		return ids
	}, slices.Equal)

	card.Children(func() {
		buildPlanHeader(key, snapMemo, metricsMemo, openSig, compactMemo, readReduced, p, labels, opts.Hooks, opts.Callbacks)
		buildHeaderProgressBar(key+"-progress", snapMemo, metricsMemo, readReduced, p)

		// 折叠态收口为紧凑顶栏 + 二合一进度底线 + 计数，列表与底部状态栏同步沿 260ms 临界阻尼弹簧展开/收起。
		springCollapse(key+"-body", openSig.Get, readReduced, p.Float, func() {
			maxHAttr := func() s.Attr {
				if mh := snapMemo.Get().ListMaxHeight; mh > 0 {
					return s.MaxHeight(mh)
				}
				return s.Attr{}
			}
			wrap := layout.NativeScroll(p, key+"-scroll", scrollSt, layout.NativeScrollOptions{
				FitContent:      true,
				GuardNested:     true,
				Reduced:         initReduced,
				ReducedFn:       readReduced,
				TopInset:        2,
				BottomInset:     2,
				OnScrollElement: func(sc ui.Element) { sc.Style(s.Dynamic(maxHAttr)) },
			}, func() {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Dynamic(func() s.Attr {
						if compactMemo.Get() {
							return s.Of(s.Padding(6, 6), s.Gap(4))
						}
						return s.Of(s.Padding(8, 10), s.Gap(6))
					}),
				).Children(func() {
					ui.For(stepIDsMemo, func(id string) string { return id }, func(stepID string) {
						stepMemo := ui.NewMemoFunc(func() Step {
							for _, st := range snapMemo.Get().Steps {
								if st.ID == stepID {
									return st
								}
							}
							return Step{ID: stepID}
						}, stepEqual)
						initStep := ui.Untrack(stepMemo.Get)
						buildPlanStepRow(stepRowArgs{
							cardKey:         key,
							stepID:          stepID,
							readStep:        stepMemo.Get,
							openSig:         openSig,
							compactFn:       compactMemo.Get,
							reducedFn:       readReduced,
							isDynamicInsert: !initialIDs[stepID] && initStep.AddedByAgent,
							p:               p,
							labels:          labels,
							hooks:           opts.Hooks,
							callbacks:       opts.Callbacks,
						})
					})
				})
			})
			wrap.Style(s.Dynamic(maxHAttr))

			buildPlanFooter(key, snapMemo, metricsMemo, compactMemo, readReduced, p, labels, opts.Hooks, opts.Callbacks)
		})
	})
	return card
}

func buildPlanHeader(
	key string,
	snapMemo *ui.Memo[Snapshot],
	metricsMemo *ui.Memo[planMetrics],
	openSig *ui.Signal[bool],
	compactMemo *ui.Memo[bool],
	readReduced func() bool,
	p theme.Palette,
	labels Labels,
	hooks Hooks,
	cb Callbacks,
) {
	headHovered := ui.NewSignal(false)
	toggleLabelFn := func() string {
		sn, open := snapMemo.Get(), openSig.Get()
		if labels.ToggleLabel != nil {
			if custom := labels.ToggleLabel(sn, open); custom != "" {
				return custom
			}
		}
		m := metricsMemo.Get()
		base := fmt.Sprintf("%s · %s %s", labels.PlanTitle, labels.StepCount(m.total), labels.ProgressCount(m.done, m.total))
		if !open && m.pending > 0 {
			base += " · " + labels.PendingCount(m.pending)
		}
		return base
	}

	head := ui.Box().Key(key + "-hd-wrap").Style(s.Width(s.Fill))
	head.OnHover(headHovered.Set)
	head.Children(func() {
		toggle := ui.ButtonBase().Key(key+"-hd").Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(0),
			s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if headHovered.Get() {
					return p.CardHover
				}
				return s.Transparent
			}),
			theme.HoverAttr(p.Animating),
		).Label(toggleLabelFn).Expanded(openSig)
		toggle.OnClick(func() {
			next := !openSig.Peek()
			openSig.Set(next)
			if cb.OnToggleOpen != nil {
				cb.OnToggleOpen(next)
			}
		})

		ui.Row().Style(
			s.Width(s.Fill), s.ZIndex(1), s.Align(s.Start), s.Gap(8),
			s.Dynamic(func() s.Attr {
				if compactMemo.Get() {
					return s.Padding(10, 12)
				}
				return s.Padding(12, 16)
			}),
		).PassThrough(true).Children(func() {
			// 左侧：16×16 品牌微标 + 两行标题列（Plan · N steps + 目标副标题）。
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(8)).IgnoreInput(true).Children(func() {
				ui.Box().Style(s.Width(16), s.Height(18), s.Padding(1, 0, 0, 0), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
					if hooks.BrandMark != nil {
						hooks.BrandMark(16, func() bool { return snapMemo.Get().Status == StatusRunning }, headHovered, p, ui.Untrack(readReduced))
					} else {
						defaultBrandMark(16, p)
					}
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).Children(func() {
						ui.Text(labels.PlanTitle).Key(key+"-hd-title").Style(
							s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold),
							s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(0),
						)
						ui.Text("·").Style(
							s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true), s.Shrink(0),
						)
						ui.Text(func() string {
							return labels.StepCount(metricsMemo.Get().total)
						}).Key(key+"-hd-steps").Style(
							s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted),
							s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
						)
					})
					ui.Show(func() bool { return snapMemo.Get().Goal != "" }, func() {
						ui.Text(func() string { return snapMemo.Get().Goal }).Key(key+"-hd-goal").Style(
							s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted),
							s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
						)
					})
				})
			})

			// 右侧顶对齐：等宽进度计数（预留最小宽度防数字变长抖动）+ 安静快捷动作钮 + 折叠箭头。
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Shrink(0)).PassThrough(true).Children(func() {
				ui.Row().Style(s.MinWidth(28), s.Justify(s.End), s.Shrink(0)).IgnoreInput(true).Children(func() {
					ui.Text(func() string {
						m := metricsMemo.Get()
						return labels.ProgressCount(m.done, m.total)
					}).Key(key+"-hd-count").Style(
						s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
						s.TextColor(p.InkMuted), s.SingleLine(true), s.Shrink(0),
					)
				})

				ui.Show(func() bool { return snapMemo.Get().HasHeadAction }, func() {
					buildHeaderQuickAction(key+"-hd-act", snapMemo, metricsMemo, p, labels, cb)
				})

				ui.Box().Style(s.Shrink(0), s.Align(s.Center), s.Justify(s.Center)).IgnoreInput(true).Children(func() {
					if hooks.Chevron != nil {
						hooks.Chevron(openSig, 13, p.IconMuted, ui.Untrack(readReduced))
					} else {
						defaultDropdownChevron(openSig, 13, p.IconMuted, readReduced)
					}
				})
			})
		})
	})
}

func buildHeaderQuickAction(
	key string,
	snapMemo *ui.Memo[Snapshot],
	metricsMemo *ui.Memo[planMetrics],
	p theme.Palette,
	labels Labels,
	cb Callbacks,
) {
	tipFn := func() string {
		switch snapMemo.Get().Status {
		case StatusRunning:
			return labels.Pause
		case StatusFailed:
			return labels.RetryTip
		default:
			return labels.Resume
		}
	}
	btn := ui.ButtonBase().Key(key).Style(
		s.Width(planHeadActionSize), s.Height(planHeadActionSize), s.Radius(p.RSM), s.Shrink(0),
		s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.TextColor(p.InkFaint),
		s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
		s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)),
		theme.HoverAttr(p.Animating),
	).Label(tipFn).Tooltip(tipFn)
	btn.Children(func() {
		ui.Icon(func() *ui.SVG { return planActionIconForStatus(snapMemo.Get().Status) }).Style(
			s.Width(planHeadIconSize), s.Height(planHeadIconSize), theme.HoverAttr(p.Animating),
		)
	})
	btn.OnClick(func() {
		switch snapMemo.Peek().Status {
		case StatusRunning:
			if cb.OnPause != nil {
				cb.OnPause()
			}
		case StatusFailed:
			if cb.OnRetryStep != nil {
				cb.OnRetryStep(metricsMemo.Peek().activeStepID)
			}
		default:
			if cb.OnResume != nil {
				cb.OnResume()
			}
		}
	})
}

func buildPlanFooter(
	key string,
	snapMemo *ui.Memo[Snapshot],
	metricsMemo *ui.Memo[planMetrics],
	compactMemo *ui.Memo[bool],
	readReduced func() bool,
	p theme.Palette,
	labels Labels,
	hooks Hooks,
	cb Callbacks,
) {
	statusTextFn := func() string { return formatFooterStatusText(snapMemo.Get(), metricsMemo.Get(), labels) }
	ui.Column().Key(key+"-footer").Style(s.Width(s.Fill), s.Shrink(0)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.LineSoft))
		ui.Row().Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(8),
			s.Dynamic(func() s.Attr {
				if compactMemo.Get() {
					return s.Padding(8, 12)
				}
				return s.Padding(10, 16)
			}),
		).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
				if hooks.StatusText != nil {
					hooks.StatusText(key+"-ft-status", statusTextFn, theme.FontCaption, p.InkMuted, ui.Untrack(readReduced))
				} else {
					ui.Text(statusTextFn).Key(key+"-ft-status").Style(
						s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.FontFeatures("tnum"),
						s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
					)
				}
			})

			showFooterAct := ui.NewMemo(func() bool {
				sn := snapMemo.Get()
				return sn.HasHeadAction && (sn.Status == StatusRunning || sn.Status == StatusPaused || sn.Status == StatusIdle)
			})
			ui.Show(showFooterAct, func() {
				actLabelFn := func() string {
					if snapMemo.Get().Status == StatusRunning {
						return labels.Pause
					}
					return labels.Resume
				}
				btn := ui.ButtonBase().Key(key+"-ft-act").Style(
					s.Height(22), s.Padding(0, 8), s.Radius(p.RXS), s.Shrink(0),
					s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.TextColor(p.InkMuted),
					s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
					s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)),
					theme.HoverAttr(p.Animating),
				).Label(actLabelFn)
				btn.Children(func() {
					ui.Text(actLabelFn).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
				})
				btn.OnClick(func() {
					if snapMemo.Peek().Status == StatusRunning {
						if cb.OnPause != nil {
							cb.OnPause()
						}
					} else if cb.OnResume != nil {
						cb.OnResume()
					}
				})
			})
		})
	})
}
