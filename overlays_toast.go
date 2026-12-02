// overlays_toast.go 渲染顶部居中 Toast 通知视口，支持同类稳定 ID 分组合并、数量上限、悬停暂停、22px 强调色图标钮与失败「排查」草稿。
package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
	"plume/internal/ui/feedback"
)

const maxVisibleToasts = 4

type toastActionMeta struct {
	kind string // "troubleshoot" | "reveal" | "jump"
}

func toastGroupKey(t ui.Toast) string {
	return t.Type + "|" + strings.TrimSpace(t.Title)
}

func inferToastActionKind(t ui.Toast) string {
	if meta, ok := t.Data.(toastActionMeta); ok && meta.kind != "" {
		return meta.kind
	}
	act := strings.TrimSpace(t.Action)
	if act == "" {
		return ""
	}
	switch act {
	case locales.ToastTroubleshoot():
		return "troubleshoot"
	case locales.SettingsRevealInFinder():
		return "reveal"
	case locales.ApprovalJumpButton():
		return "jump"
	default:
		return ""
	}
}

// enqueueToast 对同类提示做稳定 ID 原地分组合并计数，并为未带自定义动作的错误提示自动附加「排查」按钮。
func (a *app) enqueueToast(t ui.Toast) {
	if t.Type == "error" && t.Action == "" && t.OnAction == nil {
		detail := strings.TrimSpace(t.Title)
		if desc := strings.TrimSpace(t.Description); desc != "" {
			detail += "\n" + desc
		}
		t.Action = locales.ToastTroubleshoot()
		t.Data = toastActionMeta{kind: "troubleshoot"}
		t.OnAction = func() {
			a.openTroubleshootDraft(detail)
		}
	} else if kind := inferToastActionKind(t); kind != "" {
		t.Data = toastActionMeta{kind: kind}
	}
	key := toastGroupKey(t)
	if t.ID == "" {
		t.ID = key
	}
	if a.toastCounts == nil {
		a.toastCounts = map[string]int{}
	}
	if a.toastCountGen == nil {
		a.toastCountGen = map[string]int{}
	}
	a.toastCountGen[key]++
	gen := a.toastCountGen[key]
	origOnClose := t.OnClose
	t.OnClose = func() {
		if a.toastCountGen[key] == gen {
			delete(a.toastCounts, key)
		}
		if origOnClose != nil {
			origOnClose()
		}
	}
	// 同帧待刷入队列中已有同类提示时直接累加计数并刷新内容。
	for i := range a.pendingToasts {
		if toastGroupKey(a.pendingToasts[i]) == key {
			a.toastCounts[key]++
			a.pendingToasts[i] = t
			return
		}
	}
	a.toastCounts[key]++
	a.pendingToasts = append(a.pendingToasts, t)
}

// openTroubleshootDraft 打开当前项目的空白新对话并将排查提示追加到草稿（不自动发送，便于用户补充上下文）。
func (a *app) openTroubleshootDraft(detail string) {
	if strings.TrimSpace(detail) == "" {
		return
	}
	a.closeTransientPopovers()
	a.settingsOpen = false
	a.cmdKOpen = false
	a.openSession("")
	prompt := locales.ToastTroubleshootPrompt(detail)
	cur := strings.TrimSpace(a.input)
	next := prompt
	if cur != "" {
		next = cur + "\n\n" + prompt
	}
	a.input = next
	a.pendingDraft = next
	a.pendingDraftSet = true
	a.pendingFocus = true
	a.pendingFocusEnd = true
	a.saveCurrentDraft()
}

func toastActionIconAndTip(t ui.Toast, m locales.Messages) (icon *ui.SVG, tip string, isIcon bool) {
	act := strings.TrimSpace(t.Action)
	if act == "" {
		return nil, "", false
	}
	kind := ""
	if meta, ok := t.Data.(toastActionMeta); ok {
		kind = meta.kind
	}
	if kind == "" {
		switch act {
		case m.ToastTroubleshoot():
			kind = "troubleshoot"
		case m.SettingsRevealInFinder():
			kind = "reveal"
		case m.ApprovalJumpButton():
			kind = "jump"
		}
	}
	switch kind {
	case "troubleshoot":
		return iconPlus, m.ToastTroubleshootTooltip(), true
	case "reveal":
		return iconFolderOpen, m.SettingsRevealInFinder(), true
	case "jump":
		return iconArrowUpRight, m.ApprovalJumpButton(), true
	default:
		return nil, act, false
	}
}

func (a *app) buildToastViewport(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Padding(mainToolbarHeight+10, 16, 16, 16).Justify(ui.Start).AlignItems(ui.Center).Gap(8)
		// 统计同类可见条目并按最新最多 maxVisibleToasts 条分组去重展示。
		grouped := make([]ui.Toast, 0, min(len(toasts), maxVisibleToasts))
		counts := make(map[string]int, len(toasts))
		seen := make(map[string]int, len(toasts))
		for _, t := range toasts {
			k := toastGroupKey(t)
			counts[k]++
			if idx, ok := seen[k]; ok {
				grouped[idx] = t
				continue
			}
			seen[k] = len(grouped)
			grouped = append(grouped, t)
		}
		if len(grouped) > maxVisibleToasts {
			grouped = grouped[len(grouped)-maxVisibleToasts:]
		}
		// 清理已消失分组的累计计数。
		for k := range a.toastCounts {
			if counts[k] == 0 {
				delete(a.toastCounts, k)
			}
		}

		for _, t := range grouped {
			k := toastGroupKey(t)
			n := max(counts[k], a.toastCounts[k])
			toast := ui.ToastBase(c, t)
			p.motion(toast.Root, motion.Toast())

			tone, icon := feedback.BannerInfo, iconInfo
			switch t.Type {
			case "success":
				tone, icon = feedback.BannerSuccess, iconCheck
			case "error":
				tone, icon = feedback.BannerDanger, iconTriangleAlert
			}
			var actions []feedback.ToastActionSpec
			if t.Action != "" {
				actIcon, actTip, isIcon := toastActionIconAndTip(t, m)
				spec := feedback.ToastActionSpec{
					Key:     "toast-act-" + k,
					Label:   t.Action,
					Tooltip: actTip,
					Accent:  true,
				}
				if isIcon {
					spec.Icon = actIcon
				}
				actions = append(actions, spec)
			}
			feedback.ToastCard(c, p.core, feedback.ToastCardSpec{
				Key:          "toast-card-" + k,
				Tone:         tone,
				Icon:         icon,
				CloseIcon:    iconClose,
				CloseLabel:   m.CommonDismissToast(),
				Title:        t.Title,
				Detail:       t.Description,
				Count:        n,
				Actions:      actions,
				Root:         func() ui.Element { return toast.Root },
				ActionButton: toast.ActionButton,
				CloseButton:  toast.CloseButton,
			})
		}
	})
}
