// panel_plan_comments.go 承载计划面板等批态序号评论区、多计划下拉切换弹层与已批计划收集逻辑。
package plan

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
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

func (a *view) buildPlanReviewCommentBar(c *ui.Context, tabID int, st *statewf.PlanPanelState, rev *statewf.PlanReviewState, selectedQuote string, quoteInput, noteInput *string, p theme.Palette, m locales.Messages) {
	ui.Column(c.Key(fmt.Sprintf("plan-review-bar-%d", tabID))).Shrink(0).FillWidth().
		Padding(10, 12).Gap(8).Background(p.Card).BorderWidth(1, 0, 0, 0).BorderColor(p.Line).Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.PlanReviewCommentsCount(len(rev.Comments))).FontSize(12).FontWeight(500).TextColor(p.Ink).Grow(1).MinWidth(0)
			if selectedQuote != "" {
				kit.SmallPillButton(c, fmt.Sprintf("plan-use-sel-%d", tabID), m.PlanUseSelectionButton(), p, true, func() {
					*quoteInput = selectedQuote
				})
			}
		})
		if len(rev.Comments) > 0 {
			layout.NativeScroll(c, p, fmt.Sprintf("plan-cm-scroll-%d", tabID), nil, layout.NativeScrollOptions{
				MaxHeight:   160,
				GuardNested: true,
				Reduced:     a.ReduceMotion(c),
				TopInset:    4,
				BottomInset: 4,
			}, func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for idx, cm := range rev.Comments {
						cIdx := idx
						ui.Row(c.Key(fmt.Sprintf("plan-panel-cm-%d-%d", tabID, cIdx))).FillWidth().Padding(4, 8).Gap(6).
							Radius(p.RSM).Background(p.Shell).Border(1, p.LineSoft).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(18, 18).Radius(9).Background(p.AccentDim).Center().Shrink(0).Children(func() {
								ui.Text(c, fmt.Sprintf("%d", cIdx+1)).FontSize(11).FontFeatures("tnum").TextColor(p.Accent).SingleLine()
							})
							desc := cm.Note
							if cm.Quote != "" {
								desc = fmt.Sprintf("「%s」 %s", cm.Quote, cm.Note)
							}
							ui.Text(c, desc).FontSize(12).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0).Tooltip(desc)
							action.IconButton(c, p, action.IconSpec{
								Key:      fmt.Sprintf("plan-panel-cm-rm-%d-%d", tabID, cIdx),
								Icon:     icons.Close,
								Label:    m.CommonCancel(),
								Size:     18,
								IconSize: 10,
								Radius:   p.RSM,
								OnClick: func() {
									rev.Comments = append(rev.Comments[:cIdx], rev.Comments[cIdx+1:]...)
								},
							})
						})
					}
				})
			})
		}

		addComment := func() {
			note := strings.TrimSpace(*noteInput)
			if note == "" {
				return
			}
			rev.Comments = append(rev.Comments, statewf.PlanComment{
				ID:    fmt.Sprintf("pc-%d", time.Now().UnixNano()),
				Quote: strings.TrimSpace(*quoteInput),
				Note:  note,
			})
			*quoteInput = ""
			*noteInput = ""
		}
		if strings.TrimSpace(*quoteInput) != "" {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "“"+strings.TrimSpace(*quoteInput)+"”").FontSize(11.5).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
				action.IconButton(c, p, action.IconSpec{
					Key:      fmt.Sprintf("plan-clear-q-%d", tabID),
					Icon:     icons.Close,
					Label:    m.CommonCancel(),
					Size:     16,
					IconSize: 10,
					Radius:   p.RSM,
					OnClick:  func() { *quoteInput = "" },
				})
			})
		}
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1).MinWidth(0).Padding(5, 8).Radius(p.RBtn).Background(p.Shell).Border(1, p.Line).Children(func() {
				inp := ui.TextInputBase(c.Key(fmt.Sprintf("plan-cm-in-%d", tabID)), noteInput).Bind(&st.CommentInputHandle).
					FillWidth().FontSize(12).TextColor(p.Ink).Placeholder(m.PlanAddCommentPlaceholder()).PlaceholderColor(p.InkFaint).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				inp.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter && k.Mods == 0 {
						addComment()
						return true
					}
					return false
				})
			})
			action.Button(c, p, action.ButtonSpec{
				Key:      fmt.Sprintf("plan-cm-add-%d", tabID),
				Label:    m.PlanAddCommentButton(),
				Tone:     action.TonePrimary,
				Size:     action.SizeSM,
				Disabled: strings.TrimSpace(*noteInput) == "",
				OnClick:  addComment,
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

func (a *view) buildPlanPickerPopover(c *ui.Context, tabID int, st *statewf.PlanPanelState, pending *state.PendingApproval, p theme.Palette, m locales.Messages) {
	kit.Popover(c, p, kit.PopoverSpec{
		Key:          fmt.Sprintf("plan-picker-%d", tabID),
		AnchorHandle: st.PickerBtnHandle,
		Placement:    kit.PopoverBottom,
		Align:        kit.PopoverAlignStart,
		Width:        kit.PopoverWidthWide,
		Label:        m.PlanPanelTab(),
		OnClose:      func() { st.PickerOpen = false },
		Body: func(_ ui.Element) {
			if pending != nil && pending.PlanPayload != nil {
				pp := pending.PlanPayload
				reqID := pending.Req.ID
				label := pp.Title
				if strings.TrimSpace(label) == "" {
					label = m.PlanPanelTab()
				}
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:      fmt.Sprintf("plan-pick-pending-%d", tabID),
					Icon:     icons.FileText,
					Label:    label,
					Selected: st.RequestID != "" && st.RequestID == reqID,
					OnClick: func() {
						st.Title = pp.Title
						st.FilePath = pp.File
						st.Markdown = pp.Plan
						st.RequestID = reqID
						st.Loading = false
						st.Scroll.Y = 0
						st.PickerOpen = false
						a.loadPlanContentIfNeeded(st)
					},
				})
			}
			for idx, item := range st.Plans {
				pl := item
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:      fmt.Sprintf("plan-pick-%d-%d", tabID, idx),
					Icon:     icons.FileText,
					Label:    pl.Title,
					Selected: st.RequestID == "" && pl.File == st.FilePath,
					OnClick: func() {
						st.Title = pl.Title
						st.FilePath = pl.File
						st.Markdown = pl.Plan
						st.RequestID = ""
						st.Loading = false
						st.Scroll.Y = 0
						st.PickerOpen = false
						a.loadPlanContentIfNeeded(st)
					},
				})
			}
		},
	})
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
		s := min(max(part.Start, 0), len(runes))
		e := min(max(part.End, s), len(runes))
		if e > s {
			if t := strings.TrimSpace(string(runes[s:e])); t != "" {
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

func (a *view) openPlanFileExternal(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	pref := strings.TrimSpace(a.Prefs.PreferredEditor)
	if pref != kit.PreferredEditorReveal {
		if ed, ok := kit.PreferredEditorFor(pref); ok {
			if err := kit.OpenPathInEditor(ed, path, 0); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			return
		}
	}
	if err := mygo.Shell.OpenPath(path); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

func (a *view) buildPlanExternalAppMenu(c *ui.Context, tabID int, filePath string, anchor ui.Handle, open *bool, p theme.Palette, m locales.Messages) {
	editors := kit.DetectInstalledEditors()
	pref := strings.TrimSpace(a.Prefs.PreferredEditor)
	kit.Popover(c, p, kit.PopoverSpec{
		Key:          fmt.Sprintf("plan-ext-pop-%d", tabID),
		AnchorHandle: anchor,
		Placement:    kit.PopoverBottom,
		Align:        kit.PopoverAlignEnd,
		Width:        200,
		Role:         ui.RoleMenu,
		Label:        "切换外部应用",
		OnClose:      func() { *open = false },
		Body: func(_ ui.Element) {
			for _, item := range editors {
				ed := item
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:      fmt.Sprintf("plan-ext-ed-%d-%s", tabID, ed.ID),
					Icon:     icons.ExternalLink,
					Label:    ed.Name,
					Selected: pref == ed.ID,
					OnClick: func() {
						*open = false
						a.Prefs.PreferredEditor = ed.ID
						a.SavePreferences()
						if err := kit.OpenPathInEditor(ed, filePath, 0); err != nil {
							a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
						}
					},
				})
			}
			kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
				Key:      fmt.Sprintf("plan-ext-sys-%d", tabID),
				Icon:     icons.FileText,
				Label:    m.PreviewOpenDefault(),
				Selected: pref == "",
				OnClick: func() {
					*open = false
					if err := mygo.Shell.OpenPath(filePath); err != nil {
						a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					}
				},
			})
			kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
				Key:   fmt.Sprintf("plan-ext-reveal-%d", tabID),
				Icon:  icons.FolderOpen,
				Label: kit.PreferredEditorRevealLabel(m),
				OnClick: func() {
					*open = false
					mygo.Shell.ShowItemInFolder(filePath)
				},
			})
		},
	})
}
