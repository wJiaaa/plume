// sidebar_body_slide.go 实现侧栏中部主体「物理滑轨」左右方向感切换动画状态机与双层并行视口渲染。
package rail

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const sidebarBodySlideSettleThreshold = float64(0.9985)

var (
	// sidebarBodySlideSpring 采用 280ms 临界阻尼弹簧（零过冲），保证整栏推拉沉稳干脆。
	sidebarBodySlideSpring = ui.SpringOptions{
		Duration: 280 * time.Millisecond,
		Bounce:   0,
	}
	sidebarBodySlideSettle = sidebarBodySlideSpring.SettleTime()
)

// sidebarBodyTarget 描述侧栏中部主体要呈现的目标身份：id 为空表示默认会话侧栏，非空为插件自定义侧栏 pageID。
type sidebarBodyTarget struct {
	id      string
	contrib state.RailPageSidebarContributor
}

// sidebarBodySlideState 归属视口 ui.Local 的滑轨状态机，自动隔离常驻侧栏与窄窗抽屉。
type sidebarBodySlideState struct {
	initialized    bool
	current        sidebarBodyTarget
	navOrder       int
	leaving        sidebarBodyTarget
	leavingActive  bool
	leavingStartTx float32
	enterFromTx    float32
	direction      float32
	startedAt      time.Time
	lastInTx       float32
}

func (st *sidebarBodySlideState) clearTransition() {
	st.leaving = sidebarBodyTarget{}
	st.leavingActive = false
	st.leavingStartTx = 0
	st.enterFromTx = 0
	st.direction = 0
	st.startedAt = time.Time{}
	st.lastInTx = 0
}

// sidebarBodySlideReq 聚合单帧渲染侧栏主体视口所需的只读上下文与复用目录。
type sidebarBodySlideReq struct {
	keyPrefix     string
	sidebarW      float32
	reduced       bool
	scroll        *ui.ScrollState
	stickyBg      ui.Color
	vibrantOuter  bool
	catalog       []sidebarShortcutItem
	topNavPinned  []sidebarShortcutItem
	listPinned    []sidebarShortcutItem
	customSidebar state.RailPageSidebarContributor
	pageID        string
}

func bodyPaneKey(id string) string {
	if id == "" {
		return "default"
	}
	return "page-" + id
}

func indexOfShortcutID(items []sidebarShortcutItem, id string) int {
	for i, it := range items {
		if it.ID == id {
			return i
		}
	}
	return -1
}

// resolveSidebarNavOrder 按「顶部胶囊栏 → 快捷列表 → 全量目录」顺序解析入口位置索引，决定滑轨左右方向。
func resolveSidebarNavOrder(activeID string, topNav, list, catalog []sidebarShortcutItem) int {
	if activeID == "" {
		return 0
	}
	if idx := indexOfShortcutID(topNav, activeID); idx >= 0 {
		return idx
	}
	if idx := indexOfShortcutID(list, activeID); idx >= 0 {
		return len(topNav) + idx
	}
	if idx := indexOfShortcutID(catalog, activeID); idx >= 0 {
		return len(topNav) + len(list) + idx
	}
	return 0
}

// syncTarget 更新滑轨目标并在主体真正切换时启动或平滑打断过渡动画；同主体切换仅同步顺序索引不触发位移。
func (st *sidebarBodySlideState) syncTarget(next sidebarBodyTarget, nextOrder int, sidebarW float32, reduced bool, now time.Time) {
	if !st.initialized {
		st.initialized = true
		st.current = next
		st.navOrder = nextOrder
		return
	}
	if next.id == st.current.id {
		st.current.contrib = next.contrib
		st.navOrder = nextOrder
		if reduced || sidebarW <= 0 {
			st.clearTransition()
		}
		return
	}
	if reduced || sidebarW <= 0 {
		st.current = next
		st.navOrder = nextOrder
		st.clearTransition()
		return
	}

	dir := float32(1)
	if nextOrder < st.navOrder || (nextOrder == st.navOrder && next.id == "") {
		dir = -1
	}

	prevCurrent := st.current
	wasActive := st.leavingActive

	st.leaving = prevCurrent
	st.current = next
	st.navOrder = nextOrder
	st.direction = dir
	st.leavingActive = true
	st.startedAt = now

	if wasActive {
		// 连点打断：退场层从当前中段承接滑出，新入场层贴紧其外缘（leavingStartTx + dir*sidebarW），
		// 在三页连点与 A->B->A 折返场景下均恒满足 |inTx(p)-outTx(p)| == sidebarW，透明毛玻璃下零重叠零缝隙。
		st.leavingStartTx = st.lastInTx
		st.enterFromTx = st.leavingStartTx + dir*sidebarW
		return
	}
	st.leavingStartTx = 0
	st.enterFromTx = dir * sidebarW
}

