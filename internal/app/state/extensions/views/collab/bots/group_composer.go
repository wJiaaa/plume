// group_composer.go 渲染群输入框与用户消息的原地编辑卡片，并承载原地编辑状态机与防重复提交编排。
// 底部输入框直接复用基座共用输入框（与主对话同一外观和动效），左下角是添加附件按钮，输入 @ 弹出成员候选。
// 原地编辑卡片与底部输入框共用 groupMentionItems，但独立维护草稿、原附件与幂等请求号。
package bots

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/engines/richinput/composer"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const everyoneKey = "*"

type groupComposer struct {
	p      *pageCtrl
	c      *groupConv
	handle *composer.Handle
}

func newComposer(p *pageCtrl, c *groupConv) *groupComposer {
	return &groupComposer{p: p, c: c}
}

func (cp *groupComposer) build() {
	ws, c := cp.p.ws, cp.c
	placeholder := func() string { return locales.BotsGroupPlaceholder(ws.readGroup(c.gid).Name) }
	ui.Column().Key("bots-gc-"+c.gid).Style(
		s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Padding(0, theme.Space24, theme.Space16, theme.Space24),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(timelineMaxWidth)).Children(func() {
			cp.buildRequests()
			cp.handle = composer.View(composer.Spec{
				Key:         "bots-gc-" + c.gid,
				Value:       c.draft,
				Label:       placeholder,
				Placeholder: placeholder,
				Header:      cp.buildAttachments,
				HeaderShown: func() bool { return len(c.atts.Get()) > 0 },
				Leading:     cp.buildLeading,
				Mentions: func(q string) []composer.MentionItem {
					return groupMentionItems(ws, cp.p.deps, c.gid, "bots-gc-"+c.gid, q)
				},
				MentionsLabel: locales.BotsGroupFieldMembers,
				CanSend:       cp.canSend,
				Running:       cp.active,
				OnSend:        func() { ws.send(c) },
				OnStop:        func() { ws.stop(c.gid, "") },
				SendLabel:     locales.CommonSend,
				StopLabel:     locales.BotsStopAll,
			})
		})
	})
}

// buildRequests 在输入框上方放主对话同款的请求卡：拍档要批准的命令、问用户的问题和请用户确认的计划都在这里处理，
// 一次一条并标出还剩几条，卡上写着是哪位拍档、在哪个项目。
func (cp *groupComposer) buildRequests() {
	requests := cp.p.deps.Requests
	if requests == nil {
		return
	}
	ws, c, deps := cp.p.ws, cp.c, cp.p.deps
	// 点「等你确认」只把那位拍档眼下等着的请求排到最前；他不再等你确认后回到先来后到，
	// 免得他之后再来的请求一直插在别人前面。再点一次（Seq 变了）重新排前。
	lapsed := -1
	requests(pluginsurface.RequestsSpec{
		Key:        "bots-requests-" + c.gid,
		SessionIDs: func() []string { return slices.Sorted(maps.Keys(ws.groupSessions(c))) },
		Source:     func(sid string) string { return ws.requestSource(c, sid) },
		Prefer: func() string {
			w := c.want.Get()
			if w.SessionID == "" || w.Seq == lapsed {
				return ""
			}
			if !deps.live(w.SessionID).AwaitingApproval {
				lapsed = w.Seq
				return ""
			}
			return w.SessionID
		},
		Focus: func() int { return c.want.Get().Seq },
		// 别的群里拍档等确认时也放在输入框上方，不让底部浮条压住输入框。
		Others: true,
	})
}

func (cp *groupComposer) active() bool {
	_ = cp.c.rev.Get()
	return cp.c.active
}

// canSend 在有文字或有附件、且上一条没在发送时为真。
func (cp *groupComposer) canSend() bool {
	c := cp.c
	if c.sending.Get() {
		return false
	}
	return strings.TrimSpace(c.draft.Get()) != "" || len(c.atts.Get()) > 0
}

