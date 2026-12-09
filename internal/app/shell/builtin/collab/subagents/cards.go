// cards.go 实现 plume.subagents 的 ChatCardContributor（单行紧凑 TaskCard 与 24px 无框 FlowRow 投递行）
// 以及 ComposerAboveContributor（主输入框上方 AgentsBar、向上 RosterMenu 浮层与 0→>0 首次自动展开）。
package subagents

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/collab/subagents/nativeview"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	subnative "plume/internal/plugin/builtin/collab/subagents/native"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// MatchToolCard 接管 task（含 Plume MCP 别名）与外部引擎原生 subagent 工具卡片；stop_subagent 与 yield 按普通工具行渲染。
func (p *Plugin) MatchToolCard(req stateplugins.ToolCardReq) bool {
	return p.enabled.Load() && nativeview.MatchesTaskCardTool(req.ToolName)
}

type toolCardSnap struct {
	mode                        uint8 // 0=hidden, 1=fallback, 2=card
	taskID, sessID, agent, desc string
	state                       domain.TaskState
	hasLive, waiting            bool
}

func (p *Plugin) sampleToolCard(req stateplugins.ToolCardReq) (toolCardSnap, domain.TaskRecord) {
	if !p.enabled.Load() {
		return toolCardSnap{}, domain.TaskRecord{}
	}
	meta, isNative := parseCardMeta(req), nativeview.IsNativeSubagentTool(req.ToolName)
	lookupID := meta.TaskID
	if lookupID == "" && isNative && (req.CallID != "" || meta.NativeID != "") {
		lookupID = subnative.TaskID(req.SessionID, req.CallID, meta.NativeID)
	}
	liveTask, hasLive := p.lookupTaskForCard(req.SessionID, req.CallID, lookupID)
	if hasLive {
		meta.TaskID, meta.SessionID, meta.Agent = liveTask.ID, liveTask.SessionID, liveTask.Agent
		meta.Description, meta.State = liveTask.Description, string(liveTask.State)
	}
	if req.IsError && !hasLive && meta.TaskID == "" && !isNative && req.BuildFallback != nil {
		return toolCardSnap{mode: 1}, domain.TaskRecord{}
	}
	st := domain.TaskState(meta.State)
	if st == "" {
		st = domain.TaskDone
		if req.IsError {
			st = domain.TaskFailed
		} else if req.Pending || !req.Done {
			st = domain.TaskRunning
		}
	}
	return toolCardSnap{
		mode: 2, taskID: meta.TaskID, sessID: meta.SessionID,
		agent: chooseStr(meta.Agent != "", meta.Agent, chooseStr(isNative, "subagent", "general")),
		desc:  chooseStr(meta.Description != "", meta.Description, strings.TrimSpace(req.Summary)),
		state: st, hasLive: hasLive, waiting: meta.SessionID != "" && p.hasPendingApproval(meta.SessionID),
	}, liveTask
}

// BuildToolCard 在对话流内渲染单行紧凑 TaskCard（18px 头像 + 描述 + @agent + 静默数字状态 + 外跳图标，无内部 ID 与停止按钮）。
func (p *Plugin) BuildToolCard(m locales.Messages, req stateplugins.ToolCardReq) {
	if !p.enabled.Load() {
		return
	}
	r, readMsg, revSig := theme.Reader(), readBundleForUI(currentUIContext(), m), p.mountUISignal()
	snapMemo := ui.NewMemo(func() toolCardSnap { _ = revSig.Get(); sn, _ := p.sampleToolCard(req); return sn })
	ui.DynamicOn(func() uint8 { return snapMemo.Get().mode }, func(mode uint8) {
		if mode == 1 && req.BuildFallback != nil {
			req.BuildFallback()
		} else if mode == 2 {
			p.buildToolCardContent(r, readMsg, req, revSig, snapMemo)
		}
	})
}

