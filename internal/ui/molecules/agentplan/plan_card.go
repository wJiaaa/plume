// plan_card.go 实现常驻零重建的 L2 Agent Plan 极简卡片壳：
// p.RCard 克制卡片圆角、420px 容器宽响应式内边距、垂直居中双行 Header（Draft 模型名 ↔ Exec tnum 滚数 X of N 交叉淡变）、
// 可拖拽编辑/执行同实例步骤列表、Draft + Add step 与极简操作底栏；
// 执行态无冗余底栏、完成后自动平滑退场消失为 0 高度不再常驻。
package agentplan

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

// Card 渲染对齐 Arc Agent Plan 全生命周期规范的通用 L2 计划卡片（常驻挂载、同实例原地无缝变形，零整卡销毁重建）。
func Card(opts Options) ui.Element {
	pal := theme.Reader()
	readReduced := theme.ReducedOf(pal)
	withScope := theme.CaptureScope()
	key := opts.Key
	if key == "" {
		key = "agent-plan"
	}
	labels := newLabelSource(opts)
	openSig := opts.Open
	if openSig == nil {
		openSig = ui.NewSignal(true)
	}
	scrollSt := opts.ScrollState
	if scrollSt == nil {
		scrollSt = ui.NewScrollState()
	}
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
	isDraftMemo := ui.NewMemo(func() bool { return isDraftSnapshot(snapMemo.Get(), opts.DraftMode) })
	visibleMemo := ui.NewMemo(func() bool { return snapMemo.Get().Status != StatusCompleted })
	selectedIDFn := func() string { return snapMemo.Get().SelectedStepID }

	// 整卡共享的 Draft(0) ↔ Exec(1) 原地变形动画（220ms EasePlumeOut，驱动顶栏右侧交叉与步骤行 180ms 错峰交叉淡变）。
	morphAnim := theme.AnimateToOrJump(func() float32 {
		if isDraftMemo.Get() {
			return 0
		}
		return 1
	}, ui.Animation{Duration: planMorphCrossDur, Ease: theme.EasePlumeOut, NonMotion: true}, readReduced)

	ctrl := newDraftController(snapMemo, opts.Callbacks)
	ui.Watch(isDraftMemo.Get, func(nowDraft, wasDraft bool) {
		if wasDraft && !nowDraft {
			ctrl.resetAll()
		}
	})
	ui.OnCleanup(ctrl.resetAll)

	// 记录首帧挂载时已存在的步骤 ID：仅挂载后新插入的 AddedByAgent / Suggested 步骤播放滑入、流现与洗入微光。
	initSnap := ui.Untrack(snapMemo.Get)
	initialIDs := make(map[string]bool, len(initSnap.Steps))
	for _, st := range initSnap.Steps {
		initialIDs[st.ID] = true
	}

	cardAttrs := []s.Attr{
		s.Width(s.Fill),
		s.Radius(func() float32 { return pal.Get().RCard }),
		s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Float })),
		s.BorderWidth(1), s.Overflow(s.Clip),
		s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
			if opts.Floating {
				return cur.LineFloat
			}
			return cur.LineSoft
		})),
	}
	if opts.Floating {
		cardAttrs = append(cardAttrs, theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return theme.PopoverShadowAttr(cur.DarkMix) }))
	}
	stepIDsMemo := ui.NewMemoFunc(func() []string {
		steps := snapMemo.Get().Steps
		ids := make([]string, len(steps))
		for i, st := range steps {
			ids[i] = st.ID
		}
		return ids
	}, slices.Equal)

	shellBgFn := func(cur theme.Palette) s.Color { return cur.Shell }
	root := ui.Column().Key(key+"-root").Style(s.Width(s.Fill), s.Shrink(0))
	root.Children(func() {
		// #010-B：计划全部完成（StatusCompleted）后平滑收拢退场消失为 0 高度，不再常驻。
		springCollapse(key+"-vis", pal, visibleMemo.Get, readReduced, shellBgFn, func() {
			card := ui.Column().Key(key).Style(cardAttrs...)
			cardSize := card.Size()
			compactMemo := ui.NewMemo(func() bool {
				if w := cardSize.Get().Width; w > 0 {
					return w < compactWidth
				}
				return snapMemo.Get().CompactHint
			})
			card.Children(func() {
				buildPlanHeader(key, pal, snapMemo, metricsMemo, isDraftMemo, morphAnim, openSig, compactMemo, labels, opts.Hooks, opts.Callbacks)

				// 折叠态收口为紧凑纯净顶栏；展开态由 260ms 临界阻尼弹簧平滑驱动步骤列表与 Draft 操作底栏。
				springCollapse(key+"-body", pal, openSig.Get, readReduced, nil, func() {
					maxHAttr := func() s.Attr {
						if mh := snapMemo.Get().ListMaxHeight; mh > 0 {
							return s.MaxHeight(mh)
						}
						return s.Attr{}
					}
					wrap := layout.NativeScroll(key+"-scroll", scrollSt, layout.NativeScrollOptions{
						FitContent:      true,
						GuardNested:     true,
						TopInset:        2,
						BottomInset:     2,
						OnScrollElement: func(sc ui.Element) { sc.Style(s.Dynamic(maxHAttr)) },
					}, func() {
						ui.Column().Style(
							s.Width(s.Fill),
							s.Dynamic(func() s.Attr {
								if compactMemo.Get() {
									return s.Of(s.Padding(2, 6, 6, 6), s.Gap(3))
								}
								return s.Of(s.Padding(2, 10, 8, 10), s.Gap(4))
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
								indexMemo := ui.NewMemo(func() int {
									return slices.Index(stepIDsMemo.Get(), stepID)
								})
								initStep := ui.Untrack(stepMemo.Get)
								isFresh := !initialIDs[stepID]
								initialIDs[stepID] = true
								withScope(func() {
									buildPlanStepRow(stepRowArgs{
										cardKey:         key,
										stepID:          stepID,
										pal:             pal,
										readStep:        stepMemo.Get,
										indexFn:         indexMemo.Get,
										selectedIDFn:    selectedIDFn,
										isDraftMemo:     isDraftMemo,
										morphAnim:       morphAnim,
										ctrl:            ctrl,
										openSig:         openSig,
										compactFn:       compactMemo.Get,
										reducedFn:       readReduced,
										isDynamicInsert: isFresh && initStep.AddedByAgent,
										isNewSuggested:  isFresh && initStep.Suggested,
										labels:          labels,
										hooks:           opts.Hooks,
										callbacks:       opts.Callbacks,
									})
								})
							})

							buildDraftAddStepSection(key, pal, isDraftMemo, ctrl, readReduced, labels, opts.Callbacks)
						})
					})
					wrap.Style(s.Dynamic(maxHAttr))

					buildPlanFooter(key, pal, snapMemo, metricsMemo, isDraftMemo, compactMemo, ctrl, readReduced, labels, opts.Callbacks)
				})
			})
		})
	})
	return root
}

