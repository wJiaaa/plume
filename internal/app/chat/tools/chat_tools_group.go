// chat_tools_group.go 渲染合并工具调用折叠分组、组内思考提示与单条调用行。
package tools

import (
	"fmt"
	"plume/internal/app/state/kit"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// buildToolGroup 对齐旧 Plume ToolGroup.tsx：
// - 支持工作流聚合（连续 explore/files/terminal 及穿插在其中的思考合为一段 Step）；
// - 标题无框按字宽，pending 单调用不显箭头不可点开；展开/收起走 Collapse 过渡；
// - 多调用汇总句支持「思考 N 次」、末尾正在思考时尾部紧跟 LiveThought。
func (a *view) buildToolGroup(c *ui.Context, view *state.SessionView, groupKey string, members []state.ToolGroupMember, tailLive bool, p theme.Palette) {
	if len(members) == 0 {
		return
	}
	cwd := a.CurrentSessionCWD()
	var calls []*state.ToolCallEntry
	var tailLiveThink *state.ChatMessage
	completedThoughts := 0
	for _, mb := range members {
		if mb.Call != nil {
			if IsUnclassifiedPendingTool(mb.Call) {
				continue
			}
			calls = append(calls, mb.Call)
		} else if mb.ThinkingMsg != nil {
			if mb.ThinkingLive {
				tailLiveThink = mb.ThinkingMsg
			} else {
				completedThoughts++
			}
		}
	}
	if len(calls) == 0 {
		if tailLiveThink != nil {
			a.Bus.BuildThinkingBlock(c, view, tailLiveThink, true, p)
		}
		return
	}

	runningCount, failedCount, stoppedCount, deniedCount := 0, 0, 0, 0
	totalAdded, totalRemoved := 0, 0
	for _, tc := range calls {
		if !tc.Done {
			runningCount++
		}
		switch {
		case tc.Status == "stopped":
			stoppedCount++
		case tc.Status == "denied":
			deniedCount++
		case tc.IsRealFailure():
			failedCount++
		}
		totalAdded += tc.DiffAdded
		totalRemoved += tc.DiffRemoved
	}
	isLive := tailLive || runningCount > 0 || tailLiveThink != nil
	single := len(calls) == 1 && completedThoughts == 0 && tailLiveThink == nil
	expandable := !single || !calls[0].Pending || calls[0].Done
	open := expandable && view.IsGroupOpen(groupKey)
	if single && expandable && calls[0].Expanded {
		open = true
	}

	// 只有一次调用时标题说它；跑着的这一段前面挂着推理也还是说它，跑完才收成总的那一句（对齐 ToolGroup.tsx want）。
	m := locales.In(c.Locale())
	showOne := single || (isLive && len(calls) == 1)
	const summaryKey = "summary"
	want := summaryKey
	if showOne {
		want = "call:" + calls[0].Id
	}
	reduced := a.ReduceMotion(c)
	wrap := ui.Column(c.Key("toolgrp-" + groupKey)).FillWidth()
	// Electron 的 useArrival 只读第一次挂载的状态。给已经可见的组追加调用不能重新触发整组淡入。
	arriving := ui.Local(wrap, "arriving", func() bool { return isLive && !reduced })
	if *arriving {
		anim.AnimateArrivalFade(c, wrap, anim.PlumeDurationSlow, anim.EasePlumeOut, reduced)
	}
	// 说单次和说总的之间切换时，每一句至少挂 650ms（useHeldKey 按 key 不按字）：总的那句里数在长不算换句。
	heldKey := anim.PlumeHeldKey(c, wrap, "grp-headline", want, 650*time.Millisecond, reduced)
	current := (*state.ToolCallEntry)(nil)
	if heldKey != summaryKey {
		current = calls[len(calls)-1]
		for _, tc := range calls {
			if "call:"+tc.Id == heldKey {
				current = tc
			}
		}
	}
	marks := toolMarks{added: totalAdded, removed: totalRemoved}
	switch {
	case failedCount > 0:
		marks.status = "failed"
	case current != nil:
		marks.status = current.Status
	case stoppedCount > 0 && stoppedCount == len(calls):
		marks.status = "stopped"
	case deniedCount > 0 && deniedCount == len(calls):
		marks.status = "denied"
	}
	var shownHeadline, swapKey string
	var currentLbl ToolCallLabel
	// 汇总说的是这一步：调用都回来了，模型还在接着做，它仍是本轮的末尾；单条调用则跟自己的状态。
	headGlide := tailLive
	if current != nil {
		headGlide = !current.Done
		currentLbl = FormatToolCallLabelFor(m, current, headGlide, cwd)
		shownHeadline = currentLbl.plainText()
		swapKey = toolSwapKey(current.Id, headGlide, currentLbl)
		if headGlide {
			marks = toolMarks{}
		}
	} else {
		thoughtFirst := members[0].ThinkingMsg != nil
		shownHeadline = ToolGroupHeadlineWithThoughtsFor(m, calls, completedThoughts, thoughtFirst)
		swapKey = summaryKey
	}

	wrap.Children(func() {
		// 标题行：按字宽贴紧、无框无底色，悬停或展开文字深一档（对齐 .tool-group-head）。
		hdr := ui.ButtonBase(c.Key("toolgrp-hdr-"+groupKey)).AlignSelf(ui.Start).MaxWidthPercent(100).MinHeight(26).
			Padding(2, 0).AlignItems(ui.Center).Label(shownHeadline).Disabled(!expandable).DimDisabled(false)
		if expandable {
			hdr.Cursor(ui.CursorPointer)
		}

		baseFg := p.InkMuted
		if (expandable && hdr.Hovered()) || open {
			baseFg = p.Ink
		}
		p.Hover(hdr).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
				if single {
					iconCol := p.InkFaint
					if calls[0].IsRealFailure() {
						iconCol = p.Danger
					} else if (expandable && hdr.Hovered()) || open {
						iconCol = baseFg
					}
					ui.Icon(c, ToolSemanticIcon(calls[0].Name)).Size(13, 13).TextColor(iconCol).Shrink(0)
				}

				var words []ui.Span
				if !headGlide {
					if current != nil {
						words = toolLabelSpans(currentLbl, baseFg, p.Ink, p.InkFaint, 13.5)
					} else {
						words = []ui.Span{{Text: shownHeadline, Size: 13.5, Color: baseFg}}
					}
				}
				toolWordsSwap(c, "grp-swap-"+groupKey, swapKey, shownHeadline, headGlide, words,
					toolMarkSpans(m, marks, 13.5, p), 13.5, p, reduced)

				// 末尾若有正在写的思考，在组标题后紧接 LiveThought 提示。
				if tailLiveThink != nil && runningCount == 0 {
					var elapsed time.Duration
					if !tailLiveThink.ThinkingStartedAt.IsZero() {
						elapsed = max(time.Duration(0), c.Now().Sub(tailLiveThink.ThinkingStartedAt))
						c.After(250 * time.Millisecond)
					}
					word := kit.LiveThinkingWord(elapsed)
					ui.Box(c).Size(2, 2).Radius(1).Background(p.InkFaint.Alpha(0.45)).Shrink(0)
					anim.PlumeRollText(c, "grp-think-"+groupKey, word, word, 12.5, p.InkFaint, p.Ink, true, reduced)
					if elapsed >= time.Second {
						ui.Text(c, kit.FormatElapsed(elapsed)).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
					}
				}

				anim.ToolChevron(c, "toolgrp-chev-"+groupKey, open, expandable, baseFg, reduced)
			})
		})
		// 卡片上一帧露出的高度；OnClick 在这次构建完才跑，读得到下面赋的值。
		var cardShown float32
		if expandable {
			hdr.OnClick(func() {
				next := !open
				shrinking := float32(0)
				if !next {
					shrinking = cardShown
				}
				view.HoldTranscript(c.Now(), shrinking)
				view.SetGroupOpen(groupKey, next)
				if single {
					calls[0].Expanded = next
				}
			})
		}

		// 展开后才出现带框卡片（.tool-group-card），高度随 Collapse 长出、收回。
		if expandable {
			cardShown = anim.PlumeCollapse(c, "toolgrp-body-"+groupKey, open, reduced, func() {
				ui.Box(c).FillWidth().Padding(6, 0, 0, 0).Children(func() {
					card := ui.Column(c.Key("toolgrp-card-"+groupKey)).FillWidth().Radius(p.RCard).
						Border(1, p.Line).Clip()
					card.Children(func() {
						if single {
							ui.Box(c).FillWidth().Padding(8).Children(func() {
								a.buildToolCallDetail(c, groupKey+"-single", calls[0], cwd, p)
							})
							return
						}
						// 卡片打开时已经有几行：之后在跑的这一轮里新来的行经卡片级双级临界阻尼弹簧平滑露出并淡入
						// （对齐旧 Plume scroll/reveal.ts useRevealRows + .tool-fade-in）。
						rowsAtOpen := ui.Local(card, "rows-at-open", func() int { return -1 })
						visibleRows := 0
						for _, mb := range members {
							isCall := mb.Call != nil && !IsUnclassifiedPendingTool(mb.Call)
							isThought := mb.Call == nil && mb.ThinkingMsg != nil
							if isCall || isThought {
								visibleRows++
							}
						}
						anim.PlumeRevealRows(c, "toolgrp-rows-"+groupKey, visibleRows, open && isLive, reduced, func() {
							rowIdx := 0
							for _, mb := range members {
								isCall := mb.Call != nil && !IsUnclassifiedPendingTool(mb.Call)
								isThought := mb.Call == nil && mb.ThinkingMsg != nil
								if !isCall && !isThought {
									continue
								}
								idx := rowIdx
								rowIdx++
								fresh := open && isLive && *rowsAtOpen >= 0 && idx >= *rowsAtOpen
								rowWrap := ui.Column(c.Key(fmt.Sprintf("toolgrp-row-%s-%d", groupKey, idx))).FillWidth()
								if fresh {
									anim.AnimateArrivalFade(c, rowWrap, anim.PlumeDurationSlow, anim.EasePlumeOut, reduced)
								}
								rowWrap.Children(func() {
									if isCall {
										a.buildToolCallRow(c, view, groupKey, idx, mb.Call, cwd, p)
									} else {
										a.buildInlineGroupThought(c, view, groupKey, idx, mb.ThinkingMsg, mb.ThinkingLive, p)
									}
								})
							}
						})
						if *rowsAtOpen < 0 {
							*rowsAtOpen = visibleRows
						}
					})
				})
			})
		}
	})
}

