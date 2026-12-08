// overlays_toast.go 渲染顶部居中 Toast 通知视口，提供 22px 强调色纯图标动作钮、错误排查草稿直达与同 ID 重复计数。
package overlays

import (
	"os"
	"regexp"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var (
	toastSecretBearerRe = regexp.MustCompile(`(?i)\b(bearer|token)\s+[A-Za-z0-9._\-/+:=]{8,}`)
	toastSecretKeyRe    = regexp.MustCompile(`\b(sk-[A-Za-z0-9_\-]{10,}|ghp_[A-Za-z0-9]{12,}|github_pat_[A-Za-z0-9_]{12,}|xox[baprs]-[A-Za-z0-9\-]{10,}|AIza[0-9A-Za-z\-_]{20,})\b`)
	toastURLCredsRe     = regexp.MustCompile(`(https?://)([^/\s:@]+):([^/\s@]+)@`)
)

func (a *view) buildToastViewport(p theme.Palette) {
	a.buildToastViewportAt(p, kit.MainToolbarHeight+10)
}

func (a *view) buildToastViewportAt(p theme.Palette, topPad float32) {
	m := locales.In(ui.Current().Locale())
	ui.ToastViewportBase(func(viewport ui.Element) {
		viewport.Style(
			s.Position(s.Absolute),
			s.Top(0), s.Left(0), s.Right(0),
			s.Padding(topPad, 16, 16, 16),
			s.Justify(s.Start),
			s.Align(s.Center),
			s.Gap(8),
		).PassThrough(true)
	}, func(t ui.ToastParts) {
		if !p.Reduced && (a.App == nil || !a.ReduceMotion()) {
			p.Motion(t.Root, motion.ToastSpec())
		}

		tone, icon := feedback.BannerInfo, icons.Info
		switch t.Type {
		case "success":
			tone, icon = feedback.BannerSuccess, icons.Check
		case "warning":
			tone, icon = feedback.BannerWarning, icons.TriangleAlert
		case "error":
			tone, icon = feedback.BannerDanger, icons.TriangleAlert
		}
		keyID := t.ID
		if keyID == "" {
			keyID = "toast"
		}
		var actions []feedback.ToastActionSpec
		var actionBtn func() ui.Element
		if t.Action != "" {
			actionBtn = t.ActionButton
			actions = append(actions, feedback.ToastActionSpec{
				Key:    "toast-act-" + keyID,
				Label:  t.Action,
				Icon:   toastActionIcon(t.Action),
				Accent: true,
			})
		}
		count := 0
		if t.ID != "" && a.App != nil {
			count = a.Overlays.ToastCounts[t.ID]
		}
		feedback.ToastCard(p, feedback.ToastCardSpec{
			Key:          "toast-card-" + keyID,
			Tone:         tone,
			Icon:         icon,
			CloseIcon:    icons.Close,
			CloseLabel:   m.CommonDismissToast(),
			Title:        t.Title,
			Detail:       t.Description,
			Count:        count,
			Actions:      actions,
			Root:         func() ui.Element { return t.Root },
			ActionButton: actionBtn,
			CloseButton:  t.CloseButton,
		})
	})
}

func toastActionIcon(label string) *ui.SVG {
	low := strings.ToLower(strings.TrimSpace(label))
	switch {
	case strings.Contains(low, "排查"), strings.Contains(low, "诊断"), strings.Contains(low, "对话"),
		strings.Contains(low, "troubleshoot"), strings.Contains(low, "diagnose"), strings.Contains(low, "ask"):
		return icons.Plus
	case strings.Contains(low, "文件夹"), strings.Contains(low, "目录"), strings.Contains(low, "finder"),
		strings.Contains(low, "显示"), strings.Contains(low, "folder"), strings.Contains(low, "reveal"),
		strings.Contains(low, "explorer"):
		return icons.FolderOpen
	default:
		return icons.ArrowUpRight
	}
}

// PushTroubleshootErrorToast 发送一条带「排查」图标按钮的错误 Toast；仅在调用方显式请求排查入口时展示，避免对通用报错强行注入关闭设置页的按钮。
func PushTroubleshootErrorToast(a *state.App, h *Host, id, title, detail string) {
	if a == nil || !hasReadableToastError(ui.Toast{Title: title, Description: detail}) {
		return
	}
	t := ui.Toast{ID: id, Title: title, Description: detail, Type: "error", Action: "排查此错误"}
	t.OnAction = func() {
		(&view{App: a, host: h.orEmpty()}).openToastTroubleshootDraft(t)
	}
	a.PushToast(t)
}

func hasReadableToastError(t ui.Toast) bool {
	return strings.TrimSpace(t.Title) != "" || strings.TrimSpace(t.Description) != ""
}

// RedactToastErrorSummary 汇总并脱敏错误 Toast 中的常见密钥、口令与用户主目录路径，用于预填排查对话草稿。
func RedactToastErrorSummary(title, description string) string {
	var parts []string
	if trimmed := strings.TrimSpace(title); trimmed != "" {
		parts = append(parts, trimmed)
	}
	if trimmed := strings.TrimSpace(description); trimmed != "" && trimmed != strings.TrimSpace(title) {
		parts = append(parts, trimmed)
	}
	raw := strings.Join(parts, "\n")
	if raw == "" {
		return ""
	}
	redacted := toastURLCredsRe.ReplaceAllString(raw, "$1***:***@")
	redacted = toastSecretBearerRe.ReplaceAllString(redacted, "$1 [REDACTED]")
	redacted = toastSecretKeyRe.ReplaceAllString(redacted, "[REDACTED]")
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		redacted = strings.ReplaceAll(redacted, home, "~")
	}
	if runes := []rune(redacted); len(runes) > 400 {
		redacted = string(runes[:400]) + "…"
	}
	return redacted
}

func (a *view) openToastTroubleshootDraft(t ui.Toast) {
	summary := RedactToastErrorSummary(t.Title, t.Description)
	if summary == "" {
		return
	}
	draft := "请帮我排查以下错误：\n\n" + summary
	if proj := a.CurrentProject(); proj != nil && proj.ID != "" {
		if a.Prefs.SelectedProjectID != proj.ID {
			a.Prefs.SelectedProjectID = proj.ID
			a.SavePreferences()
		}
	}
	a.Settings.SettingsOpen = false
	a.Overlays.CmdKOpen = false
	a.CloseTransientPopovers()
	a.LeavePluginRailPage()
	a.AgentRuntime.LeaveExtensions()
	if a.host.OpenSession != nil {
		a.host.OpenSession("")
	} else {
		a.CurrentID = ""
	}
	a.Composer.Input = draft
	if a.Drafts == nil {
		a.Drafts = map[string]state.SessionDraft{}
	}
	a.Drafts[""] = state.SessionDraft{Text: draft}
	a.SessionUIEntryFor("").Draft = state.SessionDraft{Text: draft}
	if a.Composer.Panes.IsSplit() {
		if ap := a.Composer.Panes.Active(); ap != nil {
			ap.Composer.Input = draft
		}
	}
	if a.Composer.InputHandle.Valid() {
		a.Composer.InputHandle.Focus()
	}
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings, kit.DomainComposer, kit.DomainLayout)
	if a.Host.FocusMainWindow != nil {
		a.Host.FocusMainWindow()
	}
}
