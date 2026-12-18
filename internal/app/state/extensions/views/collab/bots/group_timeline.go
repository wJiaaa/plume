// group_timeline.go 渲染群消息流：用户消息靠右成气泡，下面一行小字说明群主的安排；成员回复靠左带头像与名字、
// 正文为 Markdown，可点开完整过程；末尾是正在回复的成员（流式正文、当前动作与停止按钮）和排队提示。贴底时新内容自动滚到最下面。
package bots

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	replyAvatarSize  = 28
	timelineMaxWidth = 780
	followSlack      = 48
	emptyPileSize    = 64
)

type timeline struct {
	p      *pageCtrl
	c      *groupConv
	scroll *ui.ScrollState
	follow bool
}

func newTimeline(p *pageCtrl, c *groupConv) *timeline {
	return &timeline{p: p, c: c, scroll: ui.NewScrollState(), follow: true}
}

// message 按序号取一条消息；消息写入后不再变化，取到的快照可以直接用于构建。
func (c *groupConv) message(seq int64) (groupMessage, bool) {
	i := sort.Search(len(c.msgs), func(i int) bool { return c.msgs[i].Seq >= seq })
	if i < len(c.msgs) && c.msgs[i].Seq == seq {
		return c.msgs[i], true
	}
	return groupMessage{}, false
}

// latestJobs 返回所有轮次里处于 state 的回复，按排队先后。
func (c *groupConv) latestJobs(state string) []replyJob {
	var out []replyJob
	for _, r := range c.rounds {
		for _, j := range r.Jobs {
			if j.State == state {
				out = append(out, j)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b replyJob) int { return int(a.ID - b.ID) })
	return out
}

func (t *timeline) build() {
	c, ws := t.c, t.p.ws
	seqs := ui.NewMemoFunc(func() []int64 {
		_ = c.rev.Get()
		out := make([]int64, len(c.msgs))
		for i, m := range c.msgs {
			out[i] = m.Seq
		}
		return out
	}, slices.Equal)
	running := ui.NewMemoFunc(func() []replyJob {
		_ = c.rev.Get()
		return c.latestJobs(jobRunning)
	}, func(a, b []replyJob) bool {
		return slices.EqualFunc(a, b, func(x, y replyJob) bool { return x.ID == y.ID })
	})
	queued := func() string {
		_ = c.rev.Get()
		var names []string
		for _, j := range c.latestJobs(jobQueued) {
			if n := ws.botName(j.BotID); n != "" && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		return strings.Join(names, locales.BotsNameSeparator())
	}
	empty := func() bool {
		_ = c.rev.Get()
		return c.loaded && len(c.msgs) == 0
	}
	layout.NativeScroll("bots-tl-"+c.gid, t.scroll, layout.NativeScrollOptions{ShowBarOnHover: true}, func() {
		ui.Column().Key("bots-tl-outer-"+c.gid).Style(
			s.Width(s.Fill), s.Align(s.Center), s.Padding(theme.Space20, theme.Space24, theme.Space12, theme.Space24),
		).Children(func() {
			ui.Column().Key("bots-tl-col-"+c.gid).Style(s.Width(s.Fill), s.MaxWidth(timelineMaxWidth), s.Gap(18)).Children(func() {
				ui.Show(empty, t.buildEmpty)
				ui.For(seqs, func(seq int64) int64 { return seq }, t.buildMessage)
				ui.For(running, func(j replyJob) int64 { return j.ID }, t.buildLive)
				ui.Show(func() bool { return queued() != "" }, func() { t.buildQueued(queued) })
			})
		})
	})
	t.watchFollow()
}

// watchFollow 在用户停在底部时跟随新内容滚动；往上翻过就不再打扰。
func (t *timeline) watchFollow() {
	st := t.scroll
	ui.Watch(st.MaxY, func(maxY, _ float32) {
		if t.follow {
			st.ScrollTo(0, maxY)
		}
	})
	ui.Watch(st.Y, func(y, _ float32) {
		t.follow = y >= st.MaxY()-followSlack
	})
}

func (t *timeline) buildEmpty() {
	r := theme.Reader()
	ws, gid := t.p.ws, t.c.gid
	ui.Column().Key("bots-tl-empty-"+gid).Style(
		s.Width(s.Fill), s.Padding(72, 0, 24, 0), s.Align(s.Center), s.Gap(theme.Space12),
	).Children(func() {
		buildAvatarPile("bots-tl-empty-pile-"+gid, t.p.deps, func() []string { return pileKeys(ws, ws.readGroup(gid)) },
			emptyPileSize, func(cur theme.Palette) s.Color { return cur.WindowBg })
		ui.Text(func() string { return ws.readGroup(gid).Name }).Style(
			s.FontSize(16), s.FontWeight(theme.WeightSemibold), s.TextAlign(s.Center),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		)
		ui.Text(locales.BotsGroupEmpty).Style(
			s.FontSize(theme.FontSmall), s.TextAlign(s.Center),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		)
	})
}

func (t *timeline) buildMessage(seq int64) {
	m, ok := t.c.message(seq)
	if !ok {
		return
	}
	if m.Author == authorUser {
		t.buildUserBubble(m)
		return
	}
	t.buildReply(m)
}

func (t *timeline) buildUserBubble(m groupMessage) {
	r := theme.Reader()
	key := t.msgKey(m.Seq)
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Align(s.End), s.Gap(theme.Space4), s.Padding(0, 0, 0, 64)).Children(func() {
		ui.Column().Key(key+"-bubble").Style(
			s.MinWidth(0), s.Padding(9, 14),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RBubble), s.Background(cur.BubbleUserBg))
			}),
		).Children(func() {
			ui.Text(m.Text).Selectable().Style(
				s.FontSize(theme.FontBody), s.LineHeight(1.55),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
		})
		t.buildRouteCaption(key, m.Seq)
	})
}

