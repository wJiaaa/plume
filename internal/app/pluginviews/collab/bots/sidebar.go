// sidebar.go 提供「拍档」左栏入口 BuildSidebar：顶部「新建拍档」胶囊与名称搜索，下方按最近对话排序的拍档列表与群组分区；
// 群组分区支持叠放头像、回复中/等你确认状态、置顶归档与同段拖拽排序。
package bots

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/edgefade"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type sidebarCtrl struct {
	ws       *botsWorkspace
	deps     hostKit
	disposed bool
	searchEl ui.Element
	menu     *ui.Signal[rowMenu]
	// renaming 是改名框的目标（拍档或群组 ID），空表示关闭；renameDraft 是框里的名字。
	renaming, renameDraft *ui.Signal[string]
	// botIDs、groupIDs 是左栏此刻按顺序显示的拍档与没归档的群组，拖拽排序时取同一段的顺序。
	botIDs, groupIDs func() []string
	// archivedOpen 表示「已归档」的群组展开着。
	archivedOpen *ui.Signal[bool]
}

// BuildSidebar 渲染「拍档」左栏。须在 MyGo UI 主线程调用；与 BuildPage 经同窗口共享工作区实时同步。
func BuildSidebar(v pluginsurface.View, host pluginsurface.NativeHost) {
	c := ui.Current()
	deps := hostKit{host}
	r := theme.Reader()
	ws, release := acquireWorkspace(v, deps)
	ctrl := &sidebarCtrl{
		ws: ws, deps: deps, menu: ui.NewSignal(rowMenu{}), renaming: ui.NewSignal(""), renameDraft: ui.NewSignal(""),
		archivedOpen: ui.NewSignal(false),
	}
	ui.OnCleanup(func() {
		ctrl.disposed = true
		release()
	})
	// 首屏拉取放到 Post 里，避免构建体同步回调写信号。
	if c != nil {
		c.Post(func() {
			if ctrl.disposed {
				return
			}
			if !ws.loaded {
				ws.requestLoad()
			}
			if !ws.groupsLoaded {
				ws.requestGroups()
			}
		})
	}

	idsMemo := ui.NewMemoFunc(func() []string {
		_ = ws.listRev.Get()
		return sortedBotIDs(ws.bots, deps.meta, ws.query.Get())
	}, slices.Equal)
	ctrl.botIDs = idsMemo.Get
	scroll := ui.NewScrollState()

	ui.Column().Key("bots-sidebar-root").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0),
	).Children(func() {
		ui.Column().Key("bots-sidebar-top").Style(
			s.Width(s.Fill), s.NoShrink(true), s.Padding(0, 10, 4, 10), s.Gap(6),
		).Children(func() {
			ctrl.buildNewCapsule()
			ctrl.buildSearchBox()
		})
		layout.NativeScroll("bots-list-scroll", scroll, layout.NativeScrollOptions{
			TopInset:    4,
			BottomInset: func() float32 { return 4 },
			OnScrollElement: func(sc ui.Element) {
				edgefade.AttachVerticalScroll(sc, scroll, 14, 22)
			},
		}, func() {
			ui.Column().Key("bots-list").Style(s.Width(s.Fill), s.Padding(6, 10, 8, 10), s.Gap(2)).Children(func() {
				ui.Show(func() bool { return len(idsMemo.Get()) > 0 }, func() {
					ui.Text(locales.BotsSectionAgents).Style(
						s.Padding(4, 8, 6, 8), s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					)
				}, func() {
					ui.Show(ws.readLoaded, func() {
						ui.Text(func() string {
							if ws.query.Get() != "" {
								return locales.BotsNoMatch()
							}
							return locales.BotsSidebarEmpty()
						}).Style(
							s.Padding(24, 8), s.FontSize(13), s.LineHeight(1.6), s.Width(s.Fill), s.TextAlign(s.Center),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
						)
					})
				})
				ui.For(idsMemo, func(id string) string { return id }, func(id string) {
					ctrl.buildRow(id)
				})
				ctrl.buildGroupSection()
			})
		})
	})
	ctrl.buildRowMenu()
	ctrl.buildRenameDialog()
}

