// plan_step_row.go 实现按 step.ID 稳定挂载的全生命周期步骤行（Draft ↔ Running/Paused/Done 原地零重建变形）：
// 左侧 16px 槽位（Draft 6 点拖拽手柄 ⋮⋮ ↔ Exec 6 态矢量图形 180ms 错峰交叉淡变）、
// 中间内容列（Draft 原地改名/Suggested 34ms 流现 ↔ Exec 标题流光 + 模型微标徽章）、
// 右侧辅助列（Draft 详情指示+悬停删步 × ↔ Exec 历史轨迹计数+tnum 耗时）、
// 全生命周期 SelectedStepID 选中高亮、拖拽 260ms 临界阻尼让位/投放指示线与 1.8s 浅光洗入。
package agentplan

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

const planHighlightDuration = 1700 * time.Millisecond

type stepRowArgs struct {
	cardKey         string
	stepID          string
	pal             ui.Reader[theme.Palette]
	readStep        func() Step
	indexFn         func() int
	selectedIDFn    func() string
	isDraftMemo     *ui.Memo[bool]
	morphAnim       *ui.Animated
	ctrl            *draftController
	openSig         *ui.Signal[bool]
	compactFn       func() bool
	reducedFn       func() bool
	isDynamicInsert bool
	isNewSuggested  bool
	labels          labelSource
	hooks           Hooks
	callbacks       Callbacks
}

func buildPlanStepRow(args stepRowArgs) {
	reducedInit := args.reducedFn != nil && ui.Untrack(args.reducedFn)
	liveSlide := (args.isDynamicInsert || args.isNewSuggested) && !reducedInit
	rowKey := args.cardKey + "-step-" + args.stepID
	if liveSlide {
		display.RevealEntrance(rowKey+"-enter", true, false, func() {
			buildPlanStepRowInner(args, rowKey, true, args.isNewSuggested)
		})
		return
	}
	buildPlanStepRowInner(args, rowKey, args.isNewSuggested && !reducedInit, args.isNewSuggested)
}

