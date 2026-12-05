// card.go 实现定时任务页面的新建草稿卡与既有任务卡片布局（状态徽章、内联名称、开关、立即运行、删除与跳转上次会话）。
package scheduled

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildNewTaskCard(c *ui.Context, pal theme.Palette, t uiText, reduced bool) {
	p.uiMu.Lock()
	draft := p.newDraft
	p.uiMu.Unlock()
	if draft == nil {
		return
	}
	keyPrefix := "sched-new"

	ui.Column(c.Key(keyPrefix+"-card")).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space10).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.Accent.Alpha(theme.Lerp(0.35, 0.45, pal.DarkMix))).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Icon(c, icons.Plus).Size(14, 14).TextColor(pal.Accent).Shrink(0)
			ui.Text(c, t.NewCardTitle).FontSize(theme.FontTitle).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).Grow(1).MinWidth(0)
		})

		p.buildDraftFields(c, pal, t, keyPrefix, draft, reduced, func() {
			p.commitNewTaskDraft(c, t, draft)
		}, nil)

		if draft.errText != "" {
			ui.Text(c, draft.errText).FontSize(theme.FontCaption).TextColor(pal.Danger)
		}

		ui.Row(c).FillWidth().Justify(ui.End).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			action.Button(c, pal, action.ButtonSpec{
				Key:   keyPrefix + "-cancel",
				Label: t.CancelBtn,
				Tone:  action.ToneGhost,
				Size:  action.SizeSM,
				OnClick: func() {
					p.uiMu.Lock()
					p.creatingNew = false
					p.newDraft = nil
					p.uiMu.Unlock()
					c.Invalidate()
				},
			})
			action.Button(c, pal, action.ButtonSpec{
				Key:   keyPrefix + "-create",
				Label: t.CreateBtn,
				Icon:  icons.Check,
				Tone:  action.TonePrimary,
				Size:  action.SizeSM,
				OnClick: func() {
					p.commitNewTaskDraft(c, t, draft)
				},
			})
		})
	})
}

