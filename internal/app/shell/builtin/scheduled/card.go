// card.go 实现与旧版 Electron ScheduledView 对齐的定时任务卡片布局：
// 顶行（时钟图标 + 透明内联名称 + 运行/等待状态 + 立即运行图标钮 + 开关 + 删除确认钮）、
// 正文（提示词多行框 + 每天/每隔分段与时间/间隔控件 + 工作区路径 + 上次/下次运行与打开上次会话/失败原因）。
package scheduled

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type taskCardTimers struct {
	c           *ui.Context
	p           *Plugin
	taskID      string
	draft       *taskCardDraft
	cancelLit   func()
	cancelStart func()
}

func (tm *taskCardTimers) stopAll() {
	if tm.cancelLit != nil {
		tm.cancelLit()
		tm.cancelLit = nil
	}
	if tm.cancelStart != nil {
		tm.cancelStart()
		tm.cancelStart = nil
	}
}

func (tm *taskCardTimers) scheduleLitOff(rem time.Duration) {
	if tm.cancelLit != nil {
		tm.cancelLit()
		tm.cancelLit = nil
	}
	if rem <= 0 {
		tm.draft.litSig.Set(false)
		if tm.p.litTaskID == tm.taskID {
			tm.p.litTaskID = ""
			tm.p.litUntil = time.Time{}
		}
		return
	}
	tm.cancelLit = tm.c.After(rem, func() {
		tm.cancelLit = nil
		if tm.p.litTaskID == tm.taskID && !tm.c.Now().Before(tm.p.litUntil) {
			tm.p.litTaskID = ""
			tm.p.litUntil = time.Time{}
		}
		tm.draft.litSig.Set(false)
	})
}

func (tm *taskCardTimers) scheduleStartOff(rem time.Duration) {
	if tm.cancelStart != nil {
		tm.cancelStart()
		tm.cancelStart = nil
	}
	if rem <= 0 {
		tm.draft.startingUntil = time.Time{}
		tm.draft.startingSig.Set(false)
		return
	}
	tm.cancelStart = tm.c.After(rem, func() {
		tm.cancelStart = nil
		tm.draft.startingUntil = time.Time{}
		tm.draft.startingSig.Set(false)
	})
}

type taskCardColors struct {
	ink      func() s.Color
	inkMuted func() s.Color
	accent   func() s.Color
	violet   func() s.Color
	warning  func() s.Color
}

func (p *Plugin) consumeCardInitialFocusLit(taskID string, now time.Time) (initialLit, focusNow bool) {
	if p.focusTaskID == taskID {
		p.focusTaskID = ""
		p.litTaskID = taskID
		p.litUntil = now.Add(scheduledFocusLitDur)
		return true, true
	}
	if p.litTaskID == taskID && now.Before(p.litUntil) {
		return true, false
	}
	if p.litTaskID == taskID {
		p.litTaskID = ""
		p.litUntil = time.Time{}
	}
	return false, false
}

