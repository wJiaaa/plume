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
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// JobsContext 描述后台任务分节独立使用的快照、显示策略与目标会话动作。
// 不持有卡片注册表、脚本、插件或其他分节的可变状态。
type JobsContext struct {
	Messages     locales.Messages
	SessionID    string
	Items        []bgjobs.JobSnapshot
	Endpoints    map[string][]bgjobs.ServiceEndpoint
	Error        string
	ShowHistory  bool
	BusyJobID    string
	TerminalIcon *ui.SVG
	MonitorIcon  *ui.SVG
	OnOpen       func(sessionID, jobID string)
	OnStop       func(sessionID, jobID string)
	OnOpenURL    func(string)
}

func (ctx ProviderContext) jobs() JobsContext {
	jobs := ctx.Jobs
	jobs.Messages = ctx.Messages
	jobs.SessionID = ctx.Host.SessionID
	jobs.ShowHistory = ctx.QuickPanelsEnabled
	opener := ctx.Opener
	sessionID := jobs.SessionID
	jobs.OnOpenURL = func(rawURL string) {
		url := strings.TrimSpace(rawURL)
		if url != "" && opener != nil {
			_ = opener.OpenURL(url, sessionID) // 错误由链接宿主通过 Toast 或日志反馈。
		}
	}
	icons := ctx.icons()
	jobs.TerminalIcon = icons.Terminal
	jobs.MonitorIcon = icons.Monitor
	if ctx.Runtime != nil {
		jobs.BusyJobID = ctx.Runtime.BusyJobID
	}
	return jobs
}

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
	return jobsAttention(ctx.jobs())
}

func jobsAttention(ctx JobsContext) string {
	monitors := 0
	for _, job := range ctx.Items {
		if job.FinishedAt == nil && job.Kind == bgjobs.KindMonitor {
			monitors++
		}
	}
	if monitors == 0 {
		return ""
	}
	return ctx.Messages.EnvRegJobsAttention(monitors)
}

func (jobsProvider) Build(ctx ProviderContext) environment.SectionSnapshot {
	return buildJobsSection(ctx.jobs())
}

func buildJobsSection(ctx JobsContext) environment.SectionSnapshot {
	running := activeJobs(ctx.Items)
	totalCount := len(running)
	if ctx.ShowHistory && len(ctx.Items) > totalCount {
		totalCount = len(ctx.Items)
	}
	snap := environment.SectionSnapshot{
		ID:        SectionJobs,
		Place:     environment.PlaceBackground,
		Order:     10,
		Label:     ctx.Messages.EnvRegSectionJobs(),
		ShowCount: true,
		ItemCount: totalCount,
		Running:   len(running) > 0,
		Attention: jobsAttention(ctx),
	}
	if totalCount == 0 && strings.TrimSpace(ctx.Error) == "" {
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

func renderJobsSection(ctx JobsContext, running []bgjobs.JobSnapshot) {
	r := theme.Reader()
	terminalIcon := ctx.TerminalIcon
	if terminalIcon == nil {
		terminalIcon = icons.SquareTerminal
	}
	monitorIcon := ctx.MonitorIcon
	if monitorIcon == nil {
		monitorIcon = icons.Eye
	}
	ringCol := environment.CardSurfaceColor(r.Peek())

	ui.Column().Key("env-jobs-list").Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
		if errMsg := strings.TrimSpace(ctx.Error); errMsg != "" {
			ui.Box().Key("env-jobs-err").Style(s.Width(s.Fill), s.Padding(theme.Space4, theme.Space10)).Children(func() {
				ui.Text(errMsg).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })))
			})
		}
		for _, raw := range running {
			job := raw
			isMonitor := job.Kind == bgjobs.KindMonitor
			rowIcon := terminalIcon
			if isMonitor {
				rowIcon = monitorIcon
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
			if ctx.OnOpen != nil {
				sid := ctx.SessionID
				jid := job.ID
				onClick = func() { ctx.OnOpen(sid, jid) }
			} else if hasPort && ep.URL != "" && ctx.OnOpenURL != nil {
				u := ep.URL
				onClick = func() { ctx.OnOpenURL(u) }
			}
			var onStop func()
			actionLabel := ""
			if ctx.OnStop != nil {
				sid := ctx.SessionID
				jid := job.ID
				onStop = func() { ctx.OnStop(sid, jid) }
				actionLabel = locales.EnvRegStopAction()
			}
			busy := job.Status == bgjobs.StatusStopping || ctx.BusyJobID == job.ID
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
		if ctx.ShowHistory && len(ctx.Items) > len(running) {
			shownHist := 0
			for _, raw := range ctx.Items {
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
				if ctx.OnOpen != nil {
					sid, jid := ctx.SessionID, job.ID
					onClick = func() { ctx.OnOpen(sid, jid) }
				}
				rowIcon := terminalIcon
				if job.Kind == bgjobs.KindMonitor {
					rowIcon = monitorIcon
				}
				table.EnvironmentRow(table.EnvironmentRowSpec{
					Key:     "env-job-hist-" + job.ID,
					Icon:    rowIcon,
					Title:   title,
					Tip:     job.Command,
					OnClick: onClick,
				})
			}
			if len(ctx.Items) > len(running)+shownHist && ctx.OnOpen != nil {
				sid := ctx.SessionID
				renderEnvViewAllLink("env-jobs-view-all", locales.EnvRegViewAllAction(), func() {
					ctx.OnOpen(sid, "")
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
