// panel_plan.go 管理右侧「计划面板」的打开/异步加载入口与文档/源码正文主体视图。
package plan

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) openPlanPanel(sessionID, reqID, title, filePath, md string) {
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
			a.Signals.Notify(kit.DomainPanel)
			return
		}
	}
	a.Panels.PanelOpen = true
	if existing := a.FindPanelTabByKind(state.PanelPlan); existing != nil {
		a.DropActiveStartTab()
		existing.Plan = st
		a.Panels.ActivePanelTabID = existing.Id
		if a.host.SyncCurrentSessionPanelPersistence != nil {
			a.host.SyncCurrentSessionPanelPersistence()
		}
		a.Signals.Notify(kit.DomainPanel)
		return
	}
	a.Panels.NextPanelTabID++
	tab := &state.PanelTab{
		Id:   a.Panels.NextPanelTabID,
		Kind: state.PanelPlan,
		Plan: st,
	}
	a.InsertPanelTab(tab)
	if a.host.SyncCurrentSessionPanelPersistence != nil {
		a.host.SyncCurrentSessionPanelPersistence()
	}
	a.Signals.Notify(kit.DomainPanel)
}

func (a *view) loadPlanContentIfNeeded(st *statewf.PlanPanelState) {
	if st == nil || st.Markdown != "" || st.FilePath == "" {
		return
	}
	path := st.FilePath
	if a.RT == nil || !a.RT.HasDispatch() {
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
				a.Signals.Notify(kit.DomainPanel)
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
				return
			}
			st.Markdown = string(raw)
			a.Signals.Notify(kit.DomainPanel)
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	})
}

type planBodyKey struct {
	loading    bool
	showSource bool
	docDir     string
}

func (a *view) syncPlanMetadata(st *statewf.PlanPanelState) (*state.PendingApproval, *statewf.PlanReviewState, int) {
	if st == nil {
		return nil, nil, 0
	}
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
	return pending, rev, totalChoices
}

