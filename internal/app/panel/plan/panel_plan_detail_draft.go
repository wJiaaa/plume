// panel_plan_detail_draft.go 实现统一计划草案态（PhaseDraft/PhaseReviewing）选中节点详情与
// 实时双向编辑视图：标题、完整 Markdown 设计说明、目标文件增删、节点级批注约束与底部快捷动作。
package plan

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type draftStepSnap struct {
	found, reviewing bool
	step             corewf.PlanStep
	index, total     int
	phase            corewf.PlanPhase
	docDir           string
}

func draftSnapEqual(a, b draftStepSnap) bool {
	return a.found == b.found && a.index == b.index && a.total == b.total &&
		a.phase == b.phase && a.reviewing == b.reviewing && a.docDir == b.docDir &&
		a.step.ID == b.step.ID && a.step.Title == b.step.Title &&
		a.step.DetailMarkdown == b.step.DetailMarkdown && a.step.Suggested == b.step.Suggested &&
		a.step.UserEdited == b.step.UserEdited && slices.Equal(a.step.Files, b.step.Files) &&
		slices.Equal(a.step.Comments, b.step.Comments)
}

func (a *view) buildDraftNodeDetail(tabID int, sid, stepID string, planRev func() uint64, scrollSt *ui.ScrollState) {
	c := ui.Current()
	rc := newPlanReactiveColors()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	plans := a.AgentRuntime.Workflow.Plans

	readSnap := func() draftStepSnap {
		_ = planRev()
		if plans == nil {
			return draftStepSnap{}
		}
		st := plans.Get(sid)
		if st == nil || st.Plan == nil {
			return draftStepSnap{}
		}
		up, docDir := st.Plan, ""
		if strings.TrimSpace(up.PlanFile) != "" {
			docDir = filepath.Dir(up.PlanFile)
		}
		for i, step := range up.Steps {
			if step.ID == stepID {
				return draftStepSnap{
					found: true, step: corewf.ClonePlanStep(step), index: i, total: len(up.Steps),
					phase: up.Phase, reviewing: up.Phase == corewf.PhaseReviewing, docDir: docDir,
				}
			}
		}
		return draftStepSnap{total: len(up.Steps), phase: up.Phase, reviewing: up.Phase == corewf.PhaseReviewing, docDir: docDir}
	}

	initSnap := ui.Untrack(readSnap)
	if !initSnap.found {
		kit.PanelPlaceholder(kit.PlaceholderSpec{
			Key: fmt.Sprintf("plan-draft-empty-%d", tabID), Icon: icons.ListTodo,
			IconSize: 26, TitleFunc: locales.PlanDetailNoStepSelected, PadBottom: 20,
		})
		return
	}

	titleSig, detailSig := ui.NewSignal(initSnap.step.Title), ui.NewSignal(initSnap.step.DetailMarkdown)
	fileInputSig, commentInputSig, previewMode := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal(false)
	undoTitle, lastSelfTitle := initSnap.step.Title, initSnap.step.Title
	snapMemo := ui.NewMemoFunc(readSnap, draftSnapEqual)
	isReviewing := func() bool { return snapMemo.Get().reviewing }

	// 双向同步：外部改动实时回填输入框，并避免裁掉用户正在键入的尾随空白（跳过首帧零 OwnedWrites）。
	// 仅在真正外部改动（非本输入框 OnChange 刚刚写出的值）时刷新 undoTitle，保证 Esc 撤销有效。
	firstTitle, firstDetail := true, true
	ui.Watch(func() string { return snapMemo.Get().step.Title }, func(ext, _ string) {
		if firstTitle {
			firstTitle = false
			return
		}
		if ext != lastSelfTitle {
			undoTitle = ext
			lastSelfTitle = ext
		}
		if strings.TrimSpace(titleSig.Peek()) != ext {
			titleSig.Set(ext)
		}
	})
	ui.Watch(func() string { return snapMemo.Get().step.DetailMarkdown }, func(ext, _ string) {
		if firstDetail {
			firstDetail = false
			return
		}
		if strings.TrimSpace(detailSig.Peek()) != ext {
			detailSig.Set(ext)
		}
	})

	keyPrefix := fmt.Sprintf("plan-draft-%d-%s", tabID, stepID)
	canMutate := func() (corewf.PlanStep, bool) {
		sn := snapMemo.Peek()
		return sn.step, !sn.reviewing && plans != nil
	}
	addTargetFile := func() {
		if cur, ok := canMutate(); ok {
			if path := strings.TrimSpace(fileInputSig.Peek()); path != "" {
				plans.UpdateStepDetail(sid, stepID, cur.DetailMarkdown, append(slices.Clone(cur.Files), path), "")
				fileInputSig.Set("")
			}
		}
	}
	removeTargetFile := func(target string) {
		if cur, ok := canMutate(); ok {
			next := make([]string, 0, len(cur.Files))
			for _, f := range cur.Files {
				if f != target {
					next = append(next, f)
				}
			}
			plans.UpdateStepDetail(sid, stepID, cur.DetailMarkdown, next, "")
		}
	}
	addStepComment := func() {
		if cur, ok := canMutate(); ok {
			if note := strings.TrimSpace(commentInputSig.Peek()); note != "" {
				plans.UpdateStepComments(sid, stepID, append(slices.Clone(cur.Comments), note))
				commentInputSig.Set("")
			}
		}
	}
	removeStepComment := func(idx int) {
		if cur, ok := canMutate(); ok && idx >= 0 && idx < len(cur.Comments) {
			plans.UpdateStepComments(sid, stepID, append(slices.Clone(cur.Comments[:idx]), cur.Comments[idx+1:]...))
		}
	}

	filesKeyMemo := ui.NewMemo(func() string {
		sn := snapMemo.Get()
		return fmt.Sprintf("%v\x1f%s", sn.reviewing, strings.Join(sn.step.Files, "\x00"))
	})
	commentsKeyMemo := ui.NewMemo(func() string {
		sn := snapMemo.Get()
		return fmt.Sprintf("%v\x1f%s", sn.reviewing, strings.Join(sn.step.Comments, "\x00"))
	})

	ui.Column().Key(keyPrefix+"-root").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		a.buildPlanDetailScrollBody(keyPrefix+"-scroll", scrollSt, func() {
			// 1. 节点序位、阶段、Suggested 与已编辑徽标
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(6)).Children(func() {
				planPillBadge(keyPrefix+"-pos", func() string {
					sn := snapMemo.Get()
					return msgsFn().PlanDetailStepCounter(sn.index+1, sn.total)
				}, false, planInkBadgeColors)
				planPillBadge(keyPrefix+"-phase", func() string { return planPhaseLabel(snapMemo.Get().phase, msgsFn()) }, true,
					func(cur theme.Palette) planBadgeColors { return planPhaseColors(snapMemo.Get().phase, cur) })
				ui.Show(func() bool { return snapMemo.Get().step.Suggested }, func() {
					planPillBadge(keyPrefix+"-sug", func() string { return msgsFn().PlanNodeSuggestedBadge() }, true, planVioletBadgeColors)
				})
				ui.Show(func() bool { return snapMemo.Get().step.UserEdited }, func() {
					planPillBadge(keyPrefix+"-edited", func() string { return msgsFn().PlanNodeEditedBadge() }, false, planAccentBadgeColors)
				})
			})

			ui.Show(isReviewing, func() {
				ui.Row().Key(keyPrefix+"-rev-hint").Style(
					s.Width(s.Fill), s.Padding(8, 10), s.Gap(7), s.BorderWidth(1), s.Align(s.Center),
					theme.StyleOf(rc.pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RSM), s.Background(cur.Violet.Alpha(theme.Lerp(0.08, 0.14, cur.DarkMix))), s.BorderColor(cur.Violet.Alpha(0.28)))
					}),
				).Children(func() {
					ui.Icon(icons.Sparkles).Style(s.Width(13), s.Height(13), s.TextColor(rc.violet), s.NoShrink(true))
					ui.Text(func() string { return msgsFn().PlanNodeReviewingLockHint() }).Style(s.FontSize(theme.FontCaption), s.TextColor(rc.ink), s.Grow(1), s.MinWidth(0))
				})
			})

			// 2. 节点标题实时双向编辑
			planSectionCard(keyPrefix+"-title-card", func() {
				planSectionHeading(func() string { return msgsFn().PlanNodeTitleLabel() }, "", nil)
				buildDraftInputShell(rc.pal, 7, 10, func() {
					titlePH := func() string { return msgsFn().PlanNodeTitlePlaceholder() }
					ti := ui.TextInputBase(titleSig).Placeholder(titlePH).
						OnChange(func() {
							if plans != nil && !snapMemo.Peek().reviewing {
								lastSelfTitle = strings.TrimSpace(titleSig.Peek())
								plans.RenameStep(sid, stepID, titleSig.Peek())
							}
						}).
						OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEscape {
								if !snapMemo.Peek().reviewing {
									titleSig.Set(undoTitle)
									lastSelfTitle = undoTitle
									if plans != nil {
										plans.RenameStep(sid, stepID, undoTitle)
									}
								}
								return true
							}
							return false
						})
					ti.OnFocus(func(focused bool) {
						if focused {
							undoTitle = snapMemo.Peek().step.Title
							lastSelfTitle = undoTitle
						}
					})
					ti.Key(keyPrefix+"-title-in").Label(titlePH).Disabled(isReviewing).
						Style(s.Width(s.Fill), s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.TextColor(rc.ink), s.PlaceholderColor(rc.inkFaint)).
						ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				})
			})

			// 3. 详细设计说明（编辑 / Markdown 预览切换）
			planSectionCard(keyPrefix+"-detail-card", func() {
				planSectionHeading(func() string { return msgsFn().PlanNodeDesignHeading() }, "", func() {
					ui.Row().Style(
						s.Align(s.Center), s.Gap(2), s.Padding(2, 2), s.BorderWidth(1), s.NoShrink(true),
						theme.StyleOf(rc.pal, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RXS), s.Background(cur.Shell), s.BorderColor(cur.LineSoft))
						}),
					).Children(func() {
						buildPlanNavTab(keyPrefix+"-mode-edit", func() string { return msgsFn().PlanNodeModeEdit() }, func() bool { return !previewMode.Get() }, nil, func() { previewMode.Set(false) })
						buildPlanNavTab(keyPrefix+"-mode-prev", func() string { return msgsFn().PlanNodeModePreview() }, previewMode.Get, nil, func() { previewMode.Set(true) })
					})
				})

				ui.DynamicOn(previewMode.Get, func(isPreview bool) {
					if isPreview {
						ui.DynamicOn(func() bool { return strings.TrimSpace(detailSig.Get()) == "" }, func(empty bool) {
							if empty {
								ui.Text(func() string { return msgsFn().PlanNodeDesignEmpty() }).Style(s.FontSize(theme.FontCaption), s.TextColor(rc.inkFaint), s.Padding(4, 2))
								return
							}
							ui.Box().Style(s.Width(s.Fill), s.Padding(8, 10), s.BorderWidth(1), planShellBorderStyle(rc.pal)).Children(func() {
								a.buildPlanMarkdownBlock(keyPrefix+"-detail-md", detailSig, initSnap.docDir)
							})
						})
						return
					}
					ui.Column().Style(
						s.Width(s.Fill), s.MinHeight(112), s.Padding(8, 10), s.BorderWidth(1),
						theme.StyleOf(rc.pal, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RSM), s.Background(cur.Input), s.BorderColor(cur.Line), s.FocusWithin(s.BorderColor(cur.Accent)), theme.HoverAttr(cur.Animating))
						}),
					).Children(func() {
						designPH := func() string { return msgsFn().PlanNodeDesignPlaceholder() }
						ta := ui.TextAreaBase(detailSig).Lines(5, 14).Placeholder(designPH).
							OnChange(func() {
								if cur, ok := canMutate(); ok {
									plans.UpdateStepDetail(sid, stepID, detailSig.Peek(), cur.Files, "")
								}
							})
						ta.Key(keyPrefix+"-detail-ta").Label(designPH).Disabled(isReviewing).
							Style(s.Width(s.Fill), s.MinHeight(94), s.FontSize(theme.FontSmall), s.LineHeight(1.5), s.TextColor(rc.ink), s.PlaceholderColor(rc.inkFaint)).
							ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
					})
				})
			})

			// 4. 目标文件清单（点击打开 + 实时增删）
			planSectionCard(keyPrefix+"-files-card", func() {
				ui.DynamicOn(filesKeyMemo.Get, func(_ string) {
					sn := ui.Untrack(snapMemo.Get)
					cnt := ""
					if len(sn.step.Files) > 0 {
						cnt = fmt.Sprintf("%d", len(sn.step.Files))
					}
					planSectionHeading(func() string { return msgsFn().PlanNodeFilesHeading() }, cnt, nil)
					if len(sn.step.Files) == 0 {
						ui.Text(func() string { return msgsFn().PlanNodeFilesEmpty() }).Style(s.FontSize(theme.FontCaption), s.TextColor(rc.inkFaint))
					} else {
						ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
							for idx, f := range sn.step.Files {
								fp := f
								var rmFn func()
								if !sn.reviewing {
									rmFn = func() { removeTargetFile(fp) }
								}
								planFileRow(fmt.Sprintf("%s-file-%d", keyPrefix, idx), fp, a.host.OnOpenFile, rmFn)
							}
						})
					}
				})
				a.buildDraftInlineAddRow(keyPrefix+"-file", fileInputSig,
					func() string { return msgsFn().PlanNodeAddFilePlaceholder() },
					func() string { return msgsFn().PlanNodeAddFileButton() },
					icons.Plus, action.ToneOutline, isReviewing, addTargetFile)
			})

			// 5. 节点级批注与约束（实时同步供 Keep planning & Approve plan 消费）
			planSectionCard(keyPrefix+"-comments-card", func() {
				ui.DynamicOn(commentsKeyMemo.Get, func(_ string) {
					sn := ui.Untrack(snapMemo.Get)
					cnt := ""
					if len(sn.step.Comments) > 0 {
						cnt = fmt.Sprintf("%d", len(sn.step.Comments))
					}
					planSectionHeading(func() string { return msgsFn().PlanNodeCommentsHeading() }, cnt, nil)
					if len(sn.step.Comments) == 0 {
						ui.Text(func() string { return msgsFn().PlanNodeCommentsEmpty() }).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(rc.inkFaint))
					} else {
						rmTip := func() string { return msgsFn().PlanNodeRemoveCommentTip() }
						ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
							for idx, cm := range sn.step.Comments {
								cIdx := idx
								ui.Row().Key(fmt.Sprintf("%s-cm-%d", keyPrefix, cIdx)).Style(
									s.Width(s.Fill), s.Padding(6, 8), s.Gap(7), s.BorderWidth(1), s.Align(s.Start), planShellBorderStyle(rc.pal),
								).Children(func() {
									ui.Box().Style(s.Width(18), s.Height(18), s.Radius(9), s.Margin(1, 0, 0, 0), s.Background(rc.accentDim), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
										ui.Text(fmt.Sprintf("%d", cIdx+1)).Style(s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum"), s.TextColor(rc.accent), s.SingleLine(true))
									})
									ui.Text(cm).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(rc.ink), s.Grow(1), s.MinWidth(0))
									if !sn.reviewing {
										action.IconButton(action.IconSpec{
											Key: fmt.Sprintf("%s-cm-rm-%d", keyPrefix, cIdx), Icon: icons.Close, LabelFunc: rmTip, TooltipFunc: rmTip,
											Size: 20, IconSize: 10.5, ShrinkZero: true, OnClick: func() { removeStepComment(cIdx) },
										}).Style(planRadiusXSStyle(rc.pal))
									}
								})
							}
						})
					}
				})
				a.buildDraftInlineAddRow(keyPrefix+"-cm", commentInputSig,
					func() string { return msgsFn().PlanNodeAddCommentPlaceholder() },
					func() string { return msgsFn().PlanNodeAddCommentButton() },
					nil, action.ToneSecondary, isReviewing, addStepComment)
			})
		})

		// 底部固定快捷动作条（仅在 Host 注入回调时呈现，nil 安全降级隐藏）
		if a.host.OnKeepPlanning != nil || a.host.OnApprovePlan != nil {
			ui.Row().Key(keyPrefix+"-footer").Style(
				s.NoShrink(true), s.Width(s.Fill), s.Padding(10, 14), s.Gap(8), s.Align(s.Center), s.Justify(s.End), s.BorderWidth(1, 0, 0, 0),
				s.Background(theme.ColorOf(rc.pal, func(cur theme.Palette) s.Color { return cur.Shell })),
				s.BorderColor(theme.ColorOf(rc.pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
			).Children(func() {
				if a.host.OnKeepPlanning != nil {
					action.Button(action.ButtonSpec{
						Key: keyPrefix + "-keep-planning", Icon: icons.Sparkles,
						LabelFunc: func() string {
							if isReviewing() {
								return msgsFn().PlanDetailReviewingBtn()
							}
							return msgsFn().PlanDetailKeepPlanning()
						},
						Tone: action.ToneSecondary, Size: action.SizeMD, IconSize: 12.5, DisabledFunc: isReviewing, OnClick: a.host.OnKeepPlanning,
					})
				}
				if a.host.OnApprovePlan != nil {
					action.Button(action.ButtonSpec{
						Key: keyPrefix + "-approve-plan", Icon: icons.Check,
						LabelFunc: func() string { return msgsFn().PlanDetailApprovePlan() },
						Tone:      action.TonePrimary, Size: action.SizeMD, IconSize: 12.5, DisabledFunc: isReviewing, OnClick: a.host.OnApprovePlan,
					})
				}
			})
		}
	})
}

