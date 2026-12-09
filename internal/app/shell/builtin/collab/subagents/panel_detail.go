// panel_detail.go 渲染子 Agent 面板的 RosterMenu 名单浮层、流内 TaskBrief 卡片、通用递归结构化 Report 与 WayBack 续跑按钮。
package subagents

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const panelChevronDur, briefFoldRunes, briefFoldLines, briefCollapsedH, reportCopiedHold = 150 * time.Millisecond, 420, 8, float32(152), 1600 * time.Millisecond

// buildRosterPopoverLive 渲染常驻外壳的子 Agent 名单浮层：展开期间不随高频 revSig 拆建重播动画，
// 行按钮通过 ui.For 按任务 ID 稳定挂载，状态/计时/调用数就地响应式刷新且窄宽下零右裁。
func (p *Plugin) buildRosterPopoverLive(
	r ui.Reader[theme.Palette], readMsg func() msgBundle, key string, anchor ui.Element, placement overlay.PopoverPlacement, width float32,
	parentID string, revSig *ui.Signal[uint64], readTasks func() []domain.TaskRecord, readSelectedID func() string, cwd string, onClose func(),
) {
	overlay.Popover(overlay.PopoverSpec{
		Key: key, Anchor: anchor, Placement: placement, Align: overlay.AlignStart,
		Width: width, MaxHeight: overlay.PopoverMaxHeight, Surface: overlay.SurfaceMenu, Role: ui.RoleMenu, Label: ui.Untrack(readMsg).PanelTitle, OnClose: onClose,
		Body: func(_ ui.Element) {
			tickSig := mountSecondTicker(true)
			idsMemo := ui.NewMemoFunc(func() []string { _ = revSig.Get(); return taskIDs(readTasks()) }, slices.Equal)
			numStyle := []s.Attr{s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(palFaint(r)), s.SingleLine(true), s.NoShrink(true)}
			ui.For(idsMemo, func(id string) string { return id }, func(tid string) {
				type rowSnap struct {
					agent, desc, elapsed, statusLine, callsText string
					failed, waiting, selected                   bool
				}
				snapMemo := ui.NewMemo(func() rowSnap {
					_, _ = revSig.Get(), tickSig.Get()
					t, _ := findTaskByID(readTasks(), tid)
					d, el, st, calls, failed, waiting := p.rosterRowMeta(t, readMsg())
					sel := readSelectedID()
					return rowSnap{t.Agent, d, el, st, calls, failed, waiting, sel != "" && sel == tid}
				})
				row := ui.ButtonBase().Key(key+"-row-"+tid).Style(
					s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.Align(s.Center), s.Cursor(s.CursorPointer), theme.HoverOf(r),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(overlay.PopoverRowRadius(cur)), s.Background(chooseColor(snapMemo.Get().selected, cur.CardHover, s.Transparent)), s.Hover(s.Background(cur.CardHover)))
					}),
				).Label(func() string { sn := snapMemo.Get(); return "@" + sn.agent + " " + sn.desc })
				row.Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						ui.DynamicOn(func() string {
							_ = revSig.Get()
							t, _ := findTaskByID(readTasks(), tid)
							return fmt.Sprintf("%s|%s|%v", t.Agent, t.State, p.hasPendingApproval(t.SessionID))
						}, func(string) {
							t, _ := findTaskByID(readTasks(), tid)
							display.AgentAvatar(p.taskAvatar(parentID, t.ID, t.Agent, p.avatarMapFor(cwd)), 20, taskAvatarMood(t.State, p.hasPendingApproval(t.SessionID)))
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
								ui.Text(func() string { return snapMemo.Get().desc }).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(palInk(r)), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
								ui.Text(func() string { return snapMemo.Get().elapsed }).Style(numStyle...)
							})
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
								ui.Text(func() string { return snapMemo.Get().statusLine }).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
									s.TextColor(func() s.Color { return rosterStatusColor(r.Get(), snapMemo.Get().failed, snapMemo.Get().waiting) }))
								ui.Text(func() string { return snapMemo.Get().callsText }).Style(numStyle...)
							})
						})
						ui.Show(func() bool { return snapMemo.Get().selected }, func() {
							ui.Icon(icons.Check).Style(s.Width(13), s.Height(13), s.TextColor(palAccent(r)), s.NoShrink(true))
						})
					})
				})
				row.OnClick(func() {
					if onClose != nil {
						onClose()
					}
					p.OpenPanelForTask(parentID, tid)
				})
			})
		},
	})
}

