// group_timeline.go 渲染群消息流：用户消息靠右成气泡（附件按主对话样式在气泡上方），成员回复靠左带头像与名字；正文都交给宿主按主对话的 Markdown 渲染，
// 回复上方照主对话列出那一轮的工具卡片。末尾是正在回复的成员（工具卡片、流式正文与当前动作）和排队提示。停在底部时跟随新内容，往上翻后不再拉回，
// 离底够远时出现与主对话同款的「回到底部」；没回复成功时照主对话的失败卡片说明原因并给出重试。
package bots

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	replyAvatarSize  = 28
	timelineMaxWidth = 780
	followSlack      = 48
	emptyPileSize    = 64
	groupGap         = 18
	continuedGap     = 7
	// composerGap 对齐主对话长对话滚到底实测稳态净距（最后一条消息含操作行底边到输入框顶边 34px）。
	composerGap = 34
)

type timeline struct {
	p      *pageCtrl
	c      *groupConv
	scroll *ui.ScrollState
	follow bool
	// returning 表示点了「回到底部」正在滑回去，滑行途中的位置变化不算用户往上翻。
	returning bool
	// unread 表示离开底部后来了新消息，「回到底部」带提示点。
	unread *ui.Signal[bool]
}

func newTimeline(p *pageCtrl, c *groupConv) *timeline {
	return &timeline{p: p, c: c, scroll: ui.NewScrollState(), follow: true, unread: ui.NewSignal(false)}
}

// replySession 返回写出这条回复的成员会话，宿主按它的工作区解析正文里的文件链接；找不到时为空。
func (c *groupConv) replySession(seq int64) string {
	for _, r := range c.rounds {
		for _, j := range r.Jobs {
			if j.ReplySeq == seq {
				return j.SessionID
			}
		}
	}
	return ""
}

// jobSession 返回回复 id 此刻所在的成员会话；开工后才开的会话要等群状态刷新才认得出，找不到时为空。
func (c *groupConv) jobSession(id int64) string {
	for _, r := range c.rounds {
		for _, j := range r.Jobs {
			if j.ID == id {
				return j.SessionID
			}
		}
	}
	return ""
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
	// 外面包一层给「回到底部」浮钮做绝对定位参照，尺寸与原来的滚动容器一致。
	ui.Column().Key("bots-tl-frame-"+c.gid).Style(s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinHeight(0)).Children(func() {
		layout.NativeScroll("bots-tl-"+c.gid, t.scroll, layout.NativeScrollOptions{ShowBarOnHover: true}, func() {
			ui.Column().Key("bots-tl-outer-"+c.gid).Style(
				s.Width(s.Fill), s.Align(s.Center), s.Padding(theme.Space20, theme.Space24, composerGap, theme.Space24),
			).Children(func() {
				ui.Column().Key("bots-tl-col-"+c.gid).Style(s.Width(s.Fill), s.MaxWidth(timelineMaxWidth)).Children(func() {
					ui.Show(empty, t.buildEmpty)
					ui.For(seqs, func(seq int64) int64 { return seq }, t.buildMessage)
					ui.For(running, func(j replyJob) int64 { return j.ID }, t.buildLive)
					ui.Show(func() bool { return queued() != "" }, func() { t.buildQueued(queued) })
				})
			})
		})
		if back := t.p.deps.BackToBottom; back != nil {
			back(pluginsurface.BackToBottomSpec{
				Key: "bots-tl-bottom-" + c.gid, Scroll: t.scroll, Unread: t.unread.Get,
				OnReturn: func() {
					t.returning, t.follow = true, true
					t.unread.Set(false)
				},
			})
		}
	})
	t.watchFollow(seqs)
}

