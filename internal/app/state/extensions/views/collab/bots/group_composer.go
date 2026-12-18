// group_composer.go 渲染群输入框：上方一行提示「谁会回复」，输入 @ 弹出成员列表，回车发送、Shift+回车换行；
// 有成员在回复时旁边出现「全部停止」。谁会回复由插件按同一套 @ 规则算出，视图不重复实现。
package bots

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	routeDelay      = 120 * time.Millisecond
	maxMentionQuery = 24
	sendButtonSize  = 30
	mentionRowSize  = 22
	everyoneKey     = "*"
)

// mentionPop 是 @ 列表的状态：start/end 是光标前「@查询」的字符区间，sel 是键盘高亮的行。
type mentionPop struct {
	open       bool
	start, end int
	query      string
	sel        int
}

// mentionItem 是 @ 列表的一行；BotID 为 everyoneKey 表示「所有人」。
type mentionItem struct {
	BotID string
	Name  string
}

type composer struct {
	p        *pageCtrl
	c        *groupConv
	area     *ui.TextAreaElement
	box      ui.Element
	pop      *ui.Signal[mentionPop]
	recips   *ui.Signal[[]string]
	routeSeq uint64
	cancel   func()
	disposed bool
}

func newComposer(p *pageCtrl, c *groupConv) *composer {
	return &composer{
		p: p, c: c,
		pop:    ui.NewSignal(mentionPop{}),
		recips: ui.NewSignalFunc[[]string](nil, slices.Equal),
	}
}

func (cp *composer) build() {
	r := theme.Reader()
	c := cp.c
	ui.OnCleanup(func() {
		cp.disposed = true
		if cp.cancel != nil {
			cp.cancel()
		}
	})
	ui.Column().Key("bots-gc-"+c.gid).Style(
		s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Padding(0, theme.Space24, theme.Space16, theme.Space24),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(timelineMaxWidth), s.Gap(theme.Space6)).Children(func() {
			cp.buildHintRow(r)
			cp.box = ui.Column().Key("bots-gc-box-"+c.gid).Style(
				s.Width(s.Fill), s.Padding(10, 10, 8, 14), s.Gap(theme.Space6), s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RBubble), s.Background(cur.Input), s.BorderColor(cur.Line),
						s.FocusWithin(s.BorderColor(cur.Accent.Alpha(0.45))),
					)
				}),
			)
			cp.box.Children(func() {
				cp.buildArea(r)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Text(func() string {
						if e := c.sendErr.Get(); e != "" {
							return locales.BotsSendFailed(e)
						}
						return ""
					}).Style(
						s.FontSize(theme.FontCaption), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
					)
					cp.buildSend(r)
				})
			})
		})
	})
	cp.buildMentionPopover()
	cp.watchRoute()
	cp.watchMentionRequests()
}

func (cp *composer) buildHintRow(r ui.Reader[theme.Palette]) {
	ws, c := cp.p.ws, cp.c
	ui.Row().Key("bots-gc-hint-"+c.gid).Style(
		s.Width(s.Fill), s.MinHeight(24), s.Align(s.Center), s.Gap(theme.Space8), s.Padding(0, 4),
	).Children(func() {
		ui.Text(cp.hint).Style(
			s.FontSize(theme.FontLabel), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
		)
		ui.Show(func() bool {
			_ = c.rev.Get()
			return c.active
		}, func() {
			action.Button(action.ButtonSpec{
				Key:     "bots-gc-stopall-" + c.gid,
				Label:   locales.BotsStopAll,
				Icon:    icons.Stop,
				Tone:    action.ToneGhost,
				Size:    action.SizeXS,
				OnClick: func() { ws.stop(c.gid, "") },
			})
		})
	})
}

// hint 把插件算出的收件人翻成一句提示。
func (cp *composer) hint() string {
	ids := cp.recips.Get()
	g := cp.p.ws.readGroup(cp.c.gid)
	switch {
	case len(ids) == 0:
		return locales.BotsHintNobody()
	case len(ids) > 1 && len(ids) == len(g.Members):
		return locales.BotsHintEveryone()
	}
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		if n := cp.p.ws.botName(id); n != "" {
			names = append(names, n)
		}
	}
	return locales.BotsHintWillReply(strings.Join(names, locales.BotsNameSeparator()))
}

func (cp *composer) buildArea(r ui.Reader[theme.Palette]) {
	ws, c := cp.p.ws, cp.c
	cp.area = ui.TextAreaBase(c.draft).
		Lines(1, 8).
		Placeholder(func() string { return locales.BotsGroupPlaceholder(ws.readGroup(c.gid).Name) }).
		OnChange(cp.onChange).
		OnTextKey(cp.onKey).
		OnSubmit(cp.send)
	cp.area.Key("bots-gc-area-"+c.gid).
		Label(locales.BotsGroupPlaceholder(ui.Untrack(func() string { return ws.readGroup(c.gid).Name }))).
		Style(
			s.Width(s.Fill), s.FontSize(theme.FontBody), s.LineHeight(1.5),
			s.PlaceholderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		).
		ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
}

