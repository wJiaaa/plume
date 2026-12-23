// dialog.go 实现窗口级通用模态弹窗 PlumeDialog 与确认弹窗 PlumeConfirmDialog。
package interaction

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type plumeDialogProps struct {
	Key             string  `json:"key,omitempty"`
	Open            bool    `json:"open,omitempty"`
	Title           string  `json:"title,omitempty"`
	Width           float64 `json:"width,omitempty"`
	CloseLabel      string  `json:"closeLabel,omitempty"`
	CancelLabel     string  `json:"cancelLabel,omitempty"`
	ConfirmLabel    string  `json:"confirmLabel,omitempty"`
	ConfirmTone     string  `json:"confirmTone,omitempty"`
	CancelDisabled  bool    `json:"cancelDisabled,omitempty"`
	ConfirmDisabled bool    `json:"confirmDisabled,omitempty"`
	HideClose       bool    `json:"hideClose,omitempty"`
	HideFooter      bool    `json:"hideFooter,omitempty"`
}

type plumeConfirmDialogProps struct {
	Key             string  `json:"key,omitempty"`
	Open            bool    `json:"open,omitempty"`
	Title           string  `json:"title,omitempty"`
	Detail          string  `json:"detail,omitempty"`
	Icon            string  `json:"icon,omitempty"`
	Width           float64 `json:"width,omitempty"`
	CancelLabel     string  `json:"cancelLabel,omitempty"`
	ConfirmLabel    string  `json:"confirmLabel,omitempty"`
	ConfirmTone     string  `json:"confirmTone,omitempty"`
	CancelDisabled  bool    `json:"cancelDisabled,omitempty"`
	ConfirmDisabled bool    `json:"confirmDisabled,omitempty"`
}

func mountPlumeDialog(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-dlg")
	}
	openFn := p.BoolFunc("open", false)
	titleFn := p.StringFunc("title")
	closeLabelFn := p.StringFunc("closeLabel")
	cancelLabelFn := p.StringFunc("cancelLabel")
	confirmLabelFn := p.StringFunc("confirmLabel")
	confirmToneFn := p.StringFunc("confirmTone")
	cancelDisabledFn := p.BoolFunc("cancelDisabled", false)
	confirmDisabledFn := p.BoolFunc("confirmDisabled", false)
	hideClose := p.Bool("hideClose", false)
	hideFooter := p.Bool("hideFooter", false)
	width := float32(p.Float("width", 420))
	if width <= 0 {
		width = 420
	}
	onClose := p.Callback("onClose")
	if onClose == nil {
		onClose = p.Callback("onCancel")
	}
	onConfirm := p.Callback("onConfirm")

	fireClose := func() {
		if ui.Untrack(cancelDisabledFn) {
			return
		}
		h.markTrustedInput()
		if onClose != nil {
			onClose()
		}
	}
	fireConfirm := func() {
		if ui.Untrack(confirmDisabledFn) {
			return
		}
		h.markTrustedInput()
		if onConfirm != nil {
			onConfirm()
		}
	}
	resolvedCloseLabel := func() string {
		if v := strings.TrimSpace(closeLabelFn()); v != "" {
			return v
		}
		return h.messages().PluginSurfaceClose()
	}
	resolvedCancelLabel := func() string {
		if v := strings.TrimSpace(cancelLabelFn()); v != "" {
			return v
		}
		return h.messages().CommonCancel()
	}

	ui.Show(openFn, func() {
		h.enterOverlay()
		ui.OnCleanup(func() {
			h.leaveOverlay()
		})
		overlay.ModalDialog(overlay.ModalDialogSpec{
			BackdropKey: key + "-backdrop",
			DialogKey:   key + "-dialog",
			Label:       titleFn,
			Width:       width,
			BlockClose:  cancelDisabledFn,
			OnClose:     fireClose,
			Body: func() {
				r := theme.Reader()
				inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
				ui.Column().Key(key+"-root").Style(
					s.Width(s.Fill), s.Padding(16, 18, 16, 18), s.Gap(12),
				).Children(func() {
					ui.Row().Key(key+"-hd").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Text(titleFn).Style(
							s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold),
							s.TextColor(inkCol), s.Grow(1), s.MinWidth(0),
						)
						if !hideClose {
							action.IconButton(action.IconSpec{
								Key:        key + "-close",
								Icon:       icons.Close,
								Label:      resolvedCloseLabel,
								Tooltip:    resolvedCloseLabel,
								Size:       26,
								IconSize:   13,
								Tone:       action.IconToneMuted,
								Disabled:   cancelDisabledFn,
								ShrinkZero: true,
								OnClick:    fireClose,
							})
						}
					})
					ui.Column().Key(key+"-body").Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						p.MountChildren()
					})
					if !hideFooter && (p.Has("cancelLabel") || p.Has("confirmLabel") || onConfirm != nil) {
						ui.Row().Key(key+"-foot").Style(
							s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(8), s.Padding(4, 0, 0, 0),
						).Children(func() {
							action.Button(action.ButtonSpec{
								Key:      key + "-cancel",
								Label:    resolvedCancelLabel,
								Tone:     action.ToneSecondary,
								Size:     action.SizeMD,
								Disabled: cancelDisabledFn,
								OnClick:  fireClose,
							})
							ui.Show(func() bool { return strings.TrimSpace(confirmLabelFn()) != "" }, func() {
								ui.DynamicOn(func() action.ButtonTone {
									return parseConfirmActionTone(confirmToneFn())
								}, func(btnTone action.ButtonTone) {
									action.Button(action.ButtonSpec{
										Key:      key + "-confirm",
										Label:    confirmLabelFn,
										Tone:     btnTone,
										Size:     action.SizeMD,
										Disabled: confirmDisabledFn,
										OnClick:  fireConfirm,
									})
								})
							})
						})
					}
				})
			},
		})
	})
}

