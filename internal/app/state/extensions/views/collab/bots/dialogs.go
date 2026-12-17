// dialogs.go 托管删除智能体的确认弹窗：记录移除、会话归档，目录留在磁盘上。
package bots

import (
	"encoding/json"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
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
