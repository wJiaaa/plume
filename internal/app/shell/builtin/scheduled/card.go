// card.go 实现与旧版 Electron ScheduledView 对齐的定时任务卡片布局：
// 顶行（时钟图标 + 透明内联名称 + 运行/等待状态 + 立即运行图标钮 + 开关 + 删除确认钮）、
// 正文（提示词多行框 + 每天/每隔分段与时间/间隔控件 + 工作区路径 + 上次/下次运行与打开上次会话/失败原因）。
package scheduled

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildTaskCard(c *ui.Context, pal theme.Palette, t uiText, task domain.Task, now time.Time, reduced bool) {
	draft := p.draftForTask(task)
	keyPrefix := "sched-card-" + task.ID

	// 处理名称与提示词的失焦即时保存与外部状态同步，并获取最新任务快照避免同帧覆盖。
	task = p.syncAndCommitOnBlur(c, task, draft)

	waitingApproval := p.sessionHasPendingApproval(task.LastSessionID)
	taskRunning := task.LastStatus == domain.StatusRunning ||
		(task.LastSessionID != "" && p.app != nil && p.isSessionBusyOnUI(p.app, task.LastSessionID))
	showStatus := waitingApproval || taskRunning

	cardBg := pal.Shell.MixOklab(pal.Card, 0.40)
	card := ui.Column(c.Key(keyPrefix)).FillWidth().Radius(pal.RBtn).Background(cardBg).Clip()

	// 刚新建或从 ScheduledAlert「查看」跳转过来：滚入视野并亮起强调色边框 1200ms。
	if p.focusTaskID == task.ID {
		p.focusTaskID = ""
		p.litTaskID = task.ID
		p.litUntil = c.Now().Add(scheduledFocusLitDur)
		p.scheduleRepaintAfter(scheduledFocusLitDur)
		var scrollAnim *ui.Animation
		if !reduced {
			smooth := ui.Smooth
			scrollAnim = &smooth
		}
		card.ScrollIntoView(ui.ScrollIntoViewOptions{
			Block:     ui.ScrollNearest,
			Animation: scrollAnim,
		})
	}

	isLit := p.litTaskID == task.ID && c.Now().Before(p.litUntil)
	if p.litTaskID == task.ID && !isLit {
		p.litTaskID = ""
		p.litUntil = time.Time{}
	}
	targetBorder := pal.Line
	if isLit {
		targetBorder = pal.Accent
	}
	borderCol := pal.AnimateColor(card, "sched-card-border", targetBorder, ui.Animation{
		Duration: 300 * time.Millisecond,
		Ease:     anim.EasePlumeSoft,
	})
	card.Border(1, borderCol)

	if !reduced {
		pal.Motion(card, ui.ElementTransition{
			Duration: 120 * time.Millisecond,
			Ease:     theme.EasePlumeOut,
			Enter:    &ui.Motion{Y: 4, Opacity: 0},
		})
	}

	starting := !draft.startingUntil.IsZero() && c.Now().Before(draft.startingUntil)
	if !draft.startingUntil.IsZero() && !starting {
		draft.startingUntil = time.Time{}
	}

	card.Children(func() {
		// 1. 卡片头部行：时钟图标 + 透明无框名称输入 + (运行中/等待处理状态) + ▶ 立即运行 + 开关 + 删除确认钮。
		ui.Row(c.Key(keyPrefix+"-hdr")).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).
			Padding(theme.Space10, theme.Space16).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Icon(c, icons.Clock).Size(14, 14).TextColor(pal.InkMuted).Shrink(0)

			ui.TextInputBase(c.Key(keyPrefix+"-name"), &draft.name).
				Grow(1).MinWidth(0).
				FontSize(theme.FontBody).TextColor(pal.Ink).
				Label(t.NameAriaLabel).
				Bind(&draft.nameHandle).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() }).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter {
						draft.name = k.Text()
						p.commitTextFields(task, draft)
						draft.nameHandle.CancelFocus(c)
						c.Invalidate()
						return true
					}
					return false
				})

			if showStatus {
				statusRow := ui.Row(c.Key(keyPrefix + "-status")).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0)
				if !reduced {
					pal.Motion(statusRow, ui.ElementTransition{
						Duration: 120 * time.Millisecond,
						Ease:     theme.EasePlumeOut,
						Enter:    &ui.Motion{Y: 4, Opacity: 0},
					})
				}
				statusRow.Children(func() {
					ui.Box(c).Size(14, 14).Center().Shrink(0).Children(func() {
						if waitingApproval {
							feedback.StatusDot(c, 7, pal.Warning, false)
						} else {
							anim.DrawPlumeBreathe(c, 12, pal.Accent, pal.Violet, reduced)
						}
					})
					statusText := t.Running
					if waitingApproval {
						statusText = t.Waiting
					}
					ui.Text(c, statusText).FontSize(theme.FontSmall).TextColor(pal.InkMuted).SingleLine()
				})
			}

			action.IconButton(c, pal, action.IconSpec{
				Key:        keyPrefix + "-run",
				Icon:       icons.PlayOutline,
				Label:      t.RunNow,
				Tooltip:    t.RunNow,
				Size:       theme.HeightCompact,
				IconSize:   12,
				Radius:     pal.RBtn,
				Tone:       action.IconToneGhost,
				Disabled:   starting,
				ShrinkZero: true,
				OnClick: func() {
					runTask := p.commitTextFields(task, draft)
					draft.startingUntil = c.Now().Add(scheduledRunCooldownDur)
					p.scheduleRepaintAfter(scheduledRunCooldownDur)
					p.triggerRunNowFromUI(runTask)
					c.Invalidate()
				},
			})

			form.Switch(c, pal, keyPrefix+"-enabled", t.EnabledAriaLabel, task.Enabled, reduced, func(on bool) {
				if st := p.Store(); st != nil {
					if updated, err := st.SetEnabled(task.ID, on); err == nil {
						draft.syncedUpdatedAt = updated.UpdatedAt
					}
					c.Invalidate()
				}
			})

			action.IconButton(c, pal, action.IconSpec{
				Key:        keyPrefix + "-delete",
				Icon:       icons.Trash2,
				Label:      t.deleteOne(task.Name),
				Tooltip:    t.deleteOne(task.Name),
				Size:       theme.HeightXS,
				IconSize:   13,
				Radius:     pal.RBtn,
				Tone:       action.IconToneDangerHover,
				ShrinkZero: true,
				OnClick: func() {
					p.openTimeMenu = nil
					p.confirmDelete = &pendingDeleteConfirm{
						taskID:   task.ID,
						taskName: task.Name,
					}
					c.Invalidate()
				},
			})
		})

		// 2. 卡片正文：提示词多行框 + 调度行（分段器 + 时间/间隔 + 工作区路径）+ 运行记录行。
		ui.Column(c.Key(keyPrefix+"-body")).FillWidth().Gap(theme.Space12).
			Padding(theme.Space12, theme.Space16).Children(func() {
			// 2a. 提示词字段（.scheduled-field + .plume-textarea-shell，点击标签或留白均可聚焦输入区）。
			ui.Column(c.Key(keyPrefix + "-prompt-wrap")).FillWidth().Gap(theme.Space6).Children(func() {
				lbl := ui.Text(c, t.PromptLabel).FontSize(theme.FontSmall).TextColor(pal.InkMuted)
				lbl.HandleInput(func(ev ui.InputEvent) bool {
					if ev.Kind == ui.InputPointerDown {
						draft.promptHandle.Focus(c)
						return true
					}
					return false
				})
				pbox := ui.Box(c.Key(keyPrefix+"-prompt-box")).FillWidth().
					Padding(theme.Space12, theme.Space16).Radius(pal.RBtn).Background(pal.Card)
				pborder := pal.LineSoft
				if draft.promptHandle.Focused(c) {
					pborder = pal.InkFaint.Alpha(0.55)
				}
				pal.HoverWith(pbox.Border(1, pborder), motion.FieldFocus())
				pbox.HandleInput(func(ev ui.InputEvent) bool {
					if ev.Kind == ui.InputPointerDown && !draft.promptHandle.Focused(c) {
						draft.promptHandle.Focus(c)
					}
					return false
				})
				pbox.Children(func() {
					ta := ui.TextAreaBase(c.Key(keyPrefix+"-prompt"), &draft.prompt).
						FillWidth().MinHeight(44).MaxHeight(140).
						Label(t.PromptLabel).
						FontSize(theme.FontControl).LineHeight(1.625).
						TextColor(pal.Ink).
						Bind(&draft.promptHandle).
						ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
					layout.ProtectInnerScroll(c, ta)
				})
			})

			// 2b. 调度配置 + 右侧只读工作区路径（.scheduled-row）。
			p.buildScheduleRow(c, pal, t, keyPrefix, task, draft, reduced)

			// 2c. 运行记录行（上次运行 + 下次运行/已停用 + 打开上次会话图标钮 + 失败原因）。
			ui.Row(c.Key(keyPrefix + "-runs")).FillWidth().Wrap().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
				ui.Text(c, t.lastRunText(formatTimestampLocale(task.LastRunAt, now, t))).
					FontSize(theme.FontSmall).TextColor(pal.InkFaint)

				if nextStr, ok := describeNextRun(task, now, t); ok {
					ui.Text(c, t.nextRunText(nextStr)).
						FontSize(theme.FontSmall).TextColor(pal.InkFaint)
				}

				if task.LastSessionID != "" && p.lastSessionExists(task.LastSessionID) {
					sid := task.LastSessionID
					tid := task.ID
					action.IconButton(c, pal, action.IconSpec{
						Key:        keyPrefix + "-open-last",
						Icon:       icons.ExternalLink,
						Label:      t.OpenLast,
						Tooltip:    t.OpenLast,
						Size:       20,
						IconSize:   13,
						Radius:     pal.RSM,
						Tone:       action.IconToneGhost,
						ShrinkZero: true,
						OnClick: func() {
							if st := p.Store(); st != nil {
								_, _ = st.MarkSeen(tid)
							}
							p.openSession(sid)
						},
					})
				}

				if errStr := strings.TrimSpace(task.LastError); errStr != "" {
					ui.Text(c, t.failedBecause(errStr)).
						FontSize(theme.FontSmall).TextColor(pal.Danger)
				}
			})
		})
	})
}

