// panel_plan.go 管理右侧「计划面板」的打开/复用/异步加载入口以及统一计划与历史只读 Markdown 的
// 常驻壳分流，确保外层面板在切换节点或视图时零重建闪烁。
package plan

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type planPaneMode uint8

const (
	planPaneEmpty planPaneMode = iota
	planPaneUnified
	planPaneMarkdown
)

func (a *view) openPlanPanel(sessionID, reqID, title, filePath, md string) {
	if a.app != nil && a.app.Host.ClosePanelAddMenu != nil {
		a.app.Host.ClosePanelAddMenu()
	}
	if a.host.OpenPlanTab == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	plans := a.app.Views[sid].ApprovedPlans()

	a.host.OpenPlanTab(sid, func(ref statewf.PanelTabRef, _, poppedOut bool) error {
		owner := ref.Owner.Normalized()
		if owner.SessionID == "" && sid != "" {
			owner = owner.WithSession(sid)
		}
		nextGen := 0
		if prev := a.host.tabState(ref.ID); prev != nil {
			// 递增旧运行态世代号，防止旧在途异步读盘回写新打开的计划内容。
			prev.LoadGen++
			nextGen = prev.LoadGen
		}
		cleanReqID := strings.TrimSpace(reqID)
		cleanPath := strings.TrimSpace(filePath)
		// 从环境卡或历史入口打开磁盘已批准 .md 计划时（无待批 reqID 且指定文件路径），显式进入只读文档模式，避免被活跃/已完结 UnifiedPlan 劫持。
		viewMode := PlanViewUnified
		if cleanReqID == "" && cleanPath != "" {
			viewMode = PlanViewMarkdown
		}
		resolvedTitle := title
		if strings.TrimSpace(resolvedTitle) == "" && sid != "" && viewMode == PlanViewUnified && a.app.AgentRuntime.Workflow.Plans != nil {
			if pst := a.app.AgentRuntime.Workflow.Plans.Get(sid); pst != nil && pst.Plan != nil {
				resolvedTitle = strings.TrimSpace(pst.Plan.DisplayGoal())
			}
		}
		st := &TabState{
			Owner:     owner,
			Visible:   poppedOut,
			ViewMode:  viewMode,
			LoadGen:   nextGen,
			SessionID: sid,
			RequestID: cleanReqID,
			Title:     resolvedTitle,
			FilePath:  cleanPath,
			Markdown:  md,
			Plans:     plans,
		}
		if st.SessionID == "" {
			st.SessionID = owner.SessionID
		}
		a.host.setTabState(ref.ID, st)
		a.loadPlanContentIfNeeded(ref.ID, st)
		a.app.PanelSignals().BumpPlan()
		return nil
	})
}

func (a *view) loadPlanContentIfNeeded(tabID int, st *TabState) {
	if st == nil || st.Markdown != "" || st.FilePath == "" {
		return
	}
	path := st.FilePath
	var dispatch func(func())
	if a.app.RT != nil {
		dispatch = a.app.RT.DispatchFn()
	}
	applyReadResult := func(raw []byte, err error) {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				// 重启后原计划文件已不存在时清空失效路径且不弹报错 Toast；无内联 Markdown 时复归统一详情态防止错落空态。
				st.FilePath = ""
				if strings.TrimSpace(st.Markdown) == "" {
					st.ViewMode = PlanViewUnified
				}
				return
			}
			log.Printf("plume: read plan file %q failed: %v", path, err)
			if dispatch != nil {
				a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			return
		}
		st.Markdown = string(raw)
	}
	if dispatch == nil {
		raw, err := os.ReadFile(path)
		applyReadResult(raw, err)
		return
	}

	st.LoadGen++
	gen := st.LoadGen
	st.Loading = true
	rt := a.app.RT
	rt.Spawn(func() {
		raw, err := os.ReadFile(path)
		dispatch(func() {
			// 校验 tab 仍存活、指向同一实例且世代号/路径未变，确保 Dispose 或切计划后在途回调安全丢弃。
			if tabID > 0 && a.host.tabState(tabID) != st {
				return
			}
			if st.LoadGen != gen || st.FilePath != path {
				return
			}
			st.Loading = false
			applyReadResult(raw, err)
			a.app.PanelSignals().BumpPlan()
			a.notifyPopoutWindows()
		})
	})
}

