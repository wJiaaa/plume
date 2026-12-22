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

// turnIdentity 以作者与本轮开始毫秒对齐任务和正式消息（后端写入同一对值，不受重启任务 ID 归零影响）。
type turnIdentity struct {
	author    string
	startedAt int64
}

// jobIdentity 在等待态尚无 startedAt 时标识任务，附带 round 防止重启后小数字 job.ID 撞键。
type jobIdentity struct {
	round int64
	jobID int64
}

// rowEntry 保存单条时间线项从「等着接话 → 回复中 → 进度先到 → 正式消息」不变的身份与状态。
type rowEntry struct {
	id               uint64
	key, author, by  string
	project          string
	startedAt        int64
	lastSid          string
	lastText         string
	job              replyJob
	msg              groupMessage
	hasJob, hasMsg   bool
	waiting, seenRun bool
	liveAtMount      bool
	entered          bool
	nextRoundStarted bool
	displayStarted   bool
	waitedInQueue    bool
	seenStream       bool
	settled          *ui.Signal[bool]
	primed           *ui.Signal[bool]
}

// timelineSeg 是合并连续同人拍档发言后的一整段（用户消息和系统提示各自独立一段）。
type timelineSeg struct {
	id     uint64
	author string
	items  []uint64
}

// timelineRowTable 维护当前群聊内消息与进行中回复的唯一内存行身份表（不持久化、重启重新分配）。
type timelineRowTable struct {
	nextID      uint64
	msgID       map[int64]uint64
	turnID      map[turnIdentity]uint64
	jobID       map[jobIdentity]uint64
	jobStarted  map[jobIdentity]int64
	usedKeys    map[string]bool
	entries     map[uint64]*rowEntry
	cacheValid  bool
	cacheRev    uint64
	cacheLoaded bool
	cacheMsgs   int
	cacheRounds int
	cachedSegs  []timelineSeg
	segIndex    map[uint64]int
	itemOrder   map[uint64]int
	liveIDs     []uint64
}

func (e *rowEntry) doneInDisplay() bool {
	if !e.liveAtMount {
		return true
	}
	if !e.hasMsg {
		return e.hasJob && (e.job.State == jobStopped || e.job.State == jobFailed)
	}
	if e.msg.Status != "" || strings.TrimSpace(e.msg.Text) == "" {
		return true
	}
	return e.settled != nil && e.settled.Peek() && (e.displayStarted || !e.waitedInQueue)
}

func newTimelineRowTable() *timelineRowTable {
	return &timelineRowTable{
		msgID: map[int64]uint64{}, turnID: map[turnIdentity]uint64{},
		jobID: map[jobIdentity]uint64{}, jobStarted: map[jobIdentity]int64{},
		usedKeys: map[string]bool{}, entries: map[uint64]*rowEntry{},
	}
}

func (c *groupConv) ensureRows() *timelineRowTable {
	if c.rows == nil {
		c.rows = newTimelineRowTable()
	}
	return c.rows
}

func (rt *timelineRowTable) allocKey(base string) string {
	if !rt.usedKeys[base] {
		rt.usedKeys[base] = true
		return base
	}
	for i := 1; ; i++ {
		if k := base + "-r" + itoa(int64(i)); !rt.usedKeys[k] {
			rt.usedKeys[k] = true
			return k
		}
	}
}

func (rt *timelineRowTable) bindMsg(gid string, m groupMessage) *rowEntry {
	var id uint64
	if isReplyAuthor(m.Author) && m.StartedAt > 0 {
		id = rt.turnID[turnIdentity{m.Author, m.StartedAt}]
	}
	if id == 0 {
		id = rt.msgID[m.Seq]
	}
	if id == 0 {
		rt.nextID++
		id = rt.nextID
		rt.entries[id] = &rowEntry{id: id, key: rt.allocKey("bots-msg-" + gid + "-" + itoa(m.Seq)), author: m.Author}
	}
	rt.msgID[m.Seq] = id
	if isReplyAuthor(m.Author) && m.StartedAt > 0 {
		rt.turnID[turnIdentity{m.Author, m.StartedAt}] = id
	}
	e := rt.entries[id]
	e.msg, e.hasMsg, e.author, e.waiting = m, true, m.Author, false
	if m.StartedAt > 0 {
		e.startedAt = m.StartedAt
	}
	if e.by == "" {
		e.by = m.By
	}
	if e.project == "" {
		e.project = m.Project
	}
	return e
}

func (rt *timelineRowTable) lookupJob(j replyJob) *rowEntry {
	if j.StartedAt > 0 {
		if id := rt.turnID[turnIdentity{j.BotID, j.StartedAt}]; id != 0 {
			return rt.entries[id]
		}
	}
	jk := jobIdentity{j.Round, j.ID}
	if id := rt.jobID[jk]; id != 0 {
		if old := rt.jobStarted[jk]; old > 0 && j.StartedAt > 0 && old != j.StartedAt {
			return nil
		}
		return rt.entries[id]
	}
	return nil
}

