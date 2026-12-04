// chat_tools_group.go 渲染合并工具调用折叠分组、组内思考提示与单条调用行。
package tools

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// buildToolGroup 对齐旧 Plume ToolGroup.tsx：
// - 支持工作流聚合（连续 explore/files/terminal 及穿插在其中的思考合为一段 Step）；
// - 标题无框按字宽，pending 单调用不显箭头不可点开；展开/收起走 Collapse 过渡；
// - 多调用汇总句支持「思考 N 次」、末尾正在思考时尾部紧跟 LiveThought；
// - 单条已返回但仍在后台运行的 bash/monitor 同样叠加运行态徽标/摘要与任务面板跳转入口。
func (a *view) buildToolGroup(c *ui.Context, view *state.SessionView, groupKey string, members []state.ToolGroupMember, tailLive bool, p theme.Palette) {
	if len(members) == 0 {
		return
	}
	cwd := a.CurrentSessionCWD()
	var calls []*state.ToolCallEntry
	var tailLiveThink *state.ChatMessage
	completedThoughts := 0
	for _, mb := range members {
		if mb.Call != nil && !IsUnclassifiedPendingTool(mb.Call) {
			calls = append(calls, mb.Call)
		} else if mb.Call == nil && mb.ThinkingMsg != nil {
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

	runningCount, failedCount, stoppedCount, deniedCount, totalAdded, totalRemoved := 0, 0, 0, 0, 0, 0
	for _, tc := range calls {
		if !tc.Done {
			runningCount++
		}
		if tc.Status == "stopped" {
			stoppedCount++
		} else if tc.Status == "denied" {
			deniedCount++
		} else if tc.IsRealFailure() {
			failedCount++
		}
		totalAdded += tc.DiffAdded
		totalRemoved += tc.DiffRemoved
	}
	single := len(calls) == 1 && completedThoughts == 0 && tailLiveThink == nil
	singleBgJob, singleBgLive := bgjobs.JobSnapshot{}, false
	if single {
		singleBgJob, singleBgLive = a.activeBgJobForCall(view.Id, calls[0])
	}
	isLive := tailLive || runningCount > 0 || tailLiveThink != nil || singleBgLive
	expandable := !single || !calls[0].Pending || calls[0].Done
	open := expandable && (view.IsGroupOpen(groupKey) || (single && calls[0].Expanded))
	m, reduced := locales.In(c.Locale()), a.ReduceMotion(c)
	const summaryKey = "summary"
	want := summaryKey
	if single || (isLive && len(calls) == 1) {
		want = "call:" + calls[0].Id
	}
	wrap := ui.Column(c.Key("toolgrp-" + groupKey)).FillWidth()
	if arriving := ui.Local(wrap, "arriving", func() bool { return isLive && !reduced }); *arriving {
		anim.AnimateArrivalFade(c, wrap, anim.PlumeDurationSlow, anim.EasePlumeOut, reduced)
	}
	// 说单次和说总的之间切换时，每一句至少挂 650ms（useHeldKey 按 key 不按字）：总的那句里数在长不算换句。
	heldKey := anim.PlumeHeldKey(c, wrap, "grp-headline", want, 650*time.Millisecond, reduced)
	var current *state.ToolCallEntry
	if heldKey != summaryKey {
		current = calls[len(calls)-1]
		for _, tc := range calls {
			if "call:"+tc.Id == heldKey {
				current = tc
			}
		}
	}
	marks := toolMarks{added: totalAdded, removed: totalRemoved}
	if failedCount > 0 {
		marks.status = "failed"
	} else if current != nil {
		marks.status = current.Status
	} else if stoppedCount > 0 && stoppedCount == len(calls) {
		marks.status = "stopped"
	} else if deniedCount > 0 && deniedCount == len(calls) {
		marks.status = "denied"
	}
	var shownHeadline, swapKey string
	var currentLbl ToolCallLabel
	// 汇总说的是这一步：调用都回来了，模型还在接着做，它仍是本轮的末尾；单条调用则跟自己的状态。
	headGlide := tailLive
	if current != nil {
		headGlide = !current.Done || (single && singleBgLive)
		currentLbl = FormatToolCallLabelFor(m, current, headGlide, cwd)
		shownHeadline = currentLbl.plainText()
		swapKey = toolSwapKey(current.Id, headGlide, currentLbl)
		if headGlide {
			marks = toolMarks{}
		}
	} else {
		shownHeadline = ToolGroupHeadlineWithThoughtsFor(m, calls, completedThoughts, members[0].ThinkingMsg != nil)
		swapKey = summaryKey
	}

	wrap.Children(func() {
		var hdr ui.Element
		renderHead := func() {
			hdr = ui.ButtonBase(c.Key("toolgrp-hdr-"+groupKey)).AlignSelf(ui.Start).MaxWidthPercent(100).MinHeight(26).
				Padding(2, 0).AlignItems(ui.Center).Label(shownHeadline).Disabled(!expandable).DimDisabled(false)
			if expandable {
				hdr.Cursor(ui.CursorPointer).Expanded(open)
			}
			baseFg := p.InkMuted
			if (expandable && hdr.Hovered()) || open || singleBgLive {
				baseFg = p.Ink
			}
			p.Hover(hdr).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
					if single {
						if singleBgLive {
							anim.DrawStatusSpinner(c, 13, p.Ink, reduced)
						} else {
							iconCol := p.InkFaint
							if calls[0].IsRealFailure() {
								iconCol = p.Danger
							} else if (expandable && hdr.Hovered()) || open {
								iconCol = baseFg
							}
							ui.Icon(c, ToolSemanticIcon(calls[0].Name)).Size(13, 13).TextColor(iconCol).Shrink(0)
						}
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
					if tailLiveThink != nil && runningCount == 0 {
						a.buildTailLiveThought(c, groupKey, tailLiveThink, p, reduced)
					}
					anim.ToolChevron(c, "toolgrp-chev-"+groupKey, open, expandable, baseFg, reduced)
				})
			})
		}
		if singleBgLive {
			ui.Row(c.Key("toolgrp-bgrow-" + groupKey)).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				renderHead()
				a.buildSingleBgJobBadge(c, groupKey, singleBgJob, calls[0].StartedAt, p)
			})
		} else {
			renderHead()
		}

		if expandable {
			var cardShown float32
			hdr.OnClick(func() {
				next, shrinking := !open, float32(0)
				if !next {
					shrinking = cardShown
				}
				view.HoldTranscript(c.Now(), shrinking)
				view.SetGroupOpen(groupKey, next)
				if single {
					calls[0].Expanded = next
				}
			})
			cardShown = anim.PlumeCollapse(c, "toolgrp-body-"+groupKey, open, reduced, func() {
				ui.Box(c).FillWidth().Padding(6, 0, 0, 0).Children(func() {
					card := ui.Column(c.Key("toolgrp-card-"+groupKey)).FillWidth().Radius(p.RCard).Border(1, p.Line).Clip()
					card.Children(func() {
						if single {
							ui.Box(c).FillWidth().Padding(8).Children(func() { a.buildToolCallDetail(c, groupKey+"-single", calls[0], cwd, p) })
							return
						}
						a.buildToolGroupRows(c, view, card, groupKey, members, open && isLive, cwd, p, reduced)
					})
				})
			})
		}
	})
}

