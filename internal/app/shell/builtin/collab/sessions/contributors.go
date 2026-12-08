// contributors.go 实现 plume.sessions 的 CommandContributor（Cmd+K 查看关联会话互通状态）与 SettingsContributor（设置页规则/限流/回执统计）。
package sessions

import (
	"context"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	sessionsdomain "plume/internal/plugin/builtin/collab/sessions"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type uiMount struct {
	ctx *ui.Context
	rev *ui.Signal[uint64]
}

func (p *Plugin) mountUISignal() *ui.Signal[uint64] {
	rev := ui.NewSignal[uint64](0)
	c := ui.Current()
	if p == nil || c == nil {
		return rev
	}
	m := &uiMount{ctx: c, rev: rev}
	p.mu.Lock()
	p.uiMounts = append(p.uiMounts, m)
	p.mu.Unlock()
	ui.OnCleanup(func() {
		p.mu.Lock()
		for i, cur := range p.uiMounts {
			if cur == m {
				p.uiMounts = slices.Delete(p.uiMounts, i, i+1)
				break
			}
		}
		p.mu.Unlock()
	})
	return rev
}

func (p *Plugin) notifyUIMounts() {
	if p == nil {
		return
	}
	p.mu.RLock()
	var mounts []*uiMount
	if len(p.uiMounts) > 0 {
		mounts = append([]*uiMount(nil), p.uiMounts...)
	}
	p.mu.RUnlock()
	for _, m := range mounts {
		mount := m
		if mount.ctx != nil {
			mount.ctx.Post(func() {
				mount.rev.Update(func(v uint64) uint64 { return v + 1 })
			})
		}
	}
}

// ReceiptStats 汇总当前 LetterLedger 中五态回执计数与 PeerPacer 活跃限流会话对数。
type ReceiptStats struct {
	Total       int
	Queued      int
	Held        int
	Delivered   int
	Replied     int
	Undelivered int
	ActivePairs int
}

// ReceiptStats 实时采样当前协作运行时的信件回执与限流配对统计。
func (p *Plugin) ReceiptStats() ReceiptStats {
	var stats ReceiptStats
	if p == nil || p.app == nil {
		return stats
	}
	if pacer := p.app.RT.PeerPacer; pacer != nil {
		stats.ActivePairs = pacer.PairCount()
	}
	ledger := p.ledger()
	if ledger == nil {
		return stats
	}

	seen := map[string]struct{}{}
	recordOne := func(rec delivery.LetterReceipt) {
		id := rec.Letter.ID
		if id == "" {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		stats.Total++
		switch mapFateToSentStatus(rec.Fate) {
		case SentQueued:
			stats.Queued++
		case SentHeld:
			stats.Held++
		case SentDelivered:
			stats.Delivered++
		case SentReplied:
			stats.Replied++
		default:
			stats.Undelivered++
		}
	}

	p.mu.RLock()
	tracked := append([]string(nil), p.seenIDs...)
	p.mu.RUnlock()
	for _, id := range tracked {
		if rec, ok := ledger.Get(id); ok {
			recordOne(rec)
		}
	}
	for _, s := range p.app.Sessions {
		for _, rec := range ledger.ListForSession(s.ID) {
			recordOne(rec)
		}
	}
	return stats
}

// --- CommandContributor ---

// CmdKEntries 向 Cmd+K 命令面板注册「查看关联会话互通状态」动作条目。
func (p *Plugin) CmdKEntries(sessionID string, m locales.Messages) []stateplugins.PluginCmdKEntry {
	if !p.enabled.Load() {
		return nil
	}
	msg := messagesFromLocales(m)
	sid := strings.TrimSpace(sessionID)
	return []stateplugins.PluginCmdKEntry{{
		ID:       "sessions-inspect-status",
		Group:    m.CmdKGroupAction(),
		Title:    msg.CmdKInspectTitle,
		Subtitle: msg.CmdKInspectSubtitle,
		Keywords: []string{"sessions", "peer", "linked", "letter", "会话互通", "关联会话", "互通状态", "发信回执"},
		Icon:     icons.MessagesSquare,
		Run: func() {
			p.inspectStatus(sid, m)
		},
	}}
}

// SlashCommands 会话互通插件不注册斜杠命令。
func (p *Plugin) SlashCommands(_ locales.Messages) []commands.Entry {
	return nil
}

// HandleGlobalShortcut 会话互通插件不占用全局快捷键。
func (p *Plugin) HandleGlobalShortcut(_ string) bool {
	return false
}

func (p *Plugin) inspectStatus(sessionID string, m locales.Messages) {
	msg := messagesFor(m)
	if p.app == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = strings.TrimSpace(p.app.CurrentID)
	}
	if sid == "" {
		p.notifyToast(msg.CmdKNoActiveSession, false)
		return
	}

	all := p.app.Sessions
	var self session.Summary
	found := false
	for _, s := range all {
		if s.ID == sid {
			self = s
			found = true
			break
		}
	}
	if !found {
		if s, ok := p.findSessionSafe(sid); ok {
			self = s
			found = true
			all = append(append([]session.Summary(nil), all...), s)
		}
	}
	if !found || !sessionsdomain.IsTopLevelVisible(self) {
		p.notifyToast(msg.CmdKNoActiveSession, false)
		return
	}

	visible := sessionsdomain.VisiblePeers(context.Background(), self, all, nil)
	linked := sessionsdomain.LinkedGroup(self, all)
	linkedCount := max(0, len(linked)-1)
	stats := p.ReceiptStats()
	activeReceipts := stats.Queued + stats.Held + stats.Delivered
	p.notifyToast(msg.InspectSummary(len(visible), linkedCount, activeReceipts, stats.Replied), false)
}

func (p *Plugin) notifyToast(text string, isError bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.NotifyToast(text, isError)
		return
	}
	if p.app != nil {
		toastType := ""
		if isError {
			toastType = "error"
		}
		p.app.PushToast(ui.Toast{Title: text, Type: toastType})
	}
}

