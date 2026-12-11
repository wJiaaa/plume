// provider_jobs.go 实现环境卡片后台区「后台任务」（jobs）分节提供器：
// 列出运行中的后台命令、过程服务与监视，支持单项悬停停止（无全部停止）；
// 仅运行中监视器（KindMonitor）点亮顶栏 attention，普通 dev server 过程服务绝不点亮 attention。
package registry

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/theme"
)

type jobsProvider struct{}

// NewJobsProvider 返回环境卡片「后台任务」分节提供器（PlaceBackground, Order 10）。
func NewJobsProvider() SectionProvider { return jobsProvider{} }

func (jobsProvider) ID() environment.SectionID { return SectionJobs }
func (jobsProvider) Place() environment.Place  { return environment.PlaceBackground }
func (jobsProvider) Order() int                { return 10 }
func (jobsProvider) Title(ctx ProviderContext) string {
	return ctx.Messages.EnvRegSectionJobs()
}

// Attention 严格只统计仍在运行的监视器（KindMonitor）；普通后台命令与 dev server（含 Standing/端口）绝不点亮 attention。
func (jobsProvider) Attention(ctx ProviderContext) string {
	monitors := 0
	for _, job := range ctx.Jobs {
		if job.FinishedAt == nil && job.Kind == bgjobs.KindMonitor {
			monitors++
		}
	}
	return jobsAttentionText(ctx.Messages, monitors)
}

func (jobsProvider) Build(ctx ProviderContext) environment.SectionSnapshot {
	running := activeJobs(ctx.Jobs)
	totalCount := len(running)
	if ctx.QuickPanelsEnabled && len(ctx.Jobs) > totalCount {
		totalCount = len(ctx.Jobs)
	}
	snap := environment.SectionSnapshot{
		ID:        SectionJobs,
		Place:     environment.PlaceBackground,
		Order:     10,
		Label:     ctx.Messages.EnvRegSectionJobs(),
		ShowCount: true,
		ItemCount: totalCount,
		Running:   len(running) > 0,
		Attention: (jobsProvider{}).Attention(ctx),
	}
	if totalCount == 0 && strings.TrimSpace(ctx.JobsError) == "" {
		return snap
	}
	snap.Label = untrackedSay(locales.EnvRegSectionJobs)
	snap.HasContent = true
	snap.Render = func() {
		renderJobsSection(ctx, running)
	}
	return snap
}

func activeJobs(jobs []bgjobs.JobSnapshot) []bgjobs.JobSnapshot {
	var out []bgjobs.JobSnapshot
	for _, job := range jobs {
		if job.FinishedAt == nil {
			out = append(out, job)
		}
	}
	return out
}

func firstJobEndpoint(job bgjobs.JobSnapshot, epMap map[string][]bgjobs.ServiceEndpoint) (bgjobs.ServiceEndpoint, bool) {
	if epMap != nil {
		if list := epMap[job.ID]; len(list) > 0 {
			return list[0], true
		}
	}
	if len(job.Advertised) > 0 {
		adv := job.Advertised[0]
		return bgjobs.ServiceEndpoint{
			Host:   adv.Host,
			Port:   adv.Port,
			URL:    adv.URL,
			IsHTTP: true,
		}, true
	}
	return bgjobs.ServiceEndpoint{}, false
}

func renderJobsSection(ctx ProviderContext, running []bgjobs.JobSnapshot) {
	r := theme.Reader()
	ic := ctx.icons()
	ringCol := environment.CardSurfaceColor(r.Peek())

	ui.Column().Key("env-jobs-list").Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
		if errMsg := strings.TrimSpace(ctx.JobsError); errMsg != "" {
			ui.Box().Key("env-jobs-err").Style(s.Width(s.Fill), s.Padding(theme.Space4, theme.Space10)).Children(func() {
				ui.Text(errMsg).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })))
			})
		}
		for _, raw := range running {
			job := raw
			isMonitor := job.Kind == bgjobs.KindMonitor
			rowIcon := ic.Terminal
			if isMonitor {
				rowIcon = ic.Monitor
			}
			title := strings.TrimSpace(job.Description)
			if title == "" {
				title = strings.TrimSpace(job.Command)
			}
			ep, hasPort := firstJobEndpoint(job, ctx.Endpoints)
			fact := buildJobFact(isMonitor, hasPort, ep.Port, ctx.Messages.EnvRegMonitorBadge())
			tip := job.Command
			if isMonitor {
				tip = ctx.Messages.EnvRegMonitorTip() + "\n" + job.Command
			}
			var onClick func()
			if ctx.OnOpenJob != nil {
				sid := ctx.Host.SessionID
				jid := job.ID
				onClick = func() { ctx.OnOpenJob(sid, jid) }
			} else if hasPort && ep.URL != "" {
				u := ep.URL
				onClick = func() { ctx.openURL(u) }
			}
			var onStop func()
			actionLabel := ""
			if ctx.OnStopJob != nil {
				sid := ctx.Host.SessionID
				jid := job.ID
				onStop = func() { ctx.OnStopJob(sid, jid) }
				actionLabel = locales.EnvRegStopAction()
			}
			busy := job.Status == bgjobs.StatusStopping || (ctx.Runtime != nil && ctx.Runtime.BusyJobID == job.ID)
			table.EnvironmentRow(table.EnvironmentRowSpec{
				Key:            "env-job-" + job.ID,
				Icon:           rowIcon,
				Title:          title,
				Fact:           fact,
				Running:        true,
				RingColor:      ringCol,
				Tip:            tip,
				OnClick:        onClick,
				ActionLabel:    actionLabel,
				ActionDisabled: busy,
				OnAction:       onStop,
			})
		}
		if ctx.QuickPanelsEnabled && len(ctx.Jobs) > len(running) {
			shownHist := 0
			for _, raw := range ctx.Jobs {
				if raw.FinishedAt == nil {
					continue
				}
				if shownHist >= 3 {
					break
				}
				shownHist++
				job := raw
				title := strings.TrimSpace(job.Description)
				if title == "" {
					title = strings.TrimSpace(job.Command)
				}
				var onClick func()
				if ctx.OnOpenJob != nil {
					sid, jid := ctx.Host.SessionID, job.ID
					onClick = func() { ctx.OnOpenJob(sid, jid) }
				}
				rowIcon := ic.Terminal
				if job.Kind == bgjobs.KindMonitor {
					rowIcon = ic.Monitor
				}
				table.EnvironmentRow(table.EnvironmentRowSpec{
					Key:     "env-job-hist-" + job.ID,
					Icon:    rowIcon,
					Title:   title,
					Tip:     job.Command,
					OnClick: onClick,
				})
			}
			if len(ctx.Jobs) > len(running)+shownHist && ctx.OnOpenJob != nil {
				sid := ctx.Host.SessionID
				renderEnvViewAllLink("env-jobs-view-all", locales.EnvRegViewAllAction(), func() {
					ctx.OnOpenJob(sid, "")
				})
			}
		}
	})
}

func buildJobFact(isMonitor, hasPort bool, port int, monitorLabel string) string {
	var parts []string
	if isMonitor {
		parts = append(parts, monitorLabel)
	}
	if hasPort && port > 0 {
		parts = append(parts, fmt.Sprintf(":%d", port))
	}
	return strings.Join(parts, " ")
}