func (a *view) buildPlanPane(tab *state.PanelTab, p theme.Palette) {
	if tab == nil {
		return
	}
	c := ui.Current()
	m := locales.In(c.Locale())
	panelRev := a.Signals.Signal(kit.DomainPanel)
	localRev := ui.NewSignal[uint64](0)
	bump := func() {
		localRev.Set(localRev.Peek() + 1)
		a.Signals.Notify(kit.DomainPanel)
	}
	revTick := func() uint64 { return panelRev.Get() + localRev.Get() }

	initMD := ""
	if tab.Plan != nil {
		initMD = tab.Plan.Markdown
	}
	mdOpts := &markdown.Options{}
	mdTextSig := ui.NewSignal(initMD)
	quoteInput := ui.NewSignal("")
	selectedQuote := ui.NewSignal("")
	noteInput := ui.NewSignal("")
	extMenuOpen := ui.NewSignal(false)
	var extMenuEl ui.Element
	var lastAutoQuote string

	ui.Watch(revTick, func(_, _ uint64) {
		if tab.Plan != nil && tab.Plan.Markdown != mdTextSig.Peek() {
			mdTextSig.Set(tab.Plan.Markdown)
		}
	})

	isEmpty := func() bool {
		_ = revTick()
		st := tab.Plan
		return st == nil || (!st.Loading && strings.TrimSpace(st.Markdown) == "" && strings.TrimSpace(st.FilePath) == "")
	}

	ui.Column().Key(fmt.Sprintf("plan-pane-%d", tab.Id)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.DynamicOn(isEmpty, func(empty bool) {
			if empty {
				kit.PanelPlaceholder(p, kit.PlaceholderSpec{
					Key:       fmt.Sprintf("plan-empty-%d", tab.Id),
					Icon:      icons.FileText,
					IconSize:  28,
					IconColor: p.InkFaint,
					Title:     m.PlanPanelEmpty(),
					PadBottom: 20,
				})
				return
			}

			a.buildPlanToolbar(tab, revTick, extMenuOpen, &extMenuEl, bump, p, m)

			bodyKey := func() planBodyKey {
				_ = revTick()
				st := tab.Plan
				if st == nil {
					return planBodyKey{}
				}
				docDir := ""
				if st.FilePath != "" {
					docDir = filepath.Dir(st.FilePath)
				}
				return planBodyKey{
					loading:    st.Loading && strings.TrimSpace(st.Markdown) == "",
					showSource: st.ShowSource,
					docDir:     docDir,
				}
			}

			ui.DynamicOn(bodyKey, func(k planBodyKey) {
				st := tab.Plan
				if st == nil {
					return
				}
				if k.loading {
					ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text(m.CommonLoading()).Style(s.FontSize(12.5), s.TextColor(p.InkFaint))
					})
					return
				}
				if k.showSource {
					ui.DynamicOn(mdTextSig.Get, func(md string) {
						buf := editor.NewBuffer(md)
						if lang := editor.LanguageFor("plan.md"); lang != nil {
							buf.SetLanguage(lang)
						}
						ed := &editor.State{
							Buffer:          buf,
							ReadOnly:        true,
							SoftWrap:        true,
							NoScrollPastEnd: true,
							Font:            editor.Font{Family: a.ResolvedCodeFont(), Size: a.Prefs.CodeFontSizeValue()},
							LineHeight:      a.Prefs.CodeLineHeightValue(),
						}
						if a.host.PlumeEditorTheme != nil {
							ed.Theme = a.host.PlumeEditorTheme(p, p.Shell)
						}
						editor.View(ed).Key(fmt.Sprintf("plan-src-%d", tab.Id)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
					})
					return
				}

				if a.host.ReplyMarkdownTheme != nil {
					mdOpts.Theme = a.host.ReplyMarkdownTheme(p)
				}
				mdOpts.WrapCode = true
				mdOpts.ShareSelection = true
				mdOpts.Reveal = nil
				if a.host.ConfigureDocumentMarkdownOptions != nil {
					a.host.ConfigureDocumentMarkdownOptions(mdOpts, p, k.docDir, mdTextSig.Peek())
					ui.Watch(mdTextSig.Get, func(next, _ string) {
						a.host.ConfigureDocumentMarkdownOptions(mdOpts, p, k.docDir, next)
					})
				}

				var docEl ui.Element
				syncSelection := func() {
					sel := extractSelectedPlanQuote(docEl)
					if sel != selectedQuote.Peek() {
						selectedQuote.Set(sel)
					}
					if sel != "" && sel != lastAutoQuote {
						quoteInput.Set(sel)
						lastAutoQuote = sel
					} else if sel == "" {
						lastAutoQuote = ""
					}
				}

				prepMemo := ui.NewMemo(func() *markdown.PreparedDocument {
					src := mdTextSig.Get()
					if len(src) < 8*1024 {
						return nil
					}
					if prep := markdown.PrepareDocument(src, parser.Default|parser.ExtDollarMath, 8*1024, 12, 4); prep != nil && prep.ChunkCount() > 1 {
						return prep
					}
					return nil
				})
				ui.DynamicOn(prepMemo.Get, func(prep *markdown.PreparedDocument) {
					if prep != nil {
						scrollSt := st.ScrollState()
						docEl = ui.Box().Key(fmt.Sprintf("plan-doc-list-wrap-%d", tab.Id)).
							Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip)).
							Selectable()
						docEl.OnPointer(func(ev ui.PointerEvent) {
							if ev.Kind == ui.PointerRelease {
								c.Post(syncSelection)
							}
						})
						docEl.OnKey(func(ui.KeyEvent) bool {
							c.Post(syncSelection)
							return false
						})
						docEl.Children(func() {
							indices := make([]int, prep.ChunkCount())
							for i := range indices {
								indices[i] = i
							}
							listEl := ui.List(indices, func(i int) int { return i }, func(i int, _ ui.ListRow) {
								topPad, botPad := float32(16), float32(0)
								if i > 0 {
									topPad = prep.ChunkTopGap(i, mdOpts.Theme)
								}
								if i == prep.ChunkCount()-1 {
									botPad = 28
								}
								ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
									ui.Box().Key(fmt.Sprintf("plan-chunk-wrap-%d-%d", tab.Id, i)).Style(
										s.Grow(1), s.MinWidth(0), s.MaxWidth(896), s.Padding(topPad, 20, botPad, 20),
									).Children(func() {
										markdown.ViewChunk(prep, i, mdOpts).Key(fmt.Sprintf("plan-md-%d-c%d", tab.Id, i))
									})
								})
							}).RowStyle(s.Of(s.Radius(0), s.Padding(0)))
							listEl.Key(fmt.Sprintf("plan-md-list-%d", tab.Id)).
								TrackScroll(scrollSt).Scrollbars(false).
								Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Height(s.Fill))
							layout.AttachNativeListPhysics(p, fmt.Sprintf("plan-scroll-%d", tab.Id), docEl, listEl.Element, scrollSt, layout.NativeScrollOptions{
								Reduced: a.ReduceMotion(), TopInset: 6, BottomInset: 6,
							})
						})
						return
					}
					layout.NativeScroll(p, fmt.Sprintf("plan-scroll-%d", tab.Id), st.ScrollState(), layout.NativeScrollOptions{
						Reduced:     a.ReduceMotion(),
						TopInset:    6,
						BottomInset: 6,
					}, func() {
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
							docEl = ui.Box().Key(fmt.Sprintf("plan-doc-wrap-%d", tab.Id)).
								Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(896), s.Padding(16, 20, 28, 20)).
								Selectable()
							docEl.OnPointer(func(ev ui.PointerEvent) {
								if ev.Kind == ui.PointerRelease {
									c.Post(syncSelection)
								}
							})
							docEl.OnKey(func(ui.KeyEvent) bool {
								c.Post(syncSelection)
								return false
							})
							docEl.Children(func() {
								markdown.View(mdTextSig, mdOpts).Key(fmt.Sprintf("plan-md-%d", tab.Id))
							})
						})
					})
				})
			})

			ui.Show(func() bool {
				_ = revTick()
				st := tab.Plan
				if st == nil || st.ShowSource || (st.Loading && strings.TrimSpace(st.Markdown) == "") {
					return false
				}
				_, rev, _ := a.syncPlanMetadata(st)
				return rev != nil
			}, func() {
				a.buildPlanReviewCommentBar(tab, revTick, selectedQuote, quoteInput, noteInput, bump, p, m)
			})
		})
	})

	kit.PopoverHost(p, func() bool {
		_ = revTick()
		st := tab.Plan
		if st == nil || !st.PickerOpen {
			return false
		}
		_, _, totalChoices := a.syncPlanMetadata(st)
		return totalChoices > 0
	}, kit.PopoverHostOptions{}, func() {
		a.buildPlanPickerPopover(tab, revTick, bump, p, m)
	})

	kit.PopoverHost(p, func() bool {
		_ = revTick()
		return extMenuOpen.Get() && tab.Plan != nil && tab.Plan.FilePath != ""
	}, kit.PopoverHostOptions{}, func() {
		a.buildPlanExternalAppMenu(tab.Id, tab.Plan.FilePath, &extMenuEl, extMenuOpen, p, m)
	})
}
