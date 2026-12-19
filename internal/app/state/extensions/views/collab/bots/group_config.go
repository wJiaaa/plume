// group_config.go 渲染群组的「设置」页：群名称、成员（添加与移出，至少留 2 个，群主带「群主」小标）、群主，以及删除群组。
// 每项改动立即保存；名称在回车或离开输入框时保存，清空则恢复原名。移出群主时由排在最前的成员接任，并在成员列表下说明。
package bots

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	groupConfigWidth = 620
	memberAvatarSize = 28
	// memberRowAvatarSize 是「添加成员」列表行里的小头像。
	memberRowAvatarSize = 22
	defaultSelectSize   = 240
	projectSelectWidth  = 360
)

type groupConfig struct {
	p        *pageCtrl
	id       string
	name     *ui.Signal[string]
	nameEl   ui.Element
	editing  bool
	errText  *ui.Signal[string]
	notice   *ui.Signal[string] // 上一次改动的附带说明，比如群主转给了谁
	addOpen  *ui.Signal[bool]
	addEl    ui.Element
	disposed bool
}

func newGroupConfig(p *pageCtrl, id string) *groupConfig {
	return &groupConfig{
		p: p, id: id,
		name: ui.NewSignal(""), errText: ui.NewSignal(""), notice: ui.NewSignal(""),
		addOpen: ui.NewSignal(false),
	}
}

func (gc *groupConfig) group() groupRecord { return gc.p.ws.readGroup(gc.id) }

func (gc *groupConfig) build() {
	r := theme.Reader()
	ui.OnCleanup(func() { gc.disposed = true })
	gc.watchName()
	layout.NativeScroll("bots-gcfg-scroll-"+gc.id, nil, layout.NativeScrollOptions{ShowBarOnHover: true}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(theme.Space24)).Children(func() {
			ui.Column().Key("bots-gcfg-"+gc.id).Style(s.Width(s.Fill), s.MaxWidth(groupConfigWidth), s.Gap(theme.Space24)).Children(func() {
				gc.section(r, locales.BotsGroupNameLabel, gc.buildName)
				gc.section(r, locales.BotsGroupFieldMembers, gc.buildMembers)
				gc.section(r, locales.BotsGroupOwner, gc.buildOwner)
				gc.section(r, locales.BotsGroupProject, gc.buildProject)
				ui.Show(func() bool { return gc.errText.Get() != "" }, func() {
					ui.Text(gc.errText).Style(
						s.FontSize(theme.FontCaption),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
					)
				})
				ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space8, 0, 0, 0)).Children(func() {
					action.Button(action.ButtonSpec{
						Key:     "bots-gcfg-delete-" + gc.id,
						Label:   locales.BotsGroupDelete,
						Icon:    icons.Trash2,
						Tone:    action.ToneDangerOutline,
						OnClick: func() { gc.p.ws.groupDelete.Set(gc.id) },
					})
				})
			})
		})
	})
}

func (gc *groupConfig) section(r ui.Reader[theme.Palette], title func() string, body func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Text(title).Style(
			s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		)
		body()
	})
}

// watchName 在没有编辑时让输入框跟着群名走（别处改名、首次载入）。
func (gc *groupConfig) watchName() {
	ui.Watch(func() string { return gc.group().Name }, func(name, _ string) {
		if !gc.editing {
			gc.name.Set(name)
		}
	})
}

func (gc *groupConfig) buildName() {
	_, input := form.TextField(form.TextFieldSpec{
		BoxKey:      "bots-gcfg-name-box-" + gc.id,
		InputKey:    "bots-gcfg-name-" + gc.id,
		Value:       gc.name,
		Label:       locales.BotsGroupNameLabel,
		Placeholder: locales.BotsGroupNamePlaceholder,
		Height:      theme.HeightLG,
		Ref:         &gc.nameEl,
		OnSubmit:    gc.commitName,
		OnTextKey: func(k ui.TextKey) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 {
				return false
			}
			// 改过名时 Esc 先恢复原名；没改过就不拦，交给配置弹窗关闭。
			g, ok := gc.p.ws.groupByID(gc.id)
			if !ok || gc.name.Peek() == g.Name {
				return false
			}
			k.SetText(g.Name)
			return true
		},
	})
	input.OnFocus(func(focused bool) {
		gc.editing = focused
		if !focused {
			gc.commitName()
		}
	})
}

// commitName 保存改过的名称；清空时恢复原名。
func (gc *groupConfig) commitName() {
	name := strings.TrimSpace(gc.name.Peek())
	g, ok := gc.p.ws.groupByID(gc.id)
	if !ok {
		return
	}
	if name == "" {
		gc.name.Set(g.Name)
		return
	}
	if name == g.Name {
		return
	}
	gc.patch(groupPatch{ID: gc.id, Name: &name}, "")
}

