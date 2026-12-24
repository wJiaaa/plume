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
	mergeQueued := func() string {
		_ = c.rev.Get()
		return c.mergeQueuedNames(ws)
	}
	empty := func() bool {
		_ = c.rev.Get()
		return c.loaded && len(c.msgs) == 0 && len(segs.Get()) == 0
	}
	anc := c.ensureAnchor()
	var listEl *ui.ListElement[string, string]
	// 外面包一层给边缘渐隐和「回到底部」浮钮做绝对定位参照，尺寸与滚动容器一致且不盖住顶栏。
	ui.Column().Key("bots-tl-frame-"+c.gid).Style(s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinHeight(0)).Children(func() {
		listWrap := ui.Column().Key("bots-tl-wrap-"+c.gid).Style(s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinHeight(0), s.Overflow(s.Clip))
		listWrap.Children(func() {
			listEl = ui.List(func() []string { return timelineSingleItem }, func(k string) string { return k }, func(_ string, _ ui.ListRow) {
				ui.Column().Key("bots-tl-outer-"+c.gid).Style(
					s.Width(s.Fill), s.Align(s.Center), s.Padding(layout.TurnAnchorTopPadding, theme.Space24, composerGap, theme.Space24),
				).Children(func() {
					ui.Column().Key("bots-tl-col-"+c.gid).Style(
						s.Width(s.Fill), s.MaxWidth(timelineMaxWidth),
						s.MinHeight(func() s.Length { return s.Px(anc.minHeight.Get()) }),
					).Children(func() {
						contentEl := ui.Column().Key("bots-tl-content-" + c.gid).Style(s.Width(s.Fill))
						anc.bindContent(contentEl)
						contentEl.Children(func() {
							ui.Show(empty, t.buildEmpty)
							ui.For(segs, func(sg timelineSeg) uint64 { return sg.id }, t.buildTimelineSeg)
							ui.Show(func() bool { return mergeQueued() != "" }, func() { t.buildQueued(mergeQueued) })
						})
						contentSz := contentEl.Size()
						ui.Watch(func() float32 { return contentSz.Get().Height }, func(_, _ float32) {
							if ctx := ui.Current(); ctx != nil {
								anc.syncGlide(ctx.Now())
							}
						})
					})
				})
			}).Overscan(1).FollowEnd()
			listEl.Key("bots-tl-"+c.gid).TrackScroll(t.scroll).Scrollbars(false).Style(
				s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinHeight(0),
			)
			// 仅在列表高度变化时重算锚定留白，避免静止期间空转轮询。
			listSz := listEl.Size()
			ui.Watch(func() float32 { return listSz.Get().Height }, func(_, _ float32) {
				if ctx := ui.Current(); ctx != nil {
					anc.syncGlide(ctx.Now())
				}
			})
		})
		anc.bind(ui.Current(), listEl, t.scroll, t.follow)
		ui.OnCleanup(func() { anc.unbind(listEl) })
		layout.AttachNativeListPhysics("bots-tl-"+c.gid, listWrap, listEl.Element, t.scroll, layout.NativeScrollOptions{
			ShowBarOnHover: true,
			OnScrollEvent:  func(ev ui.ScrollEvent) { anc.onUserScroll(ev.DY) },
			OnUserDrag:     anc.freezeByUser,
		})
		// 跟随底部期间始终视为停在底端，避免新行入场或流式追高帧间 MaxY 领先导致底部渐隐闪现蒙住头像。
		layout.BuildScrollEdgeFades(layout.ScrollEdgeFadeSpec{
			Key:            "bots-tl-" + c.gid,
			ScrollOffset:   t.scroll.Y,
			ContentBelow:   func() float32 { return max(0, t.scroll.MaxY()-t.scroll.Y()) },
			AtEnd:          func() bool { return t.follow.Get() || t.scroll.MaxY()-t.scroll.Y() <= 1 },
			SuppressBottom: anc.isGlidingOrPending,
			BottomMode:     func() layout.BottomEdgeFadeMode { return layout.BottomEdgeFadeDeep },
		})
		if back := t.p.deps.BackToBottom; back != nil {
			back(pluginsurface.BackToBottomSpec{
				Key: "bots-tl-bottom-" + c.gid, Scroll: t.scroll, Unread: t.unread.Get,
				OnReturn: func() {
					anc.clear()
					t.returning = true
					t.follow.Set(true)
					t.unread.Set(false)
				},
			})
		}
	})
	t.watchFollow(seqs, anc)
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
	c, key, anc := t.c, t.msgKey(m.Seq), t.c.ensureAnchor()
	editing := func() bool { return c.editSeq.Get() == m.Seq }
	renderRow := func() {
		row := ui.Row().Key(key).Style(s.Width(s.Fill), s.Justify(s.End), s.Dynamic(func() s.Attr {
			padLeft := float32(64)
			if editing() {
				padLeft = 0
			}
			return s.Padding(c.msgTopGap(m.Seq), 0, 0, padLeft)
		}))
		anc.bindUserRow(m.Seq, row)
		anc.applyBubbleArrive(row, m.Seq, ui.Untrack(theme.ReducedOf(r)))
		row.Children(func() {
			mountUserBubbleHeightWrap(key, editing, theme.ReducedOf(r), func() {
				ui.DynamicOn(editing, func(isEditing bool) {
					if isEditing {
						anc.bindEditRow(m.Seq, row)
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
		})
	}
	if anc.isLiveInsert(m.Seq) && !ui.Untrack(theme.ReducedOf(r)) {
		display.RevealEntrance(key+"-ins", true, false, renderRow)
		return
	}
	renderRow()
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
	headFinalized := func() bool { return head.hasMsg && head.doneInDisplay() }
	cachedHeadSid := ""
	knownHeadSid := func() string {
		if cachedHeadSid != "" {
			return cachedHeadSid
		}
		if s := c.rowSessionID(segID); s != "" {
			cachedHeadSid = s
			return s
		}
		return ""
	}
	readHead := func() *rowEntry {
		if headFinalized() && cachedHeadSid != "" {
			return head
		}
		_ = c.rev.Get()
		if cur, exists := c.rowEntryByID(segID); exists {
			return cur
		}
		return head
	}
	isWaiting := ui.NewMemo(func() bool {
		if headFinalized() {
			return false
		}
		return c.isDisplayWaiting(segID, deps)
	})
	sid := ui.NewMemo(func() string {
		if s := knownHeadSid(); headFinalized() && s != "" {
			return s
		}
		_ = c.rev.Get()
		return knownHeadSid()
	})
	pile := ui.NewMemoFunc(func() []replyJob {
		return c.pileJobsForSeg(segID)
	}, func(a, b []replyJob) bool {
		return slices.EqualFunc(a, b, func(x, y replyJob) bool { return x.ID == y.ID && x.BotID == y.BotID })
	})
	live := func() memberLive { return deps.live(sid.Get()) }
	bot := func() botRecord { return ws.readRecord(readHead().author) }
	name := func() string {
		if list := pile.Get(); len(list) >= 2 {
			return waitingNames(ws, list)
		}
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
	segTailFinalized := func() bool {
		items := itemIDs.Get()
		if len(items) == 0 {
			return false
		}
		e, exists := c.rowEntryByID(items[len(items)-1])
		return exists && e.hasMsg && e.doneInDisplay()
	}
	segCopyStatic := func() string {
		var parts []string
		for _, id := range itemIDs.Peek() {
			if e, exists := c.rowEntryByID(id); exists && e.hasMsg && strings.TrimSpace(e.msg.Text) != "" {
				parts = append(parts, e.msg.Text)
			}
		}
		return strings.Join(parts, "\n\n")
	}
	hasTailLiveText := func() bool {
		if segTailFinalized() {
			return false
		}
		for _, id := range itemIDs.Get() {
			e, exists := c.rowEntryByID(id)
			if !exists || e.doneInDisplay() || c.isDisplayWaiting(id, deps) {
				continue
			}
			if e.hasMsg {
				if (e.settled != nil && !e.settled.Get()) || (e.heightSettled != nil && !e.heightSettled.Get()) {
					return true
				}
				continue
			}
			if e.liveText(deps.live(c.rowSessionID(id))) != "" || e.lastText != "" {
				return true
			}
		}
		return false
	}
	renderBody := func() ui.Element {
		row := ui.Row().Key(segKey).Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Start), s.Dynamic(func() s.Attr {
			return s.Padding(c.segTopGap(segID), 0, 0, 0)
		}))
		row.OnHover(hovered.Set).Children(func() {
			ui.Box().Style(s.Width(replyAvatarSize), s.NoShrink(true)).Children(func() {
				ui.DynamicOn(func() bool { return len(pile.Get()) >= 2 }, func(isPile bool) {
					if isPile {
						keys := func() []string {
							list := pile.Get()
							out := make([]string, 0, len(list))
							for _, j := range list {
								if av := ws.readRecord(j.BotID).Avatar; av != "" {
									out = append(out, av)
								}
							}
							return out
						}
						buildAvatarPileWithCount(headKey+"-pile-av", deps, keys, replyAvatarSize,
							func(cur theme.Palette) s.Color { return cur.Shell })
						return
					}
					buildAvatar(headKey+"-av", deps, func() string { return bot().Avatar }, replyAvatarSize)
				})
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
						if headFinalized() {
							return "msg"
						}
						cur := readHead()
						// 正在阻塞等待用户审批的成员必须透出「等你确认」，不能被并发排队显示成「等着接话」。
						if !cur.hasMsg && live().AwaitingApproval {
							return "approve"
						}
						if isWaiting.Get() {
							return "wait"
						}
						if cur.hasMsg && c.activeSpeakerID(deps) != segID {
							return "msg"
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
					if segTailFinalized() {
						if segCopyStatic() != "" {
							return 1
						}
						return 0
					}
					if c.segCopyText(segID, deps) != "" && !c.segHasPendingItem(segID, deps) {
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
								func() string { return c.segCopyText(segID, deps) },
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
	animateEnter := !head.entered && (!head.hasMsg || head.waitedInQueue)
	head.entered = true
	reduced := theme.ReducedOf(r)
	// 新行入场与流式长高统一由单层 GrowingReply(StartFromZero) 接管，避免外层 RevealEntrance 将后续流式增量重复扣入待展开高度。
	hs := display.GrowingReply(display.GrowingReplySpec{
		Key: segKey + "-grow",
		Live: func() bool {
			if segTailFinalized() {
				return false
			}
			return c.segGrowingLive(segID, deps)
		},
		Follow:        t.follow.Get,
		Reduced:       reduced,
		ClipOverflow:  true,
		WatchWhenIdle: true,
		StartFromZero: animateEnter,
		FadeTopOffset: groupGap + 22 + theme.Space4,
		FadeInsetLeft: replyAvatarSize + theme.Space10,
		// 因为流尾集中吐字在 85ms 内可能一次性增加多行高度，所以限制释放层推进上限以平抑群聊跟底单帧位移尖峰。
		MaxReleasePxPerMs: 1.85,
		Body:              renderBody,
	})
	// 不跟随或减少动效时立即视为高度已追平，防止前一段挡住后续成员开口。
	syncHeightSettled := func(ok bool) {
		items := itemIDs.Peek()
		released := false
		for i, id := range items {
			e, exists := c.rowEntryByID(id)
			if !exists || e.heightSettled == nil || e.heightSettled.Peek() == ok {
				continue
			}
			// 前一条已放完且追平后，不再受同段续条长高影响，防止倒回 liveIDs 把续条挤回排队。
			if !ok && i < len(items)-1 && e.hasMsg && e.settled != nil && e.settled.Peek() && e.heightSettled.Peek() {
				continue
			}
			e.heightSettled.Set(ok)
			if ok && e.settled != nil && e.settled.Peek() {
				released = true
			}
		}
		if released {
			c.invalidateSegs()
		}
	}
	readHeightSettled := func() bool {
		if segTailFinalized() {
			return true
		}
		return hs.Get() || !t.follow.Get() || reduced()
	}
	if ctx := ui.Current(); ctx != nil {
		ctx.Post(func() { syncHeightSettled(ui.Untrack(readHeightSettled)) })
	}
	ui.Watch(readHeightSettled, func(ok, _ bool) { syncHeightSettled(ok) })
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

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
