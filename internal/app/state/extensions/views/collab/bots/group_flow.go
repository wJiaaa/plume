// group_flow.go 渲染群对话右侧的轨迹面板：一轮一页，顶部是这一轮的那句话和进度，下面每位被叫到的拍档一张卡片
// （模型、状态、用时、谁交给它的，以及他此刻的待办、当前步骤、工具与上下文压缩）；点卡片看他会话的完整过程（只读）。
package bots

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	flowPanelWidth = 312
	flowAvatarSize = 24
	flowTick       = time.Second
	flowDimOpacity = 0.45
)

type flowPanel struct {
	p     *pageCtrl
	c     *groupConv
	round *ui.Signal[int64] // 正在看的轮次序号；0 表示跟随最新一轮
	hover *ui.Signal[int64]
	now   *ui.Signal[int64]
	stopT func()
}

func newFlowPanel(p *pageCtrl, c *groupConv) *flowPanel {
	return &flowPanel{
		p: p, c: c,
		round: ui.NewSignal(int64(0)), hover: ui.NewSignal(int64(0)),
		now: ui.NewSignal(nowFunc().UnixMilli()),
	}
}

// shown 返回正在看的那一轮与它在全部轮次里的位置（从 1 起）；没有轮次时 idx 为 0。
func (f *flowPanel) shown() (replyRound, int) {
	_ = f.c.rev.Get()
	rounds := f.c.rounds
	if len(rounds) == 0 {
		return replyRound{}, 0
	}
	if want := f.round.Get(); want != 0 {
		if i := slices.IndexFunc(rounds, func(r replyRound) bool { return r.Seq == want }); i >= 0 {
			return rounds[i], i + 1
		}
	}
	return rounds[len(rounds)-1], len(rounds)
}

func (f *flowPanel) shownIdx() int {
	_, idx := f.shown()
	return idx
}

func (f *flowPanel) build() {
	r := theme.Reader()
	gid := f.c.gid
	ui.OnCleanup(func() {
		if f.stopT != nil {
			f.stopT()
		}
	})
	ui.Column().Key("bots-flow-"+gid).Style(
		s.Height(s.Fill), s.MinHeight(0), s.NoShrink(true), s.BorderWidth(0, 0, 0, 1),
		// 打开、收起时沿横向展开 / 折叠，从右侧滑出；整页刚显示时不动。
		theme.MotionAttr(motion.CollapseSpec()),
		s.Dynamic(func() s.Attr {
			if f.p.narrow() {
				return s.Of(s.Width(s.Fill), s.Grow(1))
			}
			return s.Width(flowPanelWidth)
		}),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.BorderColor(cur.LineSoft), s.Background(cur.Sidebar))
		}),
	).Children(func() {
		ui.DynamicOn(f.c.detail.Get, func(jobID int64) {
			if jobID != 0 {
				f.buildDetail(jobID)
				return
			}
			f.buildList()
		})
	})
	f.watchClock()
}

func (f *flowPanel) buildList() {
	r := theme.Reader()
	gid := f.c.gid
	f.buildPager(r)
	ui.Show(func() bool { return f.shownIdx() == 0 }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(theme.Space24)).Children(func() {
			ui.Icon(icons.Workflow).Style(
				s.Width(22), s.Height(22),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted })),
			)
			ui.Text(locales.BotsFlowEmpty).Style(
				s.FontSize(theme.FontSmall), s.LineHeight(1.5), s.TextAlign(s.Center), s.Padding(theme.Space10, 0, 0, 0),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
		})
	}, func() {
		jobs := ui.NewMemoFunc(func() []replyJob {
			rd, _ := f.shown()
			return latestAttempts(rd.Jobs)
		}, func(a, b []replyJob) bool { return slices.Equal(a, b) })
		layout.NativeScroll("bots-flow-scroll-"+gid, nil, layout.NativeScrollOptions{ShowBarOnHover: true}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Padding(theme.Space12)).Children(func() {
				f.buildGoal(r, jobs)
				ui.For(jobs, func(j replyJob) int64 { return j.ID }, f.buildCard)
			})
		})
	})
}

