// dialog.go 提供零 *app 耦合的模态弹窗（ModalDialog）与标准确认弹窗（ConfirmDialog）。
// 遵循 Satin 弹窗规范：只在必须打断用户做决定时使用，主动作按钮固定在右下角最右侧。
package overlay

import (
	s "github.com/egoist/mygo/style"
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
	BackdropKey     string
	DialogKey       string
	Label           string
	LabelFunc       func() string // 可选响应式无障碍标签（非空时优先于 Label），供拼接后的文案随语言原地更新
	Width           float32
	MinWidth        float32
	EstHeight       float32
	BlockClose      bool
	BlockCloseFunc  func() bool // 可选动态阻断关闭回调（如子浮层打开期间为 true）
	BlockEscape     bool
	BlockEscapeFunc func() bool // 可选动态阻断 Escape 关闭回调（如输入框聚焦时先退焦）
	OnEscape        func() bool // 可选 Escape 拦截回调（返回 true 表示已消费，如输入框退焦；false 则继续走默认关闭）
	OnClose         func()
	Body            func()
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
	BlockCloseFunc    func() bool
	Icon              *ui.SVG
	IconSize          float32
	IconColor         s.Color
	Title             string
	TitleSize         float32
	Detail            string
	DetailSize        float32
	DetailLH          float32
	Body              func()
	CancelKey         string
	CancelLabel       string
	CancelLabelFunc   func() string // 可选响应式取消按钮文案，非空时优先于 CancelLabel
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

// ModalDialog 渲染带半透明暗幕的居中模态卡片，支持暗幕按下与 Escape 关闭。
// 动效与交互对齐旧版 Plume Overlay：200ms EasePlumeOut 原地 0.98→1 缩放淡入、120ms EasePlumeIn 原地淡出，
// 零纵向位移与零元素级缩放（规避大屏 CPU ClipMask），整屏暗幕拦截点击穿透并遵循应用内三态 ReduceMotion。
func ModalDialog(spec ModalDialogSpec) {
	c := ui.Current()
	winSize := c.Size()
	minW := spec.MinWidth
	if minW <= 0 {
		minW = 300
	}
	targetW := spec.Width
	if targetW <= 0 {
		targetW = 400
	}

	pal := theme.Reader()
	backdropAttr := theme.LiveDialogBackdrop()

	backdropKey := spec.BackdropKey
	if backdropKey == "" {
		backdropKey = spec.DialogKey + "-backdrop"
	}

	isCloseBlocked := func() bool {
		return spec.BlockClose || (spec.BlockCloseFunc != nil && spec.BlockCloseFunc())
	}
	isEscapeBlocked := func() bool {
		return spec.BlockEscape || (spec.BlockEscapeFunc != nil && spec.BlockEscapeFunc())
	}

	ui.Overlay(func() {
		// 整屏暗幕主动消费指针按下，阻止点击/悬停/顶部标题栏拖动穿透底层窗口，并按 mousedown 立即关闭。
		// 严禁在 card 上叠写 OnPressOutside，避免点击浮在更上层的 Toast 时误关弹窗。
		suppressPress := false
		backdrop := ui.Box().Key(backdropKey).Style(
			s.Position(s.Absolute),
			s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			s.Background(func() s.Color {
				return s.RGBA(0, 0, 0, theme.Lerp(0.40, 0.50, pal.Get().DarkMix))
			}),
			backdropAttr,
		)
		backdrop.OnPress(func(down bool) {
			if !down {
				suppressPress = false
				return
			}
			if isCloseBlocked() {
				// 当次按下瞬间若存在子浮层/禁用态，锁存至松手，避免子浮层关闭后穿透关闭主弹窗。
				suppressPress = true
				return
			}
			if !suppressPress && spec.OnClose != nil {
				spec.OnClose()
			}
		})

		host := ui.Box().Key(spec.DialogKey+"-host").Style(
			s.Position(s.Absolute),
			s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center),
			backdropAttr,
		).PassThrough(true)
		host.Children(func() {
			card := ui.Column().Key(spec.DialogKey).Style(
				s.Width(func() s.Length {
					return s.Px(min(targetW, max(minW, winSize.Get().Width-32)))
				}),
				s.MaxHeight(func() s.Length {
					return s.Px(max(float32(200), winSize.Get().Height-32))
				}),
				s.Radius(func() float32 { return pal.Get().RDialog }),
				s.Background(func() s.Color { return pal.Get().Float }),
				s.BorderWidth(1),
				s.BorderColor(func() s.Color { return pal.Get().LineFloat }),
				s.Overflow(s.Clip),
				s.Dynamic(func() s.Attr { return theme.DialogShadowAttr(pal.Get().DarkMix) }),
			).Modal().Role(ui.RoleDialog)
			if spec.LabelFunc != nil {
				card.Label(spec.LabelFunc)
			} else {
				card.Label(spec.Label)
			}

			theme.AttachDialogEnterScale(card)
			// 统一在此处承接弹窗内 Escape：先交由 OnEscape 处理（如输入框退焦），未消费再按阻断条件关闭弹窗。
			card.OverlayShortcut(0, ui.KeyEscape, func() {
				if spec.OnEscape != nil && spec.OnEscape() {
					return
				}
				if !isCloseBlocked() && !isEscapeBlocked() && spec.OnClose != nil {
					spec.OnClose()
				}
			})
			if spec.Body != nil {
				card.Children(spec.Body)
			}
		})
	})
}