func buildPlanStepRowInner(args stepRowArgs, rowKey string, playGlow, streamSuggested bool) {
	pal, labels := args.pal, args.labels
	withScope := theme.CaptureScope()
	readReduced := func() bool { return args.reducedFn != nil && args.reducedFn() }
	openFn := func() bool { return args.openSig == nil || args.openSig.Get() }

	hoveredSig := ui.NewSignal(false)
	subsExpandedSig := ui.NewSignal(false)

	stateMemo := ui.NewMemo(func() StepState { return args.readStep().State })
	titleMemo := ui.NewMemo(func() string { return args.readStep().Title })
	durMemo := ui.NewMemo(func() string { return FormatDuration(args.readStep().DurationSec) })
	suggestedMemo := ui.NewMemo(func() bool { return args.readStep().Suggested })
	hasDetailMemo := ui.NewMemo(func() bool { return args.readStep().HasDetail })
	isSelectedMemo := ui.NewMemo(func() bool {
		if args.selectedIDFn == nil {
			return false
		}
		sel := args.selectedIDFn()
		return sel != "" && sel == args.stepID
	})
	badgeMemo := ui.NewMemo(func() string {
		st := args.readStep()
		if st.Note != "" {
			return st.Note
		}
		if st.Suggested && args.isDraftMemo.Get() {
			return labels.read().SuggestedBadge
		}
		if st.AddedByAgent {
			return labels.read().AddedByAgent
		}
		return ""
	})
	allSubsMemo := ui.NewMemoFunc(func() []Substep {
		return args.readStep().Substeps
	}, slices.Equal)
	hasSubstepsMemo := ui.NewMemo(func() bool {
		return !args.isDraftMemo.Get() && len(allSubsMemo.Get()) > 0
	})
	// 所有非 Draft 步骤（含进行中/暂停/失败/已完成/已跳过）的子项执行明细默认全部收起，
	// 仅在用户主动点击该步骤行时以 260ms 临界阻尼弹簧平滑展开查看细节。
	subsVisibleMemo := ui.NewMemo(func() bool {
		return hasSubstepsMemo.Get() && subsExpandedSig.Get()
	})
	isFailedMemo := ui.NewMemo(func() bool {
		return !args.isDraftMemo.Get() && stateMemo.Get() == StepFailed
	})
	errMemo := ui.NewMemo(func() string { return args.readStep().Error })

	// Suggested 34ms/chunk 轻柔流式浮现（停稳立即返回 false 停钟 0 CPU）。
	revealer := newSuggestedRevealer(titleMemo, streamSuggested, readReduced)
	visibleTitleMemo := ui.NewMemo(func() string {
		if args.isDraftMemo.Get() && revealer.streaming() {
			return revealer.shownText()
		}
		return titleMemo.Get()
	})

	// 1.8s Suggested 渐消洗入 / 1.7s AddedByAgent 强调微光（纯 GPU Draw，停稳 0 重绘）。
	glowDur := planHighlightDuration
	if streamSuggested {
		glowDur = planSuggestedWashDuration
	}
	glowSpec := ui.Animation{Duration: glowDur, Ease: ui.Linear, NonMotion: true}
	glowAnim := ui.NewAnimated(float32(0), glowSpec)
	if playGlow {
		glowAnim.Animate(1, glowSpec)
	}

	// 拖拽让位 260ms 临界阻尼弹簧位移（拖拽结束瞬归 0 与数据重排无缝落位，严禁回弹）。
	shiftSpring := ui.Animation{
		Spring:    ui.SpringOptions{Duration: planProgressSpringDur, Bounce: 0},
		NonMotion: true,
	}
	shiftAnim := ui.NewAnimated(float32(0), shiftSpring)
	type shiftSample struct {
		active string
		shift  float32
	}
	if args.ctrl != nil {
		ui.Watch(func() shiftSample {
			return shiftSample{
				active: args.ctrl.activeID.Get(),
				shift:  args.ctrl.shiftOffsetFor(args.stepID, args.indexFn()),
			}
		}, func(next, _ shiftSample) {
			if next.active == "" || readReduced() {
				shiftAnim.Jump(0)
				return
			}
			shiftAnim.Animate(next.shift, shiftSpring)
		})
	}

	isDraggingMe := func() bool {
		return args.ctrl != nil && args.ctrl.activeID.Get() == args.stepID
	}

	var rowEl ui.Element
	row := ui.Column().Key(rowKey).Ref(&rowEl).Style(
		s.Width(s.Fill), s.NoShrink(true), s.Gap(2),
		s.Radius(func() float32 { return pal.Get().RSM }),
		s.BorderWidth(func() float32 {
			if isDraggingMe() {
				return 1
			}
			return 0
		}),
		s.BorderColor(func() s.Color {
			if isDraggingMe() {
				return pal.Get().LineFloat
			}
			return s.Transparent
		}),
		s.Background(func() s.Color {
			if isDraggingMe() {
				return pal.Get().Elevated
			}
			return s.Transparent
		}),
		s.ZIndex(func() int {
			if isDraggingMe() {
				return 10
			}
			return 0
		}),
		ui.LivePose(func() s.Transform {
			if isDraggingMe() {
				return s.Transform{Y: args.ctrl.dragDeltaY.Get()}
			}
			if dy := shiftAnim.Get(); dy > 0.25 || dy < -0.25 {
				return s.Transform{Y: dy}
			}
			return s.Transform{}
		}),
		theme.HoverOf(pal),
	)
	if args.ctrl != nil {
		args.ctrl.registerRow(args.stepID, rowEl)
		ui.OnCleanup(func() { args.ctrl.unregisterRow(args.stepID) })
	}

	needRepaint := false
	if playGlow {
		needRepaint = true
		row.Draw(func(painter *ui.Painter, r ui.Rect) {
			u := glowAnim.Peek()
			if u <= 0.001 || u >= 0.999 {
				return
			}
			cur := pal.Peek()
			washPeak := theme.Lerp(0.11, 0.16, cur.DarkMix)
			if !streamSuggested {
				washPeak = 0.09
			}
			var alpha float32
			if u < 0.14 {
				alpha = u / 0.14
			} else {
				rem := 1 - (u-0.14)/0.86
				alpha = rem * rem
			}
			if alpha > 0.005 {
				painter.Fill(r, cur.Accent.Alpha(washPeak*alpha), cur.RSM)
			}
		})
		ui.Watch(glowAnim.Get, func(_, _ float32) { row.Repaint() })
	}

	// 拖拽投放指示线（纯 GPU DrawOver，0 布局抖动）。
	curDropEdge := 0
	if args.ctrl != nil {
		needRepaint = true
		ui.Watch(func() int {
			return args.ctrl.dropIndicatorEdge(args.stepID, args.indexFn())
		}, func(next, _ int) {
			curDropEdge = next
			row.Repaint()
		})
		row.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			if curDropEdge == 0 || r.W <= 8 {
				return
			}
			accent := pal.Peek().Accent
			lineY := r.Y - 2
			if curDropEdge > 0 {
				lineY = r.Y + r.H + 1
			}
			painter.Fill(ui.Rect{X: r.X + 4, Y: lineY, W: r.W - 8, H: 2}, accent, 1)
			painter.Fill(ui.Rect{X: r.X + 1, Y: lineY - 1.5, W: 5, H: 5}, accent, 2.5)
		})
	}
	if needRepaint {
		theme.RepaintOn(row, pal)
	}

	// 计算本行错峰交叉淡变进度（0 = Draft 手柄，1 = Exec 状态环；相邻行 16ms 瀑布微错峰）。
	localMorphFn := func() float32 {
		raw := args.morphAnim.Get()
		if raw <= 0.001 {
			return 0
		}
		if raw >= 0.999 {
			return 1
		}
		delay := min(float32(0.28), float32(max(0, args.indexFn()))*0.055)
		if raw <= delay {
			return 0
		}
		return min(float32(1), (raw-delay)/(1-delay))
	}

	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })

	row.Children(func() {
		// 回归 Arc Agent Plan 极简无框行：常态纯底零边框，Hover 与选中态仅于单行标题施加极克制中性浅灰底，绝不包蓝框。
		headerWrap := ui.Box().Style(
			s.Width(s.Fill), s.Padding(5, 6),
			s.Radius(func() float32 { return pal.Get().RSM }),
			s.Background(func() s.Color {
				if isDraggingMe() {
					return s.Transparent
				}
				cur := pal.Get()
				if isSelectedMemo.Get() {
					return cur.CardHover.Alpha(theme.Lerp(0.85, 0.90, cur.DarkMix))
				}
				if hoveredSig.Get() {
					return cur.CardHover.Alpha(theme.Lerp(0.55, 0.65, cur.DarkMix))
				}
				return s.Transparent
			}),
			theme.HoverOf(pal),
		)
		headerWrap.OnHover(hoveredSig.Set)
		headerWrap.Children(func() {
			// 底层点击热区：Draft 态点击空白选中看右侧详情；Exec 态点击展开/收起子项明细并同步联动右侧详情。
			buildRowSelectBackdrop(rowKey, args, visibleTitleMemo, allSubsMemo, hasSubstepsMemo, subsExpandedSig)

			// 上层三列主体（Draft 态 PassThrough 允许手柄/标题/删除钮独立交互，Exec 态 IgnoreInput 透传至整行热区）。
			ui.Row().Style(s.Width(s.Fill), s.ZIndex(1), s.Align(s.Start), s.Gap(10)).
				PassThrough(args.isDraftMemo.Get).
				IgnoreInput(func() bool { return !args.isDraftMemo.Get() }).
				Children(func() {
					// 左列 16×16 槽位：手柄 (⋮⋮) ↔ 状态环 180ms 错峰交叉淡变，同槽位零跳动。
					buildMorphedGlyphSlot(rowKey, args, visibleTitleMemo, stateMemo, openFn, readReduced, localMorphFn, hoveredSig, labels)

					// 中列 Grow(1)：Draft 原地编辑/流现 ↔ Exec 标题/扫光 + 底部微标。
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).PassThrough(args.isDraftMemo.Get).Children(func() {
						ui.Show(args.isDraftMemo, func() {
							buildDraftTitleArea(rowKey, args.stepID, pal, titleMemo, revealer, args.ctrl, args.compactFn, labels)
						}, func() {
							withScope(func() {
								buildStepTitleLine(rowKey, pal, titleMemo, stateMemo, args.openSig, args.compactFn, readReduced, labels, args.hooks)
							})
						})
						ui.Show(func() bool { return badgeMemo.Get() != "" }, func() {
							withScope(func() {
								buildAgentAddedBadge(rowKey, pal, badgeMemo, suggestedMemo, args.isDraftMemo, args.hooks)
							})
						})
					})

					// 右列：Draft 详情轻指示 + 悬停/聚焦柔和删除钮 × ↔ Exec 子项计数芯片 + tnum 耗时（无冗余行尾 > 箭头）。
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Shrink(0), s.Padding(1, 0, 0, 0)).
						PassThrough(args.isDraftMemo.Get).Children(func() {
						ui.Show(args.isDraftMemo, func() {
							buildDraftRowTrailingActions(rowKey, args.stepID, pal, visibleTitleMemo, hasDetailMemo, isSelectedMemo, hoveredSig, rowEl, args.ctrl, labels, args.callbacks)
						}, func() {
							ui.Show(hasSubstepsMemo, func() {
								buildStepHistoryChip(rowKey+"-hist-chip", pal, allSubsMemo, subsExpandedSig, hoveredSig, readReduced, labels)
							})
							ui.Show(func() bool { return durMemo.Get() != "" }, func() {
								ui.Text(durMemo).Key(rowKey+"-dur").Style(
									s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
									s.TextColor(faintCol), s.SingleLine(true), s.Shrink(0),
								)
							})
						})
					})
				})
		})

		// 缩进区与步骤标题左缘严格对齐（6px 行内边距 + 16px 图标列 + 10px 间距 = 32px）。
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 6, 0, planGlyphSize+16)).Children(func() {
			springCollapse(rowKey+"-subs", pal, subsVisibleMemo.Get, readReduced, nil, func() {
				buildSubstepsBlock(rowKey, pal, allSubsMemo, stateMemo, readReduced, labels)
			})
			springCollapse(rowKey+"-fail", pal, isFailedMemo.Get, readReduced, nil, func() {
				buildFailedDetailBlock(rowKey, args.stepID, pal, errMemo, labels, args.callbacks)
			})
		})
	})
}

