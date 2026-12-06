// page.go 实现 RailPageContributor（ID="scheduled"），按旧版 Electron ScheduledView 对齐布局、
// 即点即建任务、滚入聚焦高亮与删除确认弹窗。
package scheduled

import (
	"time"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/scheduled"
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
func (p *Plugin) BuildRailPage(c *ui.Context, pal theme.Palette, m locales.Messages, pageID string, width, _ float32) {
	if c == nil || !p.enabled.Load() || pageID != domain.RailPageID {
		return
	}
	st := p.Store()
	if st == nil {
		return
	}
	if st.UnseenFailureCount() > 0 {
		_, _ = st.MarkAllSeen()
	}

	t := textForUI(c, m)
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	tasks := st.List()

	padX := theme.Space32
	if width > 0 && width < scheduledNarrowThreshold {
		padX = theme.Space16
	}

	ui.Column(c.Key("scheduled-page")).Fill().MinWidth(0).MinHeight(0).Background(pal.Shell).Children(func() {
		layout.NativeScroll(c, pal, "scheduled-page-scroll", &p.pageScroll, layout.NativeScrollOptions{
			Reduced:     reduced,
			TopInset:    6,
			BottomInset: 6,
		}, func() {
			ui.Column(c.Key("scheduled-page-center")).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Column(c.Key("scheduled-page-content")).FillWidth().MaxWidth(scheduledContentMaxW).
					Padding(theme.Space24, padX, theme.Space24, padX).Children(func() {
					// 1. 页头：左为大标题 + 简介，右为 26×26 描边方形「+」新建按钮（随内容一起滚动，无底部分隔线）。
					ui.Row(c.Key("scheduled-page-header")).FillWidth().Wrap().
						AlignItems(ui.Start).Justify(ui.SpaceBetween).Gap(theme.Space12).
						Padding(0, 0, theme.Space24, 0).Children(func() {
						ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
							ui.Text(c, t.Title).FontSize(theme.FontH1).FontWeight(theme.WeightSemibold).
								LineHeight(1.3).TextColor(pal.Ink)
							ui.Box(c).MaxWidth(560).Margin(theme.Space6, 0, 0, 0).Children(func() {
								ui.Text(c, t.Intro).FontSize(theme.FontControl).LineHeight(1.5).TextColor(pal.InkMuted)
							})
						})
						buildHeaderAddButton(c, pal, t, func() {
							p.createTaskImmediately(c, t)
						})
					})

					// 2. 空态：两行居中淡色说明，无大图标与重复按钮。
					if len(tasks) == 0 {
						ui.Column(c.Key("scheduled-empty-state")).FillWidth().
							Padding(64, 0).AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
							ui.Text(c, t.Empty).FontSize(theme.FontControl).LineHeight(1.5).
								TextColor(pal.InkFaint).TextAlign(ui.Center)
							ui.Text(c, t.EmptyHint).FontSize(theme.FontControl).LineHeight(1.5).
								TextColor(pal.InkFaint).TextAlign(ui.Center)
						})
						return
					}

					// 3. 任务卡片列表（每张卡片一个任务，直接编辑并在失焦或切换控件时即时保存）。
					now := p.now()
					ui.Column(c.Key("scheduled-list")).FillWidth().Gap(theme.Space12).Children(func() {
						for _, item := range tasks {
							p.buildTaskCard(c, pal, t, item, now, reduced)
						}
					})
				})
			})
		})
	})

	// 若目标聚焦任务已不存在，清理一次性聚焦标记避免残留。
	if p.focusTaskID != "" {
		p.focusTaskID = ""
	}

	// 4. 页内浮层：时间选择下拉弹层与删除确认弹窗（均受 HasRailPageOverlay 保护，Escape 先关浮层不离页）。
	p.buildTimeFieldPopover(c, pal, t, tasks)
	p.buildDeleteConfirmDialog(c, pal, t)
}

func buildHeaderAddButton(c *ui.Context, pal theme.Palette, t uiText, onClick func()) {
	btn := ui.ButtonBase(c.Key("scheduled-new-task-btn")).Size(26, 26).Radius(pal.RBtn).Center().
		Shrink(0).Cursor(ui.CursorPointer).Label(t.NewBtn).Tooltip(t.NewBtn)
	bg := ui.Transparent
	border := pal.Line
	if btn.Pressed() {
		bg = pal.Elevated
		border = pal.InkFaint
	} else if btn.Hovered() {
		bg = pal.CardHover
		border = pal.InkFaint
	}
	pal.Hover(btn.Background(bg).Border(1, border))
	btn.Children(func() {
		ui.Icon(c, icons.Plus).Size(12, 12).TextColor(pal.Ink)
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
}

func (p *Plugin) createTaskImmediately(c *ui.Context, t uiText) {
	st := p.Store()
	if st == nil {
		return
	}
	projectID, cwd := resolveNewTaskWorkspace(p.app)
	created, err := st.Create(domain.Task{
		Name:            t.NewTaskName,
		Prompt:          t.SamplePrompt,
		ProjectID:       projectID,
		CWD:             cwd,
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
	if c != nil {
		c.Invalidate()
	}
}

func (p *Plugin) buildDeleteConfirmDialog(c *ui.Context, pal theme.Palette, t uiText) {
	if p.confirmDelete == nil {
		return
	}
	pending := *p.confirmDelete
	overlay.ConfirmDialog(c, pal, overlay.ConfirmDialogSpec{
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
			c.Invalidate()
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
			c.Invalidate()
		},
	})
}
