// group_flow.go 渲染群对话右侧的执行流程面板：一轮一页，顶部是这一轮的目标、进度与并发，
// 下面每位被叫到的成员一张卡片（模型、状态、用时、当前动作、tokens、接力来源）；点卡片看该成员会话的完整过程（只读）。
package bots

import (
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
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
	conc  *ui.Signal[int]
	stopT func()
}

func newFlowPanel(p *pageCtrl, c *groupConv) *flowPanel {
	return &flowPanel{
		p: p, c: c,
		round: ui.NewSignal(int64(0)), hover: ui.NewSignal(int64(0)),
		now: ui.NewSignal(nowFunc().UnixMilli()), conc: ui.NewSignal(0),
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
	f.watchConcurrency()
}

func (f *flowPanel) buildList() {
	r := theme.Reader()
	gid := f.c.gid
	f.buildPager(r)
	empty := func() bool {
		_, idx := f.shown()
		return idx == 0
	}
	ui.Show(empty, func() {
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
			return rd.Jobs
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
		idx := ui.Untrack(func() int {
			_, i := f.shown()
			return i
		})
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
				Disabled: func() bool {
					_, idx := f.shown()
					return idx <= 1
				},
				OnClick: func() { step(-1) },
			})
			ui.Text(func() string {
				_, idx := f.shown()
				return locales.BotsFlowRound(idx, len(f.c.rounds))
			}).Style(
				s.FontSize(theme.FontLabel), s.SingleLine(true), s.FontFeatures("tnum"),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
			action.IconButton(action.IconSpec{
				Key: "bots-flow-next-" + gid, Icon: icons.Chevron, Label: locales.BotsFlowNextRound, Size: 24, IconSize: 13,
				Disabled: func() bool {
					_, idx := f.shown()
					return idx >= len(f.c.rounds)
				},
				OnClick: func() { step(1) },
			})
		})
	})
}

// buildGoal 是这一轮的目标卡：触发它的那句话、进度、停止与并发。
func (f *flowPanel) buildGoal(r ui.Reader[theme.Palette], jobs *ui.Memo[[]replyJob]) {
	ws, gid := f.p.ws, f.c.gid
	progress := func() (done, total int, live bool) {
		for _, j := range jobs.Get() {
			total++
			switch j.State {
			case jobQueued, jobRunning:
				live = true
			default:
				done++
			}
		}
		return done, total, live
	}
	ui.Column().Key("bots-flow-goal-"+gid).Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space8), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Text(func() string {
			rd, _ := f.shown()
			return firstLine(rd.Goal, 140)
		}).Style(
			s.FontSize(theme.FontSmall), s.LineHeight(1.45), s.MaxLines(3),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Text(func() string {
				done, total, _ := progress()
				return locales.BotsFlowProgress(done, total)
			}).Style(
				s.FontSize(theme.FontLabel), s.Grow(1), s.SingleLine(true), s.FontFeatures("tnum"),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
			ui.Show(func() bool {
				_, _, live := progress()
				return live
			}, func() {
				action.Button(action.ButtonSpec{
					Key: "bots-flow-stop-" + gid, Label: locales.CommonStop, Icon: icons.Stop,
					Tone: action.ToneOutline, Size: action.SizeXS,
					OnClick: func() { ws.stop(gid, "") },
				})
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Text(locales.BotsFlowParallel).Style(
				s.FontSize(theme.FontLabel), s.Grow(1), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
			labels := make([]string, maxParallel)
			for i := range labels {
				labels[i] = strconv.Itoa(i + 1)
			}
			form.Segmented("bots-flow-conc-"+gid, f.conc, labels, true, func(i int) {
				n := i + 1
				ws.patchGroup(groupPatch{ID: gid, Concurrency: &n}, nil)
			})
		})
	})
}

