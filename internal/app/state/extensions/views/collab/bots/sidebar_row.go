// sidebar_row.go 渲染「智能体」左栏的单个智能体行与右键菜单（智能体和群组共用）。
// 第一行是头像、名称、静音标记和时间；第二行按「等你确认 > 回复中 > 出错了 > 最近一句话 > 描述」显示，
// 未读时名称加粗，不用圆点；静音的不加粗。
package bots

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const sidebarAvatarSize = 30

// rowMenu 记录右键菜单的目标（智能体或群组 ID）与弹出位置；BotID 为空表示关闭。
type rowMenu struct {
	BotID string
	Point ui.Point
}

func (ctrl *sidebarCtrl) buildRow(id string) {
	r := theme.Reader()
	ws, deps := ctrl.ws, ctrl.deps
	bot := func() botRecord { return ws.readRecord(id) }
	metaMemo := ui.NewMemoFunc(func() sessionMeta { return deps.meta(bot().SessionID) }, func(a, b sessionMeta) bool { return a == b })
	active := func() bool { return ws.selected.Get() == id }
	unread := func() bool { return !active() && ws.unread(id, metaMemo.Get()) }
	hovered := ui.NewSignal(false)

	row := action.RowSurface(primitive.ClickableBoxSpec{
		Key:              "bots-row-" + id,
		Label:            func() string { return bot().Name },
		Tooltip:          func() string { return bot().Description },
		TooltipPlacement: theme.TooltipRight,
		Tone:             primitive.ToneBare,
		Radius:           primitive.RadiusBtn,
		Padding:          s.Padding(6, 8, 6, 8),
		Selected:         active,
		OnHover:          func(in bool) { hovered.Set(in) },
		ExtraStyle: []s.Attr{
			s.Dynamic(func() s.Attr {
				cur := r.Get()
				bg := s.Transparent
				switch hov, act := hovered.Get(), active(); {
				case act && hov:
					bg = cur.Ink.Alpha(theme.Lerp(0.085, 0.14, cur.DarkMix))
				case act:
					bg = cur.Ink.Alpha(theme.Lerp(0.06, 0.11, cur.DarkMix))
				case hov:
					bg = cur.CardHover
				}
				return s.Of(s.Radius(cur.RBtn), s.Background(bg))
			}),
			theme.HoverOf(r),
			theme.LivePressMotion(),
		},
		OnClick: func() { ws.selectBot(id) },
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				buildAvatar("bots-row-av-"+id, deps, func() string { return bot().Avatar }, sidebarAvatarSize)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(func() string { return bot().Name }).Style(
							s.FontSize(13.5), s.MinWidth(0), s.Shrink(1), s.SingleLine(true),
							s.Dynamic(func() s.Attr {
								w := theme.WeightRegular
								if unread() || active() {
									w = theme.WeightSemibold
								}
								return s.Of(s.FontWeight(w), s.TextColor(r.Get().Ink))
							}),
						)
						ui.Show(func() bool { return bot().Muted }, func() {
							ui.Icon(icons.BellOff).Label(locales.BotsMuted).Style(
								s.Width(11), s.Height(11), s.NoShrink(true),
								s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted })),
							)
						})
						ui.Box().Style(s.Grow(1))
						ui.Text(func() string {
							return formatWhen(lastActivity(bot(), metaMemo.Get()), nowFunc())
						}).Style(
							s.FontSize(11), s.NoShrink(true), s.SingleLine(true), s.FontFeatures("tnum"),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
						)
					})
					ui.Text(func() string { return secondLine(bot(), metaMemo.Get()) }).Style(
						s.FontSize(11.5), s.SingleLine(true), s.MinWidth(0),
						s.Dynamic(func() s.Attr {
							cur := r.Get()
							switch botStatus(bot(), metaMemo.Get()) {
							case statusAwaiting:
								return s.TextColor(cur.Accent)
							case statusFailed:
								return s.TextColor(cur.Danger)
							default:
								return s.TextColor(cur.InkMuted)
							}
						}),
					)
				})
			})
		},
	})
	row.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 1 {
			ctrl.menu.Set(rowMenu{BotID: id, Point: ev.Window})
		}
	})
	openByKey := func() {
		b := row.Bounds()
		ctrl.menu.Set(rowMenu{BotID: id, Point: ui.Point{X: b.X + b.W/2, Y: b.Y + b.H}})
	}
	row.OnShortcut(0, ui.KeyContextMenu, openByKey)
	row.OnShortcut(ui.Shift, ui.KeyF10, openByKey)
}

