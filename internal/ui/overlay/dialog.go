// dialog.go 提供零 *app 耦合的模态弹窗（ModalDialog）与标准确认弹窗（ConfirmDialog）。
// 遵循 Satin 弹窗规范：只在必须打断用户做决定时使用，主动作按钮固定在右下角最右侧。
package overlay

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/action"
	"plume/internal/ui/theme"
)

// DialogActionTone 定义弹窗底部操作按钮的语义色档位。
type DialogActionTone uint8

const (
	DialogToneSecondary DialogActionTone = iota
	DialogTonePrimary
	DialogToneDanger
)

// ModalDialogSpec 描述居中模态弹窗的尺寸、遮罩与关闭回调。
type ModalDialogSpec struct {
	BackdropKey string
	DialogKey   string
	Label       string
	Width       float32
	MinWidth    float32
	EstHeight   float32
	BlockClose  bool
	OnClose     func()
	Body        func()
}

// ConfirmDialogSpec 描述标准确认弹窗（标题、可选警示图标、说明/自定义体与取消/确认按钮）。
type ConfirmDialogSpec struct {
	BackdropKey  string
	DialogKey    string
	Label        string
	Width        float32
	MinWidth     float32
	EstHeight    float32
	Icon         *ui.SVG
	IconSize     float32
	IconColor    ui.Color
	Title        string
	TitleSize    float32
	Detail       string
	DetailSize   float32
	DetailLH     float32
	Body         func()
	CancelKey    string
	CancelLabel  string
	ConfirmKey   string
	ConfirmLabel string
	ConfirmTone  DialogActionTone
	OnCancel     func()
	OnConfirm    func()
}

// ModalDialog 渲染带半透明暗幕的居中模态卡片，支持外侧点击与 Escape 关闭。
func ModalDialog(c *ui.Context, p theme.Palette, spec ModalDialogSpec) {
	winW, winH := c.Size()
	minW := spec.MinWidth
	if minW <= 0 {
		minW = 300
	}
	targetW := spec.Width
	if targetW <= 0 {
		targetW = 400
	}
	dialogW := min(targetW, max(minW, winW-32))

	scrimAlpha := theme.Lerp(0.40, 0.50, p.DarkMix)

	backdropKey := spec.BackdropKey
	if backdropKey == "" {
		backdropKey = spec.DialogKey + "-backdrop"
	}

	ui.Overlay(c, func() {
		p.Motion(ui.Box(c.Key(backdropKey)).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, scrimAlpha)), motion.BackdropFade())

		card := p.CacheLayer(p.Motion(ui.Column(c.Key(spec.DialogKey)).Absolute().Width(dialogW).
			Radius(p.RDialog).Background(p.Float).Border(1, p.LineFloat).Clip().
			Modal().Role(ui.RoleDialog).Label(spec.Label), motion.Dialog()))
		p.ApplyDialogShadow(card)

		estH := spec.EstHeight
		if estH <= 0 {
			estH = 176
		}
		if h := card.Bounds().H; h > 40 {
			estH = h
		}
		card.Left((winW - dialogW) / 2).Top(max(float32(24), (winH-estH)/2))

		if !spec.BlockClose && spec.OnClose != nil && (card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape)) {
			spec.OnClose()
		}

		if spec.Body != nil {
			card.Children(spec.Body)
		}
	})
}

// ConfirmDialog 渲染标准确认弹窗，取消按钮居左、确认按钮固定居右。
func ConfirmDialog(c *ui.Context, p theme.Palette, spec ConfirmDialogSpec) {
	label := spec.Label
	if label == "" {
		label = spec.Title
	}
	titleSize := spec.TitleSize
	if titleSize <= 0 {
		titleSize = theme.FontTitle
	}
	detailSize := spec.DetailSize
	if detailSize <= 0 {
		detailSize = theme.FontControl
	}
	detailLH := spec.DetailLH
	if detailLH <= 0 {
		detailLH = 1.5
	}
	cancelLabel := spec.CancelLabel
	if cancelLabel == "" {
		cancelLabel = "Cancel"
	}
	gap := theme.Space8
	if spec.Icon != nil || spec.Body != nil {
		gap = theme.Space12
	}

	ModalDialog(c, p, ModalDialogSpec{
		BackdropKey: spec.BackdropKey,
		DialogKey:   spec.DialogKey,
		Label:       label,
		Width:       spec.Width,
		MinWidth:    spec.MinWidth,
		EstHeight:   spec.EstHeight,
		OnClose:     spec.OnCancel,
		Body: func() {
			ui.Column(c).FillWidth().Padding(theme.Space20, theme.Space20, 0, theme.Space20).Gap(gap).Children(func() {
				if spec.Icon != nil {
					iconSize := spec.IconSize
					if iconSize <= 0 {
						iconSize = 18
					}
					iconColor := spec.IconColor
					if iconColor == (ui.Color{}) {
						iconColor = p.Danger
					}
					rowGap := theme.Space8
					if iconSize >= 20 {
						rowGap = theme.Space10
					}
					ui.Row(c).FillWidth().Gap(rowGap).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, spec.Icon).Size(iconSize, iconSize).TextColor(iconColor).Shrink(0)
						ui.Text(c, spec.Title).FontSize(titleSize).FontWeight(theme.WeightMedium).TextColor(p.Ink)
					})
				} else {
					ui.Text(c, spec.Title).FontSize(titleSize).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				}
				if spec.Detail != "" {
					ui.Text(c, spec.Detail).FontSize(detailSize).LineHeight(detailLH).TextColor(p.InkMuted)
				}
				if spec.Body != nil {
					spec.Body()
				}
			})
			ui.Row(c).FillWidth().Padding(theme.Space20).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				DialogActionButton(c, p, spec.CancelKey, cancelLabel, DialogToneSecondary, false, spec.OnCancel)
				DialogActionButton(c, p, spec.ConfirmKey, spec.ConfirmLabel, spec.ConfirmTone, false, spec.OnConfirm)
			})
		},
	})
}

// DialogActionButton 渲染弹窗底部的 34px 标准主/次/危险操作按钮。
func DialogActionButton(c *ui.Context, p theme.Palette, key, label string, tone DialogActionTone, disabled bool, onClick func()) {
	btnTone := action.ToneSecondary
	switch tone {
	case DialogTonePrimary:
		btnTone = action.TonePrimary
	case DialogToneDanger:
		btnTone = action.ToneDanger
	}
	action.Button(c, p, action.ButtonSpec{
		Key:      key,
		Label:    label,
		Tone:     btnTone,
		Size:     action.SizeXL,
		Disabled: disabled,
		OnClick:  onClick,
	})
}