// buildRouteCaption 在用户消息下面、和气泡同侧，用一行小字说明群主对这条消息的安排，理由跟在下一行；没什么要说时不占位。
func (t *timeline) buildRouteCaption(key string, seq int64) {
	r := theme.Reader()
	ws, c := t.p.ws, t.c
	caption := func() (string, string) {
		_ = c.rev.Get()
		if i := slices.IndexFunc(c.rounds, func(rd replyRound) bool { return rd.Seq == seq }); i >= 0 && c.rounds[i].Route != nil {
			return routeCaption(ws, *c.rounds[i].Route)
		}
		return "", ""
	}
	faint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Show(func() bool {
		line, _ := caption()
		return line != ""
	}, func() {
		ui.Text(func() string {
			line, _ := caption()
			return line
		}).Key(key+"-route").Style(s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.TextAlign(s.End), s.TextColor(faint))
		ui.Show(func() bool {
			_, reason := caption()
			return reason != ""
		}, func() {
			ui.Text(func() string {
				_, reason := caption()
				return reason
			}).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.MaxLines(2), s.TextAlign(s.End), s.TextColor(faint))
		})
	})
}

// routeCaption 把群主的安排写成一句话和理由，只说消息流里看不出来的事：正在判断、交给了谁、判断途中停了。
// 群主自己回，或没判断出来由群主兜底回复时，回复本身已经说明，不再多写一行。
func routeCaption(ws *botsWorkspace, rt routeInfo) (line, reason string) {
	owner := ws.botName(rt.Owner)
	switch rt.State {
	case routeJudging:
		return locales.BotsRouteJudging(owner), ""
	case routeStopped:
		return locales.BotsRouteStopped(), ""
	case routeDone:
		if len(rt.Picked) == 0 || (len(rt.Picked) == 1 && rt.Picked[0] == rt.Owner) {
			return "", ""
		}
		names := make([]string, 0, len(rt.Picked))
		for _, id := range rt.Picked {
			if n := ws.botName(id); n != "" {
				names = append(names, n)
			}
		}
		return locales.BotsRoutePicked(owner, strings.Join(names, locales.BotsNameSeparator())), rt.Reason
	}
	return "", ""
}

func (t *timeline) msgKey(seq int64) string {
	return "bots-msg-" + t.c.gid + "-" + itoa(seq)
}

// buildReply 渲染成员回复：头像、名字、接力来源与时间，正文 Markdown；悬停时出现「回复」「复制」「完整过程」。
func (t *timeline) buildReply(m groupMessage) {
	r := theme.Reader()
	ws := t.p.ws
	key := t.msgKey(m.Seq)
	hovered := ui.NewSignal(false)
	bot := func() botRecord { return ws.readRecord(m.Author) }
	name := func() string {
		if n := bot().Name; n != "" {
			return n
		}
		return locales.BotsFormerMember()
	}
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Start)).Children(func() {
		buildAvatar(key+"-av", t.p.deps, func() string { return bot().Avatar }, replyAvatarSize)
		ui.Column().Key(key+"-body").Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center), s.MinHeight(22)).Children(func() {
				ui.Text(name).Style(
					s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
				if m.By != "" && m.By != authorUser {
					ui.Text(func() string { return locales.BotsRelayFrom(ws.botName(m.By)) }).Style(
						s.FontSize(theme.FontLabel), s.SingleLine(true),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					)
				}
				ui.Text(formatClock(m.At)).Style(
					s.FontSize(theme.FontLabel), s.SingleLine(true), s.FontFeatures("tnum"),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
				ui.Box().Style(s.Grow(1))
				t.buildReplyActions(key, name, m, hovered)
			})
			if m.Text != "" {
				buildMarkdown(r, key+"-md", m.Text, theme.FontBody)
			}
			if m.Status != "" {
				t.buildStatusNote(key, m)
			}
		})
	}).OnHover(hovered.Set)
}