func (rt *timelineRowTable) bindJob(gid string, j replyJob) *rowEntry {
	jk := jobIdentity{j.Round, j.ID}
	e := rt.lookupJob(j)
	if e == nil {
		rt.nextID++
		id := rt.nextID
		e = &rowEntry{
			id: id, key: rt.allocKey("bots-live-" + gid + "-" + itoa(j.ID)),
			author: j.BotID, by: j.By, project: j.Project, liveAtMount: true,
			// 默认 true 保证不回写 Settled 的轻量测试替身不卡死；真实宿主在流式与积压未完期间写入 false。
			settled: ui.NewSignal(true),
			primed:  ui.NewSignal(false),
		}
		rt.entries[id] = e
	}
	rt.jobID[jk] = e.id
	if j.StartedAt > 0 {
		rt.jobStarted[jk] = j.StartedAt
		rt.turnID[turnIdentity{j.BotID, j.StartedAt}] = e.id
		e.startedAt = j.StartedAt
	}
	e.job, e.hasJob, e.author = j, true, j.BotID
	if j.By != "" {
		e.by = j.By
	}
	if j.Project != "" {
		e.project = j.Project
	}
	if j.SessionID != "" {
		e.lastSid = j.SessionID
	}
	return e
}

func (rt *timelineRowTable) resetAfterReplace(msgs []groupMessage, rounds []replyRound) {
	validMsg := make(map[int64]bool, len(msgs))
	validTurn := make(map[turnIdentity]bool, len(msgs))
	for _, m := range msgs {
		validMsg[m.Seq] = true
		if isReplyAuthor(m.Author) && m.StartedAt > 0 {
			validTurn[turnIdentity{m.Author, m.StartedAt}] = true
		}
	}
	validJob := make(map[jobIdentity]bool)
	for _, r := range rounds {
		for _, j := range r.Jobs {
			validJob[jobIdentity{j.Round, j.ID}] = true
			if j.StartedAt > 0 {
				validTurn[turnIdentity{j.BotID, j.StartedAt}] = true
			}
		}
	}
	keepID := map[uint64]bool{}
	for seq, id := range rt.msgID {
		if validMsg[seq] {
			keepID[id] = true
		} else {
			delete(rt.msgID, seq)
		}
	}
	for jk, id := range rt.jobID {
		if validJob[jk] {
			keepID[id] = true
		} else {
			delete(rt.jobID, jk)
			delete(rt.jobStarted, jk)
		}
	}
	for tk, id := range rt.turnID {
		if validTurn[tk] {
			keepID[id] = true
		} else {
			delete(rt.turnID, tk)
		}
	}
	for id, e := range rt.entries {
		if !keepID[id] {
			delete(rt.entries, id)
			delete(rt.usedKeys, e.key)
		} else if e.hasMsg && !validMsg[e.msg.Seq] {
			e.hasMsg, e.msg = false, groupMessage{}
		}
	}
	rt.cacheValid = false
}

// buildUnifiedItem 渲染段内单条回复项（工具卡、单一 Markdown 正文节点与失败/停止说明）。
// 从等待、回复中、进度先到直到正式消息均沿用同一 key 与 MarkdownSpec，切换帧不销毁重建。
func (t *timeline) buildUnifiedItem(itemID uint64, isHead bool) {
	c, deps := t.c, t.p.deps
	entry, ok := c.rowEntryByID(itemID)
	if !ok {
		return
	}
	key := entry.key
	liveAtMount := entry.liveAtMount
	reduced := theme.ReducedOf(theme.Reader())
	readEntry := func() *rowEntry {
		_ = c.rev.Get()
		if cur, exists := c.rowEntryByID(itemID); exists {
			return cur
		}
		return entry
	}
	sid := ui.NewMemo(func() string {
		_ = c.rev.Get()
		return c.rowSessionID(itemID)
	})
	startedAt := ui.NewMemo(func() int64 {
		return readEntry().startedAt
	})
	isWaiting := ui.NewMemo(func() bool {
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
	}
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		// 非段首（同人续条）保留「等你确认」按钮，确保等待审批时入口不丢失。
		if !isHead {
			ui.Show(func() bool { return !readEntry().hasMsg && !isWaiting.Get() && live().AwaitingApproval }, func() {
				action.Button(action.ButtonSpec{
					Key: key + "-approve", Label: locales.BotsStatusAwaiting, Tone: action.ToneSoft, Size: action.SizeXS,
					OnClick: func() { c.want.Set(requestFocus{SessionID: sid.Peek(), Seq: c.want.Peek().Seq + 1}) },
				})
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
				cur := readEntry()
				if isWaiting.Get() {
					return ""
				}
				if cur.hasMsg {
					return cur.msg.Text
				}
				if txt := live().Text; txt != "" {
					cur.seenStream = true
					cur.lastText = txt
					return txt
				}
				return cur.lastText
			}
			streamDone := func() bool {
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
				if cur.hasJob && cur.job.State != jobRunning {
					return true
				}
				return !live().Running
			}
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
