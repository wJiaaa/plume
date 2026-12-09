// panel_plan_comments.go 承载计划面板等批态序号评论区、选区引文提取与已批计划收集逻辑。
package plan

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildPlanReviewCommentBar(
	tab *state.PanelTab,
	revTick func() uint64,
	selectedQuote, quoteInput, noteInput *ui.Signal[string],
	bump func(),
	_ locales.Messages,
) {
	c := ui.Current()
	pal := theme.Reader()
	reducedFn := theme.ReducedOf(pal)
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	ink := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	tabID := tab.Id
	cmScroll := ui.NewScrollState()

	currentReview := func() (*statewf.PlanPanelState, *statewf.PlanReviewState) {
		st := tab.Plan
		if st == nil {
			return nil, nil
		}
		_, rev, _ := a.syncPlanMetadata(st)
		return st, rev
	}

	addComment := func() {
		_, rev := currentReview()
		if rev == nil {
			return
		}
		note := strings.TrimSpace(noteInput.Peek())
		if note == "" {
			return
		}
		rev.Comments = append(rev.Comments, statewf.PlanComment{
			ID:    fmt.Sprintf("pc-%d", time.Now().UnixNano()),
			Quote: strings.TrimSpace(quoteInput.Peek()),
			Note:  note,
		})
		quoteInput.Set("")
		noteInput.Set("")
		bump()
	}

	ui.Column().Key(fmt.Sprintf("plan-review-bar-%d", tabID)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.BorderWidth(1, 0, 0, 0),
		s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Card })),
		s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Line })),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				_ = revTick()
				_, rev := currentReview()
				cnt := 0
				if rev != nil {
					cnt = len(rev.Comments)
				}
				return msgsFn().PlanReviewCommentsCount(cnt)
			}).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(ink), s.Grow(1), s.MinWidth(0))
			ui.Show(func() bool { return selectedQuote.Get() != "" }, func() {
				kit.SmallPillButton(fmt.Sprintf("plan-use-sel-%d", tabID), msgsFn().PlanUseSelectionButton(), false, func() {
					if sel := selectedQuote.Peek(); sel != "" {
						quoteInput.Set(sel)
					}
				})
			})
		})

		ui.Show(func() bool {
			_ = revTick()
			_, rev := currentReview()
			return rev != nil && len(rev.Comments) > 0
		}, func() {
			layout.NativeScroll(fmt.Sprintf("plan-cm-scroll-%d", tabID), cmScroll, layout.NativeScrollOptions{
				MaxHeight:   160,
				GuardNested: true,
				ReducedFn:   func() bool { return a.ReduceMotion() || reducedFn() },
				TopInset:    4,
				BottomInset: 4,
			}, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Dynamic(func() {
						_ = revTick()
						_, rev := currentReview()
						if rev == nil {
							return
						}
						for idx, cm := range rev.Comments {
							cIdx := idx
							cmID := cm.ID
							rowKey := fmt.Sprintf("plan-panel-cm-%d-%d", tabID, cIdx)
							if cmID != "" {
								rowKey = fmt.Sprintf("plan-panel-cm-%d-%s", tabID, cmID)
							}
							ui.Row().Key(rowKey).Style(
								s.Width(s.Fill), s.Padding(4, 8), s.Gap(6), s.BorderWidth(1), s.Align(s.Center),
								theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
									return s.Of(s.Radius(cur.RSM), s.Background(cur.Shell), s.BorderColor(cur.LineSoft))
								}),
							).Children(func() {
								ui.Box().Style(
									s.Width(18), s.Height(18), s.Radius(9),
									s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.AccentDim })),
									s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
								).Children(func() {
									ui.Text(fmt.Sprintf("%d", cIdx+1)).Style(
										s.FontSize(11), s.FontFeatures("tnum"),
										s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Accent })), s.SingleLine(true),
									)
								})
								desc := cm.Note
								if cm.Quote != "" {
									desc = fmt.Sprintf("「%s」 %s", cm.Quote, cm.Note)
								}
								ui.Text(desc).Tooltip(desc).Style(
									s.FontSize(12), s.TextColor(ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
								)
								action.IconButton(action.IconSpec{
									Key:       rowKey + "-rm",
									Icon:      icons.Close,
									LabelFunc: func() string { return msgsFn().CommonCancel() },
									Size:      18,
									IconSize:  10,
									OnClick: func() {
										rev.RemoveComment(cmID, cIdx)
										bump()
									},
								})
							})
						}
					})
				})
			})
		})

		ui.Show(func() bool { return strings.TrimSpace(quoteInput.Get()) != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					return "“" + strings.TrimSpace(quoteInput.Get()) + "”"
				}).Style(s.FontSize(11.5), s.TextColor(inkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				action.IconButton(action.IconSpec{
					Key:       fmt.Sprintf("plan-clear-q-%d", tabID),
					Icon:      icons.Close,
					LabelFunc: func() string { return msgsFn().CommonCancel() },
					Size:      16,
					IconSize:  10,
					OnClick:   func() { quoteInput.Set("") },
				})
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Box().Style(
				s.Grow(1), s.MinWidth(0), s.Padding(5, 8), s.BorderWidth(1),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RBtn), s.Background(cur.Shell), s.BorderColor(cur.Line))
				}),
			).Children(func() {
				ph := func() string { return msgsFn().PlanAddCommentPlaceholder() }
				ti := ui.TextInputBase(noteInput).
					Placeholder(ph()).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter && k.Mods == 0 {
							addComment()
							return true
						}
						return false
					})
				inp := ti.Key(fmt.Sprintf("plan-cm-in-%d", tabID)).
					Label(ph).
					Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(ink), s.PlaceholderColor(inkFaint)).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				if tab.Plan != nil {
					inp.Ref(&tab.Plan.CommentInputHandle)
				}
			})
			noteBlank := ui.NewMemo(func() bool { return strings.TrimSpace(noteInput.Get()) == "" })
			action.Button(action.ButtonSpec{
				Key:          fmt.Sprintf("plan-cm-add-%d", tabID),
				LabelFunc:    func() string { return msgsFn().PlanAddCommentButton() },
				Tone:         action.TonePrimary,
				Size:         action.SizeSM,
				DisabledFunc: noteBlank.Get,
				OnClick:      addComment,
			})
		})
	})
}

