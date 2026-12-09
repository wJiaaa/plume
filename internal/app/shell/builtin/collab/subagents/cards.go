// cards.go 实现 plume.subagents 的 ChatCardContributor（单行紧凑 TaskCard 与 24px 无框 FlowRow 投递行）
// 以及 TranscriptStatusContributor（对话流上下文尾部原地单容器 Agent status 状态胶囊与 0→>0 自动展开策略）。
package subagents

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/collab/subagents/nativeview"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	subnative "plume/internal/plugin/builtin/collab/subagents/native"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	agentstatus "plume/internal/ui/molecules/agentplan/status"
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
		meta.TaskID, meta.SessionID, meta.Agent, meta.Description, meta.State = liveTask.ID, liveTask.SessionID, liveTask.Agent, liveTask.Description, string(liveTask.State)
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
	card := ui.Row().Key(cardKey).Style(s.Width(s.Fill), s.Radius(pal.RCard), s.Align(s.Center), s.Background(bg), s.BorderWidth(1), s.BorderColor(borderCol), s.Padding(theme.Space8, theme.Space12), s.Gap(theme.Space8)).OnHover(cardHover.Set)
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
	kind := strings.ToLower(strings.TrimSpace(req.DeliveryKind))
	return p.enabled.Load() && (kind == domain.PluginID || kind == "subagent" || strings.HasPrefix(kind, "plume.subagents"))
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
	tooltip, rowKey := strings.Join(tipLines, "\n"), fmt.Sprintf("subagents-deliv-%s-%s-%d-%s", strings.TrimSpace(req.PaneID), req.SessionID, req.MessageSeq, first.TaskID)
	btn := ui.ButtonBase().Key(rowKey).Group().Style(s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(24), s.Padding(0), s.Radius(pal.RSM), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(tooltip)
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

// HasTranscriptStatus 报告顶层会话是否需要在对话流尾部挂载独立稳定的子智能体状态行，并无副作用记录首次观测基线。
func (p *Plugin) HasTranscriptStatus(sessionID string, isChild bool) bool {
	if !p.enabled.Load() || isChild || strings.TrimSpace(sessionID) == "" {
		return false
	}
	tasks := p.Registry().Store().ListTasks(sessionID)
	p.observeSessionBaseline(sessionID, tasks)
	return len(tasks) > 0
}

// BuildTranscriptStatus 在主会话对话流上下文尾部（ItemAgentStatus 独立稳定行）渲染原地单容器 Agent status 状态胶囊。
func (p *Plugin) BuildTranscriptStatus(pal theme.Palette, m locales.Messages, req stateplugins.TranscriptStatusReq) {
	if !p.enabled.Load() || req.IsChild || strings.TrimSpace(req.SessionID) == "" {
		return
	}
	revSig, msg := p.mountUISignal(), bundleFor(m)
	islandKey := "subagents-status-island-" + strings.TrimSpace(req.PaneID) + "-" + req.SessionID
	openSig := p.ui.islandOpenSigFor(islandKey)
	listAll := func() []domain.TaskRecord {
		if !p.enabled.Load() {
			return nil
		}
		return orderRosterTasks(p.Registry().Store().ListTasks(req.SessionID))
	}
	syncMeta := func() {
		all := listAll()
		var active []domain.TaskRecord
		for _, t := range all {
			if t.State.IsActive() {
				active = append(active, t)
			}
		}
		p.maybeAutoOpenPanel(req.SessionID, active)
		if len(all) == 0 && (p.ui.islandOpen[islandKey] || openSig.Peek()) {
			p.ui.setIslandOpen(islandKey, false)
		}
	}
	syncMeta()
	ui.Watch(revSig.Get, func(_, _ uint64) { syncMeta() })
	hasTasksMemo := ui.NewMemo(func() bool { _ = revSig.Get(); return len(listAll()) > 0 })
	hasRunningMemo := ui.NewMemo(func() bool {
		_ = revSig.Get()
		for _, t := range listAll() {
			if t.State == domain.TaskRunning {
				return true
			}
		}
		return false
	})
	tickSig := mountDynamicSecondTicker(hasRunningMemo.Get)
	var reducedFn func() bool
	if p.app != nil {
		reducedFn = func() bool {
			_ = p.app.Signals.Watch(kit.DomainSettings)
			return pal.Reduced || p.app.WatchReduceMotion()
		}
	}
	onAction := func(aid string) { p.handleStatusIslandAction(req.SessionID, islandKey, aid, listAll()) }
	ui.Show(hasTasksMemo, func() {
		agentstatus.StatusIsland(pal, agentstatus.Options{
			Key: islandKey, Open: openSig, ScrollState: p.ui.islandScrollFor(islandKey), Reduced: reducedFn,
			Labels: agentstatus.Labels{HeaderTitle: m.AgentStatusHeaderTitle(), ExpandTip: m.AgentStatusExpandTip(), CollapseTip: m.AgentStatusCollapseTip(), StopTip: msg.StopBtn, InspectTip: m.AgentStatusInspectTip()},
			Snapshot: func() agentstatus.Snapshot {
				_ = revSig.Get()
				if hasRunningMemo.Get() {
					_ = tickSig.Get()
				}
				if p.app != nil {
					_, _ = p.app.Signals.Watch(kit.DomainPanel), p.app.Signals.Watch(kit.DomainOverlays)
				}
				return p.buildStatusIslandSnapshot(m, msg, req, listAll(), uiNow())
			},
			Callbacks: agentstatus.Callbacks{
				OnToggleOpen:  func(open bool) { p.ui.setIslandOpen(islandKey, open) },
				OnSelectAgent: func(tid string) { p.ui.setIslandOpen(islandKey, false); p.OpenPanelForTask(req.SessionID, tid) },
				OnStopAgent: func(tid string) {
					p.ui.stoppingTasks[tid] = true
					_, _ = p.Registry().StopTask("", tid)
					p.bumpUI(kit.DomainPanel, kit.DomainPlugins)
				},
				OnQuickAction: onAction, OnFooterAction: onAction,
			},
		})
	})
}

func (p *Plugin) buildStatusIslandSnapshot(m locales.Messages, msg msgBundle, req stateplugins.TranscriptStatusReq, tasks []domain.TaskRecord, now time.Time) agentstatus.Snapshot {
	if len(tasks) == 0 {
		return agentstatus.Snapshot{MaxWidth: req.Width}
	}
	avatars, selectedID := p.avatarMapFor(req.CWD), ""
	if p.app != nil && p.app.Panels.PanelOpen {
		selectedID = p.resolveSelectedTask(req.SessionID, tasks).ID
	}
	var running, queued, done, failed, stopped, waitingCnt int
	var leadRun, leadWait, leadFail domain.TaskRecord
	var minStartMs, maxEndMs int64
	items := make([]agentstatus.AgentItem, 0, len(tasks))

	for _, t := range tasks {
		waiting, metrics, act := t.State.IsActive() && p.hasPendingApproval(t.SessionID), p.taskMetrics(t, now), p.liveTaskActivity(t, msg)
		desc, startMs := chooseStr(strings.TrimSpace(t.Description) != "", strings.TrimSpace(t.Description), msg.DefaultTaskTitle), t.StartedAt
		if startMs <= 0 {
			startMs = t.CreatedAt
		}
		if startMs > 0 && (minStartMs == 0 || startMs < minStartMs) {
			minStartMs = startMs
		}
		if t.FinishedAt > maxEndMs {
			maxEndMs = t.FinishedAt
		}
		switch t.State {
		case domain.TaskRunning:
			if running == 0 {
				leadRun = t
			}
			running++
		case domain.TaskQueued:
			queued++
		case domain.TaskDone:
			done++
		case domain.TaskFailed:
			if failed == 0 {
				leadFail = t
			}
			failed++
		default:
			stopped++
		}
		if waiting {
			if waitingCnt == 0 {
				leadWait = t
			}
			waitingCnt++
		}
		badge, elapsed, callsText := chooseStr(waiting, msg.StatusWaitingApproval, chooseStr(metrics.Reconnecting, msg.ReconnectingLabel, msg.statusLabel(t.State))), "", ""
		if t.State != domain.TaskQueued {
			elapsed = domain.FormatElapsed(metrics.Elapsed)
			if metrics.ToolCalls > 0 || !t.State.IsActive() {
				callsText = chooseStr(msg.en && metrics.ToolCalls == 1, "1 call", msg.countPhrase(metrics.ToolCalls, "calls", "次调用"))
			}
		}
		rowAct := chooseStr(act != "", act, badge)
		if act == "" && t.State == domain.TaskFailed && strings.TrimSpace(t.Error) != "" {
			rowAct = strings.TrimSpace(t.Error)
		} else if act == "" && (t.State == domain.TaskDone || t.State == domain.TaskStopped) && callsText != "" {
			rowAct = badge + " · " + callsText
		}
		if !t.State.IsActive() {
			delete(p.ui.stoppingTasks, t.ID)
		}
		st, av := taskIslandState(t.State, waiting), p.taskAvatar(req.SessionID, t.ID, t.Agent, avatars)
		items = append(items, agentstatus.AgentItem{
			ID: t.ID, Title: desc, Role: t.Agent, Variant: string(display.MascotVariantForAvatar(av)), Avatar: av,
			MascotState: p.mascotStateForTask(t, waiting, act), State: st,
			Activity: rowAct, ActivityKind: agentstatus.InferActivityKind(st, act), StatusBadge: badge,
			Elapsed: elapsed, CallsText: callsText, CanStop: t.State.IsActive() && !t.IsProviderNative(),
			Stopping: p.ui.stoppingTasks[t.ID], Selected: selectedID != "" && selectedID == t.ID, NeedsInput: waiting,
		})
	}

	aggState, headline, activity := p.summarizeIslandHeadline(m, msg, tasks, running, queued, done, failed, stopped, waitingCnt, leadRun, leadWait, leadFail)
	aggElapsed, total := "", len(tasks)
	if minStartMs > 0 {
		end := now
		if running == 0 && maxEndMs >= minStartMs {
			end = time.UnixMilli(maxEndMs)
		}
		if running > 0 || maxEndMs >= minStartMs {
			aggElapsed = domain.FormatElapsed(end.Sub(time.UnixMilli(minStartMs)))
		}
	}
	prog := float32(done+stopped) / float32(total)
	if running > 0 && prog < 0.94 {
		prog = min(float32(0.94), prog+0.35*float32(running)/float32(total))
	} else if running == 0 && queued == 0 && failed == 0 && done > 0 {
		prog = 1
	}
	var quickAct, footerAct *agentstatus.QuickAction
	footerText := m.AgentStatusFooterHint()
	if waitingCnt > 0 {
		qa := &agentstatus.QuickAction{ID: "approve", Label: m.AgentStatusActionApprove(), Tooltip: m.AgentStatusNeedsApproval(waitingCnt), Icon: icons.ShieldAlert, Tone: agentstatus.QuickToneAccent}
		quickAct, footerAct, footerText = qa, qa, m.AgentStatusNeedsApproval(waitingCnt)
	} else {
		footerAct = &agentstatus.QuickAction{ID: "open", Label: m.AgentStatusActionOpenPanel(), Icon: icons.SquareArrowOutUpRight, Tone: agentstatus.QuickToneNeutral}
	}
	return agentstatus.Snapshot{
		State: aggState, Headline: headline, Activity: activity, Elapsed: aggElapsed, Progress: prog,
		HeaderSummary: buildIslandHeaderSummary(m, total, running, queued, done, failed),
		FooterText:    footerText, QuickAction: quickAct, FooterAction: footerAct, Items: items, MaxWidth: req.Width,
	}
}
