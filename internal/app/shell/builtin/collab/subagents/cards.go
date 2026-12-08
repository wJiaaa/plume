// cards.go 实现 plume.subagents 的 ChatCardContributor（单行紧凑 TaskCard 与 24px 无框 FlowRow 投递行）
// 以及 ComposerAboveContributor（主输入框上方 AgentsBar、向上 RosterMenu 浮层与 0→>0 首次自动展开）。
package subagents

import (
	"fmt"
	"strings"
	"time"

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
func (p *Plugin) BuildToolCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if !p.enabled.Load() || c == nil {
		return
	}
	msg := bundleFor(c, m)
	meta := parseCardMeta(req)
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
	if meta.Agent == "" {
		if nativeview.IsNativeSubagentTool(req.ToolName) {
			meta.Agent = "subagent"
		} else {
			meta.Agent = "general"
		}
	}
	if meta.Description == "" {
		meta.Description = strings.TrimSpace(req.Summary)
	}
	if meta.Description == "" {
		meta.Description = msg.DefaultTaskTitle
	}

	avatars := p.avatarMapFor(p.sessionCWD(req.SessionID))
	av := avatarFor(avatars, meta.Agent)
	st := domain.TaskState(meta.State)
	if st == "" && req.IsError {
		st = domain.TaskFailed
	} else if st == "" && (req.Pending || !req.Done) {
		st = domain.TaskRunning
	} else if st == "" {
		st = domain.TaskDone
	}
	waiting := meta.SessionID != "" && p.hasPendingApproval(meta.SessionID)
	var metrics domain.TaskMetrics
	if hasLive {
		metrics = p.taskMetrics(liveTask, c.Now())
		if st == domain.TaskRunning {
			c.After(time.Second)
		}
	}

	cardID := req.CallID
	if cardID == "" {
		cardID = meta.TaskID
	}
	cardKey := "subagents-toolcard-" + strings.TrimSpace(req.PaneID) + "-" + cardID

	bg, borderCol, statusCol := pal.Card, pal.Line, pal.InkFaint
	if st == domain.TaskFailed {
		bg, borderCol, statusCol = pal.Danger.Alpha(0.10), pal.Danger.Alpha(0.40), pal.Danger
	} else if waiting {
		statusCol = pal.Accent
	}
	var statusText string
	if hasLive || st == domain.TaskFailed {
		statusText = msg.taskCardStatus(st, waiting, hasLive, metrics)
	}
	openTip := fmt.Sprintf("%s (@%s)", msg.OpenPanelTip, meta.Agent)

	card := ui.Row(c.Key(cardKey)).FillWidth().Radius(pal.RCard).AlignItems(ui.Center).
		Background(bg).Border(1, borderCol).Padding(theme.Space8, theme.Space12).Gap(theme.Space8)
	card.Children(func() {
		display.AgentAvatarAnimated(c, cardKey+"-av", av, 18, taskAvatarMood(st, waiting), pal, card.Hovered())
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, meta.Description).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Shrink(1).MinWidth(0)
			ui.Text(c, "@"+meta.Agent).Font("monospace").FontSize(theme.FontLabel).
				TextColor(pal.InkMuted).SingleLine().Shrink(0)
		})
		if statusText != "" {
			ui.Text(c, statusText).FontSize(theme.FontLabel).FontFeatures("tnum").
				TextColor(statusCol).SingleLine().Shrink(0)
		}
		action.IconButton(c, pal, action.IconSpec{
			Key: cardKey + "-open", Icon: icons.SquareArrowOutUpRight,
			Label: msg.OpenPanelTip, Tooltip: openTip,
			Size: theme.HeightXS, IconSize: 12, ShrinkZero: true,
			OnClick: func() { p.OpenPanelForTask(c, req.SessionID, meta.TaskID) },
		})
	})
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
	st := domain.TaskState(strings.TrimSpace(e.Status))
	sr := domain.StopReason(strings.TrimSpace(e.StopReason))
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
func (p *Plugin) BuildDeliveryRow(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.DeliveryRowReq) {
	if !p.enabled.Load() || c == nil {
		return
	}
	msg := bundleFor(c, m)
	entries := p.resolveDeliveryEntries(req)
	if len(entries) == 0 {
		return
	}
	avatars := p.avatarMapFor(p.sessionCWD(req.SessionID))
	first := entries[0]

	var tipLines []string
	failedCount := 0
	for _, e := range entries {
		_, outcome, isFail := deliveryEntryMoodAndOutcome(e, msg)
		if isFail {
			failedCount++
		}
		tipLines = append(tipLines, msg.deliveryTooltipLine(e, outcome))
	}
	tooltip := strings.Join(tipLines, "\n")

	rowKey := fmt.Sprintf("subagents-deliv-%s-%s-%d-%s", strings.TrimSpace(req.PaneID), req.SessionID, req.MessageSeq, first.TaskID)
	btn := ui.ButtonBase(c.Key(rowKey)).AlignSelf(ui.Start).MaxWidthPercent(100).Height(24).
		Padding(0).Radius(pal.RSM).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(tooltip).Tooltip(tooltip)
	fg := pal.InkMuted
	if btn.Hovered() {
		fg = pal.Ink
	}
	pal.Hover(btn)
	flowDot := func() {
		ui.Box(c).Size(2, 2).Radius(1).Background(pal.InkFaint.Alpha(0.45)).Shrink(0)
	}

	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).MaxWidthPercent(100).Children(func() {
			if len(entries) == 1 {
				mood, outcome, isFail := deliveryEntryMoodAndOutcome(first, msg)
				display.AgentAvatar(c, avatarFor(avatars, first.Agent), 14, mood)
				ui.Text(c, fmt.Sprintf(msg.DeliveryFromOne, first.Agent)).FontSize(theme.FontCaption).
					TextColor(fg).SingleLine().Shrink(0)
				if first.Description != "" {
					flowDot()
					ui.Text(c, first.Description).FontSize(theme.FontCaption).TextColor(pal.InkFaint).
						SingleLine().Shrink(1).MinWidth(0)
				}
				if isFail && outcome != "" {
					ui.Text(c, outcome).FontSize(theme.FontLabel).TextColor(pal.Danger).SingleLine().Shrink(0)
				}
			} else {
				pileItems := make([]display.AvatarPileItem, 0, len(entries))
				names := make([]string, 0, len(entries))
				for _, e := range entries {
					mood, _, _ := deliveryEntryMoodAndOutcome(e, msg)
					pileItems = append(pileItems, display.AvatarPileItem{
						ID: e.TaskID + ":" + e.Agent, Avatar: avatarFor(avatars, e.Agent), Mood: mood,
					})
					names = append(names, "@"+e.Agent)
				}
				display.AvatarPile(c, pal, display.AvatarPileOptions{
					Key: rowKey + "-pile", Items: pileItems, Size: 14, Max: 4,
					Surface: pal.Shell, Expanded: btn.Hovered(), Reduced: pal.Reduced,
				})
				ui.Text(c, fmt.Sprintf(msg.DeliveryFromMany, len(entries))).FontSize(theme.FontCaption).
					TextColor(fg).SingleLine().Shrink(0)
				flowDot()
				ui.Text(c, strings.Join(names, " · ")).Font("monospace").FontSize(theme.FontLabel).
					TextColor(pal.InkFaint).SingleLine().Shrink(1).MinWidth(0)
				if failedCount > 0 {
					ui.Text(c, fmt.Sprintf(msg.DeliveryFailedMany, failedCount)).FontSize(theme.FontLabel).
						TextColor(pal.Danger).SingleLine().Shrink(0)
				}
			}
			ui.Icon(c, icons.Chevron).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
		})
	})
	btn.OnClick(func() {
		targetID := first.TaskID
		if targetID == "" && first.SessionID != "" {
			if t, ok := p.Registry().Store().FindBySession(first.SessionID); ok {
				targetID = t.ID
			}
		}
		p.OpenPanelForTask(c, req.SessionID, targetID)
	})
}