func (a *view) buildInlineGroupThought(c *ui.Context, view *state.SessionView, groupKey string, idx int, m *state.ChatMessage, live bool, p theme.Palette) {
	box := ui.Box(c.Key(fmt.Sprintf("tthink-%s-%d-%d", groupKey, idx, m.Id))).FillWidth().Padding(4, 10)
	if idx > 0 {
		box.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	box.Children(func() {
		a.Bus.BuildThinkingBlock(c, view, m, live, p)
	})
}

func (a *view) buildToolCallRow(c *ui.Context, view *state.SessionView, groupKey string, idx int, tc *state.ToolCallEntry, cwd string, p theme.Palette) {
	itemKey := fmt.Sprintf("tcall-%s-%d-%s", groupKey, idx, tc.Id)
	live := !tc.Done
	bgLiveJobID := ""
	if tc.Done && a.AgentRuntime.BgJobs != nil && (tc.Name == "bash" || tc.Name == "monitor") {
		if snap, ok := a.AgentRuntime.BgJobs.JobByToolCall(view.Id, tc.Id); ok && (snap.Status == bgjobs.StatusRunning || snap.Status == bgjobs.StatusStopping) {
			live = true
			bgLiveJobID = snap.ID
		}
	}
	// 开跑了、还没结果的才算在跑：参数还在写、排着、等批准的照它自己的图标画，不转圈、不计秒、不提亮（对齐 ToolGroup.tsx running）。
	running := live && (!tc.StartedAt.IsZero() || bgLiveJobID != "")
	expandable := !tc.Pending || tc.Done
	m := locales.In(c.Locale())
	lbl := FormatToolCallLabelFor(m, tc, live, cwd)

	reduced := a.ReduceMotion(c)
	item := ui.Column(c.Key(itemKey)).FillWidth()
	if idx > 0 {
		item.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	item.Children(func() {
		row := ui.ButtonBase(c.Key(itemKey+"-row")).FillWidth().MinHeight(32).Padding(5, 10).
			AlignItems(ui.Center).Label(lbl.plainText()).Disabled(!expandable).DimDisabled(false)
		p.Hover(row)
		if expandable {
			row.Cursor(ui.CursorPointer)
		}
		hovered := expandable && row.Hovered()
		if hovered {
			row.Background(p.CardHover)
		}

		// 对齐 tool-group.css：跑完的行淡一档、对象略深一档；开跑/展开/悬停的行正文色。
		verbCol, subjectCol := p.InkFaint, p.InkMuted
		if running || tc.Expanded || hovered {
			verbCol, subjectCol = p.Ink, p.Ink
		}
		iconCol := p.InkFaint
		if tc.IsRealFailure() {
			iconCol = p.Danger
		} else if running || tc.Expanded || hovered {
			iconCol = p.Ink
		}

		row.Children(func() {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				if running {
					anim.DrawStatusSpinner(c, 13, p.Ink, reduced)
				} else {
					ui.Icon(c, ToolSemanticIcon(tc.Name)).Size(13, 13).TextColor(iconCol).Shrink(0)
				}

				var marks []ui.Span
				if !live {
					statusMark := tc.Status
					if tc.IsRealFailure() {
						statusMark = "failed"
					}
					marks = toolMarkSpans(m, toolMarks{status: statusMark, added: tc.DiffAdded, removed: tc.DiffRemoved}, 13.5, p)
				}
				toolWordsSwap(c, itemKey+"-swap", toolSwapKey("row", live, lbl), lbl.plainText(), live,
					toolLabelSpans(lbl, verbCol, subjectCol, p.InkFaint, 13.5), marks, 13.5, p, reduced)
				if live && a.hasPendingApprovalForCall(tc.Id) {
					ui.Text(c, m.ApprovalWaitingTag()).FontSize(12).FontWeight(500).TextColor(p.Warning).SingleLine().Shrink(0)
				}

				anim.ToolChevron(c, itemKey+"-chev", tc.Expanded, expandable, verbCol, reduced)

				// 跑着的那一行行尾数着跑了几秒，靠右（对齐 .tool-row-elapsed）。
				if running && !tc.StartedAt.IsZero() {
					ui.Spacer(c)
					elapsed := max(time.Duration(0), c.Now().Sub(tc.StartedAt))
					c.After(time.Second - elapsed%time.Second)
					ui.Text(c, kit.FormatElapsed(elapsed)).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
			})
		})
		// 详情上一帧露出的高度；OnClick 在这次构建完才跑，读得到下面赋的值。
		var detailShown float32
		if expandable {
			row.OnClick(func() {
				if bgLiveJobID != "" && a.Bus.OpenTasksPanel != nil {
					a.Bus.OpenTasksPanel(c, bgLiveJobID)
					return
				}
				shrinking := float32(0)
				if tc.Expanded {
					shrinking = detailShown
				}
				view.HoldTranscript(c.Now(), shrinking)
				tc.Expanded = !tc.Expanded
			})
		}

		if expandable {
			detailShown = anim.PlumeCollapse(c, itemKey+"-body", tc.Expanded, reduced, func() {
				ui.Box(c).FillWidth().Padding(0, 8, 8, 8).Children(func() {
					a.buildToolCallDetail(c, itemKey, tc, cwd, p)
				})
			})
		}
	})
}
