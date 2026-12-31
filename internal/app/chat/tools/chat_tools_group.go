// chat_tools_group.go 渲染合并工具调用折叠分组、组内思考提示与单条调用行。
package tools

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/codeview"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const toolGroupSummaryKey = "summary"

var toolRowHoverSpec = motion.Spec{Transition: ui.Transition{Animation: ui.Animation{Duration: 65 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}}

func (a *view) buildGroupBadgesAndSources(sid, cwd string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[toolGroupSnap], heldKey ui.Reader[string], chipBg func() s.Color) {
	c := ui.Current()
	sigMemo := ui.NewMemo(func() groupBadgeSig {
		sn := snapMemo.Get()
		if _, glide, _, _, _, _ := a.resolveGroupHead(sid, cwd, locales.In(c.Locale()), sn, heldKey.Get()); glide || len(sn.calls) == 0 {
			return groupBadgeSig{}
		}
		ids, ws := groupBadgeKeyAndSources(sn.calls)
		return groupBadgeSig{ids, ws}
	})
	ui.DynamicOn(sigMemo.Get, func(sig groupBadgeSig) {
		if sig.ids != "" {
			if badges := CollectGroupBrandBadges(ui.Untrack(snapMemo.Get).calls, 4); len(badges) > 1 {
				renderBrandBadgeClusterReactive(badges, func() s.Color { return chipBg().Over(pal.Get().Shell) })
			}
		}
		if sig.ws > 0 {
			ui.Text(func() string {
				return locales.In(c.Locale()).ToolWebSourcesCount(sig.ws)
			}).Style(
				s.FontSize(12),
				s.TextColor(palFaint(pal)),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.NoShrink(true),
				anim.OpticalSingleLineMarginAttr(12),
			)
		}
	})
}

func (a *view) buildToolGroupFor(sv *state.SessionView, cp *pane.ChatPane, groupKey string, members []statetranscript.ToolGroupMember, tailLive bool) {
	if len(members) > 0 {
		a.buildToolGroupReactive(sv, cp, groupKey, func() []statetranscript.ToolGroupMember { return members }, func() bool { return tailLive })
	}
}

// buildToolGroupReactive 按目标 ChatPane 隔离控件 key 与会话 CWD，在成员追加与状态切换期间保持动画连续。
func (a *view) buildToolGroupReactive(sv *state.SessionView, cp *pane.ChatPane, groupKey string, readMembers func() []statetranscript.ToolGroupMember, readTailLive func() bool) {
	pal, sid := theme.Reader(), a.paneSessionID(cp)
	if sv != nil && sv.Id != "" {
		sid = sv.Id
	}
	cwd := ui.Untrack(func() string { return a.app.SessionCWD(sid) })
	snapMemo := ui.NewMemoFunc(func() toolGroupSnap {
		if sig := a.app.ViewSignal(sid, sv); sig != nil {
			_, _, _ = sig.WatchMessages(), sig.WatchRunning(), sig.WatchMeta()
		}
		_, _ = a.app.WatchApprovalsRev(), a.app.BgJobsAndWakeupsRev()
		members := readMembers()
		for _, mb := range members {
			if mb.Call != nil && !mb.Call.Done {
				_ = mb.Call.WatchDeltaRev()
			}
		}
		return a.computeToolGroupSnap(sv, sid, groupKey, members, readTailLive != nil && readTailLive())
	}, nil)
	ui.DynamicOn(func() *statetranscript.ChatMessage {
		if sn := snapMemo.Get(); len(sn.calls) == 0 && a.host.BuildThinkingBlock != nil {
			return sn.tailLiveThink
		}
		return nil
	}, func(thinkMsg *statetranscript.ChatMessage) {
		if thinkMsg != nil {
			win := a.app.CurrentWindow()
			prev := win.RenderPane
			win.RenderPane = cp
			a.host.BuildThinkingBlock(sv, thinkMsg, true)
			win.RenderPane = prev
		}
	})
	ui.Show(func() bool { return len(snapMemo.Get().calls) > 0 }, func() { a.renderToolGroupWrap(sv, cp, groupKey, sid, cwd, pal, snapMemo) })
}

func (a *view) resolveGroupHead(
	sid, cwd string,
	m locales.Messages,
	sn toolGroupSnap,
	hk string,
) (cur *statetranscript.ToolCallEntry, glide bool, headline, swKey string, lbl ToolCallLabel, marks toolMarks) {
	if len(sn.calls) == 0 {
		return nil, false, "", toolGroupSummaryKey, ToolCallLabel{}, toolMarks{}
	}
	if hk != toolGroupSummaryKey {
		cur = sn.calls[len(sn.calls)-1]
		for _, tc := range sn.calls {
			if "call:"+tc.StableKey() == hk {
				cur = tc
			}
		}
	}
	marks = toolMarks{added: sn.totalAdded, removed: sn.totalRemoved}
	if cur != nil {
		if !cur.Done && cur.Id == sn.waitingID {
			lbl = awaitingApprovalLabel(m, cur, cwd)
			return cur, false, lbl.plainText(), cur.StableKey() + ":wait", lbl, toolMarks{}
		}
		if marks.status = a.effectiveToolCallStatus(sid, cur); cur.IsRealFailure() {
			marks.status = "failed"
		}
		if note := autoBlockedNote(m, cur); note != "" {
			marks.status, marks.note = "blocked", note
		}
		glide = !cur.Done || (sn.single && sn.singleBgLive)
		lbl = FormatToolCallLabelFor(m, cur, glide, cwd)
		if strings.TrimSpace(lbl.plainText()) == "" {
			lbl = ToolCallLabel{Verb: cmp.Or(toolDisplayNameFor(m, cur.Name), m.ToolGroupCallsOnly(1))}
		}
		headline, swKey = lbl.plainText(), toolSwapKey(cur.StableKey(), glide, lbl)
		if glide {
			marks = toolMarks{}
		}
		return
	}
	glide, swKey = sn.tailLive, toolGroupSummaryKey
	headline = ToolGroupHeadlineWithThoughtsFor(m, sn.calls, sn.completedThoughts, len(sn.members) > 0 && sn.members[0].ThinkingMsg != nil)
	if strings.TrimSpace(headline) == "" {
		fb := FormatToolCallLabelFor(m, sn.calls[len(sn.calls)-1], glide, cwd).plainText()
		headline = cmp.Or(strings.TrimSpace(fb), m.ToolGroupCallsOnly(len(sn.calls)))
	}
	if sn.stoppedCount > 0 && sn.stoppedCount == len(sn.calls) {
		marks.status = "stopped"
	} else if sn.deniedCount > 0 && sn.deniedCount == len(sn.calls) {
		marks.status = "denied"
	}
	return
}

func (a *view) renderToolGroupWrap(
	sv *state.SessionView,
	cp *pane.ChatPane,
	groupKey, sid, cwd string,
	pal ui.Reader[theme.Palette],
	snapMemo *ui.Memo[toolGroupSnap],
) {
	c := ui.Current()
	readRed := func() bool { return a.app.ReduceMotion() || theme.ReducedOf(pal)() }
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	wrap := ui.Column().Key(paneScopedKey(cp, "toolgrp-"+groupKey)).Style(s.Width(s.Fill))
	heldKey := anim.PlumeHeldKey(func() string { return snapMemo.Get().want }, 650*time.Millisecond, a.app.ReduceMotion())
	openMemo := ui.NewMemo(func() bool { return snapMemo.Get().open })
	expMemo := ui.NewMemo(func() bool { return snapMemo.Get().expandable })
	hdrHovered := ui.NewSignal(false)
	baseFg := func() s.Color {
		cur := pal.Get()
		if sn := snapMemo.Get(); sn.open || (sn.expandable && hdrHovered.Get()) || sn.singleBgLive {
			return cur.Ink
		}
		return cur.InkMuted
	}
	chipBg := func() s.Color {
		cur, sn := pal.Get(), snapMemo.Get()
		lo, hi := float32(0.04), float32(0.06)
		if sn.open {
			lo, hi = 0.065, 0.095
		} else if (sn.expandable && hdrHovered.Get()) || sn.singleBgLive {
			lo, hi = 0.075, 0.10
		}
		return cur.Ink.Alpha(theme.Lerp(lo, hi, cur.DarkMix))
	}
	var cardBodyEl ui.Element
	var cardShown ui.Reader[float32]
	wrap.Children(func() {
		ui.Row().Key(paneScopedKey(cp, "toolgrp-headrow-"+groupKey)).Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        paneScopedKey(cp, "toolgrp-hdr-"+groupKey),
				Tone:       primitive.ToneBare,
				MinHeight:  26,
				Padding:    s.Padding(3, 10, 3, 9),
				PressScale: theme.PressScaleDown,
				Label: func() string {
					_, _, text, _, _, _ := a.resolveGroupHead(sid, cwd, readMsgs(), snapMemo.Get(), heldKey.Get())
					return text
				},
				Disabled: func() bool { return !expMemo.Get() },
				Expanded: openMemo.Get,
				OnHover:  hdrHovered.Set,
				ExtraStyle: []s.Attr{
					s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)),
				},
				SurfaceStyle: []s.Attr{
					s.BorderWidth(1),
					s.Dynamic(func() s.Attr {
						cur, border := pal.Get(), s.Transparent
						if openMemo.Get() {
							border = cur.LineSoft.Alpha(0.75)
						}
						return s.Of(s.Radius(min(cur.RPill, float32(14))), s.Background(chipBg()), s.BorderColor(border))
					}),
				},
				OnClick: func() {
					if sn := snapMemo.Peek(); sn.expandable {
						next, shrinking := !sn.open, float32(0)
						if !next {
							shrinking = collapseShrinkHeight(cardShown, cardBodyEl)
						}
						a.app.HoldTranscriptFor(cp, sv, c.Now(), shrinking)
						if sv != nil {
							sv.SetGroupOpen(groupKey, next)
						}
						if sn.single && len(sn.calls) > 0 {
							sn.calls[0].Expanded = next
						}
						a.app.ViewSignal(sid, sv).BumpMeta()
					}
				},
				Children: func(_ primitive.InteractiveState) {
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MaxWidth(s.Percent(100))).Children(func() {
						toolLeadingGlyph(paneScopedKey(cp, "toolgrp-glyph-"+groupKey),
							func() toolGlyph { return groupLeadingIconKey(snapMemo.Get(), heldKey.Get()) },
							func() string {
								if sn := snapMemo.Get(); len(sn.calls) > 0 {
									return sn.calls[0].Name
								}
								return ""
							},
							func() *icons.BrandBadge { return groupGlyphBadge(snapMemo.Get()) },
							a.app.ReduceMotion,
						)
						toolWordsSwap(paneScopedKey(cp, "grp-swap-"+groupKey), func() toolWordsState {
							curP, curM := pal.Get(), readMsgs()
							cur, glide, text, swKey, lbl, marks := a.resolveGroupHead(sid, cwd, curM, snapMemo.Get(), heldKey.Get())
							fg := baseFg()
							var words []ui.Span
							if !glide && cur != nil {
								words = toolLabelSpans(lbl, fg, curP.Ink, curP.InkFaint, 12.5)
							} else if !glide {
								words = []ui.Span{{Text: text, Style: s.Of(s.FontSize(12.5), s.FontFeatures("tnum"), s.TextColor(fg))}}
							}
							return toolWordsState{swKey, text, glide, words, marks}
						}, 12.5, a.app.ReduceMotion(), func() s.Color { return chipBg().Over(pal.Peek().Shell) })
						a.buildGroupBadgesAndSources(sid, cwd, pal, snapMemo, heldKey, chipBg)
						ui.DynamicOn(func() *statetranscript.ChatMessage {
							if sn := snapMemo.Get(); sn.tailLiveThink != nil && sn.runningCount == 0 {
								return sn.tailLiveThink
							}
							return nil
						}, func(thinkMsg *statetranscript.ChatMessage) {
							if thinkMsg != nil {
								a.buildTailLiveThought(cp, groupKey, thinkMsg, a.app.ReduceMotion())
							}
						})
						ui.Show(expMemo.Get, func() {
							anim.ToolChevron(paneScopedKey(cp, "toolgrp-chev-"+groupKey), openMemo, true, baseFg, a.app.ReduceMotion())
						})
					})
				},
			})
			ui.DynamicOn(func() [5]any {
				if sn := snapMemo.Get(); sn.single && sn.singleBgLive {
					return [5]any{true, sn.singleBgJob.ID, sn.singleBgJob.Status, sn.singleBgJob.Description, sn.singleBgJob.PID}
				}
				return [5]any{}
			}, func(bk [5]any) {
				if live, _ := bk[0].(bool); live {
					if sn := ui.Untrack(snapMemo.Get); sn.single && len(sn.calls) > 0 {
						a.buildSingleBgJobBadge(cp, groupKey, sn.singleBgJob, sn.calls[0].StartedAt)
					}
				}
			})
			ui.Show(func() bool {
				if a.host == nil || a.host.OpenBrowserPanel == nil {
					return false
				}
				sn := snapMemo.Get()
				return isBrowserCallGroup(sn.calls) && (sn.isLive || sn.open)
			}, func() {
				action.Button(action.ButtonSpec{
					Key:   paneScopedKey(cp, "toolgrp-open-browser-"+groupKey),
					Label: func() string { return readMsgs().BrowserOpenPanelButton() },
					Icon:  icons.Compass,
					Tone:  action.ToneGhost,
					Size:  action.SizeXS,
					OnClick: func() {
						if a.host != nil && a.host.OpenBrowserPanel != nil {
							a.host.OpenBrowserPanel(sid)
						}
					},
				})
			})
		})
		// 拦下的原因写在标题胶囊下面，和胶囊里的字左对齐（胶囊左内边距 9 + 图标 14 + 间距 6）。
		buildToolReasonLine(paneScopedKey(cp, "toolgrp-reason-"+groupKey), func() string {
			m := readMsgs()
			_, _, _, _, _, marks := a.resolveGroupHead(sid, cwd, m, snapMemo.Get(), heldKey.Get())
			return blockedReason(m, marks)
		}, 29)
		cardShown = display.CollapseDynamic(paneScopedKey(cp, "toolgrp-body-"+groupKey), openMemo, readRed, func() {
			cardBodyEl = ui.Box().Style(s.Width(s.Fill), s.Padding(6, 0, 0, 0))
			var prevSingleID string
			cardBodyEl.Children(func() {
				ui.DynamicOn(func() string {
					if sn := snapMemo.Get(); sn.single && len(sn.calls) > 0 {
						return "s:" + sn.calls[0].StableKey()
					}
					return ""
				}, func(sk string) {
					if sn := ui.Untrack(snapMemo.Get); len(sn.calls) > 0 && sk != "" {
						prevSingleID = sn.calls[0].StableKey()
						ui.Box().Style(s.Width(s.Fill), s.Padding(6, 0, 8, 0)).Children(func() {
							a.buildToolCallDetail(sv, sid, paneScopedKey(cp, groupKey+"-single"), sn.calls[0], cwd)
						})
					} else if len(sn.calls) > 0 {
						fromH, prevSingleKey := float32(0), ""
						if prevSingleID != "" && sn.open && sn.isLive && !a.app.ReduceMotion() {
							// 直接读取上一帧 cardBodyEl 的真实渲染高度（扣除顶 padding 6px），避免子分支 Size Watch 尚未落定导致跳变。
							if bh := cardBodyEl.Bounds().H - 6; bh > 0.5 {
								fromH = bh
							}
							prevSingleKey = "c:" + prevSingleID
						}
						prevSingleID = ""
						renderMulti := func() {
							// 去掉 Gap(2)，改由「展开全部」RevealEntrance 内部自带 2px 顶距，避免首帧 0 高时仍被父级 Gap 硬撑 2px。
							ui.Column().Key(paneScopedKey(cp, "toolgrp-card-"+groupKey)).Style(
								s.Width(s.Fill), s.Padding(2, 0, 4, 0),
							).Children(func() {
								a.buildToolGroupRows(sv, cp, groupKey, cwd, snapMemo, prevSingleKey)
							})
						}
						mountToolBranchMorph(paneScopedKey(cp, "toolgrp-morph-"+groupKey), fromH, readRed, renderMulti)
					}
				})
			})
		})
	})
}