func buildMorphedGlyphSlot(
	rowKey string, args stepRowArgs, titleMemo *ui.Memo[string], stateMemo *ui.Memo[StepState],
	openFn, readReduced func() bool, localMorphFn func() float32, hoveredSig *ui.Signal[bool], labels labelSource,
) {
	showHandle := ui.NewMemo(func() bool { return args.isDraftMemo.Get() || localMorphFn() < 0.98 })
	showGlyph := ui.NewMemo(func() bool { return !args.isDraftMemo.Get() || localMorphFn() > 0.02 })

	ui.Box().Style(s.Width(planGlyphSize), s.Height(planGlyphSize+3), s.Padding(2, 0, 0, 0), s.Shrink(0)).
		PassThrough(args.isDraftMemo.Get).Children(func() {
		ui.Box().Style(s.Width(planGlyphSize), s.Height(planGlyphSize)).PassThrough(args.isDraftMemo.Get).Children(func() {
			ui.Show(showHandle, func() {
				h := buildDraftDragHandle(rowKey, args.stepID, args.pal, titleMemo, args.ctrl, args.isDraftMemo.Get, hoveredSig, labels)
				h.Style(
					s.Position(s.Absolute), s.Top(0), s.Left(0),
					s.Opacity(func() float32 { return max(float32(0), 1-localMorphFn()) }),
				).IgnoreInput(func() bool { return !args.isDraftMemo.Get() })
			})
			ui.Show(showGlyph, func() {
				g := buildStepGlyph(rowKey+"-glyph", args.pal, stateMemo.Get, openFn, readReduced, labels)
				g.Style(
					s.Position(s.Absolute), s.Top(0), s.Left(0),
					s.Opacity(localMorphFn),
				).IgnoreInput(true)
			})
		})
	})
}
