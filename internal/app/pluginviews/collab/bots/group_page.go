// group_page.go 渲染选中群组的主区：顶栏（叠放头像、名称、人数、配置）、时间线底部的发言/排队行，
// 下方是消息与输入框；也托管删除群组的确认弹窗与叠放头像。
package bots

import (
	"encoding/json"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	pileHeaderSize      = 24
	groupMembersMinRowW = 190
)

// buildGroup 渲染选中群组：正文是消息流和输入框；配置在弹窗里，关掉弹窗就回到对话。
func (p *pageCtrl) buildGroup(id string) {
	ws := p.ws
	c := ws.conv(id)
	if cur := ui.Current(); cur != nil {
		cur.Post(func() {
			if !p.disposed {
				ws.refreshConv(c)
			}
		})
	}
	if !p.deps.HostedHeader {
		p.buildGroupHeader(id, false)
	}
	ui.Column().Key("bots-group-chat-"+id).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MinWidth(0), p.tabReveal.OpacityAttr()).Children(func() {
		newTimeline(p, c).build()
		newComposer(p, c).build()
	})
	ui.Show(func() bool { return ws.tab.Get() == tabConfig }, func() {
		name := func() string { return ws.readGroup(id).Name }
		p.buildConfigDialog("bots-gcfg-dialog-"+id, groupConfigMaxH, name, func() { newGroupConfig(p, id).build() })
	})
}

func (p *pageCtrl) buildGroupHeader(id string, hosted bool) {
	ws := p.ws
	group := func() groupRecord { return ws.readGroup(id) }
	ring := func(cur theme.Palette) s.Color { return cur.WindowBg }
	rowStyle := []s.Attr{s.Gap(6), s.Align(s.Center), s.MinWidth(0), s.Overflow(s.Clip)}
	if hosted {
		ring = func(cur theme.Palette) s.Color { return cur.WindowOuterColor(false) }
		rowStyle = append(rowStyle, s.Grow(1), s.Height(s.Fill))
	} else {
		rowStyle = append(rowStyle, s.Width(s.Fill), s.Height(headerHeight), s.Padding(0, theme.Space16), s.NoShrink(true))
	}
	row := ui.Row().Key("bots-ghdr-" + id).Style(rowStyle...)
	rowSz := row.Size()
	if hosted {
		row.DragWindow()
	}
	row.Children(func() {
		buildAvatarPile("bots-ghdr-pile-"+id, p.deps, func() []string { return pileKeys(ws, group()) }, pileHeaderSize, ring)
		ui.Text(func() string { return group().Name }).Style(
			s.FontSize(p.deps.fontSize), s.FontWeight(theme.WeightRegular), s.Shrink(1), s.MinWidth(0), s.SingleLine(true),
			s.TextColor(s.Palette.Text),
		)
		ui.Show(func() bool {
			w := rowSz.Get().Width
			return w == 0 || w >= groupMembersMinRowW
		}, func() {
			ui.Text(func() string { return locales.BotsGroupMembers(len(group().Members)) }).Style(
				s.FontSize(theme.FontLabel), s.SingleLine(true), s.NoShrink(true),
				s.TextColor(s.Palette.TextMuted),
			)
		})
		ui.Spacer().Style(s.MinWidth(4))
		action.IconButton(action.IconSpec{
			Key:        "bots-ghdr-config-" + id,
			Icon:       icons.Settings,
			Label:      locales.BotsTabConfig,
			Tooltip:    locales.BotsTabConfig,
			Size:       28,
			IconSize:   15,
			ShrinkZero: true,
			OnClick:    func() { ws.tab.Set(tabConfig) },
		})
	})
}

