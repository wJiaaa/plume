// page.go 实现 RailPageContributor（ID="scheduled"），按旧版 Electron ScheduledView 对齐布局、
// 即点即建任务、滚入聚焦高亮与删除确认弹窗。
package scheduled

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	scheduledRailOrder       = 30
	scheduledContentMaxW     = float32(880)
	scheduledNarrowThreshold = float32(760)
	scheduledFocusLitDur     = 1200 * time.Millisecond
	scheduledRunCooldownDur  = 1500 * time.Millisecond
)

// RailPages 向左侧活动栏注册「定时任务 / Scheduled」独立页入口，并上报未查看失败角标计数。
func (p *Plugin) RailPages(m locales.Messages) []stateplugins.RailPageSpec {
	if !p.enabled.Load() {
		return nil
	}
	t := textForMessages(m)
	return []stateplugins.RailPageSpec{{
		ID:         domain.RailPageID,
		Title:      t.Title,
		Tooltip:    t.Title,
		Icon:       icons.Clock,
		BadgeCount: p.UnseenFailureCount(),
		Order:      scheduledRailOrder,
	}}
}

// BuildRailPage 渲染左侧活动栏「定时任务」主舞台页面（整页可滚动：标题/说明 + 新建方形图标钮 + 空态或卡片列表）。
// 进入页面时自动将当前未查看失败标为已查看（卡片上仍保留最近失败原因供排查）。
func (p *Plugin) BuildRailPage(pal theme.Palette, m locales.Messages, pageID string, width, _ float32) {
	if !p.enabled.Load() || pageID != domain.RailPageID {
		return
	}
	st := p.Store()
	if st == nil {
		return
	}
	if st.UnseenFailureCount() > 0 {
		_, _ = st.MarkAllSeen()
	}

	t := textForUI(m)
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())

	padX := theme.Space32
	if width > 0 && width < scheduledNarrowThreshold {
		padX = theme.Space16
	}

	listKeyMemo := ui.NewMemo(func() string {
		_ = p.watchUI()
		items := st.List()
		var b strings.Builder
		for i, item := range items {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(item.ID)
		}
		return b.String()
	})

	ui.Column().Key("scheduled-page").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0),
		s.Background(pal.Shell),
	).Children(func() {
		layout.NativeScroll(pal, "scheduled-page-scroll", kit.EnsureScroll(&p.pageScroll), layout.NativeScrollOptions{
			Reduced:     reduced,
			TopInset:    6,
			BottomInset: 6,
		}, func() {
			ui.Column().Key("scheduled-page-center").Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Column().Key("scheduled-page-content").Style(
					s.Width(s.Fill), s.MaxWidth(scheduledContentMaxW),
					s.Padding(theme.Space24, padX, theme.Space24, padX),
				).Children(func() {
					// 1. 页头：左为大标题 + 简介，右为 26×26 描边方形「+」新建按钮（随内容一起滚动，无底部分隔线）。
					ui.Row().Key("scheduled-page-header").Style(
						s.Width(s.Fill), s.Wrap(true),
						s.Align(s.Start), s.Justify(s.SpaceBetween), s.Gap(theme.Space12),
						s.Padding(0, 0, theme.Space24, 0),
					).Children(func() {
						ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
							ui.Text(t.Title).Style(
								s.FontSize(theme.FontH1), s.FontWeight(theme.WeightSemibold),
								s.LineHeight(1.3), s.TextColor(pal.Ink),
							)
							ui.Box().Style(s.MaxWidth(560), s.Margin(theme.Space6, 0, 0, 0)).Children(func() {
								ui.Text(t.Intro).Style(
									s.FontSize(theme.FontControl), s.LineHeight(1.5), s.TextColor(pal.InkMuted),
								)
							})
						})
						buildHeaderAddButton(pal, t, reduced, func() {
							p.createTaskImmediately(t)
						})
					})

					// 2. 空态与任务卡片列表（仅任务集合增删或重排时重建列表，避免卡片内输入失焦）。
					ui.DynamicOn(listKeyMemo.Get, func(key string) {
						tasks := st.List()
						if len(tasks) == 0 {
							p.focusTaskID = ""
							ui.Column().Key("scheduled-empty-state").Style(
								s.Width(s.Fill), s.Padding(64, 0), s.Align(s.Center), s.Gap(theme.Space2),
							).Children(func() {
								ui.Text(t.Empty).Style(
									s.FontSize(theme.FontControl), s.LineHeight(1.5),
									s.TextColor(pal.InkFaint), s.TextAlign(s.Center),
								)
								ui.Text(t.EmptyHint).Style(
									s.FontSize(theme.FontControl), s.LineHeight(1.5),
									s.TextColor(pal.InkFaint), s.TextAlign(s.Center),
								)
							})
							return
						}

						ui.Column().Key("scheduled-list").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
							for _, item := range tasks {
								p.buildTaskCard(pal, t, item, reduced)
							}
						})
						// 若目标聚焦任务已不存在，清理一次性聚焦标记避免残留。
						if p.focusTaskID != "" {
							p.focusTaskID = ""
						}
					})
				})
			})
		})
	})

	// 4. 页内浮层：时间选择下拉弹层（受控完整退场）与删除确认弹窗（均受 HasRailPageOverlay 保护，Escape 先关浮层不离页）。
	overlay.PopoverHostKeyed(pal, func() string {
		_ = p.watchOverlay()
		if p.openTimeMenu == nil {
			return ""
		}
		return p.openTimeMenu.taskID + ":" + string(rune('0'+p.openTimeMenu.part))
	}, overlay.PopoverHostOptions{}, func(string) {
		p.buildTimeFieldPopover(pal, t, st.List())
	})
	ui.Dynamic(func() {
		_ = p.watchOverlay()
		p.buildDeleteConfirmDialog(pal, t)
	})
}

