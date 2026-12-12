// provider_wakeups.go 实现环境卡片后台区「定时任务」（wakeups）分节提供器：
// 展示检查/定时任务/轮询的倒计时双行说明、行底 2px 进度细线（Progress）、最后 60s Urgent 强调色与单项悬停取消。
package registry

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/theme"
)

const wakeupUrgentThreshold = 60 * time.Second

type wakeupsProvider struct{}

// NewWakeupsProvider 返回环境卡片「定时任务」分节提供器（PlaceBackground, Order 20）。
func NewWakeupsProvider() SectionProvider { return wakeupsProvider{} }

func (wakeupsProvider) ID() environment.SectionID { return SectionWakeups }
func (wakeupsProvider) Place() environment.Place  { return environment.PlaceBackground }
func (wakeupsProvider) Order() int                { return 20 }
func (wakeupsProvider) Title(ctx ProviderContext) string {
	return ctx.Messages.EnvRegSectionWakeups()
}

// Attention 汇总全部待触发的检查、定时任务与轮询数量，供收起态点亮环境开关圆点。
func (wakeupsProvider) Attention(ctx ProviderContext) string {
	if len(ctx.Wakeups) == 0 {
		return ""
	}
	var checkIns, prompts, loops int
	for _, w := range ctx.Wakeups {
		switch w.Kind {
		case wakeups.KindWakeup:
			checkIns++
		case wakeups.KindCronRecur:
			loops++
		default:
			if w.Recurring {
				loops++
			} else {
				prompts++
			}
		}
	}
	return wakeupsAttentionText(ctx.Messages, checkIns, prompts, loops)
}

func (wakeupsProvider) Build(ctx ProviderContext) environment.SectionSnapshot {
	snap := environment.SectionSnapshot{
		ID:        SectionWakeups,
		Place:     environment.PlaceBackground,
		Order:     20,
		Label:     ctx.Messages.EnvRegSectionWakeups(),
		ShowCount: true,
		ItemCount: len(ctx.Wakeups),
		Attention: (wakeupsProvider{}).Attention(ctx),
	}
	if len(ctx.Wakeups) == 0 {
		return snap
	}
	snap.Label = untrackedSay(locales.EnvRegSectionWakeups)
	snap.HasContent = true
	snap.Render = func() {
		renderWakeupsSection(ctx)
	}
	return snap
}

// WakeupProgressAndUrgent 计算一条唤醒项的 2px 行底进度细线比例（仅 KindWakeup 返回非 nil）与最后 60s 紧迫标记。
func WakeupProgressAndUrgent(w wakeups.Entry, now time.Time) (progress *float32, urgent bool) {
	left := w.NextAt.Sub(now)
	urgent = left <= wakeupUrgentThreshold
	if w.Kind != wakeups.KindWakeup {
		return nil, urgent
	}
	total := w.NextAt.Sub(w.CreatedAt)
	if total <= 0 {
		zero := float32(0)
		return &zero, urgent
	}
	ratio := float32(left) / float32(total)
	if ratio < 0 {
		ratio = 0
	} else if ratio > 1 {
		ratio = 1
	}
	return &ratio, urgent
}

func renderWakeupsSection(ctx ProviderContext) {
	c := ui.Current()
	ic := ctx.icons()
	tick := ui.NewSignal(uint64(0))
	// 有活跃倒计时项且未注入固定测试时钟时，按整秒驱动进度线与最后 60s 紧迫色跃迁。
	if len(ctx.Wakeups) > 0 && ctx.Now.IsZero() {
		var cancel func()
		var schedule func()
		schedule = func() {
			cancel = c.After(time.Second, func() {
				cancel = nil
				tick.Set(tick.Peek() + 1)
				schedule()
			})
		}
		schedule()
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
				cancel = nil
			}
		})
	}

	ui.Column().Key("env-wakeups-list").Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
		ui.DynamicOn(tick.Get, func(uint64) {
			now := ctx.now()
			for _, raw := range ctx.Wakeups {
				w := raw
				progress, urgent := WakeupProgressAndUrgent(w, now)
				rowIcon := ic.Wakeup
				if w.Kind == wakeups.KindCronRecur || w.Recurring {
					rowIcon = ic.Loop
				}
				var onCancel func()
				actionLabel := ""
				if ctx.OnCancelWakeup != nil {
					sid := ctx.Host.SessionID
					wid := w.ID
					onCancel = func() { ctx.OnCancelWakeup(sid, wid) }
					actionLabel = locales.EnvRegCancelAction()
				}
				busy := ctx.Runtime != nil && ctx.Runtime.BusyWakeupID == w.ID
				table.EnvironmentRow(table.EnvironmentRowSpec{
					Key:            "env-wakeup-" + w.ID,
					Icon:           rowIcon,
					Title:          wakeupTitle(w),
					Detail:         wakeupDetail(ctx.Messages, w, now),
					Progress:       progress,
					Urgent:         urgent,
					Tip:            wakeupTooltip(ctx.Messages, w, now),
					ActionLabel:    actionLabel,
					ActionDisabled: busy,
					OnAction:       onCancel,
				})
			}
		})
	})
}

func wakeupTitle(w wakeups.Entry) string {
	if r := strings.TrimSpace(w.Reason); r != "" {
		return r
	}
	for _, line := range strings.Split(w.Prompt, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			return s
		}
	}
	return w.ID
}

func wakeupDetail(m locales.Messages, w wakeups.Entry, now time.Time) string {
	when := formatWhen(w.NextAt, now)
	switch {
	case w.Kind == wakeups.KindWakeup:
		return m.EnvRegPlanCheckIn() + " · " + when
	case w.Kind == wakeups.KindCronRecur || w.Recurring:
		return m.EnvRegPlanLoop() + " · " + m.EnvRegNextAt(when)
	default:
		return m.EnvRegPlanPrompt() + " · " + when
	}
}

func wakeupTooltip(m locales.Messages, w wakeups.Entry, now time.Time) string {
	var parts []string
	if c := strings.TrimSpace(w.CronExpr); c != "" {
		parts = append(parts, c)
	}
	if pr := strings.TrimSpace(w.Prompt); pr != "" {
		parts = append(parts, pr)
	}
	if !w.ExpiresAt.IsZero() {
		parts = append(parts, m.EnvRegExpiresAt(formatWhen(w.ExpiresAt, now)))
	}
	return strings.Join(parts, "\n")
}

func formatWhen(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	lt := at.Local()
	ln := now.Local()
	if lt.Year() == ln.Year() && lt.YearDay() == ln.YearDay() {
		return lt.Format("15:04")
	}
	return lt.Format("01-02 15:04")
}
