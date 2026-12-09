// panel_detail.go 渲染子 Agent 面板的 RosterMenu 名单浮层、流内 TaskBrief 卡片、通用递归结构化 Report 与 WayBack 续跑按钮。
package subagents

import (
	"fmt"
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

const (
	panelChevronDur  = 150 * time.Millisecond
	briefFoldRunes   = 420
	briefFoldLines   = 8
	briefCollapsedH  = float32(152)
	reportCopiedHold = 1600 * time.Millisecond
)

// buildRosterPopoverLive 渲染常驻外壳的子 Agent 名单浮层：展开期间不随高频 revSig 拆建重播动画，
// 行按钮按任务 ID 稳定挂载，状态/计时/调用数就地响应式刷新且窄宽下零右裁。
func (p *Plugin) buildRosterPopoverLive(
	pal theme.Palette, msg msgBundle, key string, anchor ui.Element, placement overlay.PopoverPlacement, width float32,
	parentID string, revSig *ui.Signal[uint64], readTasks func() []domain.TaskRecord, readSelectedID func() string, cwd string, onClose func(),
) {
	overlay.Popover(pal, overlay.PopoverSpec{
		Key: key, Anchor: anchor, Placement: placement, Align: overlay.AlignStart,
		Width: width, MaxHeight: overlay.PopoverMaxHeight, Surface: overlay.SurfaceMenu, Role: ui.RoleMenu, Label: msg.PanelTitle, OnClose: onClose,
		Body: func(_ ui.Element) {
			rowRadius, tickSig := overlay.PopoverRowRadius(pal), mountSecondTicker(true)
			ui.DynamicOn(func() string { _ = revSig.Get(); return rosterIDsSignature(readTasks()) }, func(string) {
				tasks, avatars := readTasks(), p.avatarMapFor(cwd)
				for _, item := range tasks {
					tid, initItem := item.ID, item
					curTask := func() domain.TaskRecord {
						if t, ok := findTaskByID(readTasks(), tid); ok {
							return t
						}
						return initItem
					}
					type rowSnap struct {
						agent, desc, elapsed, statusLine, callsText string
						statusCol                                   s.Color
						selected                                    bool
					}
					snapMemo := ui.NewMemo(func() rowSnap {
						_, _ = revSig.Get(), tickSig.Get()
						t := curTask()
						d, el, st, calls, col := p.rosterRowMeta(t, msg, pal)
						sel := readSelectedID()
						return rowSnap{agent: t.Agent, desc: d, elapsed: el, statusLine: st, callsText: calls, statusCol: col, selected: sel != "" && sel == tid}
					})
					row := ui.ButtonBase().Key(key+"-row-"+tid).Style(
						s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.Radius(rowRadius), s.Align(s.Center), s.Cursor(s.CursorPointer),
						s.Background(func() s.Color { return chooseColor(snapMemo.Get().selected, pal.CardHover, s.Transparent) }), s.Hover(s.Background(pal.CardHover)),
					).Label(func() string { sn := snapMemo.Get(); return "@" + sn.agent + " " + sn.desc })
					pal.Hover(row)
					row.Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
							ui.DynamicOn(func() string {
								_ = revSig.Get()
								t := curTask()
								return fmt.Sprintf("%s|%s|%v", t.Agent, t.State, p.hasPendingApproval(t.SessionID))
							}, func(string) {
								t := curTask()
								display.AgentAvatar(p.taskAvatar(parentID, t.ID, t.Agent, avatars), 20, taskAvatarMood(t.State, p.hasPendingApproval(t.SessionID)))
							})
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
									ui.Text(func() string { return snapMemo.Get().desc }).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
									ui.Text(func() string { return snapMemo.Get().elapsed }).Style(s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
								})
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
									ui.Text(func() string { return snapMemo.Get().statusLine }).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(func() s.Color { return snapMemo.Get().statusCol }), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
									ui.Text(func() string { return snapMemo.Get().callsText }).Style(s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
								})
							})
							ui.Show(func() bool { return snapMemo.Get().selected }, func() {
								ui.Icon(icons.Check).Style(s.Width(13), s.Height(13), s.TextColor(pal.Accent), s.NoShrink(true))
							})
						})
					})
					row.OnClick(func() {
						if onClose != nil {
							onClose()
						}
						p.OpenPanelForTask(parentID, tid)
					})
				}
			})
		},
	})
}

