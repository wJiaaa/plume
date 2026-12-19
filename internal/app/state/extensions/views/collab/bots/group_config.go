// group_config.go 渲染拍档和群组共用的配置弹窗外框，以及群组的配置表单：群名称、成员（添加与移出，至少留 2 个，群主带「群主」小标）、群主、工作项目，以及删除群组。
// 每项改动立即保存；名称在回车或离开输入框时保存，清空则恢复原名。移出群主时由排在最前的成员接任，并在成员列表下说明。
package bots

import (
	"path/filepath"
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
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	groupConfigWidth = 620
	memberAvatarSize = 28
	// memberRowAvatarSize 是「添加成员」列表行里的小头像。
	memberRowAvatarSize = 22
	defaultSelectSize   = 240
	// projectMenuWidth 是「添加项目」菜单的宽度，放得下项目名和一行路径。
	projectMenuWidth = 360
	// settingRowTextInset 是设置行里名称离卡片左边的距离（行内边距 16 + 图标 18 + 间距 12），行下补充的红字和它对齐。
	settingRowTextInset = 46
)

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
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
					)
					ui.Text(name).Style(
						s.FontSize(theme.FontSmall), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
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
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(theme.Space12, theme.Space24, theme.Space24, theme.Space24)).Children(func() {
			ui.Column().Key("bots-gcfg-"+gc.id).Style(s.Width(s.Fill), s.MaxWidth(groupConfigWidth), s.Gap(theme.Space24)).Children(func() {
				// 和设置页一样：浅底上放白卡，一行一项，左边图标、名称和一行说明，右边控件。
				table.ReactiveSectionBlock(nil, nil, func() {
					table.ReactiveSettingRowWithIcon(icons.MessagesSquare, locales.BotsGroupNameLabel, nil, gc.buildName)
					table.ReactiveSettingRowWithIcon(icons.User, locales.BotsGroupOwner, locales.BotsGroupOwnerHint, gc.buildOwner)
				})
				gc.buildMembers()
				gc.buildProjects()
				ui.Show(func() bool { return gc.errText.Get() != "" }, func() {
					ui.Text(gc.errText).Style(
						s.FontSize(theme.FontCaption), s.Padding(0, theme.Space4),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
					)
				})
				ui.Row().Style(s.Width(s.Fill)).Children(func() {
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

// cardNote 是分组卡片下面的一行小字，和分组标题左边对齐。
func cardNote(r ui.Reader[theme.Palette], text func() string) ui.Element {
	return ui.Text(text).Style(
		s.FontSize(theme.FontCaption), s.LineHeight(1.5), s.Padding(0, theme.Space4),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
	)
}

// headerAddButton 是分组标题右边的「添加…」轮廓小按钮，点开下面的菜单。
func headerAddButton(key string, label func() string, icon *ui.SVG, open *ui.Signal[bool], ref *ui.Element) {
	action.Button(action.ButtonSpec{
		Key:         key,
		Label:       label,
		Icon:        icon,
		IconSize:    12,
		Tone:        action.ToneOutline,
		Size:        action.SizeSM,
		HasExpanded: true,
		Expanded:    open.Get,
		OnClick:     func() { open.Set(!open.Peek()) },
	}).Ref(ref)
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
	// 和群主下拉同宽，右边一列对齐。
	ui.Box().Style(s.Width(defaultSelectSize)).Children(func() {
		_, input := form.TextField(form.TextFieldSpec{
			BoxKey:      "bots-gcfg-name-box-" + gc.id,
			InputKey:    "bots-gcfg-name-" + gc.id,
			Value:       gc.name,
			Label:       locales.BotsGroupNameLabel,
			Placeholder: locales.BotsGroupNamePlaceholder,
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
	ui.Column().Key("bots-gcfg-members-"+gc.id).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		table.ReactiveSectionBlock(locales.BotsGroupFieldMembers, func() {
			headerAddButton("bots-gcfg-add-"+gc.id, locales.BotsGroupAddMember, icons.UserPlus, gc.addOpen, &gc.addEl)
		}, func() {
			ui.For(ids, func(id string) string { return id }, func(botID string) { gc.buildMemberRow(r, botID, ids) })
		})
		ui.Show(func() bool { return gc.notice.Get() != "" }, func() {
			cardNote(r, gc.notice.Get).Key("bots-gcfg-notice-" + gc.id)
		})
	})
	gc.buildAddPopover()
}

// buildMemberRow 是成员卡片里的一行：头像、名字（群主带小标）、这位拍档在群里实际生效的权限，和移出按钮。
func (gc *groupConfig) buildMemberRow(r ui.Reader[theme.Palette], botID string, ids *ui.Memo[[]string]) {
	ws, deps := gc.p.ws, gc.p.deps
	bot := func() botRecord { return ws.readRecord(botID) }
	atMin := func() bool { return len(ids.Get()) <= minMembers }
	ui.Row().Key("bots-gcfg-m-"+gc.id+"-"+botID).Style(
		s.Width(s.Fill), s.Padding(12, theme.Space16), s.Gap(theme.Space12), s.Align(s.Center),
	).Children(func() {
		buildAvatar("bots-gcfg-m-av-"+gc.id+"-"+botID, deps, func() string { return bot().Avatar }, memberAvatarSize)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return bot().Name }).Style(
					s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.LineHeight(1.35),
					s.SingleLine(true), s.MinWidth(0), s.Shrink(1), s.TextColor(s.Palette.Text),
				)
				ui.Show(func() bool { return gc.group().Owner == botID }, func() {
					ownerBadge("bots-gcfg-m-owner-" + gc.id + "-" + botID)
				})
			})
			// 只读：在群里跑的就是这一档（拍档自己的设置和全局取更严的），要改去拍档配置。
			ui.Text(func() string {
				return locales.BotsMemberPermission(permLabel(effectivePerm(bot().Permission, deps.globalPermission())))
			}).Style(
				s.FontSize(theme.FontCaption), s.LineHeight(1.48), s.SingleLine(true), s.MinWidth(0),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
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
			Align:     overlay.AlignEnd,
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

// buildOwner 渲染「群主」下拉，选了立即保存；说明写在这一行的标题下面。
func (gc *groupConfig) buildOwner() {
	buildOwnerSelect(gc.p.ws, ownerSelectSpec{
		key:     "bots-gcfg-owner-" + gc.id,
		value:   func() string { return gc.group().Owner },
		members: gc.memberIDs,
		onPick: func(v string) {
			gc.patch(groupPatch{ID: gc.id, Owner: &v}, "")
		},
	})
}

// buildProjects 渲染「工作项目」：已加的项目一行一个，可以移出；「添加项目」从 Plume 的项目里选，或选任意文件夹。
// 只交整份列表给插件，拍档在哪个项目里开会话由插件决定。
func (gc *groupConfig) buildProjects() {
	r := theme.Reader()
	dirs := ui.NewMemoFunc(gc.projectDirs, slices.Equal)
	open := ui.NewSignal(false)
	var anchor ui.Element
	addButton := func() {
		headerAddButton("bots-gcfg-project-add-"+gc.id, locales.BotsGroupProjectAdd, icons.FolderPlus, open, &anchor)
	}
	ui.Column().Key("bots-gcfg-projects-"+gc.id).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		// 还没有项目时只留标题和「添加项目」，不放一张空卡片。
		ui.Show(func() bool { return len(dirs.Get()) > 0 }, func() {
			table.ReactiveSectionBlock(locales.BotsGroupProject, addButton, func() {
				ui.For(dirs, func(dir string) string { return dir }, func(dir string) { gc.buildProjectRow(r, dir) })
			})
		}, func() {
			table.SectionHeader(locales.BotsGroupProject, addButton)
		})
		cardNote(r, locales.BotsGroupProjectHint)
	})
	overlay.PopoverHost(open.Get, overlay.PopoverHostOptions{}, func() {
		overlay.Popover(overlay.PopoverSpec{
			Key: "bots-gcfg-project-pop-" + gc.id, Anchor: anchor, Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
			Width: projectMenuWidth, MaxHeight: 360, Surface: overlay.SurfaceMenu, Role: ui.RoleMenu,
			Label: locales.BotsGroupProjectAdd, OnClose: func() { open.Set(false) },
			Body: func(_ ui.Element) { gc.buildProjectMenu(func() { open.Set(false) }) },
		})
	})
}

// buildProjectRow 是工作项目卡片里的一行：文件夹图标、项目名、路径（太长时省略中间）与移出按钮。
func (gc *groupConfig) buildProjectRow(r ui.Reader[theme.Palette], dir string) {
	deps := gc.p.deps
	title := func() string { return projectTitle(gc.projectByDir(dir), deps.projects()) }
	ui.Row().Key("bots-gcfg-pj-"+gc.id+"-"+dir).Style(
		s.Width(s.Fill), s.Padding(12, theme.Space16), s.Gap(theme.Space12), s.Align(s.Center),
	).Children(func() {
		ui.Box().Style(s.Width(18), s.Height(18), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
			ui.Icon(icons.Folder).Style(
				s.Width(16), s.Height(16),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted })),
			)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(title).Style(
				s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.LineHeight(1.35),
				s.SingleLine(true), s.MinWidth(0), s.Shrink(1), s.TextColor(s.Palette.Text),
			)
			ui.Text(display.ShortPath(dir, 72)).Style(
				s.FontSize(theme.FontCaption), s.LineHeight(1.48), s.SingleLine(true), s.MinWidth(0),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			).Tooltip(dir)
		})
		action.IconButton(action.IconSpec{
			Key:      "bots-gcfg-pj-rm-" + gc.id + "-" + dir,
			Icon:     icons.Close,
			Label:    func() string { return locales.BotsGroupProjectRemove(title()) },
			Tone:     action.IconToneDangerHover,
			Size:     26,
			IconSize: 13,
			OnClick:  func() { gc.removeProject(dir) },
		})
	})
}

// buildProjectMenu 是「添加项目」的菜单：列出还没加的 Plume 项目，最后是「选择其他文件夹…」。
// 菜单只在打开期间存在，按打开时的列表生成即可。
func (gc *groupConfig) buildProjectMenu(closeMenu func()) {
	deps := gc.p.deps
	have := ui.Untrack(gc.projectDirs)
	listed := false
	for _, pj := range ui.Untrack(deps.projects) {
		if slices.Contains(have, pj.Path) {
			continue
		}
		listed = true
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: "bots-gcfg-project-opt-" + pj.ID, Title: pj.Name, Subtitle: display.ShortPath(pj.Path, 46), Tooltip: pj.Path, Icon: icons.Folder,
			OnClick: func() {
				closeMenu()
				gc.addProject(groupProject{Dir: pj.Path, ID: pj.ID, Name: pj.Name})
			},
		})
	}
	if deps.PickFolder == nil {
		return
	}
	if listed {
		overlay.MenuSeparator()
	}
	overlay.MenuItem(overlay.MenuItemSpec{
		Key: "bots-gcfg-project-folder", Title: locales.BotsGroupProjectPick(), Icon: icons.FolderOpen,
		OnClick: func() {
			closeMenu()
			deps.PickFolder(func(dir string) { gc.addProject(groupProject{Dir: dir}) })
		},
	})
}

