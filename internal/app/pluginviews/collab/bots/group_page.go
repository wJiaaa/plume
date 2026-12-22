// group_page.go 渲染选中群组的主区：顶栏（叠放头像、名称、人数、配置）、时间线底部的发言/排队行，
// 下方是消息与输入框；也托管删除群组的确认弹窗与叠放头像。
package bots

import (
	"encoding/json"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const pileHeaderSize = 32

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
	p.buildGroupHeader(id, c)
	ui.Column().Key("bots-group-chat-"+id).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MinWidth(0), p.tabReveal.OpacityAttr()).Children(func() {
		newTimeline(p, c).build()
		newComposer(p, c).build()
	})
	ui.Show(func() bool { return ws.tab.Get() == tabConfig }, func() {
		name := func() string { return ws.readGroup(id).Name }
		p.buildConfigDialog("bots-gcfg-dialog-"+id, groupConfigMaxH, name, func() { newGroupConfig(p, id).build() })
	})
}

func (p *pageCtrl) buildGroupHeader(id string, c *groupConv) {
	r := theme.Reader()
	ws := p.ws
	group := func() groupRecord { return ws.readGroup(id) }
	ui.Row().Key("bots-ghdr-"+id).Style(
		s.Width(s.Fill), s.Height(headerHeight), s.Padding(0, theme.Space16), s.Gap(theme.Space10),
		s.Align(s.Center), s.NoShrink(true),
	).Children(func() {
		buildAvatarPile("bots-ghdr-pile-"+id, p.deps, func() []string { return pileKeys(ws, group()) }, pileHeaderSize,
			func(cur theme.Palette) s.Color { return cur.WindowBg })
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(func() string { return group().Name }).Style(
				s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
			ui.Text(func() string { return locales.BotsGroupMembers(len(group().Members)) }).Style(
				s.FontSize(theme.FontLabel), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		})
		action.IconButton(action.IconSpec{
			Key:      "bots-ghdr-config-" + id,
			Icon:     icons.Settings,
			Label:    locales.BotsTabConfig,
			Tooltip:  locales.BotsTabConfig,
			Size:     28,
			IconSize: 15,
			OnClick:  func() { ws.tab.Set(tabConfig) },
		})
	})
}

