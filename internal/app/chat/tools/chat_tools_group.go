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
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildToolGroupFor 对齐旧 Plume ToolGroup.tsx，按目标 ChatPane 隔离所有控件 key 与会话 CWD：
// - 支持工作流聚合（连续 explore/files/terminal 及穿插在其中的思考合为一段 Step）；
// - 标题无框按字宽，pending 单调用不显箭头不可点开；展开/收起走 Collapse 过渡；
// - 多调用汇总句支持「思考 N 次」、末尾正在思考时尾部紧跟 LiveThought；
// - 单条已返回但仍在后台运行的 bash/monitor 同样叠加运行态徽标/摘要与任务面板跳转入口。
func (a *view) buildToolGroupFor(c *ui.Context, view *state.SessionView, cp *state.ChatPane, groupKey string, members []state.ToolGroupMember, tailLive bool, p theme.Palette) {
	if len(members) == 0 {
		return
	}
	sid := ""
	if view != nil && view.Id != "" {
		sid = view.Id
	} else {
		sid = paneSessionID(a.App, cp)
	}
	cwd := a.SessionCWD(sid)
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
		if tailLiveThink != nil && a.host.BuildThinkingBlock != nil {
			prev := a.Overlays.RenderPane
			a.Overlays.RenderPane = cp
			a.host.BuildThinkingBlock(c, view, tailLiveThink, true, p)
			a.Overlays.RenderPane = prev
		}
		return
	}

	runningCount, failedCount, stoppedCount, deniedCount, totalAdded, totalRemoved := 0, 0, 0, 0, 0, 0
	for _, tc := range calls {
		if !tc.Done {
			runningCount++
		}
		st := a.effectiveToolCallStatus(sid, tc)
		if st == "stopped" {
			stoppedCount++
		} else if st == "denied" {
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
	expandable := (!single || !calls[0].Pending || calls[0].Done) && !(single && calls[0].Name == "yield")
	open := expandable && (view.IsGroupOpen(groupKey) || (single && calls[0].Expanded))
	m, reduced := locales.In(c.Locale()), a.ReduceMotion(c)
	const summaryKey = "summary"
	want := summaryKey
	if single || (isLive && len(calls) == 1) {
		want = "call:" + calls[0].Id
	}
	wrap := ui.Column(paneKey(cp, c, "toolgrp-"+groupKey)).FillWidth()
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
	if current != nil {
		if current.IsRealFailure() {
			marks.status = "failed"
		} else {
			marks.status = a.effectiveToolCallStatus(sid, current)
		}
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
			hdr = ui.ButtonBase(paneKey(cp, c, "toolgrp-hdr-"+groupKey)).AlignSelf(ui.Start).MaxWidthPercent(100).MinHeight(26).
				Padding(3, 10, 3, 9).Radius(p.RPill).AlignItems(ui.Center).Label(shownHeadline).Disabled(!expandable).DimDisabled(false)
			if expandable {
				hdr.Cursor(ui.CursorPointer).Expanded(open)
			}
			hovered := expandable && hdr.Hovered()
			baseFg := p.InkMuted
			chipBg := p.Ink.Alpha(theme.Lerp(0.04, 0.06, p.DarkMix))
			chipBorder := ui.Transparent
			if open {
				chipBg = p.Ink.Alpha(theme.Lerp(0.065, 0.095, p.DarkMix))
				chipBorder = p.LineSoft.Alpha(0.75)
				baseFg = p.Ink
			} else if hovered || singleBgLive {
				chipBg = p.Ink.Alpha(theme.Lerp(0.075, 0.10, p.DarkMix))
				baseFg = p.Ink
			}
			p.Hover(hdr.Background(chipBg).Border(1, chipBorder))
			if expandable {
				theme.ApplyPressMotion(hdr, hdr.Pressed(), reduced)
			}
			badges := CollectGroupBrandBadges(calls, 4)
			webSources := 0
			for _, tc := range calls {
				if tc.Name == "web_search" || tc.Name == "web_fetch" {
					webSources = countDistinctWebSources(calls)
					break
				}
			}
			ringBg := chipBg.Over(p.Shell)
			hdr.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
					activeSpin := singleBgLive || (runningCount > 0 && (!single || !calls[0].StartedAt.IsZero()))
					switch {
					case activeSpin:
						anim.DrawStatusSpinner(c, 12.5, p.Icon, reduced)
					case failedCount > 0 && failedCount == len(calls):
						ui.Icon(c, icons.CircleAlert).Size(13.5, 13.5).TextColor(p.Danger).Shrink(0)
					case len(badges) == 1:
						renderColoredBadge(c, badges[0], 14, p.DarkMix)
					default:
						// 多品牌聚合时，左端展示语义动作图标、文案后紧跟彩色官方品牌聚合簇，避免首图标与聚合簇重复。
						ui.Icon(c, ToolSemanticIcon(calls[0].Name)).Size(13.5, 13.5).TextColor(p.Icon).Shrink(0)
					}
					var words []ui.Span
					if !headGlide {
						if current != nil {
							words = toolLabelSpans(currentLbl, baseFg, p.Ink, p.InkFaint, 12.5)
						} else {
							words = []ui.Span{{Text: shownHeadline, Size: 12.5, Color: baseFg}}
						}
					}
					toolWordsSwap(c, paneScopedKey(cp, "grp-swap-"+groupKey), swapKey, shownHeadline, headGlide, words,
						toolMarkSpans(m, marks, 12.5, p), 12.5, p, reduced)
					if !headGlide && len(badges) > 1 {
						renderBrandBadgeCluster(c, badges, ringBg, p.DarkMix)
					}
					if !headGlide && webSources > 0 {
						srcText := fmt.Sprintf("%d 个来源", webSources)
						if strings.HasPrefix(strings.ToLower(string(c.Locale())), "en") {
							srcText = fmt.Sprintf("%d sources", webSources)
						}
						ui.Text(c, srcText).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
					}
					if tailLiveThink != nil && runningCount == 0 {
						a.buildTailLiveThought(c, cp, groupKey, tailLiveThink, p, reduced)
					}
				})
			})
		}
		if singleBgLive {
			ui.Row(paneKey(cp, c, "toolgrp-bgrow-"+groupKey)).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				renderHead()
				a.buildSingleBgJobBadge(c, cp, groupKey, singleBgJob, calls[0].StartedAt, p)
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
				a.HoldTranscriptFor(cp, view, c.Now(), shrinking)
				view.SetGroupOpen(groupKey, next)
				if single {
					calls[0].Expanded = next
				}
			})
			cardShown = anim.PlumeCollapse(c, paneScopedKey(cp, "toolgrp-body-"+groupKey), open, reduced, func() {
				ui.Box(c).FillWidth().Padding(6, 0, 0, 0).Children(func() {
					// 对齐 Arc 截图 2：轻盈扁平展开列表（无厚重外框、透明底与页面自然融合）。
					card := ui.Column(paneKey(cp, c, "toolgrp-card-"+groupKey)).FillWidth().Gap(2)
					card.Children(func() {
						if single {
							ui.Box(c).FillWidth().Padding(4, 2).Children(func() { a.buildToolCallDetail(c, sid, paneScopedKey(cp, groupKey+"-single"), calls[0], cwd, p) })
							return
						}
						a.buildToolGroupRows(c, view, cp, card, groupKey, members, open && isLive, cwd, p, reduced)
					})
				})
			})
		}
	})
}

