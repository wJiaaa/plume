package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
)

// dialog.go 集中管理 Plume 的模态弹窗与确认框原语：
// - buildModalDialog：遮罩、卡片尺寸与垂直居中、阴影、Modal/Dialog 过渡、点击外侧与 Esc 关闭；
// - buildConfirmDialog：带可选警告图标、标题、说明/自定义内容与右下角取消/确认按钮的标准确认框；
// - dialogActionButton / applyDialogShadow：弹窗主/次/危险按钮与统一阴影。

type dialogActionTone uint8

const (
	dialogToneSecondary dialogActionTone = iota
	dialogTonePrimary
	dialogToneDanger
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

// buildModalDialog 渲染带半透明暗幕的居中模态卡片，并在允许关闭时响应外侧点击与 Escape。
func (a *app) buildModalDialog(c *ui.Context, p palette, spec modalDialogSpec) {
	winW, winH := c.Size()
	minW := spec.minWidth
	if minW <= 0 {
		minW = 300
	}
	targetW := spec.width
	if targetW <= 0 {
		targetW = 400
	}
	dialogW := min(targetW, max(minW, winW-32))

	scrimAlpha := float32(0.40)
	if p.dark {
		scrimAlpha = 0.50
	}

	backdropKey := spec.backdropKey
	if backdropKey == "" {
		backdropKey = spec.dialogKey + "-backdrop"
	}

	ui.Overlay(c, func() {
		ui.Box(c.Key(backdropKey)).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, scrimAlpha)).Transition(motion.BackdropFade())

		card := ui.Column(c.Key(spec.dialogKey)).Absolute().Width(dialogW).
			Radius(p.rDialog).Background(p.float).Border(1, p.lineFloat).Clip().
			Cache().Modal().Transition(motion.Dialog()).
			Role(ui.RoleDialog).Label(spec.label)
		a.applyDialogShadow(card, p)

		estH := spec.estHeight
		if estH <= 0 {
			estH = 176
		}
		if h := card.Bounds().H; h > 40 {
			estH = h
		}
		card.Left((winW - dialogW) / 2).Top(max(float32(24), (winH-estH)/2))

		if !spec.blockClose && spec.onClose != nil && (card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape)) {
			spec.onClose()
		}

		card.Children(spec.body)
	})
}

// buildConfirmDialog 渲染标准确认弹窗（标题、可选警示图标、说明文本或自定义内容体、右下角取消与确认按钮）。
func (a *app) buildConfirmDialog(c *ui.Context, p palette, spec confirmDialogSpec) {
	label := spec.label
	if label == "" {
		label = spec.title
	}
	titleSize := spec.titleSize
	if titleSize <= 0 {
		titleSize = 14
	}
	detailSize := spec.detailSize
	if detailSize <= 0 {
		detailSize = 13
	}
	detailLH := spec.detailLH
	if detailLH <= 0 {
		detailLH = 1.5
	}
	cancelLabel := spec.cancelLabel
	if cancelLabel == "" {
		cancelLabel = locales.In(c.Locale()).CommonCancel()
	}
	gap := float32(8)
	if spec.icon != nil || spec.body != nil {
		gap = 12
	}

	a.buildModalDialog(c, p, modalDialogSpec{
		backdropKey: spec.backdropKey,
		dialogKey:   spec.dialogKey,
		label:       label,
		width:       spec.width,
		minWidth:    spec.minWidth,
		estHeight:   spec.estHeight,
		onClose:     spec.onCancel,
		body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Gap(gap).Children(func() {
				if spec.icon != nil {
					iconSize := spec.iconSize
					if iconSize <= 0 {
						iconSize = 18
					}
					iconColor := spec.iconColor
					if iconColor == (ui.Color{}) {
						iconColor = p.danger
					}
					rowGap := float32(8)
					if iconSize >= 20 {
						rowGap = 10
					}
					ui.Row(c).FillWidth().Gap(rowGap).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, spec.icon).Size(iconSize, iconSize).TextColor(iconColor).Shrink(0)
						ui.Text(c, spec.title).FontSize(titleSize).FontWeight(500).TextColor(p.ink)
					})
				} else {
					ui.Text(c, spec.title).FontSize(titleSize).FontWeight(500).TextColor(p.ink)
				}
				if spec.detail != "" {
					ui.Text(c, spec.detail).FontSize(detailSize).LineHeight(detailLH).TextColor(p.inkMuted)
				}
				if spec.body != nil {
					spec.body()
				}
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				a.dialogActionButton(c, spec.cancelKey, cancelLabel, dialogToneSecondary, false, p, spec.onCancel)
				a.dialogActionButton(c, spec.confirmKey, spec.confirmLabel, spec.confirmTone, false, p, spec.onConfirm)
			})
		},
	})
}

func (a *app) dialogActionButton(c *ui.Context, key, label string, tone dialogActionTone, disabled bool, p palette, onClick func()) {
	btnTone := actionToneSecondary
	switch tone {
	case dialogTonePrimary:
		btnTone = actionTonePrimary
	case dialogToneDanger:
		btnTone = actionToneDanger
	}
	actionButton(c, p, actionButtonSpec{
		key:      key,
		label:    label,
		tone:     btnTone,
		size:     actionSizeXL,
		disabled: disabled,
		onClick:  onClick,
	})
}

func (a *app) applyDialogShadow(el ui.Element, p palette) {
	if p.dark {
		el.Shadow(0, 8, 22, -4, ui.RGBA(0, 0, 0, 0.28)).Shadow(0, 2, 6, -1, ui.RGBA(0, 0, 0, 0.16))
		return
	}
	el.Shadow(0, 8, 20, -4, ui.RGBA(0, 0, 0, 0.07)).Shadow(0, 2, 6, -1, ui.RGBA(0, 0, 0, 0.04))
}
