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

// BuildToolCard 在对话流内渲染单行紧凑 TaskCard（18px 头像 + 描述 + @agent + 静默数字状态 + 外跳图标，无内部 ID 与停止按钮）。
func (p *Plugin) BuildToolCard(pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if !p.enabled.Load() {
		return
	}
	ui.DynamicOn(p.mountUISignal().Get, func(uint64) {
		if p.enabled.Load() {
			p.buildToolCardContent(pal, m, req)
		}
	})
}

func (p *Plugin) buildToolCardContent(pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	msg, meta := bundleFor(m), parseCardMeta(req)
	lookupID := meta.TaskID
	if lookupID == "" && nativeview.IsNativeSubagentTool(req.ToolName) && (req.CallID != "" || meta.NativeID != "") {
		lookupID = subnative.TaskID(req.SessionID, req.CallID, meta.NativeID)
	}
	liveTask, hasLive := p.lookupTaskForCard(req.SessionID, req.CallID, lookupID)
	if hasLive {
		meta.TaskID, meta.SessionID, meta.Agent = liveTask.ID, liveTask.SessionID, liveTask.Agent
		meta.Description, meta.State = liveTask.Description, string(liveTask.State)
	}
	// 非真正派发出的错误调用（如参数非法/角色禁用）回退标准工具行，不画 @general 空壳卡。
	if req.IsError && !hasLive && meta.TaskID == "" && !nativeview.IsNativeSubagentTool(req.ToolName) && req.BuildFallback != nil {
		req.BuildFallback()
		return
	}
	meta.Agent = chooseStr(meta.Agent != "", meta.Agent, chooseStr(nativeview.IsNativeSubagentTool(req.ToolName), "subagent", "general"))
	meta.Description = chooseStr(meta.Description != "", meta.Description, chooseStr(strings.TrimSpace(req.Summary) != "", strings.TrimSpace(req.Summary), msg.DefaultTaskTitle))
	av, st := p.taskAvatar(req.SessionID, meta.TaskID, meta.Agent, p.avatarMapFor(p.sessionCWD(req.SessionID))), domain.TaskState(meta.State)
	if st == "" {
		st = chooseTaskState(req.IsError, req.Pending || !req.Done)
	}
	waiting, tickSig := meta.SessionID != "" && p.hasPendingApproval(meta.SessionID), mountSecondTicker(hasLive && st == domain.TaskRunning)
	cardKey := "subagents-toolcard-" + strings.TrimSpace(req.PaneID) + "-" + chooseStr(req.CallID != "", req.CallID, meta.TaskID)
	bg, borderCol, statusCol := pal.Card, pal.Line, chooseColor(waiting, pal.Accent, pal.InkFaint)
	if st == domain.TaskFailed {
		bg, borderCol, statusCol = pal.Danger.Alpha(0.10), pal.Danger.Alpha(0.40), pal.Danger
	}
	cardHover := ui.NewSignal(false)
	card := ui.Row().Key(cardKey).Style(s.Width(s.Fill), s.Radius(pal.RCard), s.Align(s.Center), s.Background(bg), s.BorderWidth(1), s.BorderColor(borderCol), s.Padding(theme.Space8, theme.Space12), s.Gap(theme.Space8))
	card.OnHover(cardHover.Set)
	card.Children(func() {
		display.AgentAvatarAnimated(cardKey+"-av", av, 18, taskAvatarMood(st, waiting), pal, cardHover)
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Text(meta.Description).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			ui.Text("@"+meta.Agent).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(pal.InkMuted), s.SingleLine(true), s.NoShrink(true))
		})
		if hasLive || st == domain.TaskFailed {
			stStyle := []s.Attr{s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(statusCol), s.SingleLine(true), s.NoShrink(true)}
			if hasLive && st == domain.TaskRunning {
				ui.Text(func() string {
					_ = tickSig.Get()
					return msg.taskCardStatus(st, waiting, true, p.taskMetrics(liveTask, uiNow()))
				}).Style(stStyle...)
			} else {
				var metrics domain.TaskMetrics
				if hasLive {
					metrics = p.taskMetrics(liveTask, uiNow())
				}
				if statusText := msg.taskCardStatus(st, waiting, hasLive, metrics); statusText != "" {
					ui.Text(statusText).Style(stStyle...)
				}
			}
		}
		action.IconButton(pal, action.IconSpec{
			Key: cardKey + "-open", Icon: icons.SquareArrowOutUpRight, Label: msg.OpenPanelTip, Tooltip: fmt.Sprintf("%s (@%s)", msg.OpenPanelTip, meta.Agent),
			Size: theme.HeightXS, IconSize: 12, ShrinkZero: true, OnClick: func() { p.OpenPanelForTask(req.SessionID, meta.TaskID) },
		})
	})
}

