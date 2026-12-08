// card_form.go 管理定时任务卡片失焦即存草稿、每天/每隔分段切换与间隔数字输入。
package scheduled

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const maxIntervalMinutes = 60 * 24

type taskCardDraft struct {
	name            string
	prompt          string
	nameFocused     bool
	promptFocused   bool
	syncedUpdatedAt int64
	startingUntil   time.Time

	nameEl     ui.Element
	promptEl   ui.Element
	hourAnchor ui.Element
	minAnchor  ui.Element

	nameSig     *ui.Signal[string]
	promptSig   *ui.Signal[string]
	focusSig    *ui.Signal[string]
	kindSig     *ui.Signal[int]
	intervalSig *ui.Signal[float64]
	enabledSig  *ui.Signal[bool]
	startingSig *ui.Signal[bool]
	litSig      *ui.Signal[bool]
}

func clampIntervalMinutes(mins int) int {
	if mins < 1 {
		return domain.DefaultIntervalMinutes
	}
	if mins > maxIntervalMinutes {
		return maxIntervalMinutes
	}
	return mins
}

func scheduleKindIdx(kind domain.ScheduleKind) int {
	if kind == domain.ScheduleInterval {
		return 1
	}
	return 0
}

func (p *Plugin) mountDraftForTask(task domain.Task, now time.Time, initialLit bool) *taskCardDraft {
	if p.drafts == nil {
		p.drafts = map[string]*taskCardDraft{}
	}
	d := p.drafts[task.ID]
	if d == nil {
		d = &taskCardDraft{
			name:            task.Name,
			prompt:          task.Prompt,
			syncedUpdatedAt: task.UpdatedAt,
		}
		p.drafts[task.ID] = d
	} else {
		if !d.nameFocused {
			d.name = task.Name
		}
		if !d.promptFocused {
			d.prompt = task.Prompt
		}
		d.syncedUpdatedAt = task.UpdatedAt
	}
	starting := !d.startingUntil.IsZero() && now.Before(d.startingUntil)
	if !starting {
		d.startingUntil = time.Time{}
	}
	// 挂载期分配全新信号实例，避免在反应体内写旧信号触发 OwnedWrites。
	d.nameSig = ui.NewSignal(d.name)
	d.promptSig = ui.NewSignal(d.prompt)
	d.focusSig = ui.NewSignal("")
	d.kindSig = ui.NewSignal(scheduleKindIdx(task.Kind))
	d.intervalSig = ui.NewSignal(float64(clampIntervalMinutes(task.IntervalMinutes)))
	d.enabledSig = ui.NewSignal(task.Enabled)
	d.startingSig = ui.NewSignal(starting)
	d.litSig = ui.NewSignal(initialLit)
	return d
}

func (p *Plugin) syncDraftFromStore(task domain.Task, draft *taskCardDraft) {
	if draft == nil {
		return
	}
	if !draft.nameFocused {
		draft.name = task.Name
		if draft.nameSig != nil && draft.nameSig.Peek() != task.Name {
			draft.nameSig.Set(task.Name)
		}
	}
	if !draft.promptFocused {
		draft.prompt = task.Prompt
		if draft.promptSig != nil && draft.promptSig.Peek() != task.Prompt {
			draft.promptSig.Set(task.Prompt)
		}
	}
	if k := scheduleKindIdx(task.Kind); draft.kindSig != nil && draft.kindSig.Peek() != k {
		draft.kindSig.Set(k)
	}
	if mins := float64(clampIntervalMinutes(task.IntervalMinutes)); draft.intervalSig != nil && draft.intervalSig.Peek() != mins {
		draft.intervalSig.Set(mins)
	}
	if draft.enabledSig != nil && draft.enabledSig.Peek() != task.Enabled {
		draft.enabledSig.Set(task.Enabled)
	}
	draft.syncedUpdatedAt = task.UpdatedAt
}

// commitTextFields 将草稿中的名称和提示词立即写回存储；若为空串导致校验失败则恢复为存储中的合法值。
func (p *Plugin) commitTextFields(taskID string, draft *taskCardDraft) domain.Task {
	st := p.Store()
	if st == nil {
		return domain.Task{ID: taskID}
	}
	task, ok := st.Get(taskID)
	if !ok || draft == nil {
		return task
	}
	if draft.nameSig != nil {
		draft.name = draft.nameSig.Peek()
	}
	if draft.promptSig != nil {
		draft.prompt = draft.promptSig.Peek()
	}
	if draft.name == task.Name && draft.prompt == task.Prompt {
		return task
	}
	next := task
	next.Name = draft.name
	next.Prompt = draft.prompt
	updated, err := st.Update(next)
	if err != nil {
		draft.name = task.Name
		draft.prompt = task.Prompt
		if draft.nameSig != nil {
			draft.nameSig.Set(task.Name)
		}
		if draft.promptSig != nil {
			draft.promptSig.Set(task.Prompt)
		}
		return task
	}
	draft.name = updated.Name
	draft.prompt = updated.Prompt
	if draft.nameSig != nil && draft.nameSig.Peek() != updated.Name {
		draft.nameSig.Set(updated.Name)
	}
	if draft.promptSig != nil && draft.promptSig.Peek() != updated.Prompt {
		draft.promptSig.Set(updated.Prompt)
	}
	draft.syncedUpdatedAt = updated.UpdatedAt
	return updated
}