// buildTaskBrief 渲染左对齐全宽「主 Agent 交代的任务」简报卡（Markdown 正文，长文折叠至 ~148px + 底渐隐 + 展开/收起）。
func (p *Plugin) buildTaskBrief(msg msgBundle, idKey, body string) {
	r, readMsg, keyBase := theme.Reader(), readBundleOrFallback(currentUIContext(), msg), "subagents-brief-"+idKey
	long := utf8.RuneCountInString(body) > briefFoldRunes || strings.Count(body, "\n") >= briefFoldLines
	expandedSig := ui.NewSignal(!long || p.ui.briefExpanded[idKey])
	ui.Column().Key(keyBase).Style(s.Width(s.Fill), s.BorderWidth(1), s.Padding(theme.Space6, 14, theme.Space10, 14), s.Gap(theme.Space6), cardSurfaceStyle(r, false)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Icon(icons.CornerRightDown).Style(s.Width(13), s.Height(13), s.TextColor(palFaint(r)), s.NoShrink(true))
			ui.Text(func() string { return readMsg().TaskBriefHeader }).Style(s.FontSize(theme.FontLabel), s.TextColor(palFaint(r)), s.SingleLine(true))
		})
		ui.Box().Key(keyBase+"-body").Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			if expandedSig.Get() {
				return s.Attr{}
			}
			return s.Of(s.MaxHeight(briefCollapsedH), s.Overflow(s.ClipY))
		})).Children(func() {
			childchat.BuildMarkdown(p.app, keyBase+"-md", body)
			ui.Show(func() bool { return !expandedSig.Get() }, func() {
				fadeEl := ui.Box().Key(keyBase+"-fade-bot").Style(s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.Height(44), s.ZIndex(10)).IgnoreInput(true)
				theme.RepaintOn(fadeEl, r)
				fadeEl.Draw(func(painter *ui.Painter, rect ui.Rect) {
					painter.FillGradient(rect, layout.EdgeFadeGradient(r.Peek().Card, 0), 0)
				})
			})
		})
		if long {
			labelFn := func() string { return chooseStr(expandedSig.Get(), readMsg().CollapseText, readMsg().ExpandAll) }
			toggle := ui.ButtonBase().Key(keyBase+"-toggle").Group().Style(s.AlignSelf(s.Start), s.Padding(theme.Space2, theme.Space4), s.Cursor(s.CursorPointer), theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Radius(cur.RSM) }), theme.HoverOf(r)).Label(labelFn)
			toggle.Children(func() {
				ui.Text(labelFn).Style(s.FontSize(theme.FontLabel), s.SingleLine(true), theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.TextColor(cur.InkFaint), s.GroupHover(s.TextColor(cur.Ink)))
				}))
			})
			toggle.OnClick(func() { next := !expandedSig.Peek(); p.ui.briefExpanded[idKey] = next; expandedSig.Set(next) })
		}
	})
}

// buildTurnReportAndWayBack 在子会话消息流末尾渲染回报卡片（或纯错误文本）与单枚上下文 WayBack 按钮。
func (p *Plugin) buildTurnReportAndWayBack(r ui.Reader[theme.Palette], readMsg func() msgBundle, tabID int, parentID string, t domain.TaskRecord, metrics domain.TaskMetrics) {
	sr, hasStructured := domain.ParseStructuredReport(t.Yielded)
	answer, errText := strings.TrimSpace(t.ResultText), strings.TrimSpace(t.Error)
	pureError, hasReport := !hasStructured && answer == "" && len(t.YieldWarnings) == 0 && errText != "", hasStructured || answer != "" || len(t.YieldWarnings) > 0
	// 严格对齐 Electron wayBack：正常完成（TaskDone 且非 incomplete）绝不显示 WayBack 按钮。
	showWB := !t.IsProviderNative() && !t.State.IsActive() && ((metrics.Incomplete && t.Resumable) || t.State == domain.TaskFailed || t.State == domain.TaskStopped)
	if !hasReport && !pureError && !showWB {
		return
	}
	wrapKey := fmt.Sprintf("subagents-turnfooter-%d-%s", tabID, t.ID)
	ui.Column().Key(wrapKey).Style(s.Width(s.Fill), s.Padding(theme.Space12, 0, theme.Space4, 0), s.Gap(theme.Space8)).Children(func() {
		if pureError {
			ui.Row().Key(wrapKey+"-err").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space6)).Children(func() {
				ui.Icon(icons.TriangleAlert).Style(s.Width(14), s.Height(14), s.TextColor(palDanger(r)), s.NoShrink(true))
				ui.Text(errText).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(palDanger(r)), s.Grow(1), s.MinWidth(0)).Selectable()
			})
		} else if hasReport {
			p.buildReportCard(r, readMsg, wrapKey+"-rep", t, metrics, sr, hasStructured, answer, errText)
		}
		if showWB {
			p.buildWayBackRow(readMsg, wrapKey+"-wb", parentID, t)
		}
	})
}

