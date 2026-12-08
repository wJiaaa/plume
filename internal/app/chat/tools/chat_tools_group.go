// chat_tools_group.go 渲染合并工具调用折叠分组、组内思考提示与单条调用行。
package tools

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/codeview"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const toolGroupSummaryKey = "summary"

var toolRowHoverSpec = motion.Spec{Transition: ui.Transition{Animation: ui.Animation{Duration: 65 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}}

func (a *view) buildGroupBadgesAndSources(sid, cwd, loc string, m locales.Messages, p theme.Palette, snapMemo *ui.Memo[toolGroupSnap], heldKey ui.Reader[string], chipBg func() s.Color) {
	sigMemo := ui.NewMemo(func() groupBadgeSig {
		sn := snapMemo.Get()
		if _, glide, _, _, _, _ := a.resolveGroupHead(sid, cwd, m, sn, heldKey.Get()); glide || len(sn.calls) == 0 {
			return groupBadgeSig{}
		}
		ids, ws := groupBadgeKeyAndSources(sn.calls)
		return groupBadgeSig{ids: ids, ws: ws}
	})
	srcFmt := "%d 个来源"
	if strings.HasPrefix(strings.ToLower(loc), "en") {
		srcFmt = "%d sources"
	}
	ui.DynamicOn(sigMemo.Get, func(sig groupBadgeSig) {
		if sig.ids != "" {
			if badges := CollectGroupBrandBadges(ui.Untrack(snapMemo.Get).calls, 4); len(badges) > 1 {
				renderBrandBadgeCluster(badges, ui.Untrack(chipBg).Over(p.Shell), p.DarkMix)
			}
		}
		if sig.ws > 0 {
			ui.Text(fmt.Sprintf(srcFmt, sig.ws)).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
		}
	})
}

func (a *view) buildToolGroupFor(sv *state.SessionView, cp *state.ChatPane, groupKey string, members []state.ToolGroupMember, tailLive bool, p theme.Palette) {
	if len(members) > 0 {
		a.buildToolGroupReactive(sv, cp, groupKey, func() []state.ToolGroupMember { return members }, func() bool { return tailLive }, p)
	}
}

// buildToolGroupReactive 按目标 ChatPane 隔离控件 key 与会话 CWD，在成员追加与状态切换期间保持动画连续。
func (a *view) buildToolGroupReactive(sv *state.SessionView, cp *state.ChatPane, groupKey string, readMembers func() []state.ToolGroupMember, readTailLive func() bool, p theme.Palette) {
	c := ui.Current()
	loc, reduced, sid := c.Locale(), a.ReduceMotion() || p.Reduced, paneSessionID(a.App, cp)
	if sv != nil && sv.Id != "" {
		sid = sv.Id
	}
	m, cwd := locales.In(loc), a.SessionCWD(sid)
	snapMemo := ui.NewMemoFunc(func() toolGroupSnap {
		_, _ = a.Signals.Watch(kit.DomainChat), a.Signals.Watch(kit.DomainOverlays)
		return a.computeToolGroupSnap(sv, sid, groupKey, readMembers(), readTailLive != nil && readTailLive())
	}, nil)
	ui.Show(func() bool {
		sn := snapMemo.Get()
		return len(sn.calls) == 0 && sn.tailLiveThink != nil && a.host.BuildThinkingBlock != nil
	}, func() {
		if sn := ui.Untrack(snapMemo.Get); sn.tailLiveThink != nil && a.host.BuildThinkingBlock != nil {
			prev := a.Overlays.RenderPane
			a.Overlays.RenderPane = cp
			a.host.BuildThinkingBlock(sv, sn.tailLiveThink, true, p)
			a.Overlays.RenderPane = prev
		}
	})
	ui.Show(func() bool { return len(snapMemo.Get().calls) > 0 }, func() { a.renderToolGroupWrap(c, sv, cp, groupKey, sid, cwd, loc, m, p, reduced, snapMemo) })
}

func (a *view) resolveGroupHead(sid, cwd string, m locales.Messages, sn toolGroupSnap, hk string) (cur *state.ToolCallEntry, glide bool, headline, swKey string, lbl ToolCallLabel, marks toolMarks) {
	if len(sn.calls) == 0 {
		return nil, false, "", toolGroupSummaryKey, ToolCallLabel{}, toolMarks{}
	}
	if hk != toolGroupSummaryKey {
		cur = sn.calls[len(sn.calls)-1]
		for _, tc := range sn.calls {
			if "call:"+tc.Id == hk {
				cur = tc
			}
		}
	}
	marks = toolMarks{added: sn.totalAdded, removed: sn.totalRemoved}
	if cur != nil {
		marks.status = a.effectiveToolCallStatus(sid, cur)
		if cur.IsRealFailure() {
			marks.status = "failed"
		}
		glide = !cur.Done || (sn.single && sn.singleBgLive)
		lbl = FormatToolCallLabelFor(m, cur, glide, cwd)
		headline, swKey = lbl.plainText(), toolSwapKey(cur.Id, glide, lbl)
		if glide {
			marks = toolMarks{}
		}
		return
	}
	glide, swKey = sn.tailLive, toolGroupSummaryKey
	headline = ToolGroupHeadlineWithThoughtsFor(m, sn.calls, sn.completedThoughts, len(sn.members) > 0 && sn.members[0].ThinkingMsg != nil)
	if sn.stoppedCount > 0 && sn.stoppedCount == len(sn.calls) {
		marks.status = "stopped"
	} else if sn.deniedCount > 0 && sn.deniedCount == len(sn.calls) {
		marks.status = "denied"
	}
	return
}

func (a *view) renderToolGroupWrap(c *ui.Context, sv *state.SessionView, cp *state.ChatPane, groupKey, sid, cwd, loc string, m locales.Messages, p theme.Palette, reduced bool, snapMemo *ui.Memo[toolGroupSnap]) {
	wrap := ui.Column().Key(paneScopedKey(cp, "toolgrp-"+groupKey)).Style(s.Width(s.Fill))
	if initSn := ui.Untrack(snapMemo.Get); initSn.isLive && !reduced {
		anim.AnimateArrivalFade(wrap, anim.PlumeDurationSlow, anim.EasePlumeOut, reduced)
	}
	heldKey := anim.PlumeHeldKey(func() string { return snapMemo.Get().want }, 650*time.Millisecond, reduced)
	openMemo, expMemo, hdrHovered := ui.NewMemo(func() bool { return snapMemo.Get().open }), ui.NewMemo(func() bool { return snapMemo.Get().expandable }), ui.NewSignal(false)
	baseFg := func() s.Color {
		if sn := snapMemo.Get(); sn.open || (sn.expandable && hdrHovered.Get()) || sn.singleBgLive {
			return p.Ink
		}
		return p.InkMuted
	}
	chipBg := func() s.Color {
		if sn := snapMemo.Get(); sn.open {
			return p.Ink.Alpha(theme.Lerp(0.065, 0.095, p.DarkMix))
		} else if (sn.expandable && hdrHovered.Get()) || sn.singleBgLive {
			return p.Ink.Alpha(theme.Lerp(0.075, 0.10, p.DarkMix))
		}
		return p.Ink.Alpha(theme.Lerp(0.04, 0.06, p.DarkMix))
	}

	var hdr, cardBodyEl ui.Element
	var cardShown ui.Reader[float32]
	wrap.Children(func() {
		ui.Row().Key(paneScopedKey(cp, "toolgrp-headrow-"+groupKey)).Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			hdr = ui.ButtonBase().Key(paneScopedKey(cp, "toolgrp-hdr-"+groupKey)).Style(
				s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.MinHeight(26), s.Padding(3, 10, 3, 9), s.Radius(min(p.RPill, float32(14))),
				s.Align(s.Center), s.BorderWidth(1), theme.HoverAttr(p.Animating), s.When(expMemo.Get, s.Cursor(s.CursorPointer)), s.When(expMemo.Get, theme.PressMotionAttr(reduced)),
				s.Dynamic(func() s.Attr {
					border := s.Transparent
					if openMemo.Get() {
						border = p.LineSoft.Alpha(0.75)
					}
					return s.Of(s.Background(chipBg()), s.BorderColor(border))
				}),
			).Label(func() string {
				_, _, text, _, _, _ := a.resolveGroupHead(sid, cwd, m, snapMemo.Get(), heldKey.Get())
				return text
			}).
				Disabled(func() bool { return !expMemo.Get() }).DimDisabled(false).Expanded(openMemo.Get).OnHover(hdrHovered.Set)

			hdr.Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MaxWidth(s.Percent(100))).Children(func() {
					ui.DynamicOn(func() string { return groupLeadingIconKey(snapMemo.Get()) }, func(ik string) {
						if sn := ui.Untrack(snapMemo.Get); len(sn.calls) > 0 {
							var badge *icons.BrandBadge
							if badges := CollectGroupBrandBadges(sn.calls, 4); len(badges) == 1 {
								badge = badges[0]
							}
							renderToolLeadingIcon(ik, sn.calls[0].Name, badge, p, reduced)
						}
					})
					toolWordsSwap(paneScopedKey(cp, "grp-swap-"+groupKey), func() toolWordsState {
						cur, glide, text, swKey, lbl, marks := a.resolveGroupHead(sid, cwd, m, snapMemo.Get(), heldKey.Get())
						fg := baseFg()
						var words []ui.Span
						if !glide {
							if cur != nil {
								words = toolLabelSpans(lbl, fg, p.Ink, p.InkFaint, 12.5)
							} else {
								words = []ui.Span{{Text: text, Style: s.Of(s.FontSize(12.5), s.FontFeatures("tnum"), s.TextColor(fg))}}
							}
						}
						return toolWordsState{swapKey: swKey, plain: text, glide: glide, words: words, marks: toolMarkSpans(m, marks, 12.5, p)}
					}, 12.5, p, reduced)
					a.buildGroupBadgesAndSources(sid, cwd, loc, m, p, snapMemo, heldKey, chipBg)
					ui.Show(func() bool { sn := snapMemo.Get(); return sn.tailLiveThink != nil && sn.runningCount == 0 }, func() {
						if sn := ui.Untrack(snapMemo.Get); sn.tailLiveThink != nil {
							a.buildTailLiveThought(cp, groupKey, sn.tailLiveThink, p, reduced)
						}
					})
					ui.Show(expMemo.Get, func() {
						anim.ToolChevron(paneScopedKey(cp, "toolgrp-chev-"+groupKey), openMemo, true, p.InkMuted, reduced).Style(s.TextColor(baseFg))
					})
				})
			})
			ui.Show(func() bool { return snapMemo.Get().singleBgLive }, func() {
				if sn := ui.Untrack(snapMemo.Get); sn.single && len(sn.calls) > 0 {
					a.buildSingleBgJobBadge(cp, groupKey, sn.singleBgJob, sn.calls[0].StartedAt, p)
				}
			})
		})
		hdr.OnClick(func() {
			sn := snapMemo.Peek()
			if !sn.expandable {
				return
			}
			next, shrinking := !sn.open, float32(0)
			if !next {
				shrinking = collapseShrinkHeight(cardShown, cardBodyEl)
			}
			a.HoldTranscriptFor(cp, sv, c.Now(), shrinking)
			if sv != nil {
				sv.SetGroupOpen(groupKey, next)
			}
			if sn.single && len(sn.calls) > 0 {
				sn.calls[0].Expanded = next
			}
			a.Signals.Notify(kit.DomainChat)
		})
		cardShown = anim.PlumeCollapse(paneScopedKey(cp, "toolgrp-body-"+groupKey), openMemo, reduced, func() {
			cardBodyEl = ui.Box().Style(s.Width(s.Fill), s.Padding(6, 0, 0, 0))
			cardBodyEl.Children(func() {
				ui.DynamicOn(func() bool { return snapMemo.Get().single }, func(isSingle bool) {
					if sn := ui.Untrack(snapMemo.Get); len(sn.calls) > 0 {
						if isSingle {
							ui.Box().Style(s.Width(s.Fill), s.Padding(6, 0, 8, 0)).Children(func() { a.buildToolCallDetail(sid, paneScopedKey(cp, groupKey+"-single"), sn.calls[0], cwd, p) })
						} else {
							ui.Column().Key(paneScopedKey(cp, "toolgrp-card-"+groupKey)).Style(s.Width(s.Fill), s.Gap(2), s.Padding(2, 0, 4, 0)).Children(func() { a.buildToolGroupRows(sv, cp, groupKey, loc, cwd, p, reduced, snapMemo) })
						}
					}
				})
			})
		})
	})
}