// patch 保存一项改动；note 非空时在保存成功后显示在成员列表下面。
func (gc *groupConfig) patch(pt groupPatch, note string) {
	gc.errText.Set("")
	gc.notice.Set("")
	gc.p.ws.patchGroup(pt, func(err error) {
		if gc.disposed {
			return
		}
		if err != nil {
			gc.errText.Set(locales.BotsSaveFailed() + "：" + err.Error())
			return
		}
		gc.notice.Set(note)
	})
}

func (gc *groupConfig) memberIDs() []string {
	g := gc.group()
	ids := make([]string, 0, len(g.Members))
	for _, m := range g.Members {
		ids = append(ids, m.BotID)
	}
	return ids
}

func (gc *groupConfig) buildMembers() {
	r := theme.Reader()
	ids := ui.NewMemoFunc(gc.memberIDs, slices.Equal)
	ui.Column().Key("bots-gcfg-members-"+gc.id).Style(
		s.Width(s.Fill), s.Padding(theme.Space4), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.For(ids, func(id string) string { return id }, func(botID string) { gc.buildMemberRow(r, botID, ids) })
	})
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
		action.Button(action.ButtonSpec{
			Key:         "bots-gcfg-add-" + gc.id,
			Label:       locales.BotsGroupAddMember,
			Icon:        icons.UserPlus,
			Tone:        action.ToneOutline,
			Size:        action.SizeSM,
			HasExpanded: true,
			Expanded:    gc.addOpen.Get,
			OnClick:     func() { gc.addOpen.Set(!gc.addOpen.Peek()) },
		}).Ref(&gc.addEl)
		ui.Text(gc.notice).Key("bots-gcfg-notice-"+gc.id).Style(
			s.FontSize(theme.FontCaption), s.MinWidth(0), s.Shrink(1), s.SingleLine(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		)
	})
	gc.buildAddPopover()
}

func (gc *groupConfig) buildMemberRow(r ui.Reader[theme.Palette], botID string, ids *ui.Memo[[]string]) {
	ws, deps := gc.p.ws, gc.p.deps
	bot := func() botRecord { return ws.readRecord(botID) }
	atMin := func() bool { return len(ids.Get()) <= minMembers }
	ui.Row().Key("bots-gcfg-m-"+gc.id+"-"+botID).Style(
		s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.Gap(theme.Space10), s.Align(s.Center),
	).Children(func() {
		buildAvatar("bots-gcfg-m-av-"+gc.id+"-"+botID, deps, func() string { return bot().Avatar }, memberAvatarSize)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return bot().Name }).Style(
					s.FontSize(theme.FontControl), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
				ui.Show(func() bool { return gc.group().Owner == botID }, func() {
					ownerBadge("bots-gcfg-m-owner-" + gc.id + "-" + botID)
				})
			})
			ui.Show(func() bool { return bot().Description != "" }, func() {
				ui.Text(func() string { return bot().Description }).Style(
					s.FontSize(theme.FontLabel), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
			})
		})
		action.IconButton(action.IconSpec{
			Key:   "bots-gcfg-m-rm-" + gc.id + "-" + botID,
			Icon:  icons.Close,
			Label: func() string { return locales.BotsGroupRemoveMember(bot().Name) },
			Tooltip: func() string {
				if atMin() {
					return locales.BotsGroupMinMembers()
				}
				if next := heir(gc.group(), botID); next != "" {
					return locales.BotsGroupRemoveOwner(bot().Name, ws.botName(next))
				}
				return locales.BotsGroupRemoveMember(bot().Name)
			},
			Tone:     action.IconToneDangerHover,
			Size:     26,
			IconSize: 13,
			Disabled: atMin,
			OnClick: func() {
				next := slices.DeleteFunc(slices.Clone(ids.Peek()), func(id string) bool { return id == botID })
				note := ""
				if h := heir(ui.Untrack(gc.group), botID); h != "" {
					note = locales.BotsGroupOwnerMoved(ws.botName(h))
				}
				gc.patch(groupPatch{ID: gc.id, Members: &next}, note)
			},
		})
	})
}

// candidates 返回还不在群里的拍档，按左栏顺序。
func (gc *groupConfig) candidates() []string {
	ws := gc.p.ws
	in := gc.memberIDs()
	var out []string
	for _, id := range sortedBotIDs(ws.readBots(), ws.deps.meta, "") {
		if !slices.Contains(in, id) {
			out = append(out, id)
		}
	}
	return out
}

