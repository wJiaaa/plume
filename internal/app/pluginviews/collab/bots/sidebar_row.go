// sidebar_row.go 渲染「拍档」左栏的单个拍档行与右键菜单（拍档和群组共用）。
// 行本身由宿主的 NativeHost.ListRow 绘制，与主对话的会话列表同款：状态点、头像、名称、时间，
// 悬停浮出置顶与「更多」、弹出悬停卡片（状态或最近一句话），右键弹菜单，同一段里可以拖拽排序。
package bots

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
)

const sidebarAvatarSize = 18

// rowMenu 记录右键菜单的目标（拍档或群组 ID）与弹出位置；BotID 为空表示关闭。
type rowMenu struct {
	BotID string
	Point ui.Point
}

func (ctrl *sidebarCtrl) buildRow(id string) {
	ws, deps := ctrl.ws, ctrl.deps
	if deps.ListRow == nil {
		return
	}
	bot := func() botRecord { return ws.readRecord(id) }
	metaMemo := ui.NewMemoFunc(func() sessionMeta { return deps.meta(bot().SessionID) }, func(a, b sessionMeta) bool { return a == b })
	active := func() bool { return ws.selected.Get() == id }
	deps.ListRow(pluginsurface.ListRowSpec{
		Key:   "bots-row-" + id,
		Title: func() string { return bot().Name },
		Card: func() pluginsurface.ListRowCard {
			b, m := bot(), metaMemo.Get()
			return pluginsurface.ListRowCard{Title: b.Name, UpdatedAt: lastActivity(b, m), Summary: secondLine(b, m)}
		},
		Leading: func() { buildAvatar("bots-row-av-"+id, deps, func() string { return bot().Avatar }, sidebarAvatarSize) },
		Status: func() pluginsurface.RowStatus {
			return listStatus(botStatus(bot(), metaMemo.Get()), !active() && ws.unread(id, metaMemo.Get()))
		},
		UpdatedAt: func() int64 { return lastActivity(bot(), metaMemo.Get()) },
		Selected:  active,
		OnClick:   func() { ws.selectBot(id) },
		OnMenu:    func(at ui.Point) { ctrl.menu.Set(rowMenu{BotID: id, Point: at}) },
		Pinned:    func() bool { return bot().Pinned },
		OnPin:     func(v bool) { ws.patchBot(botPatch{ID: id, Pinned: &v}, nil) },
		Drag: &pluginsurface.ListRowDrag{
			Group: "bots", ID: id,
			IDs: func() []string {
				return ctrl.dragSegment(ctrl.botIDs, id, func(x string) bool { return ws.readRecord(x).Pinned })
			},
			OnReorder: func(ids []string) { ws.reorder(rpcReorderBots, ids) },
		},
	})
}

// dragSegment 返回 ids 里与 id 同在置顶段或非置顶段的那一段：两段各自排序，不能互相拖过界。搜索时不让拖。
func (ctrl *sidebarCtrl) dragSegment(ids func() []string, id string, pinned func(string) bool) []string {
	if ctrl.ws.query.Peek() != "" || ids == nil {
		return nil
	}
	want := pinned(id)
	var out []string
	for _, x := range ui.Untrack(ids) {
		if pinned(x) == want {
			out = append(out, x)
		}
	}
	return out
}

const (
	rpcReorderBots   = "bots"
	rpcReorderGroups = "groups"
)

// reorder 先在本地按拖出来的顺序写上位置，让列表立刻换位，再交给插件存下；存失败时重新拉取列表还原。
func (ws *botsWorkspace) reorder(kind string, ids []string) {
	pos := make(map[string]int, len(ids))
	for i, id := range ids {
		pos[id] = i + 1
	}
	if kind == rpcReorderGroups {
		for i := range ws.groups {
			if n := pos[ws.groups[i].ID]; n > 0 {
				ws.groups[i].Order = n
			}
		}
		ws.groupsRev.Set(ws.groupsRev.Peek() + 1)
	} else {
		for i := range ws.bots {
			if n := pos[ws.bots[i].ID]; n > 0 {
				ws.bots[i].Order = n
			}
		}
		ws.listRev.Set(ws.listRev.Peek() + 1)
	}
	callRPC(ws.rpcView(), rpcReorder, map[string]any{"kind": kind, "ids": ids}, func(_ json.RawMessage, err error) {
		if err == nil {
			return
		}
		if kind == rpcReorderGroups {
			ws.requestGroups()
		} else {
			ws.requestLoad()
		}
	})
}

