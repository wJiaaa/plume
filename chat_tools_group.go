// chat_tools_group.go 渲染合并工具调用折叠分组、组内思考提示与单条调用行。
package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

// buildToolGroup 对齐旧 Plume ToolGroup.tsx：
// - 支持工作流聚合（连续 explore/files/terminal 及穿插在其中的思考合为一段 Step）；
// - 标题无框按字宽，pending 单调用不显箭头不可点开；展开/收起走 Collapse 过渡；
// - 多调用汇总句支持「思考 N 次」、末尾正在思考时尾部紧跟 LiveThought。
func (a *app) buildToolGroup(c *ui.Context, view *sessionView, groupKey string, members []toolGroupMember, tailLive bool, p palette) {
	if len(members) == 0 {
		return
	}
	cwd := a.currentSessionCWD()
	var calls []*toolCallEntry
	var tailLiveThink *chatMessage
	completedThoughts := 0
	for _, mb := range members {
		if mb.call != nil {
			if isUnclassifiedPendingTool(mb.call) {
				continue
			}
			calls = append(calls, mb.call)
		} else if mb.thinkingMsg != nil {
			if mb.thinkingLive {
				tailLiveThink = mb.thinkingMsg
			} else {
				completedThoughts++
			}
		}
	}
	if len(calls) == 0 {
		if tailLiveThink != nil {
			a.buildThinkingBlock(c, view, tailLiveThink, true, p)
		}
		return
	}

	runningCount, failedCount, stoppedCount, deniedCount := 0, 0, 0, 0
	totalAdded, totalRemoved := 0, 0
	for _, tc := range calls {
		if !tc.done {
			runningCount++
		}
		switch {
		case tc.status == "stopped":
			stoppedCount++
		case tc.status == "denied":
			deniedCount++
		case tc.isRealFailure():
			failedCount++
		}
		totalAdded += tc.diffAdded
		totalRemoved += tc.diffRemoved
	}
	isLive := tailLive || runningCount > 0 || tailLiveThink != nil
	single := len(calls) == 1 && completedThoughts == 0 && tailLiveThink == nil
	expandable := !single || !calls[0].pending || calls[0].done
	open := expandable && view.isGroupOpen(groupKey)
	if single && expandable && calls[0].expanded {
		open = true
	}

	// 只有一次调用时标题说它；跑着的这一段前面挂着推理也还是说它，跑完才收成总的那一句（对齐 ToolGroup.tsx want）。
	m := locales.In(c.Locale())
	showOne := single || (isLive && len(calls) == 1)
	const summaryKey = "summary"
	want := summaryKey
	if showOne {
		want = "call:" + calls[0].id
	}
	reduced := a.reduceMotion(c)
	wrap := ui.Column(c.Key("toolgrp-" + groupKey)).FillWidth()
	// Electron 的 useArrival 只读第一次挂载的状态。给已经可见的组追加调用不能重新触发整组淡入。
	arriving := ui.Local(wrap, "arriving", func() bool { return isLive && !reduced })
	if *arriving {
		animateArrivalFade(c, wrap, plumeDurationSlow, easePlumeOut, reduced)
	}
	// 说单次和说总的之间切换时，每一句至少挂 650ms（useHeldKey 按 key 不按字）：总的那句里数在长不算换句。
	heldKey := plumeHeldKey(c, wrap, "grp-headline", want, 650*time.Millisecond, reduced)
	current := (*toolCallEntry)(nil)
	if heldKey != summaryKey {
		current = calls[len(calls)-1]
		for _, tc := range calls {
			if "call:"+tc.id == heldKey {
				current = tc
			}
		}
	}
	marks := toolMarks{added: totalAdded, removed: totalRemoved}
	switch {
	case failedCount > 0:
		marks.status = "failed"
	case current != nil:
		marks.status = current.status
	case stoppedCount > 0 && stoppedCount == len(calls):
		marks.status = "stopped"
	case deniedCount > 0 && deniedCount == len(calls):
		marks.status = "denied"
	}
	var shownHeadline, swapKey string
	var currentLbl toolCallLabel
	// 汇总说的是这一步：调用都回来了，模型还在接着做，它仍是本轮的末尾；单条调用则跟自己的状态。
	headGlide := tailLive
	if current != nil {
		headGlide = !current.done
		currentLbl = formatToolCallLabelFor(m, current, headGlide, cwd)
		shownHeadline = currentLbl.plainText()
		swapKey = toolSwapKey(current.id, headGlide, currentLbl)
		if headGlide {
			marks = toolMarks{}
		}
	} else {
		thoughtFirst := members[0].thinkingMsg != nil
		shownHeadline = toolGroupHeadlineWithThoughtsFor(m, calls, completedThoughts, thoughtFirst)
		swapKey = summaryKey
	}

	wrap.Children(func() {
		// 标题行：按字宽贴紧、无框无底色，悬停或展开文字深一档（对齐 .tool-group-head）。
		hdr := ui.ButtonBase(c.Key("toolgrp-hdr-"+groupKey)).AlignSelf(ui.Start).MaxWidthPercent(100).MinHeight(26).
			Padding(2, 0).AlignItems(ui.Center).Label(shownHeadline).Disabled(!expandable).DimDisabled(false)
		if expandable {
			hdr.Cursor(ui.CursorPointer)
		}

		baseFg := p.inkMuted
		if (expandable && hdr.Hovered()) || open {
			baseFg = p.ink
		}
		p.hover(hdr).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
				if single {
					iconCol := p.inkFaint
					if calls[0].isRealFailure() {
						iconCol = p.danger
					} else if (expandable && hdr.Hovered()) || open {
						iconCol = baseFg
					}
					ui.Icon(c, toolSemanticIcon(calls[0].name)).Size(13, 13).TextColor(iconCol).Shrink(0)
				}

				var words []ui.Span
				if !headGlide {
					if current != nil {
						words = toolLabelSpans(currentLbl, baseFg, p.ink, p.inkFaint, 13.5)
					} else {
						words = []ui.Span{{Text: shownHeadline, Size: 13.5, Color: baseFg}}
					}
				}
				toolWordsSwap(c, "grp-swap-"+groupKey, swapKey, shownHeadline, headGlide, words,
					toolMarkSpans(m, marks, 13.5, p), 13.5, p, reduced)

				// 末尾若有正在写的思考，在组标题后紧接 LiveThought 提示。
				if tailLiveThink != nil && runningCount == 0 {
					var elapsed time.Duration
					if !tailLiveThink.thinkingStartedAt.IsZero() {
						elapsed = max(time.Duration(0), c.Now().Sub(tailLiveThink.thinkingStartedAt))
						c.After(250 * time.Millisecond)
					}
					word := liveThinkingWord(elapsed)
					ui.Box(c).Size(2, 2).Radius(1).Background(p.inkFaint.Alpha(0.45)).Shrink(0)
					plumeRollText(c, "grp-think-"+groupKey, word, word, 12.5, p.inkFaint, p.ink, true, reduced)
					if elapsed >= time.Second {
						ui.Text(c, formatElapsed(elapsed)).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
					}
				}

				toolChevron(c, "toolgrp-chev-"+groupKey, open, expandable, baseFg, reduced)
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
				view.holdTranscript(c.Now(), shrinking)
				view.setGroupOpen(groupKey, next)
				if single {
					calls[0].expanded = next
				}
			})
		}

		// 展开后才出现带框卡片（.tool-group-card），高度随 Collapse 长出、收回。
		if expandable {
			cardShown = plumeCollapse(c, "toolgrp-body-"+groupKey, open, reduced, func() {
				ui.Box(c).FillWidth().Padding(6, 0, 0, 0).Children(func() {
					card := ui.Column(c.Key("toolgrp-card-"+groupKey)).FillWidth().Radius(p.rCard).
						Border(1, p.line).Clip()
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
							isCall := mb.call != nil && !isUnclassifiedPendingTool(mb.call)
							isThought := mb.call == nil && mb.thinkingMsg != nil
							if isCall || isThought {
								visibleRows++
							}
						}
						plumeRevealRows(c, "toolgrp-rows-"+groupKey, visibleRows, open && isLive, reduced, func() {
							rowIdx := 0
							for _, mb := range members {
								isCall := mb.call != nil && !isUnclassifiedPendingTool(mb.call)
								isThought := mb.call == nil && mb.thinkingMsg != nil
								if !isCall && !isThought {
									continue
								}
								idx := rowIdx
								rowIdx++
								fresh := open && isLive && *rowsAtOpen >= 0 && idx >= *rowsAtOpen
								rowWrap := ui.Column(c.Key(fmt.Sprintf("toolgrp-row-%s-%d", groupKey, idx))).FillWidth()
								if fresh {
									animateArrivalFade(c, rowWrap, plumeDurationSlow, easePlumeOut, reduced)
								}
								rowWrap.Children(func() {
									if isCall {
										a.buildToolCallRow(c, view, groupKey, idx, mb.call, cwd, p)
									} else {
										a.buildInlineGroupThought(c, view, groupKey, idx, mb.thinkingMsg, mb.thinkingLive, p)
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

func (a *app) buildInlineGroupThought(c *ui.Context, view *sessionView, groupKey string, idx int, m *chatMessage, live bool, p palette) {
	box := ui.Box(c.Key(fmt.Sprintf("tthink-%s-%d-%d", groupKey, idx, m.id))).FillWidth().Padding(4, 10)
	if idx > 0 {
		box.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
	}
	box.Children(func() {
		a.buildThinkingBlock(c, view, m, live, p)
	})
}

func (a *app) buildToolCallRow(c *ui.Context, view *sessionView, groupKey string, idx int, tc *toolCallEntry, cwd string, p palette) {
	itemKey := fmt.Sprintf("tcall-%s-%d-%s", groupKey, idx, tc.id)
	live := !tc.done
	// 开跑了、还没结果的才算在跑：参数还在写、排着、等批准的照它自己的图标画，不转圈、不计秒、不提亮（对齐 ToolGroup.tsx running）。
	running := live && !tc.startedAt.IsZero()
	expandable := !tc.pending || tc.done
	m := locales.In(c.Locale())
	lbl := formatToolCallLabelFor(m, tc, live, cwd)

	reduced := a.reduceMotion(c)
	item := ui.Column(c.Key(itemKey)).FillWidth()
	if idx > 0 {
		item.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
	}
	item.Children(func() {
		row := ui.ButtonBase(c.Key(itemKey+"-row")).FillWidth().MinHeight(32).Padding(5, 10).
			AlignItems(ui.Center).Label(lbl.plainText()).Disabled(!expandable).DimDisabled(false)
		p.hover(row)
		if expandable {
			row.Cursor(ui.CursorPointer)
		}
		hovered := expandable && row.Hovered()
		if hovered {
			row.Background(p.cardHover)
		}

		// 对齐 tool-group.css：跑完的行淡一档、对象略深一档；开跑/展开/悬停的行正文色。
		verbCol, subjectCol := p.inkFaint, p.inkMuted
		if running || tc.expanded || hovered {
			verbCol, subjectCol = p.ink, p.ink
		}
		iconCol := p.inkFaint
		if tc.isRealFailure() {
			iconCol = p.danger
		} else if running || tc.expanded || hovered {
			iconCol = p.ink
		}

		row.Children(func() {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				if running {
					drawStatusSpinner(c, 13, p.ink, reduced)
				} else {
					ui.Icon(c, toolSemanticIcon(tc.name)).Size(13, 13).TextColor(iconCol).Shrink(0)
				}

				var marks []ui.Span
				if !live {
					statusMark := tc.status
					if tc.isRealFailure() {
						statusMark = "failed"
					}
					marks = toolMarkSpans(m, toolMarks{status: statusMark, added: tc.diffAdded, removed: tc.diffRemoved}, 13.5, p)
				}
				toolWordsSwap(c, itemKey+"-swap", toolSwapKey("row", live, lbl), lbl.plainText(), live,
					toolLabelSpans(lbl, verbCol, subjectCol, p.inkFaint, 13.5), marks, 13.5, p, reduced)
				if live && a.hasPendingApprovalForCall(tc.id) {
					ui.Text(c, m.ApprovalWaitingTag()).FontSize(12).FontWeight(500).TextColor(p.warning).SingleLine().Shrink(0)
				}

				toolChevron(c, itemKey+"-chev", tc.expanded, expandable, verbCol, reduced)

				// 跑着的那一行行尾数着跑了几秒，靠右（对齐 .tool-row-elapsed）。
				if running && !tc.startedAt.IsZero() {
					ui.Spacer(c)
					elapsed := max(time.Duration(0), c.Now().Sub(tc.startedAt))
					c.After(time.Second - elapsed%time.Second)
					ui.Text(c, formatElapsed(elapsed)).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
			})
		})
		// 详情上一帧露出的高度；OnClick 在这次构建完才跑，读得到下面赋的值。
		var detailShown float32
		if expandable {
			row.OnClick(func() {
				shrinking := float32(0)
				if tc.expanded {
					shrinking = detailShown
				}
				view.holdTranscript(c.Now(), shrinking)
				tc.expanded = !tc.expanded
			})
		}

		if expandable {
			detailShown = plumeCollapse(c, itemKey+"-body", tc.expanded, reduced, func() {
				ui.Box(c).FillWidth().Padding(0, 8, 8, 8).Children(func() {
					a.buildToolCallDetail(c, itemKey, tc, cwd, p)
				})
			})
		}
	})
}
