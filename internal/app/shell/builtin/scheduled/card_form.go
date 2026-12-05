// card_form.go 管理定时任务卡片内联编辑草稿、提示词输入、绑定项目下拉与每日/间隔频率控件及校验提交。
package scheduled

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

type taskCardDraft struct {
	name            string
	prompt          string
	projectID       string
	cwd             string
	kind            domain.ScheduleKind
	dailyTime       string
	intervalMinutes int
	projectMenuOpen bool
	dirty           bool
	errText         string
	syncedUpdatedAt int64
	nameHandle      ui.Handle
	promptHandle    ui.Handle
	timeHandle      ui.Handle
}

func (p *Plugin) beginNewTaskDraft() {
	p.uiMu.Lock()
	defer p.uiMu.Unlock()
	p.creatingNew = true
	if p.newDraft == nil {
		p.newDraft = &taskCardDraft{
			kind:            domain.ScheduleDaily,
			dailyTime:       domain.DefaultDailyTime,
			intervalMinutes: domain.DefaultIntervalMinutes,
		}
		if p.app != nil {
			if proj := p.app.CurrentProject(); proj != nil {
				p.newDraft.projectID = proj.ID
				p.newDraft.cwd = proj.Path
			}
		}
	}
}

func (p *Plugin) draftForTask(task domain.Task) *taskCardDraft {
	p.uiMu.Lock()
	defer p.uiMu.Unlock()
	if p.drafts == nil {
		p.drafts = map[string]*taskCardDraft{}
	}
	d := p.drafts[task.ID]
	if d == nil {
		d = &taskCardDraft{}
		syncDraftFields(d, task)
		p.drafts[task.ID] = d
		return d
	}
	if !d.dirty && d.syncedUpdatedAt != task.UpdatedAt {
		syncDraftFields(d, task)
	}
	return d
}

func syncDraftFields(d *taskCardDraft, task domain.Task) {
	d.name = task.Name
	d.prompt = task.Prompt
	d.projectID = task.ProjectID
	d.cwd = task.CWD
	d.kind = task.Kind
	if task.DailyTime != "" {
		d.dailyTime = task.DailyTime
	} else if d.dailyTime == "" {
		d.dailyTime = domain.DefaultDailyTime
	}
	if task.IntervalMinutes >= 1 {
		d.intervalMinutes = task.IntervalMinutes
	} else if d.intervalMinutes < 1 {
		d.intervalMinutes = domain.DefaultIntervalMinutes
	}
	d.dirty = false
	d.errText = ""
	d.syncedUpdatedAt = task.UpdatedAt
}

func (p *Plugin) buildDraftFields(
	c *ui.Context,
	pal theme.Palette,
	t uiText,
	keyPrefix string,
	draft *taskCardDraft,
	reduced bool,
	onSubmit func(),
	onInstantChange func(),
) {
	prevName := draft.name
	form.TextField(c, pal, form.TextFieldSpec{
		BoxKey:      keyPrefix + "-name-box",
		InputKey:    keyPrefix + "-name",
		Value:       &draft.name,
		Label:       t.NamePlaceholder,
		Placeholder: t.NamePlaceholder,
		Height:      theme.HeightDefault,
		Handle:      &draft.nameHandle,
		OnTextKey: func(k ui.TextKey) bool {
			if k.Key == ui.KeyEnter && onSubmit != nil {
				draft.name = k.Text()
				onSubmit()
				return true
			}
			return false
		},
	})
	if draft.name != prevName {
		draft.dirty = true
		draft.errText = ""
	}
	p.buildDraftPromptAndSchedule(c, pal, t, keyPrefix, draft, reduced, onSubmit, onInstantChange)
}