func mountPlumeConfirmDialog(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-confirm")
	}
	openFn := p.BoolFunc("open", false)
	titleFn := p.StringFunc("title")
	detailFn := p.StringFunc("detail")
	cancelLabelFn := p.StringFunc("cancelLabel")
	confirmLabelFn := p.StringFunc("confirmLabel")
	cancelDisabledFn := p.BoolFunc("cancelDisabled", false)
	confirmDisabledFn := p.BoolFunc("confirmDisabled", false)
	confirmToneFn := p.StringFunc("confirmTone")
	width := float32(p.Float("width", 420))
	if width <= 0 {
		width = 420
	}
	iconFn := p.StringFunc("icon")
	onCancel := p.Callback("onCancel")
	onConfirm := p.Callback("onConfirm")

	fireCancel := func() {
		if ui.Untrack(cancelDisabledFn) {
			return
		}
		h.markTrustedInput()
		if onCancel != nil {
			onCancel()
		}
	}
	fireConfirm := func() {
		if ui.Untrack(confirmDisabledFn) {
			return
		}
		h.markTrustedInput()
		if onConfirm != nil {
			onConfirm()
		}
	}

	ui.Show(openFn, func() {
		h.enterOverlay()
		ui.OnCleanup(func() {
			h.leaveOverlay()
		})
		overlay.ModalDialog(overlay.ModalDialogSpec{
			BackdropKey: key + "-backdrop",
			DialogKey:   key + "-dialog",
			Label:       titleFn,
			Width:       width,
			BlockClose:  cancelDisabledFn,
			OnClose:     fireCancel,
			Body: func() {
				r := theme.Reader()
				inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
				mutedCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
				ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20, theme.Space20, 0, theme.Space20), s.Gap(theme.Space10)).Children(func() {
					ui.DynamicOn(iconFn, func(iconName string) {
						if trimmed := strings.TrimSpace(iconName); trimmed != "" {
							ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
								ui.Icon(icons.ByName(trimmed)).Style(
									s.Width(18), s.Height(18), s.NoShrink(true),
									s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
										if parseConfirmActionTone(confirmToneFn()) == action.ToneDanger {
											return cur.Danger
										}
										return cur.Accent
									})),
								)
								ui.Text(titleFn).Style(s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.TextColor(inkCol))
							})
							return
						}
						ui.Text(titleFn).Style(s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.TextColor(inkCol))
					})
					ui.Show(func() bool { return strings.TrimSpace(detailFn()) != "" }, func() {
						ui.Text(detailFn).Style(s.FontSize(theme.FontControl), s.LineHeight(1.5), s.TextColor(mutedCol))
					})
					p.MountChildren()
				})
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.End), s.Padding(theme.Space20), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
					action.Button(action.ButtonSpec{
						Key: key + "-cancel",
						Label: func() string {
							if v := strings.TrimSpace(cancelLabelFn()); v != "" {
								return v
							}
							return h.messages().CommonCancel()
						},
						Tone:     action.ToneSecondary,
						Size:     action.SizeXL,
						Disabled: cancelDisabledFn,
						OnClick:  fireCancel,
					})
					ui.DynamicOn(func() action.ButtonTone {
						return parseConfirmActionTone(confirmToneFn())
					}, func(btnTone action.ButtonTone) {
						action.Button(action.ButtonSpec{
							Key:      key + "-confirm",
							Label:    confirmLabelFn,
							Tone:     btnTone,
							Size:     action.SizeXL,
							Disabled: confirmDisabledFn,
							OnClick:  fireConfirm,
						})
					})
				})
			},
		})
	})
}

func parseConfirmActionTone(raw string) action.ButtonTone {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "danger":
		return action.ToneDanger
	case "secondary":
		return action.ToneSecondary
	default:
		return action.TonePrimary
	}
}