// buildGroupDeleteDialog 在 ws.groupDelete 非空时弹出删除群组确认。
func (p *pageCtrl) buildGroupDeleteDialog() {
	ws := p.ws
	deleting := ui.NewSignal(false)
	errText := ui.NewSignal("")
	closeDialog := func() {
		if !deleting.Peek() {
			errText.Set("")
			ws.groupDelete.Set("")
		}
	}
	ui.DynamicOn(func() deleteKey {
		return deleteKey{id: ws.groupDelete.Get(), deleting: deleting.Get()}
	}, func(k deleteKey) {
		g, ok := ws.groupByID(k.id)
		if k.id == "" || !ok {
			return
		}
		groupName := g.Name
		titleFn := func() string { return locales.BotsGroupDeleteTitle(groupName) }
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			DialogKey:       "bots-gdelete-confirm",
			Label:           titleFn,
			Icon:            icons.Trash2,
			Title:           titleFn,
			Detail:          locales.BotsGroupDeleteDetail,
			CancelKey:       "bots-gdelete-cancel",
			CancelLabel:     locales.CommonCancel,
			CancelDisabled:  k.deleting,
			ConfirmKey:      "bots-gdelete-ok",
			ConfirmLabel:    locales.CommonDelete,
			ConfirmTone:     overlay.DialogToneDanger,
			ConfirmDisabled: k.deleting,
			Body: func() {
				ui.Show(func() bool { return errText.Get() != "" }, func() {
					ui.Text(errText).Style(
						s.FontSize(theme.FontCaption),
						s.TextColor(s.Palette.Danger),
					)
				})
			},
			OnCancel: closeDialog,
			OnConfirm: func() {
				if deleting.Peek() || p.disposed {
					return
				}
				deleting.Set(true)
				errText.Set("")
				id := g.ID
				callRPC(p.view, rpcGroupDelete, idArgs{ID: id}, func(_ json.RawMessage, err error) {
					if p.disposed {
						return
					}
					deleting.Set(false)
					if err != nil {
						errText.Set(locales.BotsDeleteFailed(err.Error()))
						return
					}
					ws.groupDelete.Set("")
					ws.removeGroup(id)
				})
			},
		})
	})
}

// pileKeys 返回群里前三位成员的头像键。
func pileKeys(ws *botsWorkspace, g groupRecord) []string {
	keys := make([]string, 0, 3)
	for _, b := range ws.groupBots(g) {
		if len(keys) == 3 {
			break
		}
		keys = append(keys, b.Avatar)
	}
	return keys
}

// buildAvatarPile 在 size×size 的方块里叠放 1–3 个头像：两个时对角，三个时品字；每个头像带一圈底色描边。
func buildAvatarPile(key string, deps hostKit, keys func() []string, size float32, ring func(theme.Palette) s.Color) {
	r := theme.Reader()
	ui.Box().Key(key).Style(s.Width(size), s.Height(size), s.NoShrink(true)).Children(func() {
		ui.DynamicOn(func() int { return min(len(keys()), 3) }, func(n int) {
			slots := pileSlots(n, size)
			for i, sl := range slots {
				idx := i
				ui.Box().Key(key+"-"+string(rune('a'+i))).Style(
					s.Position(s.Absolute), s.Left(sl.x), s.Top(sl.y), s.Width(sl.d), s.Height(sl.d),
					s.Padding(sl.ring), s.Radius(sl.d/2),
					s.Background(theme.ColorOf(r, ring)),
				).Children(func() {
					buildAvatar(key+"-av-"+string(rune('a'+idx)), deps, func() string {
						if k := keys(); idx < len(k) {
							return k[idx]
						}
						return ""
					}, sl.d-2*sl.ring)
				})
			}
		})
	})
}

type pileSlot struct{ x, y, d, ring float32 }

func pileSlots(n int, size float32) []pileSlot {
	switch n {
	case 0:
		return nil
	case 1:
		return []pileSlot{{0, 0, size, 0}}
	case 2:
		d := size * 0.7
		return []pileSlot{{0, 0, d, 1.5}, {size - d, size - d, d, 1.5}}
	}
	d := size * 0.6
	return []pileSlot{{(size - d) / 2, 0, d, 1.5}, {0, size - d, d, 1.5}, {size - d, size - d, d, 1.5}}
}