func (a *view) buildToolGroupRows(sv *state.SessionView, cp *state.ChatPane, groupKey, loc, cwd string, p theme.Palette, reduced bool, snapMemo *ui.Memo[toolGroupSnap]) {
	const defaultVisibleRows = 8
	showAll := ui.NewSignal(false)
	type rowsView struct {
		total int
		shown []indexedToolMember
	}
	rowsMemo := ui.NewMemoFunc(func() (res rowsView) {
		sn := snapMemo.Get()
		vis := make([]state.ToolGroupMember, 0, len(sn.members))
		for _, mb := range sn.members {
			if (mb.Call != nil && !IsUnclassifiedPendingTool(mb.Call)) || (mb.Call == nil && mb.ThinkingMsg != nil) {
				vis = append(vis, mb)
			}
		}
		start, end := 0, len(vis)
		if end > defaultVisibleRows && !showAll.Get() {
			if sn.open && sn.isLive {
				start = end - defaultVisibleRows
			} else {
				end = defaultVisibleRows
			}
		}
		res.total, res.shown = len(vis), make([]indexedToolMember, 0, end-start)
		for i, mb := range vis[start:end] {
			res.shown = append(res.shown, indexedToolMember{idx: i, mb: mb})
		}
		return res
	}, nil)
	rowsAtOpen, initSn := len(ui.Untrack(rowsMemo.Get).shown), ui.Untrack(snapMemo.Get)
	anim.PlumeRevealRows(paneScopedKey(cp, "toolgrp-rows-"+groupKey), func() int { return len(rowsMemo.Get().shown) }, initSn.open && initSn.isLive, reduced, func() {
		ui.For(func() []indexedToolMember { return rowsMemo.Get().shown }, memberStableKey, func(item indexedToolMember) {
			rowWrap := ui.Column().Key(paneScopedKey(cp, "toolgrp-row-"+groupKey+"-"+memberStableKey(item))).Style(s.Width(s.Fill))
			if snNow := ui.Untrack(snapMemo.Get); snNow.open && snNow.isLive && item.idx >= rowsAtOpen {
				anim.AnimateArrivalFade(rowWrap, anim.PlumeDurationSlow, anim.EasePlumeOut, reduced)
			} else {
				anim.AnimateArcStaggerItem(rowWrap, item.idx, reduced)
			}
			rowWrap.Children(func() {
				if item.mb.Call != nil {
					a.buildToolCallRow(sv, cp, groupKey, item.idx, item.mb.Call, cwd, p)
				} else if item.mb.ThinkingMsg != nil {
					a.buildInlineGroupThought(sv, cp, groupKey, item.idx, item.mb.ThinkingMsg, item.mb.ThinkingLive, p)
				}
			})
		})
	})
	ui.Show(func() bool { return rowsMemo.Get().total > defaultVisibleRows }, func() {
		lb := codeviewLabelsForLocale(loc)
		codeview.BuildExpandToggleBar(p, paneScopedKey(cp, "toolgrp-more-"+groupKey), func() string {
			if showAll.Get() {
				return lb.Collapse
			}
			return fmt.Sprintf(lb.ExpandAllItemsFmt, rowsMemo.Get().total)
		}, showAll, false, reduced, func() { showAll.Set(!showAll.Peek()) })
	})
}
func (a *view) buildToolCallRow(sv *state.SessionView, cp *state.ChatPane, groupKey string, idx int, tc *state.ToolCallEntry, cwd string, p theme.Palette) {
	c, reduced, sid := ui.Current(), a.ReduceMotion() || p.Reduced, ""
	m := locales.In(c.Locale())
	if sv != nil {
		sid = sv.Id
	}
	itemKey, rowHovered := paneScopedKey(cp, fmt.Sprintf("tcall-%s-%d-%s", groupKey, idx, tc.Id)), ui.NewSignal(false)
	type rowSnap struct {
		live, running, expandable, expanded, waitingApproval bool
		bgLiveJobID, statusMark, iconKey                     string
		added, removed                                       int
		lbl                                                  ToolCallLabel
	}
	rMemo := ui.NewMemo(func() rowSnap {
		_, _ = a.Signals.Watch(kit.DomainChat), a.Signals.Watch(kit.DomainOverlays)
		live, bgID := !tc.Done, ""
		if snap, ok := a.activeBgJobForCall(sid, tc); ok {
			live, bgID = true, snap.ID
		}
		running, realFail, stMark, ik := live && (!tc.StartedAt.IsZero() || bgID != ""), tc.IsRealFailure(), "", "icon:"+tc.Name
		if !live {
			if stMark = a.effectiveToolCallStatus(sid, tc); realFail {
				stMark = "failed"
			}
		}
		if running {
			ik = "spin"
		} else if realFail {
			ik = "fail"
		} else if b := ToolCallColoredBadge(tc); b != nil {
			ik = "badge:" + b.ID
		}
		return rowSnap{live, running, !tc.Pending || tc.Done, tc.Expanded, live && a.hasPendingApprovalForCall(tc.Id), bgID, stMark, ik, tc.DiffAdded, tc.DiffRemoved, FormatToolCallLabelFor(m, tc, live, cwd)}
	})
	verbCol := func() s.Color {
		if rs := rMemo.Get(); rs.running || rs.expanded || (rs.expandable && rowHovered.Get()) {
			return p.Ink
		}
		return p.InkMuted
	}
	ui.Column().Key(itemKey).Style(s.Width(s.Fill)).Children(func() {
		row := ui.ButtonBase().Key(itemKey+"-row").Style(
			s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.MinHeight(32), s.Padding(4, 10), s.Radius(p.RSM), s.Align(s.Center),
			theme.HoverWithAttr(toolRowHoverSpec, p.Animating), s.When(func() bool { return rMemo.Get().expandable }, s.Cursor(s.CursorPointer)),
			s.Dynamic(func() s.Attr {
				if rMemo.Get().expandable && rowHovered.Get() {
					return s.Background(p.CardHover)
				}
				return s.Background(s.Transparent)
			}),
		).Label(func() string { return rMemo.Get().lbl.plainText() }).Disabled(func() bool { return !rMemo.Get().expandable }).DimDisabled(false).
			Expanded(func() bool { return rMemo.Get().expanded }).OnHover(rowHovered.Set)

		row.Children(func() {
			ui.Row().Style(s.MaxWidth(s.Percent(100)), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.DynamicOn(func() string { return rMemo.Get().iconKey }, func(ik string) { renderToolLeadingIcon(ik, tc.Name, ToolCallColoredBadge(tc), p, reduced) })
				toolWordsSwap(itemKey+"-swap", func() toolWordsState {
					rs := rMemo.Get()
					var marks []ui.Span
					if !rs.live {
						marks = toolMarkSpans(m, toolMarks{status: rs.statusMark, added: rs.added, removed: rs.removed}, 13, p)
					}
					return toolWordsState{swapKey: toolSwapKey("row", rs.live, rs.lbl), plain: rs.lbl.plainText(), glide: rs.live, words: toolLabelSpans(rs.lbl, verbCol(), p.Ink, p.InkFaint, 13), marks: marks}
				}, 13, p, reduced)
				ui.Show(func() bool { return rMemo.Get().waitingApproval }, func() {
					ui.Text(m.ApprovalWaitingTag()).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(p.Warning), s.SingleLine(true), s.NoShrink(true))
				})
				anim.ToolChevron(itemKey+"-chev", func() bool { return rMemo.Get().expanded }, func() bool { return rMemo.Get().expandable }, p.InkMuted, reduced).Style(s.TextColor(verbCol))
				ui.Show(func() bool { return rMemo.Get().running && !tc.StartedAt.IsZero() }, func() {
					ui.Text(elapsedClockSignal(tc.StartedAt).Get).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
				})
			})
		})
		var detailShown ui.Reader[float32]
		var detailBodyEl ui.Element
		row.OnClick(func() {
			rs := rMemo.Peek()
			if !rs.expandable {
				return
			}
			if rs.bgLiveJobID != "" && a.host.OpenTasksPanel != nil {
				a.host.OpenTasksPanel(rs.bgLiveJobID)
				if cp != nil && cp.IsPopout() && a.Host.FocusMainWindow != nil {
					a.RT.Dispatch(func() {})
					a.Host.FocusMainWindow()
				}
				return
			}
			var shrinking float32
			if tc.Expanded {
				shrinking = collapseShrinkHeight(detailShown, detailBodyEl)
			}
			a.HoldTranscriptFor(cp, sv, c.Now(), shrinking)
			tc.Expanded = !tc.Expanded
			a.Signals.Notify(kit.DomainChat)
		})
		detailShown = anim.PlumeCollapse(itemKey+"-body", func() bool { rs := rMemo.Get(); return rs.expandable && rs.expanded }, reduced, func() {
			detailBodyEl = ui.Box().Style(s.Width(s.Fill), s.Padding(6, 0, 10, 0))
			detailBodyEl.Children(func() { a.buildToolCallDetail(sid, itemKey, tc, cwd, p) })
		})
	})
}
