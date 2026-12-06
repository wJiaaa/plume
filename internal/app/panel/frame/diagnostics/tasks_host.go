// tasks_host.go 定义右侧「后台任务」面板（⌘J）的宿主契约 TasksHost 与主布局入口 BuildTasksPanel。
package diagnostics

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

// TasksHost 向后台任务面板注入会话任务快照、按需端口发现、日志读取与停止/打开链接回调。
type TasksHost struct {
	SessionID   string
	Shown       bool
	Reduced     bool
	Now         time.Time
	ScratchRoot string
	Labels      Labels
	Icons       Icons

	Jobs      []bgjobs.JobSnapshot
	Subagents []statediag.SubagentItem
	LoadError string

	// OnDiscoverEndpoints 在面板打开时按需触发一次端口发现（仅在面板打开且尚未发现或点击刷新时调用）。
	OnDiscoverEndpoints func(sessionID string, jobs []bgjobs.JobSnapshot)
	// OnStopJob 终止任务；force=false 软停（进入 StatusStopping），force=true 经二次确认后强杀进程树。
	OnStopJob func(sessionID, jobID string, force bool) error
	// OnReadTail 读取 ≤256KiB 日志尾窗；未提供且 job.LogPath 非空时回退直接调用 bgjobs.ReadTailPreview。
	OnReadTail func(job bgjobs.JobSnapshot) (text string, truncated bool, err error)
	// OnReadFullLog 读取 ≤2MiB 完整日志开头；未提供且 job.LogPath 非空时回退直接调用 bgjobs.ReadFullLogHead。
	OnReadFullLog func(job bgjobs.JobSnapshot) (text string, truncated bool, err error)

	OnOpenSubagent func(sessionID, taskID string)
	OnStopSubagent func(taskID string) error
	OnOpenURL      func(rawURL, sessionID string)
	OnOpenExternal func(rawURL string)
	OnOpenFile     func(path string) error
	OnCopyText     func(text string)
}

func (h TasksHost) now(c *ui.Context) time.Time {
	if !h.Now.IsZero() {
		return h.Now
	}
	if c != nil {
		return c.Now()
	}
	return time.Now()
}

// BuildTasksPanel 渲染右侧「后台任务」面板主体（含筛选条、运行中/已结束分区、端口签与 240px 输出区）。
func BuildTasksPanel(c *ui.Context, p theme.Palette, st *statediag.JobsPanelState, host TasksHost) {
	if st == nil {
		return
	}
	st.ResetForSession(host.SessionID)
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	now := host.now(c)

	// 仅在面板实际打开时按需触发一次端口发现，且避免重复每帧调用。
	if host.Shown && host.OnDiscoverEndpoints != nil && (!st.EndpointsLoaded || st.EndpointsSessionID != host.SessionID) {
		st.EndpointsLoaded = true
		st.EndpointsSessionID = host.SessionID
		host.OnDiscoverEndpoints(host.SessionID, host.Jobs)
	}

	// 消费外部定位请求（如点击对话中的后台送达行）。
	locatedID := ""
	if st.LocateJobID != "" {
		if found, id := st.ConsumeLocate(host.Jobs, now); found {
			locatedID = id
		}
	}

	runningJobs, endedJobs := st.PartitionJobs(host.Jobs)
	runningSubs, endedSubs := partitionSubagents(host.Subagents, st.Filter)
	hasRunning := len(runningJobs) > 0 || len(runningSubs) > 0
	if hasRunning && host.Shown && c != nil {
		// 存在运行中任务时按整秒唤醒以更新耗时计时。
		c.After(time.Second)
	}

	root := ui.Column(c.Key("diag-tasks-panel")).Fill().MinHeight(0).MinWidth(0)
	root.Children(func() {
		buildTasksToolbar(c, p, st, host, lbl, ic)

		if errMsg := strings.TrimSpace(host.LoadError); errMsg != "" {
			ui.Box(c.Key("diag-tasks-load-err")).FillWidth().Padding(theme.Space6, theme.Space10, 0, theme.Space10).Children(func() {
				feedback.Banner(c, p, feedback.BannerSpec{
					Key:    "diag-tasks-load-err-banner",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Detail: errMsg,
				})
			})
		}
		if errMsg := strings.TrimSpace(st.ActionError); errMsg != "" {
			ui.Box(c.Key("diag-tasks-act-err")).FillWidth().Padding(theme.Space6, theme.Space10, 0, theme.Space10).Children(func() {
				feedback.Banner(c, p, feedback.BannerSpec{
					Key:    "diag-tasks-act-err-banner",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Detail: errMsg,
				})
			})
		}
		if st.LocateMissing != "" {
			ui.Box(c.Key("diag-tasks-locate-miss")).FillWidth().Padding(theme.Space6, theme.Space10, 0, theme.Space10).Children(func() {
				feedback.Banner(c, p, feedback.BannerSpec{
					Key:    "diag-tasks-locate-miss-banner",
					Tone:   feedback.BannerInfo,
					Icon:   ic.Alert,
					Detail: lbl.OutputGone,
				})
			})
		}

		totalVisible := len(runningJobs) + len(endedJobs) + len(runningSubs) + len(endedSubs)
		if totalVisible == 0 && strings.TrimSpace(host.LoadError) == "" {
			feedback.EmptyState(c, p, feedback.EmptySpec{
				Key:      "diag-tasks-empty",
				Icon:     ic.Tasks,
				Title:    lbl.TasksTitle,
				Subtitle: lbl.TaskEmpty,
			})
			return
		}

		layout.NativeScroll(c, p, "diag-tasks-scroll", &st.Scroll, layout.NativeScrollOptions{
			Reduced:     host.Reduced || p.Reduced,
			TopInset:    4,
			BottomInset: 4,
		}, func() {
			ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
				ui.Column(c.Key("diag-tasks-list")).Grow(1).MinWidth(0).MaxWidth(896).
					Padding(theme.Space8, theme.Space10, theme.Space12, theme.Space10).
					Gap(theme.Space12).Children(func() {
					if len(runningJobs)+len(runningSubs) > 0 {
						alertTip := ""
						if st.DiscoveryError != "" {
							alertTip = lbl.PortFailed(st.DiscoveryError)
						}
						buildTaskGroup(c, p, "running", lbl.JobRunning, len(runningJobs)+len(runningSubs), alertTip, true, nil, ic, func() {
							for _, sub := range runningSubs {
								buildSubagentCard(c, p, st, host, sub, lbl, ic, now)
							}
							for _, job := range runningJobs {
								buildJobCard(c, p, st, host, job, lbl, ic, now, job.ID == locatedID)
							}
						})
					}
					if len(endedJobs)+len(endedSubs) > 0 {
						buildTaskGroup(c, p, "ended", lbl.JobEnded, len(endedJobs)+len(endedSubs), "", st.EndedOpen, func() {
							st.EndedOpen = !st.EndedOpen
						}, ic, func() {
							for _, sub := range endedSubs {
								buildSubagentCard(c, p, st, host, sub, lbl, ic, now)
							}
							for _, job := range endedJobs {
								buildJobCard(c, p, st, host, job, lbl, ic, now, job.ID == locatedID)
							}
						})
					}
				})
			})
		})
	})
}