type unmountedItemRef struct {
	id       uint64
	mountGen uint64
}

// bindSegOffscreenCleanup 为回复段注册离屏清理回调（涵盖静态段首后追加的同作者流式续条）。
// 卸载时仅记录流式项及其挂载代际，延迟回调中跳过已重新挂载的项，防止快速滚离再滚回误放行正在可见输出的流式项。
func (t *timeline) bindSegOffscreenCleanup(itemIDs *ui.Memo[[]uint64]) {
	ctx := ui.Current()
	if ctx == nil {
		return
	}
	c := t.c
	ui.OnCleanup(func() {
		if t.p.disposed {
			return
		}
		var refs []unmountedItemRef
		for _, id := range itemIDs.Peek() {
			if e, ok := c.rowEntryByID(id); ok && e.liveAtMount {
				refs = append(refs, unmountedItemRef{id: id, mountGen: e.mountGen})
			}
		}
		if len(refs) == 0 {
			return
		}
		ctx.Post(func() {
			if t.p.disposed || t.follow.Peek() {
				return
			}
			var stale []uint64
			for _, ref := range refs {
				e, ok := c.rowEntryByID(ref.id)
				if ok && e.liveAtMount && e.mountCount == 0 && e.mountGen == ref.mountGen {
					stale = append(stale, ref.id)
				}
			}
			if len(stale) > 0 {
				c.releaseUnmountedItems(stale)
			}
		})
	})
}

