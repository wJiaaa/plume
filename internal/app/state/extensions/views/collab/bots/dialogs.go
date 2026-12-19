// dialogs.go 托管新建拍档弹窗、删除拍档的确认弹窗（记录移除、会话归档，目录留在磁盘上）与新建群组弹窗，
// 全部用基座的 overlay.ModalDialog / ConfirmDialog，弹出、收起和焦点管理与应用其他弹窗一致。
package bots

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type deleteKey struct {
	id       string
	deleting bool
}

// buildDeleteDialog 在 ws.deleteTarget 非空时弹出确认；同一时刻只处理一个删除。
func (p *pageCtrl) buildDeleteDialog() {
	r := theme.Reader()
	ws := p.ws
	deleting := ui.NewSignal(false)
	errText := ui.NewSignal("")
	closeDialog := func() {
		if deleting.Peek() {
			return
		}
		errText.Set("")
		ws.deleteTarget.Set("")
	}
	ui.DynamicOn(func() deleteKey {
		return deleteKey{id: ws.deleteTarget.Get(), deleting: deleting.Get()}
	}, func(k deleteKey) {
		if k.id == "" {
			return
		}
		b, ok := ws.botByID(k.id)
		if !ok {
			return
		}
		title := locales.BotsDeleteTitle(b.Name)
		owned := ws.ownedGroupNames(k.id)
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			DialogKey:       "bots-delete-confirm",
			Label:           title,
			Icon:            icons.Trash2,
			Title:           title,
			Detail:          locales.BotsDeleteDetail(),
			CancelKey:       "bots-delete-cancel",
			CancelLabel:     locales.CommonCancel,
			CancelDisabled:  k.deleting,
			ConfirmKey:      "bots-delete-ok",
			ConfirmLabel:    locales.CommonDelete(),
			ConfirmTone:     overlay.DialogToneDanger,
			ConfirmDisabled: k.deleting,
			Body: func() {
				if owned != "" {
					ui.Text(locales.BotsDeleteOwnerNote(owned)).Style(
						s.FontSize(theme.FontControl), s.LineHeight(1.5),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					)
				}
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
				id := b.ID
				callRPC(p.view, rpcDelete, idArgs{ID: id}, func(_ json.RawMessage, err error) {
					if p.disposed {
						return
					}
					deleting.Set(false)
					if err != nil {
						errText.Set(locales.BotsDeleteFailed(err.Error()))
						return
					}
					ws.deleteTarget.Set("")
					ws.removeRecord(id)
				})
			},
		})
	})
}

