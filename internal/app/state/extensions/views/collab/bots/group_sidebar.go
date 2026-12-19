// group_sidebar.go 渲染「拍档」左栏的「群组」分区：分区标题带「+」新建群组；每行由宿主的 ListRow 绘制，
// 与会话列表同款，叠放头像、群名、时间，悬停卡片列出工作项目，优先显示「某某回复中…」，其次是最后一条消息。
// 悬停浮出置顶、归档与「更多」，同一段里可以拖拽排序；归档的群收在分区末尾的「已归档」里，点开才列出。
package bots

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/pluginsurface"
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