func (p *Plugin) buildTaskCard(c *ui.Context, pal theme.Palette, t uiText, task domain.Task, now time.Time, reduced bool) {
	draft := p.draftForTask(task)
	keyPrefix := "sched-card-" + task.ID
	waitingApproval := p.sessionHasPendingApproval(task.LastSessionID)
	taskRunning := task.LastStatus == domain.StatusRunning ||
		(task.LastSessionID != "" && p.app != nil && p.isSessionBusyOnUI(p.app, task.LastSessionID))

	badgeText := statusLabel(t, task.LastStatus)
	badgeTone := statusBadgeTone(task.LastStatus)
	if waitingApproval {
		badgeText = t.StatusWaitingApproval
		badgeTone = display.BadgeWarning
	}

	ui.Column(c.Key(keyPrefix)).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space10).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		// 1. 头部行：状态徽章 + 内联名称输入框 + 启用开关 + ▶ 立即运行一次 + 删除按钮。
		ui.Row(c.Key(keyPrefix + "-hdr")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
			display.Badge(c, pal, display.BadgeSpec{
				Key:  keyPrefix + "-status",
				Text: badgeText,
				Tone: badgeTone,
				Dot:  true,
			})

			ui.Box(c).Grow(1).MinWidth(140).Children(func() {
				prevName := draft.name
				form.TextField(c, pal, form.TextFieldSpec{
					BoxKey:      keyPrefix + "-name-box",
					InputKey:    keyPrefix + "-name",
					Value:       &draft.name,
					Label:       t.NamePlaceholder,
					Placeholder: t.NamePlaceholder,
					Height:      theme.HeightMD,
					Handle:      &draft.nameHandle,
					OnTextKey: func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter {
							draft.name = k.Text()
							p.commitTaskDraft(c, t, task, draft)
							return true
						}
						return false
					},
				})
				if draft.name != prevName {
					draft.dirty = true
					draft.errText = ""
				}
			})

			form.Switch(c, pal, keyPrefix+"-enabled", t.EnabledLabel, task.Enabled, reduced, func(on bool) {
				if st := p.Store(); st != nil {
					if updated, err := st.SetEnabled(task.ID, on); err == nil && !draft.dirty {
						draft.syncedUpdatedAt = updated.UpdatedAt
					}
					c.Invalidate()
				}
			})

			action.Button(c, pal, action.ButtonSpec{
				Key:      keyPrefix + "-run",
				Label:    t.RunNowBtn,
				Icon:     icons.Play,
				Tone:     action.ToneOutline,
				Size:     action.SizeSM,
				Disabled: taskRunning || waitingApproval,
				OnClick: func() {
					runTask := task
					if draft.dirty {
						updated, ok := p.commitTaskDraft(c, t, task, draft)
						if !ok {
							return
						}
						runTask = updated
					}
					p.triggerRunNowFromUI(runTask)
					c.Invalidate()
				},
			})

			action.IconButton(c, pal, action.IconSpec{
				Key:     keyPrefix + "-delete",
				Icon:    icons.Trash2,
				Label:   t.DeleteTip,
				Tooltip: t.DeleteTip,
				Size:    theme.HeightMD,
				Tone:    action.IconToneDangerHover,
				OnClick: func() {
					if st := p.Store(); st != nil {
						if err := st.Delete(task.ID); err == nil {
							p.uiMu.Lock()
							delete(p.drafts, task.ID)
							p.uiMu.Unlock()
							c.Invalidate()
						}
					}
				},
			})
		})

		// 2. 提示词与项目/频率配置区。
		p.buildDraftPromptAndSchedule(c, pal, t, keyPrefix, draft, reduced, func() {
			p.commitTaskDraft(c, t, task, draft)
		}, func() {
			p.commitTaskDraft(c, t, task, draft)
		})

		// 3. 校验错误或上次运行失败详情。
		if draft.errText != "" {
			ui.Text(c, draft.errText).FontSize(theme.FontCaption).TextColor(pal.Danger)
		}
		if task.LastStatus == domain.StatusFailed && strings.TrimSpace(task.LastError) != "" {
			ui.Row(c.Key(keyPrefix + "-lasterr")).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Icon(c, icons.CircleAlert).Size(12, 12).TextColor(pal.Danger).Shrink(0)
				ui.Text(c, clipRunes(task.LastError, 180)).FontSize(theme.FontCaption).TextColor(pal.Danger).Grow(1).MinWidth(0)
			})
		}

		// 4. 底部元信息行：最近运行时间、下次计划、跳转上次会话、保存/撤销按钮。
		ui.Row(c.Key(keyPrefix+"-footer")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().
			Padding(theme.Space6, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(theme.Space10).Wrap().Children(func() {
				lastText := t.LastRunNever
				if task.LastRunAt > 0 {
					lastText = t.LastRunPrefix + formatTimestampShort(task.LastRunAt, now)
				}
				ui.Text(c, lastText).FontSize(theme.FontLabel).TextColor(pal.InkFaint).SingleLine()

				if next, ok := domain.ScheduledNextRunAt(task, now); ok {
					ui.Text(c, t.NextRunPrefix+formatNextRunShort(t, next, now)).
						FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine()
				}
				if task.LastSessionID != "" {
					sid := task.LastSessionID
					tid := task.ID
					action.Button(c, pal, action.ButtonSpec{
						Key:   keyPrefix + "-open-sess",
						Label: t.OpenLastSessionBtn,
						Icon:  icons.ArrowUpRight,
						Tone:  action.ToneGhost,
						Size:  action.SizeXS,
						OnClick: func() {
							if st := p.Store(); st != nil {
								_, _ = st.MarkSeen(tid)
							}
							p.openSession(sid)
						},
					})
				}
			})

			if draft.dirty {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).Shrink(0).Children(func() {
					action.Button(c, pal, action.ButtonSpec{
						Key:   keyPrefix + "-reset",
						Label: t.ResetBtn,
						Tone:  action.ToneGhost,
						Size:  action.SizeSM,
						OnClick: func() {
							syncDraftFields(draft, task)
							c.Invalidate()
						},
					})
					action.Button(c, pal, action.ButtonSpec{
						Key:   keyPrefix + "-save",
						Label: t.SaveBtn,
						Icon:  icons.Check,
						Tone:  action.TonePrimary,
						Size:  action.SizeSM,
						OnClick: func() {
							p.commitTaskDraft(c, t, task, draft)
						},
					})
				})
			}
		})
	})
}

func statusBadgeTone(st domain.RunStatus) display.BadgeTone {
	switch st {
	case domain.StatusRunning:
		return display.BadgeInfo
	case domain.StatusDone:
		return display.BadgeSuccess
	case domain.StatusFailed:
		return display.BadgeDanger
	default:
		return display.BadgeNeutral
	}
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
	// 1. 未结束的子智能体（经 ChildTasks / Waiters 或会话列表中未结束的 subagent 子会话识别）。
	if a.AgentRuntime.ChildTasks != nil {
		if cnt, _ := a.AgentRuntime.ChildTasks.PendingSummary(cleanID); cnt > 0 {
			return true
		}
	}
	if a.AgentRuntime.Waiters != nil {
		if cnt, _ := a.AgentRuntime.Waiters.PendingSummary(cleanID); cnt > 0 {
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
	// 2. 运行中的一次性后台命令（显式排除 monitor、dev server(Standing/Advertised) 与 schedule_wakeup）。
	if a.AgentRuntime.BgJobs != nil {
		for _, job := range a.AgentRuntime.BgJobs.List(cleanID) {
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
		if a.Bus.HasPendingApprovalForSession != nil && a.Bus.HasPendingApprovalForSession(target) {
			return true
		}
		for _, pa := range a.Approvals {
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