func chooseTaskState(isErr, pending bool) domain.TaskState {
	if isErr {
		return domain.TaskFailed
	}
	if pending {
		return domain.TaskRunning
	}
	return domain.TaskDone
}

// MatchDeliveryRow 声明接管来自 plume.subagents 的后台回报投递行渲染。
func (p *Plugin) MatchDeliveryRow(req stateplugins.DeliveryRowReq) bool {
	if !p.enabled.Load() {
		return false
	}
	kind := strings.ToLower(strings.TrimSpace(req.DeliveryKind))
	return kind == domain.PluginID || kind == "subagent" || strings.HasPrefix(kind, "plume.subagents")
}

func deliveryEntryMoodAndOutcome(e domain.SubagentDeliveryEntry, msg msgBundle) (display.AvatarMood, string, bool) {
	st, sr := domain.TaskState(strings.TrimSpace(e.Status)), domain.StopReason(strings.TrimSpace(e.StopReason))
	switch {
	case st == domain.TaskFailed:
		return display.AvatarMoodFailed, msg.DeliveryFailedOne, true
	case st == domain.TaskStopped || (sr != domain.StopNone && sr != domain.StopDone):
		return display.AvatarMoodStopped, msg.DeliveryIncomplete, false
	default:
		return display.AvatarMoodDone, "", false
	}
}