// watchFollow 在用户停在底部时跟随新内容滚动（流式输出时一直贴底）；往上翻过就不再拉回，新消息只给「回到底部」加提示点。
// 用户自己发了消息时重新贴底，和主对话发送后回到最新一致。
func (t *timeline) watchFollow(seqs *ui.Memo[[]int64]) {
	st, c := t.scroll, t.c
	ui.Watch(st.MaxY, func(maxY, _ float32) {
		if t.follow {
			st.ScrollTo(0, maxY)
		}
	})
	ui.Watch(st.Y, func(y, _ float32) {
		atEnd := y >= st.MaxY()-followSlack
		if t.returning {
			if !atEnd && st.Scrolling() {
				return
			}
			t.returning = false
		}
		t.follow = atEnd
		if atEnd {
			t.unread.Set(false)
		}
	})
	ui.Watch(func() int { return len(seqs.Get()) }, func(n, prev int) {
		if n <= prev || n == 0 {
			return
		}
		if m, ok := c.message(seqs.Peek()[n-1]); ok && m.Author == authorUser {
			t.follow = true
			st.ScrollTo(0, st.MaxY())
			return
		}
		if !t.follow {
			t.unread.Set(true)
		}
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
	switch m.Author {
	case authorUser:
		t.buildUserBubble(m)
	case authorSystem:
		t.buildNotice(m)
	default:
		t.buildReply(m)
	}
}

// buildNotice 渲染插件的系统提示：居中一行淡色字。「要把 X 加进工作项目吗」还在等回答时，下面给「加入」「不用」两个按钮。
func (t *timeline) buildNotice(m groupMessage) {
	r := theme.Reader()
	ws, c, key := t.p.ws, t.c, t.msgKey(m.Seq)
	name := func() string { return ws.projectName(c.gid, m.Project) }
	var text func() string
	switch m.Notice {
	case noticeProjectAdded:
		text = func() string { return locales.BotsNoticeProjectAdded(name()) }
	case noticeProjectSuggest:
		text = func() string { return locales.BotsNoticeProjectSuggest(name()) }
	default:
		return
	}
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Align(s.Center), s.GapY(theme.Space8), s.Dynamic(func() s.Attr {
		return s.Padding(t.c.msgTopGap(m.Seq)+theme.Space4, 0, theme.Space4, 0)
	})).Children(func() {
		ui.Text(text).Style(
			s.FontSize(theme.FontLabel), s.TextAlign(s.Center),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		)
		if m.Notice != noticeProjectSuggest {
			return
		}
		ui.Show(func() bool { return c.asking(m.Seq) }, func() {
			ui.Row().Key(key+"-acts").Style(s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				action.Button(action.ButtonSpec{
					Key: key + "-accept", Label: locales.BotsNoticeProjectAccept, Tone: action.TonePrimary, Size: action.SizeSM,
					OnClick: func() { ws.confirmProject(c, m.Seq, true) },
				})
				action.Button(action.ButtonSpec{
					Key: key + "-decline", Label: locales.BotsNoticeProjectDecline, Tone: action.ToneOutline, Size: action.SizeSM,
					OnClick: func() { ws.confirmProject(c, m.Seq, false) },
				})
			})
		})
	})
}

func (t *timeline) buildUserBubble(m groupMessage) {
	r := theme.Reader()
	key := t.msgKey(m.Seq)
	hovered := ui.NewSignal(false)
	copied := ui.NewSignal(false)
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Justify(s.End), s.Dynamic(func() s.Attr {
		return s.Padding(t.c.msgTopGap(m.Seq), 0, 0, 64)
	})).Children(func() {
		// 悬停命中收敛在紧贴气泡/附件与操作行的内层列上，避免左侧空白区误触发时间与复制按钮。
		content := ui.Column().Key(key+"-col").Style(s.MinWidth(0), s.Align(s.End), s.GapY(6))
		content.OnHover(hovered.Set).Children(func() {
			// 附件与主对话一样在气泡上方：图片是能点开看大图的缩略图，其它文件是能点开预览的芯片。
			if len(m.Attachments) > 0 && t.p.deps.Attachments != nil {
				t.p.deps.Attachments(key+"-att", m.Attachments)
			}
			if strings.TrimSpace(m.Text) != "" {
				ui.Column().Key(key+"-bubble").Style(
					s.MinWidth(0), s.Padding(9, 14),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RBubble), s.Background(cur.BubbleUserBg))
					}),
				).Children(func() {
					t.p.deps.markdown(pluginsurface.MarkdownSpec{Key: key + "-md", Text: m.Text, Bubble: true})
				})
			}
			if strings.TrimSpace(m.Text) != "" || len(m.Attachments) > 0 {
				action.ActionRow(action.ActionRowSpec{
					Key:         key + "-acts",
					Gap:         action.ActionRowUserGap,
					Hovered:     hovered.Get,
					FocusTarget: content,
					Copied:      copied,
					Reduced:     theme.ReducedOf(r),
					Children: func() {
						if clk := formatClock(m.At); clk != "" {
							ui.Text(clk).Style(
								s.FontSize(12), s.FontFeatures("tnum"),
								s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
							)
						}
						buildTimelineCopyButton(key+"-copy", func() string { return userCopyPayload(m) }, copied)
					},
				})
			}
		})
	})
}