// buildTaskBrief 渲染左对齐全宽「主 Agent 交代的任务」简报卡（Markdown 正文，长文折叠至 ~148px + 底渐隐 + 展开/收起）。
func (p *Plugin) buildTaskBrief(pal theme.Palette, msg msgBundle, idKey, body string) {
	keyBase := "subagents-brief-" + idKey
	long := utf8.RuneCountInString(body) > briefFoldRunes || strings.Count(body, "\n") >= briefFoldLines
	expandedSig := ui.NewSignal(!long || p.ui.briefExpanded[idKey])

	ui.Column().Key(keyBase).Style(s.Width(s.Fill), s.Radius(pal.RCard), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft), s.Padding(theme.Space6, 14, theme.Space10, 14), s.Gap(theme.Space6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Icon(icons.CornerRightDown).Style(s.Width(13), s.Height(13), s.TextColor(pal.InkFaint), s.NoShrink(true))
			ui.Text(msg.TaskBriefHeader).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true))
		})
		bodyEl := ui.Box().Key(keyBase+"-body").Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			if expandedSig.Get() {
				return s.Attr{}
			}
			return s.Of(s.MaxHeight(briefCollapsedH), s.Overflow(s.ClipY))
		}))
		botGrad := layout.EdgeFadeGradient(pal.Card, 0)
		bodyEl.Children(func() {
			childchat.BuildMarkdown(p.app, keyBase+"-md", body)
			ui.Show(func() bool { return !expandedSig.Get() }, func() {
				ui.Box().Key(keyBase+"-fade-bot").Style(
					s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.Height(44), s.ZIndex(10),
				).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
					painter.FillGradient(r, botGrad, 0)
				})
			})
		})
		if long {
			labelFn := func() string { return chooseStr(expandedSig.Get(), msg.CollapseText, msg.ExpandAll) }
			toggle := ui.ButtonBase().Key(keyBase+"-toggle").Group().Style(s.AlignSelf(s.Start), s.Padding(theme.Space2, theme.Space4), s.Radius(pal.RSM), s.Cursor(s.CursorPointer)).Label(labelFn)
			pal.Hover(toggle)
			toggle.Children(func() {
				ui.Text(labelFn).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.GroupHover(s.TextColor(pal.Ink)), s.SingleLine(true))
			})
			toggle.OnClick(func() { next := !expandedSig.Peek(); p.ui.briefExpanded[idKey] = next; expandedSig.Set(next) })
		}
	})
}

// buildTurnReportAndWayBack 在子会话消息流末尾渲染回报卡片（或纯错误文本）与单枚上下文 WayBack 按钮。
func (p *Plugin) buildTurnReportAndWayBack(
	pal theme.Palette, msg msgBundle, tabID int, parentID string, t domain.TaskRecord, metrics domain.TaskMetrics,
) {
	sr, hasStructured := domain.ParseStructuredReport(t.Yielded)
	answer, errText := strings.TrimSpace(t.ResultText), strings.TrimSpace(t.Error)
	pureError := !hasStructured && answer == "" && len(t.YieldWarnings) == 0 && errText != ""
	hasReport := hasStructured || answer != "" || len(t.YieldWarnings) > 0
	// 严格对齐 Electron wayBack：正常完成（TaskDone 且非 incomplete）绝不显示 WayBack 按钮。
	needWayBack := !t.IsProviderNative() && !t.State.IsActive() && (metrics.Incomplete || t.State == domain.TaskFailed || t.State == domain.TaskStopped)
	showWayBack := needWayBack && (t.Resumable || t.State == domain.TaskFailed || t.State == domain.TaskStopped)
	if !hasReport && !pureError && !showWayBack {
		return
	}

	wrapKey := fmt.Sprintf("subagents-turnfooter-%d-%s", tabID, t.ID)
	ui.Column().Key(wrapKey).Style(s.Width(s.Fill), s.Padding(theme.Space12, 0, theme.Space4, 0), s.Gap(theme.Space8)).Children(func() {
		if pureError {
			ui.Row().Key(wrapKey+"-err").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space6)).Children(func() {
				ui.Icon(icons.TriangleAlert).Style(s.Width(14), s.Height(14), s.TextColor(pal.Danger), s.NoShrink(true))
				ui.Text(errText).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(pal.Danger), s.Grow(1), s.MinWidth(0)).Selectable()
			})
		} else if hasReport {
			p.buildReportCard(pal, msg, wrapKey+"-rep", t, metrics, sr, hasStructured, answer, errText)
		}
		if showWayBack {
			p.buildWayBackRow(pal, msg, wrapKey+"-wb", parentID, t)
		}
	})
}

