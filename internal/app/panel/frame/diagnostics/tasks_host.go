// tasks_host.go 定义右侧「后台任务」面板（⌘J）的宿主契约 TasksHost 与 1.0 响应式主布局入口 BuildTasksPanel。
package diagnostics

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

// TasksHost 向后台任务面板注入会话任务快照、按需端口发现、日志读取与停止/打开链接回调。
type TasksHost struct {
	Shown       bool
	Reduced     bool
	Now         time.Time
	ScratchRoot string
	Icons       Icons

	// 1.0 响应式读源与外部修订信号。
	SessionID func() string
	Jobs      func() []bgjobs.JobSnapshot
	Subagents func() []statediag.SubagentItem
	LoadError func() string
	Revision  ui.Reader[uint64]

	// Sources 非空表示面板在汇总多个会话的任务：顶部改按来源（全部、各成员、各项目）筛，运行中的一直显示，
	// 每张卡片标上 SessionLabel 给的来源。为 nil 时照旧只看一个会话、按状态筛。
	Sources      func() []JobSource
	SessionLabel func(sessionID string) string
	// Terminals 非空时另列一组「终端」：汇总的各会话开着的终端，和任务一样按来源筛；BuildTerminal 在展开的卡片里内嵌面板标签 tabID 的终端。
	Terminals     func() []TerminalItem
	BuildTerminal func(tabID int)
	// RunningStyle 是设置里选的运行指示样式（"spinner" 转圈，其余是呼吸），行首在跑时画它；为 nil 时用呼吸。
	RunningStyle func() string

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

func (h TasksHost) currentSessionID() string {
	if h.SessionID != nil {
		return h.SessionID()
	}
	return ""
}

func (h TasksHost) currentJobs() []bgjobs.JobSnapshot {
	if h.Jobs != nil {
		return h.Jobs()
	}
	return nil
}

func (h TasksHost) currentSubagents() []statediag.SubagentItem {
	if h.Subagents != nil {
		return h.Subagents()
	}
	return nil
}

func (h TasksHost) aggregate() bool { return h.Sources != nil }

func (h TasksHost) currentSources() []JobSource {
	if h.Sources != nil {
		return h.Sources()
	}
	return nil
}

func (h TasksHost) currentTerminals() []TerminalItem {
	if h.Terminals != nil {
		return h.Terminals()
	}
	return nil
}

func (h TasksHost) sessionLabel(sessionID string) string {
	if h.SessionLabel != nil {
		return strings.TrimSpace(h.SessionLabel(sessionID))
	}
	return ""
}

func (h TasksHost) currentLoadError() string {
	if h.LoadError != nil {
		return strings.TrimSpace(h.LoadError())
	}
	return ""
}

func (h TasksHost) runningStyle() string {
	if h.RunningStyle != nil {
		return h.RunningStyle()
	}
	return ""
}

// reducedFn 返回此刻要不要减少动效：设置里开了「减少动效」，或窗口跟着系统减弱了动态效果；热切换时跟着变，不用重建。
func (h TasksHost) reducedFn() func() bool {
	themeReduced := theme.Reduced()
	fixed := h.Reduced
	return func() bool { return fixed || themeReduced() }
}

func (h TasksHost) nowAt(tick time.Time) time.Time {
	if !h.Now.IsZero() {
		return h.Now
	}
	if !tick.IsZero() {
		return tick
	}
	return time.Now()
}

// BuildTasksPanel 渲染右侧「后台任务」面板主体：顶部筛选条，下面「运行中」「终端」「已结束」几组，每组的行合在一个只描一像素边的面板里。
func BuildTasksPanel(st *statediag.JobsPanelState, host TasksHost) {
	if st == nil {
		return
	}
	c := ui.Current()
	sid := host.currentSessionID()
	st.ResetForSessionDeferred(sid, c.Post)
	ic := host.Icons.Resolve()

	initNow := resolveInitTime(host.Now)
	initJobs := host.currentJobs()
	bridge, created := acquireTasksBridge(st, initNow)
	watchExternalRevision(host.Revision, bridge.syncFromState)

	discoveredNow := false
	if host.Shown && host.OnDiscoverEndpoints != nil && (!st.EndpointsLoaded || st.EndpointsSessionID != sid) {
		st.EndpointsLoaded = true
		st.EndpointsSessionID = sid
		discoverFn := host.OnDiscoverEndpoints
		jobsCopy := append([]bgjobs.JobSnapshot(nil), initJobs...)
		// 因为构建体内严禁同步写信号，所以将首帧端口发现推迟至帧外 Post 队列并在完成后同步 bridge 修订号。
		c.Post(func() {
			discoverFn(sid, jobsCopy)
			bridge.syncFromState()
		})
		discoveredNow = true
	}

	locatedID := ""
	if st.LocateJobID != "" {
		if found, id := st.ConsumeLocate(initJobs, initNow); found {
			locatedID = id
		}
	}

	if !created && (discoveredNow || locatedID != "") && c != nil {
		c.Post(bridge.syncFromState)
	}
	freshNow := func() time.Time {
		if !host.Now.IsZero() {
			return host.Now
		}
		if c != nil {
			return c.Now()
		}
		return time.Now()
	}
	bindTasksTicker(st, host, bridge, freshNow)
	reduced := host.reducedFn()

	type taskParts struct {
		runJobs, endJobs []bgjobs.JobSnapshot
		runSubs, endSubs []statediag.SubagentItem
	}
	// 跳一下也重分一次：刚看着结束的在「运行中」停够了就挪去「已结束」。
	parts := ui.NewMemoFunc(func() taskParts {
		_, _, _ = bridge.rev.Get(), bridge.filter.Get(), bridge.tick.Get()
		filter, jobs := st.Filter, host.currentJobs()
		if host.aggregate() {
			// 汇总时顶部按来源筛，不按状态筛：运行中的一直显示，已结束的照常折叠。
			filter, jobs = statediag.JobFilterAll, filterJobsBySource(jobs, host.currentSources(), st.Source)
		}
		now, hold := freshNow(), host.Now.IsZero()
		var p taskParts
		p.runJobs, p.endJobs = bridge.partitionJobs(jobs, filter, now, hold)
		p.runSubs, p.endSubs = bridge.partitionSubs(host.currentSubagents(), filter, now, hold)
		return p
	}, func(taskParts, taskParts) bool { return false })
	runningJobIDs := ui.NewMemoFunc(func() []string { return jobIDsOf(parts.Get().runJobs) }, slices.Equal)
	endedJobIDs := ui.NewMemoFunc(func() []string { return jobIDsOf(parts.Get().endJobs) }, slices.Equal)
	runningSubIDs := ui.NewMemoFunc(func() []string { return subagentIDsOf(parts.Get().runSubs) }, slices.Equal)
	endedSubIDs := ui.NewMemoFunc(func() []string { return subagentIDsOf(parts.Get().endSubs) }, slices.Equal)
	// 一组里子智能体在前、任务在后；排第一的那行顶上不画分隔线。
	runningOrder := ui.NewMemoFunc(func() []string { return rowOrder(runningSubIDs.Get(), runningJobIDs.Get()) }, slices.Equal)
	endedOrder := ui.NewMemoFunc(func() []string { return rowOrder(endedSubIDs.Get(), endedJobIDs.Get()) }, slices.Equal)
	firstIn := func(order *ui.Memo[[]string], key string) func() bool {
		return func() bool {
			o := order.Get()
			return len(o) > 0 && o[0] == key
		}
	}

	lookupJob := func(id string) (bgjobs.JobSnapshot, bool) {
		_ = bridge.rev.Get()
		return peekJob(host, id)
	}
	terms := newTerminalList(st, host, bridge)
	lookupSub := func(id string) (statediag.SubagentItem, bool) {
		_ = bridge.rev.Get()
		for _, sub := range host.currentSubagents() {
			if sub.ID == id {
				return sub, true
			}
		}
		return statediag.SubagentItem{}, false
	}
	rows := func(order *ui.Memo[[]string], subIDs, jobIDs *ui.Memo[[]string], live bool) func() {
		return func() {
			ui.For(subIDs, func(id string) string { return id }, func(id string) {
				buildSubagentRow(st, host, bridge, id, lookupSub, ic, firstIn(order, "sub:"+id), live)
			})
			ui.For(jobIDs, func(id string) string { return id }, func(id string) {
				buildJobRow(st, host, bridge, id, lookupJob, ic, jobRowOpts{First: firstIn(order, "job:"+id), Live: live, ScrollHere: id == locatedID})
			})
		}
	}

	ui.Column().Key("diag-tasks-panel").Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.MinWidth(0)).Children(func() {
		buildTasksToolbar(st, host, bridge, ic)

		buildReactiveBanner("diag-tasks-load-err", feedback.BannerDanger, ic.Alert,
			s.Padding(theme.Space6, theme.Space10, 0, theme.Space10),
			watchRev(bridge.rev, host.currentLoadError))
		buildReactiveBanner("diag-tasks-act-err", feedback.BannerDanger, ic.Alert,
			s.Padding(theme.Space6, theme.Space10, 0, theme.Space10),
			watchRev(bridge.rev, func() string { return strings.TrimSpace(st.ActionError) }))
		buildReactiveBanner("diag-tasks-locate-miss", feedback.BannerInfo, ic.Alert,
			s.Padding(theme.Space6, theme.Space10, 0, theme.Space10),
			func() string {
				_ = bridge.rev.Get()
				if st.LocateMissing == "" {
					return ""
				}
				return locales.DiagOutputGone()
			})

		isEmpty := ui.NewMemo(func() bool {
			_ = bridge.rev.Get()
			total := len(runningOrder.Get()) + len(endedOrder.Get()) + len(terms.ids.Get())
			return total == 0 && host.currentLoadError() == ""
		})

		ui.Show(isEmpty, func() {
			feedback.EmptyState(feedback.EmptySpec{
				Key:      "diag-tasks-empty",
				Icon:     ic.Tasks,
				Title:    locales.DiagTasksTitle,
				Subtitle: locales.DiagTaskEmpty,
			})
		}, func() {
			layout.NativeScroll("diag-tasks-scroll", st.ScrollState(), layout.NativeScrollOptions{
				TopInset: 4, BottomInset: func() float32 { return 4 },
			}, func() {
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
					// 组和组之间隔 16，组内的行合在一个面板里用细分隔线隔开。
					ui.Column().Key("diag-tasks-list").Style(
						s.Grow(1), s.MinWidth(0), s.MaxWidth(896),
						s.Padding(theme.Space8, theme.Space10, theme.Space12, theme.Space10), s.Gap(theme.Space16),
					).Children(func() {
						ui.Show(func() bool { return len(runningOrder.Get()) > 0 }, func() {
							buildTaskGroup(taskGroupSpec{
								Kind:  "running",
								Title: locales.DiagJobRunning,
								Count: func() int { return len(runningOrder.Get()) },
								Alert: func() string {
									_ = bridge.rev.Get()
									if st.DiscoveryError != "" {
										return locales.DiagPortFailed(st.DiscoveryError)
									}
									return ""
								},
								Reduced: reduced,
							}, ic, rows(runningOrder, runningSubIDs, runningJobIDs, true))
						})

						buildTerminalGroup(st, host, bridge, terms, ic, reduced)

						ui.Show(func() bool { return len(endedOrder.Get()) > 0 }, func() {
							buildTaskGroup(taskGroupSpec{
								Kind:  "ended",
								Title: locales.DiagJobEnded,
								Count: func() int { return len(endedOrder.Get()) },
								Open:  bridge.endedOpen,
								OnToggle: func() {
									st.EndedOpen = !st.EndedOpen
									bridge.endedOpen.Set(st.EndedOpen)
								},
								Reduced: reduced,
							}, ic, rows(endedOrder, endedSubIDs, endedJobIDs, false))
						})
					})
				})
			})
		})
	})
}

