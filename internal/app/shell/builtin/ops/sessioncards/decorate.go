// decorate.go 实现待审批会话的琥珀色描边卡片与定格耗时胶囊、已完成会话的绿色描边卡片与绿色耗时胶囊；
// 运行中及其他状态保持 Plume 原生样式。
package sessioncards

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/sessioncards"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// DecorateSidebarRow 为待审批会话返回琥珀色卡片（定格耗时胶囊 + 问号图标），为已完成会话返回绿色描边卡片与 ✓ 耗时胶囊；
// 运行中、失败与空闲行保持原生渲染。
func (p *Plugin) DecorateSidebarRow(
	req stateplugins.SidebarRowStyleReq,
	m locales.Messages,
) stateplugins.SidebarRowDecoration {
	if p == nil || !p.enabled.Load() || req.SessionID == "" {
		return stateplugins.SidebarRowDecoration{}
	}
	pal := theme.Peek()
	cfg := p.currentSettings()
	if req.Status == stateplugins.SidebarRowApproval {
		return p.buildApprovalDecoration(req, pal, m, cfg)
	}
	if p.tracker != nil {
		p.tracker.ClearPaused(req.SessionID)
	}
	if !p.isCompletedCard(req, cfg) {
		return stateplugins.SidebarRowDecoration{}
	}
	return p.buildDoneDecoration(req, pal, m, cfg)
}

func (p *Plugin) buildApprovalDecoration(
	req stateplugins.SidebarRowStyleReq,
	pal theme.Palette,
	m locales.Messages,
	cfg domain.Settings,
) stateplugins.SidebarRowDecoration {
	warnCol := pal.Warning
	textCol := warnCol.MixOklab(pal.Ink, theme.Lerp(0.12, 0, pal.DarkMix))
	tip := m.SidebarStatusApproval()

	var pill *stateplugins.SidebarRowPill
	if cfg.EffectiveShowTimer() {
		now := req.Now
		if now.IsZero() {
			now = time.Now()
		}
		dur := p.approvalFrozenElapsed(req.SessionID, now)
		pill = &stateplugins.SidebarRowPill{
			Text:        domain.FormatElapsed(dur),
			Tooltip:     tip,
			TextColor:   textCol,
			BgColor:     warnCol.Alpha(theme.Lerp(0.12, 0.18, pal.DarkMix)),
			BorderColor: warnCol.Alpha(theme.Lerp(0.44, 0.56, pal.DarkMix)),
			Mono:        true,
		}
	}

	sessionID := req.SessionID
	return stateplugins.SidebarRowDecoration{
		Active:            true,
		HasBackground:     true,
		Background:        warnCol.Alpha(theme.Lerp(0.10, 0.15, pal.DarkMix)),
		BorderColor:       warnCol.Alpha(theme.Lerp(0.38, 0.50, pal.DarkMix)),
		BorderWidth:       1,
		Radius:            pal.RBtn,
		HideLeadingStatus: true,
		HideUpdatedAt:     true,
		Pill:              pill,
		TrailingWidget: func(_ bool) {
			c := ui.Current()
			r := theme.Reader()
			tipFn := func() string {
				if c != nil {
					return locales.In(c.Locale()).SidebarStatusApproval()
				}
				return m.SidebarStatusApproval()
			}
			ui.Box().Key("sc-approval-icon-"+sessionID).Style(
				s.Width(14), s.Height(14), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
			).Label(tipFn).Tooltip(tipFn).Children(func() {
				ui.Icon(icons.CircleHelp).Style(
					s.Width(14), s.Height(14),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
						return cur.Warning.MixOklab(cur.Icon, theme.Lerp(0.18, 0.28, cur.DarkMix))
					})),
				)
			})
		},
	}
}

