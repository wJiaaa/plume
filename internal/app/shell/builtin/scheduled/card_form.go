// card_form.go 管理定时任务卡片失焦即存草稿、每天/每隔分段切换、双下拉时间选择器（TimeField）与间隔数字输入。
package scheduled

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const maxIntervalMinutes = 60 * 24

var (
	hourOptions   = makeTwoDigitOptions(24)
	minuteOptions = makeTwoDigitOptions(60)
)

func makeTwoDigitOptions(count int) []string {
	out := make([]string, count)
	for i := 0; i < count; i++ {
		out[i] = fmt.Sprintf("%02d", i)
	}
	return out
}

type taskCardDraft struct {
	name            string
	prompt          string
	nameFocused     bool
	promptFocused   bool
	syncedUpdatedAt int64
	startingUntil   time.Time
	nameHandle      ui.Handle
	promptHandle    ui.Handle
	hourAnchor      ui.Handle
	minAnchor       ui.Handle
}

func (p *Plugin) draftForTask(task domain.Task) *taskCardDraft {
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
	}
	return d
}

// syncAndCommitOnBlur 在名称或提示词输入框失焦时立即保存改动，未聚焦时将存储中的最新值同步回草稿，并返回最新任务快照。
func (p *Plugin) syncAndCommitOnBlur(c *ui.Context, task domain.Task, draft *taskCardDraft) domain.Task {
	nameNow := draft.nameHandle.Focused(c)
	promptNow := draft.promptHandle.Focused(c)

	blurred := (draft.nameFocused && !nameNow) || (draft.promptFocused && !promptNow)
	if blurred {
		task = p.commitTextFields(task, draft)
	}
	if !nameNow {
		draft.name = task.Name
	}
	if !promptNow {
		draft.prompt = task.Prompt
	}
	draft.nameFocused = nameNow
	draft.promptFocused = promptNow
	draft.syncedUpdatedAt = task.UpdatedAt
	return task
}

// commitTextFields 将草稿中的名称和提示词立即写回存储；若为空串导致校验失败则恢复为存储中的合法值。
func (p *Plugin) commitTextFields(task domain.Task, draft *taskCardDraft) domain.Task {
	if draft == nil {
		return task
	}
	st := p.Store()
	if st == nil {
		return task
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
		return task
	}
	draft.name = updated.Name
	draft.prompt = updated.Prompt
	draft.syncedUpdatedAt = updated.UpdatedAt
	return updated
}

func (p *Plugin) updateTaskSchedule(task domain.Task, draft *taskCardDraft, kind domain.ScheduleKind, dailyTime string, intervalMinutes int) {
	st := p.Store()
	if st == nil {
		return
	}
	latest := task
	if cur, ok := st.Get(task.ID); ok {
		latest = cur
	}
	latest.Kind = kind
	latest.DailyTime = dailyTime
	latest.IntervalMinutes = intervalMinutes
	if updated, err := st.Update(latest); err == nil && draft != nil {
		draft.syncedUpdatedAt = updated.UpdatedAt
	}
}

func (p *Plugin) buildScheduleRow(
	c *ui.Context,
	pal theme.Palette,
	t uiText,
	keyPrefix string,
	task domain.Task,
	draft *taskCardDraft,
	reduced bool,
) {
	ui.Row(c.Key(keyPrefix + "-row")).FillWidth().Wrap().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
		kindIdx := 0
		if task.Kind == domain.ScheduleInterval {
			kindIdx = 1
		}
		if form.Segmented(c, pal, keyPrefix+"-kind", &kindIdx, []string{t.Daily, t.Every}, false, reduced) {
			if p.openTimeMenu != nil && p.openTimeMenu.taskID == task.ID {
				p.openTimeMenu = nil
			}
			if kindIdx == 1 {
				p.updateTaskSchedule(task, draft, domain.ScheduleInterval, task.DailyTime, domain.DefaultIntervalMinutes)
			} else {
				p.updateTaskSchedule(task, draft, domain.ScheduleDaily, domain.DefaultDailyTime, task.IntervalMinutes)
			}
			c.Invalidate()
		}

		if task.Kind == domain.ScheduleInterval {
			mins := task.IntervalMinutes
			if mins < 1 {
				mins = domain.DefaultIntervalMinutes
			}
			if mins > maxIntervalMinutes {
				mins = maxIntervalMinutes
			}
			form.NumberField(c, pal, form.NumberFieldSpec{
				Key:    keyPrefix + "-interval",
				Label:  t.IntervalMinutes,
				Value:  float64(mins),
				Min:    1,
				Max:    maxIntervalMinutes,
				Step:   1,
				Width:  76,
				Height: theme.HeightDefault,
				Unit:   t.Minutes,
				OnChange: func(v float64) {
					clamped := max(1, min(maxIntervalMinutes, int(v)))
					p.updateTaskSchedule(task, draft, domain.ScheduleInterval, task.DailyTime, clamped)
					c.Invalidate()
				},
			})
		} else {
			p.buildTimeField(c, pal, t, keyPrefix, task, draft)
		}

		ui.Box(c).Grow(1).MinWidth(0)

		cwdText := strings.TrimSpace(task.CWD)
		if cwdText == "" {
			cwdText = t.NoWorkspace
		}
		ui.Text(c, cwdText).Font("monospace").FontSize(theme.FontSmall).TextColor(pal.InkFaint)
	})
}