func (p *Plugin) updateTaskSchedule(taskID string, draft *taskCardDraft, kind domain.ScheduleKind, dailyTime string, intervalMinutes int) {
	st := p.Store()
	if st == nil {
		return
	}
	latest, ok := st.Get(taskID)
	if !ok {
		return
	}
	latest.Kind = kind
	latest.DailyTime = dailyTime
	latest.IntervalMinutes = intervalMinutes
	if updated, err := st.Update(latest); err == nil && draft != nil {
		draft.syncedUpdatedAt = updated.UpdatedAt
	}
}

func (p *Plugin) buildScheduleRow(
	pal theme.Palette,
	t uiText,
	keyPrefix string,
	initialTask domain.Task,
	draft *taskCardDraft,
	reduced bool,
) {
	taskID := initialTask.ID
	ui.Row().Key(keyPrefix+"-row").Style(
		s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(theme.Space12),
	).Children(func() {
		form.Segmented(pal, keyPrefix+"-kind", draft.kindSig, []string{t.Daily, t.Every}, false, reduced, func(kindIdx int) {
			if p.openTimeMenu != nil && p.openTimeMenu.taskID == taskID {
				p.openTimeMenu = nil
				p.notifyOverlay()
			}
			cur := p.latestTask(taskID, initialTask)
			if kindIdx == 1 {
				draft.intervalSig.Set(float64(domain.DefaultIntervalMinutes))
				p.updateTaskSchedule(taskID, draft, domain.ScheduleInterval, cur.DailyTime, domain.DefaultIntervalMinutes)
			} else {
				p.updateTaskSchedule(taskID, draft, domain.ScheduleDaily, domain.DefaultDailyTime, cur.IntervalMinutes)
			}
			p.notifyUI()
		})

		ui.DynamicOn(draft.kindSig.Get, func(kindIdx int) {
			if kindIdx == 1 {
				form.NumberField(pal, form.NumberFieldSpec{
					Key:    keyPrefix + "-interval",
					Label:  t.IntervalMinutes,
					Value:  draft.intervalSig,
					Min:    1,
					Max:    maxIntervalMinutes,
					Step:   1,
					Width:  76,
					Height: theme.HeightDefault,
					Unit:   t.Minutes,
					OnChange: func(v float64) {
						clamped := max(1, min(maxIntervalMinutes, int(v)))
						cur := p.latestTask(taskID, initialTask)
						p.updateTaskSchedule(taskID, draft, domain.ScheduleInterval, cur.DailyTime, clamped)
						p.notifyUI()
					},
				})
				return
			}
			p.buildTimeField(pal, t, keyPrefix, initialTask, draft)
		})

		ui.Box().Style(s.Grow(1), s.MinWidth(0))

		ui.Text(func() string {
			_ = p.watchUI()
			cwdText := strings.TrimSpace(p.latestTask(taskID, initialTask).CWD)
			if cwdText == "" {
				return t.NoWorkspace
			}
			return cwdText
		}).Style(s.Font("monospace"), s.FontSize(theme.FontSmall), s.TextColor(pal.InkFaint))
	})
}

func (p *Plugin) buildCardRunsRow(pal theme.Palette, t uiText, keyPrefix string, initialTask domain.Task) {
	taskID := initialTask.ID
	ui.Dynamic(func() {
		_ = p.watchUI()
		cur := p.latestTask(taskID, initialTask)
		now := p.now()
		ui.Row().Key(keyPrefix+"-runs").Style(
			s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(theme.Space12),
		).Children(func() {
			ui.Text(t.lastRunText(formatTimestampLocale(cur.LastRunAt, now, t))).Style(
				s.FontSize(theme.FontSmall), s.TextColor(pal.InkFaint),
			)

			if nextStr, ok := describeNextRun(cur, now, t); ok {
				ui.Text(t.nextRunText(nextStr)).Style(
					s.FontSize(theme.FontSmall), s.TextColor(pal.InkFaint),
				)
			}

			if cur.LastSessionID != "" && p.lastSessionExists(cur.LastSessionID) {
				sid := cur.LastSessionID
				tid := cur.ID
				action.IconButton(pal, action.IconSpec{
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
						p.notifyUI()
					},
				})
			}

			if errStr := strings.TrimSpace(cur.LastError); errStr != "" {
				ui.Text(t.failedBecause(errStr)).Style(
					s.FontSize(theme.FontSmall), s.TextColor(pal.Danger),
				)
			}
		})
	})
}