func (p *Plugin) buildToolCardContent(
	r ui.Reader[theme.Palette], readMsg func() msgBundle,
	req stateplugins.ToolCardReq, revSig *ui.Signal[uint64], snapMemo *ui.Memo[toolCardSnap],
) {
	cardKey := "subagents-toolcard-" + strings.TrimSpace(req.PaneID) + "-" + chooseStr(req.CallID != "", req.CallID, snapMemo.Peek().taskID)
	tickSig, cardHover := mountSecondTicker(true), ui.NewSignal(false)
	card := ui.Row().Key(cardKey).Style(
		s.Width(s.Fill), s.Align(s.Center), s.BorderWidth(1), s.Padding(theme.Space8, theme.Space12), s.Gap(theme.Space8),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			if snapMemo.Get().state == domain.TaskFailed {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Danger.Alpha(0.10)), s.BorderColor(cur.Danger.Alpha(0.40)))
			}
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.Line))
		}),
	)
	card.OnHover(cardHover.Set)
	card.Children(func() {
		ui.DynamicOn(func() string { sn := snapMemo.Get(); return sn.taskID + "|" + sn.agent }, func(string) {
			sn := snapMemo.Peek()
			av := p.taskAvatar(req.SessionID, sn.taskID, sn.agent, p.avatarMapFor(p.sessionCWD(req.SessionID)))
			display.AgentAvatarAnimated(cardKey+"-av", av, 18, func() display.AvatarMood { cur := snapMemo.Get(); return taskAvatarMood(cur.state, cur.waiting) }, cardHover)
		})
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Text(func() string {
				sn := snapMemo.Get()
				return chooseStr(sn.desc != "", sn.desc, readMsg().DefaultTaskTitle)
			}).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(palInk(r)), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			ui.Text(func() string { return "@" + snapMemo.Get().agent }).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(palMuted(r)), s.SingleLine(true), s.NoShrink(true))
		})
		ui.Show(func() bool { sn := snapMemo.Get(); return sn.hasLive || sn.state == domain.TaskFailed }, func() {
			ui.Text(func() string {
				sn := snapMemo.Get()
				if sn.hasLive && sn.state == domain.TaskRunning {
					_ = tickSig.Get()
				}
				_ = revSig.Get()
				var metrics domain.TaskMetrics
				if _, liveTask := p.sampleToolCard(req); sn.hasLive {
					metrics = p.taskMetrics(liveTask, uiNow())
				}
				return readMsg().taskCardStatus(sn.state, sn.waiting, sn.hasLive, metrics)
			}).Style(s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
				s.TextColor(func() s.Color {
					cur, sn := r.Get(), snapMemo.Get()
					return chooseColor(sn.state == domain.TaskFailed, cur.Danger, chooseColor(sn.waiting, cur.Accent, cur.InkFaint))
				}))
		})
		action.IconButton(action.IconSpec{
			Key: cardKey + "-open", Icon: icons.SquareArrowOutUpRight, Size: theme.HeightXS, IconSize: 12, ShrinkZero: true,
			LabelFunc:   func() string { return readMsg().OpenPanelTip },
			TooltipFunc: func() string { return fmt.Sprintf("%s (@%s)", readMsg().OpenPanelTip, snapMemo.Get().agent) },
			OnClick:     func() { p.OpenPanelForTask(req.SessionID, snapMemo.Peek().taskID) },
		})
	})
}

// MatchDeliveryRow 声明接管来自 plume.subagents 的后台回报投递行渲染。
func (p *Plugin) MatchDeliveryRow(req stateplugins.DeliveryRowReq) bool {
	kind := strings.ToLower(strings.TrimSpace(req.DeliveryKind))
	return p.enabled.Load() && (kind == domain.PluginID || kind == "subagent" || strings.HasPrefix(kind, "plume.subagents"))
}