func (p *Plugin) buildDraftPromptAndSchedule(
	c *ui.Context,
	pal theme.Palette,
	t uiText,
	keyPrefix string,
	draft *taskCardDraft,
	reduced bool,
	onSubmit func(),
	onInstantChange func(),
) {
	// 提示词多行编辑区。
	ui.Column(c.Key(keyPrefix + "-prompt-wrap")).FillWidth().Gap(theme.Space4).Children(func() {
		ui.Text(c, t.PromptLabel).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(pal.InkFaint)
		pbox := ui.Box(c.Key(keyPrefix+"-prompt-box")).FillWidth().Padding(theme.Space8, theme.Space10).
			Radius(pal.RBtn).Background(pal.Input)
		border := pal.Line
		if draft.promptHandle.Focused(c) || pbox.Hovered() {
			border = pal.InkFaint.Alpha(0.55)
		}
		pal.HoverWith(pbox.Border(1, border), motion.FieldFocus())
		pbox.Children(func() {
			prevPrompt := draft.prompt
			ta := ui.TextAreaBase(c.Key(keyPrefix+"-prompt"), &draft.prompt).
				FillWidth().MinHeight(56).MaxHeight(132).
				Label(t.PromptPlaceholder).
				FontSize(theme.FontControl).LineHeight(1.45).
				TextColor(pal.Ink).Placeholder(t.PromptPlaceholder).
				Bind(&draft.promptHandle).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
			layout.ProtectInnerScroll(c, ta)
			if ta.Changed() || draft.prompt != prevPrompt {
				draft.dirty = true
				draft.errText = ""
			}
		})
	})

	// 绑定项目下拉 + 频率分段切换 + 时刻/间隔输入。
	ui.Column(c.Key(keyPrefix + "-cfg")).FillWidth().Gap(theme.Space6).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
			form.Select(c, pal, form.SelectSpec{
				Key:    keyPrefix + "-project-sel",
				Label:  t.ProjectLabel,
				Value:  p.projectDisplayName(draft.projectID, draft.cwd, t),
				Height: theme.HeightSM,
				Open:   draft.projectMenuOpen,
				OnClick: func() {
					draft.projectMenuOpen = !draft.projectMenuOpen
					c.Invalidate()
				},
			})

			kindIdx := 0
			if draft.kind == domain.ScheduleInterval {
				kindIdx = 1
			}
			if form.Segmented(c, pal, keyPrefix+"-kind", &kindIdx, []string{t.ScheduleDaily, t.ScheduleInterval}, true, reduced) {
				if kindIdx == 1 {
					draft.kind = domain.ScheduleInterval
					if draft.intervalMinutes < 1 {
						draft.intervalMinutes = domain.DefaultIntervalMinutes
					}
				} else {
					draft.kind = domain.ScheduleDaily
					if strings.TrimSpace(draft.dailyTime) == "" {
						draft.dailyTime = domain.DefaultDailyTime
					}
				}
				draft.dirty = true
				draft.errText = ""
				if onInstantChange != nil {
					onInstantChange()
				}
			}

			if draft.kind == domain.ScheduleInterval {
				form.NumberField(c, pal, form.NumberFieldSpec{
					Key:    keyPrefix + "-interval",
					Label:  t.ScheduleInterval,
					Value:  float64(max(1, draft.intervalMinutes)),
					Min:    1,
					Max:    10080,
					Step:   1,
					Width:  84,
					Height: theme.HeightSM,
					Unit:   t.IntervalUnit,
					OnChange: func(v float64) {
						draft.intervalMinutes = max(1, int(v))
						draft.dirty = true
						draft.errText = ""
						if onInstantChange != nil {
							onInstantChange()
						}
					},
				})
			} else {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).Shrink(0).Children(func() {
					ui.Box(c).Width(86).Children(func() {
						prevTime := draft.dailyTime
						form.TextField(c, pal, form.TextFieldSpec{
							BoxKey:      keyPrefix + "-time-box",
							InputKey:    keyPrefix + "-time",
							Value:       &draft.dailyTime,
							Label:       t.DailyTimeLabel,
							Placeholder: domain.DefaultDailyTime,
							Height:      theme.HeightSM,
							Handle:      &draft.timeHandle,
							OnTextKey: func(k ui.TextKey) bool {
								if k.Key == ui.KeyEnter && onSubmit != nil {
									draft.dailyTime = k.Text()
									onSubmit()
									return true
								}
								return false
							},
						})
						if draft.dailyTime != prevTime {
							draft.dirty = true
							draft.errText = ""
						}
					})
					ui.Text(c, t.DailyTimeLabel).FontSize(theme.FontMicro).TextColor(pal.InkFaint).SingleLine()
				})
			}
		})

		if draft.projectMenuOpen {
			p.buildProjectPickerRow(c, pal, t, keyPrefix, draft, onInstantChange)
		}
	})
}

