// dialog.go 提供零 *app 耦合的模态弹窗（ModalDialog）与标准确认弹窗（ConfirmDialog）。
// 遵循 Satin 弹窗规范：只在必须打断用户做决定时使用，主动作按钮固定在右下角最右侧。
package overlay

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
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
	BlockEscape bool
	OnClose     func()
	Body        func()
}

// ConfirmDialogSpec 描述标准确认弹窗（标题、可选警示图标、说明/自定义体与取消/确认按钮）。
type ConfirmDialogSpec struct {
	BackdropKey       string
	DialogKey         string
	Label             string
	Width             float32
	MinWidth          float32
	EstHeight         float32
	BlockClose        bool
	Icon              *ui.SVG
	IconSize          float32
	IconColor         ui.Color
	Title             string
	TitleSize         float32
	Detail            string
	DetailSize        float32
	DetailLH          float32
	Body              func()
	CancelKey         string
	CancelLabel       string
	CancelDisabled    bool
	AlternateKey      string // 可选次确认按钮（如「只撤回对话」与「连文件一起撤回」并列）
	AlternateLabel    string
	AlternateTone     DialogActionTone
	AlternateDisabled bool
	ConfirmKey        string
	ConfirmLabel      string
	ConfirmTone       DialogActionTone
	ConfirmDisabled   bool
	OnCancel          func()
	OnAlternate       func()
	OnConfirm         func()
}

// ModalDialog 渲染带半透明暗幕的居中模态卡片，支持外侧按下与 Escape 关闭。
// 动效与交互对齐旧版 Plume Overlay：200ms EasePlumeOut 原地 0.98→1 缩放淡入、120ms EasePlumeIn 原地淡出，
// 零纵向位移与零元素级缩放（规避大屏 CPU ClipMask），整屏暗幕拦截点击穿透并遵循应用内三态 ReduceMotion。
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
	maxH := max(float32(200), winH-32)

	scrimAlpha := theme.Lerp(0.40, 0.50, p.DarkMix)
	dialogTr := theme.DialogBackdropTransition(p.Reduced)

	backdropKey := spec.BackdropKey
	if backdropKey == "" {
		backdropKey = spec.DialogKey + "-backdrop"
	}

	ui.Overlay(c, func() {
		backdrop := p.Motion(
			ui.Box(c.Key(backdropKey)).Absolute().Left(0).Top(0).Right(0).Bottom(0).
				Background(ui.RGBA(0, 0, 0, scrimAlpha)),
			dialogTr,
		)
		// 整屏暗幕主动消费指针按下，阻止点击/悬停/顶部标题栏拖动穿透底层窗口，并按 mousedown 立即关闭。
		backdropPressed := backdrop.Pressed()
		suppressPress := ui.Local(backdrop, "modal-suppress-backdrop-press", func() bool { return false })
		if !backdropPressed {
			*suppressPress = false
		} else if spec.BlockClose {
			// 当次按下瞬间若存在子浮层/禁用态（BlockClose==true），锁存至松手，避免子浮层在 Pass 0 关闭后 Pass 1 穿透关闭主弹窗。
			*suppressPress = true
		}

		host := p.Motion(
			ui.Box(c.Key(spec.DialogKey+"-host")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
				Center().PassThrough(),
			dialogTr,
		)
		var card ui.Element
		host.Children(func() {
			card = ui.Column(c.Key(spec.DialogKey)).Width(dialogW).MaxHeight(maxH).
				Radius(p.RDialog).Background(p.Float).Border(1, p.LineFloat).Clip().
				Modal().Role(ui.RoleDialog).Label(spec.Label)
			fx := theme.DialogEnterScaleEffect(c, card, p.Reduced)
			p.CacheLayerIf(card, fx != nil)
			p.ApplyDialogShadow(card)
			card.Effect(fx)
			if spec.Body != nil {
				card.Children(spec.Body)
			}
		})

		// backdrop 覆盖整屏拦截卡片外点击；不用 card.PressedOutside()，避免点击浮在更上层的 Toast 时误关弹窗。
		// BlockEscape 仅阻止 Escape 快捷键关闭（供输入框 FocusBind 先退焦），绝不阻止点击暗幕关闭。
		backdropClose := backdropPressed && !*suppressPress
		escapeClose := !spec.BlockEscape && card.OverlayShortcut(0, ui.KeyEscape)
		if !spec.BlockClose && spec.OnClose != nil && (backdropClose || escapeClose) {
			spec.OnClose()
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
		BlockClose:  spec.BlockClose,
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
			ui.Row(c).FillWidth().Wrap().Justify(ui.End).Padding(theme.Space20).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				DialogActionButton(c, p, spec.CancelKey, cancelLabel, DialogToneSecondary, spec.CancelDisabled, spec.OnCancel)
				if spec.AlternateLabel != "" {
					DialogActionButton(c, p, spec.AlternateKey, spec.AlternateLabel, spec.AlternateTone, spec.AlternateDisabled, spec.OnAlternate)
				}
				DialogActionButton(c, p, spec.ConfirmKey, spec.ConfirmLabel, spec.ConfirmTone, spec.ConfirmDisabled, spec.OnConfirm)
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