// BuildDeliveryRow 渲染对齐 Electron FlowRow 的 24px 无框紧凑送回行（单条 14px 头像或同批 14px 叠堆，左对齐思考/工具行）。
func (p *Plugin) BuildDeliveryRow(m locales.Messages, req stateplugins.DeliveryRowReq) {
	if !p.enabled.Load() {
		return
	}
	r, readMsg, entries := theme.Reader(), readBundleForUI(currentUIContext(), m), p.resolveDeliveryEntries(req)
	if len(entries) == 0 {
		return
	}
	avatars, first, failedCount := p.avatarMapFor(p.sessionCWD(req.SessionID)), entries[0], 0
	for _, e := range entries {
		if _, _, isFail := deliveryEntryMoodAndOutcome(e, msgBundle{}); isFail {
			failedCount++
		}
	}
	tooltipFn := func() string {
		msg, lines := readMsg(), make([]string, 0, len(entries))
		for _, e := range entries {
			_, outcome, _ := deliveryEntryMoodAndOutcome(e, msg)
			lines = append(lines, msg.deliveryTooltipLine(e, outcome))
		}
		return strings.Join(lines, "\n")
	}

	rowKey := fmt.Sprintf("subagents-deliv-%s-%s-%d-%s", strings.TrimSpace(req.PaneID), req.SessionID, req.MessageSeq, first.TaskID)
	btn := ui.ButtonBase().Key(rowKey).Group().Style(
		s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(24), s.Padding(0), s.Align(s.Center), s.Cursor(s.CursorPointer),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Radius(cur.RSM) }), theme.HoverOf(r),
	).Label(tooltipFn)

	var btnHover *ui.Signal[bool]
	if len(entries) > 1 {
		btnHover = ui.NewSignal(false)
		theme.AttachTooltipWithHover(btn, tooltipFn, theme.TooltipTop, btnHover.Set)
	} else {
		btn.Tooltip(tooltipFn)
	}
	flowDot := func() {
		ui.Box().Style(s.Width(2), s.Height(2), s.Radius(1), s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint.Alpha(0.45) })), s.NoShrink(true))
	}
	labelAttr := []s.Attr{s.FontSize(theme.FontCaption), s.SingleLine(true), s.NoShrink(true), theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(s.TextColor(cur.InkMuted), s.GroupHover(s.TextColor(cur.Ink)))
	})}
	failAttr := []s.Attr{s.FontSize(theme.FontLabel), s.TextColor(palDanger(r)), s.SingleLine(true), s.NoShrink(true)}
	btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MaxWidth(s.Percent(100))).Children(func() {
			if len(entries) == 1 {
				mood, _, isFail := deliveryEntryMoodAndOutcome(first, msgBundle{})
				display.AgentAvatar(p.taskAvatar(req.SessionID, first.TaskID, first.Agent, avatars), 14, mood)
				ui.Text(func() string { return fmt.Sprintf(readMsg().DeliveryFromOne, first.Agent) }).Style(labelAttr...)
				if first.Description != "" {
					flowDot()
					ui.Text(first.Description).Style(s.FontSize(theme.FontCaption), s.TextColor(palFaint(r)), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				}
				if isFail {
					ui.Text(func() string { _, out, _ := deliveryEntryMoodAndOutcome(first, readMsg()); return out }).Style(failAttr...)
				}
			} else {
				pileItems, names := make([]display.AvatarPileItem, 0, len(entries)), make([]string, 0, len(entries))
				for _, e := range entries {
					mood, _, _ := deliveryEntryMoodAndOutcome(e, msgBundle{})
					pileItems = append(pileItems, display.AvatarPileItem{ID: e.TaskID + ":" + e.Agent, Avatar: p.taskAvatar(req.SessionID, e.TaskID, e.Agent, avatars), Mood: mood})
					names = append(names, "@"+e.Agent)
				}
				display.AvatarPile(display.AvatarPileOptions{Key: rowKey + "-pile", Items: pileItems, Size: 14, Max: 4, ExpandedFunc: btnHover.Get, Reduced: p.appReducedStatic()})
				ui.Text(func() string { return fmt.Sprintf(readMsg().DeliveryFromMany, len(entries)) }).Style(labelAttr...)
				flowDot()
				ui.Text(strings.Join(names, " · ")).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(palFaint(r)), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				if failedCount > 0 {
					ui.Text(func() string { return fmt.Sprintf(readMsg().DeliveryFailedMany, failedCount) }).Style(failAttr...)
				}
			}
			ui.Icon(icons.Chevron).Style(s.Width(12), s.Height(12), s.TextColor(palFaint(r)), s.NoShrink(true))
		})
	})
	btn.OnClick(func() {
		targetID := first.TaskID
		if targetID == "" && first.SessionID != "" {
			if t, ok := p.Registry().Store().FindBySession(first.SessionID); ok {
				targetID = t.ID
			}
		}
		p.OpenPanelForTask(req.SessionID, targetID)
	})
}

