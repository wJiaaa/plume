// chat_tools_ask_view.go 承载 ask_user 浮卡的选项只读 Markdown 预览、外部操作链接行、数值范围提示与单题补充说明输入框。
package tools

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	uimarkdown "plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildAskOptionPreviewPane 在限高只读滚动容器内展示当前聚焦/选中选项的 Markdown Preview，禁用一切交互动作与远端图片拉取。
func (a *view) buildAskOptionPreviewPane(
	cp *pane.ChatPane,
	reqID string,
	stepIdx int,
	stepSt *askStepState,
	pal ui.Reader[theme.Palette],
) {
	c := ui.Current()
	hasAnyPreview := false
	for _, opt := range stepSt.question.Options {
		if strings.TrimSpace(opt.Preview) != "" {
			hasAnyPreview = true
			break
		}
	}
	if !hasAnyPreview {
		return
	}
	previewMemo := ui.NewMemo(func() string {
		idx := stepSt.previewIdx.Get()
		if idx >= 0 && idx < len(stepSt.question.Options) {
			if p := strings.TrimSpace(stepSt.question.Options[idx].Preview); p != "" {
				return p
			}
		}
		sel := stepSt.selected.Get()
		for i, opt := range stepSt.question.Options {
			if sel[i] && strings.TrimSpace(opt.Preview) != "" {
				return strings.TrimSpace(opt.Preview)
			}
		}
		return ""
	})
	// 严格只读 Markdown 选项：allowRemote 默认 false（禁远端图），所有点击/文件签/命令回调均为 nil。
	readOnlyOpts := &uimarkdown.Options{
		Theme:      func() *uimarkdown.Theme { return chatmd.PreviewMarkdownTheme(a.app, a.host.Markdown, pal.Get()) },
		HardBreaks: true,
	}
	ui.Show(func() bool { return previewMemo.Get() != "" }, func() {
		ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("ask-preview-wrap-%s-%d", reqID, stepIdx))).Style(
			s.Width(s.Fill), s.Padding(4, 12, 4, 12), s.Gap(4),
		).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
				}),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Padding(5, 10, 4, 10), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(palLineSoft(pal))).Children(func() {
					ui.Text(func() string { return locales.In(c.Locale()).AskUserPreviewHeading() }).Style(
						s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(palFaint(pal)),
					)
				})
				layout.NativeScroll(paneScopedKey(cp, fmt.Sprintf("ask-preview-scroll-%s-%d", reqID, stepIdx)), nil, layout.NativeScrollOptions{
					MaxHeight: 150, FitContent: true, GuardNested: true, TopInset: 2, BottomInset: func() float32 { return 2 },
				}, func() {
					ui.Box().Style(s.Width(s.Fill), s.Padding(6, 10)).Children(func() {
						uimarkdown.View(previewMemo.Get, readOnlyOpts)
					})
				})
			})
		})
	})
}

func formatAskActionLabel(m locales.Messages, raw string) string {
	label := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw))
	if runes := []rune(label); len(runes) > workflow.MaxAskActionLabelRunes {
		label = strings.TrimSpace(string(runes[:workflow.MaxAskActionLabelRunes]))
	}
	if label == "" {
		return m.AskUserActionOpenLink()
	}
	return label
}

// buildAskActionURLRow 使用 workflow.AskAction.DisplayHost 唯一校验并渲染提问卡外部操作链接行。
func buildAskActionURLRow(cp *pane.ChatPane, a *view, pa *state.PendingApproval) {
	if pa == nil || pa.AskPayload == nil || pa.AskPayload.Action == nil {
		return
	}
	act := *pa.AskPayload.Action
	displayHost := act.DisplayHost()
	if displayHost == "" {
		return
	}
	c, pal, reqID := ui.Current(), theme.Reader(), pa.Req.ID
	ui.Row().Key(paneScopedKey(cp, "ask-action-row-"+reqID)).Style(
		s.Width(s.Fill), s.Margin(10, 0, 0, 0), s.Padding(8, 12), s.Gap(10), s.BorderWidth(1), s.Align(s.Center),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Icon(icons.Globe).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
			ui.Text(displayHost).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		})
		action.Button(action.ButtonSpec{
			Key:        paneScopedKey(cp, "ask-action-btn-"+reqID),
			Label:      func() string { return formatAskActionLabel(locales.In(c.Locale()), act.Label) },
			Tooltip:    func() string { return displayHost },
			Icon:       icons.ExternalLink,
			IconSize:   13,
			Tone:       action.ToneSecondary,
			Size:       action.SizeMD,
			FontWeight: 500,
			Disabled:   func() bool { return pa.Answering },
			OnClick: func() {
				m := locales.In(c.Locale())
				nav := a.host.WorkspaceNav
				if nav == nil {
					a.app.PushToast(ui.Toast{Title: m.AskUserActionOpenUnavailable(), Type: "warning"})
				} else if err := nav.OpenURL(act.URL, pa.Req.SessionID, true); err != nil {
					a.app.PushToast(ui.Toast{Title: m.AskUserActionOpenFailed(err.Error()), Type: "warning"})
				}
			},
		})
	})
}

