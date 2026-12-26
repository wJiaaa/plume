// sidebar_body_slide.go 实现侧栏中部主体「轻推淡入」（方案 A）左右方向感切换动画状态机与双层视口渲染（MyGo 1.0 Retained Mode）。
package rail

import (
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	// 方案 A（轻推淡入）位移与节奏参数：旧页 60ms 内快淡出并反向轻撤 18px 卸载，
	// 新页延迟至旧页退完后再淡入（总时长仍为 220ms），避免双透明层在中段叠加形成文字重影。
	sidebarSlideEnterDist     = float32(26)
	sidebarSlideExitDist      = float32(18)
	sidebarSlideEnterDuration = 220 * time.Millisecond
	sidebarSlideExitDuration  = 60 * time.Millisecond
)

// exitDurForAlpha 按退场层起始透明度计算退场时长：
// 正常切换满 60ms；快速连点打断时按残余透明度缩短（<= 0.05 直接跳过），避免连续空白超过 2 帧。
func exitDurForAlpha(alpha float32) time.Duration {
	if alpha <= 0.05 {
		return 0
	}
	if alpha >= 1 {
		return sidebarSlideExitDuration
	}
	return time.Duration(float64(sidebarSlideExitDuration) * math.Sqrt(float64(alpha)))
}

func (st *sidebarBodySlideState) evalFrame(elapsed time.Duration) (showLeaving bool, outTx, outAlpha, inTx, inAlpha float32) {
	exitDur := exitDurForAlpha(st.leavingStartAlpha)
	if elapsed < exitDur {
		pOut := max(float32(0), min(float32(1), float32(elapsed)/float32(exitDur)))
		eOut := anim.EasePlumeOut(pOut)
		exitDir := -st.direction
		outTarget := exitDir * sidebarSlideExitDist
		if exitDir*st.leavingStartTx > 0 {
			// 折返打断时退场层已位于退场侧，沿退场方向顺势再撤出 18px（在 0 点与常规路径连续，绝不倒车或粘滞）。
			outTarget = st.leavingStartTx + exitDir*sidebarSlideExitDist
		}
		outTx = float32(math.Round(float64(st.leavingStartTx + (outTarget-st.leavingStartTx)*eOut)))
		outAlpha = max(float32(0), st.leavingStartAlpha*(1-pOut)*(1-pOut))
		showLeaving = outAlpha > 0.003
	}
	pIn := max(float32(0), min(float32(1), float32(elapsed)/float32(sidebarSlideEnterDuration)))
	eIn := anim.EasePlumeOut(pIn)
	// 整数像素对齐位移并在位移未归零前保持 fade < 1，避免后段过早 dropGroup 退回分数平铺裁剪。
	inTx = float32(math.Round(float64(st.direction * sidebarSlideEnterDist * (1 - eIn))))
	if elapsed >= exitDur {
		fadeDur := max(time.Millisecond, sidebarSlideEnterDuration-exitDur)
		inAlpha = max(float32(0), min(float32(1), float32(elapsed-exitDur)/float32(fadeDur)))
	}
	if inTx != 0 && inAlpha > 0.996 {
		inAlpha = 0.996
	}
	return showLeaving, outTx, outAlpha, inTx, inAlpha
}

// sidebarBodyTarget 描述侧栏中部主体要呈现的目标身份：id 为空表示默认会话侧栏，非空为插件自定义侧栏 pageID。
type sidebarBodyTarget struct {
	id string
}

// sidebarBodySlideState 归属单次视口挂载实例的过渡状态机，自动隔离常驻侧栏与窄窗抽屉。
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

