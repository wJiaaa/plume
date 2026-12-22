// dialog_widgets.go 将 Plume 原生窗口级模态确认弹窗（overlay.ModalDialog）与分区卡片细节暴露为强类型 JSX 标签。
package tsxhost

import (
	"fmt"
	"strings"
	"time"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func surfaceMessages(rec *surfaceRecord) locales.Messages {
	if rec != nil && rec.locale != nil {
		return locales.In(normalizeLocale(rec.locale.Get()))
	}
	return locales.In(locales.ActiveLocale())
}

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

type plumeScrollViewProps struct {
	Key         string  `json:"key,omitempty"`
	Label       string  `json:"label,omitempty"`
	TopInset    float64 `json:"topInset,omitempty"`
	BottomInset float64 `json:"bottomInset,omitempty"`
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

func (rec *surfaceRecord) enterOverlay(host *Host) {
	if rec == nil || rec.closed.Load() {
		return
	}
	if rec.openOverlays.Add(1) == 1 && host != nil && host.SetSurfaceOverlayOpen != nil {
		host.SetSurfaceOverlayOpen(rec.spec.SurfaceID, true)
	}
}

func (rec *surfaceRecord) leaveOverlay(host *Host) {
	if rec == nil {
		return
	}
	for {
		cur := rec.openOverlays.Load()
		if cur <= 0 {
			return
		}
		if rec.openOverlays.CompareAndSwap(cur, cur-1) {
			if cur == 1 && host != nil && host.SetSurfaceOverlayOpen != nil {
				host.SetSurfaceOverlayOpen(rec.spec.SurfaceID, false)
			}
			return
		}
	}
}

func registerPlumeDialogWidgets(app *tsx.App, host *Host, rec *surfaceRecord) {
	tsx.TypedComponent[plumeDialogProps](app, "PlumeDialog", func(p tsx.Props) { mountPlumeDialog(p, host, rec) })
	tsx.TypedComponent[plumeConfirmDialogProps](app, "PlumeConfirmDialog", func(p tsx.Props) { mountPlumeConfirmDialog(p, host, rec) })
	tsx.TypedComponent[plumeScrollViewProps](app, "PlumeScrollView", mountPlumeScrollView)
}

func mountPlumeDialog(p tsx.Props, host *Host, rec *surfaceRecord) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = fmt.Sprintf("plume-dlg-%d", widgetKeySeq.Add(1))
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
		rec.markTrustedInput()
		if onClose != nil {
			onClose()
		}
	}
	fireConfirm := func() {
		if ui.Untrack(confirmDisabledFn) {
			return
		}
		rec.markTrustedInput()
		if onConfirm != nil {
			onConfirm()
		}
	}
	resolvedCloseLabel := func() string {
		if v := strings.TrimSpace(closeLabelFn()); v != "" {
			return v
		}
		return surfaceMessages(rec).PluginSurfaceClose()
	}
	resolvedCancelLabel := func() string {
		if v := strings.TrimSpace(cancelLabelFn()); v != "" {
			return v
		}
		return surfaceMessages(rec).CommonCancel()
	}

	ui.Show(openFn, func() {
		rec.enterOverlay(host)
		ui.OnCleanup(func() {
			rec.leaveOverlay(host)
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

func mountPlumeScrollView(p tsx.Props) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = fmt.Sprintf("plume-scroll-%d", widgetKeySeq.Add(1))
	}
	topInset := float32(p.Float("topInset", 6))
	bottomInset := float32(p.Float("bottomInset", 12))
	scrollSt := ui.NewScrollState()
	el := layout.NativeScroll(key, scrollSt, layout.NativeScrollOptions{
		Label:       strings.TrimSpace(p.String("label")),
		TopInset:    topInset,
		BottomInset: func() float32 { return bottomInset },
	}, func() {
		p.MountChildren()
	})
	p.ApplyCommon(el)
}

func mountPlumeConfirmDialog(p tsx.Props, host *Host, rec *surfaceRecord) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = fmt.Sprintf("plume-confirm-%d", widgetKeySeq.Add(1))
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
		rec.markTrustedInput()
		if onCancel != nil {
			onCancel()
		}
	}
	fireConfirm := func() {
		if ui.Untrack(confirmDisabledFn) {
			return
		}
		rec.markTrustedInput()
		if onConfirm != nil {
			onConfirm()
		}
	}

	ui.Show(openFn, func() {
		rec.enterOverlay(host)
		ui.OnCleanup(func() {
			rec.leaveOverlay(host)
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
				})
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.End), s.Padding(theme.Space20), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
					action.Button(action.ButtonSpec{
						Key: key + "-cancel",
						Label: func() string {
							if v := strings.TrimSpace(cancelLabelFn()); v != "" {
								return v
							}
							return surfaceMessages(rec).CommonCancel()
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

// mountPlumeSectionCard 渲染支持零内边距通栏分割线、SettingsCard 表面与 300ms 聚焦高亮自动滚动的通用卡片容器。
func mountPlumeSectionCard(p tsx.Props) {
	pal := theme.Reader()
	reducedFn := theme.ReducedOf(pal)
	variant := strings.ToLower(strings.TrimSpace(p.String("variant")))
	hasFocus := p.Has("focused")
	focusedFn := p.BoolFunc("focused", false)
	dividers := p.Bool("dividers", false)
	flush := p.Bool("flush", false)
	key := strings.TrimSpace(p.String("key"))

	padX := float32(p.Float("padX", 14))
	padY := float32(p.Float("padY", 14))
	gap := float32(p.Float("gap", 10))
	if flush {
		padX, padY, gap = 0, 0, 0
	}

	baseBorder := func(cur theme.Palette) s.Color {
		switch variant {
		case "settings", "elevated":
			return cur.Line
		default:
			return cur.LineSoft
		}
	}
	baseBg := func(cur theme.Palette) s.Color {
		switch variant {
		case "settings":
			return cur.SettingsCard
		case "elevated":
			return cur.Shell
		case "subtle":
			return cur.Sidebar
		default:
			return cur.Card
		}
	}

	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Overflow(s.Clip),
		s.BorderWidth(1),
	}
	if padX > 0 || padY > 0 {
		attrs = append(attrs, s.Padding(padY, padX))
	}
	if gap > 0 {
		attrs = append(attrs, s.Gap(gap))
	}
	if hasFocus {
		borderAnim := theme.AnimateColorTo(pal, func() s.Color {
			cur := pal.Get()
			if focusedFn() {
				return cur.Accent
			}
			return baseBorder(cur)
		}, ui.Animation{Duration: 300 * time.Millisecond, Ease: ui.CubicBezier(0.4, 0, 0.2, 1)})
		attrs = append(attrs,
			s.BorderColor(borderAnim.Get),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(baseBg(cur)))
			}),
		)
	} else {
		attrs = append(attrs, theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(baseBg(cur)), s.BorderColor(baseBorder(cur)))
		}))
	}

	card := ui.Column()
	if key != "" {
		card.Key(key)
	}
	card.Style(attrs...)
	if dividers {
		card.Dividers(s.Rule{Width: 1, Color: s.Palette.Border})
	}
	p.ApplyCommon(card)

	if hasFocus {
		ui.Watch(focusedFn, func(focused, prev bool) {
			if focused && !prev {
				var scrollAnim *ui.Animation
				if !ui.Untrack(reducedFn) {
					smooth := ui.Smooth
					scrollAnim = &smooth
				}
				card.ScrollIntoView(ui.ScrollIntoViewOptions{Animation: scrollAnim})
			}
		})
	}

	card.Children(func() {
		p.MountChildren()
	})
}