func (a *view) buildToolGroupRows(sv *state.SessionView, cp *pane.ChatPane, groupKey, cwd string, snapMemo *ui.Memo[toolGroupSnap], prevSingleKey string) {
	const defaultVisibleRows = 8
	c, showAll := ui.Current(), ui.NewSignal(false)
	readRed := func() bool { return a.app.ReduceMotion() || theme.Peek().Reduced }
	rowsMemo := ui.NewMemoFunc(func() (res toolRowsView) {
		sn := snapMemo.Get()
		vis := make([]statetranscript.ToolGroupMember, 0, len(sn.members))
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
		// 使用全量可见成员原始索引作为稳定 idx，防止满 8 行滑动时窗口内已有行的 key 整体漂移。
		res.total, res.shown = len(vis), make([]indexedToolMember, 0, end-start)
		for i, mb := range vis[start:end] {
			res.shown = append(res.shown, indexedToolMember{start + i, mb})
		}
		return res
	}, nil)
	initRows, initSn := ui.Untrack(rowsMemo.Get), ui.Untrack(snapMemo.Get)
	initKeys := make(map[string]bool, len(initRows.shown))
	for _, it := range initRows.shown {
		k := memberStableKey(it)
		if prevSingleKey == "" || k == prevSingleKey {
			initKeys[k] = true
		}
	}
	initHasMore := initRows.total > defaultVisibleRows
	win := newToolWindowAnimator(
		initRows.shown,
		func() bool {
			sn := ui.Untrack(snapMemo.Get)
			return sn.open && sn.isLive
		},
		readRed,
		func() []indexedToolMember { return ui.Untrack(rowsMemo.Get).shown },
	)
	if prevSingleKey != "" {
		win.seenKeys = initKeys
	}
	firstWatch := true
	ui.Watch(func() string {
		rows := rowsMemo.Get()
		var b strings.Builder
		if showAll.Get() {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		for _, it := range rows.shown {
			b.WriteByte('|')
			b.WriteString(memberStableKey(it))
		}
		return b.String()
	}, func(_, _ string) {
		if firstWatch {
			firstWatch = false
			return
		}
		win.update(ui.Untrack(rowsMemo.Get).shown, showAll.Peek(), defaultVisibleRows)
	})
	display.RevealRows(paneScopedKey(cp, "toolgrp-rows-"+groupKey), func() int { return len(rowsMemo.Get().shown) }, initSn.open && initSn.isLive, a.app.ReduceMotion(), func() {
		ui.For(win.itemsSig.Get, func(d toolRowDisplay) string { return d.key }, func(d toolRowDisplay) {
			rowWrap := ui.Column().Key(paneScopedKey(cp, "toolgrp-row-"+groupKey+"-"+d.key)).Style(s.Width(s.Fill))
			role := win.roleOf(d.key)
			isNew := !initKeys[d.key] && !role.exiting
			if snNow := ui.Untrack(snapMemo.Get); snNow.open && snNow.isLive && isNew {
				// 窗口滑动入场行由 toolWindowAnimator 统一控制高度与透明度，避免叠乘 AnimateStepArrival。
				if !role.entering {
					anim.AnimateStepArrival(rowWrap, anim.PlumeDurationSlow, anim.EasePlumeOut, a.app.ReduceMotion())
				}
			} else if !role.exiting && !role.entering {
				anim.AnimateArcStaggerItem(rowWrap, d.item.idx, a.app.ReduceMotion())
			}
			win.attachToolRowWindowStyle(rowWrap, d, func() {
				if d.item.mb.Call != nil {
					a.buildToolCallRow(sv, cp, groupKey, d.item.idx, d.item.mb.Call, cwd)
				} else if d.item.mb.ThinkingMsg != nil {
					a.buildInlineGroupThought(sv, cp, groupKey, d.item.idx, d.item.mb.ThinkingMsg, d.item.mb.ThinkingLive)
				}
			})
		})
	})
	ui.Show(func() bool { return rowsMemo.Get().total > defaultVisibleRows }, func() {
		snNow := ui.Untrack(snapMemo.Get)
		liveMore := snNow.open && snNow.isLive && !initHasMore
		display.RevealEntrance(paneScopedKey(cp, "toolgrp-more-rev-"+groupKey), liveMore, a.app.ReduceMotion(), func() {
			ui.Box().Style(s.Width(s.Fill), s.Padding(2, 0, 0, 0)).Children(func() {
				codeview.BuildExpandToggleBar(paneScopedKey(cp, "toolgrp-more-"+groupKey), func() string {
					if lb := codeviewLabelsForLocale(c.Locale()); showAll.Get() {
						return lb.Collapse
					} else {
						return fmt.Sprintf(lb.ExpandAllItemsFmt, rowsMemo.Get().total)
					}
				}, showAll, false, a.app.ReduceMotion(), func() { showAll.Set(!showAll.Peek()) })
			})
		})
	})
}

func (a *view) buildToolCallRow(sv *state.SessionView, cp *pane.ChatPane, groupKey string, idx int, tc *statetranscript.ToolCallEntry, cwd string) {
	c, pal, sid := ui.Current(), theme.Reader(), ""
	readRed := func() bool { return a.app.ReduceMotion() || theme.ReducedOf(pal)() }
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	if sv != nil {
		sid = sv.Id
	}
	itemKey, rowHovered := paneScopedKey(cp, fmt.Sprintf("tcall-%s-%d-%s", groupKey, idx, tc.StableKey())), ui.NewSignal(false)
	rMemo := ui.NewMemo(func() toolRowSnap {
		if sig := a.app.ViewSignal(sid, sv); sig != nil {
			_, _, _ = sig.WatchMessages(), sig.WatchRunning(), sig.WatchMeta()
		}
		_, _ = a.app.WatchApprovalsRev(), a.app.BgJobsAndWakeupsRev()
		if tc != nil && !tc.Done {
			_ = tc.WatchDeltaRev()
		}
		live, bgID := !tc.Done, ""
		if snap, ok := a.activeBgJobForCall(sid, tc); ok {
			live, bgID = true, snap.ID
		}
		// 等批准时工具还没开始跑：不转圈、不计时，标题写「等你批准：…」。
		waiting := live && a.hasPendingApprovalForCall(tc.Id)
		running := live && !waiting && (!tc.StartedAt.IsZero() || bgID != "")
		realFail := tc.IsRealFailure()
		stMark, stNote := "", ""
		ik := "icon:" + tc.Name
		if !live {
			if stMark = a.effectiveToolCallStatus(sid, tc); realFail {
				stMark = "failed"
			}
			if stNote = autoBlockedNote(readMsgs(), tc); stNote != "" {
				stMark = "blocked"
			}
		}
		if realFail {
			ik = "fail"
		} else if waiting {
			ik = "wait"
		} else if isBrowserToolName(tc.Name) {
			if b := ToolCallColoredBadge(tc); b != nil {
				ik = "badge:" + b.ID
			} else {
				ik = "badge:" + icons.BadgeBrowser.ID
			}
		} else if running {
			ik = "spin"
		} else if b := ToolCallColoredBadge(tc); b != nil {
			ik = "badge:" + b.ID
		}
		lbl := FormatToolCallLabelFor(readMsgs(), tc, live, cwd)
		if waiting {
			lbl = awaitingApprovalLabel(readMsgs(), tc, cwd)
		}
		return toolRowSnap{
			live:            live,
			running:         running,
			expandable:      !tc.Pending || tc.Done,
			expanded:        tc.Expanded,
			waitingApproval: waiting,
			bgLiveJobID:     bgID,
			statusMark:      stMark,
			statusNote:      stNote,
			glyph:           toolGlyph{key: ik, ok: !live && stMark == ""},
			added:           tc.DiffAdded,
			removed:         tc.DiffRemoved,
			lbl:             lbl,
		}
	})
	verbCol := func() s.Color {
		cur := pal.Get()
		if rs := rMemo.Get(); rs.running || rs.waitingApproval || rs.expanded || (rs.expandable && rowHovered.Get()) {
			return cur.Ink
		}
		return cur.InkMuted
	}
	ui.Column().Key(itemKey).Style(s.Width(s.Fill)).Children(func() {
		var detailShown ui.Reader[float32]
		var detailBodyEl ui.Element
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:       itemKey + "-row",
			Tone:      primitive.ToneBare,
			Radius:    primitive.RadiusSM,
			MinHeight: 32,
			Padding:   s.Padding(4, 10),
			Label:     func() string { return rMemo.Get().lbl.plainText() },
			Disabled:  func() bool { return !rMemo.Get().expandable },
			Expanded:  func() bool { return rMemo.Get().expanded },
			OnHover:   rowHovered.Set,
			ExtraStyle: []s.Attr{
				s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)),
				s.Dynamic(func() s.Attr {
					cur, bg := pal.Get(), s.Transparent
					if rMemo.Get().expandable && rowHovered.Get() {
						bg = cur.CardHover
					}
					return s.Of(s.Background(bg), motion.SanitizeSpec(toolRowHoverSpec, cur.Animating))
				}),
			},
			OnClick: func() {
				if rs := rMemo.Peek(); !rs.expandable {
					return
				} else if rs.bgLiveJobID != "" && a.host.OpenTasksPanel != nil {
					a.host.OpenTasksPanel(rs.bgLiveJobID)
					if cp != nil && cp.IsPopout() && a.app.Host.FocusMainWindow != nil {
						a.app.RT.Dispatch(func() {})
						a.app.Host.FocusMainWindow()
					}
					return
				}
				shrinking := float32(0)
				if tc.Expanded {
					shrinking = collapseShrinkHeight(detailShown, detailBodyEl)
				}
				a.app.HoldTranscriptFor(cp, sv, c.Now(), shrinking)
				tc.Expanded = !tc.Expanded
				a.app.ViewSignal(sid, sv).BumpMeta()
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.MaxWidth(s.Percent(100)), s.Gap(6), s.Align(s.Center)).Children(func() {
					toolLeadingGlyph(itemKey+"-glyph", func() toolGlyph { return rMemo.Get().glyph },
						func() string { return tc.Name }, func() *icons.BrandBadge { return ToolCallColoredBadge(tc) }, a.app.ReduceMotion)
					toolWordsSwap(itemKey+"-swap", func() toolWordsState {
						curP, rs := pal.Get(), rMemo.Get()
						var marks toolMarks
						if !rs.live {
							marks = toolMarks{status: rs.statusMark, note: rs.statusNote, added: rs.added, removed: rs.removed}
						}
						swapKey, glide := toolSwapKey("row", rs.live, rs.lbl), rs.live
						if rs.waitingApproval {
							swapKey, glide = "row:wait", false
						}
						return toolWordsState{swapKey, rs.lbl.plainText(), glide, toolLabelSpans(rs.lbl, verbCol(), curP.Ink, curP.InkFaint, 13), marks}
					}, 13, a.app.ReduceMotion(), nil)
					anim.ToolChevron(
						itemKey+"-chev",
						func() bool { return rMemo.Get().expanded },
						func() bool { return rMemo.Get().expandable },
						verbCol,
						a.app.ReduceMotion(),
					)
					ui.Show(func() bool { return rMemo.Get().running && !tc.StartedAt.IsZero() }, func() {
						ui.Text(elapsedClockSignal(tc.StartedAt).Get).Style(
							s.FontSize(12),
							s.TextColor(palFaint(pal)),
							s.FontFeatures("tnum"),
							s.SingleLine(true),
							s.NoShrink(true),
							anim.OpticalSingleLineMarginAttr(12),
						)
					})
				})
			},
		})
		// 拦下的原因写在这一行标题下面，和标题文字左对齐（行左内边距 10 + 图标 14 + 间距 6）。
		buildToolReasonLine(itemKey+"-reason", func() string {
			rs := rMemo.Get()
			return blockedReason(readMsgs(), toolMarks{status: rs.statusMark, note: rs.statusNote})
		}, 30)
		detailOpen := func() bool {
			rs := rMemo.Get()
			return rs.expandable && rs.expanded
		}
		detailShown = display.CollapseDynamic(itemKey+"-body", detailOpen, readRed, func() {
			detailBodyEl = ui.Box().Style(s.Width(s.Fill), s.Padding(6, 0, 10, 0))
			detailBodyEl.Children(func() { a.buildToolCallDetail(sv, sid, itemKey, tc, cwd) })
		})
	})
}