// buildGroupDeleteDialog 在 ws.groupDelete 非空时弹出删除群组确认。
func (p *pageCtrl) buildGroupDeleteDialog() {
	r := theme.Reader()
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
		title := locales.BotsGroupDeleteTitle(g.Name)
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			DialogKey:       "bots-gdelete-confirm",
			Label:           title,
			Icon:            icons.Trash2,
			Title:           title,
			Detail:          locales.BotsGroupDeleteDetail(),
			CancelKey:       "bots-gdelete-cancel",
			CancelLabel:     locales.CommonCancel,
			CancelDisabled:  k.deleting,
			ConfirmKey:      "bots-gdelete-ok",
			ConfirmLabel:    locales.CommonDelete(),
			ConfirmTone:     overlay.DialogToneDanger,
			ConfirmDisabled: k.deleting,
			Body: func() {
				ui.Show(func() bool { return errText.Get() != "" }, func() {
					ui.Text(errText).Style(
						s.FontSize(theme.FontCaption),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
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

// buildTurnRow 渲染正在回复的成员或排在底部唯一「等着接话」的成员；后者轮到发言时原地复用同一节点，头像和名字不动。
func (t *timeline) buildTurnRow(it turnItem) {
	j, r, ws, deps := it.job, theme.Reader(), t.p.ws, t.p.deps
	key := "bots-live-" + t.c.gid + "-" + itoa(j.ID)
	isWaiting := ui.NewMemo(func() bool {
		_ = t.c.rev.Get()
		return t.c.isJobWaiting(j.ID)
	})
	sid := ui.NewMemo(func() string {
		_ = t.c.rev.Get()
		if id := t.c.jobSession(j.ID); id != "" {
			return id
		}
		return j.SessionID
	})
	startedAt := ui.NewMemo(func() int64 {
		_ = t.c.rev.Get()
		if cur, ok := t.c.jobByID(j.ID); ok && cur.StartedAt > 0 {
			return cur.StartedAt
		}
		return j.StartedAt
	})
	live := func() memberLive { return deps.live(sid.Get()) }
	continued := ui.NewMemo(func() bool {
		if isWaiting.Get() {
			return false
		}
		cont, _ := t.c.jobContinuation(j.ID, j.BotID, t.replyParaGap())
		return cont
	})
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Start), s.Dynamic(func() s.Attr {
		if isWaiting.Get() {
			if len(t.c.msgs) == 0 && len(t.c.latestJobs(jobRunning)) == 0 {
				return s.Padding(0)
			}
			return s.Padding(groupGap, 0, 0, 0)
		}
		_, gap := t.c.jobContinuation(j.ID, j.BotID, t.replyParaGap())
		return s.Padding(gap, 0, 0, 0)
	})).Children(func() {
		ui.Box().Style(s.Width(replyAvatarSize), s.NoShrink(true)).Children(func() {
			ui.Show(func() bool { return !continued.Get() }, func() {
				buildAvatar(key+"-av", deps, func() string { return ws.readRecord(j.BotID).Avatar }, replyAvatarSize)
			})
		})
		ui.Column().Key(key+"-body").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center), s.MinHeight(22), s.Dynamic(func() s.Attr {
				if isWaiting.Get() {
					return s.Margin(0)
				}
				return s.Margin(0, 0, theme.Space4, 0)
			})).Children(func() {
				ui.Show(func() bool { return !continued.Get() }, func() {
					ui.Text(func() string { return ws.botName(j.BotID) }).Style(
						s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
					)
				})
				if j.By != "" && j.By != authorUser {
					ui.Show(func() bool { return !continued.Get() }, func() {
						ui.Text(func() string { return locales.BotsRelayFrom(ws.botName(j.By)) }).Style(
							s.FontSize(theme.FontLabel), s.SingleLine(true),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
						)
					})
				}
				ui.Show(func() bool { return !isWaiting.Get() && live().AwaitingApproval }, func() {
					action.Button(action.ButtonSpec{
						Key: key + "-approve", Label: locales.BotsStatusAwaiting, Tone: action.ToneSoft, Size: action.SizeXS,
						OnClick: func() { t.c.want.Set(requestFocus{SessionID: sid.Peek(), Seq: t.c.want.Peek().Seq + 1}) },
					})
				}, func() {
					buildTurnStatus(key, isWaiting.Get, func() string {
						if a := live().Activity; a != "" {
							return a
						}
						return locales.BotsJobRunning()
					})
				})
			})
			ui.Show(func() bool { return !isWaiting.Get() }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
					if tools := deps.TurnTools; tools != nil {
						ui.DynamicOn(func() string {
							if id, at := sid.Get(), startedAt.Get(); id != "" && at > 0 {
								return id + ":" + itoa(at)
							}
							return ""
						}, func(tok string) {
							if tok != "" {
								tools(key+"-tools", sid.Peek(), startedAt.Peek(), 0)
							}
						})
					}
					ui.Show(func() bool { return live().Text != "" }, func() {
						deps.markdown(pluginsurface.MarkdownSpec{
							Key: key + "-md", SessionID: sid.Peek(),
							Stream: func() string { return live().Text }, Done: func() bool { return !live().Running },
						})
					})
				})
				// 已有正文时预留与正式消息操作行等高的占位，说完切换为正式消息时下方排队行不跳动。
				ui.Show(func() bool { return live().Text != "" }, func() {
					ui.Box().Style(s.Margin(theme.Space4, 0, 0, 0), s.Height(action.ActionRowHeight))
				})
			})
		})
	})
}

// buildTurnStatus 在「等着接话」与「回复中 / 当前动作」之间淡入切换；减少动效时直接切换。
func buildTurnStatus(key string, isWaiting func() bool, runningText func() string) {
	r := theme.Reader()
	ui.DynamicOn(isWaiting, func(waiting bool) {
		k, text := key+"-st-run", runningText
		if waiting {
			k, text = key+"-st-wait", locales.BotsWaitingToReply
		}
		el := ui.Text(text).Key(k).Style(
			s.FontSize(theme.FontLabel), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
		)
		if !ui.Untrack(theme.ReducedOf(r)) {
			el.Style(theme.MotionAttr(motion.Spec{
				Transition: ui.Transition{Animation: theme.HoverFadeAnimation(), Opacity: true},
				Enter:      s.Opacity(0),
				HasEnter:   true,
			}))
		}
	})
}

// buildWaitingPile 把 2 位及以上「等着接话」的成员折成底部一行，头像与名字左缘对齐正式气泡。
func (t *timeline) buildWaitingPile(jobs func() []replyJob) {
	r, ws, gid := theme.Reader(), t.p.ws, t.c.gid
	keys := func() []string {
		list := jobs()
		out := make([]string, 0, len(list))
		for _, j := range list {
			if av := ws.readRecord(j.BotID).Avatar; av != "" {
				out = append(out, av)
			}
		}
		return out
	}
	ui.Row().Key("bots-wait-pile-"+gid).Style(
		s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Start), s.Padding(groupGap, 0, 0, 0),
	).Children(func() {
		buildAvatarPileWithCount("bots-wait-av-"+gid, t.p.deps, keys, replyAvatarSize,
			func(cur theme.Palette) s.Color { return cur.WindowBg })
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space8), s.Align(s.Center), s.MinHeight(22)).Children(func() {
			ui.Text(func() string { return waitingNames(ws, jobs()) }).Style(
				s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
			ui.Text(locales.BotsWaitingToReply).Style(
				s.FontSize(theme.FontLabel), s.SingleLine(true), s.NoShrink(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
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
