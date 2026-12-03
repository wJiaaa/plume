// dialog.go 是 internal/app 对 internal/ui/overlay 模态弹窗与确认弹窗的轻量适配层。
package app

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/overlay"
	"plume/internal/ui/theme"
)

const dialogOverlayEpsilon float32 = 0.001

// dialogOverlayMotion 在窗口根节点追踪常驻浮层（设置、Cmd+K）的统一开关轨迹：
// 入场 200ms EasePlumeOut，退场 120ms EasePlumeIn，支持半途平滑折返并严格遵循应用内三态 ReduceMotion；
// 中间帧仅由 Painter.AnimationFrame() 驱动纯重绘（repaintFrame），动画落定由 c.After 触发一次视图收尾。
func dialogOverlayMotion(c *ui.Context, key string, open, reduced bool) (track *theme.DialogMotionTrack, progress float32, moving bool) {
	track = ui.Local(c.Root(), key, func() theme.DialogMotionTrack { return theme.DialogMotionTrack{} })
	progress, moving, remaining := track.Sync(c.Now(), open, reduced)
	if moving && remaining > 0 {
		c.After(remaining)
	}
	return track, progress, moving
}

// dialogOverlayEffect 根据当前动效轨迹返回原地微缩放淡变效果；落定稳态时返回 nil 退回常规无缓存绘制。
func dialogOverlayEffect(track *theme.DialogMotionTrack, progress float32, moving bool) ui.Effect {
	if !moving && progress >= 1-dialogOverlayEpsilon {
		return nil
	}
	return theme.DialogScaleFadeEffect(track, theme.DialogEffectMargin)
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