const (
	newBotDialogWidth = 480
	configDialogWidth = 640
	// botConfigMaxH 让拍档配置这种长表单尽量占满窗口高度；groupConfigMaxH 是群配置弹窗的高度上限。
	botConfigMaxH       = 4096
	groupConfigMaxH     = 600
	newBotAvatarSize    = 56
	newBotInstrMinH     = 120
	newBotInstrMaxH     = 240
	newGroupDialogWidth = 440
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
			ui.Column().Style(s.Width(s.Fill), s.Height(height), s.Shrink(1), s.MinHeight(0)).Children(func() {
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

// buildNewBotDialog 在 ws.newBot 为真时弹出新建拍档：必须选一个文本模型（预选默认模型），
// 名字空着时用头像上的动物名，描述和指令可以先空着，权限跟随全局，建好后在「配置」里改。
func (p *pageCtrl) buildNewBotDialog() {
	ws := p.ws
	ui.Show(ws.newBot.Get, func() {
		d := &newBotDialog{
			p:          p,
			avatar:     ui.NewSignal(nextAvatar(p.deps.AvatarKeys, ws.bots)),
			model:      ui.NewSignal(""),
			name:       ui.NewSignal(""),
			desc:       ui.NewSignal(""),
			instr:      ui.NewSignal(""),
			creating:   ui.NewSignal(false),
			failed:     ui.NewSignal(false),
			avatarOpen: ui.NewSignal(false),
		}
		ui.OnCleanup(func() { d.disposed = true })
		// 预选默认模型；弹窗开着时用户才去添加模型、或选中的模型被删掉，也会补上一个能用的。
		ui.Watch(p.deps.defaultModel, func(id, _ string) {
			if !ui.Untrack(d.hasModel) {
				d.model.Set(id)
			}
		})
		d.build()
	})
}

type newBotDialog struct {
	p                                *pageCtrl
	avatar, model, name, desc, instr *ui.Signal[string]
	creating, failed, avatarOpen     *ui.Signal[bool]
	avatarEl                         ui.Element
	disposed                         bool
}

func (d *newBotDialog) valid() bool {
	return d.hasModel() && validValues(formValues{Name: d.name.Get(), Description: d.desc.Get(), Instructions: d.instr.Get()})
}

// hasModel 报告选中的模型还在可选的文本模型里。
func (d *newBotDialog) hasModel() bool {
	id := d.model.Get()
	return id != "" && slices.ContainsFunc(d.p.deps.models(), func(m pluginsurface.ModelInfo) bool { return m.ID == id })
}

// defaultName 是名字空着时用的名字：头像上的动物名，和别的拍档重名时加序号。
func (d *newBotDialog) defaultName() string {
	return uniqueBotName(cmp.Or(d.p.deps.avatarName(d.avatar.Get()), locales.BotsDefaultName()), d.p.ws.readBots())
}

// uniqueBotName 在 base 已被占用时加上序号，例如「小狐狸 2」。
func uniqueBotName(base string, bots []botRecord) string {
	taken := make(map[string]bool, len(bots))
	for _, b := range bots {
		taken[b.Name] = true
	}
	if !taken[base] {
		return base
	}
	for n := 2; ; n++ {
		if name := base + " " + strconv.Itoa(n); !taken[name] {
			return name
		}
	}
}

// close 关掉弹窗；是从建群弹窗过来的就回到建群。
func (d *newBotDialog) close() {
	if !d.creating.Peek() {
		d.p.ws.newBot.Set(false)
		d.p.ws.resumeGroupDraft("")
	}
}

// create 让插件建目录、写文件、建私聊会话并保存记录；名字空着时用默认名，成功后选中它并切到对话。
func (d *newBotDialog) create() {
	if d.creating.Peek() || !ui.Untrack(d.valid) {
		return
	}
	name := strings.TrimSpace(d.name.Peek())
	if name == "" {
		name = ui.Untrack(d.defaultName)
	}
	avatar, model := d.avatar.Peek(), d.model.Peek()
	desc, instr := strings.TrimSpace(d.desc.Peek()), d.instr.Peek()
	ws := d.p.ws
	d.creating.Set(true)
	d.failed.Set(false)
	patch := botPatch{Name: &name, Avatar: &avatar, Model: &model, Description: &desc, Instructions: &instr}
	callRPC(d.p.view, rpcCreate, patch, func(raw json.RawMessage, err error) {
		var res botResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if d.disposed {
			// 页面已经卸载：仍补上新记录，免得列表里缺它。
			if err == nil {
				ws.completeCreate(res.Bot, false)
			}
			return
		}
		d.creating.Set(false)
		if err != nil {
			d.failed.Set(true)
			return
		}
		ws.newBot.Set(false)
		if ws.groupDraft != nil {
			// 从建群弹窗过来的：留在建群流程里，把新拍档勾上。
			ws.completeCreate(res.Bot, false)
			ws.resumeGroupDraft(res.Bot.ID)
			return
		}
		ws.completeCreate(res.Bot, true)
	})
}

func (d *newBotDialog) build() {
	r := theme.Reader()
	ws := d.p.ws
	overlay.ModalDialog(overlay.ModalDialogSpec{
		DialogKey:  "bots-newbot",
		Label:      locales.BotsNewAgent,
		Width:      newBotDialogWidth,
		BlockClose: d.creating.Get,
		OnClose:    d.close,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20, theme.Space20, 0, theme.Space20), s.Gap(theme.Space16)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
					ui.Text(locales.BotsNewAgent).Style(
						s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
					)
					ui.Text(locales.BotsDraftHint).Style(
						s.FontSize(theme.FontSmall), s.SingleLine(true),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					)
				})
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
					buildAvatarButton("bots-newbot-avatar", d.p.deps, d.avatar.Get, newBotAvatarSize, d.avatarOpen, &d.avatarEl)
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space8)).Children(func() {
						form.TextField(form.TextFieldSpec{
							BoxKey:      "bots-newbot-name-box",
							InputKey:    "bots-newbot-name",
							Value:       d.name,
							Label:       locales.BotsNameLabel,
							Placeholder: d.defaultName,
							Height:      theme.HeightLG,
							AutoFocus:   true,
							MaxLength:   maxNameRunes,
							OnSubmit:    d.create,
						})
						form.TextField(form.TextFieldSpec{
							BoxKey:      "bots-newbot-desc-box",
							InputKey:    "bots-newbot-desc",
							Value:       d.desc,
							Label:       locales.BotsDescriptionPlaceholder,
							Placeholder: locales.BotsDescriptionPlaceholder,
							MaxLength:   maxDescriptionRunes,
							OnSubmit:    d.create,
						})
					})
				})
				d.buildModel(r)
				buildInstructionsField("bots-newbot-instr", d.instr, newBotInstrMinH, newBotInstrMaxH)
				ui.Show(d.failed.Get, func() {
					ui.Text(locales.BotsCreateFailed).Style(
						s.FontSize(theme.FontCaption),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
					)
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(theme.Space20), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				action.Button(action.ButtonSpec{
					Key: "bots-newbot-cancel", Label: locales.CommonCancel, Tone: action.ToneSecondary, Size: action.SizeXL,
					Disabled: d.creating.Get, OnClick: d.close,
				})
				action.Button(action.ButtonSpec{
					Key: "bots-newbot-ok", Tone: action.TonePrimary, Size: action.SizeXL,
					Label: func() string {
						if d.creating.Get() {
							return locales.BotsCreating()
						}
						return locales.CommonCreate()
					},
					Disabled: func() bool { return d.creating.Get() || !d.valid() },
					OnClick:  d.create,
				})
			})
			buildAvatarPicker(avatarPickerSpec{
				key:      "bots-newbot-avatar",
				deps:     d.p.deps,
				open:     d.avatarOpen,
				anchor:   &d.avatarEl,
				selected: d.avatar.Get,
				used:     func() map[string]bool { return usedAvatars(ws.bots, "") },
				onPick:   d.avatar.Set,
			})
		},
	})
}