// BuildDeliveryRow 渲染对齐 Electron FlowRow 的 24px 无框紧凑送回行（单条 14px 头像或同批 14px 叠堆，左对齐思考/工具行）。
func (p *Plugin) BuildDeliveryRow(pal theme.Palette, m locales.Messages, req stateplugins.DeliveryRowReq) {
	if !p.enabled.Load() {
		return
	}
	msg, entries := bundleFor(m), p.resolveDeliveryEntries(req)
	if len(entries) == 0 {
		return
	}
	avatars, first, failedCount, tipLines := p.avatarMapFor(p.sessionCWD(req.SessionID)), entries[0], 0, make([]string, 0, len(entries))
	for _, e := range entries {
		_, outcome, isFail := deliveryEntryMoodAndOutcome(e, msg)
		if isFail {
			failedCount++
		}
		tipLines = append(tipLines, msg.deliveryTooltipLine(e, outcome))
	}
	tooltip := strings.Join(tipLines, "\n")

	rowKey := fmt.Sprintf("subagents-deliv-%s-%s-%d-%s", strings.TrimSpace(req.PaneID), req.SessionID, req.MessageSeq, first.TaskID)
	btn := ui.ButtonBase().Key(rowKey).Group().Style(
		s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(24),
		s.Padding(0), s.Radius(pal.RSM), s.Align(s.Center), s.Cursor(s.CursorPointer),
	).Label(tooltip)
	pal.Hover(btn)

	var btnHover *ui.Signal[bool]
	if len(entries) > 1 {
		btnHover = ui.NewSignal(false)
		theme.AttachTooltipWithHover(btn, tooltip, theme.TooltipTop, func(in bool) { btnHover.Set(in) })
	} else {
		btn.Tooltip(tooltip)
	}
	flowDot := func() {
		ui.Box().Style(s.Width(2), s.Height(2), s.Radius(1), s.Background(pal.InkFaint.Alpha(0.45)), s.NoShrink(true))
	}
	btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MaxWidth(s.Percent(100))).Children(func() {
			if len(entries) == 1 {
				mood, outcome, isFail := deliveryEntryMoodAndOutcome(first, msg)
				display.AgentAvatar(p.taskAvatar(req.SessionID, first.TaskID, first.Agent, avatars), 14, mood)
				ui.Text(fmt.Sprintf(msg.DeliveryFromOne, first.Agent)).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted), s.GroupHover(s.TextColor(pal.Ink)), s.SingleLine(true), s.NoShrink(true))
				if first.Description != "" {
					flowDot()
					ui.Text(first.Description).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				}
				if isFail && outcome != "" {
					ui.Text(outcome).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.Danger), s.SingleLine(true), s.NoShrink(true))
				}
			} else {
				pileItems, names := make([]display.AvatarPileItem, 0, len(entries)), make([]string, 0, len(entries))
				for _, e := range entries {
					mood, _, _ := deliveryEntryMoodAndOutcome(e, msg)
					pileItems = append(pileItems, display.AvatarPileItem{ID: e.TaskID + ":" + e.Agent, Avatar: p.taskAvatar(req.SessionID, e.TaskID, e.Agent, avatars), Mood: mood})
					names = append(names, "@"+e.Agent)
				}
				display.AvatarPile(pal, display.AvatarPileOptions{
					Key: rowKey + "-pile", Items: pileItems, Size: 14, Max: 4,
					Surface: pal.Shell, ExpandedFunc: btnHover.Get, Reduced: pal.Reduced,
				})
				ui.Text(fmt.Sprintf(msg.DeliveryFromMany, len(entries))).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted), s.GroupHover(s.TextColor(pal.Ink)), s.SingleLine(true), s.NoShrink(true))
				flowDot()
				ui.Text(strings.Join(names, " · ")).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				if failedCount > 0 {
					ui.Text(fmt.Sprintf(msg.DeliveryFailedMany, failedCount)).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.Danger), s.SingleLine(true), s.NoShrink(true))
				}
			}
			ui.Icon(icons.Chevron).Style(s.Width(12), s.Height(12), s.TextColor(pal.InkFaint), s.NoShrink(true))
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
func (p *Plugin) BuildComposerAbove(pal theme.Palette, m locales.Messages, req stateplugins.ComposerAboveReq) {
	if !p.enabled.Load() || req.IsChild || strings.TrimSpace(req.SessionID) == "" {
		return
	}
	revSig := p.mountUISignal()
	barKey := "subagents-agents-bar-" + strings.TrimSpace(req.PaneID) + "-" + req.SessionID
	menuOpenSig := menuSigFor(p.ui.barMenuSigs, p.ui.barMenuOpen, barKey)
	frameHover := ui.NewSignal(false)
	anchor := anchorElemFor(p.ui.barAnchors, barKey)
	msg := bundleFor(m)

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
	syncBarMeta := func(active []domain.TaskRecord) {
		p.maybeAutoOpenPanel(req.SessionID, active)
		if len(active) > 0 {
			p.ui.lastBarTasks[req.SessionID] = append([]domain.TaskRecord(nil), active...)
		}
		if len(active) <= 1 && (p.ui.barMenuOpen[barKey] || menuOpenSig.Peek()) {
			p.ui.setBarMenuOpen(barKey, false)
		}
	}
	syncBarMeta(listActive())
	ui.Watch(revSig.Get, func(_, _ uint64) { syncBarMeta(listActive()) })

	shownMemo := ui.NewMemo(func() bool {
		_ = revSig.Get()
		return len(listActive()) > 0 || len(p.ui.lastBarTasks[req.SessionID]) > 0
	})
	openMemo := ui.NewMemo(func() bool { _ = revSig.Get(); return len(listActive()) > 0 || menuOpenSig.Get() })
	hasMultiMemo := ui.NewMemo(func() bool { _ = revSig.Get(); return len(listActive()) > 1 })

	ui.Show(shownMemo.Get, func() {
		display.Collapse(barKey+"-collapse", openMemo.Get, pal.Reduced, func() {
			p.buildAgentsBarInner(pal, msg, req, barKey, revSig, menuOpenSig, frameHover, anchor, listActive)
		})
	})
	ui.Show(func() bool { return menuOpenSig.Get() && hasMultiMemo.Get() }, func() {
		p.buildRosterPopoverLive(pal, msg, barKey+"-popover", *anchor, overlay.PlacementTop, 348, req.SessionID, revSig, listActive, func() string { return p.selectedTask[req.SessionID] }, req.CWD, func() { p.ui.setBarMenuOpen(barKey, false) })
	})
}

func (p *Plugin) summarizeAgentsBar(active []domain.TaskRecord, now time.Time) (running, queued int, anyWaiting bool, lead domain.TaskRecord, elapsed string) {
	if len(active) == 0 {
		return 0, 0, false, domain.TaskRecord{}, ""
	}
	for _, t := range active {
		if t.State == domain.TaskRunning {
			if running == 0 {
				lead = t
			}
			running++
		} else {
			queued++
		}
		anyWaiting = anyWaiting || p.hasPendingApproval(t.SessionID)
	}
	if lead.ID == "" {
		lead = active[0]
	}
	if ts := lead.StartedAt; running > 0 {
		if ts <= 0 {
			ts = lead.CreatedAt
		}
		if ts > 0 {
			elapsed = domain.FormatElapsed(now.Sub(time.UnixMilli(ts)))
		}
	}
	return running, queued, anyWaiting, lead, elapsed
}

func (p *Plugin) barContentSignature(active []domain.TaskRecord, msg msgBundle) string {
	var sb strings.Builder
	for i, t := range active {
		fmt.Fprintf(&sb, "%d|%s|%s|%s|%v", i, t.ID, t.Agent, t.State, p.hasPendingApproval(t.SessionID))
		if len(active) == 1 {
			fmt.Fprintf(&sb, "|%s|%s", t.Description, p.liveTaskActivity(t, msg))
		}
	}
	return sb.String()
}

