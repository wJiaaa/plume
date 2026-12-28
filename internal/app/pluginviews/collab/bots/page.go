// page.go 提供拍档主区入口 BuildPage：空状态，或选中拍档的「对话 | 配置」原地切换；新建走弹窗。
// 拍档和群组共用的配置弹窗外框也在这里。
package bots

import (
	"encoding/json"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	headerHeight     = 40
	headerAvatarSize = 24
	chatAvatarSize   = 64
	emptyIconSize    = 32
)

type pageMode int

const (
	modeLoading pageMode = iota
	modeError
	modeEmpty
	modeBot
	modeGroup
)

type pageKey struct {
	mode pageMode
	id   string
}

type pageCtrl struct {
	ws       *botsWorkspace
	deps     hostKit
	view     pluginsurface.View
	disposed bool
	// tabReveal 在「对话 | 配置」切换时淡入下面的内容，由 watchReveals 触发。
	tabReveal *motion.ContentReveal
}

// BuildPage 渲染「拍档」主区并托管删除确认。须在 MyGo UI 主线程调用；deps 包含宿主通用能力与拍档专属头像依赖。
func BuildPage(v pluginsurface.View, deps Deps) {
	c := ui.Current()
	kit := hostKit{deps}
	ws, release := acquireWorkspace(v, kit)
	p := &pageCtrl{ws: ws, deps: kit, view: v}
	unsubFocus := func() {}
	if v.Subscribe != nil {
		unsubFocus = v.Subscribe(func(topic string, payload json.RawMessage) {
			if p.disposed || topic != "host.focus_session" {
				return
			}
			if sid := parseFocusSessionID(payload); sid != "" {
				FocusSession(v.WindowID, sid)
			}
		})
	}
	ui.OnCleanup(func() {
		p.disposed = true
		unsubFocus()
		release()
	})
	initFocusSID := parseFocusSessionID(v.InitialContext)
	// 首屏拉取放到 Post 里，避免构建体同步回调写信号；页面每次挂载都刷新一次列表。
	if c != nil {
		c.Post(func() {
			if !p.disposed {
				if initFocusSID != "" {
					FocusSession(v.WindowID, initFocusSID)
				}
				ws.requestLoad()
				ws.requestGroups()
			}
		})
	}
	p.watchSeen(c)
	p.watchPanel(c)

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
			case modeBot:
				p.buildBot(k.id)
			case modeGroup:
				p.buildGroup(k.id)
			}
		})
	})
	p.buildNewBotDialog()
	p.buildDeleteDialog()
	p.buildGroupDeleteDialog()
	p.buildNewGroupDialog()
}

