// panel_overlays.go 实现侧边聊天面板错误横幅与通用关闭确认弹窗 BuildCloseConfirmModal，
// 同时服务于主窗口侧栏关闭守卫与独立副窗关闭守卫（勾选「不再提醒」直写宿主 Prefs，零 RPC）。
package sidechat

import (
	"cmp"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (c *paneController) buildErrorBanner() {
	ui.Show(func() bool { return strings.TrimSpace(c.errTextSig.Get()) != "" }, func() {
		ui.Box().Key(c.viewKey+"-err-wrap").Style(
			s.Width(s.Fill), s.NoShrink(true), s.Padding(theme.Space6, theme.Space8, 0, theme.Space8),
		).Children(func() {
			feedback.Banner(feedback.BannerSpec{
				Key:    c.viewKey + "-err-banner",
				Tone:   feedback.BannerDanger,
				Icon:   icons.TriangleAlert,
				Detail: c.errTextSig.Get,
				Actions: func() {
					action.IconButton(action.IconSpec{
						Key:        c.viewKey + "-err-close",
						Icon:       icons.Close,
						Label:      locales.CommonDismissToast,
						Size:       20,
						IconSize:   11,
						ShrinkZero: true,
						OnClick:    func() { c.errTextSig.Set("") },
					})
				},
			})
		})
	})
}

func (c *paneController) buildCloseConfirmOverlay() {
	ui.DynamicOn(c.closeConfirmSig.Get, func(dlg CloseConfirmState) {
		if !dlg.Open {
			return
		}
		BuildCloseConfirmModal(
			c.viewKey,
			dlg,
			func() { CancelCloseTab(c.host, c.ref.ID) },
			func(dontAsk bool) { ConfirmCloseTab(c.host, c.ref.ID, dontAsk) },
		)
	})
}

// BuildCloseConfirmModal 渲染非空侧边聊天标签或独立副窗的关闭删除确认对话框，
// 供 panel/sidechat 与独立副窗关闭守卫复用。
func BuildCloseConfirmModal(
	keyPrefix string,
	dlg CloseConfirmState,
	onCancel func(),
	onConfirm func(dontAskAgain bool),
) {
	prefix := cmp.Or(strings.TrimSpace(keyPrefix), "sidechat")
	dontAskSig := ui.NewSignal(false)
	titleFn := func() string {
		if t := strings.TrimSpace(dlg.Title); t != "" {
			return t
		}
		return locales.SideChatCloseConfirmTitle()
	}
	detailFn := func() string {
		if d := strings.TrimSpace(dlg.Detail); d != "" {
			return d
		}
		return locales.SideChatCloseConfirmDetail()
	}

	overlay.ModalDialog(overlay.ModalDialogSpec{
		DialogKey: prefix + "-close-confirm",
		Label:     titleFn,
		Width:     380,
		OnClose:   onCancel,
		Body: func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(theme.Space20, theme.Space20, 0, theme.Space20), s.Gap(theme.Space12),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
					ui.Icon(icons.Trash2).Style(
						s.Width(18), s.Height(18), s.TextColor(s.Palette.Danger), s.NoShrink(true),
					)
					ui.Text(titleFn).Style(
						s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
					)
				})
				ui.Text(detailFn).Style(
					s.FontSize(theme.FontControl), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted),
				)
				ui.Row().Key(prefix+"-close-dontask-row").Style(
					s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Padding(theme.Space4, 0, 0, 0),
				).Children(func() {
					primitive.ClickableBox(primitive.ClickableBoxSpec{
						Key:        prefix + "-close-dontask-lbl",
						Label:      locales.SideChatCloseConfirmDontAsk,
						Tone:       primitive.ToneBare,
						Align:      s.Center,
						ExtraStyle: []s.Attr{s.Grow(1), s.MinWidth(0)},
						OnClick:    func() { dontAskSig.Set(!dontAskSig.Peek()) },
						Children: func(_ primitive.InteractiveState) {
							ui.Row().Style(s.Width(s.Fill)).Children(func() {
								ui.Text(locales.SideChatCloseConfirmDontAsk).Style(
									s.FontSize(theme.FontSmall), s.TextColor(s.Palette.TextMuted),
								)
							})
						},
					})
					form.Switch(prefix+"-close-dontask-sw", locales.SideChatCloseConfirmDontAsk, dontAskSig, func(next bool) {
						dontAskSig.Set(next)
					})
				})
			})
			ui.Row().Style(
				s.Width(s.Fill), s.Wrap(true), s.Justify(s.End),
				s.Padding(theme.Space20), s.Gap(theme.Space8), s.Align(s.Center),
			).Children(func() {
				action.Button(action.ButtonSpec{
					Key:     prefix + "-close-cancel",
					Label:   locales.CommonCancel,
					Tone:    action.ToneSecondary,
					Size:    action.SizeXL,
					OnClick: onCancel,
				})
				action.Button(action.ButtonSpec{
					Key:   prefix + "-close-ok",
					Label: locales.SideChatCloseConfirmButton,
					Tone:  action.ToneDanger,
					Size:  action.SizeXL,
					OnClick: func() {
						if onConfirm != nil {
							onConfirm(dontAskSig.Peek())
						}
					},
				})
			})
		},
	})
}