// rowOrder 是一组里各行的顺序键：子智能体在前、任务在后。
func rowOrder(subIDs, jobIDs []string) []string {
	out := make([]string, 0, len(subIDs)+len(jobIDs))
	for _, id := range subIDs {
		out = append(out, "sub:"+id)
	}
	for _, id := range jobIDs {
		out = append(out, "job:"+id)
	}
	return out
}

// bindTasksTicker 让面板每秒跳一下：计时往前走、「运行中」各行读一次最新输出、刚结束停够了的挪去「已结束」、定位高亮到点熄灭。
// 每一跳从上一跳算起，中途别的刷新（任务状态变了）不会把这一跳往后推。
func bindTasksTicker(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, freshNow func() time.Time) {
	c := ui.Current()
	var cancelTick func()
	stopTick := func() {
		if cancelTick != nil {
			cancelTick()
			cancelTick = nil
		}
	}
	ui.OnCleanup(stopTick)
	ui.Effect(func() {
		_ = bridge.rev.Get()
		lastTick := bridge.tick.Get()
		stopTick()
		if !host.Now.IsZero() || !host.Shown || c == nil {
			return
		}
		now := freshNow()
		jobs, subs := host.currentJobs(), host.currentSubagents()
		// 先记下谁刚结束（分组那边也会记，先到先记，时刻取第一次看到的），停留到期的时刻才排得进这一跳。
		bridge.observeAll(jobs, subs, now)
		delay := nextTasksRefreshDelay(st, jobs, subs, now)
		if delay == time.Second {
			if since := now.Sub(lastTick); since > 0 {
				delay = max(time.Second-since, time.Millisecond)
			}
		}
		if hold := bridge.nextHoldExpiry(now); hold > 0 {
			// 刚结束的还停在「运行中」：一秒内再读一次它收尾的那行，停够了就挪走。
			delay = min(cmp.Or(delay, time.Second), hold)
		}
		if delay <= 0 {
			return
		}
		cancelTick = c.After(delay, func() {
			cancelTick = nil
			nextNow := c.Now()
			refreshRunningOutputs(st, host, bridge, host.currentJobs(), nextNow)
			bridge.tick.Set(nextNow)
			if st.HighlightJobID != "" {
				if lit, _ := st.IsHighlighted(st.HighlightJobID, nextNow); !lit {
					bridge.highlightJobID.Set("")
				}
			}
		})
	})
}