// buildModel 渲染必选的模型菜单；一个文本模型都没有时说明去哪里添加，「创建」保持不可点。
func (d *newBotDialog) buildModel(r ui.Reader[theme.Palette]) {
	deps := d.p.deps
	ui.Column().Key("bots-newbot-model").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
			fieldLabel(locales.BotsFieldModel)
			if deps.ModelMenu == nil {
				return
			}
			ui.DynamicOn(d.model.Get, func(sel string) {
				deps.ModelMenu(modelMenuSpec{
					Key: "bots-newbot-model-menu", Selected: sel, Width: modelPickerWidth, NoEngines: true,
					Placeholder: locales.BotsModelRequired,
					Disabled:    func() bool { return d.creating.Get() || len(deps.models()) == 0 },
					OnSelect:    d.model.Set,
				})
			})
		})
		ui.Show(func() bool { return len(deps.models()) == 0 }, func() {
			ui.Text(locales.BotsNoTextModel).Style(
				s.FontSize(theme.FontCaption), s.LineHeight(1.5),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })),
			)
		})
	})
}

// buildNewGroupDialog 在 ws.newGroup 为真时弹出新建群组：可选的群名、至少 2 个成员和群主（默认第一个勾上的成员）。
// 中途去新建拍档时表单先收进 ws.groupDraft，回来时原样恢复。
func (p *pageCtrl) buildNewGroupDialog() {
	ws := p.ws
	ui.Show(ws.newGroup.Get, func() {
		draft := ws.takeGroupDraft()
		d := &newGroupDialog{
			p:        p,
			name:     ui.NewSignal(draft.name),
			picked:   ui.NewSignalFunc(draft.picked, slices.Equal),
			owner:    ui.NewSignal(draft.owner),
			creating: ui.NewSignal(false),
			errText:  ui.NewSignal(""),
		}
		d.build()
	})
}

type newGroupDialog struct {
	p           *pageCtrl
	name, owner *ui.Signal[string] // owner 是用户在下拉里选的群主，实际群主见 ownerOf
	picked      *ui.Signal[[]string]
	creating    *ui.Signal[bool]
	errText     *ui.Signal[string]
}

