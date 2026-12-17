// page.go 提供 Bots 主区入口 BuildPage：空状态、新建草稿，或选中智能体的「对话 | 配置」原地切换。
package bots

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	headerHeight     = 52
	headerAvatarSize = 30
	emptyAvatarSize  = 56
	chatAvatarSize   = 64
)

type pageMode int

const (
	modeLoading pageMode = iota
	modeError
	modeEmpty
	modeDraft
	modeBot
	modeGroup
)

type pageKey struct {
	mode pageMode
	id   string
}

type pageCtrl struct {
	ws       *botsWorkspace
	deps     Deps
	view     pluginsurface.View
	disposed bool
	// tabReveal 在「对话 | 配置」切换时淡入下面的内容，由 watchReveals 触发。
	tabReveal *motion.ContentReveal
}

// BuildPage 渲染 Bots 主区并托管删除确认。须在 MyGo UI 主线程调用。
func BuildPage(v pluginsurface.View, deps Deps) {
	c := ui.Current()
	ws, release := acquireWorkspace(v, deps)
	p := &pageCtrl{ws: ws, deps: deps, view: v}
	ui.OnCleanup(func() {
		p.disposed = true
		release()
	})
	// 首屏拉取放到 Post 里，避免构建体同步回调写信号；页面每次挂载都刷新一次列表。
	if c != nil {
		c.Post(func() {
			if !p.disposed {
				ws.requestLoad()
				ws.requestGroups()
			}
		})
	}
	p.watchSeen(c)

	pageReveal := p.watchReveals()
	ui.Column().Key("bots-page").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0), pageReveal.OpacityAttr(),
	).Children(func() {
		ui.DynamicOn(p.key, func(k pageKey) {
			switch k.mode {
			case modeError:
				p.buildLoadError()
			case modeEmpty:
				p.buildEmptyState()
			case modeDraft:
				p.buildHeader(draftID)
				newConfigForm(p, "").build()
			case modeBot:
				p.buildBot(k.id)
			case modeGroup:
				p.buildGroup(k.id)
			}
		})
	})
	p.buildDeleteDialog()
	p.buildGroupDeleteDialog()
	p.buildNewGroupDialog()
}

// watchReveals 让主区切换时淡入，和 Plume 切换会话一致：换智能体或群组时整页淡入，
// 「对话 | 配置」切换时只淡入顶栏下面的内容；首屏加载出列表时不动。
func (p *pageCtrl) watchReveals() *motion.ContentReveal {
	page := motion.NewContentReveal(motion.RevealContent)
	p.tabReveal = motion.NewContentReveal(motion.RevealContent)
	reduced := theme.ReducedOf(theme.Reader())
	type switchKey struct {
		page pageKey
		tab  int
	}
	ui.Watch(func() switchKey {
		return switchKey{page: p.key(), tab: p.ws.tab.Get()}
	}, func(next, prev switchKey) {
		switch {
		case prev.page.mode == modeLoading:
			// 首次运行时 prev 是零值，也就是加载中，和首屏加载完成一样都不动。
		case next.page != prev.page:
			page.Trigger(1, ui.Untrack(reduced))
		case next.tab > prev.tab:
			p.tabReveal.Trigger(1, ui.Untrack(reduced))
		default:
			p.tabReveal.Trigger(-1, ui.Untrack(reduced))
		}
	})
	return page
}

func (p *pageCtrl) key() pageKey {
	ws := p.ws
	_ = ws.listRev.Get()
	_ = ws.draftRev.Get()
	_ = ws.groupsRev.Get()
	sel := ws.selected.Get()
	if sel == draftID && ws.draft != nil {
		return pageKey{mode: modeDraft, id: draftID}
	}
	if b, ok := ws.botByID(sel); ok {
		return pageKey{mode: modeBot, id: b.ID}
	}
	if g, ok := ws.groupByID(sel); ok {
		return pageKey{mode: modeGroup, id: g.ID}
	}
	if ws.loadErr.Get() != "" && !ws.loaded {
		return pageKey{mode: modeError}
	}
	if !ws.loaded {
		return pageKey{mode: modeLoading}
	}
	return pageKey{mode: modeEmpty}
}