// BuildComposerAbove 在父会话主输入框上方渲染 AgentsBar（单任务直跳、多任务向上弹出名单、退场保留快照与 0→>0 自动展开面板）。
func (p *Plugin) BuildComposerAbove(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ComposerAboveReq) {
	if !p.enabled.Load() || c == nil || req.IsChild || strings.TrimSpace(req.SessionID) == "" {
		return
	}
	var active []domain.TaskRecord
	for _, t := range p.Registry().Store().ListTasks(req.SessionID) {
		if t.State.IsActive() {
			active = append(active, t)
		}
	}
	active = orderRosterTasks(active)
	p.maybeAutoOpenPanel(c, req.SessionID, active)

	barKey := "subagents-agents-bar-" + strings.TrimSpace(req.PaneID) + "-" + req.SessionID
	if len(active) > 0 {
		p.ui.lastBarTasks[req.SessionID] = append([]domain.TaskRecord(nil), active...)
		c.After(time.Second)
	}
	if len(active) == 1 {
		p.ui.barMenuOpen[barKey] = false
	}
	menuOpen := p.ui.barMenuOpen[barKey]
	shown := active
	if len(shown) == 0 {
		shown = p.ui.lastBarTasks[req.SessionID]
	}
	if len(shown) == 0 {
		return
	}

	msg := bundleFor(c, m)
	avatars := p.avatarMapFor(req.CWD)
	display.Collapse(c, barKey+"-collapse", len(active) > 0 || menuOpen, pal.Reduced, func() {
		p.buildAgentsBarInner(c, pal, msg, req, barKey, shown, avatars)
	})
}