func (p *Plugin) lastSessionExists(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return false
	}
	if p.app == nil {
		return true
	}
	if _, ok := p.app.FindSession(sid); ok {
		return true
	}
	return p.app.Views != nil && p.app.Views[sid] != nil
}

// isSessionBusyOnUI 判断定时任务目标会话是否仍未闲置（用于不叠跑守卫）：
// 纳入主会话自身在跑、该会话未结束的子智能体以及运行中的一次性后台命令（排除 monitor、dev server 与 schedule_wakeup）。
func (p *Plugin) isSessionBusyOnUI(a *state.App, sid string) bool {
	cleanID := strings.TrimSpace(sid)
	if a == nil || cleanID == "" {
		return false
	}
	if a.IsRunning(cleanID) {
		return true
	}
	if a.RT.ChildTasks != nil {
		if cnt, _ := a.RT.ChildTasks.PendingSummary(cleanID); cnt > 0 {
			return true
		}
	}
	if a.RT.Waiters != nil {
		if cnt, _ := a.RT.Waiters.PendingSummary(cleanID); cnt > 0 {
			return true
		}
	}
	for _, s := range a.Sessions {
		if s.ParentSessionID == cleanID && isSubagentSession(s.Owner, s.Kind) {
			if a.IsRunning(s.ID) || p.isSessionTrackedRunning(s.ID) {
				return true
			}
		}
	}
	if a.RT.BgJobs != nil {
		for _, job := range a.RT.BgJobs.List(cleanID) {
			if job.FinishedAt != nil {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(string(job.Status)))
			if st != "running" && st != "stopping" {
				continue
			}
			if job.Standing || strings.EqualFold(strings.TrimSpace(string(job.Kind)), "monitor") || len(job.Advertised) > 0 {
				continue
			}
			if strings.Contains(strings.ToLower(job.Command), "schedule_wakeup") {
				continue
			}
			return true
		}
	}
	return false
}

// sessionHasPendingApproval 报告目标会话（或其直属子智能体）当前是否存在待处理的审批或问答请求。
func (p *Plugin) sessionHasPendingApproval(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if p == nil || p.app == nil || sid == "" {
		return false
	}
	a := p.app
	matches := func(target string) bool {
		if target == "" {
			return false
		}
		if p.shellHost.HasPendingApprovalForSession != nil && p.shellHost.HasPendingApprovalForSession(target) {
			return true
		}
		for _, pa := range a.Overlays.Approvals {
			if pa == nil {
				continue
			}
			if pa.Req.SessionID == target || (pa.HumanReq != nil && pa.HumanReq.SessionID == target) {
				return true
			}
		}
		return false
	}
	if matches(sid) {
		return true
	}
	for _, s := range a.Sessions {
		if s.ParentSessionID == sid && isSubagentSession(s.Owner, s.Kind) && matches(s.ID) {
			return true
		}
	}
	return false
}

func isSubagentSession(owner, kind string) bool {
	return strings.EqualFold(strings.TrimSpace(owner), "plume.subagents") ||
		strings.EqualFold(strings.TrimSpace(kind), "subagent")
}