func (p *Plugin) buildAgentsBarInner(
	pal theme.Palette, msg msgBundle, req stateplugins.ComposerAboveReq, barKey string,
	revSig *ui.Signal[uint64], menuOpenSig, frameHover *ui.Signal[bool], anchor *ui.Element, listActive func() []domain.TaskRecord,
) {
	shownTasks := func() []domain.TaskRecord {
		if active := listActive(); len(active) > 0 {
			return active
		}
		return p.ui.lastBarTasks[req.SessionID]
	}
	tickSig, pileSurface := mountSecondTicker(true), pal.Shell.Mix(pal.Card, 0.60)
	frame := ui.Row().Key(barKey+"-frame").Style(
		s.Width(s.Fill), s.Height(36), s.Radius(pal.RBtn), s.BorderWidth(1),
		s.BorderColor(func() s.Color {
			_ = revSig.Get()
			_, _, anyWait, _, _ := p.summarizeAgentsBar(shownTasks(), uiNow())
			return chooseColor(anyWait, pal.Accent.Alpha(0.45), pal.LineSoft)
		}),
		s.Align(s.Center), s.Background(pal.Card.Alpha(0.60)), s.Hover(s.Background(pal.Card)), s.When(menuOpenSig, s.Background(pal.Card)),
	).Ref(anchor)
	pal.Hover(frame)
	frame.OnHover(frameHover.Set)
	frame.Children(func() {
		btn := ui.ButtonBase().Key(barKey).Group().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, theme.Space10), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(func() string {
			_ = revSig.Get()
			active := shownTasks()
			running, queued, _, lead, _ := p.summarizeAgentsBar(active, uiNow())
			if len(active) > 1 {
				h, _ := msg.barHeadline(running, queued, lead.Description)
				return h
			}
			return lead.Description
		})
		pal.Hover(btn)
		headStyle := []s.Attr{s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted), s.GroupHover(s.TextColor(pal.Ink)), s.When(menuOpenSig, s.TextColor(pal.Ink)), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)}
		btn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.DynamicOn(func() string { _ = revSig.Get(); return p.barContentSignature(shownTasks(), msg) }, func(string) {
					active := shownTasks()
					if len(active) == 0 {
						return
					}
					avatars := p.avatarMapFor(req.CWD)
					running, queued, _, lead, _ := p.summarizeAgentsBar(active, uiNow())
					headline, sub := msg.barHeadline(running, queued, lead.Description)
					if len(active) == 1 {
						waiting := p.hasPendingApproval(lead.SessionID)
						display.AgentAvatarAnimated(barKey+"-av", p.taskAvatar(req.SessionID, lead.ID, lead.Agent, avatars), 18, taskAvatarMood(lead.State, waiting), pal, frameHover)
						ui.Text(lead.Description).Style(headStyle...)
						if act := p.liveTaskActivity(lead, msg); act != "" {
							ui.Text(act).Style(s.FontSize(theme.FontLabel), s.TextColor(chooseColor(waiting, pal.Accent, pal.InkFaint)), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
						}
						return
					}
					pileItems := make([]display.AvatarPileItem, 0, len(active))
					for _, t := range active {
						pileItems = append(pileItems, display.AvatarPileItem{ID: t.ID, Avatar: p.taskAvatar(req.SessionID, t.ID, t.Agent, avatars), Mood: taskAvatarMood(t.State, p.hasPendingApproval(t.SessionID))})
					}
					display.AvatarPile(pal, display.AvatarPileOptions{
						Key: barKey + "-pile", Items: pileItems, Size: 22, Max: 4, Surface: pileSurface,
						ExpandedFunc: func() bool { return frameHover.Get() || menuOpenSig.Get() }, Reduced: pal.Reduced,
					})
					ui.Text(headline).Style(headStyle...)
					if sub != "" {
						ui.Text(sub).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
					}
				})
				ui.Box().Style(s.Grow(1))
				ui.Show(func() bool {
					_ = revSig.Get()
					r, _, _, _, _ := p.summarizeAgentsBar(shownTasks(), uiNow())
					return r > 0
				}, func() {
					ui.Text(func() string {
						_, _ = revSig.Get(), tickSig.Get()
						_, _, _, _, el := p.summarizeAgentsBar(shownTasks(), uiNow())
						return el
					}).Style(s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
				})
				ui.Show(func() bool { _ = revSig.Get(); return len(shownTasks()) > 1 }, func() { buildRotateChevron(barKey+"-caret", menuOpenSig, pal) })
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