// BuildComposerAbove 在父会话主输入框上方渲染 AgentsBar：锚点外框与名单 Popover 常驻于高频 revSig 之外，
// 运行期间每秒进度刷新零拆建、零闪白抖动；单任务直跳、多任务向上弹出名单并保留退场快照。
func (p *Plugin) BuildComposerAbove(m locales.Messages, req stateplugins.ComposerAboveReq) {
	if !p.enabled.Load() || req.IsChild || strings.TrimSpace(req.SessionID) == "" {
		return
	}
	r, readMsg, revSig := theme.Reader(), readBundleForUI(currentUIContext(), m), p.mountUISignal()
	barKey := "subagents-agents-bar-" + strings.TrimSpace(req.PaneID) + "-" + req.SessionID
	menuOpenSig, frameHover, anchor := menuSigFor(p.ui.barMenuSigs, p.ui.barMenuOpen, barKey), ui.NewSignal(false), anchorElemFor(p.ui.barAnchors, barKey)

	listActive := func() []domain.TaskRecord {
		if !p.enabled.Load() {
			return nil
		}
		var active []domain.TaskRecord
		for _, t := range p.Registry().Store().ListTasks(req.SessionID) {
			if t.State.IsActive() {
				active = append(active, t)
			}
		}
		return orderRosterTasks(active)
	}
	syncBarMeta := func() {
		active := listActive()
		p.maybeAutoOpenPanel(req.SessionID, active)
		if len(active) > 0 {
			p.ui.lastBarTasks[req.SessionID] = append([]domain.TaskRecord(nil), active...)
		}
		if len(active) <= 1 && (p.ui.barMenuOpen[barKey] || menuOpenSig.Peek()) {
			p.ui.setBarMenuOpen(barKey, false)
		}
	}
	syncBarMeta()
	ui.Watch(revSig.Get, func(_, _ uint64) { syncBarMeta() })

	ui.Show(ui.NewMemo(func() bool {
		_ = revSig.Get()
		return len(listActive()) > 0 || len(p.ui.lastBarTasks[req.SessionID]) > 0
	}).Get, func() {
		display.CollapseDynamic(barKey+"-collapse", ui.NewMemo(func() bool { _ = revSig.Get(); return len(listActive()) > 0 || menuOpenSig.Get() }).Get, p.reducedReader(r), func() {
			p.buildAgentsBarInner(r, readMsg, req, barKey, revSig, menuOpenSig, frameHover, anchor, listActive)
		})
	})
	hasMultiMemo := ui.NewMemo(func() bool { _ = revSig.Get(); return len(listActive()) > 1 })
	ui.Show(func() bool { return menuOpenSig.Get() && hasMultiMemo.Get() }, func() {
		p.buildRosterPopoverLive(r, readMsg, barKey+"-popover", *anchor, overlay.PlacementTop, 348, req.SessionID, revSig, listActive, func() string { return p.selectedTask[req.SessionID] }, req.CWD, func() { p.ui.setBarMenuOpen(barKey, false) })
	})
}

type barSummarySnap struct {
	count, running, queued            int
	anyWait                           bool
	leadTS                            int64
	desc, headline, sub, liveActivity string
}

func (p *Plugin) summarizeBar(active []domain.TaskRecord, msg msgBundle) barSummarySnap {
	if len(active) == 0 {
		return barSummarySnap{}
	}
	running, queued, anyWait, lead := 0, 0, false, domain.TaskRecord{}
	for _, t := range active {
		if t.State == domain.TaskRunning {
			if running == 0 {
				lead = t
			}
			running++
		} else {
			queued++
		}
		anyWait = anyWait || p.hasPendingApproval(t.SessionID)
	}
	if lead.ID == "" {
		lead = active[0]
	}
	ts := lead.StartedAt
	if ts <= 0 {
		ts = lead.CreatedAt
	}
	head, sub := msg.barHeadline(running, queued, lead.Description)
	return barSummarySnap{len(active), running, queued, anyWait, ts, lead.Description, head, sub, chooseStr(len(active) == 1, p.liveTaskActivity(lead, msg), "")}
}