// watchSeen 在页面显示期间把选中智能体或群组的进度记为已读，左栏据此取消加粗。
func (p *pageCtrl) watchSeen(c *ui.Context) {
	ws := p.ws
	current := func() seenKey {
		id := ws.selected.Get()
		if p.view.Shown != nil && !p.view.Shown.Get() {
			return seenKey{}
		}
		if g := ws.readGroup(id); g.ID != "" {
			return seenKey{id: id, at: max(g.LastAt, g.CreatedAt)}
		}
		b, ok := ws.readBot(id)
		if !ok {
			return seenKey{}
		}
		return seenKey{id: id, at: p.deps.meta(b.SessionID).UpdatedAt}
	}
	first := true
	ui.Watch(current, func(k, _ seenKey) {
		if first {
			first = false
			if c != nil {
				c.Post(func() {
					if !p.disposed {
						ws.markSeen(k.id, k.at)
					}
				})
			}
			return
		}
		ws.markSeen(k.id, k.at)
	})
}

type seenKey struct {
	id string
	at int64
}

func (p *pageCtrl) buildLoadError() {
	r := theme.Reader()
	ui.Column().Key("bots-load-error").Style(
		s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space12), s.Padding(theme.Space24),
	).Children(func() {
		ui.Text(func() string { return locales.BotsLoadFailed(p.ws.loadErr.Get()) }).Style(
			s.FontSize(theme.FontSmall), s.LineHeight(1.5), s.TextAlign(s.Center),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		)
		action.Button(action.ButtonSpec{
			Key:     "bots-load-retry",
			Label:   locales.CommonRetry,
			Tone:    action.ToneOutline,
			OnClick: p.ws.requestLoad,
		})
	})
}

// buildEmptyState 渲染还没有智能体时的主区：三只小动物、一句引导和「新建智能体」按钮。
func (p *pageCtrl) buildEmptyState() {
	r := theme.Reader()
	keys := p.deps.AvatarKeys
	ui.Column().Key("bots-empty").Style(
		s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space16), s.Padding(theme.Space24),
	).Children(func() {
		ui.Row().Key("bots-empty-avatars").Style(s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
			for i := 0; i < 3 && i < len(keys); i++ {
				k := keys[i]
				buildAvatar("bots-empty-av-"+k, p.deps, func() string { return k }, emptyAvatarSize)
			}
		})
		ui.Text(locales.BotsEmptyTitle).Style(
			s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.TextAlign(s.Center),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		)
		action.Button(action.ButtonSpec{
			Key:     "bots-empty-new",
			Label:   locales.BotsNewAgent,
			Icon:    icons.Plus,
			Tone:    action.TonePrimary,
			Size:    action.SizeLG,
			Pill:    true,
			OnClick: p.ws.startDraft,
		})
	})
}

// buildHeader 渲染主区顶栏：头像、名称；已创建的智能体再加「对话 | 配置」分段与「⋯」菜单。
func (p *pageCtrl) buildHeader(id string) {
	r := theme.Reader()
	ws := p.ws
	isDraft := id == draftID
	name := func() string {
		if isDraft {
			_ = ws.draftRev.Get()
			if ws.draft != nil && ws.draft.Name != "" {
				return ws.draft.Name
			}
			return locales.BotsDefaultName()
		}
		b, _ := ws.readBot(id)
		return b.Name
	}
	avatarKey := func() string {
		if isDraft {
			_ = ws.draftRev.Get()
			if ws.draft != nil {
				return ws.draft.Avatar
			}
			return ""
		}
		b, _ := ws.readBot(id)
		return b.Avatar
	}
	ui.Row().Key("bots-hdr-"+id).Style(
		s.Width(s.Fill), s.Height(headerHeight), s.Padding(0, theme.Space16), s.Gap(theme.Space10),
		s.Align(s.Center), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:      "bots-hdr-avatar-" + id,
			Label:    locales.BotsTabConfig,
			Tone:     primitive.ToneGhost,
			Radius:   primitive.RadiusPill,
			Width:    headerAvatarSize + 4,
			Height:   headerAvatarSize + 4,
			Align:    s.Center,
			Justify:  s.Center,
			Disabled: func() bool { return isDraft },
			OnClick:  func() { ws.tab.Set(tabConfig) },
			Children: func(primitive.InteractiveState) {
				buildAvatar("bots-hdr-av-"+id, p.deps, avatarKey, headerAvatarSize)
			},
		})
		ui.Text(name).Style(
			s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		)
		if isDraft {
			return
		}
		form.SegmentedOptions("bots-hdr-tabs-"+id, ws.tab, []form.SegmentedOption{
			{Label: locales.BotsTabChat},
			{Label: func() string {
				if n := ws.readRecord(id).PendingSkills; n > 0 {
					return locales.BotsTabConfigPending(n)
				}
				return locales.BotsTabConfig()
			}},
		}, true)
		p.buildMoreMenu(id)
	})
}

