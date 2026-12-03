// overlays_toast.go 渲染顶部居中 Toast 通知视口，保留清晰可读文本操作按钮、同 ID 重复计数、悬停暂停与完整语义色。
package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
	"plume/internal/ui/feedback"
)

// enqueueToast 将提示加入待展示队列：
// 1. 不覆写调用方未指定的 t.ID（由 MyGo 分配独立 ID，避免同标题不同详情/回调的 Toast 互相吞噬）；
// 2. 当调用方显式传入相同 t.ID 时原地累加重复计数（×N）并绑定世代化 OnClose 清理，绝不在渲染层跨 ID 隐藏提示。
func (a *app) enqueueToast(t ui.Toast) {
	if t.ID != "" {
		if a.toastCounts == nil {
			a.toastCounts = map[string]int{}
		}
		if a.toastCountGen == nil {
			a.toastCountGen = map[string]int{}
		}
		id := t.ID
		a.toastCountGen[id]++
		gen := a.toastCountGen[id]
		origOnClose := t.OnClose
		t.OnClose = func() {
			if a.toastCountGen[id] == gen {
				delete(a.toastCounts, id)
			}
			if origOnClose != nil {
				origOnClose()
			}
		}
		a.toastCounts[id]++
		for i := range a.pendingToasts {
			if a.pendingToasts[i].ID == id {
				a.pendingToasts[i] = t
				return
			}
		}
	}
	a.pendingToasts = append(a.pendingToasts, t)
}

func (a *app) buildToastViewport(c *ui.Context, p palette) {
	a.buildToastViewportAt(c, p, mainToolbarHeight+10)
}

func (a *app) buildToastViewportAt(c *ui.Context, p palette, topPad float32) {
	m := locales.In(c.Locale())
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Padding(topPad, 16, 16, 16).Justify(ui.Start).AlignItems(ui.Center).Gap(8)
		for _, t := range toasts {
			toast := ui.ToastBase(c, t)
			p.motion(toast.Root, motion.Toast())

			tone, icon := feedback.BannerInfo, iconInfo
			switch t.Type {
			case "success":
				tone, icon = feedback.BannerSuccess, iconCheck
			case "warning":
				tone, icon = feedback.BannerWarning, iconTriangleAlert
			case "error":
				tone, icon = feedback.BannerDanger, iconTriangleAlert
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
				count = a.toastCounts[t.ID]
			}
			feedback.ToastCard(c, p.core, feedback.ToastCardSpec{
				Key:          "toast-card-" + t.ID,
				Tone:         tone,
				Icon:         icon,
				CloseIcon:    iconClose,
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
