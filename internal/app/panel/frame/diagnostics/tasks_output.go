// tasks_output.go 渲染后台任务 240px 尾窗输出日志区（默认 256KiB 尾窗 + 查看完整日志触发 ≤2MiB 抽屉）与子 Agent 摘要卡片。
package diagnostics

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

func buildJobExpandedBody(
	c *ui.Context,
	p theme.Palette,
	st *statediag.JobsPanelState,
	host TasksHost,
	job bgjobs.JobSnapshot,
	lbl Labels,
	now time.Time,
) {
	cache := st.OutputCacheFor(job.ID)
	needRead := !cache.Loaded || (job.FinishedAt == nil && now.Sub(cache.UpdatedAt) >= time.Second)
	if needRead {
		readJobTailIntoCache(cache, host, job, now)
	}

	ui.Column(c.Key("diag-job-body-"+job.ID)).FillWidth().Padding(0, theme.Space12, theme.Space10, 32).
		Gap(theme.Space6).Children(func() {
		ui.Box(c.Key("diag-job-cmd-"+job.ID)).FillWidth().Padding(0, 0, theme.Space6, 0).
			BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
			ui.Text(c, "$ "+job.Command).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint)
		})

		if cache.Error != "" {
			ui.Text(c, cache.Error).FontSize(theme.FontCaption).TextColor(p.Danger)
		}
		if cache.Truncated {
			ui.Row(c.Key("diag-job-tail-bar-" + job.ID)).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
				ui.Text(c, lbl.TailNotice).FontSize(theme.FontLabel).TextColor(p.InkFaint)
				action.Button(c, p, action.ButtonSpec{
					Key:   "diag-job-full-btn-" + job.ID,
					Label: lbl.FullOutput,
					Tone:  action.ToneGhost,
					Size:  action.SizeXS,
					OnClick: func() {
						openFullJobLog(st, host, job)
					},
				})
			})
		}

		// 240px 固定上限的可滚动输出日志区。
		outWrap := ui.Box(c.Key("diag-job-out-wrap-"+job.ID)).FillWidth().MaxHeight(statediag.JobOutputBoxHeight).
			Radius(p.RSM).Background(p.CodeBg).Padding(theme.Space6, theme.Space8).Clip()
		outWrap.Children(func() {
			scroller := ui.Scroll(c.Key("diag-job-out-scroll-" + job.ID)).FillWidth().MaxHeight(statediag.JobOutputBoxHeight - theme.Space12).
				TrackScroll(&cache.Scroll).
				ScrollbarStyle(layout.SubtleScrollbarStyle(p, 6))
			scroller.Children(func() {
				if cache.Text != "" {
					ui.Text(c, cache.Text).Font("monospace").FontSize(theme.FontLabel).LineHeight(1.45).TextColor(p.CodeFg)
				} else if cache.Loading {
					ui.Text(c, lbl.Loading).FontSize(theme.FontCaption).TextColor(p.InkFaint)
				} else {
					ui.Text(c, lbl.NoOutput).FontSize(theme.FontCaption).TextColor(p.InkFaint)
				}
			})
		})
	})
}

func readJobTailIntoCache(cache *statediag.JobOutputCache, host TasksHost, job bgjobs.JobSnapshot, now time.Time) {
	cache.Loaded = true
	cache.Loading = false
	cache.UpdatedAt = now
	cache.Done = job.FinishedAt != nil

	var (
		text      string
		truncated bool
		err       error
	)
	if host.OnReadTail != nil {
		text, truncated, err = host.OnReadTail(job)
	} else if strings.TrimSpace(job.LogPath) != "" {
		text, truncated, err = bgjobs.ReadTailPreview(job.LogPath, host.ScratchRoot)
	}
	if err != nil {
		cache.Error = err.Error()
		return
	}
	cache.Error = ""
	cache.Text = text
	cache.Truncated = truncated
}

