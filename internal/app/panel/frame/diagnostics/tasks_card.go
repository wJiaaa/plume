// tasks_card.go 画「后台任务」面板里的一条后台任务：行首运行指示、标题、来源、实时计时、常显的停止按钮和箭头；
// 在「运行中」里收起时标题下是最新一行输出，开着服务的列出端口（打开、复制这类次要操作悬停才出现）；展开后在细分隔线下
// 列出命令和输出尾窗。停止中换成「停止中」和红色的强制结束。
package diagnostics

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// jobRowOpts 是一条任务所在的位置：First 为真时是这一组的第一行；Live 为真时在「运行中」里（含刚结束还在停留的），
// 标题下写最新一行输出、右侧留着停止按钮的位置；ScrollHere 为真时画出来后滚到它（从别处定位过来）。
type jobRowOpts struct {
	First      func() bool
	Live       bool
	ScrollHere bool
}

func buildJobRow(
	st *statediag.JobsPanelState,
	host TasksHost,
	bridge *tasksBridge,
	jobID string,
	lookupJob func(string) (bgjobs.JobSnapshot, bool),
	ic Icons,
	opts jobRowOpts,
) {
	job := func() bgjobs.JobSnapshot {
		j, _ := lookupJob(jobID)
		return j
	}
	isExpanded := func() bool {
		_ = bridge.rev.Get()
		return st.IsExpanded(jobID)
	}
	reduced := host.reducedFn()
	cache := st.OutputCacheFor(jobID)
	if j, ok := peekJob(host, jobID); ok && opts.Live && cache.LastLineAt.IsZero() {
		updateLatestLine(cache, host, j, host.nowAt(bridge.tick.Peek()), false)
	}
	spec := taskRowSpec{
		Key:     "diag-job-card-" + jobID,
		First:   opts.First,
		Glyph:   func() string { return jobGlyph(job()) },
		Title:   func() string { return jobTitle(job()) },
		Tooltip: func() string { return job().Command },
		Ended:   func() bool { return job().FinishedAt != nil },
		Badge: func() {
			ui.Show(func() bool { return job().Kind == bgjobs.KindMonitor }, func() {
				display.Badge(display.BadgeSpec{Text: locales.DiagMonitorBadge, Tone: display.BadgeInfo})
			})
		},
		Meta: func() {
			ui.Text(func() string {
				j, ok := lookupJob(jobID)
				if !ok {
					return ""
				}
				return jobMetaText(j, host.nowAt(bridge.tick.Get()))
			}).Style(
				s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
				s.TextColor(theme.ColorOf(theme.Reader(), func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		},
		Actions:  func() { buildJobActions(st, host, bridge, jobID, lookupJob, ic, opts.Live) },
		Expanded: isExpanded,
		OnToggle: func() {
			if st.ToggleExpanded(jobID) {
				if j, ok := peekJob(host, jobID); ok && !st.OutputCacheFor(jobID).Loaded {
					readJobTailIntoCache(st.OutputCacheFor(jobID), host, j, host.nowAt(bridge.tick.Peek()))
				}
			}
			bridge.syncFromState()
		},
		Highlight: func() bool {
			if bridge.highlightJobID.Get() != jobID {
				return false
			}
			lit, _ := st.IsHighlighted(jobID, host.nowAt(bridge.tick.Get()))
			return lit
		},
		Sub:     func() { buildJobSubLines(st, host, bridge, jobID, lookupJob, ic, isExpanded, opts.Live) },
		Body:    func() { buildJobExpandedBody(st, host, bridge, jobID, lookupJob) },
		Reduced: reduced,
	}
	if host.SessionLabel != nil {
		// 汇总多个会话时标出任务来自哪个会话（例如「拍档 · 项目」）。
		spec.Label = func() string { return host.sessionLabel(job().SessionID) }
	}
	row := buildTaskRow(spec, host, ic)
	if c := ui.Current(); opts.ScrollHere && c != nil {
		c.Post(func() {
			if row.Valid() {
				row.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
		})
	}
}

func jobTitle(job bgjobs.JobSnapshot) string {
	if title := strings.TrimSpace(job.Description); title != "" {
		return title
	}
	return strings.TrimSpace(job.Command)
}

// jobGlyph 是任务行首该画的图标：在跑（含停止中）是运行指示，结束后按结果画对勾、叉或停下。
func jobGlyph(job bgjobs.JobSnapshot) string {
	if job.FinishedAt == nil {
		return glyphRun
	}
	switch _, tone := jobOutcomeBadge(job); tone {
	case display.BadgeSuccess:
		return glyphOK
	case display.BadgeDanger:
		return glyphFail
	}
	return glyphStop
}

// jobMetaText 是右侧读数：在跑时是实时计时；结束后是用了多久，没顺利结束的前面写上结果（如「退出码 1」「已停止」）。
func jobMetaText(job bgjobs.JobSnapshot, now time.Time) string {
	if job.FinishedAt == nil {
		return FormatElapsedSec(job.StartedAt, now)
	}
	took := FormatElapsedSec(job.StartedAt, *job.FinishedAt)
	if text, tone := jobOutcomeBadge(job); tone != display.BadgeSuccess {
		return text + " · " + took
	}
	return took
}

// buildJobActions 画右侧常显的操作：在跑时是停止按钮，停止中是「停止中」和红色的强制结束。只有「运行中」里的行有；
// 任务结束后停止按钮原地淡出、点不着，位置留着，读数不跟着挪，等这一行挪去「已结束」。
func buildJobActions(
	st *statediag.JobsPanelState,
	host TasksHost,
	bridge *tasksBridge,
	jobID string,
	lookupJob func(string) (bgjobs.JobSnapshot, bool),
	ic Icons,
	live bool,
) {
	if !live {
		return
	}
	pal := theme.Reader()
	ended := func() bool {
		job, ok := lookupJob(jobID)
		return !ok || job.FinishedAt != nil
	}
	stopping := ui.NewMemo(func() bool {
		job, ok := lookupJob(jobID)
		return ok && job.FinishedAt == nil && job.Status == bgjobs.StatusStopping
	})
	busy := func() bool { return bridge.busyJobID.Get() == jobID }
	ui.Row().Key("diag-job-actions-"+jobID).Style(
		s.Height(theme.HeightSM), s.NoShrink(true), s.Gap(theme.Space6), s.Align(s.Center),
	).Children(func() {
		ui.DynamicOn(stopping.Get, func(isStopping bool) {
			if isStopping {
				ui.Text(locales.DiagJobStopping).Style(
					s.FontSize(theme.FontCaption), s.SingleLine(true), s.NoShrink(true),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
				buildForceKillButton(st, host, bridge, jobID, ic, busy)
				return
			}
			ui.Box().Style(
				s.Dynamic(func() s.Attr {
					if ended() {
						return s.Opacity(0)
					}
					return s.Opacity(1)
				}),
				fadeAttr(host.Reduced),
			).IgnoreInput(ended).Children(func() {
				buildStopButton(st, host, bridge, jobID, ic, func() bool { return busy() || ended() })
			})
		})
	})
}

func buildStopButton(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, jobID string, ic Icons, disabled func() bool) {
	pal := theme.Reader()
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:      "diag-job-stop-" + jobID,
		Label:    locales.DiagStop,
		Tooltip:  locales.DiagStop,
		Tone:     primitive.ToneBare,
		Radius:   primitive.RadiusSM,
		Width:    theme.HeightSM,
		Height:   theme.HeightSM,
		Align:    s.Center,
		Justify:  s.Center,
		Disabled: disabled,
		ExtraStyle: []s.Attr{
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RSM), s.Hover(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating))
			}),
		},
		OnClick: func() {
			if host.OnStopJob == nil {
				return
			}
			st.BusyJobID = jobID
			st.ActionError = ""
			err := host.OnStopJob(host.currentSessionID(), jobID, false)
			st.BusyJobID = ""
			if err != nil {
				st.ActionError = err.Error()
			}
			bridge.syncFromState()
		},
		Children: func(primitive.InteractiveState) {
			ui.Icon(ic.Stop).Style(s.Width(10), s.Height(10), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })))
		},
	})
}