func (gc *groupConfig) buildAddPopover() {
	r := theme.Reader()
	ws, deps := gc.p.ws, gc.p.deps
	overlay.PopoverHost(gc.addOpen.Get, overlay.PopoverHostOptions{}, func() {
		overlay.Popover(overlay.PopoverSpec{
			Key:       "bots-gcfg-add-pop-" + gc.id,
			Anchor:    gc.addEl,
			Placement: overlay.PlacementBottom,
			Align:     overlay.AlignStart,
			Width:     overlay.PopoverWidthCompact,
			MaxHeight: 320,
			Surface:   overlay.SurfaceMenu,
			Role:      ui.RoleMenu,
			Label:     locales.BotsGroupAddMember,
			OnClose:   func() { gc.addOpen.Set(false) },
			Body: func(_ ui.Element) {
				ids := ui.NewMemoFunc(gc.candidates, slices.Equal)
				ui.Show(func() bool { return len(ids.Get()) == 0 }, func() {
					ui.Text(locales.BotsGroupNoMoreBots).Style(
						s.FontSize(theme.FontSmall), s.Padding(theme.Space10, theme.Space12),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					)
				})
				ui.For(ids, func(id string) string { return id }, func(botID string) {
					bot := func() botRecord { return ws.readRecord(botID) }
					action.RowSurface(primitive.ClickableBoxSpec{
						Key:        "bots-gcfg-add-row-" + botID,
						Label:      func() string { return bot().Name },
						Tone:       primitive.ToneGhost,
						Radius:     primitive.RadiusBtn,
						Padding:    s.Padding(5, 8),
						Gap:        theme.Space8,
						Align:      s.Center,
						ExtraStyle: []s.Attr{theme.HoverOf(r)},
						OnClick:    func() { gc.addMember(botID) },
						Children: func(primitive.InteractiveState) {
							buildAvatar("bots-gcfg-add-av-"+botID, deps, func() string { return bot().Avatar }, memberRowAvatarSize)
							ui.Text(func() string { return bot().Name }).Style(
								s.FontSize(theme.FontControl), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
								s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
							)
						},
					})
				})
			},
		})
	})
}

// addMember 把拍档加进群；它在群里用的也是自己配置的模型。
func (gc *groupConfig) addMember(botID string) {
	gc.addOpen.Set(false)
	if _, ok := gc.p.ws.botByID(botID); !ok {
		return
	}
	next := append(ui.Untrack(gc.memberIDs), botID)
	gc.patch(groupPatch{ID: gc.id, Members: &next}, "")
}

// buildOwner 渲染「群主」下拉与它的说明，选了立即保存。
func (gc *groupConfig) buildOwner() {
	buildOwnerSelect(gc.p.ws, ownerSelectSpec{
		key:     "bots-gcfg-owner-" + gc.id,
		value:   func() string { return gc.group().Owner },
		members: gc.memberIDs,
		onPick: func(v string) {
			gc.patch(groupPatch{ID: gc.id, Owner: &v}, "")
		},
	})
	buildOwnerHint(theme.Reader())
}

// buildProject 渲染「项目目录」下拉：不绑定、Plume 里的项目、选择其他文件夹。选定后交给插件给成员换目录。
func (gc *groupConfig) buildProject() {
	deps := gc.p.deps
	open := ui.NewSignal(false)
	var anchor ui.Element
	current := func() string { return gc.group().ProjectDir }
	pick := func(dir, projectID string) {
		open.Set(false)
		if dir != ui.Untrack(current) {
			gc.patch(groupPatch{ID: gc.id, ProjectDir: &dir, ProjectID: &projectID}, "")
		}
	}
	form.Select(form.SelectSpec{
		Key:     "bots-gcfg-project-" + gc.id,
		Label:   locales.BotsGroupProject(),
		Value:   func() string { return projectLabel(current(), deps.projects()) },
		Width:   projectSelectWidth,
		Open:    open.Get,
		Ref:     &anchor,
		OnClick: func() { open.Set(!open.Peek()) },
	})
	overlay.PopoverHost(open.Get, overlay.PopoverHostOptions{}, func() {
		overlay.Popover(overlay.PopoverSpec{
			Key: "bots-gcfg-project-pop-" + gc.id, Anchor: anchor, Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
			WidthMode: overlay.WidthMatchAnchor, MaxHeight: 360, Surface: overlay.SurfaceMenu, Role: ui.RoleMenu,
			Label: locales.BotsGroupProject, OnClose: func() { open.Set(false) },
			Body: func(_ ui.Element) { gc.buildProjectMenu(current, pick, func() { open.Set(false) }) },
		})
	})
	ui.Text(locales.BotsGroupProjectHint).Style(
		s.FontSize(theme.FontCaption), s.LineHeight(1.5),
		s.TextColor(theme.ColorOf(theme.Reader(), func(cur theme.Palette) s.Color { return cur.InkFaint })),
	)
}