func (p *Plugin) buildProjectPickerRow(
	c *ui.Context,
	pal theme.Palette,
	t uiText,
	keyPrefix string,
	draft *taskCardDraft,
	onInstantChange func(),
) {
	ui.Row(c.Key(keyPrefix + "-proj-opts")).FillWidth().Gap(theme.Space4).Wrap().Children(func() {
		noneTone := action.ToneOutline
		if draft.projectID == "" && draft.cwd == "" {
			noneTone = action.ToneSecondary
		}
		action.Button(c, pal, action.ButtonSpec{
			Key:   keyPrefix + "-proj-none",
			Label: t.ProjectNone,
			Tone:  noneTone,
			Size:  action.SizeXS,
			OnClick: func() {
				draft.projectID = ""
				draft.cwd = ""
				draft.projectMenuOpen = false
				draft.dirty = true
				draft.errText = ""
				if onInstantChange != nil {
					onInstantChange()
				}
				c.Invalidate()
			},
		})
		if p.app == nil {
			return
		}
		for _, proj := range p.app.Projects {
			pr := proj
			tone := action.ToneOutline
			if draft.projectID == pr.ID {
				tone = action.ToneSecondary
			}
			label := strings.TrimSpace(pr.Name)
			if label == "" {
				label = pr.Path
			}
			action.Button(c, pal, action.ButtonSpec{
				Key:   keyPrefix + "-proj-" + pr.ID,
				Label: label,
				Tone:  tone,
				Size:  action.SizeXS,
				OnClick: func() {
					draft.projectID = pr.ID
					draft.cwd = pr.Path
					draft.projectMenuOpen = false
					draft.dirty = true
					draft.errText = ""
					if onInstantChange != nil {
						onInstantChange()
					}
					c.Invalidate()
				},
			})
		}
	})
}

func (p *Plugin) commitNewTaskDraft(c *ui.Context, t uiText, draft *taskCardDraft) {
	st := p.Store()
	if st == nil || draft == nil {
		return
	}
	_, err := st.Create(domain.Task{
		Name:            draft.name,
		Prompt:          draft.prompt,
		ProjectID:       draft.projectID,
		CWD:             draft.cwd,
		Enabled:         true,
		Kind:            draft.kind,
		DailyTime:       draft.dailyTime,
		IntervalMinutes: draft.intervalMinutes,
	})
	if err != nil {
		draft.errText = validationErrorText(t, err)
		c.Invalidate()
		return
	}
	p.uiMu.Lock()
	p.creatingNew = false
	p.newDraft = nil
	p.uiMu.Unlock()
	c.Invalidate()
}

func (p *Plugin) commitTaskDraft(c *ui.Context, t uiText, task domain.Task, draft *taskCardDraft) (domain.Task, bool) {
	st := p.Store()
	if st == nil || draft == nil {
		return task, false
	}
	updated, err := st.Update(domain.Task{
		ID:              task.ID,
		Name:            draft.name,
		Prompt:          draft.prompt,
		ProjectID:       draft.projectID,
		CWD:             draft.cwd,
		Enabled:         task.Enabled,
		Kind:            draft.kind,
		DailyTime:       draft.dailyTime,
		IntervalMinutes: draft.intervalMinutes,
	})
	if err != nil {
		draft.errText = validationErrorText(t, err)
		c.Invalidate()
		return task, false
	}
	syncDraftFields(draft, updated)
	c.Invalidate()
	return updated, true
}

func (p *Plugin) projectDisplayName(projectID, cwd string, t uiText) string {
	if p.app != nil {
		if pid := strings.TrimSpace(projectID); pid != "" {
			if proj, _ := p.app.FindProject(pid); proj != nil {
				if name := strings.TrimSpace(proj.Name); name != "" {
					return name
				}
				return proj.Path
			}
		}
		if dir := strings.TrimSpace(cwd); dir != "" {
			if proj, _ := p.app.FindProjectByPath(dir); proj != nil && strings.TrimSpace(proj.Name) != "" {
				return proj.Name
			}
		}
	}
	if dir := strings.TrimSpace(cwd); dir != "" {
		return dir
	}
	return t.ProjectNone
}