func (t *timeline) buildReplyActions(key string, name func() string, m groupMessage, hovered *ui.Signal[bool]) {
	ws, c := t.p.ws, t.c
	ui.Row().Key(key+"-acts").Style(
		s.Gap(2), s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			if hovered.Get() {
				return s.Opacity(1)
			}
			return s.Opacity(0)
		}),
	).Children(func() {
		if m.Text != "" {
			action.IconButton(action.IconSpec{
				Key: key + "-reply", Icon: icons.CornerUpRight, Label: locales.BotsReplyTo, Size: 24, IconSize: 13,
				OnClick: func() {
					ws.mentionReq.Set(mentionRequest{Seq: ws.mentionReq.Peek().Seq + 1, GID: c.gid, Name: name()})
				},
			})
			action.IconButton(action.IconSpec{
				Key: key + "-copy", Icon: icons.Copy, Label: locales.CommonCopy, Size: 24, IconSize: 13,
				OnClick: func() {
					if cur := ui.Current(); cur != nil {
						cur.WriteClipboard(m.Text)
					}
				},
			})
		}
		// 出错的回复也能点开：看它做到哪一步、哪个工具出了错。
		ui.Show(func() bool { return c.replyJobFor(m.Seq).SessionID != "" }, func() {
			action.IconButton(action.IconSpec{
				Key: key + "-process", Icon: icons.Workflow, Size: 24, IconSize: 13,
				Label: func() string { return locales.BotsFlowDetail(name()) },
				OnClick: func() {
					if j := c.replyJobFor(m.Seq); j.ID != 0 {
						c.detail.Set(j.ID)
					}
				},
			})
		})
	})
}

// buildStatusNote 在回复下面说明它为什么停了；没回复成功时写明原因，还能重来时「重试」紧跟在原因后面。
func (t *timeline) buildStatusNote(key string, m groupMessage) {
	r := theme.Reader()
	if m.Status != jobFailed {
		ui.Text(locales.BotsReplyStopped).Key(key+"-status").Style(
			s.FontSize(theme.FontCaption),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
		)
		return
	}
	ws, c := t.p.ws, t.c
	retrying, retryErr := ui.NewSignal(false), ui.NewSignal("")
	danger := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })
	ui.Column().Key(key+"-status").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
			// 重试成功后这条只是历史：改成淡色，不再像还没解决的错误。
			ui.DynamicOn(func() bool { return superseded(c, m) }, func(done bool) {
				color := danger
				if done {
					color = theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
				}
				ui.Text(func() string { return failText(m) }).Selectable().Style(
					s.FontSize(theme.FontCaption), s.MinWidth(0), s.Shrink(1), s.TextColor(color),
				)
			})
			ui.Show(func() bool { return ws.canRetry(c, m) }, func() {
				action.Button(action.ButtonSpec{
					Key: key + "-retry", Label: locales.CommonRetry, Tone: action.ToneSoft, Size: action.SizeXS,
					Disabled: retrying.Get,
					OnClick: func() {
						retrying.Set(true)
						retryErr.Set("")
						ws.retry(c.gid, m.Seq, func(err error) {
							if t.p.disposed {
								return
							}
							retrying.Set(false)
							if err != nil {
								retryErr.Set(locales.BotsRetryFailed(err.Error()))
							}
						})
					},
				})
			})
		})
		ui.Show(func() bool { return retryErr.Get() != "" }, func() {
			ui.Text(retryErr).Style(s.FontSize(theme.FontCaption), s.TextColor(danger))
		})
	})
}

// failText 用一句话说明成员为什么没回复成功。
func failText(m groupMessage) string {
	switch m.Reason {
	case failError:
		if m.Error != "" {
			return locales.BotsFailError(m.Error)
		}
		return locales.BotsJobFailed()
	case failMaxTurns:
		return locales.BotsFailMaxTurns()
	case failStalled:
		return locales.BotsFailStalled()
	case failInterrupted:
		return locales.BotsFailInterrupted()
	case failNoReply:
		return locales.BotsFailNoReply()
	case failNotStarted:
		return locales.BotsFailNotStarted()
	case failUnavailable:
		return locales.BotsFailUnavailable()
	}
	return locales.BotsReplyFailed()
}