func buildTasksToolbar(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, ic Icons) {
	pal := theme.Reader()
	ui.Row().Key("diag-tasks-toolbar").Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Padding(theme.Space6, theme.Space10, theme.Space6, theme.Space10),
		s.Gap(theme.Space6), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		if host.aggregate() {
			buildJobSourceFilter(st, host, bridge, ic)
		} else {
			form.SegmentedOptions("diag-tasks-filter", bridge.filter, []form.SegmentedOption{
				{Label: locales.DiagFilterAll},
				{Label: locales.DiagJobRunning},
				{Label: locales.DiagJobEnded},
			}, true, func(sel int) {
				st.Filter = statediag.JobFilter(sel)
				bridge.bump()
			})
		}
		ui.Spacer()
		if host.OnDiscoverEndpoints != nil {
			action.IconButton(action.IconSpec{
				Key:      "diag-tasks-refresh",
				Icon:     ic.Refresh,
				Label:    locales.DiagRefresh,
				Tooltip:  locales.DiagRefresh,
				Size:     theme.HeightSM,
				IconSize: 13,
				OnClick: func() {
					st.ActionError = ""
					st.DiscoveryError = ""
					host.OnDiscoverEndpoints(host.currentSessionID(), host.currentJobs())
					bridge.syncFromState()
				},
			})
		}
	})
}