func (cp *composer) buildSend(r ui.Reader[theme.Palette]) {
	c := cp.c
	disabled := func() bool { return c.sending.Get() || strings.TrimSpace(c.draft.Get()) == "" }
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:                  "bots-gc-send-" + c.gid,
		Label:                locales.CommonSend,
		TooltipFallbackLabel: true,
		Tone:                 primitive.ToneBare,
		Radius:               primitive.RadiusPill,
		Width:                sendButtonSize,
		Height:               sendButtonSize,
		Align:                s.Center,
		Justify:              s.Center,
		ShrinkZero:           true,
		Disabled:             disabled,
		// 悬停变浅、按下回弹，和左栏「新建」胶囊用同一套基座动效。
		ExtraStyle: []s.Attr{
			s.Dynamic(func() s.Attr {
				cur := r.Get()
				if disabled() {
					return s.Background(cur.Ink.Alpha(0.12))
				}
				return s.Of(
					s.Background(cur.Ink),
					s.Hover(s.Background(cur.Ink.Alpha(0.86))),
					s.Pressed(s.Background(cur.Ink.Alpha(0.74))),
					theme.HoverWithAttr(motion.ButtonTransitionSpec(), cur.Animating),
				)
			}),
			theme.LivePressMotionState(),
		},
		OnClick: cp.send,
		Children: func(primitive.InteractiveState) {
			ui.Icon(icons.Send).Style(
				s.Width(15), s.Height(15),
				s.Dynamic(func() s.Attr {
					cur := r.Get()
					if disabled() {
						return s.TextColor(cur.InkFaint)
					}
					return s.TextColor(cur.WindowBg)
				}),
			)
		},
	})
}

func (cp *composer) send() {
	cp.closePop()
	cp.p.ws.send(cp.c)
}

// onKey 处理 @ 列表打开时的方向键、回车、Tab 与 Esc；列表关着时回车发送，Shift+回车照常换行。
func (cp *composer) onKey(k ui.TextKey) bool {
	if pop := cp.pop.Peek(); pop.open {
		items := cp.items(pop.query)
		switch {
		case k.Key == ui.KeyEscape:
			cp.closePop()
			return true
		case k.Mods != 0:
			return false
		case k.Key == ui.KeyUp && len(items) > 0:
			pop.sel = (pop.sel - 1 + len(items)) % len(items)
			cp.pop.Set(pop)
			return true
		case k.Key == ui.KeyDown && len(items) > 0:
			pop.sel = (pop.sel + 1) % len(items)
			cp.pop.Set(pop)
			return true
		case (k.Key == ui.KeyEnter || k.Key == ui.KeyTab) && len(items) > 0:
			cp.insertMention(items[min(pop.sel, len(items)-1)].Name)
			return true
		case k.Key == ui.KeyLeft || k.Key == ui.KeyRight:
			cp.closePop()
			return false
		}
	}
	if k.Key == ui.KeyEnter && k.Mods == 0 {
		cp.send()
		return true
	}
	return false
}

// onChange 在每次输入后重算提示，并判断光标前是不是正在写「@名字」。
func (cp *composer) onChange() {
	cp.scheduleRoute()
	if cp.area == nil {
		return
	}
	start, end := cp.area.TextSelection()
	if start != end {
		cp.closePop()
		return
	}
	runes := []rune(cp.c.draft.Peek())
	end = min(end, len(runes))
	at := -1
	for i := end - 1; i >= 0 && end-i <= maxMentionQuery+1; i-- {
		if runes[i] == '@' || runes[i] == '＠' {
			at = i
			break
		}
		if unicode.IsSpace(runes[i]) {
			break
		}
	}
	if at < 0 || (at > 0 && isASCIIWord(runes[at-1])) {
		cp.closePop()
		return
	}
	query := string(runes[at+1 : end])
	if len(cp.items(query)) == 0 {
		cp.closePop()
		return
	}
	cp.pop.Set(mentionPop{open: true, start: at, end: end, query: query})
}

