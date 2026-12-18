// group_config.go 渲染群组的「设置」页：群名称、成员（添加与移出，至少留 2 个）、没人被 @ 时谁回复，以及删除群组。
// 每项改动立即保存；名称在回车或离开输入框时保存，清空则恢复原名。
package bots

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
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
)

type groupConfig struct {
	p        *pageCtrl
	id       string
	name     *ui.Signal[string]
	nameEl   ui.Element
	editing  bool
	errText  *ui.Signal[string]
	addOpen  *ui.Signal[bool]
	addEl    ui.Element
	disposed bool
}

func newGroupConfig(p *pageCtrl, id string) *groupConfig {
	return &groupConfig{
		p: p, id: id,
		name: ui.NewSignal(""), errText: ui.NewSignal(""),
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
				gc.section(r, locales.BotsGroupFieldDefault, gc.buildDefault)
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
			if g, ok := gc.p.ws.groupByID(gc.id); ok {
				k.SetText(g.Name)
			}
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
	gc.patch(groupPatch{ID: gc.id, Name: &name})
}

func (gc *groupConfig) patch(pt groupPatch) {
	gc.errText.Set("")
	gc.p.ws.patchGroup(pt, func(err error) {
		if gc.disposed {
			return
		}
		if err != nil {
			gc.errText.Set(locales.BotsSaveFailed() + "：" + err.Error())
		}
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
	ui.Row().Style(s.Width(s.Fill)).Children(func() {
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
			ui.Text(func() string { return bot().Name }).Style(
				s.FontSize(theme.FontControl), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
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
				return locales.BotsGroupRemoveMember(bot().Name)
			},
			Tone:     action.IconToneDangerHover,
			Size:     26,
			IconSize: 13,
			Disabled: atMin,
			OnClick: func() {
				next := slices.DeleteFunc(slices.Clone(ids.Peek()), func(id string) bool { return id == botID })
				gc.patch(groupPatch{ID: gc.id, Members: &next})
			},
		})
	})
}

// candidates 返回还不在群里的智能体，按左栏顺序。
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

// addMember 把智能体加进群；它在群里用的也是自己配置的模型。
func (gc *groupConfig) addMember(botID string) {
	gc.addOpen.Set(false)
	if _, ok := gc.p.ws.botByID(botID); !ok {
		return
	}
	next := append(ui.Untrack(gc.memberIDs), botID)
	gc.patch(groupPatch{ID: gc.id, Members: &next})
}

// buildDefault 渲染「没人被 @ 时」下拉，选了立即保存。
func (gc *groupConfig) buildDefault() {
	buildReplySelect(gc.p.ws, replySelectSpec{
		key:     "bots-gcfg-default-" + gc.id,
		value:   func() string { return gc.group().DefaultReply },
		members: gc.memberIDs,
		onPick: func(v string) {
			gc.patch(groupPatch{ID: gc.id, DefaultReply: &v})
		},
	})
}

// replySelectSpec 描述「没人被 @ 时」下拉，群设置和新建群共用。
type replySelectSpec struct {
	key     string
	value   func() string
	members func() []string
	onPick  func(string)
}

// buildReplySelect 渲染「没人被 @ 时」下拉：所有人回复、某个成员回复或没人回复。
func buildReplySelect(ws *botsWorkspace, sp replySelectSpec) {
	open := ui.NewSignal(false)
	var anchor ui.Element
	current := func() string { return normalizeReply(sp.value()) }
	form.Select(form.SelectSpec{
		Key:     sp.key,
		Label:   locales.BotsGroupFieldDefault(),
		Value:   func() string { return replyLabel(ws, current()) },
		Width:   defaultSelectSize,
		Open:    open.Get,
		Ref:     &anchor,
		OnClick: func() { open.Set(!open.Peek()) },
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
			Label:     locales.BotsGroupFieldDefault,
			OnClose:   func() { open.Set(false) },
			Body: func(_ ui.Element) {
				// 菜单只在打开期间存在，选项按打开时的成员生成即可。
				options := append([]string{replyEvery}, ui.Untrack(sp.members)...)
				for _, v := range append(options, replyNobody) {
					value := v
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:              sp.key + "-opt-" + value,
						Title:            ui.Untrack(func() string { return replyLabel(ws, value) }),
						Selected:         func() bool { return current() == value },
						ReserveCheckSlot: true,
						OnClick: func() {
							open.Set(false)
							if value != ui.Untrack(current) {
								sp.onPick(value)
							}
						},
					})
				}
			},
		})
	})
}

// normalizeReply 把没设过的默认回复（空串）当作所有人。
func normalizeReply(v string) string {
	if v == "" {
		return replyEvery
	}
	return v
}

// replyLabel 是「没人被 @ 时」某个选项的文案。
func replyLabel(ws *botsWorkspace, v string) string {
	switch normalizeReply(v) {
	case replyEvery:
		return locales.BotsGroupDefaultEveryone()
	case replyNobody:
		return locales.BotsGroupDefaultNobody()
	}
	return locales.BotsGroupDefaultMember(ws.botName(v))
}