func (a *view) buildPlanPane(ref statewf.PanelTabRef) {
	if !ref.Valid() {
		return
	}
	tabID := ref.ID
	a.host.ensureTabState(ref)
	pal := theme.Reader()
	a.app.AgentRuntime.Workflow.EnsureInit()
	plans := a.app.AgentRuntime.Workflow.Plans
	panelRev := a.app.PanelSignals().PlanRev
	localRev := ui.NewSignal[uint64](0)
	bump := func() {
		localRev.Set(localRev.Peek() + 1)
		a.app.PanelSignals().BumpPlan()
	}
	resolveTabSessionID := func() string {
		if sid := tabSessionID(a.host.tabState(tabID)); sid != "" {
			return sid
		}
		if sid := strings.TrimSpace(ref.Owner.SessionID); sid != "" {
			return sid
		}
		return strings.TrimSpace(a.app.PanelActiveSessionID())
	}
	msgCountMemo := ui.NewMemo(func() [2]uint64 {
		_ = a.app.WatchStageNav()
		_ = a.app.WatchViewsRev()
		_ = a.app.AgentRuntime.Workflow.WatchPlanModeRev()
		sid := resolveTabSessionID()
		if sig := a.app.SessionSignal(sid); sig != nil {
			_, _, _ = sig.WatchMessages(), sig.WatchRunning(), sig.WatchTodo()
		}
		if v := a.app.Views[sid]; v != nil {
			return [2]uint64{uint64(len(v.Messages)), v.EnvProj.PlansRev()}
		}
		return [2]uint64{}
	})
	revTick := func() uint64 {
		mc := msgCountMemo.Get()
		return panelRev.Get() + localRev.Get() + mc[0] + mc[1]
	}

	sidMemo := ui.NewMemo(func() string {
		_ = revTick()
		return resolveTabSessionID()
	})
	planRev := func() uint64 {
		sid := sidMemo.Get()
		if plans == nil || sid == "" {
			return 0
		}
		return plans.SessionSignal(sid).Get()
	}

	type navFocus struct {
		sid      string
		stepID   string
		focusSeq uint64
	}
	// 当切换选中节点、归属会话或用户显式重复点选同一步骤时，自动从只读原文模式切回统一计划详情。
	firstNav := true
	ui.Watch(func() navFocus {
		sid := sidMemo.Get()
		_ = planRev()
		if plans == nil || sid == "" {
			return navFocus{sid: sid}
		}
		focusSeq := plans.StepFocusSignal(sid).Get()
		st := plans.Get(sid)
		if st == nil || st.Plan == nil {
			return navFocus{sid: sid, focusSeq: focusSeq}
		}
		return navFocus{sid: sid, stepID: st.SelectedStepID, focusSeq: focusSeq}
	}, func(next, prev navFocus) {
		if firstNav {
			firstNav = false
			return
		}
		if st := a.host.tabState(tabID); st != nil && st.ViewMode == PlanViewMarkdown && next != prev {
			st.ViewMode = PlanViewUnified
			bump()
		}
	})

	c := ui.Current()
	firstTitleSync := true
	syncTabTitle := func(goal string) {
		if goal == "" {
			return
		}
		if st := a.host.tabState(tabID); st != nil && !isHistoricalDocTab(st) && strings.TrimSpace(st.Title) != goal {
			st.Title = goal
			a.app.PanelSignals().BumpPlan()
			a.app.PanelSignals().BumpTabMeta()
		}
	}
	ui.Watch(func() string {
		sid := sidMemo.Get()
		_ = planRev()
		if plans == nil || sid == "" {
			return ""
		}
		if pst := plans.Get(sid); pst != nil && pst.Plan != nil {
			return strings.TrimSpace(pst.Plan.DisplayGoal())
		}
		return ""
	}, func(goal, _ string) {
		if firstTitleSync {
			firstTitleSync = false
			if goal != "" && c != nil {
				c.Post(func() { syncTabTitle(goal) })
			}
			return
		}
		syncTabTitle(goal)
	})

	initMD := ""
	if st := a.host.tabState(tabID); st != nil {
		initMD = st.Markdown
	}
	mdOpts := &markdown.Options{}
	mdTextSig := ui.NewSignal(initMD)
	extMenuOpen := ui.NewSignal(false)
	var extMenuEl ui.Element

	firstRev := true
	ui.Watch(revTick, func(_, _ uint64) {
		if firstRev {
			firstRev = false
			return
		}
		if st := a.host.tabState(tabID); st != nil && st.Markdown != mdTextSig.Peek() {
			mdTextSig.Set(st.Markdown)
		}
	})

	openRawMarkdown := func() {
		a.openActivePlanRawMarkdown(ref, sidMemo.Peek(), mdTextSig, bump)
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
		st := a.host.tabState(tabID)
		if hasUnified() && (st == nil || st.ViewMode != PlanViewMarkdown) {
			return planPaneUnified
		}
		if st == nil || (!st.Loading && strings.TrimSpace(st.Markdown) == "" && strings.TrimSpace(st.FilePath) == "") {
			return planPaneEmpty
		}
		return planPaneMarkdown
	})

	ui.Column().Key(fmt.Sprintf("plan-pane-%d", tabID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.DynamicOn(modeMemo.Get, func(mode planPaneMode) {
			switch mode {
			case planPaneUnified:
				a.buildUnifiedPlanPane(tabID, sidMemo, planRev, openRawMarkdown)
			case planPaneMarkdown:
				onBackUnified := func() {
					if st := a.host.tabState(tabID); st != nil {
						st.ViewMode = PlanViewUnified
						bump()
					}
				}
				a.buildMarkdownPlanPane(tabID, revTick, extMenuOpen, &extMenuEl, mdOpts, mdTextSig, bump, hasUnified, onBackUnified)
			default:
				feedback.EmptyState(feedback.EmptySpec{
					Key:       fmt.Sprintf("plan-empty-%d", tabID),
					Icon:      icons.FileText,
					IconSize:  28,
					IconColor: pal.Peek().InkFaint,
					Title:     locales.PlanPanelEmpty,
					PadBottom: 20,
				})
			}
		})
	})

	overlay.PopoverHost(func() bool {
		_ = revTick()
		st := a.host.tabState(tabID)
		if st == nil || !st.PickerOpen || modeMemo.Get() != planPaneMarkdown {
			return false
		}
		_, totalChoices := a.syncPlanMetadata(st)
		return totalChoices > 0
	}, func() {
		a.buildPlanPickerPopover(tabID, revTick, bump)
	})

	overlay.PopoverHost(func() bool {
		_ = revTick()
		st := a.host.tabState(tabID)
		return modeMemo.Get() == planPaneMarkdown && extMenuOpen.Get() && st != nil && st.FilePath != ""
	}, func() {
		if st := a.host.tabState(tabID); st != nil {
			a.buildPlanExternalAppMenu(tabID, st.FilePath, &extMenuEl, extMenuOpen)
		}
	})
}