func (a *view) buildTailLiveThought(c *ui.Context, groupKey string, liveThink *state.ChatMessage, p theme.Palette, reduced bool) {
	var elapsed time.Duration
	if !liveThink.ThinkingStartedAt.IsZero() {
		elapsed = max(time.Duration(0), c.Now().Sub(liveThink.ThinkingStartedAt))
		c.After(250 * time.Millisecond)
	}
	word := kit.LiveThinkingWord(elapsed)
	ui.Box(c).Size(2, 2).Radius(1).Background(p.InkFaint.Alpha(0.45)).Shrink(0)
	anim.PlumeRollText(c, "grp-think-"+groupKey, word, word, 12.5, p.InkFaint, p.Ink, true, reduced)
	if elapsed >= time.Second {
		ui.Text(c, kit.FormatElapsed(elapsed)).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
	}
}

func (a *view) buildToolGroupRows(c *ui.Context, view *state.SessionView, card ui.Element, groupKey string, members []state.ToolGroupMember, revealLive bool, cwd string, p theme.Palette, reduced bool) {
	rowsAtOpen := ui.Local(card, "rows-at-open", func() int { return -1 })
	visible := make([]state.ToolGroupMember, 0, len(members))
	for _, mb := range members {
		if (mb.Call != nil && !IsUnclassifiedPendingTool(mb.Call)) || (mb.Call == nil && mb.ThinkingMsg != nil) {
			visible = append(visible, mb)
		}
	}
	anim.PlumeRevealRows(c, "toolgrp-rows-"+groupKey, len(visible), revealLive, reduced, func() {
		for idx, mb := range visible {
			rowWrap := ui.Column(c.Key(fmt.Sprintf("toolgrp-row-%s-%d", groupKey, idx))).FillWidth()
			if revealLive && *rowsAtOpen >= 0 && idx >= *rowsAtOpen {
				anim.AnimateArrivalFade(c, rowWrap, anim.PlumeDurationSlow, anim.EasePlumeOut, reduced)
			}
			rowWrap.Children(func() {
				if mb.Call != nil {
					a.buildToolCallRow(c, view, groupKey, idx, mb.Call, cwd, p)
				} else {
					a.buildInlineGroupThought(c, view, groupKey, idx, mb.ThinkingMsg, mb.ThinkingLive, p)
				}
			})
		}
	})
	if *rowsAtOpen < 0 {
		*rowsAtOpen = len(visible)
	}
}