// buildLeading 是工具栏左侧：与主对话同款的添加附件按钮，后面跟上一次发送失败的原因。
func (cp *groupComposer) buildLeading() {
	deps := cp.p.deps
	if deps.PickFiles != nil {
		composer.ToolButton(composer.ToolButtonSpec{
			Key:     "bots-gc-attach-" + cp.c.gid,
			Icon:    icons.Plus,
			Label:   locales.AppAttachDialogTitle,
			Tooltip: locales.ChatAttachTooltip,
			OnClick: func() { deps.PickFiles(cp.addAttachments) },
		})
	}
	cp.buildSendError()
}

// addAttachments 把新选的文件追加到待发送附件里，已有的不重复添加。
func (cp *groupComposer) addAttachments(paths []string) {
	cur := slices.Clone(cp.c.atts.Peek())
	for _, p := range paths {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(cur, p) {
			cur = append(cur, p)
		}
	}
	cp.c.atts.Set(cur)
	if cp.handle != nil {
		cp.handle.Focus()
	}
}

// buildAttachments 把待发送的附件排成一行：宿主给了主对话同款的附件条就用它（缩略图、点开预览、单独移除），否则退回文件名芯片。
func (cp *groupComposer) buildAttachments() {
	c := cp.c
	remove := func(path string) {
		c.atts.Set(slices.DeleteFunc(slices.Clone(c.atts.Peek()), func(p string) bool { return p == path }))
	}
	if strip := cp.p.deps.AttachmentStrip; strip != nil {
		strip(pluginsurface.AttachmentStripSpec{Key: "bots-gc-atts-" + c.gid, Paths: c.atts.Get, OnRemove: remove})
		return
	}
	ui.For(c.atts.Get, func(path string) string { return path }, func(path string) {
		action.Chip(action.ChipSpec{
			Key:     "bots-gc-att-" + c.gid + "-" + path,
			Label:   filepath.Base(path),
			Tooltip: locales.CommonRemove() + " " + path,
			Icon:    icons.Close,
			OnClick: func() { remove(path) },
		})
	})
}

// buildSendError 在工具栏左侧显示上一次发送失败的原因；重新发送时清空。
func (cp *groupComposer) buildSendError() {
	r := theme.Reader()
	c := cp.c
	ui.Text(func() string {
		if e := c.sendErr.Get(); e != "" {
			return locales.BotsSendFailed(e)
		}
		return ""
	}).Style(
		s.FontSize(theme.FontCaption), s.MinWidth(0), s.Shrink(1), s.SingleLine(true), s.Padding(0, 6),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
	)
}

// groupMentionItems 返回与查询匹配的群成员（名字以查询开头的排前面），最后是「所有人」。
// keyPrefix 用于区分底部输入框和原地编辑框的头像元素键，防止同一页面同时挂载时冲突。
func groupMentionItems(ws *botsWorkspace, deps hostKit, gid, keyPrefix, query string) []composer.MentionItem {
	q := strings.ToLower(query)
	var head, rest []composer.MentionItem
	g, _ := ws.groupByID(gid)
	for _, m := range g.Members {
		b, ok := ws.botByID(m.BotID)
		if !ok {
			continue
		}
		id := b.ID
		it := composer.MentionItem{
			Key:       id,
			Name:      b.Name,
			AvatarKey: b.Avatar,
			RenderAvatar: func(size float32) {
				buildAvatar(keyPrefix+"-mention-av-"+id, deps, func() string { return ws.readRecord(id).Avatar }, size)
			},
		}
		name := strings.ToLower(b.Name)
		switch {
		case strings.HasPrefix(name, q):
			head = append(head, it)
		case strings.Contains(name, q):
			rest = append(rest, it)
		}
	}
	out := append(head, rest...)
	if every := locales.BotsEveryoneMention(); strings.HasPrefix(strings.ToLower(every), q) {
		out = append(out, composer.MentionItem{Key: everyoneKey, Name: every, Description: locales.BotsEveryoneDesc(), Icon: icons.Users})
	}
	return out
}