func (p *Plugin) buildReportCard(
	pal theme.Palette, msg msgBundle, repKey string,
	t domain.TaskRecord, metrics domain.TaskMetrics, sr domain.StructuredReport, hasStructured bool, answer, errText string,
) {
	// 严格对齐 Electron ui.tsx:480 优先级：partial（红框+警示） > !reported（常框+未送达） > reported（汇报给主 Agent）。
	partial := metrics.Incomplete || t.State == domain.TaskFailed
	borderCol, hdrIcon, hdrCol, hdrText := pal.LineSoft, icons.CornerLeftUp, pal.InkFaint, msg.ReportToParent
	if partial {
		borderCol, hdrIcon, hdrCol, hdrText = pal.Danger.Alpha(0.45), icons.TriangleAlert, pal.Danger, msg.ReportIncomplete
	} else if !t.IsReported() {
		hdrText = msg.ReportUnsent
	}
	now, copiedSig := uiNow(), ui.NewSignal(uiNow().Before(p.ui.copiedUntil[t.ID]))
	var cancelCopyTimer func()
	armCopyReset := func(d time.Duration) {
		if cancelCopyTimer != nil {
			cancelCopyTimer()
			cancelCopyTimer = nil
		}
		if c := currentUIContext(); c != nil && d > 0 {
			cancelCopyTimer = c.After(d, func() { copiedSig.Set(false) })
		}
	}
	if copiedSig.Peek() {
		armCopyReset(p.ui.copiedUntil[t.ID].Sub(now))
	}
	ui.OnCleanup(func() { armCopyReset(0) })

	ui.Column().Key(repKey).Group().Style(s.Width(s.Fill), s.Radius(pal.RCard), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(borderCol), s.Padding(theme.Space8, 14, 14, 14), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Icon(hdrIcon).Style(s.Width(13), s.Height(13), s.TextColor(hdrCol), s.NoShrink(true))
			ui.Text(hdrText).Style(s.FontSize(theme.FontLabel), s.TextColor(hdrCol), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			if metrics.ReportCopyText != "" {
				tipFn := func() string { return chooseStr(copiedSig.Get(), msg.CopiedLabel, msg.CopyReportLabel) }
				copyBtn := ui.ButtonBase().Key(repKey+"-copy").Style(s.Width(22), s.Height(22), s.Radius(pal.RSM), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(pal.CardHover)), s.Opacity(0), s.GroupHover(s.Opacity(1)), s.Hover(s.Opacity(1)), s.Focused(s.Opacity(1)), s.When(copiedSig, s.Opacity(1))).Label(tipFn).Tooltip(msg.CopyReportLabel)
				pal.Hover(copyBtn)
				copyBtn.Children(func() {
					ui.DynamicOn(copiedSig.Get, func(copied bool) {
						ic, col := icons.Copy, chooseColor(copied, pal.Ok, pal.InkFaint)
						if copied {
							ic = icons.Check
						}
						ui.Icon(ic).Style(s.Width(12), s.Height(12), s.TextColor(col), s.NoShrink(true))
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
				ui.Text(note).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(pal.Danger)).Selectable()
			}
		}
		if hasStructured {
			p.buildStructuredReportBody(pal, msg, repKey, sr, 0)
		} else if answer != "" {
			childchat.BuildMarkdown(p.app, repKey+"-ans", answer)
		}
		if len(t.YieldWarnings) > 0 {
			ui.Column().Key(repKey+"-warns").Style(
				s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space4),
				s.Radius(pal.RBtn), s.Background(pal.Elevated), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					ui.Icon(icons.TriangleAlert).Style(s.Width(12), s.Height(12), s.TextColor(pal.InkMuted), s.NoShrink(true))
					ui.Text(msg.warningsSummary(len(t.YieldWarnings))).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(pal.InkMuted))
				})
				for _, w := range t.YieldWarnings {
					ui.Text("• "+w).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(pal.InkFaint))
				}
			})
		}
	})
}

