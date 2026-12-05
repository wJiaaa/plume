// tasks_card.go 渲染后台任务单卡头部（折叠箭头、整秒耗时计时、停止/停止中红 X 强停按钮）与端口签交互栏。
package diagnostics

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

func buildJobCard(
	c *ui.Context,
	p theme.Palette,
	st *statediag.JobsPanelState,
	host TasksHost,
	job bgjobs.JobSnapshot,
	lbl Labels,
	ic Icons,
	now time.Time,
	scrollHere bool,
) {
	ended := job.FinishedAt != nil
	expanded := st.IsExpanded(job.ID)
	highlighted, rem := st.IsHighlighted(job.ID, now)
	if highlighted && rem > 0 && c != nil {
		c.After(rem)
	}
	selected := st.SelectedJobID == job.ID

	cardBg := p.Card
	cardBorder := p.LineSoft
	if highlighted {
		cardBg = p.AccentDim
		cardBorder = p.Accent
	} else if selected {
		cardBorder = p.Line
	}

	card := ui.Column(c.Key("diag-job-card-"+job.ID)).FillWidth().Radius(p.RCard).
		Background(cardBg).Border(1, cardBorder).Clip()
	if scrollHere {
		card.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
	}

	card.Children(func() {
		buildJobCardHeader(c, p, st, host, job, lbl, ic, now, ended, expanded)
		if eps := st.EndpointsFor(job); len(eps) > 0 && !ended {
			buildJobEndpoints(c, p, host, job.ID, eps, lbl, ic)
		}
		if errText := strings.TrimSpace(job.ErrText); errText != "" {
			ui.Box(c.Key("diag-job-err-"+job.ID)).FillWidth().Padding(0, theme.Space12, theme.Space8, 32).Children(func() {
				ui.Text(c, errText).FontSize(theme.FontCaption).TextColor(p.Danger)
			})
		}
		if expanded {
			buildJobExpandedBody(c, p, st, host, job, lbl, now)
		}
	})
}

func buildJobCardHeader(
	c *ui.Context,
	p theme.Palette,
	st *statediag.JobsPanelState,
	host TasksHost,
	job bgjobs.JobSnapshot,
	lbl Labels,
	ic Icons,
	now time.Time,
	ended, expanded bool,
) {
	title := strings.TrimSpace(job.Description)
	if title == "" {
		title = strings.TrimSpace(job.Command)
	}
	busy := st.BusyJobID == job.ID

	ui.Row(c.Key("diag-job-head-"+job.ID)).FillWidth().Padding(theme.Space4, theme.Space10, theme.Space4, theme.Space4).
		Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
		toggle := ui.ButtonBase(c.Key("diag-job-toggle-"+job.ID)).Grow(1).MinWidth(0).MinHeight(theme.HeightForm).
			Padding(theme.Space4, theme.Space8).Radius(p.RBtn).Cursor(ui.CursorPointer).
			Label(title).Tooltip(job.Command).Expanded(expanded)
		bg := ui.Transparent
		if toggle.Hovered() {
			bg = p.CardHover
		}
		p.Hover(toggle.Background(bg))
		toggle.OnClick(func() {
			st.ToggleExpanded(job.ID)
		})
		toggle.Children(func() {
			ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				rot := float32(0)
				if expanded {
					rot = 90
				}
				ui.Icon(c, ic.Chevron).Size(12, 12).TextColor(p.InkFaint).Rotate(rot).Shrink(0)
				titleCol := p.Ink
				if ended {
					titleCol = p.InkMuted
				}
				ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
					TextColor(titleCol).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				if job.Kind == bgjobs.KindMonitor {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.MonitorBadge, Tone: display.BadgeInfo})
				}
			})
		})

		if ended {
			badgeText, badgeTone := jobOutcomeBadge(job, lbl)
			display.Badge(c, p, display.BadgeSpec{
				Key:  "diag-job-outcome-" + job.ID,
				Text: badgeText,
				Tone: badgeTone,
				Dot:  true,
			})
			return
		}

		// 运行中右侧：整秒耗时计时 + 停止按钮（停止中换为红色 X 触发二次强停确认）。
		ui.Text(c, FormatElapsedSec(job.StartedAt, now)).FontSize(theme.FontCaption).
			FontFeatures("tnum").TextColor(p.InkFaint).SingleLine().Shrink(0)

		if job.Status == bgjobs.StatusStopping {
			display.Badge(c, p, display.BadgeSpec{Text: lbl.JobStopping, Tone: display.BadgeWarning})
			killBtn := ui.ButtonBase(c.Key("diag-job-kill-"+job.ID)).Size(theme.HeightSM, theme.HeightSM).
				Radius(p.RSM).Center().Label(lbl.ForceKill).Tooltip(lbl.ForceKill).Disabled(busy)
			if !busy {
				killBtn.Cursor(ui.CursorPointer)
			}
			kBg := p.Danger.Alpha(0.14)
			if !busy && killBtn.Hovered() {
				kBg = p.Danger.Alpha(0.22)
			}
			p.Hover(killBtn.Background(kBg))
			killBtn.Children(func() {
				ui.Icon(c, ic.ForceKill).Size(13, 13).TextColor(p.Danger)
			})
			killBtn.OnClick(func() {
				st.RequestForceKill(job)
			})
		} else {
			stopBtn := ui.ButtonBase(c.Key("diag-job-stop-"+job.ID)).Size(theme.HeightSM, theme.HeightSM).
				Radius(p.RSM).Center().Label(lbl.Stop).Tooltip(lbl.Stop).Disabled(busy)
			if !busy {
				stopBtn.Cursor(ui.CursorPointer)
			}
			sBg := p.Elevated
			if !busy && stopBtn.Hovered() {
				sBg = p.CardHover
			}
			p.Hover(stopBtn.Background(sBg))
			stopBtn.Children(func() {
				ui.Icon(c, ic.Stop).Size(10, 10).TextColor(p.Ink)
			})
			stopBtn.OnClick(func() {
				if host.OnStopJob == nil {
					return
				}
				st.BusyJobID = job.ID
				st.ActionError = ""
				err := host.OnStopJob(host.SessionID, job.ID, false)
				st.BusyJobID = ""
				if err != nil {
					st.ActionError = err.Error()
				}
			})
		}
	})
}

