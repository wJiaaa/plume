// panel_plan_detail_header.go 实现统一计划右侧常驻导航顶栏（节点/总览/报告切换、
// 上下节点步进与原文入口）以及纯 GPU 4px 微位移淡切的内容区过渡包装器（零整面板重建闪烁）。
package plan

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type planContentViewKey struct {
	sessionID string
	tab       statewf.PlanDetailTab
	stepID    string
	isDraft   bool
}

type planHeaderSnap struct {
	sessionID  string
	tab        statewf.PlanDetailTab
	phase      corewf.PlanPhase
	stepIdx    int
	totalSteps int
	prevStepID string
	nextStepID string
	hasReport  bool
	hasRawDoc  bool
}

func (a *view) buildUnifiedPlanPane(
	tab *state.PanelTab,
	sidMemo *ui.Memo[string],
	planRev func() uint64,
	onOpenRawDoc func(),
) {
	pal := theme.Reader()
	tabID := tab.Id
	plans := a.AgentRuntime.Workflow.Plans
	detailScroll := ui.NewScrollState()

	headerSnapMemo := ui.NewMemo(func() planHeaderSnap {
		sid := sidMemo.Get()
		_ = planRev()
		if plans == nil || sid == "" {
			return planHeaderSnap{}
		}
		st := plans.Get(sid)
		if st == nil || st.Plan == nil {
			return planHeaderSnap{}
		}
		up := st.Plan
		activeTab := st.DetailTab
		if activeTab == "" {
			activeTab = statewf.DetailTabNode
		}
		stepIdx := -1
		for i, step := range up.Steps {
			if step.ID == st.SelectedStepID {
				stepIdx = i
				break
			}
		}
		if stepIdx < 0 && len(up.Steps) > 0 {
			stepIdx = 0
		}
		var prevID, nextID string
		if stepIdx > 0 {
			prevID = up.Steps[stepIdx-1].ID
		}
		if stepIdx >= 0 && stepIdx+1 < len(up.Steps) {
			nextID = up.Steps[stepIdx+1].ID
		}
		hasRaw := strings.TrimSpace(up.PlanFile) != "" ||
			strings.TrimSpace(up.MarkdownFallback) != "" ||
			len(up.Steps) > 0 ||
			(tab.Plan != nil && (strings.TrimSpace(tab.Plan.FilePath) != "" || strings.TrimSpace(tab.Plan.Markdown) != ""))
		return planHeaderSnap{
			sessionID:  sid,
			tab:        activeTab,
			phase:      up.Phase,
			stepIdx:    stepIdx,
			totalSteps: len(up.Steps),
			prevStepID: prevID,
			nextStepID: nextID,
			hasReport:  up.Report != nil || up.Phase == corewf.PhaseDone,
			hasRawDoc:  hasRaw,
		}
	})

	viewKeyMemo := ui.NewMemo(func() planContentViewKey {
		sid := sidMemo.Get()
		_ = planRev()
		if plans == nil || sid == "" {
			return planContentViewKey{}
		}
		st := plans.Get(sid)
		if st == nil || st.Plan == nil {
			return planContentViewKey{sessionID: sid}
		}
		activeTab := st.DetailTab
		if activeTab == "" {
			activeTab = statewf.DetailTabNode
		}
		stepID := st.SelectedStepID
		foundSel := false
		for _, step := range st.Plan.Steps {
			if step.ID == stepID {
				foundSel = true
				break
			}
		}
		if !foundSel && len(st.Plan.Steps) > 0 {
			stepID = st.Plan.Steps[0].ID
		}
		isDraft := st.Plan.Phase == corewf.PhaseDraft || st.Plan.Phase == corewf.PhaseReviewing
		return planContentViewKey{
			sessionID: sid,
			tab:       activeTab,
			stepID:    stepID,
			isDraft:   isDraft,
		}
	})

	// 常驻外层顶栏：切换节点或切换总览/报告时零重建闪烁。
	a.buildUnifiedPlanHeader(tabID, headerSnapMemo, onOpenRawDoc)

	// 纯 GPU 柔和淡切 + 4px ease-out 微位移（零 Scale、零 Element.Mask，ReduceMotion 单帧瞬切）。
	enterSpec := ui.Animation{
		Duration:  planDetailContentFadeDur,
		Ease:      theme.EasePlumeOut,
		NonMotion: true,
	}
	enterProg := ui.NewAnimated(float32(1), enterSpec)
	var slideDir float32 = 1
	lastIdx := ui.Untrack(func() int { return headerSnapMemo.Get().stepIdx })

	firstView := true
	ui.Watch(viewKeyMemo.Get, func(next, prev planContentViewKey) {
		if firstView {
			firstView = false
			return
		}
		curIdx := ui.Untrack(func() int { return headerSnapMemo.Get().stepIdx })
		if next.sessionID == prev.sessionID && next.tab == statewf.DetailTabNode && prev.tab == statewf.DetailTabNode && curIdx >= 0 && lastIdx >= 0 && curIdx != lastIdx {
			if curIdx > lastIdx {
				slideDir = 1
			} else {
				slideDir = -1
			}
		} else {
			slideDir = 1
		}
		lastIdx = curIdx
		detailScroll.ScrollTo(0, 0)
		if a.ReduceMotion() || pal.Peek().Reduced {
			enterProg.Jump(1)
			return
		}
		enterProg.Jump(0)
		enterProg.Animate(1, enterSpec)
	})

	// 内容区外层常驻容器 + GPU 合成过渡。
	ui.Column().Key(fmt.Sprintf("plan-detail-stage-%d", tabID)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Shell })),
		ui.LiveOpacity(func() float32 {
			k := enterProg.Get()
			return 0.30 + 0.70*k
		}),
		ui.LivePose(func() s.Transform {
			k := enterProg.Get()
			if k >= 0.999 {
				return s.Transform{}
			}
			return s.Transform{Y: slideDir * planDetailContentSlidePx * (1 - k)}
		}),
	).Children(func() {
		ui.DynamicOn(viewKeyMemo.Get, func(k planContentViewKey) {
			if k.sessionID == "" {
				return
			}
			switch k.tab {
			case statewf.DetailTabReport:
				a.buildPlanReportView(tabID, k.sessionID, planRev, detailScroll)
			case statewf.DetailTabOverview:
				a.buildPlanOverviewView(tabID, k.sessionID, planRev, detailScroll, onOpenRawDoc)
			default:
				if k.isDraft {
					a.buildDraftNodeDetail(tabID, k.sessionID, k.stepID, planRev, detailScroll)
				} else {
					a.buildExecNodeDetail(tabID, k.sessionID, k.stepID, planRev, detailScroll)
				}
			}
		})
	})
}