func (p *Plugin) buildReportCard(r ui.Reader[theme.Palette], readMsg func() msgBundle, repKey string, t domain.TaskRecord, metrics domain.TaskMetrics, sr domain.StructuredReport, hasStructured bool, answer, errText string) {
	// 严格对齐 Electron ui.tsx:480 优先级：partial（红框+警示） > !reported（常框+未送达） > reported（汇报给主 Agent）。
	partial, hdrIcon := metrics.Incomplete || t.State == domain.TaskFailed, icons.CornerLeftUp
	if partial {
		hdrIcon = icons.TriangleAlert
	}
	hdrCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return chooseColor(partial, cur.Danger, cur.InkFaint) })
	hdrTextFn := func() string {
		msg := readMsg()
		return chooseStr(partial, msg.ReportIncomplete, chooseStr(!t.IsReported(), msg.ReportUnsent, msg.ReportToParent))
	}
	now, copiedSig := uiNow(), ui.NewSignal(uiNow().Before(p.ui.copiedUntil[t.ID]))
	var cancelCopyTimer func()
	armCopyReset := func(d time.Duration) {
		if cancelCopyTimer != nil {
			cancelCopyTimer()
		}
		if c := currentUIContext(); c != nil && d > 0 {
			cancelCopyTimer = c.After(d, func() { copiedSig.Set(false) })
		}
	}
	if copiedSig.Peek() {
		armCopyReset(p.ui.copiedUntil[t.ID].Sub(now))
	}
	ui.OnCleanup(func() { armCopyReset(0) })

	ui.Column().Key(repKey).Group().Style(s.Width(s.Fill), s.BorderWidth(1), s.Padding(theme.Space8, 14, 14, 14), s.Gap(theme.Space8), cardSurfaceStyle(r, partial)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Icon(hdrIcon).Style(s.Width(13), s.Height(13), s.TextColor(hdrCol), s.NoShrink(true))
			ui.Text(hdrTextFn).Style(s.FontSize(theme.FontLabel), s.TextColor(hdrCol), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			if metrics.ReportCopyText != "" {
				tipFn := func() string { return chooseStr(copiedSig.Get(), readMsg().CopiedLabel, readMsg().CopyReportLabel) }
				copyBtn := ui.ButtonBase().Key(repKey+"-copy").Style(
					s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent), theme.HoverOf(r),
					s.Opacity(0), s.GroupHover(s.Opacity(1)), s.Hover(s.Opacity(1)), s.Focused(s.Opacity(1)), s.When(copiedSig, s.Opacity(1)),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RSM), s.Hover(s.Background(cur.CardHover))) }),
				).Label(tipFn).Tooltip(func() string { return readMsg().CopyReportLabel })
				copyBtn.Children(func() {
					ui.Show(copiedSig.Get, func() {
						ui.Icon(icons.Check).Style(s.Width(12), s.Height(12), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ok })), s.NoShrink(true))
					})
					ui.Show(func() bool { return !copiedSig.Get() }, func() {
						ui.Icon(icons.Copy).Style(s.Width(12), s.Height(12), s.TextColor(palFaint(r)), s.NoShrink(true))
					})
				})
				copyBtn.OnClick(func() {
					if c := currentUIContext(); c != nil {
						c.WriteClipboard(metrics.ReportCopyText)
					}
					p.ui.copiedUntil[t.ID] = uiNow().Add(reportCopiedHold)
					copiedSig.Set(true)
					armCopyReset(reportCopiedHold)
				})
			}
		})
		if partial && hasStructured {
			if note := incompleteReportNote(errText, answer); note != "" {
				ui.Text(note).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(palDanger(r))).Selectable()
			}
		}
		if hasStructured {
			p.buildStructuredReportBody(r, readMsg, repKey, sr, 0)
		} else if answer != "" {
			childchat.BuildMarkdown(p.app, repKey+"-ans", answer)
		}
		if len(t.YieldWarnings) > 0 {
			ui.Column().Key(repKey+"-warns").Style(s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space4), s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RBtn), s.Background(cur.Elevated), s.BorderColor(cur.LineSoft))
				})).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					ui.Icon(icons.TriangleAlert).Style(s.Width(12), s.Height(12), s.TextColor(palMuted(r)), s.NoShrink(true))
					ui.Text(func() string { return readMsg().warningsSummary(len(t.YieldWarnings)) }).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(palMuted(r)))
				})
				for _, w := range t.YieldWarnings {
					ui.Text("• "+w).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(palFaint(r)))
				}
			})
		}
	})
}