func buildJobEndpoints(
	c *ui.Context,
	p theme.Palette,
	host TasksHost,
	jobID string,
	eps []bgjobs.ServiceEndpoint,
	lbl Labels,
	ic Icons,
) {
	ui.Column(c.Key("diag-job-eps-"+jobID)).FillWidth().Padding(0, theme.Space10, theme.Space6, 32).
		Gap(theme.Space4).Children(func() {
		for idx, raw := range eps {
			ep := raw
			addr := fmt.Sprintf("%s:%d", ep.Host, ep.Port)
			if ep.Host == "" {
				addr = fmt.Sprintf("127.0.0.1:%d", ep.Port)
			}
			copyVal := ep.URL
			if copyVal == "" {
				copyVal = addr
			}
			rowKey := fmt.Sprintf("diag-job-ep-%s-%d", jobID, idx)
			ui.Row(c.Key(rowKey)).FillWidth().AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
				chip := ui.ButtonBase(c.Key(rowKey+"-chip")).Height(theme.HeightXS).Padding(0, theme.Space8).
					Radius(p.RSM).AlignItems(ui.Center).Label(addr)
				bg := p.Elevated
				if ep.URL != "" {
					chip.Cursor(ui.CursorPointer).Tooltip(ep.URL)
					if chip.Hovered() {
						bg = p.CardHover
					}
					chip.OnClick(func() {
						if host.OnOpenURL != nil {
							host.OnOpenURL(ep.URL, host.SessionID)
						} else if host.OnOpenExternal != nil {
							host.OnOpenExternal(ep.URL)
						}
					})
				}
				p.Hover(chip.Background(bg))
				chip.Children(func() {
					ui.Text(c, addr).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkMuted).SingleLine()
				})

				ui.Spacer(c)
				if ep.URL != "" {
					if host.OnOpenURL != nil {
						action.IconButton(c, p, action.IconSpec{
							Key:      rowKey + "-open",
							Icon:     ic.OpenBuiltin,
							Label:    lbl.OpenBuiltin,
							Tooltip:  lbl.OpenBuiltin,
							Size:     theme.HeightXS,
							IconSize: 12,
							Radius:   p.RSM,
							OnClick:  func() { host.OnOpenURL(ep.URL, host.SessionID) },
						})
					}
					if host.OnOpenExternal != nil {
						extLabel := lbl.OpenSystem
						if host.OnOpenURL == nil {
							extLabel = "在浏览器中打开"
						}
						action.IconButton(c, p, action.IconSpec{
							Key:      rowKey + "-ext",
							Icon:     ic.OpenSystem,
							Label:    extLabel,
							Tooltip:  extLabel,
							Size:     theme.HeightXS,
							IconSize: 12,
							Radius:   p.RSM,
							OnClick:  func() { host.OnOpenExternal(ep.URL) },
						})
					}
				}
				action.CopyButton(c, p, action.CopySpec{
					Key:      rowKey + "-copy",
					Label:    lbl.CopyURL,
					Tooltip:  lbl.CopyURL,
					Text:     copyVal,
					Size:     theme.HeightXS,
					IconSize: 12,
					Radius:   p.RSM,
					OnWrite:  host.OnCopyText,
				})
			})
		}
	})
}