func (ctrl *sidebarCtrl) buildNewCapsule() {
	r := theme.Reader()
	lbl := locales.BotsNewAgent
	action.RowSurface(primitive.ClickableBoxSpec{
		Key:     "bots-new-btn",
		Label:   lbl,
		Tone:    primitive.ToneBare,
		Radius:  primitive.RadiusBtn,
		Height:  32,
		Padding: s.Padding(0, 10),
		ExtraStyle: []s.Attr{
			s.Dynamic(func() s.Attr {
				cur := r.Get()
				return s.Of(
					s.Background(cur.Ink.Alpha(theme.Lerp(0.045, 0.06, cur.DarkMix))),
					s.TextColor(cur.Ink),
					s.Hover(s.Background(cur.Ink.Alpha(theme.Lerp(0.08, 0.11, cur.DarkMix)))),
					s.Pressed(s.Background(cur.Elevated)),
					theme.HoverWithAttr(motion.ButtonTransitionSpec(), cur.Animating),
				)
			}),
			theme.LivePressMotionState(),
		},
		OnClick: ctrl.ws.openNewBot,
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				action.AnimatedIconGroup("bots-new-plus", icons.Plus, 15, s.Color{})
				ui.Text(lbl).Style(
					s.FontSize(13.5), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
			})
		},
	})
}

func (ctrl *sidebarCtrl) buildSearchBox() {
	r := theme.Reader()
	ws := ctrl.ws
	box := ui.Row().Key("bots-search-box").Style(
		s.Width(s.Fill), s.Height(30), s.Padding(0, 8), s.Gap(6),
		s.Align(s.Center), s.BorderWidth(1), s.BorderColor(s.Transparent),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn),
				s.Background(cur.Ink.Alpha(theme.Lerp(0.035, 0.08, cur.DarkMix))),
				s.Hover(s.Background(cur.Ink.Alpha(theme.Lerp(0.05, 0.105, cur.DarkMix)))),
				s.FocusWithin(
					s.Background(cur.Ink.Alpha(theme.Lerp(0.06, 0.12, cur.DarkMix))),
					s.BorderColor(cur.Accent.Alpha(theme.Lerp(0.45, 0.55, cur.DarkMix))),
				),
			)
		}),
		theme.HoverOf(r),
	)
	box.Children(func() {
		ui.Icon(icons.Search).Style(
			s.Width(13.5), s.Height(13.5), s.NoShrink(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
		)
		ui.TextInputBase(ws.query).
			Placeholder(locales.BotsSearchPlaceholder).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEscape && ws.query.Peek() != "" {
					k.SetText("")
					return true
				}
				return false
			}).
			Key("bots-search-in").
			Label(locales.BotsSearchPlaceholder).
			Style(
				s.FontSize(12.5), s.Grow(1), s.MinWidth(0),
				s.PlaceholderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			).
			ContextMenu(theme.EditContextMenu).
			Ref(&ctrl.searchEl)
		ui.Show(func() bool { return ws.query.Get() != "" }, func() {
			action.IconButton(action.IconSpec{
				Key:      "bots-search-clr",
				Icon:     icons.Close,
				Label:    locales.CommonClearSearch,
				Tooltip:  locales.CommonClearSearch,
				Size:     22,
				IconSize: 13,
				OnClick: func() {
					ws.query.Set("")
					if ctrl.searchEl.Valid() {
						ctrl.searchEl.Focus()
					}
				},
			})
		})
	})
}

