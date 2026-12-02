// dialog.go 是根包对 internal/ui/overlay 模态弹窗与确认弹窗的轻量适配层。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/overlay"
)

type dialogActionTone = overlay.DialogActionTone

const (
	dialogToneSecondary = overlay.DialogToneSecondary
	dialogTonePrimary   = overlay.DialogTonePrimary
	dialogToneDanger    = overlay.DialogToneDanger
)

type modalDialogSpec struct {
	backdropKey string
	dialogKey   string
	label       string
	width       float32
	minWidth    float32
	estHeight   float32
	blockClose  bool
	onClose     func()
	body        func()
}

type confirmDialogSpec struct {
	backdropKey  string
	dialogKey    string
	label        string
	width        float32
	minWidth     float32
	estHeight    float32
	icon         *ui.SVG
	iconSize     float32
	iconColor    ui.Color
	title        string
	titleSize    float32
	detail       string
	detailSize   float32
	detailLH     float32
	body         func()
	cancelKey    string
	cancelLabel  string
	confirmKey   string
	confirmLabel string
	confirmTone  dialogActionTone
	onCancel     func()
	onConfirm    func()
}

func (a *app) buildModalDialog(c *ui.Context, p palette, spec modalDialogSpec) {
	overlay.ModalDialog(c, p.core, overlay.ModalDialogSpec{
		BackdropKey: spec.backdropKey,
		DialogKey:   spec.dialogKey,
		Label:       spec.label,
		Width:       spec.width,
		MinWidth:    spec.minWidth,
		EstHeight:   spec.estHeight,
		BlockClose:  spec.blockClose,
		OnClose:     spec.onClose,
		Body:        spec.body,
	})
}

func (a *app) buildConfirmDialog(c *ui.Context, p palette, spec confirmDialogSpec) {
	cancelLabel := spec.cancelLabel
	if cancelLabel == "" {
		cancelLabel = locales.In(c.Locale()).CommonCancel()
	}
	overlay.ConfirmDialog(c, p.core, overlay.ConfirmDialogSpec{
		BackdropKey:  spec.backdropKey,
		DialogKey:    spec.dialogKey,
		Label:        spec.label,
		Width:        spec.width,
		MinWidth:     spec.minWidth,
		EstHeight:    spec.estHeight,
		Icon:         spec.icon,
		IconSize:     spec.iconSize,
		IconColor:    spec.iconColor,
		Title:        spec.title,
		TitleSize:    spec.titleSize,
		Detail:       spec.detail,
		DetailSize:   spec.detailSize,
		DetailLH:     spec.detailLH,
		Body:         spec.body,
		CancelKey:    spec.cancelKey,
		CancelLabel:  cancelLabel,
		ConfirmKey:   spec.confirmKey,
		ConfirmLabel: spec.confirmLabel,
		ConfirmTone:  spec.confirmTone,
		OnCancel:     spec.onCancel,
		OnConfirm:    spec.onConfirm,
	})
}

func (a *app) dialogActionButton(c *ui.Context, key, label string, tone dialogActionTone, disabled bool, p palette, onClick func()) {
	overlay.DialogActionButton(c, p.core, key, label, tone, disabled, onClick)
}

func (a *app) applyDialogShadow(el ui.Element, p palette) {
	p.core.ApplyDialogShadow(el)
}