// watchConcurrency 让并发分段跟着群设置走（默认 3）。
func (f *flowPanel) watchConcurrency() {
	ws, gid := f.p.ws, f.c.gid
	ui.Watch(func() int {
		n := ws.readGroup(gid).Concurrency
		if n <= 0 {
			n = 3
		}
		return min(n, maxParallel) - 1
	}, func(i, _ int) { f.conc.Set(i) })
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
	ws, deps := f.p.ws, f.p.deps
	key := "bots-flow-card-" + f.c.gid + "-" + itoa(j.ID)
	live := func() MemberLive {
		if j.State != jobRunning {
			return MemberLive{}
		}
		return deps.live(j.SessionID)
	}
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
					f.buildCardBody(r, j, live)
					f.buildCardFoot(r, j, live)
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
				if id := deps.meta(j.SessionID).ModelID; id != "" {
					return deps.modelLabel(id)
				}
				return deps.modelLabel(deps.meta(ws.readRecord(j.BotID).SessionID).ModelID)
			}).Style(
				s.FontSize(theme.FontMicro), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		})
		buildJobState(r, j.State)
	})
}

// buildCardBody 显示回复中的当前动作，或回复完成后的第一行。
func (f *flowPanel) buildCardBody(r ui.Reader[theme.Palette], j replyJob, live func() MemberLive) {
	c := f.c
	text := func() string {
		switch j.State {
		case jobRunning:
			l := live()
			switch {
			case l.AwaitingApproval:
				return locales.BotsStatusAwaiting()
			case l.Activity != "":
				return l.Activity
			case l.Text != "":
				return lastLine(l.Text, 90)
			}
			return locales.BotsJobRunning()
		case jobQueued:
			return ""
		}
		_ = c.rev.Get()
		if m, ok := c.message(j.ReplySeq); ok && j.ReplySeq != 0 {
			return firstLine(m.Text, 90)
		}
		return ""
	}
	ui.Show(func() bool { return text() != "" }, func() {
		ui.Text(text).Style(
			s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.MaxLines(2),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
				if j.State == jobRunning && live().AwaitingApproval {
					return cur.Accent
				}
				return cur.InkMuted
			})),
		)
	})
}

func (f *flowPanel) buildCardFoot(r ui.Reader[theme.Palette], j replyJob, live func() MemberLive) {
	meta := func() string {
		var parts []string
		if d := f.elapsed(j); d != "" {
			parts = append(parts, d)
		}
		if n := live().Tokens; n > 0 {
			parts = append(parts, locales.BotsTokens(n))
		}
		return strings.Join(parts, " · ")
	}
	ui.Show(func() bool { return meta() != "" }, func() {
		ui.Text(meta).Style(
			s.FontSize(theme.FontMicro), s.SingleLine(true), s.FontFeatures("tnum"),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
		)
	})
}

// elapsed 返回回复用时：进行中的按当前时间算，结束的按结束时间算；排队中不显示。
func (f *flowPanel) elapsed(j replyJob) string {
	if j.StartedAt == 0 {
		return ""
	}
	end := j.EndedAt
	if end == 0 {
		end = f.now.Get()
	}
	return formatDuration(time.Duration(max(end-j.StartedAt, 0)) * time.Millisecond)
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
		if !ok || j.SessionID == "" || deps.BuildChat == nil {
			f.p.buildChatUnavailable()
			return
		}
		deps.BuildChat(ChatSpec{SessionID: j.SessionID, ReadOnly: true, Unavailable: f.p.buildChatUnavailable})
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

func firstLine(text string, maxRunes int) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	return clip(plainLine(text), maxRunes)
}

func lastLine(text string, maxRunes int) string {
	text = strings.TrimSpace(text)
	if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		text = text[i+1:]
	}
	return clip(plainLine(text), maxRunes)
}

func clip(text string, maxRunes int) string {
	if r := []rune(text); len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return text
}

// formatDuration 把用时写成「8s」「1m05s」「1h02m」。
func formatDuration(d time.Duration) string {
	sec := int64(d / time.Second)
	switch {
	case sec < 60:
		return strconv.FormatInt(sec, 10) + "s"
	case sec < 3600:
		return strconv.FormatInt(sec/60, 10) + "m" + pad2(sec%60) + "s"
	}
	return strconv.FormatInt(sec/3600, 10) + "h" + pad2(sec%3600/60) + "m"
}

func pad2(n int64) string {
	if n < 10 {
		return "0" + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}
