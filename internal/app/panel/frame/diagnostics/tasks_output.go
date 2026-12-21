// tasks_output.go 渲染后台任务展开后的输出（默认 256KiB 尾窗，查看完整日志打开 ≤2MiB 抽屉）、收起时标题下最新一行的读取，
// 以及子智能体的一行。
package diagnostics

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

// buildJobExpandedBody 画展开后细分隔线下的内容：命令、读取出错或只截了尾窗的提示、可滚动的输出（最高 240）。不填底色，也不再套一层框。
func buildJobExpandedBody(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, jobID string, lookupJob func(string) (bgjobs.JobSnapshot, bool)) {
	pal := theme.Reader()
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	cache := st.OutputCacheFor(jobID)
	if !cache.Loaded {
		if job, ok := peekJob(host, jobID); ok {
			readJobTailIntoCache(cache, host, job, host.nowAt(bridge.tick.Peek()))
		}
	}

	ui.Column().Key("diag-job-body-"+jobID).Style(
		s.Width(s.Fill), s.Padding(theme.Space8, theme.Space12, theme.Space10, rowIndent), s.Gap(theme.Space6),
	).Children(func() {
		ui.Box().Key("diag-job-cmd-" + jobID).Style(s.Width(s.Fill)).Children(func() {
			ui.Text(func() string {
				job, _ := lookupJob(jobID)
				return "$ " + job.Command
			}).Selectable().Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(inkFaint))
		})

		ui.Show(func() bool {
			_ = bridge.rev.Get()
			_ = bridge.tick.Get()
			return cache.Error != ""
		}, func() {
			ui.Text(func() string {
				_ = bridge.rev.Get()
				_ = bridge.tick.Get()
				return cache.Error
			}).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })))
		})

		ui.Show(func() bool {
			_ = bridge.rev.Get()
			_ = bridge.tick.Get()
			return cache.Truncated
		}, func() {
			ui.Row().Key("diag-job-tail-bar-"+jobID).Style(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true),
			).Children(func() {
				ui.Text(locales.DiagTailNotice).Style(s.FontSize(theme.FontLabel), s.TextColor(inkFaint))
				action.Button(action.ButtonSpec{
					Key:   "diag-job-full-btn-" + jobID,
					Label: locales.DiagFullOutput,
					Tone:  action.ToneGhost,
					Size:  action.SizeXS,
					OnClick: func() {
						if job, ok := peekJob(host, jobID); ok {
							openFullJobLog(st, host, job)
							bridge.syncFromState()
						}
					},
				})
			})
		})

		// 最高 240 的可滚动输出。
		layout.NativeScroll("diag-job-out-scroll-"+jobID, cache.ScrollState(), layout.NativeScrollOptions{
			MaxHeight:   statediag.JobOutputBoxHeight,
			GuardNested: true,
			TopInset:    2,
			BottomInset: func() float32 { return 2 },
		}, func() {
			outKind := ui.NewMemo(func() int {
				_ = bridge.rev.Get()
				_ = bridge.tick.Get()
				if cache.Text != "" {
					return 1
				}
				if cache.Loading {
					return 2
				}
				return 0
			})
			ui.DynamicOn(outKind.Get, func(kind int) {
				switch kind {
				case 1:
					// 日志末尾的换行不画成一行空白，输出下面不留一截空。
					ui.Text(func() string {
						_ = bridge.rev.Get()
						_ = bridge.tick.Get()
						return strings.TrimRight(cache.Text, "\n")
					}).Selectable().Style(
						s.Font("monospace"),
						s.FontSize(theme.FontLabel),
						s.LineHeight(1.45),
						s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.CodeFg })),
					)
				case 2:
					ui.Text(locales.DiagLoading).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
				default:
					ui.Text(locales.DiagNoOutput).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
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

// buildSubagentRow 画一个子智能体：行首按状态画运行指示、排队、对勾或叉，右侧是计时或结果；整行点了打开它的会话，箭头朝右不转。
// 「运行中」里在跑时右侧常显停止按钮，结束后它原地淡出。
func buildSubagentRow(
	st *statediag.JobsPanelState,
	host TasksHost,
	bridge *tasksBridge,
	subID string,
	lookupSub func(string) (statediag.SubagentItem, bool),
	ic Icons,
	first func() bool,
	live bool,
) {
	sub := func() statediag.SubagentItem {
		it, _ := lookupSub(subID)
		return it
	}
	buildTaskRow(taskRowSpec{
		Key:   "diag-sub-card-" + subID,
		First: first,
		Glyph: func() string { return subagentGlyph(sub().State) },
		Title: func() string { return subagentTitle(sub()) },
		Ended: func() bool { return !sub().Active() },
		Meta: func() {
			ui.Text(func() string { return subagentMetaText(sub(), host.nowAt(bridge.tick.Get())) }).Style(
				s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
				s.TextColor(theme.ColorOf(theme.Reader(), func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		},
		Actions: func() {
			if !live || host.OnStopSubagent == nil {
				return
			}
			ended := func() bool { return !sub().Active() }
			ui.Box().Key("diag-sub-actions-"+subID).Style(
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					if ended() {
						return s.Opacity(0)
					}
					return s.Opacity(1)
				}),
				fadeAttr(host.Reduced),
			).IgnoreInput(ended).Children(func() {
				buildSubagentStopButton(st, host, bridge, subID, ic, func() bool { return ended() || bridge.busyJobID.Get() == subID })
			})
		},
		OnToggle: func() {
			if host.OnOpenSubagent != nil {
				host.OnOpenSubagent(host.currentSessionID(), subID)
			}
		},
		Reduced: host.reducedFn(),
	}, host, ic)
}

func buildSubagentStopButton(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, subID string, ic Icons, disabled func() bool) {
	action.IconButton(action.IconSpec{
		Key:      "diag-sub-stop-" + subID,
		Icon:     ic.Stop,
		Label:    locales.DiagStop,
		Tooltip:  locales.DiagStop,
		Size:     theme.HeightSM,
		IconSize: 10,
		Disabled: disabled,
		OnClick: func() {
			st.BusyJobID = subID
			err := host.OnStopSubagent(subID)
			st.BusyJobID = ""
			if err != nil {
				st.ActionError = err.Error()
			}
			bridge.syncFromState()
		},
	})
}

func subagentTitle(sub statediag.SubagentItem) string {
	if title := strings.TrimSpace(sub.Title); title != "" {
		return title
	}
	return locales.DiagSubagent()
}

func subagentGlyph(state statediag.SubagentTaskState) string {
	switch state {
	case statediag.SubagentQueued:
		return glyphQueued
	case statediag.SubagentRunning:
		return glyphRun
	case statediag.SubagentDone:
		return glyphOK
	case statediag.SubagentFailed:
		return glyphFail
	}
	return glyphStop
}

// subagentMetaText 是子智能体右侧的读数：排队时写「排队中」，在跑时是实时计时，结束后是用了多久，没顺利结束的前面写上结果。
func subagentMetaText(sub statediag.SubagentItem, now time.Time) string {
	if sub.State == statediag.SubagentQueued {
		return locales.DiagQueued()
	}
	if sub.Active() {
		if sub.StartedAt == nil {
			return ""
		}
		return FormatElapsedSec(*sub.StartedAt, now)
	}
	text, tone := subagentOutcomeBadge(sub.State)
	if sub.StartedAt == nil || sub.FinishedAt == nil {
		return text
	}
	took := FormatElapsedSec(*sub.StartedAt, *sub.FinishedAt)
	if tone == display.BadgeSuccess {
		return took
	}
	return text + " · " + took
}

func jobOutcomeBadge(job bgjobs.JobSnapshot) (string, display.BadgeTone) {
	if job.ExitCode != nil {
		if *job.ExitCode == 0 {
			return locales.DiagJobDone(), display.BadgeSuccess
		}
		return fmt.Sprintf("%s %d", locales.DiagExitCode(), *job.ExitCode), display.BadgeDanger
	}
	if job.Status == bgjobs.StatusFailed || job.ErrText != "" {
		return locales.DiagJobFailed(), display.BadgeDanger
	}
	return locales.DiagJobStopped(), display.BadgeNeutral
}

func subagentOutcomeBadge(state statediag.SubagentTaskState) (string, display.BadgeTone) {
	switch state {
	case statediag.SubagentDone:
		return locales.DiagJobDone(), display.BadgeSuccess
	case statediag.SubagentFailed:
		return locales.DiagJobFailed(), display.BadgeDanger
	default:
		return locales.DiagJobStopped(), display.BadgeNeutral
	}
}

func copyText(cb func(string), text string) {
	if text == "" {
		return
	}
	if cb != nil {
		cb(text)
		return
	}
	mygo.Clipboard.WriteText(text)
}

func peekJob(host TasksHost, id string) (bgjobs.JobSnapshot, bool) {
	for _, j := range host.currentJobs() {
		if j.ID == id {
			return j, true
		}
	}
	return bgjobs.JobSnapshot{}, false
}

func nextTasksRefreshDelay(st *statediag.JobsPanelState, jobs []bgjobs.JobSnapshot, subs []statediag.SubagentItem, now time.Time) time.Duration {
	var best time.Duration
	for _, j := range jobs {
		if j.FinishedAt == nil {
			best = time.Second
			break
		}
	}
	for i := 0; best == 0 && i < len(subs); i++ {
		if subs[i].Active() {
			best = time.Second
		}
	}
	if st != nil && st.HighlightJobID != "" {
		if lit, rem := st.IsHighlighted(st.HighlightJobID, now); lit && rem > 0 && (best == 0 || rem < best) {
			best = rem
		}
	}
	return best
}

// refreshRunningOutputs 在每一跳里刷新「运行中」各行（含刚结束还在停留的）的输出：展开着的重读尾窗（收尾了就不再读），
// 顺手从尾窗取最新一行；收起着的只读最新一行，最多每秒一次。
func refreshRunningOutputs(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, jobs []bgjobs.JobSnapshot, now time.Time) {
	if st == nil {
		return
	}
	for _, job := range jobs {
		if job.FinishedAt != nil && !bridge.holding("job:"+job.ID, now) {
			continue
		}
		cache := st.OutputCacheFor(job.ID)
		if st.IsExpanded(job.ID) {
			if !cache.Loaded || (!cache.Done && now.Sub(cache.UpdatedAt) >= time.Second) {
				readJobTailIntoCache(cache, host, job, now)
				setLatestLine(cache, bgjobs.LastOutputLine(cache.Text), now, false)
			}
			continue
		}
		if now.Sub(cache.LastLineAt) >= time.Second {
			updateLatestLine(cache, host, job, now, true)
		}
	}
}

// updateLatestLine 读任务日志的最新一行换上去（去掉颜色控制符，\r 覆盖的取最后一次，跳过空行）。
func updateLatestLine(cache *statediag.JobOutputCache, host TasksHost, job bgjobs.JobSnapshot, now time.Time, animate bool) {
	setLatestLine(cache, readLatestLine(host, job), now, animate)
}

// setLatestLine 换上新的最新一行。animate 为真、原来有一行、离上次换行动画也够久时 LastLineSeq 加一，旧行往上淡出、新行淡入；
// 否则只换字（第一次出现、展开着、来得比动画还快）。读不到或没变时只记下读过的时刻。
func setLatestLine(cache *statediag.JobOutputCache, line string, now time.Time, animate bool) {
	cache.LastLineAt = now
	if line == "" || line == cache.LastLine {
		return
	}
	if animate && cache.LastLine != "" && now.Sub(cache.LastLineSwapAt) >= latestLineExitDur+latestLineEnterDur {
		cache.LastLineSeq++
		cache.LastLineSwapAt = now
	}
	cache.LastLine = line
}

// readLatestLine 读任务日志的最新一行；宿主给了 OnReadTail 时从它读到的尾窗里取，否则只读日志文件最后 8KiB。
func readLatestLine(host TasksHost, job bgjobs.JobSnapshot) string {
	if host.OnReadTail != nil {
		text, _, err := host.OnReadTail(job)
		if err != nil {
			return ""
		}
		return bgjobs.LastOutputLine(text)
	}
	if strings.TrimSpace(job.LogPath) == "" {
		return ""
	}
	line, err := bgjobs.ReadLastLine(job.LogPath, host.ScratchRoot)
	if err != nil {
		return ""
	}
	return line
}

func jobIDsOf(jobs []bgjobs.JobSnapshot) []string {
	out := make([]string, len(jobs))
	for i, j := range jobs {
		out[i] = j.ID
	}
	return out
}

func subagentIDsOf(list []statediag.SubagentItem) []string {
	out := make([]string, len(list))
	for i, item := range list {
		out[i] = item.ID
	}
	return out
}

func partitionSubagents(list []statediag.SubagentItem, filter statediag.JobFilter) (running, ended []statediag.SubagentItem) {
	for _, item := range list {
		if item.Active() {
			running = append(running, item)
		} else {
			ended = append(ended, item)
		}
	}
	if filter == statediag.JobFilterRunning {
		return running, nil
	}
	if filter == statediag.JobFilterEnded {
		return nil, ended
	}
	return running, ended
}