func (p *Plugin) summarizeAgentsBar(active []domain.TaskRecord, now time.Time) (running, queued int, anyWaiting bool, lead domain.TaskRecord, elapsed string) {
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
	if running > 0 {
		ts := lead.StartedAt
		if ts <= 0 {
			ts = lead.CreatedAt
		}
		if ts > 0 {
			elapsed = domain.FormatElapsed(now.Sub(time.UnixMilli(ts)))
		}
	}
	return running, queued, anyWaiting, lead, elapsed
}

func (p *Plugin) buildAgentsBarInner(
	c *ui.Context, pal theme.Palette, msg msgBundle,
	req stateplugins.ComposerAboveReq, barKey string, active []domain.TaskRecord, avatars map[string]display.Avatar,
) {
	running, queued, anyWaiting, lead, elapsedText := p.summarizeAgentsBar(active, c.Now())

	menuOpen := p.ui.barMenuOpen[barKey]
	borderCol := pal.LineSoft
	if anyWaiting {
		borderCol = pal.Accent.Alpha(0.45)
	}
	anchor := anchorHandleFor(p.ui.barAnchors, barKey)
	frame := ui.Row(c.Key(barKey+"-frame")).FillWidth().Height(36).Radius(pal.RBtn).
		Border(1, borderCol).AlignItems(ui.Center).Bind(anchor)
	frameBg := pal.Card.Alpha(0.60)
	pileSurface := pal.Shell.Mix(pal.Card, 0.60)
	if frame.Hovered() || menuOpen {
		frameBg = pal.Card
		pileSurface = pal.Card
	}
	pal.Hover(frame.Background(frameBg))

	headline, sub := msg.barHeadline(running, queued, lead.Description)
	btnLabel := lead.Description
	if len(active) > 1 {
		btnLabel = headline
	}
	frame.Children(func() {
		btn := ui.ButtonBase(c.Key(barKey)).FillWidth().FillHeight().Padding(0, theme.Space10).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(btnLabel)
		headCol := pal.InkMuted
		if btn.Hovered() || menuOpen {
			headCol = pal.Ink
		}
		pal.Hover(btn)
		btn.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				if len(active) == 1 {
					waiting := p.hasPendingApproval(lead.SessionID)
					display.AgentAvatarAnimated(c, barKey+"-av", avatarFor(avatars, lead.Agent), 18, taskAvatarMood(lead.State, waiting), pal, btn.Hovered())
					ui.Text(c, lead.Description).FontSize(theme.FontCaption).
						TextColor(headCol).SingleLine().Shrink(1).MinWidth(0)
					if act := p.liveTaskActivity(lead, msg); act != "" {
						actCol := pal.InkFaint
						if waiting {
							actCol = pal.Accent
						}
						ui.Text(c, act).FontSize(theme.FontLabel).TextColor(actCol).SingleLine().Shrink(1).MinWidth(0)
					}
				} else {
					pileItems := make([]display.AvatarPileItem, 0, len(active))
					for _, t := range active {
						pileItems = append(pileItems, display.AvatarPileItem{
							ID: t.ID, Avatar: avatarFor(avatars, t.Agent),
							Mood: taskAvatarMood(t.State, p.hasPendingApproval(t.SessionID)),
						})
					}
					display.AvatarPile(c, pal, display.AvatarPileOptions{
						Key: barKey + "-pile", Items: pileItems, Size: 22, Max: 4,
						Surface: pileSurface, Expanded: btn.Hovered() || menuOpen, Reduced: pal.Reduced,
					})
					ui.Text(c, headline).FontSize(theme.FontCaption).
						TextColor(headCol).SingleLine().Shrink(1).MinWidth(0)
					if sub != "" {
						ui.Text(c, sub).FontSize(theme.FontLabel).TextColor(pal.InkFaint).SingleLine().Shrink(0)
					}
				}
				ui.Box(c).Grow(1)
				if elapsedText != "" {
					ui.Text(c, elapsedText).FontSize(theme.FontLabel).FontFeatures("tnum").
						TextColor(pal.InkFaint).SingleLine().Shrink(0)
				}
				if len(active) > 1 {
					var deg float32
					if menuOpen {
						deg = 180
					}
					chev := ui.Icon(c.Key(barKey+"-caret"), icons.ChevronDown).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
					theme.AnimatePoseOrInstant(chev, ui.Pose{Rotate: deg}, ui.Animation{Duration: panelChevronDur, Ease: theme.EasePlumeOut}, pal.Reduced)
				}
			})
		})
		btn.OnClick(func() {
			if len(active) == 1 {
				p.OpenPanelForTask(c, req.SessionID, lead.ID)
				return
			}
			p.ui.barMenuOpen[barKey] = !menuOpen
			c.Invalidate()
		})
	})

	if menuOpen && len(active) > 1 {
		p.buildRosterPopover(c, pal, msg, barKey+"-popover", *anchor, overlay.PlacementTop, 348, req.SessionID, active, p.selectedTask[req.SessionID], avatars, func() {
			p.ui.barMenuOpen[barKey] = false
		})
	}
}