// buildMoreMenu 渲染顶栏「⋯」与它的菜单：重命名、删除。
func (p *pageCtrl) buildMoreMenu(id string) {
	ws := p.ws
	open := ui.NewSignal(false)
	var anchor ui.Element
	action.IconButton(action.IconSpec{
		Key:         "bots-hdr-more-" + id,
		Icon:        icons.MoreHorizontal,
		Label:       locales.CommonMoreActions,
		Tooltip:     locales.CommonMoreActions,
		Size:        28,
		IconSize:    15,
		HasExpanded: true,
		Expanded:    open.Get,
		Ref:         &anchor,
		OnClick:     func() { open.Set(!open.Peek()) },
	})
	overlay.PopoverHost(open.Get, overlay.PopoverHostOptions{}, func() {
		overlay.Popover(overlay.PopoverSpec{
			Key:       "bots-hdr-more-pop-" + id,
			Anchor:    anchor,
			Placement: overlay.PlacementBottom,
			Align:     overlay.AlignEnd,
			Width:     overlay.PopoverWidthCompact,
			Surface:   overlay.SurfaceMenu,
			Role:      ui.RoleMenu,
			Label:     locales.CommonMoreActions,
			OnClose:   func() { open.Set(false) },
			Body: func(_ ui.Element) {
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:   "bots-hdr-more-rename",
					Title: locales.SessionMenuRename(),
					Icon:  icons.Pencil,
					OnClick: func() {
						open.Set(false)
						ws.requestRename(id)
					},
				})
				overlay.MenuSeparator()
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:    "bots-hdr-more-delete",
					Title:  locales.CommonDelete(),
					Icon:   icons.Trash2,
					Danger: true,
					OnClick: func() {
						open.Set(false)
						ws.deleteTarget.Set(id)
					},
				})
			},
		})
	})
}

// buildBot 渲染选中智能体：对话与配置同时挂载、按标签页隐藏，切换时保留聊天滚动位置和未保存的配置。
func (p *pageCtrl) buildBot(id string) {
	ws := p.ws
	p.buildHeader(id)
	ui.Column().Key("bots-body-"+id).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MinWidth(0), p.tabReveal.OpacityAttr()).Children(func() {
		ui.Column().Key("bots-chat-wrap-"+id).
			Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MinWidth(0)).
			Hidden(func() bool { return ws.tab.Get() != tabChat }).
			Children(func() { p.buildChat(id) })
		ui.Column().Key("bots-config-wrap-"+id).
			Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MinWidth(0)).
			Hidden(func() bool { return ws.tab.Get() != tabConfig }).
			Children(func() { newConfigForm(p, id).build() })
	})
}

type chatKey struct {
	sessionID string
	name      string
}

func (p *pageCtrl) buildChat(id string) {
	ws := p.ws
	ui.DynamicOn(func() chatKey {
		b, _ := ws.readBot(id)
		return chatKey{sessionID: b.SessionID, name: b.Name}
	}, func(k chatKey) {
		if k.sessionID == "" || p.deps.BuildChat == nil {
			p.buildChatUnavailable()
			return
		}
		p.deps.BuildChat(ChatSpec{
			SessionID:   k.sessionID,
			Placeholder: ui.Untrack(func() string { return locales.BotsChatPlaceholder(k.name) }),
			EmptySlot:   func() { p.buildChatEmpty(id) },
			Unavailable: p.buildChatUnavailable,
		})
	})
}

// buildChatEmpty 是还没聊过时的对话区：大头像、名字和描述。
func (p *pageCtrl) buildChatEmpty(id string) {
	r := theme.Reader()
	ws := p.ws
	bot := func() botRecord { return ws.readRecord(id) }
	ui.Column().Key("bots-chat-empty-"+id).Style(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space10), s.Padding(theme.Space24),
	).Children(func() {
		buildAvatar("bots-chat-empty-av-"+id, p.deps, func() string { return bot().Avatar }, chatAvatarSize)
		ui.Text(func() string { return bot().Name }).Style(
			s.FontSize(16), s.FontWeight(theme.WeightSemibold), s.TextAlign(s.Center),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		)
		ui.Show(func() bool { return bot().Description != "" }, func() {
			ui.Text(func() string { return bot().Description }).Style(
				s.FontSize(theme.FontSmall), s.LineHeight(1.5), s.TextAlign(s.Center), s.MaxWidth(420),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
		})
	})
}

func (p *pageCtrl) buildChatUnavailable() {
	r := theme.Reader()
	ui.Column().Key("bots-chat-missing").Style(
		s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(theme.Space24),
	).Children(func() {
		ui.Text(locales.BotsChatUnavailable).Style(
			s.FontSize(theme.FontSmall), s.TextAlign(s.Center),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		)
	})
}