// ConfirmDialog 渲染标准确认弹窗，取消按钮居左、确认按钮固定居右。
func ConfirmDialog(spec ConfirmDialogSpec) {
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

	ModalDialog(ModalDialogSpec{
		BackdropKey:    spec.BackdropKey,
		DialogKey:      spec.DialogKey,
		Label:          label,
		Width:          spec.Width,
		MinWidth:       spec.MinWidth,
		EstHeight:      spec.EstHeight,
		BlockClose:     spec.BlockClose,
		BlockCloseFunc: spec.BlockCloseFunc,
		OnClose:        spec.OnCancel,
		Body: func() {
			r := theme.Reader()
			inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
			mutedCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20, theme.Space20, 0, theme.Space20), s.Gap(gap)).Children(func() {
				if spec.Icon != nil {
					iconSize := spec.IconSize
					if iconSize <= 0 {
						iconSize = 18
					}
					iconColorFn := theme.ColorOf(r, func(cur theme.Palette) s.Color {
						if spec.IconColor.IsSet() && spec.IconColor.A > 0 {
							return spec.IconColor
						}
						return cur.Danger
					})
					rowGap := theme.Space8
					if iconSize >= 20 {
						rowGap = theme.Space10
					}
					ui.Row().Style(s.Width(s.Fill), s.Gap(rowGap), s.Align(s.Center)).Children(func() {
						ui.Icon(spec.Icon).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(iconColorFn), s.NoShrink(true))
						ui.Text(spec.Title).Style(s.FontSize(titleSize), s.FontWeight(theme.WeightMedium), s.TextColor(inkCol))
					})
				} else {
					ui.Text(spec.Title).Style(s.FontSize(titleSize), s.FontWeight(theme.WeightMedium), s.TextColor(inkCol))
				}
				if spec.Detail != "" {
					ui.Text(spec.Detail).Style(s.FontSize(detailSize), s.LineHeight(detailLH), s.TextColor(mutedCol))
				}
				if spec.Body != nil {
					spec.Body()
				}
			})
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.End), s.Padding(theme.Space20), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				action.Button(action.ButtonSpec{
					Key:       spec.CancelKey,
					Label:     cancelLabel,
					LabelFunc: spec.CancelLabelFunc,
					Tone:      action.ToneSecondary,
					Size:      action.SizeXL,
					Disabled:  spec.CancelDisabled,
					OnClick:   spec.OnCancel,
				})
				if spec.AlternateLabel != "" {
					DialogActionButton(spec.AlternateKey, spec.AlternateLabel, spec.AlternateTone, spec.AlternateDisabled, spec.OnAlternate)
				}
				DialogActionButton(spec.ConfirmKey, spec.ConfirmLabel, spec.ConfirmTone, spec.ConfirmDisabled, spec.OnConfirm)
			})
		},
	})
}

// DialogActionButton 渲染弹窗底部的 34px 标准主/次/危险操作按钮。
func DialogActionButton(key, label string, tone DialogActionTone, disabled bool, onClick func()) {
	btnTone := action.ToneSecondary
	switch tone {
	case DialogTonePrimary:
		btnTone = action.TonePrimary
	case DialogToneDanger:
		btnTone = action.ToneDanger
	}
	action.Button(action.ButtonSpec{
		Key:      key,
		Label:    label,
		Tone:     btnTone,
		Size:     action.SizeXL,
		Disabled: disabled,
		OnClick:  onClick,
	})
}