func (p *Plugin) buildStructuredReportBody(r ui.Reader[theme.Palette], readMsg func() msgBundle, keyBase string, sr domain.StructuredReport, depth int) {
	keyLabel := func(k string) func() string { return func() string { return readMsg().structuredKeyLabel(k) } }
	faintLbl := []s.Attr{s.FontSize(theme.FontLabel), s.TextColor(palFaint(r))}
	if len(sr.Flags) > 0 {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
			for i, fl := range sr.Flags {
				flag := fl
				if !flag.IsPassed {
					ui.Text(func() string {
						msg := readMsg()
						return fmt.Sprintf("%s · %s", msg.structuredKeyLabel(flag.Key), chooseStr(flag.Value, msg.BoolYes, msg.BoolNo))
					}).Style(s.FontSize(theme.FontLabel), s.TextColor(palMuted(r)), s.SingleLine(true))
					continue
				}
				ic, fgCol := icons.Check, theme.ColorOf(r, func(cur theme.Palette) s.Color { return chooseColor(flag.Value, cur.Ok, cur.Danger) })
				if !flag.Value {
					ic = icons.Close
				}
				ui.Row().Key(fmt.Sprintf("%s-fl-%d", keyBase, i)).Style(s.NoShrink(true), s.Padding(theme.Space2, theme.Space8), s.Gap(theme.Space4), s.Align(s.Center),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RSM), s.Background(chooseColor(flag.Value, cur.Ok.Alpha(0.14), cur.Danger.Alpha(0.14))))
					})).Children(func() {
					ui.Icon(ic).Style(s.Width(12), s.Height(12), s.TextColor(fgCol), s.NoShrink(true))
					ui.Text(func() string { return chooseStr(flag.Value, readMsg().PassedTrue, readMsg().PassedFalse) }).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(fgCol), s.SingleLine(true))
				})
			}
		})
	}
	if sr.Summary != "" {
		childchat.BuildMarkdown(p.app, keyBase+"-sum", sr.Summary)
	}
	for i, item := range sr.Scalars {
		ui.Row().Key(fmt.Sprintf("%s-kv-%d", keyBase, i)).Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Start)).Children(func() {
			ui.Text(keyLabel(item.Key)).Style(append([]s.Attr{s.NoShrink(true)}, faintLbl...)...)
			selectableBodyText(r, item.Value, looksLikePathOrCmd(item.Value) || strings.EqualFold(item.Key, "command"), s.Grow(1), s.MinWidth(0))
		})
	}
	section := func(k string, headingFn func() string, body func()) {
		ui.Column().Key(k).Style(s.Width(s.Fill), s.Gap(theme.Space4), s.Padding(theme.Space6, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(palLineSoft(r))).Children(func() { ui.Text(headingFn).Style(faintLbl...); body() })
	}
	for li, l := range sr.Lists {
		list := l
		if list.Empty {
			ui.Row().Key(fmt.Sprintf("%s-empty-%d", keyBase, li)).Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Text(keyLabel(list.Key)).Style(append([]s.Attr{s.NoShrink(true)}, faintLbl...)...)
				ui.Text(func() string { return readMsg().EmptyValue }).Style(faintLbl...)
			})
			continue
		}
		section(fmt.Sprintf("%s-list-%d", keyBase, li), func() string {
			return fmt.Sprintf("%s · %d", readMsg().structuredKeyLabel(list.Key), len(list.Records)+len(list.PlainItems))
		}, func() {
			for ri, rec := range list.Records {
				p.buildStructuredRecordRow(r, readMsg, fmt.Sprintf("%s-l%d-r%d", keyBase, li, ri), ri, list.Ordered, rec, depth)
			}
			for _, item := range list.PlainItems {
				selectableBodyText(r, "• "+item, looksLikePathOrCmd(item), s.LineHeight(1.45))
			}
		})
	}
	for ti, sc := range sr.LongTexts {
		section(fmt.Sprintf("%s-txt-%d", keyBase, ti), keyLabel(sc.Key), func() { childchat.BuildMarkdown(p.app, fmt.Sprintf("%s-txtmd-%d", keyBase, ti), sc.Value) })
	}
	for ni, nest := range sr.Nested {
		section(fmt.Sprintf("%s-nest-%d", keyBase, ni), keyLabel(nest.Key), func() {
			buildIndentBlock(r, theme.Space6, func() {
				p.buildStructuredReportBody(r, readMsg, fmt.Sprintf("%s-n%d", keyBase, ni), nest.Body, depth+1)
			})
		})
	}
}

