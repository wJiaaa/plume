// decorate.go 实现已完成会话的绿色描边卡片与绿色耗时完成胶囊，运行中及其他状态保持 Plume 原生样式。
package sessioncards

import (
	"time"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/sessioncards"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// DecorateSidebarRow 仅为已完成会话返回绿色描边卡片与绿色 ✓ 耗时胶囊；运行中、待审批、失败与空闲行均保持原生渲染。
func (p *Plugin) DecorateSidebarRow(
	req stateplugins.SidebarRowStyleReq,
	pal theme.Palette,
	m locales.Messages,
) stateplugins.SidebarRowDecoration {
	if p == nil || !p.enabled.Load() || req.SessionID == "" {
		return stateplugins.SidebarRowDecoration{}
	}
	cfg := p.currentSettings()
	if !p.isCompletedCard(req, cfg) {
		return stateplugins.SidebarRowDecoration{}
	}
	return p.buildDoneDecoration(req, pal, m, cfg)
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