func (p *Plugin) buildStructuredReportBody(pal theme.Palette, msg msgBundle, keyBase string, sr domain.StructuredReport, depth int) {
	if len(sr.Flags) > 0 {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
			for i, fl := range sr.Flags {
				if !fl.IsPassed {
					ui.Text(fmt.Sprintf("%s · %s", msg.structuredKeyLabel(fl.Key), chooseStr(fl.Value, msg.BoolYes, msg.BoolNo))).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkMuted), s.SingleLine(true))
					continue
				}
				ic, txt, bg, fg := icons.Check, msg.PassedTrue, pal.Ok.Alpha(0.14), pal.Ok
				if !fl.Value {
					ic, txt, bg, fg = icons.Close, msg.PassedFalse, pal.Danger.Alpha(0.14), pal.Danger
				}
				ui.Row().Key(fmt.Sprintf("%s-fl-%d", keyBase, i)).Style(s.NoShrink(true), s.Padding(theme.Space2, theme.Space8), s.Gap(theme.Space4), s.Radius(pal.RSM), s.Background(bg), s.Align(s.Center)).Children(func() {
					ui.Icon(ic).Style(s.Width(12), s.Height(12), s.TextColor(fg), s.NoShrink(true))
					ui.Text(txt).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(fg), s.SingleLine(true))
				})
			}
		})
	}
	if sr.Summary != "" {
		childchat.BuildMarkdown(p.app, keyBase+"-sum", sr.Summary)
	}
	for i, kv := range sr.Scalars {
		ui.Row().Key(fmt.Sprintf("%s-kv-%d", keyBase, i)).Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Start)).Children(func() {
			ui.Text(msg.structuredKeyLabel(kv.Key)).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.NoShrink(true))
			attrs := []s.Attr{s.FontSize(theme.FontCaption), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0)}
			if looksLikePathOrCmd(kv.Value) || strings.EqualFold(kv.Key, "command") {
				attrs = append(attrs, s.Font("monospace"))
			}
			ui.Text(kv.Value).Style(attrs...).Selectable()
		})
	}
	section := func(k, heading string, body func()) {
		ui.Column().Key(k).Style(s.Width(s.Fill), s.Gap(theme.Space4), s.Padding(theme.Space6, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft)).Children(func() {
			ui.Text(heading).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint))
			body()
		})
	}
	for li, list := range sr.Lists {
		if list.Empty {
			ui.Row().Key(fmt.Sprintf("%s-empty-%d", keyBase, li)).Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Text(msg.structuredKeyLabel(list.Key)).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.NoShrink(true))
				ui.Text(msg.EmptyValue).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint))
			})
			continue
		}
		section(fmt.Sprintf("%s-list-%d", keyBase, li), fmt.Sprintf("%s · %d", msg.structuredKeyLabel(list.Key), len(list.Records)+len(list.PlainItems)), func() {
			for ri, rec := range list.Records {
				p.buildStructuredRecordRow(pal, msg, fmt.Sprintf("%s-l%d-r%d", keyBase, li, ri), ri, list.Ordered, rec, depth)
			}
			for _, item := range list.PlainItems {
				attrs := []s.Attr{s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(pal.Ink)}
				if looksLikePathOrCmd(item) {
					attrs = append(attrs, s.Font("monospace"))
				}
				ui.Text("• " + item).Style(attrs...).Selectable()
			}
		})
	}
	for ti, sec := range sr.LongTexts {
		section(fmt.Sprintf("%s-txt-%d", keyBase, ti), msg.structuredKeyLabel(sec.Key), func() {
			childchat.BuildMarkdown(p.app, fmt.Sprintf("%s-txtmd-%d", keyBase, ti), sec.Value)
		})
	}
	for ni, n := range sr.Nested {
		section(fmt.Sprintf("%s-nest-%d", keyBase, ni), msg.structuredKeyLabel(n.Key), func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Padding(theme.Space2, 0, 0, theme.Space10), s.BorderWidth(0, 0, 0, 2), s.BorderColor(pal.LineSoft)).Children(func() {
				p.buildStructuredReportBody(pal, msg, fmt.Sprintf("%s-n%d", keyBase, ni), n.Body, depth+1)
			})
		})
	}
}