// buildLive 渲染正在回复的成员：名字、「回复中」与当前动作，下面是流式正文；右侧可看完整过程或单独停止。
func (t *timeline) buildLive(j replyJob) {
	r := theme.Reader()
	ws, deps := t.p.ws, t.p.deps
	key := "bots-live-" + t.c.gid + "-" + itoa(j.ID)
	live := func() memberLive { return deps.live(j.SessionID) }
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Start)).Children(func() {
		buildAvatar(key+"-av", deps, func() string { return ws.readRecord(j.BotID).Avatar }, replyAvatarSize)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center), s.MinHeight(22)).Children(func() {
				ui.Text(func() string { return ws.botName(j.BotID) }).Style(
					s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
				ui.Show(func() bool { return live().AwaitingApproval }, func() {
					action.Button(action.ButtonSpec{
						Key: key + "-approve", Label: locales.BotsStatusAwaiting, Tone: action.ToneSoft, Size: action.SizeXS,
						OnClick: func() { t.c.detail.Set(j.ID) },
					})
				}, func() {
					ui.Text(func() string {
						if a := live().Activity; a != "" {
							return a
						}
						return locales.BotsJobRunning()
					}).Style(
						s.FontSize(theme.FontLabel), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					)
				})
				ui.Box().Style(s.Grow(1))
				action.IconButton(action.IconSpec{
					Key: key + "-process", Icon: icons.Workflow, Size: 24, IconSize: 13,
					Label:   func() string { return locales.BotsFlowDetail(ws.botName(j.BotID)) },
					OnClick: func() { t.c.detail.Set(j.ID) },
				})
				action.IconButton(action.IconSpec{
					Key: key + "-stop", Icon: icons.Stop, Label: locales.CommonStop, Size: 24, IconSize: 12,
					OnClick: func() { ws.stop(t.c.gid, j.BotID) },
				})
			})
			// 还没写出字时正文留空：顶部一行已经显示「回复中」或当前动作。
			ui.Show(func() bool { return live().Text != "" }, func() {
				opts := markdownOptions(r, theme.FontBody)
				markdown.Stream(func() string { return live().Text }, func() bool { return !live().Running }, opts).Key(key + "-md")
			})
		})
	})
}

func (t *timeline) buildQueued(names func() string) {
	r := theme.Reader()
	ui.Text(func() string { return locales.BotsQueued(names()) }).Key("bots-tl-queued-"+t.c.gid).Style(
		s.FontSize(theme.FontCaption), s.Padding(0, 0, 0, replyAvatarSize+theme.Space10),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
	)
}

func markdownOptions(r ui.Reader[theme.Palette], size float32) *markdown.Options {
	return &markdown.Options{
		HardBreaks: true,
		Theme:      func() *markdown.Theme { return markdownTheme(r.Get(), size) },
		OnLink: func(url string) {
			if c := ui.Current(); c != nil {
				c.OpenURL(url)
			}
		},
	}
}

func buildMarkdown(r ui.Reader[theme.Palette], key, text string, size float32) {
	markdown.View(text, markdownOptions(r, size)).Key(key)
}

func markdownTheme(cur theme.Palette, size float32) *markdown.Theme {
	return &markdown.Theme{
		FontSize: size, LineHeight: 1.6, CodeFont: "monospace", CodeLineHeight: 1.45,
		Text: cur.Ink, Muted: cur.InkMuted, Link: cur.Accent, Strong: cur.Ink,
		StrongWeight: int(theme.WeightSemibold), Deleted: cur.InkMuted,
		Code: cur.InlineCodeFg, CodeBackground: cur.InlineCodeBg, CodeSize: 0.88,
		CodePaddingX: 5, CodeRadius: 5.5, InlineCodeMargin: 0.22,
		BlockSpacing: 0.7, ItemSpacing: 0.25, QuoteBar: cur.Line, QuoteText: cur.InkMuted, QuoteBarWidth: 2,
		Rule: cur.LineSoft, CodeBlockBackground: cur.CodeBg, CodeBlockBorder: cur.LineSoft,
		CodeBlockRadius: cur.RSM, CodeBlockPadding: 0.75, TableBorder: cur.LineSoft, TableHeader: cur.Elevated,
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// formatClock 把毫秒时间格式化为「15:04」，跨天时带上日期。
func formatClock(ms int64) string {
	if ms <= 0 {
		return ""
	}
	at, now := time.UnixMilli(ms), nowFunc()
	if at.Year() == now.Year() && at.YearDay() == now.YearDay() {
		return at.Format("15:04")
	}
	return at.Format("1/2 15:04")
}