func buildIndentBlock(r ui.Reader[theme.Palette], gap float32, body func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(gap), s.Padding(theme.Space2, 0, 0, theme.Space10), s.BorderWidth(0, 0, 0, 2), s.BorderColor(palLineSoft(r))).Children(body)
}
func selectableBodyText(r ui.Reader[theme.Palette], text string, mono bool, extra ...s.Attr) {
	attrs := append([]s.Attr{s.FontSize(theme.FontCaption), s.TextColor(palInk(r))}, extra...)
	if mono {
		attrs = append(attrs, s.Font("monospace"))
	}
	ui.Text(text).Style(attrs...).Selectable()
}

func (p *Plugin) buildStructuredRecordRow(r ui.Reader[theme.Palette], readMsg func() msgBundle, key string, ri int, ordered bool, rec domain.StructuredRecordItem, depth int) {
	rowAttrs := []s.Attr{s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Start), s.Padding(theme.Space8, 0)}
	if ri > 0 {
		rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(palLineSoft(r)))
	}
	faintLbl, mutedLbl := []s.Attr{s.FontSize(theme.FontLabel), s.TextColor(palFaint(r))}, []s.Attr{s.FontSize(theme.FontLabel), s.TextColor(palMuted(r))}
	ui.Row().Key(key).Style(rowAttrs...).Children(func() {
		if ordered {
			ui.Box().Style(s.Width(16), s.NoShrink(true), s.Align(s.End)).Children(func() {
				ui.Text(strconv.Itoa(ri + 1)).Style(append([]s.Attr{s.Font("monospace"), s.FontFeatures("tnum"), s.SingleLine(true)}, faintLbl...)...)
			})
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			if rec.Severity != "" || rec.Path != "" {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
					if sev := rec.Severity; sev != "" {
						ui.Box().Style(s.NoShrink(true), s.Padding(1, theme.Space6), theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							bg, _ := severityStyle(sev, cur)
							return s.Of(s.Radius(cur.RSM), s.Background(bg))
						})).Children(func() {
							ui.Text(func() string { return readMsg().severityLabel(sev) }).Style(s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { _, fg := severityStyle(sev, cur); return fg })))
						})
					}
					if rec.Path != "" {
						ui.Text(rec.Path).Style(append([]s.Attr{s.Font("monospace")}, mutedLbl...)...).Selectable()
					}
				})
			}
			if rec.Title != "" {
				ui.Text(rec.Title).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(palInk(r))).Selectable()
			}
			if rec.Prose != "" {
				if strings.ContainsAny(rec.Prose, "`*_[]") {
					childchat.BuildMarkdown(p.app, key+"-prose", rec.Prose)
				} else {
					ui.Text(rec.Prose).Style(append([]s.Attr{s.LineHeight(1.45)}, mutedLbl...)...).Selectable()
				}
			}
			for ti, tx := range rec.Texts {
				tItem := tx
				if strings.ContainsAny(tItem.Value, "`*_[]") {
					ui.Text(func() string { return readMsg().structuredKeyLabel(tItem.Key) }).Style(faintLbl...)
					childchat.BuildMarkdown(p.app, fmt.Sprintf("%s-tx-%d", key, ti), tItem.Value)
				} else {
					ui.RichText(func() {
						ui.Text(func() string { return readMsg().structuredKeyLabel(tItem.Key) + " · " }).Style(faintLbl...)
						ui.Text(tItem.Value).Style(mutedLbl...)
					}).Style(s.LineHeight(1.45))
				}
			}
			if len(rec.Chips) > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space4)).Children(func() {
					for _, ch := range rec.Chips {
						display.Badge(display.BadgeSpec{Text: ch, Tone: display.BadgeNeutral, FontSize: theme.FontMicro})
					}
				})
			}
			if len(rec.Extras) > 0 {
				extras := rec.Extras
				ui.Text(func() string {
					msg, parts := readMsg(), make([]string, 0, len(extras))
					for _, ex := range extras {
						parts = append(parts, fmt.Sprintf("%s %s", msg.structuredKeyLabel(ex.Key), ex.Value))
					}
					return strings.Join(parts, " · ")
				}).Style(faintLbl...).Selectable()
			}
			for ni, n := range rec.Nested {
				nest := n
				buildIndentBlock(r, theme.Space4, func() {
					ui.Text(func() string { return readMsg().structuredKeyLabel(nest.Key) }).Style(faintLbl...)
					p.buildStructuredReportBody(r, readMsg, fmt.Sprintf("%s-rn-%d", key, ni), nest.Body, depth+1)
				})
			}
		})
	})
}