func (t *timeline) msgKey(seq int64) string {
	return "bots-msg-" + t.c.gid + "-" + itoa(seq)
}

// buildReply 渲染成员回复：首条显示头像、名字、项目名与时间，同一拍档相邻续条省去头部并与首条正文左对齐。
func (t *timeline) buildReply(m groupMessage) {
	r := theme.Reader()
	ws := t.p.ws
	key := t.msgKey(m.Seq)
	hovered := ui.NewSignal(false)
	continued := ui.NewMemo(func() bool { return t.c.isContinuedMsg(m.Seq) })
	bot := func() botRecord { return ws.readRecord(m.Author) }
	name := func() string {
		if n := bot().Name; n != "" {
			return n
		}
		return locales.BotsFormerMember()
	}
	jobFn := func() replyJob {
		_ = t.c.rev.Get()
		return replyJob{BotID: m.Author, SessionID: t.c.replySession(m.Seq), Project: m.Project}
	}
	row := ui.Row().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Start), s.Dynamic(func() s.Attr {
		return s.Padding(t.c.msgTopGap(m.Seq), 0, 0, 0)
	}))
	row.OnHover(hovered.Set).Children(func() {
		ui.Box().Style(s.Width(replyAvatarSize), s.NoShrink(true)).Children(func() {
			ui.Show(func() bool { return !continued.Get() }, func() {
				buildAvatar(key+"-av", t.p.deps, func() string { return bot().Avatar }, replyAvatarSize)
			})
		})
		ui.Column().Key(key+"-body").Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Show(func() bool { return !continued.Get() }, func() {
				ui.Row().Key(key+"-head").Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center), s.MinHeight(22)).Children(func() {
					ui.Text(name).Style(
						s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
					)
					if m.Project != "" {
						ui.Text(func() string { return "· " + ws.projectName(t.c.gid, m.Project) }).Key(key+"-project").Style(
							s.FontSize(theme.FontLabel), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
						)
					}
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
				})
			})
			// 回复完也照主对话列出这一轮调过的工具，按这次回复的起止时间认出成员会话里对应的那一轮。回复和回复进度分两次读到，
			// 写出它的会话可能晚一步才认得出，所以随群状态重新认。
			if tools := t.p.deps.TurnTools; tools != nil && m.StartedAt > 0 {
				ui.DynamicOn(func() string {
					_ = t.c.rev.Get()
					return t.c.replySession(m.Seq)
				}, func(sid string) {
					if sid != "" {
						tools(key+"-tools", sid, m.StartedAt, m.At)
					}
				})
			}
			if m.Text != "" {
				t.p.deps.markdown(pluginsurface.MarkdownSpec{Key: key + "-md", SessionID: t.c.replySession(m.Seq), Text: m.Text})
			}
			if m.Status != "" {
				t.buildStatusNote(key, m)
			}
			showActs := func() bool {
				return m.Text != "" || (t.p.deps.OpenPanelTab != nil && jobFn().SessionID != "")
			}
			ui.Show(showActs, func() {
				t.buildReplyActions(key, name, m.Text, row, hovered.Get, func() bool { return t.c.isLatestReply(m.Seq) }, jobFn, theme.ReducedOf(r))
			})
		})
	})
}

func (t *timeline) buildReplyActions(
	key string,
	name func() string,
	text string,
	focusTarget ui.Element,
	hovered, alwaysShown func() bool,
	job func() replyJob,
	reduced func() bool,
) {
	ws := t.p.ws
	copied := ui.NewSignal(false)
	action.ActionRow(action.ActionRowSpec{
		Key:         key + "-acts",
		Gap:         action.ActionRowReplyGap,
		OffsetX:     action.ActionRowReplyOffsetX,
		AlwaysShown: alwaysShown,
		Hovered:     hovered,
		FocusTarget: focusTarget,
		Copied:      copied,
		Reduced:     reduced,
		Children: func() {
			if text != "" {
				buildTimelineCopyButton(key+"-copy", func() string { return text }, copied)
			}
			t.buildDetailsButton(key, job)
			if text != "" {
				action.IconButton(action.IconSpec{
					Key:      key + "-reply",
					Icon:     icons.CornerUpRight,
					Label:    locales.BotsReplyTo,
					Tooltip:  locales.BotsReplyTo,
					Size:     action.ActionRowButtonSize,
					IconSize: action.ActionRowIconSize,
					Radius:   theme.Peek().RBtn,
					OnClick: func() {
						ws.mentionReq.Set(mentionRequest{Seq: ws.mentionReq.Peek().Seq + 1, GID: t.c.gid, Name: name()})
					},
				})
			}
		},
	})
}