func pendingPlanForSession(a *state.App, sessionID string) *state.PendingApproval {
	if a == nil {
		return nil
	}
	for _, pa := range a.Overlays.Approvals {
		if pa != nil && pa.Kind == statewf.RequestKindPlan && pa.PlanPayload != nil {
			if sessionID == "" || pa.Req.SessionID == "" || pa.Req.SessionID == sessionID {
				return pa
			}
		}
	}
	return nil
}

func collectApprovedPlansCached(a *state.App, view *state.SessionView) []statewf.ApprovedPlanEntry {
	if view == nil {
		return nil
	}
	var sigBuf strings.Builder
	fmt.Fprintf(&sigBuf, "m:%d", len(view.Messages))
	for i, m := range view.Messages {
		if m == nil || m.Mine {
			continue
		}
		for j, tc := range m.ToolCalls {
			if tc != nil && tc.Name == "submit_plan" && !tc.IsError && len(tc.Details) > 0 {
				fmt.Fprintf(&sigBuf, "|%d:%d:%s:%d", i, j, tc.Id, len(tc.Details))
			}
		}
	}
	sig := sigBuf.String()
	sid := view.UiKey()
	if a != nil {
		a.AgentRuntime.Workflow.EnsureInit()
		if cached, ok := a.AgentRuntime.Workflow.ApprovedPlansCache[sid]; ok && cached.Signature == sig {
			return cached.Items
		}
	}
	out := collectApprovedPlans(view)
	if a != nil {
		a.AgentRuntime.Workflow.ApprovedPlansCache[sid] = statewf.ApprovedPlansCacheEntry{
			Signature: sig,
			Items:     out,
		}
	}
	return out
}

func collectApprovedPlans(view *state.SessionView) []statewf.ApprovedPlanEntry {
	if view == nil {
		return nil
	}
	var out []statewf.ApprovedPlanEntry
	for _, m := range view.Messages {
		if m == nil || m.Mine {
			continue
		}
		for _, tc := range m.ToolCalls {
			if tc == nil || tc.Name != "submit_plan" || tc.IsError || len(tc.Details) == 0 {
				continue
			}
			var det workflow.PlanDetails
			if json.Unmarshal(tc.Details, &det) == nil && det.Status == "approved" {
				out = append(out, statewf.ApprovedPlanEntry{
					ToolCallID: tc.Id,
					Title:      det.Title,
					Plan:       det.Plan,
					File:       det.File,
					Notes:      det.Notes,
					Handoff:    det.Handoff,
					Model:      det.HandoffModel,
				})
			}
		}
	}
	return out
}

func extractSelectedPlanQuote(docEl ui.Element) string {
	if !docEl.Valid() {
		return ""
	}
	parts := docEl.SelectedTexts()
	if len(parts) == 0 {
		return ""
	}
	var out []string
	for _, part := range parts {
		runes := []rune(part.Text)
		start := min(max(part.Start, 0), len(runes))
		end := min(max(part.End, start), len(runes))
		if end > start {
			if t := strings.TrimSpace(string(runes[start:end])); t != "" {
				out = append(out, t)
			}
		}
	}
	joined := strings.TrimSpace(strings.Join(out, " "))
	if r := []rune(joined); len(r) > 120 {
		return string(r[:120]) + "…"
	}
	return joined
}