func (a *view) buildUnifiedPlanHeader(
	tabID int,
	snapMemo *ui.Memo[planHeaderSnap],
	onOpenRawDoc func(),
) {
	c := ui.Current()
	pal := theme.Reader()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	plans := a.AgentRuntime.Workflow.Plans
	btnRadius := theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Radius(cur.RSM) })

	ui.Row().Key(fmt.Sprintf("plan-detail-header-%d", tabID)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Height(38),
		s.Padding(0, 10, 0, 10), s.Gap(6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
		s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Shell })),
		s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		// 左侧：节点 / 总览 / 报告 常驻分段切换条
		ui.Row().Key(fmt.Sprintf("plan-detail-tabs-%d", tabID)).Style(
			s.Align(s.Center), s.Gap(2), s.Padding(2, 2), s.BorderWidth(1), s.NoShrink(true),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RSM), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
			}),
		).Children(func() {
			buildPlanNavTab(
				fmt.Sprintf("plan-tab-node-%d", tabID),
				func() string { return msgsFn().PlanDetailTabNode() },
				func() bool { return snapMemo.Get().tab == statewf.DetailTabNode },
				nil,
				func() {
					h := snapMemo.Peek()
					if h.sessionID == "" || plans == nil {
						return
					}
					st := plans.Get(h.sessionID)
					if st == nil || st.Plan == nil {
						return
					}
					targetID := st.SelectedStepID
					if targetID == "" && len(st.Plan.Steps) > 0 {
						targetID = st.Plan.Steps[0].ID
					}
					plans.SelectStep(h.sessionID, targetID)
				},
			)
			buildPlanNavTab(
				fmt.Sprintf("plan-tab-overview-%d", tabID),
				func() string { return msgsFn().PlanDetailTabOverview() },
				func() bool { return snapMemo.Get().tab == statewf.DetailTabOverview },
				nil,
				func() {
					if h := snapMemo.Peek(); h.sessionID != "" && plans != nil {
						plans.OpenOverviewView(h.sessionID)
					}
				},
			)
			buildPlanNavTab(
				fmt.Sprintf("plan-tab-report-%d", tabID),
				func() string { return msgsFn().PlanDetailTabReport() },
				func() bool { return snapMemo.Get().tab == statewf.DetailTabReport },
				func() bool { return snapMemo.Get().hasReport },
				func() {
					if h := snapMemo.Peek(); h.sessionID != "" && plans != nil {
						plans.OpenReportView(h.sessionID)
					}
				},
			)
		})

		ui.Spacer().Style(s.MinWidth(4))

		// 右侧：常驻节点上下切换按钮（稳定 nodeID 保活 Tooltip）+ 计数 + 查看原文入口
		ui.Show(func() bool {
			h := snapMemo.Get()
			return h.tab == statewf.DetailTabNode && h.totalSteps > 0
		}, func() {
			prevLabel := func() string { return msgsFn().PlanDetailPrevStep() }
			nextLabel := func() string { return msgsFn().PlanDetailNextStep() }
			ui.Row().Key(fmt.Sprintf("plan-step-nav-%d", tabID)).Style(
				s.Align(s.Center), s.Gap(3), s.NoShrink(true),
			).Children(func() {
				ui.Text(func() string {
					h := snapMemo.Get()
					return fmt.Sprintf("%d / %d", h.stepIdx+1, h.totalSteps)
				}).Style(
					s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					s.Padding(0, 4), s.SingleLine(true),
				)
				action.IconButton(action.IconSpec{
					Key:          fmt.Sprintf("plan-step-prev-%d", tabID),
					Icon:         icons.ChevronLeft,
					LabelFunc:    prevLabel,
					TooltipFunc:  prevLabel,
					Size:         24,
					IconSize:     13,
					DisabledFunc: func() bool { return snapMemo.Get().prevStepID == "" },
					ShrinkZero:   true,
					OnClick: func() {
						if h := snapMemo.Peek(); h.prevStepID != "" && plans != nil {
							plans.SelectStep(h.sessionID, h.prevStepID)
						}
					},
				}).Style(btnRadius)
				action.IconButton(action.IconSpec{
					Key:          fmt.Sprintf("plan-step-next-%d", tabID),
					Icon:         icons.Chevron,
					LabelFunc:    nextLabel,
					TooltipFunc:  nextLabel,
					Size:         24,
					IconSize:     13,
					DisabledFunc: func() bool { return snapMemo.Get().nextStepID == "" },
					ShrinkZero:   true,
					OnClick: func() {
						if h := snapMemo.Peek(); h.nextStepID != "" && plans != nil {
							plans.SelectStep(h.sessionID, h.nextStepID)
						}
					},
				}).Style(btnRadius)
			})
		})

		if onOpenRawDoc != nil {
			ui.Show(func() bool { return snapMemo.Get().hasRawDoc }, func() {
				rawLabel := func() string { return msgsFn().PlanDetailOpenRawMarkdown() }
				action.IconButton(action.IconSpec{
					Key:         fmt.Sprintf("plan-raw-doc-%d", tabID),
					Icon:        icons.FileText,
					LabelFunc:   rawLabel,
					TooltipFunc: rawLabel,
					Size:        24,
					IconSize:    12.5,
					ShrinkZero:  true,
					OnClick:     onOpenRawDoc,
				}).Style(btnRadius)
			})
		}
	})
}