func buildTimelineCopyButton(key string, textFn func() string, copied *ui.Signal[bool]) {
	btn, _ := action.CopyButton(action.CopySpec{
		Key:      key,
		Label:    locales.CommonCopy(),
		Tooltip:  locales.CommonCopy(),
		Text:     textFn,
		Copied:   copied,
		Size:     action.ActionRowButtonSize,
		IconSize: action.ActionRowIconSize,
		Radius:   theme.Peek().RBtn,
	})
	btn.Label(locales.CommonCopy).Tooltip(locales.CommonCopy)
}

// buildDetailsButton 是拍档消息上的「查看过程」：在右侧面板打开这位拍档那次所在会话的页签，看完整的工具调用和输出。
// 认不出会话时不显示，免得点了没反应。
func (t *timeline) buildDetailsButton(key string, job func() replyJob) {
	if t.p.deps.OpenPanelTab == nil {
		return
	}
	ui.Show(func() bool { return job().SessionID != "" }, func() {
		action.IconButton(action.IconSpec{
			Key:      key + "-details",
			Icon:     icons.Activity,
			Label:    locales.BotsViewProcess,
			Tooltip:  locales.BotsViewProcess,
			Size:     action.ActionRowButtonSize,
			IconSize: action.ActionRowIconSize,
			Radius:   theme.Peek().RBtn,
			OnClick: func() {
				if j := ui.Untrack(job); j.SessionID != "" {
					t.p.openSessionTab(j)
				}
			},
		})
	})
}

// buildStatusNote 在回复下面说明它为什么停了。没回复成功时照主对话的失败卡片：警示图标、原因，还能重来时右侧给「重试」图标；
// 重试成功后这条只是历史，收成一行淡色说明，不再像没解决的错误。
func (t *timeline) buildStatusNote(key string, m groupMessage) {
	r := theme.Reader()
	faint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	if m.Status != jobFailed {
		ui.Text(locales.BotsReplyStopped).Key(key+"-status").Style(s.FontSize(theme.FontCaption), s.TextColor(faint))
		return
	}
	ws, c := t.p.ws, t.c
	retrying, retryErr := ui.NewSignal(false), ui.NewSignal("")
	danger := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })
	ui.DynamicOn(func() bool { return superseded(c, m) }, func(done bool) {
		if done {
			ui.Text(failText(m)).Key(key+"-status").Selectable().Style(s.FontSize(theme.FontCaption), s.TextColor(faint))
			return
		}
		ui.Column().Key(key+"-status").Style(
			s.Width(s.Fill), s.MaxWidth(560), s.Padding(12, 14), s.Gap(6), s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Danger.Alpha(0.05).Over(cur.Card)), s.BorderColor(cur.Danger.Alpha(0.26).Over(cur.Line)))
			}),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Icon(icons.CircleAlert).Style(s.Width(15), s.Height(15), s.TextColor(danger), s.NoShrink(true))
				ui.Text(failText(m)).Selectable().Style(
					s.FontSize(13.5), s.LineHeight(1.45), s.Grow(1), s.MinWidth(0),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
				ui.Show(func() bool { return ws.canRetry(c, m) }, func() {
					action.IconButton(action.IconSpec{
						Key: key + "-retry", Icon: icons.RotateCcw, Label: locales.CommonRetry, Size: 20, IconSize: 11,
						Radius: theme.Peek().RSM, Disabled: retrying.Get,
						OnClick: func() { t.retry(m.Seq, retrying, retryErr) },
					})
				})
			})
			ui.Show(func() bool { return retryErr.Get() != "" }, func() {
				ui.Text(retryErr).Style(s.FontSize(theme.FontCaption), s.TextColor(danger))
			})
		})
	})
}

// retry 让没回复成功的成员重来一次；请求期间按钮置灰，失败时在卡片里写明原因。
func (t *timeline) retry(seq int64, retrying *ui.Signal[bool], retryErr *ui.Signal[string]) {
	retrying.Set(true)
	retryErr.Set("")
	t.p.ws.retry(t.c.gid, seq, func(err error) {
		if t.p.disposed {
			return
		}
		retrying.Set(false)
		if err != nil {
			retryErr.Set(locales.BotsRetryFailed(err.Error()))
		}
	})
}

