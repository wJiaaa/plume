// group_page.go 渲染选中群组的主区：顶栏（叠放头像、名称、人数、对话 | 设置、执行流程开关、更多菜单），
// 下方是消息与输入框，右侧可收起的执行流程面板；也托管删除群组的确认弹窗与叠放头像。
package bots

import (
	"encoding/json"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	pileHeaderSize  = 32
	narrowPageWidth = 760
)

// buildGroup 渲染选中群组：对话与设置同时挂载、按标签页隐藏，切换时保留滚动位置与草稿。
func (p *pageCtrl) buildGroup(id string) {
	ws := p.ws
	c := ws.conv(id)
	if cur := ui.Current(); cur != nil {
		cur.Post(func() {
			if !p.disposed {
				ws.refreshConv(c)
			}
		})
	}
	p.buildGroupHeader(id, c)
	ui.Row().Key("bots-group-body-"+id).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MinWidth(0), p.tabReveal.OpacityAttr()).Children(func() {
		ui.Column().Key("bots-group-chat-"+id).
			Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).
			Hidden(func() bool { return ws.tab.Get() != tabChat || (p.flowShown() && p.narrow()) }).
			Children(func() {
				newTimeline(p, c).build()
				newComposer(p, c).build()
			})
		ui.Show(p.flowShown, func() { newFlowPanel(p, c).build() })
		ui.Column().Key("bots-group-config-"+id).
			Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).
			Hidden(func() bool { return ws.tab.Get() != tabConfig }).
			Children(func() { newGroupConfig(p, id).build() })
	})
}

// flowShown 报告执行流程面板此刻是否显示：只在对话页、且用户没收起时显示。
func (p *pageCtrl) flowShown() bool {
	return p.ws.tab.Get() == tabChat && p.ws.flowOpen.Get()
}

// narrow 报告主区是否窄到放不下消息和面板并排；此时面板改为占满主区。
func (p *pageCtrl) narrow() bool {
	return p.view.Width != nil && p.view.Width.Get() > 0 && p.view.Width.Get() < narrowPageWidth
}

func (p *pageCtrl) buildGroupHeader(id string, c *groupConv) {
	r := theme.Reader()
	ws := p.ws
	group := func() groupRecord { return ws.readGroup(id) }
	ui.Row().Key("bots-ghdr-"+id).Style(
		s.Width(s.Fill), s.Height(headerHeight), s.Padding(0, theme.Space16), s.Gap(theme.Space10),
		s.Align(s.Center), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		buildAvatarPile("bots-ghdr-pile-"+id, p.deps, func() []string { return pileKeys(ws, group()) }, pileHeaderSize,
			func(cur theme.Palette) s.Color { return cur.WindowBg })
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(func() string { return group().Name }).Style(
				s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
			ui.Text(func() string { return locales.BotsGroupMembers(len(group().Members)) }).Style(
				s.FontSize(theme.FontLabel), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		})
		form.SegmentedOptions("bots-ghdr-tabs-"+id, ws.tab, []form.SegmentedOption{
			{Label: locales.BotsTabChat},
			{Label: locales.BotsTabConfig},
		}, true)
		action.IconButton(action.IconSpec{
			Key:  "bots-ghdr-flow-" + id,
			Icon: icons.Workflow,
			Label: func() string {
				if ws.flowOpen.Get() {
					return locales.BotsFlowHide()
				}
				return locales.BotsFlowShow()
			},
			Tooltip: func() string {
				if ws.flowOpen.Get() {
					return locales.BotsFlowHide()
				}
				return locales.BotsFlowShow()
			},
			Size:        28,
			IconSize:    15,
			HasExpanded: true,
			Expanded:    ws.flowOpen.Get,
			Disabled:    func() bool { return ws.tab.Get() != tabChat },
			OnClick:     func() { ws.flowOpen.Set(!ws.flowOpen.Peek()) },
		})
		p.buildGroupMenu(id)
	})
}

// buildGroupMenu 渲染顶栏「⋯」：置顶、静音、重命名、删除。
func (p *pageCtrl) buildGroupMenu(id string) {
	ws := p.ws
	open := ui.NewSignal(false)
	var anchor ui.Element
	action.IconButton(action.IconSpec{
		Key:         "bots-ghdr-more-" + id,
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
			Key:       "bots-ghdr-more-pop-" + id,
			Anchor:    anchor,
			Placement: overlay.PlacementBottom,
			Align:     overlay.AlignEnd,
			Width:     overlay.PopoverWidthCompact,
			Surface:   overlay.SurfaceMenu,
			Role:      ui.RoleMenu,
			Label:     locales.CommonMoreActions,
			OnClose:   func() { open.Set(false) },
			Body: func(_ ui.Element) {
				buildGroupMenuItems(ws, id, "bots-ghdr-more", func() { open.Set(false) })
			},
		})
	})
}

