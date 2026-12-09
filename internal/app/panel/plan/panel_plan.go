// panel_plan.go 管理右侧「计划面板」的打开/复用/异步加载入口以及统一计划与历史只读 Markdown 的
// 常驻壳分流，确保外层面板在切换节点或视图时零重建闪烁。
package plan

import (
	"fmt"
	"log"
	"os"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
)

type planPaneMode uint8

const (
	planPaneEmpty planPaneMode = iota
	planPaneUnified
	planPaneLegacy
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
	a.attachOrFocusPlanTab(sessionID, st)
}

func (a *view) ensureUnifiedPlanPanel(sessionID string) {
	a.ClosePanelAddMenu()
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = strings.TrimSpace(a.ActiveSessionID())
	}
	a.AgentRuntime.Workflow.EnsureInit()
	var reqID, title, filePath, md string
	if ps := a.AgentRuntime.Workflow.Plans.Get(sid); ps != nil {
		reqID = strings.TrimSpace(ps.RequestID)
		if ps.Plan != nil {
			title, filePath, md = ps.Plan.DisplayGoal(), ps.Plan.PlanFile, ps.Plan.MarkdownFallback
		}
	}
	// 复用同一会话已存在的 PlanPanelState，避免整面板重建或冲掉历史文件路径与滚动上下文。
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && pw.Tab != nil && pw.Tab.Kind == state.PanelPlan && pw.OwnerSessionID == sid {
			if pw.Tab.Plan == nil {
				pw.Tab.Plan = &statewf.PlanPanelState{SessionID: sid, RequestID: reqID, Title: title, FilePath: filePath, Markdown: md}
			} else {
				pw.Tab.Plan.SessionID = sid
				if reqID != "" {
					pw.Tab.Plan.RequestID = reqID
				}
			}
			if pw.Win != nil {
				pw.Win.Update(func() {})
				pw.Win.Focus()
			}
			a.Signals.Notify(kit.DomainPanel)
			return
		}
	}
	if existing := a.FindPanelTabByKind(state.PanelPlan); existing != nil && existing.Plan != nil && existing.Plan.SessionID == sid {
		a.Panels.PanelOpen = true
		a.DropActiveStartTab()
		a.Panels.ActivePanelTabID = existing.Id
		if reqID != "" {
			existing.Plan.RequestID = reqID
		}
		if existing.Plan.Title == "" {
			existing.Plan.Title = title
		}
		if existing.Plan.FilePath == "" {
			existing.Plan.FilePath = filePath
		}
		if existing.Plan.Markdown == "" {
			existing.Plan.Markdown = md
		}
		if a.host.SyncCurrentSessionPanelPersistence != nil {
			a.host.SyncCurrentSessionPanelPersistence()
		}
		a.Signals.Notify(kit.DomainPanel)
		return
	}
	st := &statewf.PlanPanelState{
		SessionID: sid, RequestID: reqID, Title: title, FilePath: filePath, Markdown: md,
		Plans: collectApprovedPlansCached(a.App, a.Views[sid]),
	}
	a.loadPlanContentIfNeeded(st)
	a.attachOrFocusPlanTab(sid, st)
}

