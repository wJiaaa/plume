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

type runsSnapshot struct {
	lastText    string
	nextText    string
	hasNext     bool
	lastSessID  string
	hasLastSess bool
	errText     string
	hasErr      bool
}

func (p *Plugin) buildScheduleRow(
	r ui.Reader[theme.Palette],
	readText func() uiText,
	keyPrefix string,
	initialTask domain.Task,
	draft *taskCardDraft,
) {
	taskID := initialTask.ID
	inkFaintCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Key(keyPrefix+"-row").Style(
		s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(theme.Space12),
	).Children(func() {
		ui.DynamicOn(func() bool { return readText().English }, func(bool) {
			t := ui.Untrack(readText)
			form.Segmented(keyPrefix+"-kind", draft.kindSig, []string{t.Daily, t.Every}, false, false, func(kindIdx int) {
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
		})

		type kindFieldKey struct {
			kind int
			en   bool
		}
		ui.DynamicOn(func() kindFieldKey {
			return kindFieldKey{kind: draft.kindSig.Get(), en: readText().English}
		}, func(k kindFieldKey) {
			if k.kind == 1 {
				t := ui.Untrack(readText)
				form.NumberField(form.NumberFieldSpec{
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
			p.buildTimeField(r, readText, keyPrefix, initialTask, draft)
		})

		ui.Box().Style(s.Grow(1), s.MinWidth(0))

		ui.Text(func() string {
			_ = p.watchUI()
			cwdText := strings.TrimSpace(p.latestTask(taskID, initialTask).CWD)
			if cwdText == "" {
				return readText().NoWorkspace
			}
			return cwdText
		}).Style(s.Font("monospace"), s.FontSize(theme.FontSmall), s.TextColor(inkFaintCol))
	})
}

func (p *Plugin) buildCardRunsRow(r ui.Reader[theme.Palette], readText func() uiText, keyPrefix string, initialTask domain.Task) {
	taskID := initialTask.ID
	inkFaintCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	dangerCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })

	runsMemo := ui.NewMemo(func() runsSnapshot {
		_ = p.watchUI()
		t := readText()
		cur := p.latestTask(taskID, initialTask)
		now := p.now()
		nextStr, hasNext := describeNextRun(cur, now, t)
		errStr := strings.TrimSpace(cur.LastError)
		return runsSnapshot{
			lastText:    t.lastRunText(formatTimestampLocale(cur.LastRunAt, now, t)),
			nextText:    t.nextRunText(nextStr),
			hasNext:     hasNext,
			lastSessID:  cur.LastSessionID,
			hasLastSess: cur.LastSessionID != "" && p.lastSessionExists(cur.LastSessionID),
			errText:     t.failedBecause(errStr),
			hasErr:      errStr != "",
		}
	})

	ui.Row().Key(keyPrefix+"-runs").Style(
		s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(theme.Space12),
	).Children(func() {
		ui.Text(func() string { return runsMemo.Get().lastText }).Style(
			s.FontSize(theme.FontSmall), s.TextColor(inkFaintCol),
		)

		ui.Show(func() bool { return runsMemo.Get().hasNext }, func() {
			ui.Text(func() string { return runsMemo.Get().nextText }).Style(
				s.FontSize(theme.FontSmall), s.TextColor(inkFaintCol),
			)
		})

		ui.Show(func() bool { return runsMemo.Get().hasLastSess }, func() {
			action.IconButton(action.IconSpec{
				Key:         keyPrefix + "-open-last",
				Icon:        icons.ExternalLink,
				LabelFunc:   func() string { return readText().OpenLast },
				TooltipFunc: func() string { return readText().OpenLast },
				Size:        20,
				IconSize:    13,
				Tone:        action.IconToneGhost,
				ShrinkZero:  true,
				OnClick: func() {
					sid := ui.Untrack(runsMemo.Get).lastSessID
					if sid == "" {
						return
					}
					if st := p.Store(); st != nil {
						_, _ = st.MarkSeen(taskID)
					}
					p.openSession(sid)
					p.notifyUI()
				},
			})
		})

		ui.Show(func() bool { return runsMemo.Get().hasErr }, func() {
			ui.Text(func() string { return runsMemo.Get().errText }).Style(
				s.FontSize(theme.FontSmall), s.TextColor(dangerCol),
			)
		})
	})
}