func (p *Plugin) buildTaskCardHeader(
	c *ui.Context, r ui.Reader[theme.Palette], cols taskCardColors, readText func() uiText,
	keyPrefix string, initialTask domain.Task, draft *taskCardDraft,
	statusKindMemo *ui.Memo[uint8], timers *taskCardTimers, reducedFn func() bool,
) {
	taskID := initialTask.ID
	ui.Row().Key(keyPrefix+"-hdr").Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10),
		s.Padding(theme.Space10, theme.Space16),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		ui.Icon(icons.Clock).Style(s.Width(14), s.Height(14), s.TextColor(cols.inkMuted), s.NoShrink(true))

		ti := ui.TextInputBase(draft.nameSig)
		ti.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEnter {
				draft.nameSig.Set(k.Text())
				draft.name = k.Text()
				p.commitTextFields(taskID, draft)
				draft.focusSig.Set("")
				p.notifyUI()
				return true
			}
			return false
		})
		ti.Key(keyPrefix+"-name").
			Style(s.Grow(1), s.MinWidth(0), s.FontSize(theme.FontBody), s.TextColor(cols.ink)).
			Label(func() string { return readText().NameAriaLabel }).
			Ref(&draft.nameEl).
			FocusBind(draft.focusSig, "name").
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() }).
			OnFocus(func(in bool) {
				draft.nameFocused = in
				if !in {
					p.commitTextFields(taskID, draft)
					p.notifyUI()
				}
			})

		ui.Show(func() bool { return statusKindMemo.Get() != 0 }, func() {
			statusRow := ui.Row().Key(keyPrefix+"-status").Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true))
			if !ui.Untrack(reducedFn) {
				theme.ApplyMotion(statusRow, motion.Spec{
					Transition: ui.Transition{
						Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: theme.EasePlumeOut},
						Opacity:   true,
						Pose:      true,
					},
					Enter:    s.Of(s.Y(4), s.Opacity(0)),
					HasEnter: true,
				})
			}
			statusRow.Children(func() {
				ui.Box().Style(s.Width(14), s.Height(14), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					ui.Show(func() bool { return statusKindMemo.Get() == 2 }, func() {
						ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.NoShrink(true), s.Background(cols.warning))
					})
					ui.Show(func() bool { return statusKindMemo.Get() == 1 }, func() {
						anim.DrawPlumeBreathe(12, cols.accent, cols.violet, ui.Untrack(reducedFn))
					})
				})
				ui.Text(func() string {
					if statusKindMemo.Get() == 2 {
						return readText().Waiting
					}
					return readText().Running
				}).Style(s.FontSize(theme.FontSmall), s.TextColor(cols.inkMuted), s.SingleLine(true))
			})
		})

		action.IconButton(action.IconSpec{
			Key: keyPrefix + "-run", Icon: icons.PlayOutline,
			Label: func() string { return readText().RunNow }, Tooltip: func() string { return readText().RunNow },
			Size: theme.HeightCompact, IconSize: 12, Tone: action.IconToneGhost,
			Disabled: draft.startingSig.Get, ShrinkZero: true,
			OnClick: func() {
				runTask := p.commitTextFields(taskID, draft)
				draft.startingUntil = c.Now().Add(scheduledRunCooldownDur)
				draft.startingSig.Set(true)
				timers.scheduleStartOff(scheduledRunCooldownDur)
				p.triggerRunNowFromUI(runTask)
				p.notifyUI()
			},
		})

		form.Switch(keyPrefix+"-enabled", ui.Untrack(readText).EnabledAriaLabel, draft.enabledSig, func(on bool) {
			if st := p.Store(); st != nil {
				if updated, err := st.SetEnabled(taskID, on); err == nil {
					draft.syncedUpdatedAt = updated.UpdatedAt
				}
				p.notifyUI()
			}
		}).Label(func() string { return readText().EnabledAriaLabel })

		delLabelFn := func() string {
			_ = p.watchUI()
			return readText().deleteOne(p.latestTask(taskID, initialTask).Name)
		}
		action.IconButton(action.IconSpec{
			Key: keyPrefix + "-delete", Icon: icons.Trash2,
			Label: delLabelFn, Tooltip: delLabelFn,
			Size: theme.HeightXS, IconSize: 13, Radius: r.Peek().RBtn,
			Tone: action.IconToneDangerHover, ShrinkZero: true,
			OnClick: func() {
				cur := p.latestTask(taskID, initialTask)
				p.openTimeMenu = nil
				p.confirmDelete = &pendingDeleteConfirm{taskID: cur.ID, taskName: cur.Name}
				p.notifyOverlay()
			},
		})
	})
}

func (p *Plugin) buildTaskCardPromptField(
	r ui.Reader[theme.Palette], cols taskCardColors, readText func() uiText,
	keyPrefix, taskID string, draft *taskCardDraft,
) {
	ui.Column().Key(keyPrefix+"-prompt-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
		lbl := ui.Text(func() string { return readText().PromptLabel }).Style(s.FontSize(theme.FontSmall), s.TextColor(cols.inkMuted))
		lbl.OnPress(func(down bool) {
			if down {
				draft.promptEl.Focus()
			}
		})
		pbox := ui.Box().Key(keyPrefix+"-prompt-box").Style(
			s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft),
					s.FocusWithin(s.BorderColor(cur.InkFaint.Alpha(0.55))),
				)
			}),
			theme.HoverWithOf(r, motion.FieldFocusSpec()),
		)
		pbox.OnPress(func(down bool) {
			if down && !draft.promptEl.Focused() {
				draft.promptEl.Focus()
			}
		})
		pbox.Children(func() {
			ta := ui.TextAreaBase(draft.promptSig)
			ta.Key(keyPrefix+"-prompt").
				Style(
					s.Width(s.Fill), s.MinHeight(44), s.MaxHeight(140),
					s.FontSize(theme.FontControl), s.LineHeight(1.625), s.TextColor(cols.ink),
				).
				Label(func() string { return readText().PromptLabel }).
				Ref(&draft.promptEl).
				FocusBind(draft.focusSig, "prompt").
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() }).
				OnFocus(func(in bool) {
					draft.promptFocused = in
					if !in {
						p.commitTextFields(taskID, draft)
						p.notifyUI()
					}
				})
		})
	})
}