func buildTasksToolbar(c *ui.Context, p theme.Palette, st *statediag.JobsPanelState, host TasksHost, lbl Labels, ic Icons) {
	ui.Row(c.Key("diag-tasks-toolbar")).FillWidth().Shrink(0).
		Padding(theme.Space6, theme.Space10, theme.Space6, theme.Space10).
		Gap(theme.Space6).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		sel := int(st.Filter)
		if form.Segmented(c, p, "diag-tasks-filter", &sel, []string{lbl.FilterAll, lbl.JobRunning, lbl.JobEnded}, true, host.Reduced || p.Reduced) {
			st.Filter = statediag.JobFilter(sel)
		}
		ui.Spacer(c)
		if host.OnDiscoverEndpoints != nil {
			action.IconButton(c, p, action.IconSpec{
				Key:      "diag-tasks-refresh",
				Icon:     ic.Refresh,
				Label:    lbl.Refresh,
				Tooltip:  lbl.Refresh,
				Size:     theme.HeightSM,
				IconSize: 13,
				Radius:   p.RSM,
				OnClick: func() {
					st.ActionError = ""
					st.DiscoveryError = ""
					host.OnDiscoverEndpoints(host.SessionID, host.Jobs)
				},
			})
		}
	})
}

func buildTaskGroup(c *ui.Context, p theme.Palette, kind, title string, count int, alertTip string, open bool, onToggle func(), ic Icons, body func()) {
	ui.Column(c.Key("diag-tasks-group-" + kind)).FillWidth().Gap(theme.Space6).Children(func() {
		ui.Row(c.Key("diag-tasks-group-head-" + kind)).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			renderTitle := func(fg ui.Color) {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					if onToggle != nil {
						rot := float32(0)
						if open {
							rot = 90
						}
						ui.Icon(c, ic.Chevron).Size(12, 12).TextColor(fg).Rotate(rot).Shrink(0)
					}
					ui.Text(c, title).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
					ui.Text(c, strconv.Itoa(count)).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine()
				})
			}
			if onToggle != nil {
				btn := ui.ButtonBase(c.Key("diag-tasks-group-toggle-"+kind)).Padding(theme.Space2, theme.Space4).
					Radius(p.RSM).Cursor(ui.CursorPointer).Label(title).Expanded(open)
				fg := p.InkFaint
				if btn.Hovered() {
					fg = p.InkMuted
				}
				p.Hover(btn.TextColor(fg))
				btn.OnClick(onToggle)
				btn.Children(func() { renderTitle(fg) })
			} else {
				ui.Box(c).Padding(theme.Space2, theme.Space4).Children(func() { renderTitle(p.InkMuted) })
			}
			ui.Spacer(c)
			if alertTip != "" {
				ui.Box(c.Key("diag-tasks-port-alert")).Tooltip(alertTip).Label(alertTip).Children(func() {
					ui.Icon(c, ic.Alert).Size(12, 12).TextColor(p.Warning)
				})
			}
		})
		if open && body != nil {
			ui.Column(c.Key("diag-tasks-group-body-" + kind)).FillWidth().Gap(theme.Space6).Children(body)
		}
	})
}

func partitionSubagents(list []statediag.SubagentItem, filter statediag.JobFilter) (running, ended []statediag.SubagentItem) {
	for _, item := range list {
		if item.Active() {
			running = append(running, item)
		} else {
			ended = append(ended, item)
		}
	}
	switch filter {
	case statediag.JobFilterRunning:
		return running, nil
	case statediag.JobFilterEnded:
		return nil, ended
	default:
		return running, ended
	}
}
