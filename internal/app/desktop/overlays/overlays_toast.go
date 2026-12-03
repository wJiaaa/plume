// overlays_toast.go 渲染顶部居中 Toast 通知视口，保留清晰可读文本操作按钮、同 ID 重复计数、悬停暂停与完整语义色。
package overlays

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildToastViewport(c *ui.Context, p theme.Palette) {
	a.buildToastViewportAt(c, p, kit.MainToolbarHeight+10)
}

func (a *view) buildToastViewportAt(c *ui.Context, p theme.Palette, topPad float32) {
	m := locales.In(c.Locale())
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Padding(topPad, 16, 16, 16).Justify(ui.Start).AlignItems(ui.Center).Gap(8)
		for _, t := range toasts {
			toast := ui.ToastBase(c, t)
			p.Motion(toast.Root, motion.Toast())

			tone, icon := feedback.BannerInfo, icons.Info
			switch t.Type {
			case "success":
				tone, icon = feedback.BannerSuccess, icons.Check
			case "warning":
				tone, icon = feedback.BannerWarning, icons.TriangleAlert
			case "error":
				tone, icon = feedback.BannerDanger, icons.TriangleAlert
			}
			var actions []feedback.ToastActionSpec
			if t.Action != "" {
				actions = append(actions, feedback.ToastActionSpec{
					Key:    "toast-act-" + t.ID,
					Label:  t.Action,
					Accent: true,
				})
			}
			count := 0
			if t.ID != "" {
				count = a.ToastCounts[t.ID]
			}
			feedback.ToastCard(c, p, feedback.ToastCardSpec{
				Key:          "toast-card-" + t.ID,
				Tone:         tone,
				Icon:         icon,
				CloseIcon:    icons.Close,
				CloseLabel:   m.CommonDismissToast(),
				Title:        t.Title,
				Detail:       t.Description,
				Count:        count,
				Actions:      actions,
				Root:         func() ui.Element { return toast.Root },
				ActionButton: toast.ActionButton,
				CloseButton:  toast.CloseButton,
			})
		}
	})
}