func (c *groupConv) lastUserSeq() int64 {
	for i := len(c.msgs) - 1; i >= 0; i-- {
		if c.msgs[i].Author == authorUser {
			return c.msgs[i].Seq
		}
	}
	return 0
}

func (c *groupConv) readIsLastUser(seq int64) bool {
	_ = c.rev.Get()
	return c.lastUserSeq() == seq
}

func (c *groupConv) isRunning() bool {
	if c.active {
		return true
	}
	for _, r := range c.rounds {
		if r.Route != nil && r.Route.State == routeJudging {
			return true
		}
		for _, j := range r.Jobs {
			if j.State == jobQueued || j.State == jobRunning {
				return true
			}
		}
	}
	return false
}

func (c *groupConv) readRunning() bool {
	_ = c.rev.Get()
	return c.isRunning()
}

func (c *groupConv) canEdit(seq int64) bool {
	return seq > 0 && !c.isRunning() && c.lastUserSeq() == seq
}

func (c *groupConv) nextEditReqID() string {
	c.editReqSeq++
	return fmt.Sprintf("%s-edit-%d-%d", c.gid, c.editSeq.Peek(), c.editReqSeq)
}

func (c *groupConv) clearEdit() {
	c.editSeq.Set(0)
	c.editDraft.Set("")
	c.editAtts = nil
	c.editReqID = ""
	c.editReqText = ""
	c.editBusy.Set(false)
	c.editErr.Set("")
}

func (c *groupConv) reconcileEditAfterReplace() {
	editSeq := c.editSeq.Peek()
	if editSeq <= 0 {
		return
	}
	if !slices.ContainsFunc(c.msgs, func(m groupMessage) bool {
		return m.Seq == editSeq && m.Author == authorUser
	}) {
		c.clearEdit()
	}
}

func foldMsgsForEdit(msgs []groupMessage, editSeq int64, replacement groupMessage) []groupMessage {
	out := make([]groupMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.Seq < editSeq {
			out = append(out, m)
		}
	}
	if replacement.Seq > 0 {
		out = append(out, replacement)
	}
	return out
}

// beginEdit 让指定用户消息在原地展开编辑框；只改独立编辑状态，不影响底部草稿与附件。
func (ws *botsWorkspace) beginEdit(c *groupConv, m groupMessage) {
	if m.Author != authorUser || !c.canEdit(m.Seq) || c.editBusy.Peek() {
		return
	}
	c.editSeq.Set(m.Seq)
	c.editDraft.Set(m.Text)
	c.editAtts = slices.Clone(m.Attachments)
	c.editErr.Set("")
	c.editBusy.Set(false)
	c.editReqText = m.Text
	c.editReqID = c.nextEditReqID()
}

// cancelEdit 收起当前原地编辑框；提交中忽略取消，避免请求已发往后端时丢失反馈。
func (ws *botsWorkspace) cancelEdit(c *groupConv) {
	if c.editBusy.Peek() {
		return
	}
	c.clearEdit()
}