func (d *newGroupDialog) close() {
	if !d.creating.Peek() {
		d.p.ws.newGroup.Set(false)
	}
}

func (d *newGroupDialog) toggle(id string) {
	cur := slices.Clone(d.picked.Peek())
	if i := slices.Index(cur, id); i >= 0 {
		cur = slices.Delete(cur, i, i+1)
		// 取消勾选的正是选好的群主时，退回第一个勾上的成员；再勾回来也不自动恢复。
		if d.owner.Peek() == id {
			d.owner.Set("")
		}
	} else {
		cur = append(cur, id)
	}
	d.picked.Set(cur)
}

// ownerOf 是建群后的群主：选过且还勾着的那位，否则是第一个勾上的成员。
func (d *newGroupDialog) ownerOf() string {
	picked := d.picked.Get()
	if o := d.owner.Get(); slices.Contains(picked, o) {
		return o
	}
	if len(picked) > 0 {
		return picked[0]
	}
	return ""
}

// newAgent 先收起群表单去新建拍档；建好回来时新拍档已勾上，放弃则原样回来。
func (d *newGroupDialog) newAgent() {
	if d.creating.Peek() {
		return
	}
	ws := d.p.ws
	ws.groupDraft = &groupDraft{name: d.name.Peek(), picked: slices.Clone(d.picked.Peek()), owner: d.owner.Peek()}
	ws.newGroup.Set(false)
	ws.openNewBot()
}

func (d *newGroupDialog) create() {
	if d.creating.Peek() || len(d.picked.Peek()) < minMembers {
		return
	}
	d.creating.Set(true)
	d.errText.Set("")
	d.p.ws.createGroup(strings.TrimSpace(d.name.Peek()), d.picked.Peek(), ui.Untrack(d.ownerOf), func(err error) {
		if d.p.disposed {
			return
		}
		d.creating.Set(false)
		if err != nil {
			d.errText.Set(locales.BotsGroupCreateFailed(err.Error()))
			return
		}
		d.p.ws.newGroup.Set(false)
	})
}

func (d *newGroupDialog) build() {
	r := theme.Reader()
	ws := d.p.ws
	ids := ui.NewMemoFunc(func() []string { return sortedBotIDs(ws.readBots(), ws.deps.meta, "") }, slices.Equal)
	overlay.ModalDialog(overlay.ModalDialogSpec{
		DialogKey:  "bots-newgroup",
		Label:      locales.BotsNewGroup,
		Width:      newGroupDialogWidth,
		BlockClose: d.creating.Get,
		OnClose:    d.close,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20, theme.Space20, 0, theme.Space20), s.Gap(theme.Space12)).Children(func() {
				ui.Text(locales.BotsNewGroup).Style(
					s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
				form.TextField(form.TextFieldSpec{
					BoxKey:      "bots-newgroup-name-box",
					InputKey:    "bots-newgroup-name",
					Value:       d.name,
					Label:       locales.BotsGroupNameLabel,
					Placeholder: locales.BotsGroupNamePlaceholder,
					Height:      theme.HeightLG,
					AutoFocus:   true,
					OnSubmit:    d.create,
				})
				ui.Text(locales.BotsGroupPickMembers).Style(
					s.FontSize(theme.FontSmall),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				)
				layout.NativeScroll("bots-newgroup-list", nil, layout.NativeScrollOptions{MaxHeight: 300, FitContent: true}, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						ui.For(ids, func(id string) string { return id }, func(id string) { d.buildPick(r, id) })
					})
				})
				d.buildNewAgentRow(r)
				ui.Text(locales.BotsGroupOwner).Style(
					s.FontSize(theme.FontSmall), s.Padding(theme.Space4, 0, 0, 0),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				)
				buildOwnerSelect(ws, ownerSelectSpec{
					key:     "bots-newgroup-owner",
					value:   d.ownerOf,
					members: d.picked.Get,
					onPick:  d.owner.Set,
				})
				buildOwnerHint(r)
				ui.Show(func() bool { return d.errText.Get() != "" }, func() {
					ui.Text(d.errText).Style(
						s.FontSize(theme.FontCaption),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
					)
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(theme.Space20), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				action.Button(action.ButtonSpec{
					Key: "bots-newgroup-cancel", Label: locales.CommonCancel, Tone: action.ToneSecondary, Size: action.SizeXL,
					Disabled: d.creating.Get, OnClick: d.close,
				})
				action.Button(action.ButtonSpec{
					Key: "bots-newgroup-ok", Label: locales.CommonCreate, Tone: action.TonePrimary, Size: action.SizeXL,
					Disabled: func() bool { return d.creating.Get() || len(d.picked.Get()) < minMembers },
					OnClick:  d.create,
				})
			})
		},
	})
}