// buildPager 是面板顶栏：标题，以及多轮时的「‹ 第 i / n 轮 ›」。
func (f *flowPanel) buildPager(r ui.Reader[theme.Palette]) {
	gid := f.c.gid
	step := func(d int) {
		idx := ui.Untrack(f.shownIdx)
		rounds := f.c.rounds
		if next := idx - 1 + d; next >= 0 && next < len(rounds) {
			if next == len(rounds)-1 {
				f.round.Set(0)
				return
			}
			f.round.Set(rounds[next].Seq)
		}
	}
	ui.Row().Key("bots-flow-hdr-"+gid).Style(
		s.Width(s.Fill), s.Height(40), s.NoShrink(true), s.Padding(0, theme.Space8, 0, theme.Space16),
		s.Align(s.Center), s.Gap(theme.Space4), s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		ui.Text(locales.BotsFlowTitle).Style(
			s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.Grow(1), s.SingleLine(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		)
		ui.Show(func() bool {
			_ = f.c.rev.Get()
			return len(f.c.rounds) > 1
		}, func() {
			action.IconButton(action.IconSpec{
				Key: "bots-flow-prev-" + gid, Icon: icons.ChevronLeft, Label: locales.BotsFlowPrevRound, Size: 24, IconSize: 13,
				Disabled: func() bool { return f.shownIdx() <= 1 },
				OnClick:  func() { step(-1) },
			})
			ui.Text(func() string { return locales.BotsFlowRound(f.shownIdx(), len(f.c.rounds)) }).Style(
				s.FontSize(theme.FontLabel), s.SingleLine(true), s.FontFeatures("tnum"),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
			action.IconButton(action.IconSpec{
				Key: "bots-flow-next-" + gid, Icon: icons.Chevron, Label: locales.BotsFlowNextRound, Size: 24, IconSize: 13,
				Disabled: func() bool { return f.shownIdx() >= len(f.c.rounds) },
				OnClick:  func() { step(1) },
			})
		})
	})
}

// buildGoal 是这一轮的目标卡：触发它的那句话、没人被 @ 时群主的判断、进度和停止。
func (f *flowPanel) buildGoal(r ui.Reader[theme.Palette], jobs *ui.Memo[[]replyJob]) {
	gid := f.c.gid
	route := func() *routeInfo {
		rd, _ := f.shown()
		return rd.Route
	}
	// 只把回复成功的算作「已回复」，出错的单独说；停止的两边都不算。群主还在判断时也算进行中。
	progress := func() (done, failed, total int, live bool) {
		if rt := route(); rt != nil && rt.State == routeJudging {
			live = true
		}
		for _, j := range jobs.Get() {
			total++
			switch j.State {
			case jobQueued, jobRunning:
				live = true
			case jobDone:
				done++
			case jobFailed:
				failed++
			}
		}
		return done, failed, total, live
	}
	ui.Column().Key("bots-flow-goal-"+gid).Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space8), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Text(func() string {
			rd, _ := f.shown()
			return edgeLine(rd.Goal, false, 140)
		}).Style(
			s.FontSize(theme.FontSmall), s.LineHeight(1.45), s.MaxLines(3),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		)
		ui.Show(func() bool { return route() != nil }, func() { f.buildRoute(r, route) })
		// 判断途中停了、谁也没排时整行不要；判断中只剩右边的停止。
		ui.Show(func() bool {
			_, _, total, live := progress()
			return total > 0 || live
		}, func() { f.buildProgress(r, progress) })
	})
}