// --- SettingsContributor ---

// BuildSettingsBody 在「设置 › 插件 › 会话互通」渲染活跃回执统计、可见性隔离规则与限流参数说明。
func (p *Plugin) BuildSettingsBody(pal theme.Palette, m locales.Messages) {
	msg := messagesFor(m)
	revSig := p.mountUISignal()

	ui.Column().Key("sessions-settings").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
		// 1. 活跃回执统计区（订阅账本变更信号原地刷新）。
		ui.DynamicOn(revSig.Get, func(uint64) {
			stats := p.ReceiptStats()
			ui.Column().Key("sessions-settings-stats").Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Wrap(true)).Children(func() {
					ui.Text(msg.SettingsStatsTitle).Style(
						s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink),
					)
					display.Badge(pal, display.BadgeSpec{
						Key:  "sessions-stat-total",
						Text: msg.SettingsTotalReceipts(stats.Total, delivery.FatesKept),
						Tone: display.BadgeNeutral,
					})
					display.Badge(pal, display.BadgeSpec{
						Key:  "sessions-stat-pairs",
						Text: msg.SettingsActivePairs(stats.ActivePairs, guard.PeerPairLRULimit),
						Tone: display.BadgeNeutral,
					})
				})
				ui.Row().Key("sessions-settings-fates").Style(
					s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true),
				).Children(func() {
					buildReceiptStatBadge(pal, "queued", msg.StateQueued, stats.Queued, display.BadgeInfo)
					buildReceiptStatBadge(pal, "held", msg.StateHeld, stats.Held, display.BadgeWarning)
					buildReceiptStatBadge(pal, "delivered", msg.StateDelivered, stats.Delivered, display.BadgeSuccess)
					buildReceiptStatBadge(pal, "replied", msg.StateReplied, stats.Replied, display.BadgeSuccess)
					buildReceiptStatBadge(pal, "undelivered", msg.StateUndelivered, stats.Undelivered, display.BadgeDanger)
				})
			})
		})

		// 2. 可见性隔离规则说明。
		ui.Column().Key("sessions-settings-visibility").Style(
			s.Width(s.Fill), s.Gap(theme.Space6),
			s.Padding(theme.Space8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Icon(icons.Shield).Style(s.Width(12.5), s.Height(12.5), s.TextColor(pal.InkMuted), s.NoShrink(true))
				ui.Text(msg.SettingsVisibilityTitle).Style(
					s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(pal.InkMuted),
				)
			})
			for idx, rule := range msg.SettingsVisibilityRules {
				ui.Row().Key(fmt.Sprintf("sessions-rule-%d", idx)).Style(
					s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space6),
				).Children(func() {
					ui.Text("•").Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.NoShrink(true))
					ui.Text(rule).Style(
						s.FontSize(theme.FontLabel), s.LineHeight(1.45),
						s.TextColor(pal.InkMuted), s.Grow(1), s.MinWidth(0),
					)
				})
			}
		})

		// 3. 限流与防循环参数说明。
		ui.Column().Key("sessions-settings-limits").Style(
			s.Width(s.Fill), s.Gap(theme.Space6),
			s.Padding(theme.Space8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Icon(icons.Info).Style(s.Width(12.5), s.Height(12.5), s.TextColor(pal.InkMuted), s.NoShrink(true))
				ui.Text(msg.SettingsLimitsTitle).Style(
					s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(pal.InkMuted),
				)
			})
			ui.Row().Key("sessions-limit-chips").Style(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true),
			).Children(func() {
				for idx, text := range []string{
					msg.SettingsLimitMaxChars,
					msg.SettingsLimitDedup,
					msg.SettingsLimitBucket,
					msg.SettingsLimitAutoWake,
					msg.SettingsLimitReadPage,
				} {
					display.Badge(pal, display.BadgeSpec{
						Key:      fmt.Sprintf("sessions-limit-%d", idx),
						Text:     text,
						Tone:     display.BadgeNeutral,
						Outlined: true,
						FontSize: theme.FontMicro,
					})
				}
			})
		})
	})
}

func buildReceiptStatBadge(pal theme.Palette, key, label string, count int, tone display.BadgeTone) {
	display.Badge(pal, display.BadgeSpec{
		Key:      "sessions-fate-" + key,
		Text:     fmt.Sprintf("%s %d", label, count),
		Tone:     tone,
		Dot:      true,
		FontSize: theme.FontMicro,
	})
}
