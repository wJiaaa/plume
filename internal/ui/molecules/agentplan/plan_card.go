// plan_card.go 实现常驻零重建的 L2 Agent Plan 极简无折叠卡片壳：
// p.RCard 克制卡片圆角、420px 容器宽响应式内边距、清爽静态信息顶栏（品牌微标 + 标题 + Draft 模型名 ↔ Exec tnum 进度 + 轻量「详情」引导）、
// 始终完整展开的步骤列表（零顶栏/行内双重折叠开关）、Draft + Add step 与极简操作底栏；
// 执行态无冗余底栏、完成后自动平滑退场消失为 0 高度不再常驻。
package agentplan

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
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
				buildPlanHeader(key, pal, snapMemo, metricsMemo, isDraftMemo, morphAnim, compactMemo, labels, opts.Hooks, opts.Callbacks)

				// 极简无折叠：步骤列表始终清爽直呈（取消整卡折叠与双重抽屉开关），保持零遮挡阅读。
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
	return root
}

func buildPlanHeader(
	key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot],
	metricsMemo *ui.Memo[planMetrics], isDraftMemo *ui.Memo[bool], morphAnim *ui.Animated,
	compactMemo *ui.Memo[bool], labels labelSource, hooks Hooks, cb Callbacks,
) {
	headHovered := ui.NewSignal(false)
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })

	head := ui.Row().Key(key+"-hd-wrap").Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(8),
		s.Dynamic(func() s.Attr {
			if compactMemo.Get() {
				return s.Padding(10, 12, 8, 12)
			}
			return s.Padding(12, 16, 8, 16)
		}),
	)
	head.OnHover(headHovered.Set)
	head.Children(func() {
		// 左侧：16×16 品牌微标 + 标题/目标副标题列，清爽静态信息头（零折叠控件）。
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(8)).Children(func() {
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

		// 右侧：Draft 模型名 ↔ Exec 等宽滚数 X of N 平滑交叉淡变 + 可选轻量「详情」引导按钮。
		buildPlanHeaderTrailing(key, pal, snapMemo, metricsMemo, isDraftMemo, morphAnim, labels, cb)
	})
}

func buildPlanHeaderTrailing(
	key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot],
	metricsMemo *ui.Memo[planMetrics], isDraftMemo *ui.Memo[bool], morphAnim *ui.Animated,
	labels labelSource, cb Callbacks,
) {
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	showModel := ui.NewMemo(func() bool {
		return snapMemo.Get().ModelName != "" && (isDraftMemo.Get() || morphAnim.Get() < 0.98)
	})
	showCount := ui.NewMemo(func() bool {
		return !isDraftMemo.Get() || morphAnim.Get() > 0.02
	})
	bothVisible := ui.NewMemo(func() bool { return showModel.Get() && showCount.Get() })

	ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Shrink(0)).Children(func() {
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

		if cb.OnOpenDetail != nil {
			detailLabel := func() string { return labels.read().OpenDetail }
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        key + "-hd-detail",
				Label:      detailLabel,
				Tone:       primitive.ToneGhost,
				Radius:     primitive.RadiusSM,
				Height:     22,
				Padding:    s.Padding(0, 6),
				Gap:        2,
				ShrinkZero: true,
				OnClick:    cb.OnOpenDetail,
				Children: func(st primitive.InteractiveState) {
					ui.Text(detailLabel).Style(
						s.FontSize(theme.FontLabel), s.SingleLine(true),
						s.TextColor(func() s.Color {
							cur := st.Palette.Get()
							if st.Hovered() {
								return cur.Ink
							}
							return cur.InkMuted
						}),
					)
					ui.Icon(icons.Chevron).Style(
						s.Width(11), s.Height(11), s.NoShrink(true),
						s.TextColor(func() s.Color {
							cur := st.Palette.Get()
							if st.Hovered() {
								return cur.InkMuted
							}
							return cur.InkFaint
						}),
					)
				},
			})
		}
	})
}