func (gc *groupConfig) projectDirs() []string {
	ps := gc.group().Projects
	out := make([]string, 0, len(ps))
	for _, pj := range ps {
		out = append(out, pj.Dir)
	}
	return out
}

func (gc *groupConfig) projectByDir(dir string) groupProject {
	for _, pj := range gc.group().Projects {
		if pj.Dir == dir {
			return pj
		}
	}
	return groupProject{Dir: dir}
}

// addProject 把项目加到列表末尾；已在列表里的不重复加。
func (gc *groupConfig) addProject(pj groupProject) {
	pj.Dir = strings.TrimSpace(pj.Dir)
	cur := ui.Untrack(gc.group).Projects
	if pj.Dir == "" || slices.ContainsFunc(cur, func(p groupProject) bool { return p.Dir == pj.Dir }) {
		return
	}
	next := append(slices.Clone(cur), pj)
	gc.patch(groupPatch{ID: gc.id, Projects: &next}, "")
}

// removeProject 把项目移出列表；移空时交空列表，表示群里不再有工作项目。
func (gc *groupConfig) removeProject(dir string) {
	next := slices.DeleteFunc(slices.Clone(ui.Untrack(gc.group).Projects), func(p groupProject) bool { return p.Dir == dir })
	if next == nil {
		next = []groupProject{}
	}
	gc.patch(groupPatch{ID: gc.id, Projects: &next}, "")
}

// projectTitle 是项目的显示名：先用 Plume 里的项目名（改名后跟着变），再用加入时记下的名字，最后用目录名。
func projectTitle(pj groupProject, known []pluginsurface.ProjectInfo) string {
	for _, k := range known {
		if (pj.ID != "" && k.ID == pj.ID) || k.Path == pj.Dir {
			return k.Name
		}
	}
	if pj.Name != "" {
		return pj.Name
	}
	return filepath.Base(pj.Dir)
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

// ownerBadge 是成员名字旁的「群主」小标。
func ownerBadge(key string) {
	display.Badge(display.BadgeSpec{Key: key, Text: locales.BotsGroupOwner, FontSize: theme.FontCaption})
}