func (p *Plugin) buildTaskCard(r ui.Reader[theme.Palette], readText func() uiText, initialTask domain.Task, reducedFn func() bool) {
	c := ui.Current()
	taskID := initialTask.ID
	keyPrefix := "sched-card-" + taskID

	initialLit, focusNow := p.consumeCardInitialFocusLit(taskID, c.Now())
	draft := p.mountDraftForTask(initialTask, c.Now(), initialLit)
	timers := &taskCardTimers{c: c, p: p, taskID: taskID, draft: draft}
	ui.OnCleanup(timers.stopAll)
	if initialLit {
		timers.scheduleLitOff(p.litUntil.Sub(c.Now()))
	}
	if draft.startingSig.Peek() {
		timers.scheduleStartOff(draft.startingUntil.Sub(c.Now()))
	}

	cols := taskCardColors{
		ink:      theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink }),
		inkMuted: theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted }),
		accent:   theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent }),
		violet:   theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Violet }),
		warning:  theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning }),
	}
	borderAnim := theme.AnimateColorTo(r, func() s.Color {
		cur := r.Get()
		if draft.litSig.Get() {
			return cur.Accent
		}
		return cur.Line
	}, ui.Animation{Duration: 300 * time.Millisecond, Ease: anim.EasePlumeSoft})

	card := ui.Column().Key(keyPrefix).Style(
		s.Width(s.Fill), s.Overflow(s.Clip), s.BorderWidth(1), s.BorderColor(borderAnim.Get),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Shell.MixOklab(cur.Card, 0.40)))
		}),
	)

	scrollIntoCard := func() {
		var scrollAnim *ui.Animation
		if !ui.Untrack(reducedFn) {
			smooth := ui.Smooth
			scrollAnim = &smooth
		}
		card.ScrollIntoView(ui.ScrollIntoViewOptions{Animation: scrollAnim})
	}
	if focusNow {
		scrollIntoCard()
	}
	if !ui.Untrack(reducedFn) {
		theme.ApplyMotion(card, motion.Spec{
			Transition: ui.Transition{
				Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: theme.EasePlumeOut},
				Opacity:   true,
				Pose:      true,
			},
			Enter:    s.Of(s.Y(4), s.Opacity(0)),
			HasEnter: true,
		})
	}

	// 同步外部存储变更（如调度器更新、聚焦跳转、或外部测试直接改字段）。
	ui.Watch(p.watchUI, func(_, _ [2]uint64) {
		st := p.Store()
		if st == nil {
			return
		}
		if cur, ok := st.Get(taskID); ok {
			p.syncDraftFromStore(cur, draft)
		}
		if p.focusTaskID == taskID {
			p.focusTaskID = ""
			p.litTaskID = taskID
			p.litUntil = c.Now().Add(scheduledFocusLitDur)
			draft.litSig.Set(true)
			timers.scheduleLitOff(scheduledFocusLitDur)
			scrollIntoCard()
		} else if p.litTaskID != taskID && draft.litSig.Peek() {
			draft.litSig.Set(false)
		}
	})

	statusKindMemo := ui.NewMemo(func() uint8 {
		_ = p.watchUI()
		cur := p.latestTask(taskID, initialTask)
		if p.sessionHasPendingApproval(cur.LastSessionID) {
			return 2
		}
		if cur.LastStatus == domain.StatusRunning ||
			(cur.LastSessionID != "" && p.app != nil && p.isSessionBusyOnUI(p.app, cur.LastSessionID)) {
			return 1
		}
		return 0
	})

	card.Children(func() {
		p.buildTaskCardHeader(c, r, cols, readText, keyPrefix, initialTask, draft, statusKindMemo, timers, reducedFn)
		ui.Column().Key(keyPrefix+"-body").Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Padding(theme.Space12, theme.Space16)).Children(func() {
			p.buildTaskCardPromptField(r, cols, readText, keyPrefix, taskID, draft)
			p.buildScheduleRow(r, readText, keyPrefix, initialTask, draft)
			p.buildCardRunsRow(r, readText, keyPrefix, initialTask)
		})
	})
}

func (p *Plugin) latestTask(taskID string, fallback domain.Task) domain.Task {
	if st := p.Store(); st != nil {
		if cur, ok := st.Get(taskID); ok {
			return cur
		}
	}
	return fallback
}