type sidebarBodySlidePair struct {
	currentID   string
	leavingID   string
	showLeaving bool
	active      bool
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

// sidebarBodySlideReq 聚合渲染侧栏主体视口所需的上下文与响应式几何源。
type sidebarBodySlideReq struct {
	keyPrefix    string
	sidebarW     func() float32
	scroll       *ui.ScrollState
	stickyBg     s.Color
	vibrantOuter ui.Reader[bool]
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
func (st *sidebarBodySlideState) syncTarget(next sidebarBodyTarget, nextOrder int, sidebarW float32, reduced bool) {
	if prof := motion.Peek(); prof.Reduced || prof.Instant {
		reduced = true
	}
	if !st.initialized {
		st.initialized = true
		st.current = next
		st.navOrder = nextOrder
		st.lastInAlpha = 1
		return
	}
	if next.id == st.current.id {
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
	// startedAt 留空，在首个真实渲染帧到达时锚定 f.Now，避免点击事件与首帧之间跳过 16ms 产生跳位。
	st.startedAt = time.Time{}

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
func (a *view) buildSidebarBodySlide(m locales.Messages, req sidebarBodySlideReq) {
	r := theme.Reader()
	readNavSnapshot := func() (target sidebarBodyTarget, order int) {
		catalog := a.buildShortcutCatalog(m)
		type navPinnedPair struct {
			top, list []sidebarShortcutItem
		}
		// 仅用于挂载初值与切换动画方向判断，外层 ui.Watch 已显式订阅导航变更，避免构建体读偏好信号触发 UntrackedRead。
		pinned := ui.Untrack(func() navPinnedPair {
			t, l := a.resolveDualNavPinned(catalog)
			return navPinnedPair{top: t, list: l}
		})
		if pageID := a.activePageSidebarID(); pageID != "" {
			target = sidebarBodyTarget{id: pageID}
		}
		order = resolveSidebarNavOrder(a.activeTopNavID(), pinned.top, pinned.list, catalog)
		return target, order
	}

	initTarget, initOrder := readNavSnapshot()
	st := &sidebarBodySlideState{
		initialized: true,
		current:     initTarget,
		navOrder:    initOrder,
		lastInAlpha: 1,
	}
	pairSig := ui.NewSignal(sidebarBodySlidePair{currentID: initTarget.id})
	inTxSig := ui.NewSignal(float32(0))
	outTxSig := ui.NewSignal(float32(0))
	inAlphaSig := ui.NewSignal(float32(1))
	outAlphaSig := ui.NewSignal(float32(1))

	viewport := ui.Box().Key(req.keyPrefix+"sidebar-body-viewport").Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
	)
	vpSize := viewport.Size()
	currentW := func() float32 {
		if w := vpSize.Peek().Width; w > 0 {
			return w
		}
		if req.sidebarW != nil {
			return ui.Untrack(req.sidebarW)
		}
		return 0
	}

	stepFrame := func(now time.Time) bool {
		if !st.transitionActive {
			return false
		}
		if a.app.ReduceMotion() || r.Peek().Reduced || currentW() <= 0 {
			st.clearTransition()
			inTxSig.Set(0)
			outTxSig.Set(0)
			inAlphaSig.Set(1)
			outAlphaSig.Set(1)
			pairSig.Set(sidebarBodySlidePair{currentID: st.current.id})
			return false
		}
		if st.startedAt.IsZero() {
			st.startedAt = now
		}
		elapsed := now.Sub(st.startedAt)
		if elapsed >= sidebarSlideEnterDuration {
			st.clearTransition()
			inTxSig.Set(0)
			outTxSig.Set(0)
			inAlphaSig.Set(1)
			outAlphaSig.Set(1)
			pairSig.Set(sidebarBodySlidePair{currentID: st.current.id})
			return false
		}

		showLeaving, outTx, outAlpha, inTx, inAlpha := st.evalFrame(elapsed)
		st.lastInTx = inTx
		st.lastInAlpha = inAlpha

		outTxSig.Set(outTx)
		outAlphaSig.Set(outAlpha)
		inTxSig.Set(inTx)
		inAlphaSig.Set(inAlpha)
		nextPair := sidebarBodySlidePair{
			currentID:   st.current.id,
			leavingID:   st.leaving.id,
			showLeaving: showLeaving,
			active:      true,
		}
		if pairSig.Peek() != nextPair {
			pairSig.Set(nextPair)
		}
		return true
	}

	loop := ui.OnFrame(func(f ui.Frame) bool {
		return stepFrame(f.Now)
	})

	type navKey struct {
		pageID      string
		activeNavID string
	}
	firstNavWatch := true
	ui.Watch(func() navKey {
		_ = a.app.WatchStageNav()
		_ = a.app.Signals.Watch(kit.DomainSidebar)
		_ = a.app.Signals.Watch(kit.DomainOverlays)
		_ = a.app.PluginsSignals().WatchCatalog()
		pageID := a.activePageSidebarID()
		return navKey{pageID: pageID, activeNavID: a.activeTopNavID()}
	}, func(_, _ navKey) {
		if firstNavWatch {
			firstNavWatch = false
			return
		}
		next, nextOrder := readNavSnapshot()
		if next.id != "" {
			a.app.SessionList.Shortcuts.EditMode = false
			a.app.SessionList.Shortcuts.PickerOpen = false
			a.app.SessionList.Shortcuts.ListMoreOpen = false
		}
		prevID := st.current.id
		st.syncTarget(next, nextOrder, currentW(), a.app.ReduceMotion() || r.Peek().Reduced)
		if st.transitionActive && next.id != prevID {
			showLeaving := exitDurForAlpha(st.leavingStartAlpha) > 0
			outTxSig.Set(st.leavingStartTx)
			outAlphaSig.Set(st.leavingStartAlpha)
			inTxSig.Set(st.direction * sidebarSlideEnterDist)
			inAlphaSig.Set(0)
			st.lastInTx = st.direction * sidebarSlideEnterDist
			st.lastInAlpha = 0
			pairSig.Set(sidebarBodySlidePair{
				currentID:   st.current.id,
				leavingID:   st.leaving.id,
				showLeaving: showLeaving,
				active:      true,
			})
			loop.Start()
			return
		}
		if !st.transitionActive {
			inTxSig.Set(0)
			outTxSig.Set(0)
			inAlphaSig.Set(1)
			outAlphaSig.Set(1)
			pairSig.Set(sidebarBodySlidePair{currentID: st.current.id})
		}
	})

	// 使用按 bodyPaneKey 稳定索引的单层 ui.For 托管进/退场主体与常驻侧栏保活池：
	// 当当前主体转为退场层、快速折返或切离保活 TSX 独立页时，原活体节点直接复用/隐藏而不重新挂载，
	// 并通过 LivePose/LiveOpacity 在绘制期驱动位移与淡入淡出，避免每帧触发样式/布局重算。
	paneIDsMemo := ui.NewMemoFunc(func() []string {
		pair := pairSig.Get()
		var kept []string
		if req.keyPrefix == "" && a.host.KeptRailPageSidebars != nil {
			kept = a.host.KeptRailPageSidebars()
		}
		if len(kept) == 0 {
			if pair.showLeaving && pair.leavingID != pair.currentID {
				return []string{pair.leavingID, pair.currentID}
			}
			return []string{pair.currentID}
		}
		ids := make([]string, 0, len(kept)+2)
		appendUnique := func(id string) {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		if pair.currentID == "" || (pair.showLeaving && pair.leavingID == "") {
			appendUnique("")
		}
		for _, id := range kept {
			if id != "" {
				appendUnique(id)
			}
		}
		if pair.showLeaving {
			appendUnique(pair.leavingID)
		}
		appendUnique(pair.currentID)
		return ids
	}, slices.Equal)

	viewport.Children(func() {
		ui.For(paneIDsMemo, bodyPaneKey, func(paneID string) {
			isLeaving := func() bool {
				p := pairSig.Get()
				return p.showLeaving && p.leavingID == paneID
			}
			isHidden := func() bool {
				p := pairSig.Get()
				return p.currentID != paneID && !(p.showLeaving && p.leavingID == paneID)
			}
			pane := ui.Column().Key(req.keyPrefix+"sb-body-pane-"+bodyPaneKey(paneID)).Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				s.When(func() bool {
					p := pairSig.Get()
					return p.active && p.currentID == paneID
				}, s.ZIndex(2)),
				s.When(isLeaving, s.ZIndex(1)),
				ui.LivePose(func() s.Transform {
					p := pairSig.Get()
					if p.showLeaving && p.leavingID == paneID {
						return s.Transform{X: outTxSig.Get()}
					}
					if p.active && p.currentID == paneID {
						return s.Transform{X: inTxSig.Get()}
					}
					return s.Transform{}
				}),
				ui.LiveOpacity(func() float32 {
					p := pairSig.Get()
					if p.showLeaving && p.leavingID == paneID {
						return outAlphaSig.Get()
					}
					if p.active && p.currentID == paneID {
						return inAlphaSig.Get()
					}
					return 1
				}),
			).IgnoreInput(isLeaving).Hidden(isHidden)
			pane.Children(func() {
				a.renderSidebarBodyTarget(m, req, sidebarBodyTarget{id: paneID})
			})
		})
	})
}

func (a *view) renderSidebarBodyTarget(m locales.Messages, req sidebarBodySlideReq, target sidebarBodyTarget) {
	if target.id != "" && a.host.BuildRailPageSidebar != nil {
		w := float32(0)
		if req.sidebarW != nil {
			w = ui.Untrack(req.sidebarW)
		}
		a.host.BuildRailPageSidebar(state.PageSidebarReq{
			PageID:        target.id,
			KeyPrefix:     req.keyPrefix,
			Width:         w,
			StickyBg:      req.stickyBg,
			VibrantOuter:  req.vibrantOuter != nil && req.vibrantOuter.Peek(),
			ReducedMotion: a.app.ReduceMotion() || theme.Peek().Reduced,
		})
		return
	}
	a.buildSidebarDefaultChatBody(m, req.keyPrefix, req.scroll, req.stickyBg, req.vibrantOuter)
}