func (p *Plugin) buildAgentsBarInner(
	r ui.Reader[theme.Palette], readMsg func() msgBundle, req stateplugins.ComposerAboveReq, barKey string,
	revSig *ui.Signal[uint64], menuOpenSig, frameHover *ui.Signal[bool], anchor *ui.Element, listActive func() []domain.TaskRecord,
) {
	shownTasks := func() []domain.TaskRecord {
		if active := listActive(); len(active) > 0 {
			return active
		}
		return p.ui.lastBarTasks[req.SessionID]
	}
	barMemo := ui.NewMemo(func() barSummarySnap { _ = revSig.Get(); return p.summarizeBar(shownTasks(), readMsg()) })
	tickSig := mountSecondTicker(true)
	frame := ui.Row().Key(barKey+"-frame").Style(
		s.Width(s.Fill), s.Height(36), s.BorderWidth(1), s.Align(s.Center), theme.HoverOf(r),
		s.BorderColor(func() s.Color {
			cur := r.Get()
			return chooseColor(barMemo.Get().anyWait, cur.Accent.Alpha(0.45), cur.LineSoft)
		}),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card.Alpha(0.60)), s.Hover(s.Background(cur.Card)), s.When(menuOpenSig, s.Background(cur.Card)))
		}),
	).Ref(anchor)
	frame.OnHover(frameHover.Set)
	frame.Children(func() {
		btn := ui.ButtonBase().Key(barKey).Group().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, theme.Space10), s.Align(s.Center), s.Cursor(s.CursorPointer), theme.HoverOf(r)).
			Label(func() string { sn := barMemo.Get(); return chooseStr(sn.count > 1, sn.headline, sn.desc) })
		headStyle := []s.Attr{s.FontSize(theme.FontCaption), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.TextColor(cur.InkMuted), s.GroupHover(s.TextColor(cur.Ink)), s.When(menuOpenSig, s.TextColor(cur.Ink)))
			})}
		metaStyle := []s.Attr{s.FontSize(theme.FontLabel), s.TextColor(palFaint(r)), s.SingleLine(true), s.NoShrink(true)}
		btn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.DynamicOn(func() string {
					_ = revSig.Get()
					var sb strings.Builder
					for i, t := range shownTasks() {
						fmt.Fprintf(&sb, "%d|%s|%s|%s|%v", i, t.ID, t.Agent, t.State, p.hasPendingApproval(t.SessionID))
					}
					return sb.String()
				}, func(string) {
					active := shownTasks()
					if len(active) == 0 {
						return
					}
					avatars := p.avatarMapFor(req.CWD)
					if len(active) == 1 {
						lead, waiting := active[0], p.hasPendingApproval(active[0].SessionID)
						display.AgentAvatarAnimated(barKey+"-av", p.taskAvatar(req.SessionID, lead.ID, lead.Agent, avatars), 18, taskAvatarMood(lead.State, waiting), frameHover)
						ui.Text(func() string { return barMemo.Get().desc }).Style(headStyle...)
						ui.Show(func() bool { return barMemo.Get().liveActivity != "" }, func() {
							ui.Text(func() string { return barMemo.Get().liveActivity }).Style(s.FontSize(theme.FontLabel), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
								s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return chooseColor(waiting, cur.Accent, cur.InkFaint) })))
						})
						return
					}
					display.AvatarPile(display.AvatarPileOptions{Key: barKey + "-pile", Items: p.makeAvatarPileItems(req.SessionID, active, avatars), Size: 22, Max: 4, ExpandedFunc: func() bool { return frameHover.Get() || menuOpenSig.Get() }, Reduced: p.appReducedStatic()})
					ui.Text(func() string { return barMemo.Get().headline }).Style(headStyle...)
					ui.Show(func() bool { return barMemo.Get().queued > 0 }, func() { ui.Text(func() string { return barMemo.Get().sub }).Style(metaStyle...) })
				})
				ui.Box().Style(s.Grow(1))
				ui.Show(func() bool { return barMemo.Get().running > 0 }, func() {
					ui.Text(func() string {
						_ = tickSig.Get()
						if ts := barMemo.Get().leadTS; ts > 0 {
							return domain.FormatElapsed(uiNow().Sub(time.UnixMilli(ts)))
						}
						return ""
					}).Style(append([]s.Attr{s.FontFeatures("tnum")}, metaStyle...)...)
				})
				ui.Show(func() bool { return barMemo.Get().count > 1 }, func() { buildRotateChevron(barKey+"-caret", menuOpenSig, r) })
			})
		})
		btn.OnClick(func() {
			if active := listActive(); len(active) == 1 {
				p.OpenPanelForTask(req.SessionID, active[0].ID)
			} else if len(active) > 1 {
				p.ui.setBarMenuOpen(barKey, !menuOpenSig.Peek())
			}
		})
	})
}