func buildPlanNavTab(key string, labelFn func() string, activeFn, readyDotFn func() bool, onClick func()) {
	pal := theme.Reader()
	btn := ui.ButtonBase().Key(key).Label(labelFn).Style(
		s.Height(theme.HeightXS), s.Padding(0, 8),
		s.Align(s.Center), s.Justify(s.Center), s.Gap(4), s.NoShrink(true), s.Cursor(s.CursorPointer),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			if activeFn() {
				return s.Of(
					s.Radius(cur.RXS), s.Background(cur.Float), s.TextColor(cur.Ink),
					s.BorderWidth(1), s.BorderColor(cur.LineSoft), theme.HoverAttr(cur.Animating),
				)
			}
			return s.Of(
				s.Radius(cur.RXS), s.Background(s.Transparent), s.TextColor(cur.InkMuted),
				s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)), theme.HoverAttr(cur.Animating),
			)
		}),
	)
	btn.Children(func() {
		if readyDotFn != nil {
			ui.Show(readyDotFn, func() {
				ui.Box().Style(
					s.Width(5), s.Height(5), s.Radius(2.5), s.NoShrink(true),
					s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ok })),
				)
			})
		}
		ui.Text(labelFn).Style(
			s.FontSize(theme.FontLabel),
			s.Dynamic(func() s.Attr {
				if activeFn() {
					return s.FontWeight(theme.WeightMedium)
				}
				return s.FontWeight(theme.WeightRegular)
			}),
			s.SingleLine(true),
		)
	})
	btn.OnClick(onClick)
}

func (a *view) buildPlanDetailScrollBody(
	key string,
	scrollSt *ui.ScrollState,
	content func(),
) {
	layout.NativeScroll(key, scrollSt, layout.NativeScrollOptions{
		TopInset:    6,
		BottomInset: 6,
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
			ui.Column().Style(
				s.Grow(1), s.MinWidth(0), s.MaxWidth(planDetailMaxContentW),
				s.Padding(14, 16, 24, 16), s.Gap(12),
			).Children(content)
		})
	})
}
