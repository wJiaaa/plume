// pasted_text_popover.go 提供已发送用户气泡内粘贴文本芯片的只读预览弹层控制器与渲染实现。
package transcript

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const sentPastedPreviewWidth float32 = 420

type pastedTextPreviewState struct {
	seq    uint64
	anchor ui.Element
	label  string
	body   string
}

type pastedTextPreviewController struct {
	sig *ui.Signal[*pastedTextPreviewState]
	seq uint64
}

func newPastedTextPreviewController() *pastedTextPreviewController {
	return &pastedTextPreviewController{
		sig: ui.NewSignal[*pastedTextPreviewState](nil),
	}
}

func resolveSentPastedChipPreview(ctrl *pastedTextPreviewController, file kit.SentAttachment, chipEl *ui.Element) (copyText string, previewFn func(), ok bool) {
	if file.TextBody == "" || !kit.IsPastedTextAttachment(file.Path, file.Kind, file.IsImage, file.IsFolder, file.Bodiless) {
		return "", nil, false
	}
	return file.TextBody, func() {
		if ctrl != nil {
			ctrl.Open(*chipEl, file.Label, file.TextBody)
		}
	}, true
}

func (p *pastedTextPreviewController) Open(anchor ui.Element, label, body string) {
	if p == nil || p.sig == nil || body == "" {
		return
	}
	p.seq++
	p.sig.Set(&pastedTextPreviewState{
		seq:    p.seq,
		anchor: anchor,
		label:  label,
		body:   body,
	})
}

func (p *pastedTextPreviewController) Close() {
	if p == nil || p.sig == nil {
		return
	}
	if p.sig.Peek() != nil {
		p.sig.Set(nil)
	}
}

func (p *pastedTextPreviewController) Host(app *state.App, key string, cp *pane.ChatPane) {
	if p == nil || p.sig == nil {
		return
	}
	r := theme.Reader()
	overlay.PopoverHostKeyed(func() string {
		st := p.sig.Get()
		if st == nil {
			return ""
		}
		return fmt.Sprintf("%s-%d", key, st.seq)
	}, func(activeKey string) {
		st := p.sig.Peek()
		if st == nil {
			return
		}
		var colEl ui.Element
		if app != nil && cp != nil {
			if ps := app.WindowForPane(cp).Pane(cp.ID); ps != nil {
				colEl = ps.PaneHandle()
			}
		}
		scrollSt := ui.NewScrollState()
		spec := overlay.PopoverSpec{
			Key:          activeKey,
			Anchor:       st.anchor,
			Column:       colEl,
			Placement:    overlay.PlacementTop,
			Align:        overlay.AlignStart,
			Width:        sentPastedPreviewWidth,
			MaxHeight:    380,
			Surface:      overlay.SurfacePanel,
			Role:         ui.RoleDialog,
			HandleEscape: true,
			Label:        locales.ChatPastedTextPopoverLabel,
			OnClose:      p.Close,
			Body: func(_ ui.Element) {
				buildSentPastedPreviewBody(app, r, activeKey, st, scrollSt, p.Close)
			},
		}
		overlay.Popover(spec)
	})
}

func buildSentPastedPreviewBody(
	app *state.App,
	r ui.Reader[theme.Palette],
	activeKey string,
	st *pastedTextPreviewState,
	scrollSt *ui.ScrollState,
	onClose func(),
) {
	c := ui.Current()
	ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(icons.FileText).Style(
				s.Width(13), s.Height(13), s.NoShrink(true),
				s.TextColor(func() s.Color { return r.Get().InkMuted }),
			)
			ui.Text(locales.ChatPastedTextTitle).Style(
				s.FontSize(12.5), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.NoShrink(true),
				s.TextColor(s.Palette.Text),
			)
			ui.Text(func() string {
				return kit.FormatPastedTextStatsLine(st.body, locales.In(c.Locale()))
			}).Style(
				s.FontSize(11.5), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				s.TextColor(s.Palette.TextMuted),
			)
			ui.Box().Style(s.Grow(1))
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:              activeKey + "-close",
				Label:            locales.ExtClose,
				Tooltip:          locales.ExtClose,
				TooltipPlacement: theme.TooltipTop,
				Tone:             primitive.ToneBare,
				Radius:           primitive.RadiusXS,
				Width:            22,
				Height:           22,
				Justify:          s.Center,
				ShrinkZero:       true,
				ExtraStyle: []s.Attr{
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.TextColor(cur.InkFaint),
							s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)),
							theme.HoverAttr(cur.Animating),
						)
					}),
				},
				OnClick: onClose,
				Children: func(_ primitive.InteractiveState) {
					action.AnimatedIconGroup(activeKey+"-close-ic", icons.Close, 12, s.Color{})
				},
			})
		})

		ui.Box().Style(
			s.Width(s.Fill), s.MaxHeight(220), s.BorderWidth(1), s.Overflow(s.Clip),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RSM), s.Background(cur.Card), s.BorderColor(cur.Line))
			}),
		).Children(func() {
			layout.NativeScroll(activeKey+"-scroll", scrollSt, layout.NativeScrollOptions{}, func() {
				ui.Box().Style(s.Width(s.Fill), s.Padding(8, 10)).Children(func() {
					ui.Text(st.body).Style(
						s.Font("monospace"), s.FontSize(12), s.LineHeight(1.5),
						s.TextColor(s.Palette.Text),
					).Selectable()
				})
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End)).Children(func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        activeKey + "-copy",
				Label:      locales.CommonCopy,
				Tone:       primitive.ToneGhost,
				Radius:     primitive.RadiusSM,
				Height:     26,
				Padding:    s.Padding(0, 8),
				Gap:        5,
				ShrinkZero: true,
				OnClick: func() {
					c.WriteClipboard(st.body)
					if app != nil {
						app.PushToast(ui.Toast{Title: ui.Untrack(locales.ChatPastedTextCopiedToast), Type: "success"})
					}
				},
				Children: func(stInt primitive.InteractiveState) {
					fgFn := func() s.Color {
						cur := r.Get()
						if stInt.Hovered() {
							return cur.Ink
						}
						return cur.InkMuted
					}
					ui.Icon(icons.Copy).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(fgFn))
					ui.Text(locales.CommonCopy).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.TextColor(fgFn))
				},
			})
		})
	})
}