// listStatus 把拍档或群的状态映射成侧栏行的状态点：等你确认、回复中、出错优先，其次未读。
func listStatus(st rowStatus, unread bool) pluginsurface.RowStatus {
	switch {
	case st == statusAwaiting:
		return pluginsurface.RowWaiting
	case st == statusReplying:
		return pluginsurface.RowRunning
	case st == statusFailed:
		return pluginsurface.RowFailed
	case unread:
		return pluginsurface.RowUnread
	}
	return pluginsurface.RowIdle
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

// buildRowMenu 托管左栏右键菜单：拍档和群组都是置顶、静音、配置、重命名、删除，与会话列表的菜单对齐。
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
				pinned: g.Pinned, muted: g.Muted, archived: g.Archived,
				setPinned:   func(v bool) { ws.patchGroup(groupPatch{ID: g.ID, Pinned: &v}, nil) },
				setMuted:    func(v bool) { ws.patchGroup(groupPatch{ID: g.ID, Muted: &v}, nil) },
				setArchived: func(v bool) { ws.patchGroup(groupPatch{ID: g.ID, Archived: &v}, nil) },
				remove:      func() { ws.groupDelete.Set(g.ID) },
				rename:      func() { ctrl.openRename(g.ID, g.Name) },
				configure:   func() { ws.openConfig(g.ID) },
			}
		} else if b, ok := ws.botByID(m.BotID); ok {
			name = b.Name
			acts = rowActions{
				pinned: b.Pinned, muted: b.Muted,
				setPinned: func(v bool) { ws.patchBot(botPatch{ID: b.ID, Pinned: &v}, nil) },
				setMuted:  func(v bool) { ws.patchBot(botPatch{ID: b.ID, Muted: &v}, nil) },
				remove:    func() { ws.deleteTarget.Set(b.ID) },
				rename:    func() { ctrl.openRename(b.ID, b.Name) },
				configure: func() { ws.openConfig(b.ID) },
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

// rowActions 是左栏行菜单的操作，拍档与群组共用；setArchived 只有群组有。
type rowActions struct {
	pinned, muted, archived          bool
	setPinned, setMuted, setArchived func(bool)
	remove, rename, configure        func()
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
	if a.setArchived != nil {
		archiveTitle, archiveIcon := locales.SessionMenuArchive(), icons.Archive
		if a.archived {
			archiveTitle, archiveIcon = locales.SidebarRowUnarchive(), icons.ArchiveRestore
		}
		overlay.MenuItem(overlay.MenuItemSpec{
			Key:   "bots-row-menu-archive",
			Title: archiveTitle,
			Icon:  archiveIcon,
			OnClick: func() {
				closeMenu()
				a.setArchived(!a.archived)
			},
		})
	}
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:   "bots-row-menu-config",
		Title: locales.BotsTabConfig(),
		Icon:  icons.Settings,
		OnClick: func() {
			closeMenu()
			a.configure()
		},
	})
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:   "bots-row-menu-rename",
		Title: locales.SessionMenuRename(),
		Icon:  icons.PenLine,
		OnClick: func() {
			closeMenu()
			a.rename()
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

// openRename 打开改名框，框里先填上现在的名字。
func (ctrl *sidebarCtrl) openRename(id, name string) {
	ctrl.renameDraft.Set(name)
	ctrl.renaming.Set(id)
}

// buildRenameDialog 在 ctrl.renaming 非空时弹出改名框，拍档和群组共用；名字去掉首尾空白后为空就不保存。
func (ctrl *sidebarCtrl) buildRenameDialog() {
	ws := ctrl.ws
	closeDialog := func() { ctrl.renaming.Set("") }
	ui.DynamicOn(ctrl.renaming.Get, func(id string) {
		if id == "" {
			return
		}
		save := func(name string) { ws.patchBot(botPatch{ID: id, Name: &name}, nil) }
		if _, ok := ws.groupByID(id); ok {
			save = func(name string) { ws.patchGroup(groupPatch{ID: id, Name: &name}, nil) }
		}
		submit := func() {
			if name := strings.TrimSpace(ctrl.renameDraft.Peek()); name != "" {
				save(name)
				closeDialog()
			}
		}
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			DialogKey: "bots-rename",
			Label:     locales.SessionMenuRename(),
			Title:     locales.SessionMenuRename(),
			Body: func() {
				form.TextField(form.TextFieldSpec{
					Value: ctrl.renameDraft, Label: locales.SessionMenuRename, AutoFocus: true, OnSubmit: submit,
				})
			},
			CancelLabel:  locales.CommonCancel,
			ConfirmKey:   "bots-rename-save",
			ConfirmLabel: locales.CommonSave(),
			OnCancel:     closeDialog,
			OnConfirm:    submit,
		})
	})
}