// buildGroupMenuItems 是顶栏菜单与左栏右键菜单共用的群组操作。
func buildGroupMenuItems(ws *botsWorkspace, id, keyPrefix string, closeMenu func()) {
	g, ok := ws.groupByID(id)
	if !ok {
		return
	}
	pinTitle, muteTitle := locales.BotsMenuPin(), locales.BotsMenuMute()
	if g.Pinned {
		pinTitle = locales.BotsMenuUnpin()
	}
	if g.Muted {
		muteTitle = locales.BotsMenuUnmute()
	}
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:   keyPrefix + "-pin",
		Title: pinTitle,
		Icon:  icons.Pin,
		OnClick: func() {
			closeMenu()
			pinned := !g.Pinned
			ws.patchGroup(groupPatch{ID: id, Pinned: &pinned}, nil)
		},
	})
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:   keyPrefix + "-mute",
		Title: muteTitle,
		Icon:  icons.BellOff,
		OnClick: func() {
			closeMenu()
			muted := !g.Muted
			ws.patchGroup(groupPatch{ID: id, Muted: &muted}, nil)
		},
	})
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:   keyPrefix + "-rename",
		Title: locales.SessionMenuRename(),
		Icon:  icons.Pencil,
		OnClick: func() {
			closeMenu()
			ws.selectGroup(id)
			ws.tab.Set(tabConfig)
			ws.renameTarget = id
			ws.renameReq.Set(ws.renameReq.Peek() + 1)
		},
	})
	overlay.MenuSeparator()
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:    keyPrefix + "-delete",
		Title:  locales.BotsGroupDelete(),
		Icon:   icons.Trash2,
		Danger: true,
		OnClick: func() {
			closeMenu()
			ws.groupDelete.Set(id)
		},
	})
}

// buildGroupDeleteDialog 在 ws.groupDelete 非空时弹出删除群组确认。
func (p *pageCtrl) buildGroupDeleteDialog() {
	r := theme.Reader()
	ws := p.ws
	deleting := ui.NewSignal(false)
	errText := ui.NewSignal("")
	closeDialog := func() {
		if !deleting.Peek() {
			errText.Set("")
			ws.groupDelete.Set("")
		}
	}
	ui.DynamicOn(func() deleteKey {
		return deleteKey{id: ws.groupDelete.Get(), deleting: deleting.Get()}
	}, func(k deleteKey) {
		g, ok := ws.groupByID(k.id)
		if k.id == "" || !ok {
			return
		}
		title := locales.BotsGroupDeleteTitle(g.Name)
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			DialogKey:       "bots-gdelete-confirm",
			Label:           title,
			Icon:            icons.Trash2,
			Title:           title,
			Detail:          locales.BotsGroupDeleteDetail(),
			CancelKey:       "bots-gdelete-cancel",
			CancelLabel:     locales.CommonCancel,
			CancelDisabled:  k.deleting,
			ConfirmKey:      "bots-gdelete-ok",
			ConfirmLabel:    locales.CommonDelete(),
			ConfirmTone:     overlay.DialogToneDanger,
			ConfirmDisabled: k.deleting,
			Body: func() {
				ui.Show(func() bool { return errText.Get() != "" }, func() {
					ui.Text(errText).Style(
						s.FontSize(theme.FontCaption),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
					)
				})
			},
			OnCancel: closeDialog,
			OnConfirm: func() {
				if deleting.Peek() || p.disposed {
					return
				}
				deleting.Set(true)
				errText.Set("")
				id := g.ID
				callRPC(p.view, rpcGroupDelete, idArgs{ID: id}, func(_ json.RawMessage, err error) {
					if p.disposed {
						return
					}
					deleting.Set(false)
					if err != nil {
						errText.Set(locales.BotsDeleteFailed(err.Error()))
						return
					}
					ws.groupDelete.Set("")
					ws.removeGroup(id)
				})
			},
		})
	})
}

// pileKeys 返回群里前三位成员的头像键。
func pileKeys(ws *botsWorkspace, g groupRecord) []string {
	keys := make([]string, 0, 3)
	for _, b := range ws.groupBots(g) {
		if len(keys) == 3 {
			break
		}
		keys = append(keys, b.Avatar)
	}
	return keys
}

// buildAvatarPile 在 size×size 的方块里叠放 1–3 个头像：两个时对角，三个时品字；每个头像带一圈底色描边。
func buildAvatarPile(key string, deps hostKit, keys func() []string, size float32, ring func(theme.Palette) s.Color) {
	r := theme.Reader()
	ui.Box().Key(key).Style(s.Width(size), s.Height(size), s.NoShrink(true)).Children(func() {
		ui.DynamicOn(func() int { return min(len(keys()), 3) }, func(n int) {
			slots := pileSlots(n, size)
			for i, sl := range slots {
				idx := i
				ui.Box().Key(key+"-"+string(rune('a'+i))).Style(
					s.Position(s.Absolute), s.Left(sl.x), s.Top(sl.y), s.Width(sl.d), s.Height(sl.d),
					s.Padding(sl.ring), s.Radius(sl.d/2),
					s.Background(theme.ColorOf(r, ring)),
				).Children(func() {
					buildAvatar(key+"-av-"+string(rune('a'+idx)), deps, func() string {
						if k := keys(); idx < len(k) {
							return k[idx]
						}
						return ""
					}, sl.d-2*sl.ring)
				})
			}
		})
	})
}

type pileSlot struct{ x, y, d, ring float32 }

func pileSlots(n int, size float32) []pileSlot {
	switch n {
	case 0:
		return nil
	case 1:
		return []pileSlot{{0, 0, size, 0}}
	case 2:
		d := size * 0.7
		return []pileSlot{{0, 0, d, 1.5}, {size - d, size - d, d, 1.5}}
	}
	d := size * 0.6
	return []pileSlot{{(size - d) / 2, 0, d, 1.5}, {0, size - d, d, 1.5}, {size - d, size - d, d, 1.5}}
}