func (a *view) buildInlineGroupThought(c *ui.Context, view *state.SessionView, groupKey string, idx int, m *state.ChatMessage, live bool, p theme.Palette) {
	box := ui.Box(c.Key(fmt.Sprintf("tthink-%s-%d-%d", groupKey, idx, m.Id))).FillWidth().Padding(4, 10)
	if idx > 0 {
		box.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	box.Children(func() { a.Bus.BuildThinkingBlock(c, view, m, live, p) })
}

func (a *view) activeBgJobForCall(sessionID string, tc *state.ToolCallEntry) (bgjobs.JobSnapshot, bool) {
	if tc == nil || !tc.Done || a.AgentRuntime.BgJobs == nil || (tc.Name != "bash" && tc.Name != "monitor") {
		return bgjobs.JobSnapshot{}, false
	}
	snap, ok := a.AgentRuntime.BgJobs.JobByToolCall(sessionID, tc.Id)
	if !ok || (snap.Status != bgjobs.StatusRunning && snap.Status != bgjobs.StatusStopping) {
		return bgjobs.JobSnapshot{}, false
	}
	return snap, true
}

func (a *view) buildSingleBgJobBadge(c *ui.Context, groupKey string, snap bgjobs.JobSnapshot, fallbackStart time.Time, p theme.Palette) {
	label, fg, bg := "后台运行中", p.Accent, p.AccentDim
	if snap.Status == bgjobs.StatusStopping {
		label, fg, bg = "正在停止", p.Warning, p.Warning.Alpha(0.14)
	}
	if sum := strings.TrimSpace(snap.Description); sum != "" {
		label += " · " + sum
	} else if snap.PID > 0 {
		label += fmt.Sprintf(" · PID %d", snap.PID)
	}
	startAt := snap.StartedAt
	if startAt.IsZero() {
		startAt = fallbackStart
	}
	elapsedText := ""
	if !startAt.IsZero() {
		elapsed := max(time.Duration(0), c.Now().Sub(startAt))
		c.After(time.Second - elapsed%time.Second)
		elapsedText = kit.FormatElapsed(elapsed)
	}
	btn := ui.ButtonBase(c.Key("toolgrp-bgbadge-"+groupKey)).Height(20).Padding(0, 7).Radius(p.RSM).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(label)
	if btn.Hovered() {
		bg = bg.Alpha(0.85)
	}
	p.Hover(btn.Background(bg)).Children(func() {
		ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
			if elapsedText != "" {
				ui.Text(c, elapsedText).FontSize(11).FontFeatures("tnum").TextColor(fg.Alpha(0.85)).SingleLine()
			}
		})
	})
	btn.OnClick(func() {
		if a.Bus.OpenTasksPanel != nil {
			a.Bus.OpenTasksPanel(c, snap.ID)
		}
	})
}

func (a *view) buildToolCallRow(c *ui.Context, view *state.SessionView, groupKey string, idx int, tc *state.ToolCallEntry, cwd string, p theme.Palette) {
	itemKey := fmt.Sprintf("tcall-%s-%d-%s", groupKey, idx, tc.Id)
	live := !tc.Done
	bgLiveJobID := ""
	if snap, ok := a.activeBgJobForCall(view.Id, tc); ok {
		live, bgLiveJobID = true, snap.ID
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
			row.Cursor(ui.CursorPointer).Expanded(tc.Expanded)
		}
		hovered := expandable && row.Hovered()
		if hovered {
			row.Background(p.CardHover)
		}
		// 对齐 tool-group.css：跑完的行淡一档、对象略深一档；开跑/展开/悬停的行正文色。
		verbCol, subjectCol, iconCol := p.InkFaint, p.InkMuted, p.InkFaint
		if running || tc.Expanded || hovered {
			verbCol, subjectCol, iconCol = p.Ink, p.Ink, p.Ink
		}
		if tc.IsRealFailure() {
			iconCol = p.Danger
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
				if running && !tc.StartedAt.IsZero() {
					ui.Spacer(c)
					elapsed := max(time.Duration(0), c.Now().Sub(tc.StartedAt))
					c.After(time.Second - elapsed%time.Second)
					ui.Text(c, kit.FormatElapsed(elapsed)).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
			})
		})
		if expandable {
			var detailShown float32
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
			detailShown = anim.PlumeCollapse(c, itemKey+"-body", tc.Expanded, reduced, func() {
				ui.Box(c).FillWidth().Padding(0, 8, 8, 8).Children(func() {
					a.buildToolCallDetail(c, itemKey, tc, cwd, p)
				})
			})
		}
	})
}