// buildSidebarBodySlide 在固定顶栏与底栏之间的裁剪视口中渲染侧栏主体，并在不同主体切换时驱动 100% 宽度并排推拉。
func (a *view) buildSidebarBodySlide(c *ui.Context, p theme.Palette, m locales.Messages, req sidebarBodySlideReq) {
	viewport := ui.Box(c.Key(req.keyPrefix + "sidebar-body-viewport")).Grow(1).MinHeight(0).FillWidth().Clip()
	st := ui.Local(viewport, "sidebar-body-slide", func() sidebarBodySlideState {
		return sidebarBodySlideState{}
	})

	next := sidebarBodyTarget{}
	if req.customSidebar != nil && req.pageID != "" {
		next = sidebarBodyTarget{id: req.pageID, contrib: req.customSidebar}
	}
	nextOrder := resolveSidebarNavOrder(a.activeTopNavID(), req.topNavPinned, req.listPinned, req.catalog)
	now := c.Now()
	st.syncTarget(next, nextOrder, req.sidebarW, req.reduced, now)

	var (
		inTx     float32
		outTx    float32
		inAlpha  = float32(1)
		outAlpha = float32(1)
	)
	if st.leavingActive {
		elapsed := now.Sub(st.startedAt)
		rawP := sidebarBodySlideSpring.Progress(elapsed)
		if elapsed >= sidebarBodySlideSettle || rawP >= sidebarBodySlideSettleThreshold {
			st.clearTransition()
		} else {
			prog := float32(max(0.0, min(1.0, rawP)))
			outTarget := -st.direction * req.sidebarW
			outTx = st.leavingStartTx + (outTarget-st.leavingStartTx)*prog
			inTx = st.enterFromTx * (1 - prog)
			inAlpha = min(float32(1), 0.72+0.28*min(float32(1), prog*1.4))
			outAlpha = max(float32(0), 1-0.45*prog)
			st.lastInTx = inTx
			c.AnimationFrame()
		}
	}

	viewport.Children(func() {
		if st.leavingActive {
			outPane := ui.Column(c.Key(req.keyPrefix+"sb-body-pane-"+bodyPaneKey(st.leaving.id))).
				Absolute().Left(0).Top(0).Right(0).Bottom(0).
				ZIndex(1).IgnoreInput(true).
				Translate(outTx, 0).Opacity(outAlpha)
			outPane.Children(func() {
				a.renderSidebarBodyTarget(c, p, m, req, st.leaving)
			})
		}
		inPane := ui.Column(c.Key(req.keyPrefix + "sb-body-pane-" + bodyPaneKey(st.current.id))).
			Absolute().Left(0).Top(0).Right(0).Bottom(0)
		if st.leavingActive {
			inPane.ZIndex(2).Translate(inTx, 0).Opacity(inAlpha)
		}
		inPane.Children(func() {
			a.renderSidebarBodyTarget(c, p, m, req, st.current)
		})
	})
}

func (a *view) renderSidebarBodyTarget(c *ui.Context, p theme.Palette, m locales.Messages, req sidebarBodySlideReq, target sidebarBodyTarget) {
	if target.id != "" && target.contrib != nil {
		target.contrib.BuildRailPageSidebar(c, p, m, state.PageSidebarReq{
			PageID:        target.id,
			KeyPrefix:     req.keyPrefix,
			Width:         req.sidebarW,
			StickyBg:      req.stickyBg,
			VibrantOuter:  req.vibrantOuter,
			ReducedMotion: req.reduced,
		})
		return
	}
	a.buildSidebarDefaultBody(c, p, m, req)
}