// buildProgress 是目标卡底部一行：已回复几位、出错几位，进行中时右边是停止。
func (f *flowPanel) buildProgress(r ui.Reader[theme.Palette], progress func() (done, failed, total int, live bool)) {
	ws, gid := f.p.ws, f.c.gid
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
		ui.Text(func() string {
			done, failed, total, _ := progress()
			switch {
			case total == 0:
				// 群主还在判断或判断途中停了，还没排人，不写「已回复 0 / 0」。
				return ""
			case failed > 0:
				return locales.BotsFlowProgressFailed(done, total, failed)
			}
			return locales.BotsFlowProgress(done, total)
		}).Style(
			s.FontSize(theme.FontLabel), s.Grow(1), s.SingleLine(true), s.FontFeatures("tnum"),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		)
		ui.Show(func() bool {
			_, _, _, live := progress()
			return live
		}, func() {
			action.Button(action.ButtonSpec{
				Key: "bots-flow-stop-" + gid, Label: locales.CommonStop, Icon: icons.Stop,
				Tone: action.ToneOutline, Size: action.SizeXS,
				OnClick: func() { ws.stop(gid, "") },
			})
		})
	})
}

// buildRoute 是目标卡里群主判断的一行：判断中、交给了谁、没判断出来、出错、超时或停止；下面的小字是理由或出错原文。
func (f *flowPanel) buildRoute(r ui.Reader[theme.Palette], route func() *routeInfo) {
	ws := f.p.ws
	info := func() routeInfo {
		if rt := route(); rt != nil {
			return *rt
		}
		return routeInfo{}
	}
	note := func() string { return routeNote(info()) }
	// 图标对齐第一行（和左栏项目卡同一写法：图标包一层带上内边距的盒子），理由那行小字从文字下方开始。
	ui.Row().Key("bots-flow-route-"+f.c.gid).Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Start)).Children(func() {
		ui.Box().Style(s.Padding(2, 0, 0, 0), s.NoShrink(true)).Children(func() {
			ui.Icon(icons.Split).Style(
				s.Width(13), s.Height(13),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted })),
			)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(func() string { return routeLine(ws, info()) }).Style(
				s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.MaxLines(2),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
			ui.Show(func() bool { return note() != "" }, func() {
				ui.Text(note).Style(
					s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.MaxLines(3),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
			})
		})
	})
}

// routeLine 把群主的判断写成一句话。
func routeLine(ws *botsWorkspace, rt routeInfo) string {
	owner := ws.botName(rt.Owner)
	switch rt.State {
	case routeJudging:
		return locales.BotsRouteJudging(owner)
	case routeStopped:
		return locales.BotsRouteStopped()
	case routeFailed:
		// 没判断出来时交给群主；判断期间换了群主的，交给的是现在的群主。
		if len(rt.Picked) > 0 {
			owner = ws.botName(rt.Picked[0])
		}
		switch rt.Error {
		case "":
			return locales.BotsRouteUnsure(owner)
		case routeTimedOut:
			return locales.BotsRouteTimedOut(owner)
		case routeInterrupted:
			return locales.BotsRouteInterrupted(owner)
		}
		return locales.BotsRouteFailed(owner)
	}
	if len(rt.Picked) == 1 && rt.Picked[0] == rt.Owner {
		return locales.BotsRouteSelf(owner)
	}
	names := make([]string, 0, len(rt.Picked))
	for _, id := range rt.Picked {
		if n := ws.botName(id); n != "" {
			names = append(names, n)
		}
	}
	return locales.BotsRoutePicked(owner, strings.Join(names, locales.BotsNameSeparator()))
}

// routeNote 是判断下面的小字：选出人时是群主给的理由，出错时是错误原文（超时和被打断已在上一行说明）。
func routeNote(rt routeInfo) string {
	switch {
	case rt.State == routeDone:
		return rt.Reason
	case rt.State == routeFailed && rt.Error != routeTimedOut && rt.Error != routeInterrupted:
		return rt.Error
	}
	return ""
}

// latestAttempts 把同一位成员对同一条消息的几次尝试（出错后重试）合成一张卡：位置不变，显示最后一次。
// 被 @ 接力叫起的回复对应的是另一条消息，各自成卡。
func latestAttempts(jobs []replyJob) []replyJob {
	type attempt struct {
		bot     string
		trigger int64
	}
	at := map[attempt]int{}
	out := make([]replyJob, 0, len(jobs))
	for _, j := range jobs {
		k := attempt{j.BotID, j.Trigger}
		if i, ok := at[k]; ok {
			out[i] = j
			continue
		}
		at[k] = len(out)
		out = append(out, j)
	}
	return out
}

