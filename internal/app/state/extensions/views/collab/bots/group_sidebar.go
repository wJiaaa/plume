// group_sidebar.go 渲染 Bots 左栏的「群组」分区：分区标题带「+」新建群组，每行是叠放头像、群名、时间，
// 第二行优先显示「某某回复中…」，其次是最后一条消息；未读时群名加粗，静音的群带铃铛图标且不加粗。
package bots

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (ctrl *sidebarCtrl) buildGroupSection() {
	r := theme.Reader()
	ws := ctrl.ws
	ids := ui.NewMemoFunc(func() []string {
		_ = ws.groupsRev.Get()
		return sortedGroupIDs(ws.groups, ws.query.Get())
	}, slices.Equal)
	// 有群，或者还没搜索且已有 2 个智能体可以建群时，才显示分区标题。
	shown := func() bool {
		_ = ws.groupsRev.Get()
		if len(ids.Get()) > 0 {
			return true
		}
		return ws.groupsLoaded && ws.query.Get() == "" && len(ws.readBots()) >= minMembers
	}
	ui.Show(shown, func() {
		ui.Row().Key("bots-groups-hdr").Style(
			s.Width(s.Fill), s.Padding(14, 2, 4, 8), s.Align(s.Center), s.Gap(4),
		).Children(func() {
			ui.Text(locales.BotsSectionGroups).Style(
				s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.Grow(1),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
			action.IconButton(action.IconSpec{
				Key:      "bots-groups-new",
				Icon:     icons.Plus,
				Label:    locales.BotsNewGroup,
				Size:     22,
				IconSize: 13,
				Disabled: func() bool { return len(ws.readBots()) < minMembers },
				OnClick:  func() { ws.newGroup.Set(true) },
			})
		})
	})
	ui.For(ids, func(id string) string { return id }, ctrl.buildGroupRow)
}

func (ctrl *sidebarCtrl) buildGroupRow(id string) {
	r := theme.Reader()
	ws, deps := ctrl.ws, ctrl.deps
	group := func() groupRecord { return ws.readGroup(id) }
	active := func() bool { return ws.selected.Get() == id }
	unread := func() bool { return !active() && ws.groupUnread(group()) }
	hovered := ui.NewSignal(false)
	row := action.RowSurface(primitive.ClickableBoxSpec{
		Key:      "bots-grow-" + id,
		Label:    func() string { return group().Name },
		Tone:     primitive.ToneBare,
		Radius:   primitive.RadiusBtn,
		Padding:  s.Padding(6, 8, 6, 8),
		Selected: active,
		OnHover:  func(in bool) { hovered.Set(in) },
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
		OnClick: func() { ws.selectGroup(id) },
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				buildAvatarPile("bots-grow-pile-"+id, deps, func() []string { return pileKeys(ws, group()) }, sidebarAvatarSize,
					func(cur theme.Palette) s.Color { return cur.Sidebar })
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(func() string { return group().Name }).Style(
							s.FontSize(13.5), s.MinWidth(0), s.Shrink(1), s.SingleLine(true),
							s.Dynamic(func() s.Attr {
								w := theme.WeightRegular
								if unread() || active() {
									w = theme.WeightSemibold
								}
								return s.Of(s.FontWeight(w), s.TextColor(r.Get().Ink))
							}),
						)
						ui.Show(func() bool { return group().Muted }, func() {
							ui.Icon(icons.BellOff).Label(locales.BotsMuted).Style(
								s.Width(11), s.Height(11), s.NoShrink(true),
								s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted })),
							)
						})
						ui.Box().Style(s.Grow(1))
						ui.Text(func() string {
							g := group()
							return formatWhen(max(g.LastAt, g.CreatedAt), nowFunc())
						}).Style(
							s.FontSize(11), s.NoShrink(true), s.SingleLine(true), s.FontFeatures("tnum"),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
						)
					})
					ui.Text(func() string { return ctrl.groupSecondLine(group()) }).Style(
						s.FontSize(11.5), s.SingleLine(true), s.MinWidth(0),
						s.Dynamic(func() s.Attr {
							cur := r.Get()
							if st, _ := ctrl.groupStatus(group()); st == statusAwaiting {
								return s.TextColor(cur.Accent)
							}
							return s.TextColor(cur.InkMuted)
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

// groupStatus 返回群行的状态：有成员等你审批时是等你确认，否则有人在跑就是回复中，并带上第一个回复者的名字。
// 群成员会话专属于这个群，所以它在跑就是在群里回复。
func (ctrl *sidebarCtrl) groupStatus(g groupRecord) (rowStatus, string) {
	replying := ""
	for _, m := range g.Members {
		l := ctrl.deps.live(m.SessionID)
		if l.AwaitingApproval {
			return statusAwaiting, ""
		}
		if l.Running && replying == "" {
			replying = ctrl.ws.botName(m.BotID)
		}
	}
	if replying != "" {
		return statusReplying, replying
	}
	return statusIdle, ""
}

// groupSecondLine 返回群行第二行：有成员等你审批时是「等你确认」，有人回复时是谁在回复，
// 否则是最后一条消息，再没有就显示人数。
func (ctrl *sidebarCtrl) groupSecondLine(g groupRecord) string {
	switch st, name := ctrl.groupStatus(g); st {
	case statusAwaiting:
		return locales.BotsStatusAwaiting()
	case statusReplying:
		return locales.BotsGroupReplying(name)
	}
	if g.LastPreview == "" {
		return locales.BotsGroupMembers(len(g.Members))
	}
	author := locales.BotsYou()
	if g.LastAuthor != authorUser {
		if author = ctrl.ws.botName(g.LastAuthor); author == "" {
			author = locales.BotsFormerMember()
		}
	}
	return locales.BotsGroupPreview(author, plainLine(g.LastPreview))
}