// secondLine 返回左栏第二行文字：状态优先，其次最近一句话，最后退回描述。
func secondLine(b botRecord, m sessionMeta) string {
	switch botStatus(b, m) {
	case statusAwaiting:
		return locales.BotsStatusAwaiting()
	case statusReplying:
		return locales.BotsStatusReplying()
	case statusFailed:
		return locales.BotsStatusFailed()
	}
	if m.Preview != "" {
		return plainLine(m.Preview)
	}
	return b.Description
}

// buildRowMenu 托管左栏右键菜单：智能体和群组都是置顶、静音、删除，改名在「配置」里。
func (ctrl *sidebarCtrl) buildRowMenu() {
	ws := ctrl.ws
	closeMenu := func() { ctrl.menu.Set(rowMenu{}) }
	ui.DynamicOn(ctrl.menu.Get, func(m rowMenu) {
		if m.BotID == "" {
			return
		}
		var (
			name string
			acts rowActions
		)
		if g, ok := ws.groupByID(m.BotID); ok {
			name = g.Name
			acts = rowActions{
				pinned: g.Pinned, muted: g.Muted,
				setPinned: func(v bool) { ws.patchGroup(groupPatch{ID: g.ID, Pinned: &v}, nil) },
				setMuted:  func(v bool) { ws.patchGroup(groupPatch{ID: g.ID, Muted: &v}, nil) },
				remove:    func() { ws.groupDelete.Set(g.ID) },
			}
		} else if b, ok := ws.botByID(m.BotID); ok {
			name = b.Name
			acts = rowActions{
				pinned: b.Pinned, muted: b.Muted,
				setPinned: func(v bool) { ws.patchBot(botPatch{ID: b.ID, Pinned: &v}, nil) },
				setMuted:  func(v bool) { ws.patchBot(botPatch{ID: b.ID, Muted: &v}, nil) },
				remove:    func() { ws.deleteTarget.Set(b.ID) },
			}
		} else {
			return
		}
		overlay.Popover(overlay.PopoverSpec{
			Key:       "bots-row-menu",
			FromPoint: true,
			Point:     m.Point,
			Placement: overlay.PlacementBottom,
			Align:     overlay.AlignStart,
			Width:     overlay.PopoverWidthCompact,
			Surface:   overlay.SurfaceMenu,
			Role:      ui.RoleMenu,
			Label:     func() string { return name },
			OnClose:   closeMenu,
			Body:      func(_ ui.Element) { acts.build(closeMenu) },
		})
	})
}

// rowActions 是左栏行菜单的三个操作，智能体与群组共用。
type rowActions struct {
	pinned, muted       bool
	setPinned, setMuted func(bool)
	remove              func()
}

func (a rowActions) build(closeMenu func()) {
	pinTitle, muteTitle := locales.BotsMenuPin(), locales.BotsMenuMute()
	if a.pinned {
		pinTitle = locales.BotsMenuUnpin()
	}
	if a.muted {
		muteTitle = locales.BotsMenuUnmute()
	}
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:   "bots-row-menu-pin",
		Title: pinTitle,
		Icon:  icons.Pin,
		OnClick: func() {
			closeMenu()
			a.setPinned(!a.pinned)
		},
	})
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:   "bots-row-menu-mute",
		Title: muteTitle,
		Icon:  icons.BellOff,
		OnClick: func() {
			closeMenu()
			a.setMuted(!a.muted)
		},
	})
	overlay.MenuSeparator()
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:    "bots-row-menu-delete",
		Title:  locales.CommonDelete(),
		Icon:   icons.Trash2,
		Danger: true,
		OnClick: func() {
			closeMenu()
			a.remove()
		},
	})
}