// watchClock 在有成员排队或回复时每秒走一次，用来刷新卡片上的用时。
func (f *flowPanel) watchClock() {
	ui.Watch(func() bool {
		_ = f.c.rev.Get()
		return f.c.active
	}, func(active, _ bool) {
		if f.stopT != nil {
			f.stopT()
			f.stopT = nil
		}
		if active {
			f.tick()
		}
	})
}

func (f *flowPanel) tick() {
	f.now.Set(nowFunc().UnixMilli())
	if cur := ui.Current(); cur != nil {
		f.stopT = cur.After(flowTick, f.tick)
	}
}

func (f *flowPanel) buildCard(j replyJob) {
	r := theme.Reader()
	ws := f.p.ws
	key := "bots-flow-card-" + f.c.gid + "-" + itoa(j.ID)
	ui.Column().Key(key+"-wrap").Style(
		s.Width(s.Fill), s.Gap(theme.Space4),
		s.Dynamic(func() s.Attr {
			if h := f.hover.Get(); h != 0 && h != j.ID {
				return s.Opacity(flowDimOpacity)
			}
			return s.Opacity(1)
		}),
	).Children(func() {
		if j.By != "" && j.By != authorUser {
			ui.Row().Style(s.Gap(theme.Space4), s.Align(s.Center), s.Padding(0, 0, 0, theme.Space8)).Children(func() {
				ui.Icon(icons.CornerUpRight).Style(
					s.Width(11), s.Height(11),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted })),
				)
				ui.Text(func() string { return locales.BotsRelayFrom(ws.botName(j.By)) }).Style(
					s.FontSize(theme.FontMicro), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
			})
		}
		action.RowSurface(primitive.ClickableBoxSpec{
			Key:     key,
			Label:   func() string { return locales.BotsFlowDetail(ws.botName(j.BotID)) },
			Tone:    primitive.ToneBare,
			Radius:  primitive.RadiusBtn,
			Padding: s.Padding(theme.Space10, theme.Space12),
			OnHover: func(in bool) {
				if in {
					f.hover.Set(j.ID)
				} else if f.hover.Peek() == j.ID {
					f.hover.Set(0)
				}
			},
			ExtraStyle: []s.Attr{
				s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft),
						s.Hover(s.BorderColor(cur.Line)))
				}),
			},
			OnClick: func() { f.c.detail.Set(j.ID) },
			Children: func(primitive.InteractiveState) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
					f.buildCardHead(r, key, j)
					f.buildCardBody(r, j)
				})
			},
		})
	})
}

func (f *flowPanel) buildCardHead(r ui.Reader[theme.Palette], key string, j replyJob) {
	ws, deps := f.p.ws, f.p.deps
	ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
		buildAvatar(key+"-av", deps, func() string { return ws.readRecord(j.BotID).Avatar }, flowAvatarSize)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(func() string { return ws.botName(j.BotID) }).Style(
				s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
			ui.Text(func() string {
				return deps.modelLabel(cmp.Or(deps.meta(j.SessionID).ModelID, ws.readRecord(j.BotID).Model))
			}).Style(
				s.FontSize(theme.FontMicro), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		})
		buildJobState(r, j.State)
	})
}

// buildCardBody 是卡片正文：回复中是这位拍档的轨迹，结束后是回复的第一行，最后是用时。轨迹只在面板里读，
// 聊天区不依赖面板的任何状态，所以收起面板不影响聊天。
func (f *flowPanel) buildCardBody(r ui.Reader[theme.Palette], j replyJob) {
	c, deps := f.c, f.p.deps
	rows := ui.NewMemoFunc(func() []traceRow {
		var live memberLive
		var tr pluginsurface.SessionTrace
		if j.State == jobRunning {
			live = deps.live(j.SessionID)
			if deps.Trace != nil {
				tr = deps.Trace(j.SessionID)
			}
		}
		_ = c.rev.Get()
		m, _ := c.message(j.ReplySeq)
		elapsed := ""
		if j.StartedAt != 0 {
			// 进行中的按当前时间算（面板每秒走一次 now），结束的按结束时间算；排队中不显示。
			elapsed = formatDuration(max(cmp.Or(j.EndedAt, f.now.Get())-j.StartedAt, 0))
		}
		return traceRows(j, live, tr, edgeLine(m.Text, false, 90), elapsed)
	}, func(a, b []traceRow) bool { return slices.Equal(a, b) })
	ui.For(rows, func(row traceRow) int { return row.i }, func(row traceRow) { buildTraceRow(r, row) })
}

