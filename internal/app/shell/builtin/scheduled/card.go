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
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildTaskCard(r ui.Reader[theme.Palette], readText func() uiText, initialTask domain.Task, reducedFn func() bool) {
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

	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMutedCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	accentCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	violetCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Violet })
	warningCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })

	borderAnim := theme.AnimateColorTo(r, func() s.Color {
		cur := r.Get()
		if draft.litSig.Get() {
			return cur.Accent
		}
		return cur.Line
	}, ui.Animation{
		Duration: 300 * time.Millisecond,
		Ease:     anim.EasePlumeSoft,
	})

	card := ui.Column().Key(keyPrefix).Style(
		s.Width(s.Fill), s.Overflow(s.Clip),
		s.BorderWidth(1), s.BorderColor(borderAnim.Get),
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
		card.ScrollIntoView(ui.ScrollIntoViewOptions{
			Animation: scrollAnim,
		})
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
		// 1. 卡片头部行：时钟图标 + 透明无框名称输入 + (运行中/等待处理状态) + ▶ 立即运行 + 开关 + 删除确认钮。
		ui.Row().Key(keyPrefix+"-hdr").Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10),
			s.Padding(theme.Space10, theme.Space16),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).Children(func() {
			ui.Icon(icons.Clock).Style(s.Width(14), s.Height(14), s.TextColor(inkMutedCol), s.NoShrink(true))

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
				Style(s.Grow(1), s.MinWidth(0), s.FontSize(theme.FontBody), s.TextColor(inkCol)).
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

			// 运行中 / 等待处理状态指示（仅在状态出现时挂载，零粗粒度重建）。
			ui.Show(func() bool { return statusKindMemo.Get() != 0 }, func() {
				statusRow := ui.Row().Key(keyPrefix+"-status").Style(
					s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true),
				)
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
					ui.Box().Style(
						s.Width(14), s.Height(14), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					).Children(func() {
						ui.Show(func() bool { return statusKindMemo.Get() == 2 }, func() {
							ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.NoShrink(true), s.Background(warningCol))
						})
						ui.Show(func() bool { return statusKindMemo.Get() == 1 }, func() {
							anim.DrawPlumeBreathe(12, accentCol, violetCol, ui.Untrack(reducedFn))
						})
					})
					ui.Text(func() string {
						if statusKindMemo.Get() == 2 {
							return readText().Waiting
						}
						return readText().Running
					}).Style(s.FontSize(theme.FontSmall), s.TextColor(inkMutedCol), s.SingleLine(true))
				})
			})

			action.IconButton(action.IconSpec{
				Key:          keyPrefix + "-run",
				Icon:         icons.PlayOutline,
				LabelFunc:    func() string { return readText().RunNow },
				TooltipFunc:  func() string { return readText().RunNow },
				Size:         theme.HeightCompact,
				IconSize:     12,
				Tone:         action.IconToneGhost,
				DisabledFunc: draft.startingSig.Get,
				ShrinkZero:   true,
				OnClick: func() {
					runTask := p.commitTextFields(taskID, draft)
					draft.startingUntil = c.Now().Add(scheduledRunCooldownDur)
					draft.startingSig.Set(true)
					scheduleStartOff(scheduledRunCooldownDur)
					p.triggerRunNowFromUI(runTask)
					p.notifyUI()
				},
			})

			form.Switch(keyPrefix+"-enabled", ui.Untrack(readText).EnabledAriaLabel, draft.enabledSig, false, func(on bool) {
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
				Key:         keyPrefix + "-delete",
				Icon:        icons.Trash2,
				LabelFunc:   delLabelFn,
				TooltipFunc: delLabelFn,
				Size:        theme.HeightXS,
				IconSize:    13,
				Radius:      r.Peek().RBtn,
				Tone:        action.IconToneDangerHover,
				ShrinkZero:  true,
				OnClick: func() {
					cur := p.latestTask(taskID, initialTask)
					p.openTimeMenu = nil
					p.confirmDelete = &pendingDeleteConfirm{
						taskID:   cur.ID,
						taskName: cur.Name,
					}
					p.notifyOverlay()
				},
			})
		})

		// 2. 卡片正文：提示词多行框 + 调度行（分段器 + 时间/间隔 + 工作区路径）+ 运行记录行。
		ui.Column().Key(keyPrefix+"-body").Style(
			s.Width(s.Fill), s.Gap(theme.Space12), s.Padding(theme.Space12, theme.Space16),
		).Children(func() {
			// 2a. 提示词字段（点击标签或留白均可聚焦输入区）。
			ui.Column().Key(keyPrefix+"-prompt-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
				lbl := ui.Text(func() string { return readText().PromptLabel }).Style(s.FontSize(theme.FontSmall), s.TextColor(inkMutedCol))
				lbl.OnPress(func(down bool) {
					if down {
						draft.promptEl.Focus()
					}
				})
				pbox := ui.Box().Key(keyPrefix+"-prompt-box").Style(
					s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16),
					s.BorderWidth(1),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.Radius(cur.RBtn), s.Background(cur.Card),
							s.BorderColor(cur.LineSoft),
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
							s.FontSize(theme.FontControl), s.LineHeight(1.625),
							s.TextColor(inkCol),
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
					layout.ProtectInnerScroll(ta.Element)
				})
			})

			// 2b. 调度配置 + 右侧只读工作区路径。
			p.buildScheduleRow(r, readText, keyPrefix, initialTask, draft)

			// 2c. 运行记录行（上次运行 + 下次运行/已停用 + 打开上次会话图标钮 + 失败原因）。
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