// mountOutlineIconButton 渲染与声明式次级图标按钮完全一致的 1px 线框透明底图标按钮（用于页头「+」等操作）。
func mountOutlineIconButton(
	p tsx.Props,
	rec *surfaceRecord,
	icon *ui.SVG,
	labelFn, tipFn func() string,
	disabledFn func() bool,
	onClick func(...any),
) {
	r := theme.Reader()
	size := float32(p.Float("size", float64(theme.HeightCompact)))
	iconSize := float32(p.Float("iconSize", 13))
	if iconSize <= 0 {
		iconSize = 13
	}
	el := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        strings.TrimSpace(p.String("key")),
		Label:      labelFn,
		Tooltip:    tipFn,
		Tone:       primitive.ToneBare,
		Radius:     primitive.RadiusBtn,
		Width:      size,
		Height:     size,
		Align:      s.Center,
		Justify:    s.Center,
		ShrinkZero: true,
		Disabled:   disabledFn,
		ExtraStyle: []s.Attr{
			s.Background(s.Transparent), s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.BorderColor(cur.Line),
					s.TextColor(cur.Ink),
					s.Hover(s.Background(cur.CardHover), s.BorderColor(cur.InkFaint)),
					s.Pressed(s.Background(cur.Elevated), s.BorderColor(cur.InkFaint)),
				)
			}),
		},
		OnClick: func() {
			rec.markTrustedInput()
			if onClick != nil {
				onClick()
			}
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Icon(icon).Style(s.Width(iconSize), s.Height(iconSize))
		},
	})
	p.ApplyStyle(el)
}