// traceRow 是卡片正文的一行：可选图标、文字与色调（traceMuted 等）。
type traceRow struct {
	i, tone int
	icon    *ui.SVG
	text    string
}

const (
	traceMuted = iota
	traceAccent
	traceFaint
	traceDanger
	traceMeta // 用时：更小的等宽数字
)

// traceRows 把拍档此刻的实时回复和执行轨迹写成正文：进行中的那一步、正在用的工具、上下文压缩、
// 最新一行正文和他自己的待办；排队中没有正文，结束后只剩回复的第一行；最后一行是用时。
func traceRows(j replyJob, l memberLive, tr pluginsurface.SessionTrace, reply, elapsed string) []traceRow {
	var rows []traceRow
	add := func(icon *ui.SVG, text string, tone int) {
		if text != "" {
			rows = append(rows, traceRow{i: len(rows), icon: icon, text: text, tone: tone})
		}
	}
	if j.State != jobRunning {
		add(nil, reply, traceMuted)
		add(nil, elapsed, traceMeta)
		return rows
	}
	if tr.Step != "" {
		add(icons.ListChecks, locales.BotsTraceStep(tr.Step), traceMuted)
	}
	tool := tr.Tool
	if tool != "" && l.Activity != "" && l.Activity != tool {
		tool = locales.BotsTraceTool(tool, l.Activity)
	}
	add(icons.Wrench, tool, traceMuted)
	switch {
	case tr.Compacting:
		add(icons.Minimize2, locales.BotsTraceCompacting(), traceMuted)
	case tr.CompactedAt != 0 && tr.CompactedAt >= j.StartedAt:
		add(icons.Minimize2, locales.BotsTraceCompacted(), traceMuted)
	}
	switch {
	case l.AwaitingApproval:
		add(nil, locales.BotsStatusAwaiting(), traceAccent)
	case l.Activity != "" && tr.Tool == "":
		add(nil, l.Activity, traceMuted)
	case l.Text != "":
		add(nil, edgeLine(l.Text, true, 90), traceMuted)
	case len(rows) == 0:
		add(nil, locales.BotsJobRunning(), traceMuted)
	}
	if len(tr.Todos) > 0 {
		add(icons.ListTodo, locales.BotsTraceTodos(tr.TodosDone(), len(tr.Todos)), traceFaint)
	}
	for _, t := range tr.Todos {
		look := todoLooks[t.State]
		add(look.icon, t.Title, look.tone)
	}
	add(nil, elapsed, traceMeta)
	return rows
}

// todoLooks 是待办各状态的图标与色调：未开始是空心圈，完成打勾并弱化，进行中强调，出错用警示。
var todoLooks = map[string]traceRow{
	"pending": {icon: icons.Circle}, "completed": {icon: icons.Check, tone: traceFaint}, "skipped": {icon: icons.Check, tone: traceFaint},
	"in_progress": {icon: icons.Activity, tone: traceAccent}, "failed": {icon: icons.CircleAlert, tone: traceDanger},
}

