// dialogs.go 托管删除智能体的确认弹窗（记录移除、会话归档，目录留在磁盘上）与新建群组弹窗。
package bots

import (
	"encoding/json"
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

const newGroupDialogWidth = 440

// buildNewGroupDialog 在 ws.newGroup 为真时弹出新建群组：可选的群名与至少 2 个成员。
func (p *pageCtrl) buildNewGroupDialog() {
	ws := p.ws
	ui.Show(ws.newGroup.Get, func() {
		d := &newGroupDialog{
			p: p, name: ui.NewSignal(""), picked: ui.NewSignalFunc[[]string](nil, slices.Equal),
			creating: ui.NewSignal(false), errText: ui.NewSignal(""),
		}
		d.build()
	})
}

type newGroupDialog struct {
	p        *pageCtrl
	name     *ui.Signal[string]
	picked   *ui.Signal[[]string]
	creating *ui.Signal[bool]
	errText  *ui.Signal[string]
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
	} else {
		cur = append(cur, id)
	}
	d.picked.Set(cur)
}

func (d *newGroupDialog) create() {
	if d.creating.Peek() || len(d.picked.Peek()) < minMembers {
		return
	}
	d.creating.Set(true)
	d.errText.Set("")
	d.p.ws.createGroup(strings.TrimSpace(d.name.Peek()), d.picked.Peek(), func(err error) {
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
				ui.Show(func() bool { return len(ids.Get()) < minMembers }, func() {
					ui.Text(locales.BotsGroupNeedTwoBots).Style(
						s.FontSize(theme.FontSmall), s.Padding(theme.Space8, 0),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					)
				})
				layout.NativeScroll("bots-newgroup-list", nil, layout.NativeScrollOptions{MaxHeight: 300, FitContent: true}, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						ui.For(ids, func(id string) string { return id }, func(id string) { d.buildPick(r, id) })
					})
				})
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
			ui.Text(func() string { return bot().Name }).Style(
				s.FontSize(theme.FontControl), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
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
