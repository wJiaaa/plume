// lightbox_chrome.go 渲染 PlumeLightbox 打开态的原生毛玻璃顶栏工具条、左下角缩放条与多图翻页控件，
// 全部图标直接复用 Lucide 矢量 SVG、全部文案走 internal/infra/locales。
package media

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

var (
	plumeLBGlassBg     = s.RGBA(20, 20, 22, 0.72)
	plumeLBGlassBorder = s.RGBA(255, 255, 255, 0.14)
	plumeLBWhite       = s.RGB(255, 255, 255)
	plumeLBIconBtnAttr = s.Of(
		s.Width(30), s.Height(30), s.Radius(15), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(theme.ControlCursor()), s.Hover(s.Background(s.RGBA(255, 255, 255, 0.16))),
	)
)

func plumeLightboxChromeMotion(reduced bool) motion.Spec {
	if reduced {
		return motion.Spec{
			Transition: ui.Transition{
				Animation:    ui.Animation{Duration: -1},
				Opacity:      true,
				Pose:         true,
				ExitDuration: -1,
			},
		}
	}
	return motion.Spec{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: motion.DurationLightboxBackdrop, Ease: motion.EaseOut},
			Opacity:      true,
			Pose:         true,
			ExitDuration: motion.DurationLightboxBackdrop,
			ExitEase:     motion.SatinBack,
		},
		Enter: s.Opacity(0), Exit: s.Opacity(0), HasEnter: true, HasExit: true,
	}
}