func (ctrl *sidebarCtrl) buildGroupSection() {
	r := theme.Reader()
	ws := ctrl.ws
	ids := ui.NewMemoFunc(func() []string {
		_ = ws.groupsRev.Get()
		return sortedGroupIDs(ws.groups, ws.query.Get())
	}, slices.Equal)
	ctrl.groupIDs = ids.Get
	archived := ui.NewMemoFunc(func() []string {
		_ = ws.groupsRev.Get()
		return archivedGroupIDs(ws.groups, ws.query.Get())
	}, slices.Equal)
	// 有群，或者还没搜索且已有拍档时显示分区标题；拍档不够 2 个时可在建群弹窗里直接新建。
	shown := func() bool {
		_ = ws.groupsRev.Get()
		if len(ids.Get()) > 0 || len(archived.Get()) > 0 {
			return true
		}
		return ws.groupsLoaded && ws.query.Get() == "" && len(ws.readBots()) > 0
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
				OnClick:  func() { ws.newGroup.Set(true) },
			})
		})
	})
	ui.For(ids, func(id string) string { return id }, ctrl.buildGroupRow)
	ui.Show(func() bool { return len(archived.Get()) > 0 }, func() {
		action.Button(action.ButtonSpec{
			Key:         "bots-groups-archived",
			Label:       func() string { return locales.BotsArchivedGroups(len(archived.Get())) },
			Icon:        icons.Archive,
			Tone:        action.ToneGhost,
			Size:        action.SizeXS,
			HasExpanded: true,
			Expanded:    ctrl.archivedOpen.Get,
			OnClick:     func() { ctrl.archivedOpen.Set(!ctrl.archivedOpen.Peek()) },
		})
		ui.Show(ctrl.archivedOpen.Get, func() {
			ui.For(archived, func(id string) string { return id }, ctrl.buildGroupRow)
		})
	})
}

func (ctrl *sidebarCtrl) buildGroupRow(id string) {
	ws, deps := ctrl.ws, ctrl.deps
	if deps.ListRow == nil {
		return
	}
	group := func() groupRecord { return ws.readGroup(id) }
	active := func() bool { return ws.selected.Get() == id }
	// 归档的群在「已归档」里另起一行，不参与排序。
	var drag *pluginsurface.ListRowDrag
	if !ui.Untrack(group).Archived {
		drag = &pluginsurface.ListRowDrag{
			Group: "groups", ID: id,
			IDs: func() []string {
				return ctrl.dragSegment(ctrl.groupIDs, id, func(x string) bool { return ws.readGroup(x).Pinned })
			},
			OnReorder: func(ids []string) { ws.reorder(rpcReorderGroups, ids) },
		}
	}
	deps.ListRow(pluginsurface.ListRowSpec{
		Key:   "bots-grow-" + id,
		Title: func() string { return group().Name },
		Card: func() pluginsurface.ListRowCard {
			g := group()
			return pluginsurface.ListRowCard{
				Title: g.Name, UpdatedAt: max(g.LastAt, g.CreatedAt), Folder: ctrl.groupProjects(g), Summary: ctrl.groupSecondLine(g),
			}
		},
		Pinned:    func() bool { return group().Pinned },
		OnPin:     func(v bool) { ws.patchGroup(groupPatch{ID: id, Pinned: &v}, nil) },
		Archived:  func() bool { return group().Archived },
		OnArchive: func(v bool) { ws.patchGroup(groupPatch{ID: id, Archived: &v}, nil) },
		Drag:      drag,
		Leading: func() {
			buildAvatarPile("bots-grow-pile-"+id, deps, func() []string { return pileKeys(ws, group()) }, sidebarAvatarSize,
				func(cur theme.Palette) s.Color { return cur.Sidebar })
		},
		Status: func() pluginsurface.RowStatus {
			st, _ := ctrl.groupStatus(group())
			return listStatus(st, !active() && ws.groupUnread(group()))
		},
		UpdatedAt: func() int64 {
			g := group()
			return max(g.LastAt, g.CreatedAt)
		},
		Selected: active,
		OnClick:  func() { ws.selectGroup(id) },
		OnMenu:   func(at ui.Point) { ctrl.menu.Set(rowMenu{BotID: id, Point: at}) },
	})
}

// groupProjects 返回群的工作项目名，用「·」连起来；没有项目时为空。
func (ctrl *sidebarCtrl) groupProjects(g groupRecord) string {
	names := make([]string, 0, len(g.Projects))
	for _, pj := range g.Projects {
		names = append(names, ctrl.ws.projectName(g.ID, pj.Dir))
	}
	return strings.Join(names, " · ")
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
