// sidebar_body_slide.go 实现侧栏中部主体「轻推淡入」（方案 A）左右方向感切换动画状态机与双层视口渲染。
package rail

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const (
	// 方案 A（轻推淡入）位移与节奏参数：旧页 110ms 反向轻撤 18px 淡出并立即卸载，新页 220ms 沿方向轻推 26px 淡入。
	sidebarSlideEnterDist     = float32(26)
	sidebarSlideExitDist      = float32(18)
	sidebarSlideEnterDuration = 220 * time.Millisecond
	sidebarSlideExitDuration  = 110 * time.Millisecond
	sidebarSlideEnterFadeRate = float32(1.35)
)

var sidebarSlideExitEase = ui.CubicBezier(0.4, 0, 1, 1)

// sidebarBodyTarget 描述侧栏中部主体要呈现的目标身份：id 为空表示默认会话侧栏，非空为插件自定义侧栏 pageID。
type sidebarBodyTarget struct {
	id      string
	contrib state.RailPageSidebarContributor
}

// sidebarBodySlideState 归属视口 ui.Local 的过渡状态机，自动隔离常驻侧栏与窄窗抽屉。
type sidebarBodySlideState struct {
	initialized       bool
	current           sidebarBodyTarget
	navOrder          int
	leaving           sidebarBodyTarget
	transitionActive  bool
	leavingStartTx    float32
	leavingStartAlpha float32
	direction         float32
	startedAt         time.Time
	lastInTx          float32
	lastInAlpha       float32
}

func (st *sidebarBodySlideState) clearTransition() {
	st.leaving = sidebarBodyTarget{}
	st.transitionActive = false
	st.leavingStartTx = 0
	st.leavingStartAlpha = 0
	st.direction = 0
	st.startedAt = time.Time{}
	st.lastInTx = 0
	st.lastInAlpha = 1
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

// resolveSidebarNavOrder 按「顶部胶囊栏 → 快捷列表 → 全量目录」顺序解析入口位置索引，决定左右切换方向。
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

// syncTarget 更新过渡目标并在主体真正切换时启动或平滑打断动画；同主体切换仅同步顺序索引不触发位移。
func (st *sidebarBodySlideState) syncTarget(next sidebarBodyTarget, nextOrder int, sidebarW float32, reduced bool, now time.Time) {
	if !st.initialized {
		st.initialized = true
		st.current = next
		st.navOrder = nextOrder
		st.lastInAlpha = 1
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
	wasActive := st.transitionActive

	st.leaving = prevCurrent
	st.current = next
	st.navOrder = nextOrder
	st.direction = dir
	st.transitionActive = true
	st.startedAt = now

	if wasActive {
		// 连点/折返打断：退场层从上一帧入场层的真实位移与透明度无缝接力，避免跳位与亮度闪跳。
		st.leavingStartTx = st.lastInTx
		st.leavingStartAlpha = st.lastInAlpha
		return
	}
	st.leavingStartTx = 0
	st.leavingStartAlpha = 1
}

// buildSidebarBodySlide 在固定顶栏与底栏之间的裁剪视口中渲染侧栏主体，并在不同主体切换时驱动方案 A 轻推淡入。
func (a *view) buildSidebarBodySlide(c *ui.Context, p theme.Palette, m locales.Messages, req sidebarBodySlideReq) {
	viewport := ui.Box(c.Key(req.keyPrefix + "sidebar-body-viewport")).Grow(1).MinHeight(0).FillWidth().Clip()
	st := ui.Local(viewport, "sidebar-body-slide", func() sidebarBodySlideState {
		return sidebarBodySlideState{lastInAlpha: 1}
	})

	next := sidebarBodyTarget{}
	if req.customSidebar != nil && req.pageID != "" {
		next = sidebarBodyTarget{id: req.pageID, contrib: req.customSidebar}
	}
	nextOrder := resolveSidebarNavOrder(a.activeTopNavID(), req.topNavPinned, req.listPinned, req.catalog)
	now := c.Now()
	st.syncTarget(next, nextOrder, req.sidebarW, req.reduced, now)

	var (
		showLeaving bool
		outTx       float32
		outAlpha    float32
		inTx        float32
		inAlpha     = float32(1)
	)
	if st.transitionActive {
		elapsed := now.Sub(st.startedAt)
		if elapsed >= sidebarSlideEnterDuration {
			st.clearTransition()
		} else {
			if elapsed < sidebarSlideExitDuration && st.leavingStartAlpha > 0.01 {
				pOut := max(float32(0), min(float32(1), float32(elapsed)/float32(sidebarSlideExitDuration)))
				eOut := sidebarSlideExitEase(pOut)
				exitDir := -st.direction
				outTarget := exitDir * sidebarSlideExitDist
				if exitDir*st.leavingStartTx > 0 {
					// 折返打断时退场层已位于退场侧，沿退场方向顺势再撤出 18px（在 0 点与常规路径连续，绝不倒车或粘滞）。
					outTarget = st.leavingStartTx + exitDir*sidebarSlideExitDist
				}
				outTx = st.leavingStartTx + (outTarget-st.leavingStartTx)*eOut
				outAlpha = max(float32(0), st.leavingStartAlpha*(1-eOut))
				showLeaving = outAlpha > 0.005
			}
			pIn := max(float32(0), min(float32(1), float32(elapsed)/float32(sidebarSlideEnterDuration)))
			eIn := anim.EasePlumeOut(pIn)
			inTx = st.direction * sidebarSlideEnterDist * (1 - eIn)
			inAlpha = min(float32(1), pIn*sidebarSlideEnterFadeRate)
			st.lastInTx = inTx
			st.lastInAlpha = inAlpha
			c.AnimationFrame()
		}
	}

	viewport.Children(func() {
		if showLeaving {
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
		if st.transitionActive {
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
