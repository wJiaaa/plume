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
func (a *app) buildToolGroup(c *ui.Context, view *sessionView, groupKey string, members []toolGroupMember, p palette) {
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
	isLive := runningCount > 0 || tailLiveThink != nil
	single := len(calls) == 1 && completedThoughts == 0 && tailLiveThink == nil
	expandable := !single || !calls[0].pending || calls[0].done
	open := expandable && view.isGroupOpen(groupKey)
	if single && expandable && calls[0].expanded {
		open = true
	}

	// 只有一次调用时标题说它；跑着的这一段前面挂着推理也还是说它，跑完才收成总的那一句（对齐 ToolGroup.tsx want）。
	m := locales.In(c.Locale())
	showOne := single || (isLive && len(calls) == 1)
	var headlinePlain string
	var singleLbl toolCallLabel
	if showOne {
		singleLbl = formatToolCallLabelFor(m, calls[0], !calls[0].done, cwd)
		headlinePlain = singleLbl.plainText()
	} else {
		thoughtFirst := members[0].thinkingMsg != nil
		headlinePlain = toolGroupHeadlineWithThoughtsFor(m, calls, completedThoughts, thoughtFirst)
	}

	reduced := a.reduceMotion(c)
	wrap := ui.Column(c.Key("toolgrp-" + groupKey)).FillWidth()
	if isLive {
		// 一轮还在跑时新出现的工具组淡入（对齐旧 Plume useArrival 的 tool-fade-in，300ms --plume-e-out）；
		// 翻回历史、打开会话时已经在的组原样出现。
		animateArrivalFade(c, wrap, plumeDurationSlow, easePlumeOut, reduced)
	}
	shownHeadline := headlinePlain
	if isLive && !single {
		shownHeadline = plumeHeldKey(c, wrap, "grp-headline", headlinePlain, 650*time.Millisecond, reduced)
	}

	wrap.Children(func() {
		// 标题行：按字宽贴紧、无框无底色，悬停或展开文字深一档（对齐 .tool-group-head）。
		hdr := ui.ButtonBase(c.Key("toolgrp-hdr-"+groupKey)).AlignSelf(ui.Start).MaxWidthPercent(100).MinHeight(26).
			Padding(2, 0).AlignItems(ui.Center).Label(shownHeadline).Disabled(!expandable)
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
					} else if (expandable && hdr.Hovered()) || open || isLive {
						iconCol = baseFg
					}
					ui.Icon(c, toolSemanticIcon(calls[0].name)).Size(13, 13).TextColor(iconCol).Shrink(0)
				}

				if isLive {
					if single {
						plumeGlideText(c, shownHeadline, 13.5, p.inkFaint, p.ink, reduced)
					} else {
						plumeSwapText(c, "grp-swap-"+groupKey, shownHeadline, 13.5, p.inkFaint, p.ink, true, reduced)
					}
				} else if single {
					a.renderToolLabelWords(c, singleLbl, baseFg, p.ink, p.inkFaint, 13.5)
				} else {
					ui.Text(c, shownHeadline).FontSize(13.5).TextColor(baseFg).SingleLine().Shrink(1).MinWidth(0)
				}

				// 末尾若有正在写的思考，在组标题后紧接 LiveThought 提示。
				if tailLiveThink != nil && runningCount == 0 {
					var elapsed time.Duration
					if !tailLiveThink.thinkingStartedAt.IsZero() {
						elapsed = max(time.Duration(0), c.Now().Sub(tailLiveThink.thinkingStartedAt))
						c.After(250 * time.Millisecond)
					}
					word := liveThinkingWord(elapsed)
					ui.Box(c).Size(2, 2).Radius(1).Background(p.inkFaint.Alpha(0.45)).Shrink(0)
					plumeRollText(c, "grp-think-"+groupKey, word, 12.5, p.inkFaint, p.ink, true, reduced)
					if elapsed >= time.Second {
						ui.Text(c, formatElapsed(elapsed)).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
					}
				}

				if !isLive {
					statusMark := ""
					if failedCount > 0 {
						statusMark = "failed"
					} else if single {
						statusMark = calls[0].status
					} else if stoppedCount > 0 && stoppedCount == len(calls) {
						statusMark = "stopped"
					} else if deniedCount > 0 && deniedCount == len(calls) {
						statusMark = "denied"
					}
					a.renderToolMarks(c, statusMark, totalAdded, totalRemoved, p)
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
									animateArrivalFade(c, rowWrap, plumeDurationBase, easePlumeOut, reduced)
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

func (a *app) renderToolLabelWords(c *ui.Context, lbl toolCallLabel, verbCol, subjectCol, noteCol ui.Color, fontSize float32) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		if lbl.verb != "" {
			vt := ui.Text(c, lbl.verb).FontSize(fontSize).TextColor(verbCol).SingleLine()
			if lbl.subject == "" {
				vt.Shrink(1).MinWidth(0)
			} else {
				vt.Shrink(0)
			}
		}
		if lbl.subject != "" {
			ui.Text(c, lbl.subject).FontSize(fontSize).TextColor(subjectCol).SingleLine().Shrink(1).MinWidth(0)
		}
		if lbl.note != "" {
			ui.Text(c, lbl.note).FontSize(fontSize - 0.5).TextColor(noteCol).FontFeatures("tnum").SingleLine().Shrink(0)
		}
	})
}

func (a *app) renderToolMarks(c *ui.Context, status string, added, removed int, p palette) {
	m := locales.In(c.Locale())
	switch status {
	case "failed":
		ui.Text(c, m.ToolStatusFailed()).FontSize(12.5).TextColor(p.danger).SingleLine().Shrink(0)
	case "stopped":
		ui.Text(c, m.ToolStatusStopped()).FontSize(12.5).TextColor(p.inkFaint).SingleLine().Shrink(0)
	case "denied":
		ui.Text(c, m.ToolStatusCanceled()).FontSize(12.5).TextColor(p.inkFaint).SingleLine().Shrink(0)
	}
	diffStat(c, p, added, removed, 12, 4, false, false)
}

func (a *app) buildToolCallRow(c *ui.Context, view *sessionView, groupKey string, idx int, tc *toolCallEntry, cwd string, p palette) {
	itemKey := fmt.Sprintf("tcall-%s-%d-%s", groupKey, idx, tc.id)
	running := !tc.done
	expandable := !tc.pending || tc.done
	m := locales.In(c.Locale())
	lbl := formatToolCallLabelFor(m, tc, running, cwd)

	reduced := a.reduceMotion(c)
	item := ui.Column(c.Key(itemKey)).FillWidth()
	if idx > 0 {
		item.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
	}
	item.Children(func() {
		row := ui.ButtonBase(c.Key(itemKey+"-row")).FillWidth().MinHeight(32).Padding(5, 10).
			AlignItems(ui.Center).Label(lbl.plainText()).Disabled(!expandable)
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

				if running {
					plumeGlideText(c, lbl.plainText(), 13.5, p.inkFaint, p.ink, reduced)
					if a.hasPendingApprovalForCall(tc.id) {
						ui.Text(c, m.ApprovalWaitingTag()).FontSize(12).FontWeight(500).TextColor(p.warning).SingleLine().Shrink(0)
					}
				} else {
					a.renderToolLabelWords(c, lbl, verbCol, subjectCol, p.inkFaint, 13.5)
					statusMark := tc.status
					if tc.isRealFailure() {
						statusMark = "failed"
					}
					a.renderToolMarks(c, statusMark, tc.diffAdded, tc.diffRemoved, p)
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