func buildForceKillButton(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, jobID string, ic Icons, busy func() bool) {
	pal := theme.Reader()
	danger := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:      "diag-job-kill-" + jobID,
		Label:    locales.DiagForceKill,
		Tooltip:  locales.DiagForceKill,
		Tone:     primitive.ToneBare,
		Radius:   primitive.RadiusSM,
		Width:    theme.HeightSM,
		Height:   theme.HeightSM,
		Align:    s.Center,
		Justify:  s.Center,
		Disabled: busy,
		ExtraStyle: []s.Attr{
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RSM), s.Background(cur.Danger.Alpha(0.14)), s.Hover(s.Background(cur.Danger.Alpha(0.22))), theme.HoverAttr(cur.Animating))
			}),
		},
		OnClick: func() {
			if job, ok := peekJob(host, jobID); ok {
				st.RequestForceKill(job)
				bridge.syncFromState()
			}
		},
		Children: func(primitive.InteractiveState) {
			ui.Icon(ic.ForceKill).Style(s.Width(13), s.Height(13), s.TextColor(danger))
		},
	})
}

// fadeAttr 让透明度变化走一小段过渡（停止按钮在任务结束时原地淡出），减少动效时直接变。
func fadeAttr(reduced bool) s.Attr {
	if reduced {
		return ui.Animate(nil)
	}
	return theme.MotionAttr(motion.Spec{
		Transition: ui.Transition{Animation: ui.Animation{Duration: revealDur, Ease: motion.EaseOut}, Opacity: true},
	})
}