// buildUnifiedItem 渲染段内单条回复项（工具卡、单一 Markdown 正文节点与失败/停止说明）。
// 从等待、回复中、进度先到直到正式消息均沿用同一 key 与 MarkdownSpec，切换帧不销毁重建。
func (t *timeline) buildUnifiedItem(itemID uint64, isHead bool) {
	c, deps := t.c, t.p.deps
	entry, ok := c.rowEntryByID(itemID)
	if !ok {
		return
	}
	// 追踪每条回复项的实时挂载计数与代际，供离屏延迟清理确认该项未在帧间重挂。
	entry.mountCount++
	entry.mountGen++
	ui.OnCleanup(func() {
		if entry.mountCount > 0 {
			entry.mountCount--
		}
	})
	key := entry.key
	liveAtMount := entry.liveAtMount
	reduced := theme.ReducedOf(theme.Reader())
	// 已落定且放完追平的条目仅在会话 ID 尚未补齐时订阅 c.rev，拿到后缓存以消除 200 条重复查表。
	entryFinalized := func() bool { return entry.hasMsg && entry.doneInDisplay() }
	cachedSid := ""
	knownSid := func() string {
		if cachedSid != "" {
			return cachedSid
		}
		if s := c.rowSessionID(itemID); s != "" {
			cachedSid = s
			return s
		}
		return ""
	}
	readEntry := func() *rowEntry {
		if entryFinalized() && cachedSid != "" {
			return entry
		}
		_ = c.rev.Get()
		if cur, exists := c.rowEntryByID(itemID); exists {
			return cur
		}
		return entry
	}
	sid := ui.NewMemo(func() string {
		if s := knownSid(); entryFinalized() && s != "" {
			return s
		}
		_ = c.rev.Get()
		return knownSid()
	})
	startedAt := ui.NewMemo(func() int64 {
		return readEntry().startedAt
	})
	isWaiting := ui.NewMemo(func() bool {
		if entryFinalized() {
			return false
		}
		return c.isDisplayWaiting(itemID, deps)
	})
	live := func() memberLive { return deps.live(sid.Get()) }
	if liveAtMount {
		ui.Watch(isWaiting.Get, func(waiting, _ bool) {
			cur := ui.Untrack(readEntry)
			if waiting {
				cur.waitedInQueue = true
				return
			}
			cur.displayStarted = true
			if cur.hasMsg && !cur.seenStream && cur.primed != nil && !cur.primed.Peek() {
				if ui.Untrack(reduced) {
					cur.primed.Set(true)
				} else {
					// 后台已抢跑写完、画面刚轮到从头放字时，先锁住 settled=false 防止误判放完提前变时间和放行下一位。
					if cur.settled != nil && cur.settled.Peek() {
						cur.settled.Set(false)
					}
					if ctx := ui.Current(); ctx != nil {
						ctx.Post(func() { cur.primed.Set(true) })
					}
				}
			}
		})
		// 已轮到显示、正文却在界面看到流式之前就整条到达时，也要放行从头放字，否则会一直停在「回复中」并挡住下一位。
		ui.Watch(func() bool { return readEntry().hasMsg }, func(hasMsg, _ bool) {
			cur := ui.Untrack(readEntry)
			if !hasMsg || !cur.displayStarted || cur.seenStream || cur.primed == nil || cur.primed.Peek() {
				return
			}
			if ctx := ui.Current(); ctx != nil {
				ctx.Post(func() { cur.primed.Set(true) })
			}
		})
		if entry.settled != nil {
			ui.Watch(entry.settled.Get, func(settled, prev bool) {
				if settled && !prev && (entry.heightSettled == nil || entry.heightSettled.Peek()) {
					c.invalidateSegs()
				}
			})
		}
	}
	shownAny := ui.NewSignal(false)
	var mdWrap ui.Element
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		// 非段首（同人续条）轮到自己且正文尚未画出首行时保持淡色「回复中/当前动作」，出首字后收起且依赖外层高水位保证总高不降。
		if !isHead && liveAtMount {
			ui.DynamicOn(func() string {
				if entryFinalized() || isWaiting.Get() {
					return ""
				}
				cur := readEntry()
				if !cur.hasMsg && live().AwaitingApproval {
					return "approve"
				}
				if shownAny.Get() {
					return ""
				}
				if !cur.hasMsg || (cur.msg.Status == "" && strings.TrimSpace(cur.msg.Text) != "") {
					return "run"
				}
				return ""
			}, func(mode string) {
				switch mode {
				case "approve":
					action.Button(action.ButtonSpec{
						Key: key + "-approve", Label: locales.BotsStatusAwaiting, Tone: action.ToneSoft, Size: action.SizeXS,
						OnClick: func() { c.want.Set(requestFocus{SessionID: sid.Peek(), Seq: c.want.Peek().Seq + 1}) },
					})
				case "run":
					ui.Row().Key(key+"-sub-status").Style(s.Width(s.Fill), s.MinHeight(22), s.Align(s.Center)).Children(func() {
						buildTurnStatus(key+"-sub", func() bool { return false }, func() string {
							if a := live().Activity; a != "" {
								return a
							}
							return locales.BotsJobRunning()
						})
					})
				}
			})
		}
		// 工具卡仅在会话或起始时间变化时重建；排队未上台时不提前挂载，切换正式消息那一帧保持 key 不变。
		if tools := deps.TurnTools; tools != nil {
			ui.DynamicOn(func() string {
				cur := readEntry()
				if isWaiting.Get() {
					return ""
				}
				id, at := sid.Get(), startedAt.Get()
				if id == "" || at <= 0 {
					return ""
				}
				if cur.hasMsg && (!cur.liveAtMount || cur.nextRoundStarted) && cur.msg.At > 0 {
					return id + ":" + itoa(at) + ":" + itoa(cur.msg.At)
				}
				return id + ":" + itoa(at)
			}, func(tok string) {
				if tok == "" {
					return
				}
				cur := ui.Untrack(readEntry)
				to := int64(0)
				if cur.hasMsg && (!cur.liveAtMount || cur.nextRoundStarted) {
					to = cur.msg.At
				}
				tools(key+"-tools", sid.Peek(), startedAt.Peek(), to)
			})
		}
		if !liveAtMount && entry.hasMsg {
			if entry.msg.Text != "" {
				deps.markdown(pluginsurface.MarkdownSpec{
					Key: key + "-md", SessionID: ui.Untrack(sid.Get), Text: entry.msg.Text,
				})
			}
		} else {
			streamText := func() string {
				if entryFinalized() {
					return entry.msg.Text
				}
				cur := readEntry()
				if isWaiting.Get() {
					return ""
				}
				if cur.hasMsg {
					return cur.msg.Text
				}
				if txt := cur.liveText(live()); txt != "" {
					cur.seenStream = true
					cur.lastText = txt
					return txt
				}
				return cur.lastText
			}
			streamDone := func() bool {
				if entryFinalized() {
					return true
				}
				cur := readEntry()
				if isWaiting.Get() {
					return false
				}
				if cur.hasMsg {
					if !cur.seenStream && cur.primed != nil && !cur.primed.Get() && !ui.Untrack(reduced) {
						return false
					}
					return true
				}
				// 消息还在路上就不算放完，否则消息一到就会整段直接蹦出来；停止或失败时可能不再有消息，照常收尾。
				return cur.hasJob && (cur.job.State == jobStopped || cur.job.State == jobFailed)
			}
			mdWrap = ui.Column().Key(key + "-mdw").Style(s.Width(s.Fill)).Children(func() {
				ui.DynamicOn(func() bool {
					cur := readEntry()
					return sid.Get() != "" || (cur.hasMsg && cur.msg.Text != "")
				}, func(ready bool) {
					if !ready {
						return
					}
					cur := ui.Untrack(readEntry)
					if cur.hasMsg && cur.msg.Text == "" && cur.lastText == "" {
						return
					}
					deps.markdown(pluginsurface.MarkdownSpec{
						Key: key + "-md", SessionID: ui.Untrack(sid.Get),
						Stream: streamText, Done: streamDone, Settled: cur.settled,
					})
				})
			})
			if !isHead {
				hasSourceText := func() bool {
					cur := readEntry()
					if cur.hasMsg {
						return cur.primed == nil || cur.primed.Get()
					}
					return cur.liveText(live()) != "" || cur.lastText != ""
				}
				ui.Show(func() bool { return !entryFinalized() && !isWaiting.Get() && !shownAny.Get() && hasSourceText() }, func() {
					ui.AfterFrame(func() {
						if mdWrap.Valid() && mdWrap.LayoutBounds().H > 0 {
							shownAny.Set(true)
						}
					})
				})
			}
		}
		ui.DynamicOn(func() int64 {
			if cur := readEntry(); cur.hasMsg && cur.msg.Status != "" && !isWaiting.Get() {
				return cur.msg.Seq
			}
			return 0
		}, func(seq int64) {
			if seq == 0 {
				return
			}
			if cur := ui.Untrack(readEntry); cur.hasMsg {
				t.buildStatusNote(key, cur.msg)
			}
		})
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

func (t *timeline) buildQueued(names func() string) {
	r := theme.Reader()
	ui.Text(func() string { return locales.BotsQueued(names()) }).Key("bots-tl-queued-"+t.c.gid).Style(
		s.FontSize(theme.FontCaption), s.Padding(groupGap, 0, 0, replyAvatarSize+theme.Space10),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
	)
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
	action.CopyButton(action.CopySpec{
		Key:      key,
		Label:    locales.CommonCopy,
		Tooltip:  locales.CommonCopy,
		Text:     textFn,
		Copied:   copied,
		Size:     action.ActionRowButtonSize,
		IconSize: action.ActionRowIconSize,
		Radius:   theme.Peek().RBtn,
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
				ui.Icon(icons.CircleAlert).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Danger), s.NoShrink(true))
				ui.Text(failText(m)).Selectable().Style(
					s.FontSize(13.5), s.LineHeight(1.45), s.Grow(1), s.MinWidth(0),
					s.TextColor(s.Palette.Text),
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
				ui.Text(retryErr).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger))
			})
		})
	})
}