func (a *view) openActivePlanRawMarkdown(ref statewf.PanelTabRef, sid string, mdTextSig *ui.Signal[string], bump func()) {
	st := a.host.ensureTabState(ref)
	if st == nil {
		return
	}
	if strings.TrimSpace(st.SessionID) == "" {
		st.SessionID = sid
	}
	plans := a.app.AgentRuntime.Workflow.Plans
	if plans != nil {
		if up := plans.ActivePlan(sid); up != nil {
			if goal := strings.TrimSpace(up.DisplayGoal()); goal != "" {
				st.Title = goal
			}
			// 切入活跃计划原文时以当前 UnifiedPlan.PlanFile 为单一事实源，防止此前浏览历史 .md 遗留的旧路径污染。
			if planFile := strings.TrimSpace(up.PlanFile); planFile != "" {
				st.FilePath = planFile
			} else if strings.TrimSpace(st.RequestID) == "" {
				st.FilePath = ""
			}
			// Draft/活跃计划切入原文查看时始终实时渲染最新结构化内容，避免展示修改前缓存。
			if rendered := up.RenderMarkdown(); rendered != "" {
				st.Markdown = rendered
			}
			mdTextSig.Set(st.Markdown)
		}
	}
	st.ViewMode = PlanViewMarkdown
	bump()
}