// buildJobSubLines 画标题下常驻的几行：「运行中」里收起时的最新一行输出、开着服务的端口、出错原因。
func buildJobSubLines(
	st *statediag.JobsPanelState,
	host TasksHost,
	bridge *tasksBridge,
	jobID string,
	lookupJob func(string) (bgjobs.JobSnapshot, bool),
	ic Icons,
	isExpanded func() bool,
	live bool,
) {
	pal := theme.Reader()
	reduced := host.reducedFn()
	if live {
		cache := st.OutputCacheFor(jobID)
		latest := func() string {
			_, _ = bridge.rev.Get(), bridge.tick.Get()
			return cache.LastLine
		}
		seq := func() uint64 {
			_, _ = bridge.rev.Get(), bridge.tick.Get()
			return cache.LastLineSeq
		}
		display.CollapseSpring("diag-job-line-"+jobID, func() bool { return !isExpanded() && latest() != "" }, reduced, func() {
			ui.Box().Style(s.Width(s.Fill), s.Padding(0, theme.Space10, theme.Space6, rowIndent)).Children(func() {
				buildLatestLine("diag-job-line-text-"+jobID, latest, seq, reduced)
			})
		})
	}

	epsMemo := ui.NewMemoFunc(func() []bgjobs.ServiceEndpoint {
		job, ok := lookupJob(jobID)
		if !ok || job.FinishedAt != nil {
			return nil
		}
		return st.EndpointsFor(job)
	}, slices.Equal)
	ui.Show(func() bool { return len(epsMemo.Get()) > 0 }, func() {
		buildJobEndpoints(host, jobID, epsMemo, ic)
	})

	errText := func() string {
		job, _ := lookupJob(jobID)
		return strings.TrimSpace(job.ErrText)
	}
	ui.Show(func() bool { return errText() != "" }, func() {
		ui.Box().Key("diag-job-err-"+jobID).Style(s.Width(s.Fill), s.Padding(0, theme.Space12, theme.Space8, rowIndent)).Children(func() {
			ui.Text(errText).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })))
		})
	})
}