// buildNewAgentRow 是成员列表下的「新建拍档」行：拍档不够或想拉新成员时不用离开建群流程。
func (d *newGroupDialog) buildNewAgentRow(r ui.Reader[theme.Palette]) {
	action.RowSurface(primitive.ClickableBoxSpec{
		Key:        "bots-newgroup-newagent",
		Label:      locales.BotsNewAgent,
		Tone:       primitive.ToneGhost,
		Radius:     primitive.RadiusBtn,
		Padding:    s.Padding(6, 8),
		Gap:        theme.Space10,
		Align:      s.Center,
		ExtraStyle: []s.Attr{theme.HoverOf(r)},
		Disabled:   d.creating.Get,
		OnClick:    d.newAgent,
		Children: func(primitive.InteractiveState) {
			ui.Box().Style(
				s.Width(memberAvatarSize), s.Height(memberAvatarSize), s.Radius(memberAvatarSize/2),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.BorderWidth(1),
				s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Line })),
			).Children(func() {
				ui.Icon(icons.Plus).Style(
					s.Width(13), s.Height(13),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				)
			})
			ui.Text(locales.BotsNewAgent).Style(
				s.FontSize(theme.FontControl), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
		},
	})
}

// buildPick 是成员勾选行：头像、名字，选中时右侧打勾。
func (d *newGroupDialog) buildPick(r ui.Reader[theme.Palette], id string) {
	ws, deps := d.p.ws, d.p.deps
	bot := func() botRecord { return ws.readRecord(id) }
	picked := func() bool { return slices.Contains(d.picked.Get(), id) }
	action.RowSurface(primitive.ClickableBoxSpec{
		Key:        "bots-newgroup-pick-" + id,
		Label:      func() string { return bot().Name },
		Tone:       primitive.ToneGhost,
		Radius:     primitive.RadiusBtn,
		Padding:    s.Padding(6, 8),
		Gap:        theme.Space10,
		Align:      s.Center,
		Role:       ui.RoleCheckBox,
		Selected:   picked,
		ExtraStyle: []s.Attr{theme.HoverOf(r)},
		OnClick:    func() { d.toggle(id) },
		Children: func(primitive.InteractiveState) {
			buildAvatar("bots-newgroup-av-"+id, deps, func() string { return bot().Avatar }, memberAvatarSize)
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return bot().Name }).Style(
					s.FontSize(theme.FontControl), s.MinWidth(0), s.Shrink(1), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
				ui.Show(func() bool { return d.ownerOf() == id }, func() { ownerBadge("bots-newgroup-owner-" + id) })
			})
			ui.Box().Style(
				s.Width(18), s.Height(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.BorderWidth(1.5),
				s.Dynamic(func() s.Attr {
					cur := r.Get()
					if picked() {
						return s.Of(s.Background(cur.Accent), s.BorderColor(cur.Accent))
					}
					return s.Of(s.Background(s.Transparent), s.BorderColor(cur.Line))
				}),
			).Children(func() {
				ui.Show(picked, func() {
					ui.Icon(icons.Check).Style(
						s.Width(11), s.Height(11),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.OnAccent })),
					)
				})
			})
		},
	})
}

// ownedGroupNames 是 botID 当群主的群名（用顿号等分隔），删除确认里提示这些群的群主会转给别人。
func (ws *botsWorkspace) ownedGroupNames(botID string) string {
	var names []string
	for _, g := range ws.groups {
		if g.Owner == botID {
			names = append(names, g.Name)
		}
	}
	return strings.Join(names, locales.BotsNameSeparator())
}