func buildPlanHeader(
	key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot],
	metricsMemo *ui.Memo[planMetrics], isDraftMemo *ui.Memo[bool], morphAnim *ui.Animated,
	openSig *ui.Signal[bool], compactMemo *ui.Memo[bool], labels labelSource, hooks Hooks, cb Callbacks,
) {
	headHovered := ui.NewSignal(false)
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })

	toggleLabelFn := func() string {
		sn, open, l := snapMemo.Get(), openSig.Get(), labels.read()
		if l.ToggleLabel != nil {
			if custom := l.ToggleLabel(sn, open); custom != "" {
				return custom
			}
		}
		m := metricsMemo.Get()
		if isDraftMemo.Get() {
			base := fmt.Sprintf("%s · %s", l.PlanTitle, l.StepCount(m.total))
			if sn.ModelName != "" {
				base += " · " + sn.ModelName
			}
			return base
		}
		base := fmt.Sprintf("%s · %s %s", l.PlanTitle, l.StepCount(m.total), l.ProgressCount(m.done, m.total))
		if !open && m.pending > 0 {
			base += " · " + l.PendingCount(m.pending)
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
					return pal.Get().CardHover
				}
				return s.Transparent
			}),
			theme.HoverOf(pal),
		).Label(toggleLabelFn).Expanded(openSig)
		toggle.OnClick(func() {
			next := !openSig.Peek()
			openSig.Set(next)
			if cb.OnToggleOpen != nil {
				cb.OnToggleOpen(next)
			}
		})

		ui.Row().Style(
			s.Width(s.Fill), s.ZIndex(1), s.Align(s.Center), s.Gap(8),
			s.Dynamic(func() s.Attr {
				if compactMemo.Get() {
					return s.Padding(10, 12)
				}
				return s.Padding(12, 16)
			}),
		).PassThrough(true).Children(func() {
			// 左侧：16×16 品牌微标 + 标题/副标题列，相对整行 Header 垂直居中平衡。
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(8)).IgnoreInput(true).Children(func() {
				ui.Box().Style(s.Width(16), s.Height(16), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
					if hooks.BrandMark != nil {
						hooks.BrandMark(16, func() bool {
							sn := snapMemo.Get()
							return sn.Status == StatusRunning || (isDraftMemo.Get() && sn.Reviewing)
						}, headHovered)
					} else {
						defaultBrandMark(16, pal)
					}
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).Children(func() {
						labels.text(func(l Labels) string { return l.PlanTitle }).Key(key+"-hd-title").Style(
							s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold),
							s.TextColor(inkCol), s.SingleLine(true), s.Shrink(0),
						)
						ui.Text("·").Style(
							s.FontSize(theme.FontCaption), s.TextColor(faintCol), s.SingleLine(true), s.Shrink(0),
						)
						ui.Text(func() string {
							return labels.read().StepCount(metricsMemo.Get().total)
						}).Key(key+"-hd-steps").Style(
							s.FontSize(theme.FontCaption), s.TextColor(mutedCol),
							s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
						)
					})
					ui.Show(func() bool { return snapMemo.Get().Goal != "" }, func() {
						ui.Text(func() string { return snapMemo.Get().Goal }).Key(key+"-hd-goal").Style(
							s.FontSize(theme.FontCaption), s.TextColor(mutedCol),
							s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
						)
					})
				})
			})

			// 右侧垂直居中：Draft 模型名 ↔ Exec 等宽滚数 X of N 平滑交叉淡变 + 折叠箭头。
			buildPlanHeaderTrailing(key, pal, snapMemo, metricsMemo, isDraftMemo, morphAnim, openSig, labels, hooks)
		})
	})
}