func splitDailyTime(raw string) (hour, minute string) {
	h, m, _, err := domain.ParseDailyTime(raw)
	if err != nil {
		return "00", "00"
	}
	return fmt.Sprintf("%02d", h), fmt.Sprintf("%02d", m)
}

func (p *Plugin) buildTimeField(
	c *ui.Context,
	pal theme.Palette,
	t uiText,
	keyPrefix string,
	task domain.Task,
	draft *taskCardDraft,
) {
	hour, minute := splitDailyTime(task.DailyTime)
	hourOpen := p.openTimeMenu != nil && p.openTimeMenu.taskID == task.ID && p.openTimeMenu.part == timePartHour
	minOpen := p.openTimeMenu != nil && p.openTimeMenu.taskID == task.ID && p.openTimeMenu.part == timePartMinute

	ui.Row(c.Key(keyPrefix + "-time")).AlignItems(ui.Center).Gap(theme.Space4).Shrink(0).Children(func() {
		buildTimeSelectTrigger(c, pal, keyPrefix+"-hour", t.hoursAriaLabel(), hour, hourOpen, &draft.hourAnchor, func() {
			if hourOpen {
				p.openTimeMenu = nil
			} else {
				p.openTimeMenu = &openTimePicker{taskID: task.ID, part: timePartHour, justOpened: true}
			}
			c.Invalidate()
		})
		ui.Text(c, ":").FontSize(theme.FontControl).TextColor(pal.InkFaint).SingleLine()
		buildTimeSelectTrigger(c, pal, keyPrefix+"-min", t.minutesAriaLabel(), minute, minOpen, &draft.minAnchor, func() {
			if minOpen {
				p.openTimeMenu = nil
			} else {
				p.openTimeMenu = &openTimePicker{taskID: task.ID, part: timePartMinute, justOpened: true}
			}
			c.Invalidate()
		})
	})
}

func buildTimeSelectTrigger(
	c *ui.Context,
	pal theme.Palette,
	key, label, value string,
	open bool,
	anchor *ui.Handle,
	onClick func(),
) {
	btn := ui.ButtonBase(c.Key(key)).Height(theme.HeightDefault).
		Padding(0, theme.Space10, 0, theme.Space12).Radius(pal.RBtn).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Label(label).Expanded(open).Bind(anchor)

	bg := pal.Card
	if open || btn.Hovered() {
		bg = pal.CardHover
	}
	pal.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, value).FontSize(theme.FontControl).FontFeatures("tnum").TextColor(pal.Ink).SingleLine()
			ic := ui.Icon(c, icons.ChevronDown).Size(13, 13).TextColor(pal.InkFaint).Shrink(0)
			if open {
				ic.Rotate(180)
			}
		})
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
}

func (p *Plugin) buildTimeFieldPopover(c *ui.Context, pal theme.Palette, t uiText, tasks []domain.Task) {
	if p.openTimeMenu == nil {
		return
	}
	active := *p.openTimeMenu
	var target domain.Task
	found := false
	for _, item := range tasks {
		if item.ID == active.taskID {
			target = item
			found = true
			break
		}
	}
	if !found || target.Kind != domain.ScheduleDaily {
		p.openTimeMenu = nil
		return
	}
	draft := p.drafts[target.ID]
	if draft == nil {
		p.openTimeMenu = nil
		return
	}

	curHour, curMin := splitDailyTime(target.DailyTime)
	options := hourOptions
	selected := curHour
	anchor := draft.hourAnchor
	label := t.hoursAriaLabel()
	popKey := "sched-time-pop-" + target.ID + "-h"
	if active.part == timePartMinute {
		options = minuteOptions
		selected = curMin
		anchor = draft.minAnchor
		label = t.minutesAriaLabel()
		popKey = "sched-time-pop-" + target.ID + "-m"
	}

	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key:          popKey,
		AnchorHandle: anchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        96,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        label,
		OnClose: func() {
			p.openTimeMenu = nil
			c.Invalidate()
		},
		Body: func(_ ui.Element) {
			scrollSelected := active.justOpened
			if p.openTimeMenu != nil && p.openTimeMenu.justOpened {
				p.openTimeMenu.justOpened = false
			}
			for _, opt := range options {
				val := opt
				item := overlay.MenuItem(c, pal, overlay.MenuItemSpec{
					Key:       popKey + "-" + val,
					Title:     val,
					Monospace: true,
					Selected:  val == selected,
					OnClick: func() {
						nextTime := val + ":" + curMin
						if active.part == timePartMinute {
							nextTime = curHour + ":" + val
						}
						p.openTimeMenu = nil
						p.updateTaskSchedule(target, draft, domain.ScheduleDaily, nextTime, target.IntervalMinutes)
						c.Invalidate()
					},
				})
				if scrollSelected && val == selected {
					item.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter})
				}
			}
		},
	})
}