func (p *Plugin) approvalFrozenElapsed(sessionID string, now time.Time) time.Duration {
	fallbackStart := p.fallbackViewRunningStart(sessionID)
	if p.tracker != nil {
		return p.tracker.FreezeElapsed(sessionID, now, fallbackStart)
	}
	if !fallbackStart.IsZero() {
		if d := now.Sub(fallbackStart); d > 0 {
			return d
		}
	}
	return 0
}

func (p *Plugin) fallbackViewRunningStart(sessionID string) time.Time {
	if p.app == nil || p.app.Views == nil {
		return time.Time{}
	}
	v := p.app.Views[sessionID]
	if v == nil {
		return time.Time{}
	}
	if !v.TurnRun.StartedAt.IsZero() {
		return v.TurnRun.StartedAt
	}
	for i := len(v.Messages) - 1; i >= 0; i-- {
		msg := v.Messages[i]
		if msg == nil || msg.Done {
			continue
		}
		if !msg.RunStartedAt.IsZero() {
			return msg.RunStartedAt
		}
		if !msg.StartedAt.IsZero() {
			return msg.StartedAt
		}
	}
	return time.Time{}
}

func (p *Plugin) isCompletedCard(req stateplugins.SidebarRowStyleReq, cfg domain.Settings) bool {
	if req.Status == stateplugins.SidebarRowDone {
		return true
	}
	if req.Status != stateplugins.SidebarRowIdle || cfg.EffectiveClearDoneOnView() || p.tracker == nil {
		return false
	}
	snap, ok := p.tracker.Snapshot(req.SessionID)
	return ok && !snap.Running && snap.Outcome == "completed"
}

func (p *Plugin) buildDoneDecoration(
	req stateplugins.SidebarRowStyleReq,
	pal theme.Palette,
	m locales.Messages,
	cfg domain.Settings,
) stateplugins.SidebarRowDecoration {
	okCol := pal.Ok
	textCol := okCol.MixOklab(pal.Ink, theme.Lerp(0.28, 0, pal.DarkMix))
	label := ""
	if cfg.EffectiveShowTimer() {
		if dur, has := p.finishedDuration(req.SessionID); has {
			label = domain.FormatElapsed(dur)
		}
	}
	pill := &stateplugins.SidebarRowPill{
		Text:        label,
		Tooltip:     m.SidebarStatusDoneUnread(),
		Icon:        icons.Check,
		TextColor:   textCol,
		BgColor:     okCol.Alpha(theme.Lerp(0.11, 0.17, pal.DarkMix)),
		BorderColor: okCol.Alpha(theme.Lerp(0.42, 0.54, pal.DarkMix)),
		Mono:        true,
	}
	return stateplugins.SidebarRowDecoration{
		Active:            true,
		HasBackground:     true,
		Background:        okCol.Alpha(theme.Lerp(0.09, 0.14, pal.DarkMix)),
		BorderColor:       okCol.Alpha(theme.Lerp(0.34, 0.46, pal.DarkMix)),
		BorderWidth:       1,
		Radius:            pal.RBtn,
		HideLeadingStatus: true,
		HideUpdatedAt:     true,
		Pill:              pill,
	}
}

func (p *Plugin) finishedDuration(sessionID string) (time.Duration, bool) {
	if snap, ok := p.tracker.Snapshot(sessionID); ok && snap.HasDuration {
		return snap.LastDuration, true
	}
	return p.fallbackViewFinishedDuration(sessionID)
}

func (p *Plugin) fallbackViewFinishedDuration(sessionID string) (time.Duration, bool) {
	if p.app == nil || p.app.Views == nil {
		return 0, false
	}
	v := p.app.Views[sessionID]
	if v == nil {
		return 0, false
	}
	for i := len(v.Messages) - 1; i >= 0; i-- {
		msg := v.Messages[i]
		if msg != nil && msg.Done && !msg.RunStartedAt.IsZero() && !msg.FinishedAt.IsZero() {
			d := msg.FinishedAt.Sub(msg.RunStartedAt)
			if d < 0 {
				d = 0
			}
			return d, true
		}
	}
	return 0, false
}
