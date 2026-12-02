// dialog.go 是根包对 internal/ui/overlay 模态弹窗与确认弹窗的轻量适配层。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/overlay"
	"plume/internal/ui/theme"
)

const dialogOverlayEpsilon float32 = 0.001

// dialogOverlayProgress 在窗口根节点驱动常驻浮层（设置、Cmd+K）的统一开关进度 [0, 1]：
// 入场 200ms EasePlumeOut，退场 120ms EasePlumeIn，支持半途平滑折返并严格遵循应用内三态 ReduceMotion。
func dialogOverlayProgress(c *ui.Context, key string, open, reduced bool) float32 {
	root := c.Root()
	target := float32(0)
	if open {
		target = 1
	}
	if reduced {
		return root.Jump(key, target)
	}
	anim := ui.Animation{
		Duration:  theme.DialogExitDuration,
		Ease:      theme.EasePlumeIn,
		NonMotion: true,
	}
	if open {
		anim.Duration = theme.DialogEnterDuration
		anim.Ease = theme.EasePlumeOut
	}
	return min(float32(1), max(float32(0), root.AnimateTo(key, target, anim)))
}

// dialogOverlayEffect 根据当前进度返回原地微缩放淡变效果；落定稳态时返回 nil 退回常规缓存绘制。
func dialogOverlayEffect(progress float32) ui.Effect {
	if progress >= 1-dialogOverlayEpsilon {
		return nil
	}
	scale := theme.DialogStartScale + (1-theme.DialogStartScale)*progress
	return theme.ScaleFadeEffect(scale, progress, theme.DialogEffectMargin)
}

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