func (ctrl *plumeLightboxCtrl) buildChromeBars(zoomIn, zoomOut func()) {
	r := ctrl.r
	key := ctrl.key
	locStr := func(fn func(locales.Messages) string) func() string {
		return func() string { return fn(ctrl.h.messages()) }
	}
	chromeMotionAttr := s.Dynamic(func() s.Attr {
		return theme.MotionAttr(plumeLightboxChromeMotion(ctrl.watchReduced()))
	})
	hoverAttr := theme.HoverOf(r)
	glassBtn := func(btnKey string, ic *ui.SVG, label, tip func(locales.Messages) string, tipSide theme.TooltipPlacement, onClick func()) {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:              btnKey,
			Label:            locStr(label),
			Tooltip:          locStr(tip),
			TooltipPlacement: tipSide,
			Tone:             primitive.ToneBare,
			Width:            30,
			Height:           30,
			CustomRadius:     15,
			Justify:          s.Center,
			ExtraStyle:       []s.Attr{plumeLBIconBtnAttr, hoverAttr},
			OnClick:          onClick,
			Children: func(_ primitive.InteractiveState) {
				action.AnimatedIconGroup(btnKey+"-ic", ic, 15, plumeLBWhite)
			},
		})
	}

	ui.Row().Key(key+"-topbar").Style(
		s.Position(s.Absolute), s.Top(16), s.Right(20), s.Align(s.Center), chromeMotionAttr,
	).PassThrough(true).Children(func() {
		ui.Row().Key(key+"-toolbar").Style(
			s.Padding(4), s.Gap(2), s.Radius(19), s.Background(plumeLBGlassBg),
			s.BorderWidth(1), s.BorderColor(plumeLBGlassBorder), s.Align(s.Center),
			overlay.BlockBackdropPointerAttr(),
		).Children(func() {
			if ctrl.onAnnotate != nil {
				glassBtn(
					key+"-annotate", icons.Pencil,
					locales.Messages.AnnotateButton, locales.Messages.AnnotateButtonTooltip,
					theme.TooltipBottom,
					func() {
						ctrl.h.markTrustedInput()
						if !ctrl.h.isClosed() {
							ctrl.onAnnotate(ctrl.idxSig.Peek())
						}
					},
				)
			}
			if ctrl.onCopy != nil {
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:              key + "-copy",
					Label:            locStr(locales.Messages.LightboxCopyLabel),
					Tooltip:          locStr(locales.Messages.LightboxCopyTooltip),
					TooltipPlacement: theme.TooltipBottom,
					Tone:             primitive.ToneBare,
					Width:            30,
					Height:           30,
					CustomRadius:     15,
					Justify:          s.Center,
					ExtraStyle:       []s.Attr{plumeLBIconBtnAttr, hoverAttr},
					OnClick: func() {
						ctrl.h.markTrustedInput()
						if !ctrl.h.isClosed() {
							ctrl.onCopy(ctrl.idxSig.Peek())
						}
					},
					Children: func(_ primitive.InteractiveState) {
						ui.Show(ctrl.copiedFn, func() {
							ui.Icon(icons.Check).Style(s.Width(15), s.Height(15), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ok })))
						}, func() {
							action.AnimatedIconGroup(key+"-copy-ic", icons.Copy, 15, plumeLBWhite)
						})
					},
				})
			}
			if ctrl.onSaveAs != nil {
				glassBtn(
					key+"-save", icons.Download,
					locales.Messages.LightboxSaveAsLabel, locales.Messages.LightboxSaveAsTooltip,
					theme.TooltipBottom,
					func() {
						ctrl.h.markTrustedInput()
						if !ctrl.h.isClosed() {
							ctrl.onSaveAs(ctrl.idxSig.Peek())
						}
					},
				)
			}
			glassBtn(
				key+"-close", icons.Close,
				locales.Messages.LightboxCloseLabel, locales.Messages.SettingsCloseTooltip,
				theme.TooltipBottom,
				ctrl.requestClose,
			)
		})
	})

	ui.Row().Key(key+"-zoombar").Style(
		s.Position(s.Absolute), s.Left(20), s.Bottom(20), s.Padding(4, 6), s.Gap(2), s.Radius(19),
		s.Background(plumeLBGlassBg), s.BorderWidth(1), s.BorderColor(plumeLBGlassBorder),
		s.Align(s.Center), overlay.BlockBackdropPointerAttr(), chromeMotionAttr,
	).Children(func() {
		glassBtn(
			key+"-zoom-out", icons.ZoomOut,
			locales.Messages.LightboxZoomOutLabel, locales.Messages.LightboxZoomOutTooltip,
			theme.TooltipTop, zoomOut,
		)
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:              key + "-zoom-pct",
			Label:            locStr(locales.Messages.LightboxZoomResetLabel),
			Tooltip:          locStr(locales.Messages.LightboxZoomResetTooltip),
			TooltipPlacement: theme.TooltipTop,
			Tone:             primitive.ToneBare,
			Height:           28,
			Padding:          s.Padding(0, 8),
			CustomRadius:     14,
			Justify:          s.Center,
			ExtraStyle:       []s.Attr{s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))), hoverAttr},
			OnClick:          ctrl.resetTransform,
			Children: func(_ primitive.InteractiveState) {
				ui.Text(func() string {
					return fmt.Sprintf("%d%%", max(1, int(math.Round(float64(ctrl.fitScaleSig.Get()*ctrl.scaleSig.Get())*100))))
				}).Style(s.FontSize(12), s.TextColor(plumeLBWhite), s.FontFeatures("tnum"), s.SingleLine(true))
			},
		})
		glassBtn(
			key+"-zoom-in", icons.ZoomIn,
			locales.Messages.LightboxZoomInLabel, locales.Messages.LightboxZoomInTooltip,
			theme.TooltipTop, zoomIn,
		)
		ui.Show(ctrl.transformedSig.Get, func() {
			glassBtn(
				key+"-zoom-fit", icons.Maximize2,
				locales.Messages.LightboxZoomFitLabel, locales.Messages.LightboxZoomFitTooltip,
				theme.TooltipTop, ctrl.resetTransform,
			)
		})
	})

	ui.Show(func() bool {
		_ = ctrl.itemsRevSig.Get()
		return len(ctrl.cachedItems) > 1
	}, func() {
		ui.Row().Key(key+"-pager-wrap").Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(22), s.Justify(s.Center), chromeMotionAttr,
		).PassThrough(true).Children(func() {
			ui.Row().Key(key+"-pager").Style(
				s.Height(30), s.Padding(0, 12), s.Radius(15), s.Background(plumeLBGlassBg),
				s.BorderWidth(1), s.BorderColor(plumeLBGlassBorder), s.Align(s.Center), s.Justify(s.Center),
				overlay.BlockBackdropPointerAttr(),
			).Children(func() {
				ui.Text(func() string {
					_ = ctrl.itemsRevSig.Get()
					total := max(1, len(ctrl.cachedItems))
					return fmt.Sprintf("%d / %d", ctrl.idxSig.Get()+1, total)
				}).Style(s.FontSize(12.5), s.TextColor(s.RGBA(255, 255, 255, 0.88)), s.FontFeatures("tnum"), s.SingleLine(true))
			})
		})
		navTopFn := func() s.Length { return s.Px(max(float32(60), (ctrl.winSize.Get().Height-36)/2)) }
		buildNavBtn := func(btnKey string, sideAttr s.Attr, ic *ui.SVG, labelFn func(locales.Messages) string, delta int) {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:          btnKey,
				Label:        locStr(labelFn),
				Tone:         primitive.ToneBare,
				Width:        36,
				Height:       36,
				CustomRadius: 18,
				Justify:      s.Center,
				ExtraStyle: []s.Attr{
					s.Position(s.Absolute), sideAttr, s.Top(navTopFn),
					s.Background(plumeLBGlassBg), s.BorderWidth(1), s.BorderColor(plumeLBGlassBorder),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.24))),
					chromeMotionAttr,
				},
				OnClick: func() { ctrl.stepIndex(delta) },
				Children: func(_ primitive.InteractiveState) {
					action.AnimatedIconGroup(btnKey+"-ic", ic, 18, plumeLBWhite)
				},
			})
		}
		buildNavBtn(key+"-prev", s.Left(20), icons.ChevronLeft, locales.Messages.LightboxPrev, -1)
		buildNavBtn(key+"-next", s.Right(20), icons.Chevron, locales.Messages.LightboxNext, 1)
	})
}
