// contributors.go 实现 plume.scheduled 的 ComposerAboveContributor（ScheduledAlert）、NotificationContributor、
// CommandContributor（Cmd+K）与 SettingsContributor 扩展契约。
package scheduled

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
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
func (p *Plugin) OpenScheduledPage() {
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
		p.app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays, kit.DomainPlugins)
	}
	p.mu.RLock()
	onOpen := p.onOpenRailPage
	p.mu.RUnlock()
	if onOpen != nil {
		onOpen(domain.RailPageID)
	}
	p.requestRepaint()
}

// --- ComposerAboveContributor (ScheduledAlert) ---

type alertViewState struct {
	open bool
	has  bool
	snap alertSnapshot
}

// BuildComposerAbove 在存在未查看失败的定时任务时，于主输入框上方渲染与旧版 Electron 对齐的单行折叠提醒条。
// 点击「查看」打开定时任务页并将对应卡片滚入视野与高亮边框，同时标为已看；点击叉号「知道了」收起提醒。
func (p *Plugin) BuildComposerAbove(pal theme.Palette, m locales.Messages, req stateplugins.ComposerAboveReq) {
	if !p.enabled.Load() || req.IsChild {
		return
	}
	st := p.Store()
	if st == nil {
		return
	}
	t := textForUI(m)
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())

	panePfx := ""
	if pid := strings.TrimSpace(req.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	alertBg := pal.Shell.MixOklab(pal.Card, 0.60)

	stateMemo := ui.NewMemo(func() alertViewState {
		_ = p.watchUI()
		unseen := st.UnseenFailures()
		if len(unseen) > 0 {
			latest := unseen[0]
			snap := alertSnapshot{
				taskID:  latest.ID,
				message: t.failureLine(latest),
				others:  len(unseen) - 1,
			}
			p.alertShown = &snap
			return alertViewState{open: true, has: true, snap: snap}
		}
		if p.alertShown != nil {
			return alertViewState{open: false, has: true, snap: *p.alertShown}
		}
		return alertViewState{}
	})

	display.Collapse(panePfx+"scheduled-alert-collapse", func() bool {
		return stateMemo.Get().open
	}, reduced, func() {
		ui.DynamicOn(stateMemo.Get, func(vs alertViewState) {
			if !vs.has {
				return
			}
			shown := vs.snap
			ui.Row().Key(panePfx+"scheduled-alert-banner").Style(
				s.Width(s.Fill), s.Align(s.Center),
				s.Gap(theme.Space8), s.Padding(theme.Space2, theme.Space8),
				s.Radius(pal.RBtn), s.Background(alertBg),
				s.BorderWidth(1), s.BorderColor(pal.LineSoft),
			).Children(func() {
				ui.Icon(icons.Clock).Style(s.Width(13), s.Height(13), s.TextColor(pal.Danger), s.NoShrink(true))

				ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Padding(theme.Space4, 0)).Tooltip(shown.message).Children(func() {
					ui.Text(shown.message).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.InkMuted), s.SingleLine(true))
				})

				if shown.others > 0 {
					ui.Text(t.otherFailures(shown.others)).Style(
						s.FontSize(theme.FontCaption), s.FontFeatures("tnum"),
						s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true),
					)
				}

				targetID := shown.taskID
				action.Button(pal, action.ButtonSpec{
					Key:   panePfx + "scheduled-alert-look",
					Label: t.LookBtn,
					Tone:  action.ToneGhost,
					Size:  action.SizeSM,
					OnClick: func() {
						p.focusTaskID = targetID
						_, _ = st.MarkAllSeen()
						p.OpenScheduledPage()
						p.notifyUI()
					},
				})

				action.IconButton(pal, action.IconSpec{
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
					},
				})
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
			OnClick: func() {
				_, _ = st.MarkSeen(task.ID)
				if p.app != nil {
					p.app.Overlays.NotifyMenuOpen = false
					p.app.Signals.Notify(kit.DomainOverlays)
				}
				if strings.TrimSpace(task.LastSessionID) != "" {
					p.openSession(task.LastSessionID)
				} else {
					p.focusTaskID = task.ID
					p.OpenScheduledPage()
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
			Run: func() {
				p.OpenScheduledPage()
			},
		},
		{
			ID:       "scheduled-check-now",
			Group:    group,
			Title:    t.CmdKCheckNowTitle,
			Subtitle: t.CmdKCheckNowSub,
			Keywords: []string{"scheduled", "check", "run", "trigger", "定时", "检查定时任务", "立即检查"},
			Icon:     icons.RefreshCw,
			Run: func() {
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
func (p *Plugin) HandleGlobalShortcut(_ string) bool {
	return false
}

// --- SettingsContributor ---

// BuildSettingsBody 在「设置 › 插件 › 定时任务」展示任务总数/启用数/未看失败数、补跑策略说明与快捷打开按钮。
func (p *Plugin) BuildSettingsBody(pal theme.Palette, m locales.Messages) {
	t := textForUI(m)
	ui.Dynamic(func() {
		_ = p.watchUI()
		total, enabledCount, unseenCount := p.taskStats()

		enabledTone := display.BadgeNeutral
		if enabledCount > 0 {
			enabledTone = display.BadgeSuccess
		}
		unseenTone := display.BadgeNeutral
		if unseenCount > 0 {
			unseenTone = display.BadgeDanger
		}

		ui.Column().Key("scheduled-settings").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
			ui.Row().Key("scheduled-settings-stats").Style(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Wrap(true),
			).Children(func() {
				display.Badge(pal, display.BadgeSpec{
					Key:  "scheduled-stat-total",
					Text: fmt.Sprintf("%s %d", t.SettingsTotalLabel, total),
					Tone: display.BadgeNeutral,
				})
				display.Badge(pal, display.BadgeSpec{
					Key:  "scheduled-stat-enabled",
					Text: fmt.Sprintf("%s %d", t.SettingsEnabledLbl, enabledCount),
					Tone: enabledTone,
					Dot:  enabledCount > 0,
				})
				display.Badge(pal, display.BadgeSpec{
					Key:  "scheduled-stat-unseen",
					Text: fmt.Sprintf("%s %d", t.SettingsUnseenLbl, unseenCount),
					Tone: unseenTone,
					Dot:  unseenCount > 0,
				})
			})

			ui.Column().Key("scheduled-settings-policy").Style(
				s.Width(s.Fill), s.Gap(theme.Space4),
				s.Padding(theme.Space8, 0, 0, 0),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft),
			).Children(func() {
				ui.Text(t.SettingsPolicyTitle).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink),
				)
				ui.Text(t.SettingsPolicyDesc).Style(
					s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.TextColor(pal.InkMuted),
				)
			})

			ui.Row().Key("scheduled-settings-actions").Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				action.Button(pal, action.ButtonSpec{
					Key:      "scheduled-settings-open-btn",
					Label:    t.SettingsOpenPageBtn,
					Icon:     icons.Clock,
					Tone:     action.ToneOutline,
					Size:     action.SizeSM,
					Disabled: !p.enabled.Load(),
					OnClick: func() {
						p.OpenScheduledPage()
					},
				})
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