func (a *view) attachOrFocusPlanTab(sessionID string, st *statewf.PlanPanelState) {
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

func (a *view) buildPlanPane(tab *state.PanelTab) {
	if tab == nil {
		return
	}
	c := ui.Current()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	a.AgentRuntime.Workflow.EnsureInit()
	plans := a.AgentRuntime.Workflow.Plans

	panelRev := a.Signals.Signal(kit.DomainPanel)
	localRev := ui.NewSignal[uint64](0)
	bump := func() {
		localRev.Set(localRev.Peek() + 1)
		a.Signals.Notify(kit.DomainPanel)
	}
	revTick := func() uint64 { return panelRev.Get() + localRev.Get() }

	sidMemo := ui.NewMemo(func() string {
		_ = revTick()
		if tab.Plan != nil && strings.TrimSpace(tab.Plan.SessionID) != "" {
			return strings.TrimSpace(tab.Plan.SessionID)
		}
		return strings.TrimSpace(a.ActiveSessionID())
	})
	planRev := func() uint64 {
		sid := sidMemo.Get()
		if plans == nil || sid == "" {
			return 0
		}
		return plans.SessionSignal(sid).Get()
	}

	legacyDocMode := ui.NewSignal(false)
	type navFocus struct {
		sid    string
		stepID string
		tab    statewf.PlanDetailTab
	}
	// 当中栏点击新节点或外部切换详情视图时，自动从历史原文模式切回统一计划详情。
	firstNav := true
	ui.Watch(func() navFocus {
		sid := sidMemo.Get()
		_ = planRev()
		if plans == nil || sid == "" {
			return navFocus{sid: sid}
		}
		st := plans.Get(sid)
		if st == nil || st.Plan == nil {
			return navFocus{sid: sid}
		}
		return navFocus{sid: sid, stepID: st.SelectedStepID, tab: st.DetailTab}
	}, func(next, prev navFocus) {
		if firstNav {
			firstNav = false
			return
		}
		if legacyDocMode.Peek() && (next.sid != prev.sid || next.stepID != prev.stepID || next.tab != prev.tab) {
			legacyDocMode.Set(false)
		}
	})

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

	openRawMarkdown := func() {
		sid := sidMemo.Peek()
		up := plans.ActivePlan(sid)
		if tab.Plan == nil {
			tab.Plan = &statewf.PlanPanelState{SessionID: sid}
		}
		if up != nil {
			if strings.TrimSpace(tab.Plan.Title) == "" {
				tab.Plan.Title = up.DisplayGoal()
			}
			if strings.TrimSpace(tab.Plan.FilePath) == "" {
				tab.Plan.FilePath = up.PlanFile
			}
			if rendered := up.RenderMarkdown(); rendered != "" && (strings.TrimSpace(tab.Plan.Markdown) == "" || tab.Plan.RequestID == "") {
				tab.Plan.Markdown = rendered
			} else if strings.TrimSpace(tab.Plan.Markdown) == "" && up.MarkdownFallback != "" {
				tab.Plan.Markdown = up.MarkdownFallback
			}
			mdTextSig.Set(tab.Plan.Markdown)
		}
		legacyDocMode.Set(true)
		bump()
	}

	hasUnified := func() bool {
		sid := sidMemo.Get()
		_ = planRev()
		if plans == nil || sid == "" {
			return false
		}
		st := plans.Get(sid)
		return st != nil && st.Plan != nil
	}

	modeMemo := ui.NewMemo(func() planPaneMode {
		_ = revTick()
		if hasUnified() && !legacyDocMode.Get() {
			return planPaneUnified
		}
		st := tab.Plan
		if st == nil || (!st.Loading && strings.TrimSpace(st.Markdown) == "" && strings.TrimSpace(st.FilePath) == "") {
			return planPaneEmpty
		}
		return planPaneLegacy
	})

	ui.Column().Key(fmt.Sprintf("plan-pane-%d", tab.Id)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.DynamicOn(modeMemo.Get, func(mode planPaneMode) {
			switch mode {
			case planPaneUnified:
				a.buildUnifiedPlanPane(tab, sidMemo, planRev, openRawMarkdown)
			case planPaneLegacy:
				var onBackUnified func()
				if ui.Untrack(hasUnified) {
					onBackUnified = func() {
						legacyDocMode.Set(false)
						bump()
					}
				}
				a.buildLegacyPlanPane(tab, revTick, extMenuOpen, &extMenuEl, mdOpts, mdTextSig, selectedQuote, quoteInput, noteInput, &lastAutoQuote, bump, onBackUnified)
			default:
				kit.PanelPlaceholder(kit.PlaceholderSpec{
					Key:       fmt.Sprintf("plan-empty-%d", tab.Id),
					Icon:      icons.FileText,
					IconSize:  28,
					Title:     msgsFn().PlanPanelEmpty(),
					PadBottom: 20,
				})
			}
		})
	})

	kit.PopoverHost(func() bool {
		_ = revTick()
		st := tab.Plan
		if st == nil || !st.PickerOpen || modeMemo.Get() != planPaneLegacy {
			return false
		}
		_, _, totalChoices := a.syncPlanMetadata(st)
		return totalChoices > 0
	}, kit.PopoverHostOptions{}, func() {
		a.buildPlanPickerPopover(tab, revTick, bump, msgsFn())
	})

	kit.PopoverHost(func() bool {
		_ = revTick()
		return modeMemo.Get() == planPaneLegacy && extMenuOpen.Get() && tab.Plan != nil && tab.Plan.FilePath != ""
	}, kit.PopoverHostOptions{}, func() {
		a.buildPlanExternalAppMenu(tab.Id, tab.Plan.FilePath, &extMenuEl, extMenuOpen, msgsFn())
	})
}
