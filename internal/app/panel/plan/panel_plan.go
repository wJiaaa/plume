// panel_plan.go 渲染右侧「计划面板」固定顶栏（路径/多计划切换/外部打开/文档源码切换）、正文与等批态划线评论双向同步。
package plan

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) openPlanPanel(c *ui.Context, sessionID, reqID, title, filePath, md string) {
	a.ClosePanelAddMenu()
	plans := collectApprovedPlansCached(a.App, a.Views[sessionID])
	st := &statewf.PlanPanelState{
		SessionID: sessionID,
		RequestID: reqID,
		Title:     title,
		FilePath:  filePath,
		Markdown:  md,
		Plans:     plans,
	}
	a.loadPlanContentIfNeeded(st)
	// 仅复用归属同一会话的已弹出独立计划窗，防止跨会话覆写 OwnerSessionID 导致收回错切或误删关窗。
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && pw.Tab != nil && pw.Tab.Kind == state.PanelPlan && pw.OwnerSessionID == sessionID {
			pw.Tab.Plan = st
			if pw.Win != nil {
				pw.Win.Update(func() {})
				pw.Win.Focus()
			}
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	a.Panels.PanelOpen = true
	if existing := a.FindPanelTabByKind(state.PanelPlan); existing != nil {
		a.DropActiveStartTab()
		existing.Plan = st
		a.Panels.ActivePanelTabID = existing.Id
		a.host.SyncCurrentSessionPanelPersistence()
		if c != nil {
			c.Invalidate()
		}
		return
	}
	a.Panels.NextPanelTabID++
	tab := &state.PanelTab{
		Id:   a.Panels.NextPanelTabID,
		Kind: state.PanelPlan,
		Plan: st,
	}
	a.InsertPanelTab(tab)
	a.host.SyncCurrentSessionPanelPersistence()
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) loadPlanContentIfNeeded(st *statewf.PlanPanelState) {
	if st == nil || st.Markdown != "" || st.FilePath == "" {
		return
	}
	path := st.FilePath
	if !a.RT.HasDispatch() {
		if raw, err := os.ReadFile(path); err == nil {
			st.Markdown = string(raw)
		} else {
			log.Printf("plume: read plan file %q failed: %v", path, err)
		}
		return
	}
	st.Loading = true
	rt := a.RT
	rt.Spawn(func() {
		raw, err := os.ReadFile(path)
		rt.Dispatch(func() {
			if st.FilePath != path {
				return
			}
			st.Loading = false
			if err != nil {
				log.Printf("plume: async read plan file %q failed: %v", path, err)
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
				return
			}
			st.Markdown = string(raw)
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	})
}

func (a *view) buildPlanPane(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	m := locales.In(c.Locale())
	st := tab.Plan
	if st == nil || (!st.Loading && strings.TrimSpace(st.Markdown) == "" && strings.TrimSpace(st.FilePath) == "") {
		kit.PanelPlaceholder(c, p, kit.PlaceholderSpec{
			Key:       fmt.Sprintf("plan-empty-%d", tab.Id),
			Icon:      icons.FileText,
			IconSize:  28,
			IconColor: p.InkFaint,
			Title:     m.PlanPanelEmpty(),
			PadBottom: 20,
		})
		return
	}

	// 动态刷新当前会话已批准计划列表与待批计划供多计划下拉互切。
	if v := a.Views[st.SessionID]; v != nil {
		st.Plans = collectApprovedPlansCached(a.App, v)
	}
	pending := pendingPlanForSession(a.App, st.SessionID)
	totalChoices := len(st.Plans)
	if pending != nil {
		totalChoices++
	}
	a.AgentRuntime.Workflow.EnsureInit()
	var rev *statewf.PlanReviewState
	if st.RequestID != "" {
		rev = a.AgentRuntime.Workflow.PlanReviews[st.RequestID]
		// 审批已结束或取消时清零陈旧 RequestID，让多计划下拉准确高亮当前已批计划。
		if rev == nil && (pending == nil || pending.Req.ID != st.RequestID) {
			st.RequestID = ""
		}
	}

	host := ui.Column(c.Key(fmt.Sprintf("plan-pane-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth()
	mdOpts := ui.Local(host, "plan-md-opts", func() markdown.Options { return markdown.Options{} })
	srcEd := ui.Local(host, "plan-src-ed", func() *editor.State { return nil })
	srcEdText := ui.Local(host, "plan-src-text", func() string { return "" })
	quoteInput := ui.Local(host, "plan-quote-in", func() string { return "" })
	lastAutoQuote := ui.Local(host, "plan-last-sel", func() string { return "" })
	noteInput := ui.Local(host, "plan-note-in", func() string { return "" })

	host.Children(func() {
		a.buildPlanToolbar(c, tab.Id, st, totalChoices, p, m)

		if st.Loading && strings.TrimSpace(st.Markdown) == "" {
			ui.Box(c).Grow(1).FillWidth().Center().Children(func() {
				ui.Text(c, m.CommonLoading()).FontSize(12.5).TextColor(p.InkFaint)
			})
			return
		}

		if st.ShowSource {
			if *srcEd == nil || *srcEdText != st.Markdown {
				buf := editor.NewBuffer(st.Markdown)
				if lang := editor.LanguageFor("plan.md"); lang != nil {
					buf.SetLanguage(lang)
				}
				ed := &editor.State{
					Buffer:          buf,
					ReadOnly:        true,
					SoftWrap:        true,
					NoScrollPastEnd: true,
				}
				*srcEd = ed
				*srcEdText = st.Markdown
			}
			if a.host.PlumeEditorTheme != nil {
				(*srcEd).Theme = a.host.PlumeEditorTheme(p, p.Shell)
			}
			(*srcEd).Font = ui.Font{Family: a.ResolvedCodeFont(), Size: a.Prefs.CodeFontSizeValue()}
			(*srcEd).LineHeight = a.Prefs.CodeLineHeightValue()
			editor.View(c.Key(fmt.Sprintf("plan-src-%d", tab.Id)), *srcEd).Grow(1).MinHeight(0).FillWidth()
			return
		}

		// 文档渲染态
		if a.host.ReplyMarkdownTheme != nil {
			mdOpts.Theme = a.host.ReplyMarkdownTheme(p)
		}
		mdOpts.WrapCode = true
		mdOpts.ShareSelection = true
		mdOpts.Reveal = nil
		if a.host.ConfigureDocumentMarkdownOptions != nil {
			docDir := ""
			if st.FilePath != "" {
				docDir = filepath.Dir(st.FilePath)
			}
			a.host.ConfigureDocumentMarkdownOptions(c, mdOpts, p, docDir, st.Markdown)
		}

		var docEl ui.Element
		layout.NativeScroll(c, p, fmt.Sprintf("plan-scroll-%d", tab.Id), &st.Scroll, layout.NativeScrollOptions{
			Reduced:     a.ReduceMotion(c),
			TopInset:    6,
			BottomInset: 6,
		}, func() {
			ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
				docEl = ui.Box(c.Key(fmt.Sprintf("plan-doc-wrap-%d", tab.Id))).Grow(1).MinWidth(0).MaxWidth(896).
					Padding(16, 20, 28, 20).Selectable()
				docEl.Children(func() {
					markdown.View(c.Key(fmt.Sprintf("plan-md-%d", tab.Id)), st.Markdown, mdOpts)
				})
			})
		})

		// 等批文档态支持划线/选区留序号评论（1..N）并与计划卡 PlanReviewState 双向实时同步；
		// 仅在选区文本实际变化时自动带入引用，确保点击「清除引用 ×」或提交评论后旧选区不死灰复燃。
		if rev != nil {
			sel := extractSelectedPlanQuote(docEl)
			if sel != "" && sel != *lastAutoQuote {
				*quoteInput = sel
				*lastAutoQuote = sel
			} else if sel == "" {
				*lastAutoQuote = ""
			}
			a.buildPlanReviewCommentBar(c, tab.Id, st, rev, sel, quoteInput, noteInput, p, m)
		}
	})

	if st.PickerOpen && totalChoices > 0 {
		a.buildPlanPickerPopover(c, tab.Id, st, pending, p, m)
	}
}

func (a *view) buildPlanToolbar(c *ui.Context, tabID int, st *statewf.PlanPanelState, totalChoices int, p theme.Palette, m locales.Messages) {
	bar := ui.Row(c.Key(fmt.Sprintf("plan-bar-%d", tabID))).Shrink(0).FillWidth().Height(36).
		Padding(0, 10, 0, 12).Gap(6).AlignItems(ui.Center).Background(p.Shell).
		BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft)
	extMenuOpen := ui.Local(bar, "plan-ext-menu-open", func() bool { return false })
	extMenuHandle := ui.Local(bar, "plan-ext-menu-handle", func() ui.Handle { return ui.Handle{} })
	bar.Children(func() {
		ui.Icon(c, icons.FileText).Size(13, 13).TextColor(p.Accent).Shrink(0)
		label := st.Title
		if strings.TrimSpace(label) == "" {
			label = filepath.Base(st.FilePath)
		}
		if label == "" {
			label = m.PlanPanelTab()
		}
		if totalChoices > 1 {
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("plan-picker-btn-%d", tabID))).Bind(&st.PickerBtnHandle).
				Padding(3, 6).Radius(p.RSM).Cursor(ui.CursorPointer).Label(label).Tooltip(st.FilePath)
			btnBg := ui.Transparent
			if btn.Hovered() || st.PickerOpen {
				btnBg = p.CardHover
			}
			p.Hover(btn.Background(btnBg)).Children(func() {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(p.Ink).SingleLine()
					ui.Icon(c, icons.ChevronDown).Size(11, 11).TextColor(p.InkFaint)
				})
			})
			btn.OnClick(func() { st.PickerOpen = !st.PickerOpen })
		} else {
			ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(p.Ink).SingleLine().Tooltip(st.FilePath).Shrink(0)
		}
		if st.FilePath != "" {
			ui.Text(c, kit.ShortenHomePath(st.FilePath)).FontSize(11.5).TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0).Tooltip(st.FilePath)
		} else {
			ui.Spacer(c).MinWidth(4)
		}
		if st.FilePath != "" {
			openTip := m.PlanOpenExternalTip()
			if pref := strings.TrimSpace(a.Prefs.PreferredEditor); pref != kit.PreferredEditorReveal {
				if ed, ok := kit.PreferredEditorCachedFor(pref); ok {
					openTip = m.MdContextOpenInEditor(ed.Name)
				}
			}
			ui.Row(c.Key(fmt.Sprintf("plan-ext-grp-%d", tabID))).Shrink(0).AlignItems(ui.Center).Gap(1).Children(func() {
				action.IconButton(c, p, action.IconSpec{
					Key:        fmt.Sprintf("plan-ext-%d", tabID),
					Icon:       icons.ExternalLink,
					Label:      openTip,
					Tooltip:    openTip,
					Size:       24,
					IconSize:   12.5,
					Radius:     p.RBtn,
					ShrinkZero: true,
					OnClick:    func() { a.openPlanFileExternal(st.FilePath) },
				})
				kit.IconButton(c, p, kit.IconButtonSpec{
					Key:         fmt.Sprintf("plan-ext-menu-%d", tabID),
					Icon:        icons.ChevronDown,
					Label:       "切换外部应用",
					Tooltip:     "切换外部应用",
					Size:        20,
					IconSize:    11,
					Radius:      p.RBtn,
					Active:      *extMenuOpen,
					Expanded:    *extMenuOpen,
					HasExpanded: true,
					NoTooltip:   *extMenuOpen,
					Handle:      extMenuHandle,
					OnClick:     func() { *extMenuOpen = !*extMenuOpen },
				})
			})
		}
		srcTip := m.PlanViewSourceTip()
		if st.ShowSource {
			srcTip = m.PlanViewDocumentTip()
		}
		action.IconButton(c, p, action.IconSpec{
			Key:        fmt.Sprintf("plan-src-toggle-%d", tabID),
			Icon:       icons.FileCode,
			Label:      srcTip,
			Tooltip:    srcTip,
			Size:       24,
			IconSize:   12.5,
			Radius:     p.RBtn,
			Active:     st.ShowSource,
			ShrinkZero: true,
			OnClick:    func() { st.ShowSource = !st.ShowSource },
		})
	})
	if st.FilePath != "" && *extMenuOpen {
		a.buildPlanExternalAppMenu(c, tabID, st.FilePath, *extMenuHandle, extMenuOpen, p, m)
	}
}
