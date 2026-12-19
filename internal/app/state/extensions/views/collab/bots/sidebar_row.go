// sidebar_row.go 渲染「拍档」左栏的单个拍档行与右键菜单（拍档和群组共用）。
// 行本身由宿主的 NativeHost.ListRow 绘制，与主对话的会话列表同款：状态点、头像、名称、时间，
// 悬停浮出「更多」，右键弹菜单；第二行的状态与最近一句话改放在悬停提示里。
package bots

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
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
		Key:     "bots-row-" + id,
		Title:   func() string { return bot().Name },
		Tooltip: func() string { return secondLine(bot(), metaMemo.Get()) },
		Leading: func() { buildAvatar("bots-row-av-"+id, deps, func() string { return bot().Avatar }, sidebarAvatarSize) },
		Status: func() pluginsurface.RowStatus {
			return listStatus(botStatus(bot(), metaMemo.Get()), !active() && ws.unread(id, metaMemo.Get()))
		},
		UpdatedAt: func() int64 { return lastActivity(bot(), metaMemo.Get()) },
		Selected:  active,
		OnClick:   func() { ws.selectBot(id) },
		OnMenu:    func(at ui.Point) { ctrl.menu.Set(rowMenu{BotID: id, Point: at}) },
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

// buildRowMenu 托管左栏右键菜单：拍档和群组都是置顶、静音、删除，改名在「配置」里。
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

// rowActions 是左栏行菜单的三个操作，拍档与群组共用。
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
