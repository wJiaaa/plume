// contributors.go 实现 plume.scheduled 的 ComposerAboveContributor（ScheduledAlert）、NotificationContributor、
// CommandContributor（Cmd+K）与 SettingsContributor 扩展契约。
package scheduled

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// Host 定义定时任务插件对主壳层的显式回调依赖。
type Host struct {
	HasPendingApprovalForSession func(sessionID string) bool
	OpenSession                  func(sessionID string)
	StartTurn                    func(v *state.SessionView, text string, images []llm.Content, isContinue bool, model state.ComposerModel, fileRefs ...llm.FileAttachment)
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type pluginRailPageOpener interface {
	OpenPluginRailPage(pageID string)
}

// OpenScheduledPage 打开左侧活动栏中的「定时任务」独立主舞台页面。
func (p *Plugin) OpenScheduledPage(c *ui.Context) {
	if p == nil || !p.enabled.Load() {
		return
	}
	if p.app != nil {
		p.app.Settings.SettingsOpen = false
		p.app.Overlays.CmdKOpen = false
		p.app.Overlays.NotifyMenuOpen = false
		p.app.CloseTransientPopovers()
		if opener, ok := any(p.app).(pluginRailPageOpener); ok {
			opener.OpenPluginRailPage(domain.RailPageID)
		}
	}
	p.mu.RLock()
	onOpen := p.onOpenRailPage
	p.mu.RUnlock()
	if onOpen != nil {
		onOpen(domain.RailPageID)
	}
	p.requestRepaint()
	if c != nil {
		c.Invalidate()
	}
}

// --- ComposerAboveContributor (ScheduledAlert) ---

// BuildComposerAbove 在存在未查看失败的定时任务时，于主输入框上方渲染与旧版 Electron 对齐的单行折叠提醒条。
// 点击「查看」打开定时任务页并将对应卡片滚入视野与高亮边框，同时标为已看；点击叉号「知道了」收起提醒。
func (p *Plugin) BuildComposerAbove(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ComposerAboveReq) {
	if c == nil || !p.enabled.Load() || req.IsChild {
		return
	}
	st := p.Store()
	if st == nil {
		return
	}
	t := textForUI(c, m)
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	unseen := st.UnseenFailures()
	open := len(unseen) > 0
	if open {
		latest := unseen[0]
		p.alertShown = &alertSnapshot{
			taskID:  latest.ID,
			message: t.failureLine(latest),
			others:  len(unseen) - 1,
		}
	}
	if !open && p.alertShown == nil {
		return
	}

	panePfx := ""
	if pid := strings.TrimSpace(req.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	shown := p.alertShown
	alertBg := pal.Shell.MixOklab(pal.Card, 0.60)

	display.Collapse(c, panePfx+"scheduled-alert-collapse", open, reduced, func() {
		if shown == nil {
			return
		}
		ui.Row(c.Key(panePfx+"scheduled-alert-banner")).FillWidth().AlignItems(ui.Center).
			Gap(theme.Space8).Padding(theme.Space2, theme.Space8).
			Radius(pal.RBtn).Background(alertBg).Border(1, pal.LineSoft).Children(func() {
			ui.Icon(c, icons.Clock).Size(13, 13).TextColor(pal.Danger).Shrink(0)

			ui.Box(c).Grow(1).MinWidth(0).Padding(theme.Space4, 0).Tooltip(shown.message).Children(func() {
				ui.Text(c, shown.message).FontSize(theme.FontSmall).TextColor(pal.InkMuted).SingleLine()
			})

			if shown.others > 0 {
				ui.Text(c, t.otherFailures(shown.others)).FontSize(theme.FontCaption).
					FontFeatures("tnum").TextColor(pal.InkFaint).SingleLine().Shrink(0)
			}

			targetID := shown.taskID
			action.Button(c, pal, action.ButtonSpec{
				Key:   panePfx + "scheduled-alert-look",
				Label: t.LookBtn,
				Tone:  action.ToneGhost,
				Size:  action.SizeSM,
				OnClick: func() {
					p.focusTaskID = targetID
					_, _ = st.MarkAllSeen()
					p.OpenScheduledPage(c)
					c.Invalidate()
				},
			})

			action.IconButton(c, pal, action.IconSpec{
				Key:        panePfx + "scheduled-alert-dismiss",
				Icon:       icons.Close,
				Label:      t.DismissFailures,
				Tooltip:    t.DismissFailures,
				Size:       theme.HeightXS,
				IconSize:   12,
				Radius:     pal.RBtn,
				Tone:       action.IconToneGhost,
				ShrinkZero: true,
				OnClick: func() {
					_, _ = st.MarkAllSeen()
					p.requestRepaint()
					c.Invalidate()
				},
			})
		})
	})
}

// --- NotificationContributor ---

// NotificationItems 将所有未查看失败的定时任务注入活动栏通知菜单与未读角标计数。
func (p *Plugin) NotificationItems(pal theme.Palette, m locales.Messages) []stateplugins.NotificationItem {
	if !p.enabled.Load() {
		return nil
	}
	st := p.Store()
	if st == nil {
		return nil
	}
	unseen := st.UnseenFailures()
	if len(unseen) == 0 {
		return nil
	}
	t := textForMessages(m)
	items := make([]stateplugins.NotificationItem, 0, len(unseen))
	for _, item := range unseen {
		task := item
		items = append(items, stateplugins.NotificationItem{
			ID:        "scheduled-fail-" + task.ID,
			SessionID: task.LastSessionID,
			Title:     task.Name,
			Status:    t.NotifyFailedStatus,
			Color:     pal.Danger,
			Unread:    true,
			Priority:  1,
			OnClick: func(c *ui.Context) {
				_, _ = st.MarkSeen(task.ID)
				if p.app != nil {
					p.app.Overlays.NotifyMenuOpen = false
				}
				if strings.TrimSpace(task.LastSessionID) != "" {
					p.openSession(task.LastSessionID)
				} else {
					p.focusTaskID = task.ID
					p.OpenScheduledPage(c)
				}
				p.requestRepaint()
			},
		})
	}
	return items
}

// --- CommandContributor ---

// CmdKEntries 向 Cmd+K 命令面板注册「定时任务」快捷打开页与「立即检查定时任务」两个动作。
func (p *Plugin) CmdKEntries(_ string, m locales.Messages) []stateplugins.PluginCmdKEntry {
	if !p.enabled.Load() {
		return nil
	}
	t := textForMessages(m)
	group := strings.TrimSpace(m.CmdKGroupAction())
	if group == "" {
		group = t.CmdKGroupFallback
	}
	total, enabledCount, _ := p.taskStats()

	return []stateplugins.PluginCmdKEntry{
		{
			ID:       "scheduled-open-page",
			Group:    group,
			Title:    t.CmdKOpenTitle,
			Subtitle: formatPageSummary(t, total, enabledCount),
			Keywords: []string{"scheduled", "schedule", "cron", "timer", "tasks", "定时", "定时任务", "计划任务"},
			Icon:     icons.Clock,
			Run: func(c *ui.Context) {
				p.OpenScheduledPage(c)
			},
		},
		{
			ID:       "scheduled-check-now",
			Group:    group,
			Title:    t.CmdKCheckNowTitle,
			Subtitle: t.CmdKCheckNowSub,
			Keywords: []string{"scheduled", "check", "run", "trigger", "定时", "检查定时任务", "立即检查"},
			Icon:     icons.RefreshCw,
			Run: func(_ *ui.Context) {
				p.triggerCheckDueFromUI()
			},
		},
	}
}

// SlashCommands 定时任务通过活动栏独立页与 Cmd+K 入口访问，不注册斜杠命令。
func (p *Plugin) SlashCommands(_ locales.Messages) []commands.Entry {
	return nil
}

// HandleGlobalShortcut 定时任务不占用全局快捷键。
func (p *Plugin) HandleGlobalShortcut(_ *ui.Context, _ string) bool {
	return false
}

// --- SettingsContributor ---

// BuildSettingsBody 在「设置 › 插件 › 定时任务」展示任务总数/启用数/未看失败数、补跑策略说明与快捷打开按钮。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if c == nil {
		return
	}
	t := textForUI(c, m)
	total, enabledCount, unseenCount := p.taskStats()

	enabledTone := display.BadgeNeutral
	if enabledCount > 0 {
		enabledTone = display.BadgeSuccess
	}
	unseenTone := display.BadgeNeutral
	if unseenCount > 0 {
		unseenTone = display.BadgeDanger
	}

	ui.Column(c.Key("scheduled-settings")).FillWidth().Gap(theme.Space12).Children(func() {
		ui.Row(c.Key("scheduled-settings-stats")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
			display.Badge(c, pal, display.BadgeSpec{
				Key:  "scheduled-stat-total",
				Text: fmt.Sprintf("%s %d", t.SettingsTotalLabel, total),
				Tone: display.BadgeNeutral,
			})
			display.Badge(c, pal, display.BadgeSpec{
				Key:  "scheduled-stat-enabled",
				Text: fmt.Sprintf("%s %d", t.SettingsEnabledLbl, enabledCount),
				Tone: enabledTone,
				Dot:  enabledCount > 0,
			})
			display.Badge(c, pal, display.BadgeSpec{
				Key:  "scheduled-stat-unseen",
				Text: fmt.Sprintf("%s %d", t.SettingsUnseenLbl, unseenCount),
				Tone: unseenTone,
				Dot:  unseenCount > 0,
			})
		})

		ui.Column(c.Key("scheduled-settings-policy")).FillWidth().Gap(theme.Space4).
			Padding(theme.Space8, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Text(c, t.SettingsPolicyTitle).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
			ui.Text(c, t.SettingsPolicyDesc).FontSize(theme.FontLabel).LineHeight(1.45).TextColor(pal.InkMuted)
		})

		ui.Row(c.Key("scheduled-settings-actions")).FillWidth().AlignItems(ui.Center).Children(func() {
			action.Button(c, pal, action.ButtonSpec{
				Key:      "scheduled-settings-open-btn",
				Label:    t.SettingsOpenPageBtn,
				Icon:     icons.Clock,
				Tone:     action.ToneOutline,
				Size:     action.SizeSM,
				Disabled: !p.enabled.Load(),
				OnClick: func() {
					p.OpenScheduledPage(c)
				},
			})
		})
	})
}

func (p *Plugin) taskStats() (total, enabledCount, unseenCount int) {
	st := p.Store()
	if st == nil {
		return 0, 0, 0
	}
	tasks := st.List()
	total = len(tasks)
	for _, item := range tasks {
		if item.Enabled {
			enabledCount++
		}
		if item.UnseenFailure {
			unseenCount++
		}
	}
	return total, enabledCount, unseenCount
}