func openFullJobLog(st *statediag.JobsPanelState, host TasksHost, job bgjobs.JobSnapshot) {
	st.OpenFullLog(job)
	var (
		text      string
		truncated bool
		err       error
	)
	if host.OnReadFullLog != nil {
		text, truncated, err = host.OnReadFullLog(job)
	} else if strings.TrimSpace(job.LogPath) != "" {
		text, truncated, err = bgjobs.ReadFullLogHead(job.LogPath, host.ScratchRoot)
	}
	if err != nil {
		st.SetFullLogResult(job.ID, "", false, err.Error())
		return
	}
	st.SetFullLogResult(job.ID, text, truncated, "")
}

func buildSubagentCard(
	c *ui.Context,
	p theme.Palette,
	st *statediag.JobsPanelState,
	host TasksHost,
	sub statediag.SubagentItem,
	lbl Labels,
	ic Icons,
	now time.Time,
) {
	title := strings.TrimSpace(sub.Title)
	if title == "" {
		title = lbl.Subagent
	}
	active := sub.Active()
	busy := st.BusyJobID == sub.ID

	ui.Row(c.Key("diag-sub-card-"+sub.ID)).FillWidth().Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).
		Padding(theme.Space4, theme.Space10, theme.Space4, theme.Space4).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
		openBtn := ui.ButtonBase(c.Key("diag-sub-open-"+sub.ID)).Grow(1).MinWidth(0).MinHeight(theme.HeightForm).
			Padding(theme.Space4, theme.Space8).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(title)
		bg := ui.Transparent
		if openBtn.Hovered() {
			bg = p.CardHover
		}
		p.Hover(openBtn.Background(bg))
		openBtn.OnClick(func() {
			if host.OnOpenSubagent != nil {
				host.OnOpenSubagent(host.SessionID, sub.ID)
			}
		})
		openBtn.Children(func() {
			ui.Row(c).FillWidth().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
				col := p.Ink
				if !active {
					col = p.InkMuted
				}
				ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(col).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				ui.Icon(c, ic.Chevron).Size(12, 12).TextColor(p.InkFaint).Shrink(0)
			})
		})

		switch {
		case sub.State == statediag.SubagentQueued:
			ui.Text(c, lbl.Queued).FontSize(theme.FontCaption).TextColor(p.InkFaint).Shrink(0)
		case active && sub.StartedAt != nil:
			ui.Text(c, FormatElapsedSec(*sub.StartedAt, now)).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkFaint).Shrink(0)
		case !active:
			text, tone := subagentOutcomeBadge(sub.State, lbl)
			display.Badge(c, p, display.BadgeSpec{Text: text, Tone: tone, Dot: true})
		}

		if active && host.OnStopSubagent != nil {
			action.IconButton(c, p, action.IconSpec{
				Key:      "diag-sub-stop-" + sub.ID,
				Icon:     ic.Stop,
				Label:    lbl.Stop,
				Tooltip:  lbl.Stop,
				Size:     theme.HeightSM,
				IconSize: 10,
				Radius:   p.RSM,
				Disabled: busy,
				OnClick: func() {
					st.BusyJobID = sub.ID
					err := host.OnStopSubagent(sub.ID)
					st.BusyJobID = ""
					if err != nil {
						st.ActionError = err.Error()
					}
				},
			})
		}
	})
}

func jobOutcomeBadge(job bgjobs.JobSnapshot, lbl Labels) (string, display.BadgeTone) {
	if job.ExitCode != nil {
		if *job.ExitCode == 0 {
			return lbl.JobDone, display.BadgeSuccess
		}
		return fmt.Sprintf("%s %d", lbl.ExitCode, *job.ExitCode), display.BadgeDanger
	}
	if job.Status == bgjobs.StatusFailed || job.ErrText != "" {
		return lbl.JobFailed, display.BadgeDanger
	}
	return lbl.JobStopped, display.BadgeNeutral
}

func subagentOutcomeBadge(state statediag.SubagentTaskState, lbl Labels) (string, display.BadgeTone) {
	switch state {
	case statediag.SubagentDone:
		return lbl.JobDone, display.BadgeSuccess
	case statediag.SubagentFailed:
		return lbl.JobFailed, display.BadgeDanger
	default:
		return lbl.JobStopped, display.BadgeNeutral
	}
}

func copyText(_ *ui.Context, cb func(string), text string) {
	if text == "" {
		return
	}
	if cb != nil {
		cb(text)
		return
	}
	mygo.Clipboard.WriteText(text)
}