func askNumberRangeHintFn(q workflow.AskQuestion) func() string {
	if q.Min == nil && q.Max == nil {
		return nil
	}
	c := ui.Current()
	fmtF := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	return func() string {
		m := locales.In(c.Locale())
		switch {
		case q.Min != nil && q.Max != nil && q.Unit != "":
			return m.AskUserNumberRangeWithUnit(fmtF(*q.Min), fmtF(*q.Max), q.Unit)
		case q.Min != nil && q.Max != nil:
			return m.AskUserNumberRangeHint(fmtF(*q.Min), fmtF(*q.Max))
		case q.Min != nil:
			return m.AskUserNumberMinHint(fmtF(*q.Min))
		default:
			return m.AskUserNumberMaxHint(fmtF(*q.Max))
		}
	}
}

func (a *view) buildAskSingleQuestionNotes(
	cp *pane.ChatPane,
	reqID string,
	stepIdx int,
	stepSt *askStepState,
	st *askCardState,
	pal ui.Reader[theme.Palette],
	primaryAction func(),
) {
	c := ui.Current()
	ui.Column().Style(s.Width(s.Fill), s.Padding(2, 14, 4, 14), s.Gap(4)).Children(func() {
		ui.Show(func() bool { return !stepSt.notesOpen.Get() }, func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        paneScopedKey(cp, fmt.Sprintf("ask-notes-toggle-%s-%d", reqID, stepIdx)),
				Tone:       primitive.ToneBare,
				Radius:     primitive.RadiusSM,
				Height:     22,
				Padding:    s.Padding(0, 6),
				Gap:        4,
				ShrinkZero: true,
				Label:      func() string { return locales.In(c.Locale()).AskUserNotesLabel() },
				ExtraStyle: []s.Attr{
					s.AlignSelf(s.Start),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.Hover(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating))
					}),
				},
				OnClick: func() {
					stepSt.notesOpen.Set(true)
					stepSt.draft.notesOpen = true
					st.focusTarget.Set("notes")
				},
				Children: func(_ primitive.InteractiveState) {
					faint := palFaint(pal)
					ui.Icon(icons.MessageSquare).Style(s.Width(11.5), s.Height(11.5), s.TextColor(faint), s.NoShrink(true))
					ui.Text(func() string { return locales.In(c.Locale()).AskUserNotesLabel() }).Style(
						s.FontSize(theme.FontLabel), s.TextColor(faint), s.SingleLine(true),
					)
				},
			})
		})
		ui.Show(stepSt.notesOpen.Get, func() {
			_, inp := form.TextField(form.TextFieldSpec{
				BoxKey:      paneScopedKey(cp, fmt.Sprintf("ask-notes-box-%s-%d", reqID, stepIdx)),
				InputKey:    paneScopedKey(cp, fmt.Sprintf("ask-notes-in-%s-%d", reqID, stepIdx)),
				Value:       stepSt.notes,
				Label:       func() string { return locales.In(c.Locale()).AskUserNotesLabel() },
				Placeholder: func() string { return locales.In(c.Locale()).AskUserNotesPlaceholder() },
				Height:      28,
				FontSize:    theme.FontSmall,
				OnTextKey: func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter && k.Mods == 0 {
						stepSt.notes.Set(k.Text())
						primaryAction()
						return true
					}
					if k.Key == ui.KeyEscape && k.Mods == 0 {
						st.focusTarget.Set("")
						return true
					}
					return false
				},
			})
			inp.FocusBind(st.focusTarget, "notes").OnFocus(st.customFocused.Set)
		})
	})
}
