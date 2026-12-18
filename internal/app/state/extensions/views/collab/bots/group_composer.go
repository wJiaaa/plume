// group_composer.go 渲染群输入框：直接用基座共用输入框（与主对话同一外观和动效），卡片顶部一行提示「谁会回复」，
// 输入 @ 弹出成员候选，回车发送、Shift+回车换行，成员回复中发送键变成停止键。谁会回复由插件按同一套 @ 规则算出，视图不重复实现。
package bots

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/richinput/composer"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	routeDelay  = 120 * time.Millisecond
	everyoneKey = "*"
)

type groupComposer struct {
	p        *pageCtrl
	c        *groupConv
	handle   *composer.Handle
	recips   *ui.Signal[[]string]
	routeSeq uint64
	cancel   func()
	disposed bool
}

func newComposer(p *pageCtrl, c *groupConv) *groupComposer {
	return &groupComposer{p: p, c: c, recips: ui.NewSignalFunc[[]string](nil, slices.Equal)}
}

func (cp *groupComposer) build() {
	ws, c := cp.p.ws, cp.c
	ui.OnCleanup(func() {
		cp.disposed = true
		if cp.cancel != nil {
			cp.cancel()
		}
	})
	placeholder := func() string { return locales.BotsGroupPlaceholder(ws.readGroup(c.gid).Name) }
	ui.Column().Key("bots-gc-"+c.gid).Style(
		s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Padding(0, theme.Space24, theme.Space16, theme.Space24),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(timelineMaxWidth)).Children(func() {
			cp.handle = composer.View(composer.Spec{
				Key:           "bots-gc-" + c.gid,
				Value:         c.draft,
				Label:         placeholder,
				Placeholder:   placeholder,
				Header:        cp.buildHint,
				Leading:       cp.buildSendError,
				Mentions:      cp.mentions,
				MentionsLabel: locales.BotsGroupFieldMembers,
				CanSend:       func() bool { return !c.sending.Get() && strings.TrimSpace(c.draft.Get()) != "" },
				Running:       cp.active,
				OnSend:        func() { ws.send(c) },
				OnStop:        func() { ws.stop(c.gid, "") },
				SendLabel:     locales.CommonSend,
				StopLabel:     locales.BotsStopAll,
			})
		})
	})
	cp.watchDraft()
	cp.watchRoute()
	cp.watchMentionRequests()
}

func (cp *groupComposer) active() bool {
	_ = cp.c.rev.Get()
	return cp.c.active
}

// buildHint 是卡片顶部的一行：左边说明这条消息会由谁回复，有人在回复时右边多一个「全部停止」。
func (cp *groupComposer) buildHint() {
	r := theme.Reader()
	ws, c := cp.p.ws, cp.c
	ui.Text(cp.hint).Style(
		s.FontSize(theme.FontLabel), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
	)
	ui.Show(cp.active, func() {
		action.Button(action.ButtonSpec{
			Key:     "bots-gc-stopall-" + c.gid,
			Label:   locales.BotsStopAll,
			Icon:    icons.Stop,
			Tone:    action.ToneGhost,
			Size:    action.SizeXS,
			OnClick: func() { ws.stop(c.gid, "") },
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

// hint 把插件算出的收件人翻成一句提示：没人被 @ 时说由群主判断；草稿还空着、群主正在判断上一条时说它在判断。
func (cp *groupComposer) hint() string {
	ws := cp.p.ws
	ids := cp.recips.Get()
	g := ws.readGroup(cp.c.gid)
	if strings.TrimSpace(cp.c.draft.Get()) == "" {
		if owner, ok := cp.c.judging(); ok {
			return locales.BotsRouteJudging(ws.botName(owner))
		}
	}
	switch {
	case len(ids) == 0:
		return locales.BotsHintOwner(ws.botName(g.Owner))
	case len(ids) > 1 && len(ids) == len(g.Members):
		return locales.BotsHintEveryone()
	}
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		if n := ws.botName(id); n != "" {
			names = append(names, n)
		}
	}
	return locales.BotsHintWillReply(strings.Join(names, locales.BotsNameSeparator()))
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

// watchDraft 在草稿变化后重新预览谁会回复；挂载时的首次回调跳过，那一次由 watchRoute 负责。
func (cp *groupComposer) watchDraft() {
	first := true
	ui.Watch(cp.c.draft.Get, func(string, string) {
		if first {
			first = false
			return
		}
		cp.scheduleRoute()
	})
}

// watchRoute 在群设置变化（成员、群主）时重新预览谁会回复；首次挂载也会算一次。
func (cp *groupComposer) watchRoute() {
	ws, gid := cp.p.ws, cp.c.gid
	ui.Watch(func() int64 { return ws.readGroup(gid).UpdatedAt }, func(int64, int64) { cp.scheduleRoute() })
}

func (cp *groupComposer) scheduleRoute() {
	if cp.cancel != nil {
		cp.cancel()
		cp.cancel = nil
	}
	cur := ui.Current()
	if cur == nil {
		cp.route()
		return
	}
	cp.cancel = cur.After(routeDelay, cp.route)
}

func (cp *groupComposer) route() {
	cp.cancel = nil
	if cp.disposed {
		return
	}
	cp.routeSeq++
	seq := cp.routeSeq
	args := map[string]string{"id": cp.c.gid, "text": cp.c.draft.Peek()}
	callRPC(cp.p.ws.rpcView(), rpcGroupRoute, args, func(raw json.RawMessage, err error) {
		if cp.disposed || seq != cp.routeSeq {
			return
		}
		var res routeResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if err == nil {
			cp.recips.Set(res.Recipients)
		}
	})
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