// buildJobEndpoints 列出任务开着的服务端口：地址签点了就打开，打开、复制这类次要按钮悬停或键盘聚焦到这一行时才出现。
func buildJobEndpoints(
	host TasksHost,
	jobID string,
	epsReader ui.Reader[[]bgjobs.ServiceEndpoint],
	ic Icons,
) {
	pal := theme.Reader()
	inkMuted := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	type epEntry struct {
		idx int
		ep  bgjobs.ServiceEndpoint
	}
	entries := ui.NewMemoFunc(func() []epEntry {
		eps := epsReader.Get()
		out := make([]epEntry, len(eps))
		for i, raw := range eps {
			out[i] = epEntry{idx: i, ep: raw}
		}
		return out
	}, slices.Equal)
	ui.Column().Key("diag-job-eps-"+jobID).Style(
		s.Width(s.Fill), s.Padding(0, theme.Space10, theme.Space6, rowIndent), s.Gap(theme.Space4),
	).Children(func() {
		ui.For(entries.Get, func(ent epEntry) string {
			return fmt.Sprintf("%d|%s:%d|%s", ent.idx, ent.ep.Host, ent.ep.Port, ent.ep.URL)
		}, func(ent epEntry) {
			idx, ep := ent.idx, ent.ep
			addr := fmt.Sprintf("%s:%d", ep.Host, ep.Port)
			if ep.Host == "" {
				addr = fmt.Sprintf("127.0.0.1:%d", ep.Port)
			}
			copyVal := ep.URL
			if copyVal == "" {
				copyVal = addr
			}
			rowKey := fmt.Sprintf("diag-job-ep-%s-%d", jobID, idx)
			ui.Row().Key(rowKey).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
				var tipFn func() string
				var onClick func()
				if ep.URL != "" {
					url := ep.URL
					tipFn = func() string { return url }
					onClick = func() {
						if host.OnOpenURL != nil {
							host.OnOpenURL(url, host.currentSessionID())
						} else if host.OnOpenExternal != nil {
							host.OnOpenExternal(url)
						}
					}
				}
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:     rowKey + "-chip",
					Label:   func() string { return addr },
					Tooltip: tipFn,
					Tone:    primitive.ToneBare,
					Radius:  primitive.RadiusSM,
					Height:  theme.HeightXS,
					Padding: s.Padding(0, theme.Space6),
					Align:   s.Center,
					ExtraStyle: []s.Attr{
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							attrs := []s.Attr{s.Radius(cur.RSM), s.BorderWidth(1), s.BorderColor(cur.LineSoft), theme.HoverAttr(cur.Animating)}
							if ep.URL != "" {
								attrs = append(attrs, s.Hover(s.Background(cur.CardHover)))
							} else {
								attrs = append(attrs, s.Cursor(s.CursorDefault))
							}
							return s.Of(attrs...)
						}),
					},
					OnClick: onClick,
					Children: func(primitive.InteractiveState) {
						ui.Text(addr).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(inkMuted), s.SingleLine(true))
					},
				})
				ui.Spacer()
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), revealOnRowHover(host.Reduced)).Children(func() {
					buildEndpointSecondary(host, rowKey, ep, copyVal, ic)
				})
			})
		})
	})
}

func buildEndpointSecondary(host TasksHost, rowKey string, ep bgjobs.ServiceEndpoint, copyVal string, ic Icons) {
	if ep.URL != "" {
		if host.OnOpenURL != nil {
			action.IconButton(action.IconSpec{
				Key:      rowKey + "-open",
				Icon:     ic.OpenBuiltin,
				Label:    locales.DiagOpenBuiltin,
				Tooltip:  locales.DiagOpenBuiltin,
				Size:     theme.HeightXS,
				IconSize: 12,
				OnClick:  func() { host.OnOpenURL(ep.URL, host.currentSessionID()) },
			})
		}
		if host.OnOpenExternal != nil {
			extLabelFn := locales.DiagOpenSystem
			if host.OnOpenURL == nil {
				extLabelFn = locales.DiagOpenInBrowser
			}
			action.IconButton(action.IconSpec{
				Key:      rowKey + "-ext",
				Icon:     ic.OpenSystem,
				Label:    extLabelFn,
				Tooltip:  extLabelFn,
				Size:     theme.HeightXS,
				IconSize: 12,
				OnClick:  func() { host.OnOpenExternal(ep.URL) },
			})
		}
	}
	action.CopyButton(action.CopySpec{
		Key:      rowKey + "-copy",
		Label:    locales.DiagCopyURL(),
		Tooltip:  locales.DiagCopyURL(),
		Text:     func() string { return copyVal },
		Size:     theme.HeightXS,
		IconSize: 12,
		OnWrite:  host.OnCopyText,
	})
}