// taskGroupSpec 描述面板里的一组（运行中、终端、已结束）。
type taskGroupSpec struct {
	Kind  string
	Title func() string
	Count func() int
	// Alert 非空时组头右侧亮一个警示图标（端口发现失败）。
	Alert func() string
	// Open、OnToggle 都给了时这一组能收起（已结束）：组头是开关，箭头跟着转，面板原地展开收起。
	Open     *ui.Signal[bool]
	OnToggle func()
	Reduced  func() bool
}

// buildTaskGroup 画一组：组头是标题和条数（条数变了数字滚动），下面是合在一个描边面板里的各行。
func buildTaskGroup(spec taskGroupSpec, ic Icons, body func()) {
	pal := theme.Reader()
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	collapsible := spec.Open != nil && spec.OnToggle != nil
	countText := func() string { return strconv.Itoa(spec.Count()) }
	ui.Column().Key("diag-tasks-group-"+spec.Kind).Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
		ui.Row().Key("diag-tasks-group-head-"+spec.Kind).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			renderTitle := func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					if collapsible {
						anim.RotatingChevron(spec.Open.Get, 12, inkFaint, 0, rowReduced(spec.Reduced))
					}
					ui.Text(spec.Title).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
					anim.PlumeRollText("diag-tasks-count-"+spec.Kind, countText, countText, theme.FontCaption, inkFaint, inkFaint, false, rowReduced(spec.Reduced))
				})
			}
			if collapsible {
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:      "diag-tasks-group-toggle-" + spec.Kind,
					Label:    spec.Title,
					Tone:     primitive.ToneBare,
					Radius:   primitive.RadiusSM,
					Padding:  s.Padding(theme.Space2, theme.Space4),
					Expanded: spec.Open.Get,
					ExtraStyle: []s.Attr{
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RSM), s.TextColor(cur.InkFaint), s.Hover(s.TextColor(cur.InkMuted)), theme.HoverAttr(cur.Animating))
						}),
					},
					OnClick:  spec.OnToggle,
					Children: func(primitive.InteractiveState) { renderTitle() },
				})
			} else {
				ui.Box().Style(s.Padding(theme.Space2, theme.Space4), s.TextColor(s.Palette.TextMuted)).Children(renderTitle)
			}
			ui.Spacer()
			if spec.Alert != nil {
				ui.Show(func() bool { return spec.Alert() != "" }, func() {
					ui.Box().Key("diag-tasks-port-alert").Tooltip(spec.Alert).Label(spec.Alert).Children(func() {
						ui.Icon(ic.Alert).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Warning))
					})
				})
			}
		})
		panel := func() { buildRowGroupPanel("diag-tasks-group-body-"+spec.Kind, body) }
		if collapsible {
			display.CollapseSpring("diag-tasks-group-fold-"+spec.Kind, spec.Open.Get, spec.Reduced, panel)
			return
		}
		panel()
	})
}

func buildReactiveBanner(key string, tone feedback.BannerTone, icon *ui.SVG, pad s.Attr, detailFn func() string) {
	ui.Show(func() bool { return detailFn() != "" }, func() {
		ui.Box().Key(key).Style(s.Width(s.Fill), pad).Children(func() {
			feedback.Banner(feedback.BannerSpec{Key: key + "-banner", Tone: tone, Icon: icon, Detail: detailFn})
		})
	})
}

func resolveInitTime(override time.Time) time.Time {
	if !override.IsZero() {
		return override
	}
	if c := ui.Current(); c != nil {
		return c.Now()
	}
	return time.Now()
}