func buildDraftInputShell(pal ui.Reader[theme.Palette], padY, padX float32, child func()) {
	ui.Box().Style(
		s.Grow(1), s.MinWidth(0), s.Width(s.Fill), s.Padding(padY, padX), s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RSM), s.Background(cur.Input), s.BorderColor(cur.Line), s.FocusWithin(s.BorderColor(cur.Accent)), theme.HoverAttr(cur.Animating))
		}),
	).Children(child)
}

func (a *view) buildDraftInlineAddRow(
	key string, sig *ui.Signal[string], placeholderFn, btnLabelFn func() string,
	btnIcon *ui.SVG, tone action.ButtonTone, isReviewing func() bool, onSubmit func(),
) {
	rc := newPlanReactiveColors()
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		buildDraftInputShell(rc.pal, 5, 8, func() {
			ti := ui.TextInputBase(sig).Placeholder(placeholderFn).OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter && k.Mods == 0 {
					onSubmit()
					return true
				}
				return false
			})
			ti.Key(key+"-in").Label(placeholderFn).Disabled(isReviewing).
				Style(s.Width(s.Fill), s.FontSize(theme.FontCaption), s.TextColor(rc.ink), s.PlaceholderColor(rc.inkFaint))
		})
		action.Button(action.ButtonSpec{
			Key: key + "-add", Icon: btnIcon, LabelFunc: btnLabelFn, Tone: tone, Size: action.SizeMD, IconSize: 12,
			DisabledFunc: func() bool { return isReviewing() || strings.TrimSpace(sig.Get()) == "" }, OnClick: onSubmit,
		})
	})
}
