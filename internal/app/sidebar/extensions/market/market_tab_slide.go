// market_tab_slide.go 实现插件市场一级分类（插件 / 技能 / 连接器）切换的「物理滑轨」左右方向感过渡动画，
// 复用与侧栏主体一致的 280ms 临界阻尼弹簧参数、透明度曲线、连点打断无缝承接及减弱动效瞬切。
package market

import (
	"time"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/ui/tokens/theme"
)

const marketTabSlideSettleThreshold = float64(0.9985)

var (
	// marketTabSlideSpring 对齐侧栏主体切换：280ms 临界阻尼弹簧（零过冲），推拉沉稳干脆。
	marketTabSlideSpring = ui.SpringOptions{
		Duration: 280 * time.Millisecond,
		Bounce:   0,
	}
	marketTabSlideSettle = marketTabSlideSpring.SettleTime()
)

// marketTabSlideState 归属滑轨视口 ui.Local 的状态机，确保不同窗口实例互不串扰。
type marketTabSlideState struct {
	initialized    bool
	current        stateext.HubTab
	leaving        stateext.HubTab
	leavingActive  bool
	leavingStartTx float32
	enterFromTx    float32
	direction      float32
	startedAt      time.Time
	lastInTx       float32
}

func (st *marketTabSlideState) clearTransition() {
	st.leaving = ""
	st.leavingActive = false
	st.leavingStartTx = 0
	st.enterFromTx = 0
	st.direction = 0
	st.startedAt = time.Time{}
	st.lastInTx = 0
}

func hubTabOrder(tab stateext.HubTab) int {
	switch stateext.NormalizeHubTab(tab) {
	case stateext.TabSkills:
		return 1
	case stateext.TabConnectors:
		return 2
	default:
		return 0
	}
}

// syncTarget 同步当前一级分类页签并在页签真正切换时启动或平滑打断过渡动画。
func (st *marketTabSlideState) syncTarget(next stateext.HubTab, slideW float32, reduced bool, now time.Time) {
	norm := stateext.NormalizeHubTab(next)
	if !st.initialized {
		st.initialized = true
		st.current = norm
		return
	}
	if norm == st.current {
		if reduced || slideW <= 0 {
			st.clearTransition()
		}
		return
	}
	if reduced || slideW <= 0 {
		st.current = norm
		st.clearTransition()
		return
	}

	dir := float32(1)
	if hubTabOrder(norm) < hubTabOrder(st.current) {
		dir = -1
	}

	prevCurrent := st.current
	wasActive := st.leavingActive

	st.leaving = prevCurrent
	st.current = norm
	st.direction = dir
	st.leavingActive = true
	st.startedAt = now

	if wasActive {
		// 连点打断或折返：退场层从当前中段承接滑出，新入场层紧贴其外缘，恒满足 |inTx(p)-outTx(p)| == slideW。
		st.leavingStartTx = st.lastInTx
		st.enterFromTx = st.leavingStartTx + dir*slideW
		return
	}
	st.leavingStartTx = 0
	st.enterFromTx = dir * slideW
}

// BuildTabSlideLayout 渲染插件市场列表页的固定顶头（居中 1040px）与下方全宽裁剪物理滑轨视口；
// 切换「插件 / 技能 / 连接器」时顶头静止不动，下方筛选条与卡片主体按左右位置顺序并排推拉过渡。
func BuildTabSlideLayout(
	c *ui.Context,
	activeTab stateext.HubTab,
	fallbackW, scrollViewH float32,
	reduced bool,
	renderHeader func(),
	renderTab func(tab stateext.HubTab, interactive bool),
) {
	headerWrap := ui.Column(c.Key("ext-hub-header-wrap")).FillWidth().AlignItems(ui.Center).
		Padding(0, theme.Space24, 0, theme.Space24)
	headerWrap.Children(func() {
		ui.Column(c.Key("ext-hub-container")).FillWidth().MaxWidth(1040).Children(func() {
			if renderHeader != nil {
				renderHeader()
			}
		})
	})

	minSlideH := max(float32(0), scrollViewH-headerWrap.LayoutBounds().H)
	viewport := ui.Box(c.Key("ext-hub-tab-viewport")).FillWidth().Clip()
	slideW := viewport.Bounds().W
	if slideW <= 0 {
		slideW = fallbackW
	}

	st := ui.Local(viewport, "market-tab-slide", func() marketTabSlideState {
		return marketTabSlideState{}
	})
	now := c.Now()
	st.syncTarget(activeTab, slideW, reduced, now)

	var (
		inTx     float32
		outTx    float32
		inAlpha  = float32(1)
		outAlpha = float32(1)
	)
	if st.leavingActive {
		elapsed := now.Sub(st.startedAt)
		rawP := marketTabSlideSpring.Progress(elapsed)
		if elapsed >= marketTabSlideSettle || rawP >= marketTabSlideSettleThreshold {
			st.clearTransition()
		} else {
			prog := float32(max(0.0, min(1.0, rawP)))
			outTarget := -st.direction * slideW
			outTx = st.leavingStartTx + (outTarget-st.leavingStartTx)*prog
			inTx = st.enterFromTx * (1 - prog)
			inAlpha = min(float32(1), 0.72+0.28*min(float32(1), prog*1.4))
			outAlpha = max(float32(0), 1-0.45*prog)
			st.lastInTx = inTx
			c.AnimationFrame()
		}
	}

	if st.leavingActive && minSlideH > 0 {
		viewport.MinHeight(minSlideH)
	}

	renderPaneInner := func(tab stateext.HubTab, interactive bool) {
		ui.Column(c.Key("ext-hub-pane-center-"+string(tab))).FillWidth().AlignItems(ui.Center).
			Padding(0, theme.Space24, theme.Space32+theme.Space16, theme.Space24).Children(func() {
			ui.Column(c.Key("ext-hub-pane-inner-" + string(tab))).FillWidth().MaxWidth(1040).Children(func() {
				if renderTab != nil {
					renderTab(tab, interactive)
				}
			})
		})
	}

	viewport.Children(func() {
		if st.leavingActive {
			outPane := ui.Column(c.Key("ext-hub-tab-pane-"+string(st.leaving))).
				Absolute().Left(0).Top(0).Right(0).
				ZIndex(1).IgnoreInput(true).
				Translate(outTx, 0).Opacity(outAlpha)
			outPane.Children(func() {
				renderPaneInner(st.leaving, false)
			})
		}

		inPane := ui.Column(c.Key("ext-hub-tab-pane-" + string(st.current))).FillWidth()
		if st.leavingActive {
			inPane.ZIndex(2).Translate(inTx, 0).Opacity(inAlpha)
		}
		inPane.Children(func() {
			renderPaneInner(st.current, true)
		})
	})
}
