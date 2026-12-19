// group_composer.go 渲染群输入框：直接用基座共用输入框（与主对话同一外观和动效）。左下角是和主对话一样的添加附件按钮，
// 选好的附件排在输入区上方、点一下移除；输入 @ 弹出成员候选，回车发送、Shift+回车换行，成员回复中发送键变成停止键。
// 输入框上方是主对话同款的请求卡，拍档等用户批准、回答或确认计划时就地处理。谁来回复由插件决定，输入框不预告。
package bots

import (
	"cmp"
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
				Key:           "bots-gc-" + c.gid,
				Value:         c.draft,
				Label:         placeholder,
				Placeholder:   placeholder,
				Header:        cp.buildAttachments,
				HeaderShown:   func() bool { return len(c.atts.Get()) > 0 },
				Leading:       cp.buildLeading,
				Mentions:      cp.mentions,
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
	cp.watchMentionRequests()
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
		Source:     func(sid string) string { return cmp.Or(ws.groupSessions(c)[sid], ws.otherGroupSource(c.gid, sid)) },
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

// mentions 返回与查询匹配的成员（名字以查询开头的排前面），最后是「所有人」。
func (cp *groupComposer) mentions(query string) []composer.MentionItem {
	ws, deps := cp.p.ws, cp.p.deps
	q := strings.ToLower(query)
	var head, rest []composer.MentionItem
	g, _ := ws.groupByID(cp.c.gid)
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
				buildAvatar("bots-gc-mention-av-"+id, deps, func() string { return ws.readRecord(id).Avatar }, size)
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

// watchMentionRequests 响应消息上的「回复」：在光标处插入「@名字 」。
func (cp *groupComposer) watchMentionRequests() {
	ws, gid := cp.p.ws, cp.c.gid
	handled := ws.mentionReq.Peek().Seq
	ui.Watch(ws.mentionReq.Get, func(req, _ mentionRequest) {
		if req.Seq <= handled || req.GID != gid || cp.handle == nil {
			return
		}
		handled = req.Seq
		cp.handle.InsertAtCaret("@" + req.Name + " ")
	})
}