// submitEdit 通过 bots.group.send 提交原地编辑；成功时立刻折叠旧后缀并推进世代号防迟到回包闪回。
func (ws *botsWorkspace) submitEdit(c *groupConv) {
	editSeq := c.editSeq.Peek()
	if editSeq <= 0 || c.editBusy.Peek() {
		return
	}
	if _, ok := ws.groupByID(c.gid); !ok {
		return
	}
	text := strings.TrimSpace(c.editDraft.Peek())
	atts := slices.Clone(c.editAtts)
	if text == "" && len(atts) == 0 {
		return
	}
	if atts == nil {
		atts = []string{}
	}
	// 相同内容失败重发沿用原 requestId 保证幂等；文字变化时生成新值。
	if text != c.editReqText || c.editReqID == "" {
		c.editReqText = text
		c.editReqID = c.nextEditReqID()
	}
	reqID := c.editReqID
	gen := ws.loadGen
	c.editBusy.Set(true)
	c.editErr.Set("")
	args := map[string]any{
		"id":            c.gid,
		"text":          text,
		"attachments":   atts,
		"knownProjects": ws.knownProjects(),
		"editSeq":       editSeq,
		"requestId":     reqID,
	}
	callRPC(ws.rpcView(), rpcGroupSend, args, func(raw json.RawMessage, err error) {
		if gen != ws.loadGen || ws.convs[c.gid] != c {
			return
		}
		var res sendResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if err != nil {
			c.editBusy.Set(false)
			c.editErr.Set(err.Error())
			return
		}
		c.msgs = foldMsgsForEdit(c.msgs, editSeq, res.Message)
		c.rounds = slices.DeleteFunc(slices.Clone(c.rounds), func(r replyRound) bool { return r.Seq >= editSeq })
		if c.pending.Seq >= editSeq {
			c.pending = pendingProject{}
		}
		c.clearEdit()
		c.msgEpoch = max(c.msgEpoch, res.Epoch)
		// 推进世代号并复位在途标志，防止编辑前发出的慢回包复活旧消息或旧轮次。
		c.mGen++
		c.sGen++
		c.mLoading, c.mPending = false, false
		c.sLoading, c.sPending = false, false
		c.bump()
		ws.requestGroups()
		ws.refreshConv(c)
	})
}

func (t *timeline) buildInlineEditor(m groupMessage) {
	r := theme.Reader()
	ws, c := t.p.ws, t.c
	key := t.msgKey(m.Seq)
	editPrefix := "bots-edit-" + c.gid + "-" + itoa(m.Seq)
	fontSize := float32(composer.DefaultFontSize)
	if t.p.deps.FontSize != nil {
		if v := ui.Untrack(t.p.deps.FontSize); v > 0 {
			fontSize = v
		}
	}
	ui.Column().Key(key+"-edit-wrap").Style(s.Width(s.Fill), s.GapY(6), s.Align(s.End)).Children(func() {
		if len(c.editAtts) > 0 && t.p.deps.Attachments != nil {
			t.p.deps.Attachments(key+"-edit-att", c.editAtts)
		}
		composer.View(composer.Spec{
			Key:           editPrefix,
			Value:         c.editDraft,
			Label:         locales.ChatEditMessageLabel,
			AutoFocus:     true,
			FontSize:      fontSize,
			MaxLines:      12,
			StaticSurface: true,
			Mentions: func(query string) []composer.MentionItem {
				return groupMentionItems(ws, t.p.deps, c.gid, editPrefix, query)
			},
			MentionsLabel: locales.BotsGroupFieldMembers,
			Leading: func() {
				ui.Show(func() bool { return c.editErr.Get() != "" }, func() {
					ui.Text(c.editErr).Style(
						s.FontSize(theme.FontCaption), s.MinWidth(0), s.Shrink(1), s.SingleLine(true), s.Padding(0, 6),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
					)
				})
			},
			Trailing: func() {
				ui.DynamicOn(c.editBusy.Get, func(busy bool) {
					composer.ToolButton(composer.ToolButtonSpec{
						Key:      key + "-edit-cancel",
						Icon:     icons.Close,
						Label:    locales.CommonCancel,
						Tooltip:  locales.ChatCancelShortcut,
						Disabled: busy,
						OnClick:  func() { ws.cancelEdit(c) },
						Reduced:  theme.ReducedOf(r),
					})
				})
			},
			CanSend: func() bool {
				return !c.editBusy.Get() && (strings.TrimSpace(c.editDraft.Get()) != "" || len(c.editAtts) > 0)
			},
			SendLabel:   locales.CommonSend,
			SendTooltip: locales.ChatSendShortcut,
			OnSend:      func() { ws.submitEdit(c) },
			OnCancel:    func() { ws.cancelEdit(c) },
			Reduced:     theme.ReducedOf(r),
		})
	})
}