func (a *view) buildTailLiveThought(c *ui.Context, cp *state.ChatPane, groupKey string, liveThink *state.ChatMessage, p theme.Palette, reduced bool) {
	var elapsed time.Duration
	if !liveThink.ThinkingStartedAt.IsZero() {
		elapsed = max(time.Duration(0), c.Now().Sub(liveThink.ThinkingStartedAt))
		c.After(250 * time.Millisecond)
	}
	word := kit.LiveThinkingWord(elapsed)
	ui.Box(c).Size(2, 2).Radius(1).Background(p.InkFaint.Alpha(0.45)).Shrink(0)
	anim.PlumeRollText(c, paneScopedKey(cp, "grp-think-"+groupKey), word, word, 12.5, p.InkFaint, p.Ink, true, reduced)
	if elapsed >= time.Second {
		ui.Text(c, kit.FormatElapsed(elapsed)).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
	}
}

func (a *view) buildToolGroupRows(c *ui.Context, view *state.SessionView, cp *state.ChatPane, card ui.Element, groupKey string, members []state.ToolGroupMember, revealLive bool, cwd string, p theme.Palette, reduced bool) {
	rowsAtOpen := ui.Local(card, "rows-at-open", func() int { return -1 })
	visible := make([]state.ToolGroupMember, 0, len(members))
	for _, mb := range members {
		if (mb.Call != nil && !IsUnclassifiedPendingTool(mb.Call)) || (mb.Call == nil && mb.ThinkingMsg != nil) {
			visible = append(visible, mb)
		}
	}
	anim.PlumeRevealRows(c, paneScopedKey(cp, "toolgrp-rows-"+groupKey), len(visible), revealLive, reduced, func() {
		for idx, mb := range visible {
			rowWrap := ui.Column(paneKey(cp, c, fmt.Sprintf("toolgrp-row-%s-%d", groupKey, idx))).FillWidth()
			if revealLive && *rowsAtOpen >= 0 && idx >= *rowsAtOpen {
				anim.AnimateArrivalFade(c, rowWrap, anim.PlumeDurationSlow, anim.EasePlumeOut, reduced)
			} else {
				anim.AnimateArcStaggerItem(c, rowWrap, idx, reduced)
			}
			rowWrap.Children(func() {
				if mb.Call != nil {
					a.buildToolCallRow(c, view, cp, groupKey, idx, mb.Call, cwd, p)
				} else {
					a.buildInlineGroupThought(c, view, cp, groupKey, idx, mb.ThinkingMsg, mb.ThinkingLive, p)
				}
			})
		}
	})
	if *rowsAtOpen < 0 {
		*rowsAtOpen = len(visible)
	}
}