func buildPlanHeaderTrailing(
	key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot],
	metricsMemo *ui.Memo[planMetrics], isDraftMemo *ui.Memo[bool], morphAnim *ui.Animated,
	openSig *ui.Signal[bool], labels labelSource, hooks Hooks,
) {
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	iconMutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.IconMuted })
	showModel := ui.NewMemo(func() bool {
		return snapMemo.Get().ModelName != "" && (isDraftMemo.Get() || morphAnim.Get() < 0.98)
	})
	showCount := ui.NewMemo(func() bool {
		return !isDraftMemo.Get() || morphAnim.Get() > 0.02
	})
	bothVisible := ui.NewMemo(func() bool { return showModel.Get() && showCount.Get() })

	ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Shrink(0)).IgnoreInput(true).Children(func() {
		ui.Row().Style(s.MinWidth(28), s.MinHeight(16), s.Align(s.Center), s.Justify(s.End), s.Shrink(0), s.Y(-0.25)).Children(func() {
			ui.Show(showModel, func() {
				ui.Text(func() string { return snapMemo.Get().ModelName }).Key(key+"-hd-model").Style(
					s.FontSize(theme.FontLabel), s.TextColor(mutedCol),
					s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(150), s.Shrink(0),
					s.When(bothVisible.Get, s.Position(s.Absolute), s.Right(0)),
					s.Opacity(func() float32 { return max(float32(0), 1-morphAnim.Get()) }),
					ui.LivePose(func() s.Transform {
						k := morphAnim.Get()
						if k <= 0.001 || k >= 0.999 {
							return s.Transform{}
						}
						return s.Transform{Y: -3 * k}
					}),
				)
			})

			ui.Show(showCount, func() {
				ui.Text(func() string {
					m := metricsMemo.Get()
					return labels.read().ProgressCount(m.done, m.total)
				}).Key(key+"-hd-count").Style(
					s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
					s.TextColor(mutedCol), s.SingleLine(true), s.Shrink(0),
					s.Opacity(morphAnim.Get),
					ui.LivePose(func() s.Transform {
						k := morphAnim.Get()
						if k <= 0.001 || k >= 0.999 {
							return s.Transform{}
						}
						return s.Transform{Y: 3 * (1 - k)}
					}),
				)
			})
		})

		ui.Box().Style(s.Width(13), s.Height(13), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			if hooks.Chevron != nil {
				hooks.Chevron(openSig, 13, iconMutedCol)
			} else {
				defaultDropdownChevron(key+"-hd-chev", openSig, 13, iconMutedCol)
			}
		})
	})
}