func (p *Plugin) buildStructuredRecordRow(pal theme.Palette, msg msgBundle, key string, ri int, ordered bool, rec domain.StructuredRecordItem, depth int) {
	rowAttrs := []s.Attr{s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Start), s.Padding(theme.Space8, 0)}
	if ri > 0 {
		rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft))
	}
	ui.Row().Key(key).Style(rowAttrs...).Children(func() {
		if ordered {
			ui.Box().Style(s.Width(16), s.NoShrink(true), s.Align(s.End)).Children(func() {
				ui.Text(strconv.Itoa(ri+1)).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(pal.InkFaint), s.SingleLine(true))
			})
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			if rec.Severity != "" || rec.Path != "" {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
					if rec.Severity != "" {
						bg, fg := severityStyle(rec.Severity, pal)
						ui.Box().Style(s.NoShrink(true), s.Padding(1, theme.Space6), s.Radius(pal.RSM), s.Background(bg)).Children(func() {
							ui.Text(msg.severityLabel(rec.Severity)).Style(s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium), s.TextColor(fg), s.SingleLine(true))
						})
					}
					if rec.Path != "" {
						ui.Text(rec.Path).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(pal.InkMuted)).Selectable()
					}
				})
			}
			if rec.Title != "" {
				ui.Text(rec.Title).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink)).Selectable()
			}
			if rec.Prose != "" {
				if strings.ContainsAny(rec.Prose, "`*_[]") {
					childchat.BuildMarkdown(p.app, key+"-prose", rec.Prose)
				} else {
					ui.Text(rec.Prose).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.TextColor(pal.InkMuted)).Selectable()
				}
			}
			for ti, tx := range rec.Texts {
				if strings.ContainsAny(tx.Value, "`*_[]") {
					ui.Text(msg.structuredKeyLabel(tx.Key)).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint))
					childchat.BuildMarkdown(p.app, fmt.Sprintf("%s-tx-%d", key, ti), tx.Value)
				} else {
					ui.RichText(func() {
						ui.Text(msg.structuredKeyLabel(tx.Key)+" · ").Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint))
						ui.Text(tx.Value).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkMuted))
					}).Style(s.LineHeight(1.45))
				}
			}
			if len(rec.Chips) > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space4)).Children(func() {
					for _, ch := range rec.Chips {
						display.Badge(pal, display.BadgeSpec{Text: ch, Tone: display.BadgeNeutral, FontSize: theme.FontMicro})
					}
				})
			}
			if len(rec.Extras) > 0 {
				parts := make([]string, 0, len(rec.Extras))
				for _, ex := range rec.Extras {
					parts = append(parts, fmt.Sprintf("%s %s", msg.structuredKeyLabel(ex.Key), ex.Value))
				}
				ui.Text(strings.Join(parts, " · ")).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint)).Selectable()
			}
			for ni, n := range rec.Nested {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space4), s.Padding(theme.Space2, 0, 0, theme.Space10), s.BorderWidth(0, 0, 0, 2), s.BorderColor(pal.LineSoft)).Children(func() {
					ui.Text(msg.structuredKeyLabel(n.Key)).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint))
					p.buildStructuredReportBody(pal, msg, fmt.Sprintf("%s-rn-%d", key, ni), n.Body, depth+1)
				})
			}
		})
	})
}
