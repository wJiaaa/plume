// card.go 实现与旧版 Electron ScheduledView 对齐的定时任务卡片布局：
// 顶行（时钟图标 + 透明内联名称 + 运行/等待状态 + 立即运行图标钮 + 开关 + 删除确认钮）、
// 正文（提示词多行框 + 每天/每隔分段与时间/间隔控件 + 工作区路径 + 上次/下次运行与打开上次会话/失败原因）。
package scheduled

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state/anim"
	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildTaskCard(pal theme.Palette, t uiText, initialTask domain.Task, reduced bool) {
	c := ui.Current()
	taskID := initialTask.ID
	keyPrefix := "sched-card-" + taskID

	initialLit := false
	focusNow := false
	if p.focusTaskID == taskID {
		p.focusTaskID = ""
		p.litTaskID = taskID
		p.litUntil = c.Now().Add(scheduledFocusLitDur)
		initialLit = true
		focusNow = true
	} else if p.litTaskID == taskID && c.Now().Before(p.litUntil) {
		initialLit = true
	} else if p.litTaskID == taskID {
		p.litTaskID = ""
		p.litUntil = time.Time{}
	}

	draft := p.mountDraftForTask(initialTask, c.Now(), initialLit)
	var cancelLit func()
	var cancelStart func()
	stopTimers := func() {
		if cancelLit != nil {
			cancelLit()
			cancelLit = nil
		}
		if cancelStart != nil {
			cancelStart()
			cancelStart = nil
		}
	}
	ui.OnCleanup(stopTimers)

	scheduleLitOff := func(rem time.Duration) {
		if cancelLit != nil {
			cancelLit()
			cancelLit = nil
		}
		if rem <= 0 {
			draft.litSig.Set(false)
			if p.litTaskID == taskID {
				p.litTaskID = ""
				p.litUntil = time.Time{}
			}
			return
		}
		cancelLit = c.After(rem, func() {
			cancelLit = nil
			if p.litTaskID == taskID && !c.Now().Before(p.litUntil) {
				p.litTaskID = ""
				p.litUntil = time.Time{}
			}
			draft.litSig.Set(false)
		})
	}
	if initialLit {
		scheduleLitOff(p.litUntil.Sub(c.Now()))
	}

	scheduleStartOff := func(rem time.Duration) {
		if cancelStart != nil {
			cancelStart()
			cancelStart = nil
		}
		if rem <= 0 {
			draft.startingUntil = time.Time{}
			draft.startingSig.Set(false)
			return
		}
		cancelStart = c.After(rem, func() {
			cancelStart = nil
			draft.startingUntil = time.Time{}
			draft.startingSig.Set(false)
		})
	}
	if draft.startingSig.Peek() {
		scheduleStartOff(draft.startingUntil.Sub(c.Now()))
	}

	cardBg := pal.Shell.MixOklab(pal.Card, 0.40)
	palSig := ui.NewSignal(pal)
	borderAnim := theme.AnimateColorTo(palSig, func() s.Color {
		if draft.litSig.Get() {
			return pal.Accent
		}
		return pal.Line
	}, ui.Animation{
		Duration: 300 * time.Millisecond,
		Ease:     anim.EasePlumeSoft,
	})

	card := ui.Column().Key(keyPrefix).Style(
		s.Width(s.Fill), s.Radius(pal.RBtn), s.Background(cardBg), s.Overflow(s.Clip),
		s.BorderWidth(1), s.BorderColor(borderAnim.Get),
	)

	scrollIntoCard := func() {
		var scrollAnim *ui.Animation
		if !reduced {
			smooth := ui.Smooth
			scrollAnim = &smooth
		}
		card.ScrollIntoView(ui.ScrollIntoViewOptions{
			Animation: scrollAnim,
		})
	}
	if focusNow {
		scrollIntoCard()
	}

	if !reduced {
		pal.Motion(card, motion.Spec{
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
	ui.Watch(p.watchUI, func(_, _ uint64) {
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
			scheduleLitOff(scheduledFocusLitDur)
			scrollIntoCard()
		} else if p.litTaskID != taskID && draft.litSig.Peek() {
			draft.litSig.Set(false)
		}
	})

	card.Children(func() {
		// 1. 卡片头部行：时钟图标 + 透明无框名称输入 + (运行中/等待处理状态) + ▶ 立即运行 + 开关 + 删除确认钮。
		ui.Row().Key(keyPrefix+"-hdr").Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10),
			s.Padding(theme.Space10, theme.Space16),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.LineSoft),
		).Children(func() {
			ui.Icon(icons.Clock).Style(s.Width(14), s.Height(14), s.TextColor(pal.InkMuted), s.NoShrink(true))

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
				Style(s.Grow(1), s.MinWidth(0), s.FontSize(theme.FontBody), s.TextColor(pal.Ink)).
				Label(t.NameAriaLabel).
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

			// 运行中 / 等待处理状态指示。
			ui.Dynamic(func() {
				_ = p.watchUI()
				cur := p.latestTask(taskID, initialTask)
				waitingApproval := p.sessionHasPendingApproval(cur.LastSessionID)
				taskRunning := cur.LastStatus == domain.StatusRunning ||
					(cur.LastSessionID != "" && p.app != nil && p.isSessionBusyOnUI(p.app, cur.LastSessionID))
				if !waitingApproval && !taskRunning {
					return
				}
				statusRow := ui.Row().Key(keyPrefix+"-status").Style(
					s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true),
				)
				if !reduced {
					pal.Motion(statusRow, motion.Spec{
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
					ui.Box().Style(
						s.Width(14), s.Height(14), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					).Children(func() {
						if waitingApproval {
							feedback.StatusDot(7, pal.Warning, false)
						} else {
							anim.DrawPlumeBreathe(12, pal.Accent, pal.Violet, reduced)
						}
					})
					statusText := t.Running
					if waitingApproval {
						statusText = t.Waiting
					}
					ui.Text(statusText).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.InkMuted), s.SingleLine(true))
				})
			})

			ui.DynamicOn(draft.startingSig.Get, func(starting bool) {
				action.IconButton(pal, action.IconSpec{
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
						runTask := p.commitTextFields(taskID, draft)
						draft.startingUntil = c.Now().Add(scheduledRunCooldownDur)
						draft.startingSig.Set(true)
						scheduleStartOff(scheduledRunCooldownDur)
						p.triggerRunNowFromUI(runTask)
						p.notifyUI()
					},
				})
			})

			form.Switch(pal, keyPrefix+"-enabled", t.EnabledAriaLabel, draft.enabledSig, reduced, func(on bool) {
				if st := p.Store(); st != nil {
					if updated, err := st.SetEnabled(taskID, on); err == nil {
						draft.syncedUpdatedAt = updated.UpdatedAt
					}
					p.notifyUI()
				}
			})

			ui.Dynamic(func() {
				_ = p.watchUI()
				cur := p.latestTask(taskID, initialTask)
				delLabel := t.deleteOne(cur.Name)
				action.IconButton(pal, action.IconSpec{
					Key:        keyPrefix + "-delete",
					Icon:       icons.Trash2,
					Label:      delLabel,
					Tooltip:    delLabel,
					Size:       theme.HeightXS,
					IconSize:   13,
					Radius:     pal.RBtn,
					Tone:       action.IconToneDangerHover,
					ShrinkZero: true,
					OnClick: func() {
						p.openTimeMenu = nil
						p.confirmDelete = &pendingDeleteConfirm{
							taskID:   cur.ID,
							taskName: cur.Name,
						}
						p.notifyOverlay()
					},
				})
			})
		})

		// 2. 卡片正文：提示词多行框 + 调度行（分段器 + 时间/间隔 + 工作区路径）+ 运行记录行。
		ui.Column().Key(keyPrefix+"-body").Style(
			s.Width(s.Fill), s.Gap(theme.Space12), s.Padding(theme.Space12, theme.Space16),
		).Children(func() {
			// 2a. 提示词字段（点击标签或留白均可聚焦输入区）。
			ui.Column().Key(keyPrefix+"-prompt-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
				lbl := ui.Text(t.PromptLabel).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.InkMuted))
				lbl.OnPress(func(down bool) {
					if down {
						draft.promptEl.Focus()
					}
				})
				pbox := ui.Box().Key(keyPrefix+"-prompt-box").Style(
					s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16),
					s.Radius(pal.RBtn), s.Background(pal.Card),
					s.BorderWidth(1), s.BorderColor(pal.LineSoft),
					s.FocusWithin(s.BorderColor(pal.InkFaint.Alpha(0.55))),
				)
				pal.HoverWith(pbox, motion.FieldFocusSpec())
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
							s.FontSize(theme.FontControl), s.LineHeight(1.625),
							s.TextColor(pal.Ink),
						).
						Label(t.PromptLabel).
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
					layout.ProtectInnerScroll(ta.Element)
				})
			})

			// 2b. 调度配置 + 右侧只读工作区路径。
			p.buildScheduleRow(pal, t, keyPrefix, initialTask, draft, reduced)

			// 2c. 运行记录行（上次运行 + 下次运行/已停用 + 打开上次会话图标钮 + 失败原因）。
			p.buildCardRunsRow(pal, t, keyPrefix, initialTask)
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
