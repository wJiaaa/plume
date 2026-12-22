// group_timeline.go 渲染群消息流：用户消息靠右成气泡（附件按主对话样式在气泡上方），成员回复靠左带头像与名字；正文都交给宿主按主对话的 Markdown 渲染，
// 回复上方照主对话列出那一轮的工具卡片。末尾是正在回复的成员（工具卡片、流式正文与当前动作）和排队提示。停在底部时跟随新内容，往上翻后不再拉回，
// 离底够远时出现与主对话同款的「回到底部」；没回复成功时照主对话的失败卡片说明原因并给出重试。
package bots

import (
	"math"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

const (
	replyAvatarSize      = 28
	timelineMaxWidth     = 780
	followSlack          = 48
	emptyPileSize        = 64
	groupGap             = 18
	defaultReplyFontSize = 14
	// composerGap 对齐主对话长对话滚到底实测稳态净距（最后一条消息含操作行底边到输入框顶边 34px）。
	composerGap = 34
)

// replyParaGap 返回一条回复正文内两段话之间的像素间距（跟随阅读排版方案与正文字号）。
func (t *timeline) replyParaGap() float32 {
	bs := markdownstyle.Reader().Get().BlockSpacing
	if bs <= 0 {
		bs = markdownstyle.DefaultProfile().BlockSpacing
	}
	fs := float32(defaultReplyFontSize)
	if t.p.deps.FontSize != nil {
		if v := t.p.deps.FontSize(); v > 0 {
			fs = v
		}
	}
	return bs * fs
}

type timeline struct {
	p      *pageCtrl
	c      *groupConv
	scroll *ui.ScrollState
	follow *ui.Signal[bool]
	// returning 表示点了「回到底部」正在滑回去，滑行途中的位置变化不算用户往上翻。
	returning bool
	// unread 表示离开底部后来了新消息，「回到底部」带提示点。
	unread *ui.Signal[bool]
}

func newTimeline(p *pageCtrl, c *groupConv) *timeline {
	return &timeline{p: p, c: c, scroll: ui.NewScrollState(), follow: ui.NewSignal(true), unread: ui.NewSignal(false)}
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
	segs := ui.NewMemoFunc(func() []timelineSeg {
		_ = c.rev.Get()
		return c.timelineSegs()
	}, func(a, b []timelineSeg) bool {
		// 仅按段身份比较，确保等待 → 回复中 → 进度先到 → 正式消息始终复用同一段节点。
		return slices.EqualFunc(a, b, func(x, y timelineSeg) bool { return x.id == y.id })
	})
	waitingPile := ui.NewMemoFunc(func() []replyJob {
		_ = c.rev.Get()
		if w := c.waitingJobs(); len(w) >= 2 {
			return w
		}
		return nil
	}, func(a, b []replyJob) bool {
		return slices.EqualFunc(a, b, func(x, y replyJob) bool { return x.ID == y.ID && x.BotID == y.BotID })
	})
	mergeQueued := func() string {
		_ = c.rev.Get()
		return c.mergeQueuedNames(ws)
	}
	empty := func() bool {
		_ = c.rev.Get()
		return c.loaded && len(c.msgs) == 0 && len(segs.Get()) == 0
	}
	// 外面包一层给边缘渐隐和「回到底部」浮钮做绝对定位参照，尺寸与滚动容器一致且不盖住顶栏。
	ui.Column().Key("bots-tl-frame-"+c.gid).Style(s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinHeight(0)).Children(func() {
		layout.NativeScroll("bots-tl-"+c.gid, t.scroll, layout.NativeScrollOptions{ShowBarOnHover: true, FollowEnd: true}, func() {
			ui.Column().Key("bots-tl-outer-"+c.gid).Style(
				s.Width(s.Fill), s.Align(s.Center), s.Padding(theme.Space20, theme.Space24, composerGap, theme.Space24),
			).Children(func() {
				ui.Column().Key("bots-tl-col-"+c.gid).Style(s.Width(s.Fill), s.MaxWidth(timelineMaxWidth)).Children(func() {
					ui.Show(empty, t.buildEmpty)
					ui.For(segs, func(sg timelineSeg) uint64 { return sg.id }, t.buildTimelineSeg)
					ui.Show(func() bool { return len(waitingPile.Get()) >= 2 }, func() { t.buildWaitingPile(waitingPile.Get) })
					ui.Show(func() bool { return mergeQueued() != "" }, func() { t.buildQueued(mergeQueued) })
				})
			})
		})
		// 拍档输入框不浮动，但底部渐隐复用主对话浮动档位且不补实底；停在最底端时收起以免切到操作行。
		layout.BuildScrollEdgeFades(layout.ScrollEdgeFadeSpec{
			Key:          "bots-tl-" + c.gid,
			ScrollOffset: t.scroll.Y,
			ContentBelow: func() float32 { return max(0, t.scroll.MaxY()-t.scroll.Y()) },
			AtEnd:        func() bool { return t.scroll.MaxY()-t.scroll.Y() <= 1 },
			BottomMode:   func() layout.BottomEdgeFadeMode { return layout.BottomEdgeFadeDeep },
		})
		if back := t.p.deps.BackToBottom; back != nil {
			back(pluginsurface.BackToBottomSpec{
				Key: "bots-tl-bottom-" + c.gid, Scroll: t.scroll, Unread: t.unread.Get,
				OnReturn: func() {
					t.returning = true
					t.follow.Set(true)
					t.unread.Set(false)
				},
			})
		}
	})
	t.watchFollow(seqs)
}

// watchFollow 维护底部跟随状态与未读提示点；同一帧贴底由 ScrollView.FollowEnd 在布局 pass 内直接完成，
// 避免 Watch(MaxY) 滞后一帧导致面板展开变窄时内容先往下掉再弹回。
// 往上翻过就不再拉回，新消息只给「回到底部」加提示点；用户自己发消息时重新贴底。
func (t *timeline) watchFollow(seqs *ui.Memo[[]int64]) {
	st, c := t.scroll, t.c
	ui.Watch(st.Y, func(y, _ float32) {
		atEnd := y >= st.MaxY()-followSlack
		if t.returning {
			if !atEnd && st.Scrolling() {
				return
			}
			t.returning = false
		}
		if t.follow.Peek() != atEnd {
			t.follow.Set(atEnd)
		}
		if atEnd {
			t.unread.Set(false)
		}
	})
	ui.Watch(func() int { return len(seqs.Get()) }, func(n, prev int) {
		if n <= prev || n == 0 {
			return
		}
		if m, ok := c.message(seqs.Peek()[n-1]); ok && m.Author == authorUser {
			t.follow.Set(true)
			st.ScrollTo(0, math.MaxFloat32)
			return
		}
		if !t.follow.Peek() {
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

func (t *timeline) buildTimelineSeg(sg timelineSeg) {
	e, ok := t.c.rowEntryByID(sg.id)
	if !ok {
		return
	}
	if e.hasMsg && !isReplyAuthor(e.msg.Author) {
		switch e.msg.Author {
		case authorUser:
			t.buildUserBubble(e.msg)
		case authorSystem:
			t.buildNotice(e.msg)
		}
		return
	}
	t.buildReplySeg(sg.id)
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
	c, key := t.c, t.msgKey(m.Seq)
	editing := func() bool { return c.editSeq.Get() == m.Seq }
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Justify(s.End), s.Dynamic(func() s.Attr {
		padLeft := float32(64)
		if editing() {
			padLeft = 0
		}
		return s.Padding(c.msgTopGap(m.Seq), 0, 0, padLeft)
	})).Children(func() {
		ui.DynamicOn(editing, func(isEditing bool) {
			if isEditing {
				t.buildInlineEditor(m)
				return
			}
			hovered, copied := ui.NewSignal(false), ui.NewSignal(false)
			// 悬停命中收敛在紧贴气泡/附件与操作行的内层列上，避免左侧空白区误触发时间与复制按钮。
			content := ui.Column().Key(key+"-col").Style(s.MinWidth(0), s.Align(s.End), s.GapY(6))
			content.OnHover(hovered.Set).Children(func() {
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
				if strings.TrimSpace(m.Text) == "" && len(m.Attachments) == 0 {
					return
				}
				isLast := func() bool { return c.readIsLastUser(m.Seq) }
				running := c.readRunning
				action.ActionRow(action.ActionRowSpec{
					Key: key + "-acts", Gap: action.ActionRowUserGap, Hovered: hovered.Get,
					FocusTarget: content, Copied: copied, Reduced: theme.ReducedOf(r),
					Children: func() {
						if clk := formatClock(m.At); clk != "" {
							ui.Text(clk).Style(
								s.FontSize(12), s.FontFeatures("tnum"),
								s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
							)
						}
						buildTimelineCopyButton(key+"-copy", func() string { return userCopyPayload(m) }, copied)
						action.IconButton(action.IconSpec{
							Key:      key + "-edit",
							Icon:     icons.Pencil,
							Label:    locales.BotsEditAgain,
							Size:     action.ActionRowButtonSize,
							IconSize: action.ActionRowIconSize,
							Radius:   theme.Peek().RBtn,
							Disabled: func() bool { return running() || !isLast() },
							Tooltip: func() string {
								if running() {
									return locales.ChatEditDisabledRunning()
								}
								if !isLast() {
									return locales.ChatEditDisabledNotLast()
								}
								return locales.BotsEditAgain()
							},
							OnClick: func() { t.p.ws.beginEdit(c, m) },
						})
					},
				})
			})
		})
	})
}

func (t *timeline) msgKey(seq int64) string {
	return "bots-msg-" + t.c.gid + "-" + itoa(seq)
}

// buildReplySeg 用统一行身份渲染拍档回复段（从等待、回复中、进度先到直到正式消息全程复用同一段与头部节点）。
func (t *timeline) buildReplySeg(segID uint64) {
	r := theme.Reader()
	ws, c, deps := t.p.ws, t.c, t.p.deps
	head, ok := c.rowEntryByID(segID)
	if !ok {
		return
	}
	headKey := head.key
	segKey := headKey + "-seg"
	hovered := ui.NewSignal(false)
	readHead := func() *rowEntry {
		_ = c.rev.Get()
		if cur, exists := c.rowEntryByID(segID); exists {
			return cur
		}
		return head
	}
	isWaiting := ui.NewMemo(func() bool {
		return c.isDisplayWaiting(segID, deps)
	})
	sid := ui.NewMemo(func() string {
		_ = c.rev.Get()
		return c.rowSessionID(segID)
	})
	live := func() memberLive { return deps.live(sid.Get()) }
	bot := func() botRecord { return ws.readRecord(readHead().author) }
	name := func() string {
		if n := bot().Name; n != "" {
			return n
		}
		return locales.BotsFormerMember()
	}
	itemIDs := ui.NewMemoFunc(func() []uint64 {
		_ = c.rev.Get()
		if sg, _, exists := c.segByID(segID); exists {
			return sg.items
		}
		return nil
	}, slices.Equal)
	hasTailLiveText := func() bool {
		items := itemIDs.Get()
		if len(items) == 0 {
			return false
		}
		lastID := items[len(items)-1]
		e, exists := c.rowEntryByID(lastID)
		if !exists || e.doneInDisplay() || c.isDisplayWaiting(lastID, deps) {
			return false
		}
		if e.hasMsg {
			return e.settled != nil && !e.settled.Get()
		}
		return deps.live(c.rowSessionID(lastID)).Text != "" || e.lastText != ""
	}
	renderBody := func() ui.Element {
		row := ui.Row().Key(segKey).Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Start), s.Dynamic(func() s.Attr {
			return s.Padding(c.segTopGap(segID), 0, 0, 0)
		}))
		row.OnHover(hovered.Set).Children(func() {
			ui.Box().Style(s.Width(replyAvatarSize), s.NoShrink(true)).Children(func() {
				buildAvatar(headKey+"-av", deps, func() string { return bot().Avatar }, replyAvatarSize)
			})
			ui.Column().Key(segKey+"-body").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Key(headKey+"-head").Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center), s.MinHeight(22), s.Dynamic(func() s.Attr {
					if isWaiting.Get() {
						return s.Margin(0)
					}
					return s.Margin(0, 0, theme.Space4, 0)
				})).Children(func() {
					ui.Text(name).Style(
						s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
					)
					ui.Show(func() bool { return readHead().hasMsg && readHead().project != "" }, func() {
						ui.Text(func() string { return "· " + ws.projectName(c.gid, readHead().project) }).Key(headKey+"-project").Style(
							s.FontSize(theme.FontLabel), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
						)
					})
					ui.Show(func() bool {
						b := readHead().by
						return b != "" && b != authorUser
					}, func() {
						ui.Text(func() string { return locales.BotsRelayFrom(ws.botName(readHead().by)) }).Style(
							s.FontSize(theme.FontLabel), s.SingleLine(true),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
						)
					})
					ui.DynamicOn(func() string {
						cur := readHead()
						if isWaiting.Get() {
							return "wait"
						}
						if cur.hasMsg && c.activeSpeakerID(deps) != segID {
							return "msg"
						}
						if live().AwaitingApproval {
							return "approve"
						}
						return "run"
					}, func(mode string) {
						switch mode {
						case "msg":
							ui.Text(func() string { return formatClock(readHead().msg.At) }).Style(
								s.FontSize(theme.FontLabel), s.SingleLine(true), s.FontFeatures("tnum"),
								s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
							)
						case "approve":
							action.Button(action.ButtonSpec{
								Key: headKey + "-approve", Label: locales.BotsStatusAwaiting, Tone: action.ToneSoft, Size: action.SizeXS,
								OnClick: func() { c.want.Set(requestFocus{SessionID: sid.Peek(), Seq: c.want.Peek().Seq + 1}) },
							})
						default:
							buildTurnStatus(headKey, isWaiting.Get, func() string {
								if a := live().Activity; a != "" {
									return a
								}
								return locales.BotsJobRunning()
							})
						}
					})
				})
				ui.Column().Key(segKey+"-items").Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
					return s.Gap(t.replyParaGap())
				})).Children(func() {
					ui.For(itemIDs, func(id uint64) uint64 { return id }, func(id uint64) {
						t.buildUnifiedItem(id, id == segID)
					})
				})
				ui.DynamicOn(func() uint8 {
					if c.segCopyText(segID) != "" && !c.segHasPendingItem(segID, deps) {
						return 1
					}
					if hasTailLiveText() {
						return 2
					}
					return 0
				}, func(mode uint8) {
					switch mode {
					case 1:
						ui.Box().Style(s.Margin(theme.Space4, 0, 0, 0)).Children(func() {
							t.buildReplyActions(
								segKey,
								func() string { return c.segCopyText(segID) },
								row,
								hovered.Get,
								theme.ReducedOf(r),
							)
						})
					case 2:
						ui.Box().Style(s.Margin(theme.Space4, 0, 0, 0), s.Height(action.ActionRowHeight))
					}
				})
			})
		})
		return row
	}
	if !head.liveAtMount || (head.hasMsg && head.doneInDisplay()) {
		renderBody()
		return
	}
	animateEnter := !head.entered && !head.hasMsg
	head.entered = true
	reduced := theme.ReducedOf(r)
	display.RevealEntrance(segKey+"-enter", animateEnter, ui.Untrack(reduced), func() {
		display.GrowingReply(display.GrowingReplySpec{
			Key:           segKey + "-grow",
			Live:          func() bool { return c.segGrowingLive(segID, deps) },
			Follow:        t.follow.Get,
			Reduced:       reduced,
			ClipOverflow:  true,
			WatchWhenIdle: true,
			Body:          renderBody,
		})
	})
}

func (t *timeline) buildReplyActions(
	key string,
	textFn func() string,
	focusTarget ui.Element,
	hovered func() bool,
	reduced func() bool,
) {
	copied := ui.NewSignal(false)
	action.ActionRow(action.ActionRowSpec{
		Key:         key + "-acts",
		Gap:         action.ActionRowReplyGap,
		OffsetX:     action.ActionRowReplyOffsetX,
		Hovered:     hovered,
		FocusTarget: focusTarget,
		Copied:      copied,
		Reduced:     reduced,
		Children: func() {
			buildTimelineCopyButton(key+"-copy", textFn, copied)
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