func parseFocusSessionID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var payload struct {
		FocusSessionID string `json:"focusSessionId"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.FocusSessionID)
}

// watchReveals 让主区切换时淡入，和 Plume 切换会话一致：换拍档或群组时整页淡入，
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
	_ = ws.groupsRev.Get()
	sel := ws.selected.Get()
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

// watchSeen 在页面显示期间把选中拍档或群组的进度记为已读，左栏据此取消加粗。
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
	ui.Column().Key("bots-load-error").Style(
		s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space12), s.Padding(theme.Space24),
	).Children(func() {
		ui.Text(func() string { return locales.BotsLoadFailed(p.ws.loadErr.Get()) }).Style(
			s.FontSize(theme.FontSmall), s.LineHeight(1.5), s.TextAlign(s.Center),
			s.TextColor(s.Palette.TextMuted),
		)
		action.Button(action.ButtonSpec{
			Key:     "bots-load-retry",
			Label:   locales.CommonRetry,
			Tone:    action.ToneOutline,
			OnClick: p.ws.requestLoad,
		})
	})
}

// buildEmptyState 渲染还没有拍档时的主区：基座空态组件，拍档图标、一句引导和「新建拍档」按钮。
func (p *pageCtrl) buildEmptyState() {
	feedback.EmptyState(feedback.EmptySpec{
		Key:      "bots-empty",
		Icon:     icons.Orbit,
		IconSize: emptyIconSize,
		Title:    locales.BotsEmptyTitle,
		Actions: func() {
			action.Button(action.ButtonSpec{
				Key:     "bots-empty-new",
				Label:   locales.BotsNewAgent,
				Icon:    icons.Plus,
				Tone:    action.TonePrimary,
				Size:    action.SizeLG,
				OnClick: p.ws.openNewBot,
			})
		},
	})
}

// BuildTopHeader 在主窗口顶行左段渲染当前拍档或群聊的页头，与 BuildPage 共享同一份工作区信号，
// 使切换拍档/群聊、改名与成员变更同帧更新；空状态、加载中与加载失败时不渲染内容。
func BuildTopHeader(v pluginsurface.View, deps Deps) {
	kit := hostKit{deps}
	ws, release := acquireWorkspace(v, kit)
	p := &pageCtrl{ws: ws, deps: kit, view: v}
	ui.OnCleanup(func() {
		p.disposed = true
		release()
	})
	ui.DynamicOn(p.key, func(k pageKey) {
		switch k.mode {
		case modeBot:
			p.buildHeader(k.id, true)
		case modeGroup:
			p.buildGroupHeader(k.id, true)
		}
	})
}

// buildHeader 渲染拍档页头：24px 头像（可点击打开配置）、名称与配置齿轮（含待确认技能角标）。
// hosted 为真时挂在主窗口 40px 顶行内，否则作为页内回退顶栏（供未挂载主窗口外壳的包级测试使用）。
func (p *pageCtrl) buildHeader(id string, hosted bool) {
	ws := p.ws
	name := func() string { return ws.readRecord(id).Name }
	avatarKey := func() string { return ws.readRecord(id).Avatar }
	rowStyle := []s.Attr{s.Gap(6), s.Align(s.Center), s.MinWidth(0), s.Overflow(s.Clip)}
	if hosted {
		rowStyle = append(rowStyle, s.Grow(1), s.Height(s.Fill))
	} else {
		rowStyle = append(rowStyle, s.Width(s.Fill), s.Height(headerHeight), s.Padding(0, theme.Space16), s.NoShrink(true))
	}
	row := ui.Row().Key("bots-hdr-" + id).Style(rowStyle...)
	if hosted {
		row.DragWindow()
	}
	row.Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        "bots-hdr-avatar-" + id,
			Label:      func() string { return strings.TrimSpace(name() + " " + locales.BotsTabConfig()) },
			Tone:       primitive.ToneGhost,
			Radius:     primitive.RadiusPill,
			Width:      headerAvatarSize,
			Height:     headerAvatarSize,
			ShrinkZero: true,
			Align:      s.Center,
			Justify:    s.Center,
			OnClick:    func() { ws.tab.Set(tabConfig) },
			Children: func(primitive.InteractiveState) {
				buildAvatar("bots-hdr-av-"+id, p.deps, avatarKey, headerAvatarSize)
			},
		})
		ui.Text(name).Style(
			s.FontSize(p.deps.fontSize), s.FontWeight(theme.WeightRegular), s.Shrink(1), s.MinWidth(0), s.SingleLine(true),
			s.TextColor(s.Palette.Text),
		)
		ui.Spacer().Style(s.MinWidth(4))
		// 有待确认的技能草稿时，按钮带数字角标，无障碍名称也写明条数。
		configLabel := func() string {
			if n := ws.readRecord(id).PendingSkills; n > 0 {
				return locales.BotsTabConfigPending(n)
			}
			return locales.BotsTabConfig()
		}
		action.IconButton(action.IconSpec{
			Key:        "bots-hdr-config-" + id,
			Icon:       icons.Settings,
			Label:      configLabel,
			Tooltip:    configLabel,
			Size:       28,
			IconSize:   15,
			ShrinkZero: true,
			Badge:      func() int { return ws.readRecord(id).PendingSkills },
			OnClick:    func() { ws.tab.Set(tabConfig) },
		})
	})
}

// buildBot 渲染选中拍档：正文是对话；配置在弹窗里，关掉弹窗就回到对话，聊天滚动位置不受影响。
func (p *pageCtrl) buildBot(id string) {
	ws := p.ws
	if !p.deps.HostedHeader {
		p.buildHeader(id, false)
	}
	ui.Column().Key("bots-body-"+id).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MinWidth(0), p.tabReveal.OpacityAttr()).Children(func() {
		p.buildChat(id)
	})
	ui.Show(func() bool { return ws.tab.Get() == tabConfig }, func() {
		name := func() string { return ws.readRecord(id).Name }
		p.buildConfigDialog("bots-cfg-dialog-"+id, botConfigMaxH, name, func() { newConfigForm(p, id).build() })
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
		if k.sessionID == "" || p.deps.Chat == nil {
			buildChatUnavailable()
			return
		}
		// 模型和权限以配置为准：输入框只读显示模型，不放权限开关，免得两处设置对不上。
		p.deps.Chat(chatSpec{
			SessionID:      k.sessionID,
			Placeholder:    ui.Untrack(func() string { return locales.BotsChatPlaceholder(k.name) }),
			EmptySlot:      func() { p.buildChatEmpty(id) },
			AboveComposer:  func() { p.buildAboveComposer(id) },
			Unavailable:    buildChatUnavailable,
			Model:          func() string { return ws.readRecord(id).Model },
			ModelTip:       locales.BotsModelTip(),
			HidePermission: true,
		})
	})
}

// buildAboveComposer 是私聊输入框上方的一栏：它提的技能草稿，以及别处没人处理的请求。
func (p *pageCtrl) buildAboveComposer(id string) {
	p.buildDraftCard(id)
	p.buildOtherRequests(id)
}

// buildOtherRequests 在私聊输入框上方接住别处没人处理的请求（比如群里的拍档要批准），不让非对话页底部的浮条压住输入框。
// 这位拍档自己会话的请求由对话窗格自己处理，这里不接。
func (p *pageCtrl) buildOtherRequests(id string) {
	if p.deps.Requests == nil {
		return
	}
	// 和技能草稿卡一样居中、限宽，跟输入框对齐；没有请求时不占地方。
	ui.Row().Key("bots-dm-requests-dock-"+id).Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(0, 16)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(chatColumnMaxWidth)).Children(func() {
			p.deps.Requests(pluginsurface.RequestsSpec{
				Key:        "bots-dm-requests-" + id,
				SessionIDs: func() []string { return nil },
				Source:     func(sid string) string { return p.ws.otherGroupSource("", sid) },
				Others:     true,
			})
		})
	})
}

// buildChatEmpty 是还没聊过时的对话区：大头像、名字和描述。
func (p *pageCtrl) buildChatEmpty(id string) {
	ws := p.ws
	bot := func() botRecord { return ws.readRecord(id) }
	ui.Column().Key("bots-chat-empty-"+id).Style(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space10), s.Padding(theme.Space24),
	).Children(func() {
		buildAvatar("bots-chat-empty-av-"+id, p.deps, func() string { return bot().Avatar }, chatAvatarSize)
		ui.Text(func() string { return bot().Name }).Style(
			s.FontSize(16), s.FontWeight(theme.WeightSemibold), s.TextAlign(s.Center),
			s.TextColor(s.Palette.Text),
		)
		ui.Show(func() bool { return bot().Description != "" }, func() {
			ui.Text(func() string { return bot().Description }).Style(
				s.FontSize(theme.FontSmall), s.LineHeight(1.5), s.TextAlign(s.Center), s.MaxWidth(420),
				s.TextColor(s.Palette.TextMuted),
			)
		})
	})
}

// buildChatUnavailable 是会话不可用（已删除或不归拍档所有）时的占位。
func buildChatUnavailable() {
	ui.Column().Key("bots-chat-missing").Style(
		s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(theme.Space24),
	).Children(func() {
		ui.Text(locales.BotsChatUnavailable).Style(
			s.FontSize(theme.FontSmall), s.TextAlign(s.Center),
			s.TextColor(s.Palette.TextMuted),
		)
	})
}

// buildConfigDialog 把拍档或群组的配置表单放进弹窗：标题是「配置」和名字，表单在弹窗里滚动，点「完成」、Esc 或空白处关掉就回到对话。
func (p *pageCtrl) buildConfigDialog(key string, maxH float32, name func() string, body func()) {
	r := theme.Reader()
	win := ui.Current().Size()
	ws := p.ws
	closeDialog := func() { ws.tab.Set(tabChat) }
	overlay.ModalDialog(overlay.ModalDialogSpec{
		DialogKey: key,
		Label:     locales.BotsTabConfig,
		Width:     configDialogWidth,
		EstHeight: maxH,
		OnClose:   closeDialog,
		Body: func() {
			// 弹窗高度取 maxH 与窗口高度留白后的较小值，表单在里面滚动。
			height := func() s.Length { return s.Px(max(float32(320), min(maxH, win.Get().Height-96))) }
			// 底色和设置弹窗一样，表单分组是上面的白卡。
			ui.Column().Style(
				s.Width(s.Fill), s.Height(height), s.Shrink(1), s.MinHeight(0),
				s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.SettingsBg })),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center), s.Padding(theme.Space20, theme.Space20, theme.Space8, theme.Space20)).Children(func() {
					ui.Text(locales.BotsTabConfig).Style(
						s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.NoShrink(true),
						s.TextColor(s.Palette.Text),
					)
					ui.Text(name).Style(
						s.FontSize(theme.FontSmall), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
						s.TextColor(s.Palette.TextMuted),
					)
				})
				ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(body)
				ui.Row().Style(
					s.Width(s.Fill), s.Justify(s.End), s.Padding(theme.Space12, theme.Space20, theme.Space16, theme.Space20), s.BorderWidth(1, 0, 0, 0),
					s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
				).Children(func() {
					action.Button(action.ButtonSpec{Key: key + "-done", Label: locales.CommonDone, Tone: action.TonePrimary, OnClick: closeDialog})
				})
			})
		},
	})
}