// buildLive 渲染正在回复的成员：名字、「回复中」与当前动作，下面是这一轮的工具卡片和流式正文。停止统一放在输入框的发送键上，这里不再单独放。
func (t *timeline) buildLive(j replyJob) {
	r := theme.Reader()
	ws, deps := t.p.ws, t.p.deps
	key := "bots-live-" + t.c.gid + "-" + itoa(j.ID)
	// 成员头一回在项目里干活时，开工那一刻会话还没开；这一行建好后不会重建，所以会话随群状态重新认。
	sid := ui.NewMemo(func() string {
		_ = t.c.rev.Get()
		if id := t.c.jobSession(j.ID); id != "" {
			return id
		}
		return j.SessionID
	})
	live := func() memberLive { return deps.live(sid.Get()) }
	hovered := ui.NewSignal(false)
	continued := ui.NewMemo(func() bool {
		cont, _ := t.c.jobContinuation(j.ID, j.BotID)
		return cont
	})
	row := ui.Row().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Start), s.Dynamic(func() s.Attr {
		_, gap := t.c.jobContinuation(j.ID, j.BotID)
		return s.Padding(gap, 0, 0, 0)
	}))
	row.OnHover(hovered.Set).Children(func() {
		ui.Box().Style(s.Width(replyAvatarSize), s.NoShrink(true)).Children(func() {
			ui.Show(func() bool { return !continued.Get() }, func() {
				buildAvatar(key+"-av", deps, func() string { return ws.readRecord(j.BotID).Avatar }, replyAvatarSize)
			})
		})
		ui.Column().Key(key+"-body").Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center), s.MinHeight(22)).Children(func() {
				ui.Show(func() bool { return !continued.Get() }, func() {
					ui.Text(func() string { return ws.botName(j.BotID) }).Style(
						s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
					)
				})
				// 「等你确认」把输入框上方的请求卡换成这位拍档的那条并聚焦过去，就地批准，不用去右侧面板。
				ui.Show(func() bool { return live().AwaitingApproval }, func() {
					action.Button(action.ButtonSpec{
						Key: key + "-approve", Label: locales.BotsStatusAwaiting, Tone: action.ToneSoft, Size: action.SizeXS,
						OnClick: func() {
							t.c.want.Set(requestFocus{SessionID: sid.Peek(), Seq: t.c.want.Peek().Seq + 1})
						},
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
			})
			// 这一轮调过的工具照主对话的工具卡片列出来；还没写出字时正文留空，顶部一行已经显示「回复中」或当前动作。
			if tools := deps.TurnTools; tools != nil {
				ui.DynamicOn(sid.Get, func(id string) {
					if id != "" {
						tools(key+"-tools", id, j.StartedAt, 0)
					}
				})
			}
			ui.Show(func() bool { return live().Text != "" }, func() {
				deps.markdown(pluginsurface.MarkdownSpec{
					Key: key + "-md", SessionID: sid.Peek(),
					Stream: func() string { return live().Text }, Done: func() bool { return !live().Running },
				})
			})
			if t.p.deps.OpenPanelTab != nil {
				ui.Show(func() bool { return sid.Get() != "" }, func() {
					action.ActionRow(action.ActionRowSpec{
						Key:         key + "-acts",
						Gap:         action.ActionRowReplyGap,
						OffsetX:     action.ActionRowReplyOffsetX,
						AlwaysShown: func() bool { return t.c.isLatestLive(j.ID) },
						Hovered:     hovered.Get,
						FocusTarget: row,
						Reduced:     theme.ReducedOf(r),
						Children: func() {
							t.buildDetailsButton(key, func() replyJob {
								cur := j
								cur.SessionID = sid.Get()
								return cur
							})
						},
					})
				})
			}
		})
	})
}

func (t *timeline) buildQueued(names func() string) {
	r := theme.Reader()
	ui.Text(func() string { return locales.BotsQueued(names()) }).Key("bots-tl-queued-"+t.c.gid).Style(
		s.FontSize(theme.FontCaption), s.Padding(groupGap, 0, 0, replyAvatarSize+theme.Space10),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
	)
}

// markdown 交给宿主按主对话的 Markdown 渲染正文；宿主不提供时只退回纯文本（只在测试替身里发生）。
func (d hostKit) markdown(spec pluginsurface.MarkdownSpec) {
	if d.Markdown != nil {
		d.Markdown(spec)
		return
	}
	text := func() string { return spec.Text }
	if spec.Stream != nil {
		text = spec.Stream
	}
	ui.Text(text).Key(spec.Key).Selectable().Style(s.FontSize(theme.FontBody), s.LineHeight(1.6))
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