func (a *view) buildInlineGroupThought(c *ui.Context, view *state.SessionView, cp *state.ChatPane, groupKey string, idx int, m *state.ChatMessage, live bool, p theme.Palette) {
	box := ui.Box(paneKey(cp, c, fmt.Sprintf("tthink-%s-%d-%d", groupKey, idx, m.Id))).FillWidth().Padding(4, 10)
	if idx > 0 {
		box.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	box.Children(func() {
		if a.host.BuildThinkingBlock != nil {
			prev := a.Overlays.RenderPane
			a.Overlays.RenderPane = cp
			a.host.BuildThinkingBlock(c, view, m, live, p)
			a.Overlays.RenderPane = prev
		}
	})
}

func (a *view) buildToolCallRow(c *ui.Context, view *state.SessionView, cp *state.ChatPane, groupKey string, idx int, tc *state.ToolCallEntry, cwd string, p theme.Palette) {
	itemKey := paneScopedKey(cp, fmt.Sprintf("tcall-%s-%d-%s", groupKey, idx, tc.Id))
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
	item.Children(func() {
		row := ui.ButtonBase(c.Key(itemKey+"-row")).FillWidth().MinHeight(32).Padding(4, 8).Radius(p.RSM).
			AlignItems(ui.Center).Label(lbl.plainText()).Disabled(!expandable).DimDisabled(false)
		p.Hover(row)
		if expandable {
			row.Cursor(ui.CursorPointer).Expanded(tc.Expanded)
		}
		hovered := expandable && row.Hovered()
		if hovered {
			row.Background(p.CardHover)
		}
		verbCol, subjectCol := p.InkMuted, p.Ink
		if running || tc.Expanded || hovered {
			verbCol, subjectCol = p.Ink, p.Ink
		}

		row.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if running {
					anim.DrawStatusSpinner(c, 12.5, p.Icon, reduced)
				} else if tc.IsRealFailure() {
					ui.Icon(c, icons.CircleAlert).Size(13.5, 13.5).TextColor(p.Danger).Shrink(0)
				} else if badge := ToolCallColoredBadge(tc); badge != nil {
					renderColoredBadge(c, badge, 14, p.DarkMix)
				} else {
					ui.Icon(c, ToolSemanticIcon(tc.Name)).Size(13.5, 13.5).TextColor(p.Icon).Shrink(0)
				}
				var marks []ui.Span
				if !live {
					statusMark := a.effectiveToolCallStatus(view.Id, tc)
					if tc.IsRealFailure() {
						statusMark = "failed"
					}
					marks = toolMarkSpans(m, toolMarks{status: statusMark, added: tc.DiffAdded, removed: tc.DiffRemoved}, 13, p)
				}
				toolWordsSwap(c, itemKey+"-swap", toolSwapKey("row", live, lbl), lbl.plainText(), live,
					toolLabelSpans(lbl, verbCol, subjectCol, p.InkFaint, 13), marks, 13, p, reduced)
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
				if bgLiveJobID != "" && a.host.OpenTasksPanel != nil {
					a.host.OpenTasksPanel(c, bgLiveJobID)
					if cp != nil && cp.IsPopout() {
						if a.RT.HasDispatch() {
							a.RT.Dispatch(func() {})
						}
						if a.Host.FocusMainWindow != nil {
							a.Host.FocusMainWindow()
						}
					}
					return
				}
				shrinking := float32(0)
				if tc.Expanded {
					shrinking = detailShown
				}
				a.HoldTranscriptFor(cp, view, c.Now(), shrinking)
				tc.Expanded = !tc.Expanded
			})
			detailShown = anim.PlumeCollapse(c, itemKey+"-body", tc.Expanded, reduced, func() {
				ui.Box(c).FillWidth().Padding(0, 8, 8, 8).Children(func() {
					a.buildToolCallDetail(c, view.Id, itemKey, tc, cwd, p)
				})
			})
		}
	})
}