func buildHeaderAddButton(pal theme.Palette, t uiText, reduced bool, onClick func()) {
	btn := ui.ButtonBase().Key("scheduled-new-task-btn").Group().Style(
		s.Width(26), s.Height(26), s.Radius(pal.RBtn),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(pal.Line),
		s.Hover(s.Background(pal.CardHover), s.BorderColor(pal.InkFaint)),
		s.Pressed(s.Background(pal.Elevated), s.BorderColor(pal.InkFaint)),
	).Label(t.NewBtn).Tooltip(t.NewBtn)
	pal.Hover(btn)
	btn.Children(func() {
		action.AnimatedIconGroup("scheduled-new-task-ico", icons.Plus, 12, pal.Ink, reduced)
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
}

func (p *Plugin) createTaskImmediately(t uiText) {
	st := p.Store()
	if st == nil {
		return
	}
	projectID, cwd := resolveNewTaskWorkspace(p.app)
	agentID := ""
	if p.app != nil {
		if active, ok := p.app.ActiveModel(); ok {
			agentID = scheduledModelHarnessID(active)
		}
	}
	created, err := st.Create(domain.Task{
		Name:            t.NewTaskName,
		Prompt:          t.SamplePrompt,
		ProjectID:       projectID,
		CWD:             cwd,
		AgentID:         agentID,
		Enabled:         false,
		Kind:            domain.ScheduleDaily,
		DailyTime:       domain.DefaultDailyTime,
		IntervalMinutes: domain.DefaultIntervalMinutes,
	})
	if err != nil {
		p.notifyToast(t.ToastRunFailed+err.Error(), true)
		return
	}
	p.focusTaskID = created.ID
	p.notifyUI()
}

func (p *Plugin) buildDeleteConfirmDialog(pal theme.Palette, t uiText) {
	if p.confirmDelete == nil {
		return
	}
	pending := *p.confirmDelete
	overlay.ConfirmDialog(pal, overlay.ConfirmDialogSpec{
		BackdropKey:  "scheduled-delete-backdrop",
		DialogKey:    "scheduled-delete-confirm",
		Width:        400,
		Icon:         icons.TriangleAlert,
		IconSize:     20,
		IconColor:    pal.Danger,
		Title:        t.deleteConfirm(pending.taskName),
		Detail:       t.DeleteDetail,
		CancelKey:    "scheduled-delete-cancel",
		CancelLabel:  t.CancelBtn,
		ConfirmKey:   "scheduled-delete-ok",
		ConfirmLabel: t.DeleteBtn,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			p.confirmDelete = nil
			p.notifyOverlay()
		},
		OnConfirm: func() {
			p.confirmDelete = nil
			if st := p.Store(); st != nil {
				if err := st.Delete(pending.taskID); err == nil {
					delete(p.drafts, pending.taskID)
					if p.openTimeMenu != nil && p.openTimeMenu.taskID == pending.taskID {
						p.openTimeMenu = nil
					}
					if p.litTaskID == pending.taskID {
						p.litTaskID = ""
						p.litUntil = time.Time{}
					}
				}
			}
			p.notifyAllUI()
		},
	})
}