// isASCIIWord 与插件的提及规则一致：只有紧跟在英文字母数字后的 @（如邮箱）不算提及。
func isASCIIWord(r rune) bool {
	return r == '_' || r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

func (cp *composer) closePop() {
	if cp.pop.Peek().open {
		cp.pop.Set(mentionPop{})
	}
}

// items 返回与查询匹配的成员（名字以查询开头的排前面），最后是「所有人」。
func (cp *composer) items(query string) []mentionItem {
	ws := cp.p.ws
	q := strings.ToLower(query)
	var head, rest []mentionItem
	g, _ := ws.groupByID(cp.c.gid)
	for _, m := range g.Members {
		b, ok := ws.botByID(m.BotID)
		if !ok {
			continue
		}
		name := strings.ToLower(b.Name)
		switch {
		case strings.HasPrefix(name, q):
			head = append(head, mentionItem{BotID: b.ID, Name: b.Name})
		case strings.Contains(name, q):
			rest = append(rest, mentionItem{BotID: b.ID, Name: b.Name})
		}
	}
	out := append(head, rest...)
	if every := locales.BotsEveryoneMention(); strings.HasPrefix(strings.ToLower(every), q) {
		out = append(out, mentionItem{BotID: everyoneKey, Name: every})
	}
	return out
}

// insertMention 用「@名字 」替换光标前的「@查询」，并把焦点留在输入框。
func (cp *composer) insertMention(name string) {
	pop := cp.pop.Peek()
	cp.closePop()
	if cp.area == nil {
		return
	}
	cp.area.ReplaceText(pop.start, pop.end, "@"+name+" ")
	cp.area.Focus()
	cp.scheduleRoute()
}

// buildMentionPopover 在输入框上方弹出 @ 列表；它不抢焦点，键盘仍在输入框里。
func (cp *composer) buildMentionPopover() {
	c := cp.c
	overlay.PopoverHost(func() bool { return cp.pop.Get().open }, overlay.PopoverHostOptions{}, func() {
		overlay.Popover(overlay.PopoverSpec{
			Key:          "bots-gc-mention-" + c.gid,
			Anchor:       cp.box,
			Placement:    overlay.PlacementTop,
			Align:        overlay.AlignStart,
			Width:        overlay.PopoverWidthCompact,
			MaxHeight:    280,
			Surface:      overlay.SurfaceMenu,
			Role:         ui.RoleListBox,
			Label:        locales.BotsGroupFieldMembers,
			HandleEscape: true,
			OnClose:      cp.closePop,
			Body: func(_ ui.Element) {
				items := ui.NewMemoFunc(func() []mentionItem { return cp.items(cp.pop.Get().query) }, slices.Equal)
				ui.For(items, func(it mentionItem) string { return it.BotID }, cp.buildMentionRow(items))
			},
		})
	})
}

func (cp *composer) buildMentionRow(items *ui.Memo[[]mentionItem]) func(mentionItem) {
	r := theme.Reader()
	deps, ws := cp.p.deps, cp.p.ws
	return func(it mentionItem) {
		active := func() bool {
			list, sel := items.Get(), cp.pop.Get().sel
			return sel < len(list) && list[sel].BotID == it.BotID
		}
		action.RowSurface(primitive.ClickableBoxSpec{
			Key:     "bots-gc-mention-row-" + it.BotID,
			Label:   func() string { return it.Name },
			Tone:    primitive.ToneBare,
			Radius:  primitive.RadiusBtn,
			Padding: s.Padding(5, 8),
			Gap:     theme.Space8,
			Align:   s.Center,
			Active:  active,
			ExtraStyle: []s.Attr{s.Dynamic(func() s.Attr {
				if active() {
					return s.Background(r.Get().CardHover)
				}
				return s.Background(s.Transparent)
			})},
			OnClick: func() { cp.insertMention(it.Name) },
			Children: func(primitive.InteractiveState) {
				if it.BotID == everyoneKey {
					ui.Box().Style(s.Width(mentionRowSize), s.Height(mentionRowSize), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Icon(icons.Users).Style(
							s.Width(14), s.Height(14),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Icon })),
						)
					})
				} else {
					buildAvatar("bots-gc-mention-av-"+it.BotID, deps, func() string { return ws.readRecord(it.BotID).Avatar }, mentionRowSize)
				}
				ui.Text(it.Name).Style(
					s.FontSize(theme.FontControl), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
				if it.BotID == everyoneKey {
					ui.Text(locales.BotsEveryoneDesc).Style(
						s.FontSize(theme.FontLabel), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					)
				}
			},
		})
	}
}

// watchRoute 在群设置变化（成员、默认回复人）时重新预览谁会回复；首次挂载也会算一次。
func (cp *composer) watchRoute() {
	ws, gid := cp.p.ws, cp.c.gid
	ui.Watch(func() int64 { return ws.readGroup(gid).UpdatedAt }, func(int64, int64) { cp.scheduleRoute() })
}

func (cp *composer) scheduleRoute() {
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

func (cp *composer) route() {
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
func (cp *composer) watchMentionRequests() {
	ws, gid := cp.p.ws, cp.c.gid
	handled := ws.mentionReq.Peek().Seq
	ui.Watch(ws.mentionReq.Get, func(req, _ mentionRequest) {
		if req.Seq <= handled || req.GID != gid || cp.area == nil {
			return
		}
		handled = req.Seq
		start, end := cp.area.TextSelection()
		cp.area.ReplaceText(start, end, "@"+req.Name+" ")
		cp.area.Focus()
		cp.scheduleRoute()
	})
}
