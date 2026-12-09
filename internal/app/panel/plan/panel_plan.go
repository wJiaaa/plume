// panel_plan.go 管理右侧「计划面板」的打开/异步加载入口与文档/源码正文主体视图。
package plan

import (
	"fmt"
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

func (a *view) buildPlanPane(tab *state.PanelTab) {
	if tab == nil {
		return
	}
	c := ui.Current()
	pal := theme.Reader()
	reducedFn := theme.ReducedOf(pal)
	isReduced := func() bool { return a.ReduceMotion() || reducedFn() }
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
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

	firstRev := true
	ui.Watch(revTick, func(_, _ uint64) {
		if firstRev {
			firstRev = false
			return
		}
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
				kit.PanelPlaceholder(kit.PlaceholderSpec{
					Key:       fmt.Sprintf("plan-empty-%d", tab.Id),
					Icon:      icons.FileText,
					IconSize:  28,
					IconColor: pal.Peek().InkFaint,
					Title:     msgsFn().PlanPanelEmpty(),
					PadBottom: 20,
				})
				return
			}

			a.buildPlanToolbar(tab, revTick, extMenuOpen, &extMenuEl, bump, msgsFn())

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
						ui.Text(func() string { return msgsFn().CommonLoading() }).Style(
							s.FontSize(12.5), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
						)
					})
					return
				}
				if k.showSource {
					ui.DynamicOn(mdTextSig.Get, func(md string) {
						buf := editor.NewBuffer(md)
						if lang := editor.LanguageFor("plan.md"); lang != nil {
							buf.SetLanguage(lang)
						}
						curP := pal.Peek()
						ed := &editor.State{
							Buffer:          buf,
							ReadOnly:        true,
							SoftWrap:        true,
							NoScrollPastEnd: true,
							Font:            editor.Font{Family: a.ResolvedCodeFont(), Size: a.Prefs.CodeFontSizeValue()},
							LineHeight:      a.Prefs.CodeLineHeightValue(),
						}
						if a.host.PlumeEditorTheme != nil {
							ed.Theme = a.host.PlumeEditorTheme(curP, curP.Shell)
						}
						firstSrcSync := true
						type srcStyleKey struct {
							p        theme.Palette
							settings uint64
						}
						ui.Watch(func() srcStyleKey {
							return srcStyleKey{p: pal.Get(), settings: a.Signals.Watch(kit.DomainSettings)}
						}, func(cur, _ srcStyleKey) {
							if firstSrcSync {
								firstSrcSync = false
								return
							}
							ed.Font = editor.Font{Family: a.ResolvedCodeFont(), Size: a.Prefs.CodeFontSizeValue()}
							ed.LineHeight = a.Prefs.CodeLineHeightValue()
							if a.host.PlumeEditorTheme != nil {
								ed.Theme = a.host.PlumeEditorTheme(cur.p, cur.p.Shell)
							}
							ed.Refresh()
						})
						editor.View(ed).Key(fmt.Sprintf("plan-src-%d", tab.Id)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
					})
					return
				}

				if a.host.ReplyMarkdownTheme != nil {
					mdOpts.Theme = a.host.ReplyMarkdownTheme(pal.Peek())
				}
				mdOpts.WrapCode = true
				mdOpts.ShareSelection = true
				mdOpts.Reveal = nil
				if a.host.ConfigureDocumentMarkdownOptions != nil {
					a.host.ConfigureDocumentMarkdownOptions(mdOpts, pal.Peek(), k.docDir, mdTextSig.Peek())
					firstMD := true
					ui.Watch(mdTextSig.Get, func(next, _ string) {
						if firstMD {
							firstMD = false
							return
						}
						a.host.ConfigureDocumentMarkdownOptions(mdOpts, pal.Peek(), k.docDir, next)
					})
				}
				if theme.IsBound() {
					firstPal := true
					ui.Watch(pal.Get, func(cur, _ theme.Palette) {
						if firstPal {
							firstPal = false
							return
						}
						if a.host.ReplyMarkdownTheme != nil {
							mdOpts.Theme = a.host.ReplyMarkdownTheme(cur)
						}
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
							layout.AttachNativeListPhysics(fmt.Sprintf("plan-scroll-%d", tab.Id), docEl, listEl.Element, scrollSt, layout.NativeScrollOptions{
								ReducedFn: isReduced, TopInset: 6, BottomInset: 6,
							})
						})
						return
					}
					layout.NativeScroll(fmt.Sprintf("plan-scroll-%d", tab.Id), st.ScrollState(), layout.NativeScrollOptions{
						ReducedFn:   isReduced,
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
				a.buildPlanReviewCommentBar(tab, revTick, selectedQuote, quoteInput, noteInput, bump, msgsFn())
			})
		})
	})

	ui.Show(func() bool {
		_ = revTick()
		st := tab.Plan
		if st == nil || !st.PickerOpen {
			return false
		}
		_, _, totalChoices := a.syncPlanMetadata(st)
		return totalChoices > 0
	}, func() {
		a.buildPlanPickerPopover(tab, revTick, bump, msgsFn())
	})

	ui.Show(func() bool {
		_ = revTick()
		return extMenuOpen.Get() && tab.Plan != nil && tab.Plan.FilePath != ""
	}, func() {
		a.buildPlanExternalAppMenu(tab.Id, tab.Plan.FilePath, &extMenuEl, extMenuOpen, msgsFn())
	})
}