// buildProjectMenu 是「项目目录」下拉的菜单：菜单只在打开期间存在，项目按打开时的列表生成即可。
func (gc *groupConfig) buildProjectMenu(current func() string, pick func(dir, projectID string), closeMenu func()) {
	deps := gc.p.deps
	item := func(key, title, subtitle, dir, projectID string) {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: "bots-gcfg-project-opt-" + key, Title: title, Subtitle: subtitle, ReserveCheckSlot: true,
			Selected: func() bool { return current() == dir },
			OnClick:  func() { pick(dir, projectID) },
		})
	}
	item("none", locales.BotsGroupProjectNone(), "", "", "")
	for _, pj := range ui.Untrack(deps.projects) {
		item(pj.ID, pj.Name, pj.Path, pj.Path, pj.ID)
	}
	if deps.PickFolder == nil {
		return
	}
	overlay.MenuSeparator()
	overlay.MenuItem(overlay.MenuItemSpec{
		Key: "bots-gcfg-project-folder", Title: locales.BotsGroupProjectPick(), Icon: icons.FolderOpen, ReserveCheckSlot: true,
		OnClick: func() {
			closeMenu()
			deps.PickFolder(func(dir string) { pick(dir, "") })
		},
	})
}

// projectLabel 是下拉上显示的当前目录：没绑定写「不绑定」，是 Plume 项目就写项目名，否则写目录本身。
func projectLabel(dir string, projects []pluginsurface.ProjectInfo) string {
	if dir == "" {
		return locales.BotsGroupProjectNone()
	}
	for _, pj := range projects {
		if pj.Path == dir {
			return pj.Name
		}
	}
	return dir
}

// heir 返回移出 botID 后接任的群主；botID 不是群主时返回空串。和插件同一条规则：排在最前（最早入群）的成员接任。
func heir(g groupRecord, botID string) string {
	if g.Owner != botID {
		return ""
	}
	for _, m := range g.Members {
		if m.BotID != botID {
			return m.BotID
		}
	}
	return ""
}

// ownerSelectSpec 描述「群主」下拉，群设置和新建群共用。
type ownerSelectSpec struct {
	key     string
	value   func() string   // 当前群主；还没有成员时为空串
	members func() []string // 可选的成员，按入群顺序
	onPick  func(string)
}

// buildOwnerSelect 渲染「群主」下拉：列出成员；还没选成员时提示先选，点了也不展开。
func buildOwnerSelect(ws *botsWorkspace, sp ownerSelectSpec) {
	open := ui.NewSignal(false)
	var anchor ui.Element
	form.Select(form.SelectSpec{
		Key:         sp.key,
		Label:       locales.BotsGroupOwner(),
		Value:       func() string { return ws.botName(sp.value()) },
		Placeholder: locales.BotsGroupOwnerPickFirst(),
		Width:       defaultSelectSize,
		Open:        open.Get,
		Ref:         &anchor,
		OnClick: func() {
			if len(ui.Untrack(sp.members)) > 0 {
				open.Set(!open.Peek())
			}
		},
	})
	overlay.PopoverHost(open.Get, overlay.PopoverHostOptions{}, func() {
		overlay.Popover(overlay.PopoverSpec{
			Key:       sp.key + "-pop",
			Anchor:    anchor,
			Placement: overlay.PlacementBottom,
			Align:     overlay.AlignStart,
			WidthMode: overlay.WidthMatchAnchor,
			MaxHeight: 320,
			Surface:   overlay.SurfaceMenu,
			Role:      ui.RoleMenu,
			Label:     locales.BotsGroupOwner,
			OnClose:   func() { open.Set(false) },
			Body: func(_ ui.Element) {
				// 菜单只在打开期间存在，选项按打开时的成员生成即可。
				for _, id := range ui.Untrack(sp.members) {
					value := id
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:              sp.key + "-opt-" + value,
						Title:            ui.Untrack(func() string { return ws.botName(value) }),
						Selected:         func() bool { return sp.value() == value },
						ReserveCheckSlot: true,
						OnClick: func() {
							open.Set(false)
							if value != ui.Untrack(sp.value) {
								sp.onPick(value)
							}
						},
					})
				}
			},
		})
	})
}

// buildOwnerHint 是「群主」下拉下面的一行说明。
func buildOwnerHint(r ui.Reader[theme.Palette]) {
	ui.Text(locales.BotsGroupOwnerHint).Style(
		s.FontSize(theme.FontCaption), s.LineHeight(1.5),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
	)
}

// ownerBadge 是成员名字旁的「群主」小标。
func ownerBadge(key string) {
	display.Badge(display.BadgeSpec{Key: key, Text: locales.BotsGroupOwner, FontSize: theme.FontCaption})
}