// buildTraceRow 渲染正文的一行：图标对齐第一行，文字最多两行。
func buildTraceRow(r ui.Reader[theme.Palette], row traceRow) {
	color := func(cur theme.Palette) s.Color {
		return [...]s.Color{cur.InkMuted, cur.Accent, cur.InkFaint, cur.Danger, cur.InkFaint}[row.tone]
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Start)).Children(func() {
		if row.icon != nil {
			ui.Box().Style(s.Padding(2, 0, 0, 0), s.NoShrink(true)).Children(func() {
				ui.Icon(row.icon).Style(s.Width(12), s.Height(12), s.TextColor(theme.ColorOf(r, color)))
			})
		}
		size := [...]float32{theme.FontCaption, theme.FontCaption, theme.FontCaption, theme.FontCaption, theme.FontMicro}[row.tone]
		ui.Text(row.text).Style(
			s.FontSize(size), s.LineHeight(1.4), s.MaxLines(2), s.Grow(1), s.MinWidth(0), s.FontFeatures("tnum"),
			s.TextColor(theme.ColorOf(r, color)),
		)
	})
}

// buildJobState 只给排队、停止和出错写一个词；回复中和已回复不标，正文和用时已经说明了。
func buildJobState(r ui.Reader[theme.Palette], state string) {
	label := map[string]func() string{
		jobQueued: locales.BotsJobQueued, jobStopped: locales.BotsJobStopped, jobFailed: locales.BotsJobFailed,
	}[state]
	if label == nil {
		return
	}
	ui.Text(label).Style(
		s.FontSize(theme.FontLabel), s.SingleLine(true), s.NoShrink(true),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
			if state == jobFailed {
				return cur.Danger
			}
			return cur.InkFaint
		})),
	)
}

// buildDetail 显示某位成员这次回复所在会话的完整过程（只读），顶部可返回列表。
func (f *flowPanel) buildDetail(jobID int64) {
	r := theme.Reader()
	ws, deps, gid := f.p.ws, f.p.deps, f.c.gid
	j := ui.Untrack(func() replyJob { return f.c.job(jobID) })
	ok := j.ID != 0
	ui.Row().Key("bots-flow-detail-hdr-"+gid).Style(
		s.Width(s.Fill), s.Height(40), s.NoShrink(true), s.Padding(0, theme.Space12, 0, theme.Space6),
		s.Align(s.Center), s.Gap(theme.Space6), s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		action.IconButton(action.IconSpec{
			Key: "bots-flow-back-" + gid, Icon: icons.ChevronLeft, Label: locales.CommonBack, Size: 26, IconSize: 14,
			OnClick: func() { f.c.detail.Set(0) },
		})
		ui.Text(func() string { return locales.BotsFlowDetail(ws.botName(j.BotID)) }).Style(
			s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		)
		ui.DynamicOn(func() string { return f.c.job(jobID).State }, func(state string) { buildJobState(r, state) })
	})
	ui.Column().Key("bots-flow-detail-"+gid).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		if !ok || j.SessionID == "" || deps.Chat == nil {
			f.p.buildChatUnavailable()
			return
		}
		deps.Chat(chatSpec{SessionID: j.SessionID, ReadOnly: true, Unavailable: f.p.buildChatUnavailable})
	})
}

// job 按 ID 在全部轮次里找一次回复；找不到返回零值。
func (c *groupConv) job(id int64) replyJob {
	_ = c.rev.Get()
	for _, rd := range c.rounds {
		if i := slices.IndexFunc(rd.Jobs, func(j replyJob) bool { return j.ID == id }); i >= 0 {
			return rd.Jobs[i]
		}
	}
	return replyJob{}
}

// edgeLine 取正文的第一行，last 为真时取最后一行；去掉 Markdown 记号后最多 maxRunes 个字。
func edgeLine(text string, last bool, maxRunes int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	line := plainLine(lines[0])
	if last {
		line = plainLine(lines[len(lines)-1])
	}
	if r := []rune(line); len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return line
}

// formatDuration 把毫秒用时写成「8s」「1m05s」「1h02m」。
func formatDuration(ms int64) string {
	sec := ms / 1000
	switch {
	case sec < 60:
		return fmt.Sprintf("%ds", sec)
	case sec < 3600:
		return fmt.Sprintf("%dm%02ds", sec/60, sec%60)
	}
	return fmt.Sprintf("%dh%02dm", sec/3600, sec%3600/60)
}
