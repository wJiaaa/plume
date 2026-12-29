// page_header_stack.go 提供跨三端 40px 顶行 TSX page_header 槽位的常驻保活栈与顺序退场/进场状态机，
// 保证页面切换时旧层完全退隐后再显新层（较淡层透明度始终 <= 0.05、零重影），切离后自动隐藏且稳态 0fps。
package tsxhost

import (
	"math"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
)

const (
	// pageHeaderExitDuration 控制旧页头快速退隐时长；新页头在旧层彻底退出后再淡入，杜绝双层叠字重影。
	pageHeaderExitDuration  = 60 * time.Millisecond
	pageHeaderTotalDuration = 220 * time.Millisecond
	// pageHeaderFadeZeroThreshold 是旧层立即彻底隐藏的透明度截断阈值（<= 0.05）。
	pageHeaderFadeZeroThreshold = float32(0.05)
)

// PageHeaderPair 描述顶行页头栈当前帧的前台目标页、退场页与过渡状态。
type PageHeaderPair struct {
	CurrentID   string
	LeavingID   string
	ShowLeaving bool
	Active      bool
}

// PageHeaderFadeState 是顶行页头「先退后显」零重影切换的纯状态机，便于逐帧单测与主壳复用。
type PageHeaderFadeState struct {
	initialized       bool
	current           string
	leaving           string
	transitionActive  bool
	leavingStartAlpha float32
	startedAt         time.Time
	lastShowLeaving   bool
	lastOutAlpha      float32
	lastInAlpha       float32
}

// PageHeaderStackSpec 配置 40px 顶行 TSX 页头栈所需的响应式状态与渲染回调。
type PageHeaderStackSpec struct {
	ActivePageID func() string
	KeptPageIDs  func() []string
	ReduceMotion func() bool
	RenderHeader func(pageID string)
}

func pageHeaderExitDurForAlpha(alpha float32) time.Duration {
	if alpha <= pageHeaderFadeZeroThreshold {
		return 0
	}
	if alpha >= 1 {
		return pageHeaderExitDuration
	}
	return time.Duration(float64(pageHeaderExitDuration) * math.Sqrt(float64(alpha)))
}

func (st *PageHeaderFadeState) clearTransition() {
	st.leaving = ""
	st.transitionActive = false
	st.leavingStartAlpha = 0
	st.startedAt = time.Time{}
	st.lastShowLeaving = false
	st.lastOutAlpha = 0
	st.lastInAlpha = 1
}

// SyncTarget 同步顶行页头目标页 ID；仅在两个不同的非空页头之间切换且未开启减弱动效时启动顺序淡切。
func (st *PageHeaderFadeState) SyncTarget(next string, reduced bool) bool {
	next = strings.TrimSpace(next)
	if !st.initialized {
		st.initialized = true
		st.current = next
		st.lastInAlpha = 1
		return false
	}
	if next == st.current {
		if reduced {
			st.clearTransition()
		}
		return false
	}
	if reduced || st.current == "" || next == "" {
		st.current = next
		st.clearTransition()
		return false
	}
	if st.transitionActive {
		if st.lastShowLeaving {
			// 旧层仍在退场且新层尚未显现时被打断：延续当前可见退场层的剩余透明度，绝不闪出中间页。
			st.leavingStartAlpha = st.lastOutAlpha
		} else {
			st.leaving = st.current
			st.leavingStartAlpha = st.lastInAlpha
		}
	} else {
		st.leaving = st.current
		st.leavingStartAlpha = 1
	}
	st.current = next
	st.transitionActive = true
	st.startedAt = time.Time{}
	st.lastShowLeaving = pageHeaderExitDurForAlpha(st.leavingStartAlpha) > 0
	if st.lastShowLeaving {
		st.lastOutAlpha = st.leavingStartAlpha
	} else {
		st.lastOutAlpha = 0
	}
	st.lastInAlpha = 0
	return true
}

// EvalFrame 按已流逝时长计算当前帧的退场/进场透明度：任意时刻至少有一层为 0（满足较淡层 <= 0.05 零重影）。
func (st *PageHeaderFadeState) EvalFrame(elapsed time.Duration) (showLeaving bool, outAlpha, inAlpha float32) {
	exitDur := pageHeaderExitDurForAlpha(st.leavingStartAlpha)
	if elapsed < exitDur {
		pOut := max(float32(0), min(float32(1), float32(elapsed)/float32(exitDur)))
		outAlpha = max(float32(0), st.leavingStartAlpha*(1-pOut)*(1-pOut))
		if outAlpha > pageHeaderFadeZeroThreshold {
			return true, outAlpha, 0
		}
		return false, 0, 0
	}
	fadeDur := max(time.Millisecond, pageHeaderTotalDuration-exitDur)
	pIn := max(float32(0), min(float32(1), float32(elapsed-exitDur)/float32(fadeDur)))
	inv := 1 - pIn
	inAlpha = 1 - inv*inv*inv
	return false, 0, max(float32(0), min(float32(1), inAlpha))
}

// Step 按当前渲染帧时间戳推进状态机，返回是否仍需下一帧（稳态返回 false 停止帧循环）。
func (st *PageHeaderFadeState) Step(now time.Time, reduced bool) (pair PageHeaderPair, outAlpha, inAlpha float32, running bool) {
	if !st.transitionActive {
		return PageHeaderPair{CurrentID: st.current}, 0, 1, false
	}
	if reduced {
		st.clearTransition()
		return PageHeaderPair{CurrentID: st.current}, 0, 1, false
	}
	if st.startedAt.IsZero() {
		st.startedAt = now
	}
	elapsed := now.Sub(st.startedAt)
	if elapsed >= pageHeaderTotalDuration {
		st.clearTransition()
		return PageHeaderPair{CurrentID: st.current}, 0, 1, false
	}
	showLeaving, outA, inA := st.EvalFrame(elapsed)
	st.lastShowLeaving = showLeaving
	st.lastOutAlpha = outA
	st.lastInAlpha = inA
	return PageHeaderPair{
		CurrentID:   st.current,
		LeavingID:   st.leaving,
		ShowLeaving: showLeaving,
		Active:      true,
	}, outA, inA, true
}

// Snapshot 返回同步目标后尚未进入首个渲染帧前的首帧快照。
func (st *PageHeaderFadeState) Snapshot() (pair PageHeaderPair, outAlpha, inAlpha float32) {
	if !st.transitionActive {
		return PageHeaderPair{CurrentID: st.current}, 0, 1
	}
	return PageHeaderPair{
		CurrentID:   st.current,
		LeavingID:   st.leaving,
		ShowLeaving: st.lastShowLeaving,
		Active:      true,
	}, st.lastOutAlpha, st.lastInAlpha
}

// BuildPageHeaderStack 在主窗口 40px 顶行内挂载常驻保活的 TSX page_header 层栈，
// 保持空白区可拖拽移动/双击最大化，并在切页时严格按「旧层退完再显新层」驱动透明度与交互隔离。
func BuildPageHeaderStack(spec PageHeaderStackSpec) {
	if spec.ActivePageID == nil {
		return
	}
	isReduced := func() bool {
		if prof := motion.Peek(); prof.Reduced || prof.Instant {
			return true
		}
		return spec.ReduceMotion != nil && spec.ReduceMotion()
	}
	initID := strings.TrimSpace(ui.Untrack(spec.ActivePageID))
	st := &PageHeaderFadeState{}
	st.SyncTarget(initID, isReduced())

	initPair, initOut, initIn := st.Snapshot()
	pairSig := ui.NewSignal(initPair)
	outAlphaSig := ui.NewSignal(initOut)
	inAlphaSig := ui.NewSignal(initIn)

	loop := ui.OnFrame(func(f ui.Frame) bool {
		nextPair, outA, inA, running := st.Step(f.Now, isReduced())
		if outAlphaSig.Peek() != outA {
			outAlphaSig.Set(outA)
		}
		if inAlphaSig.Peek() != inA {
			inAlphaSig.Set(inA)
		}
		if pairSig.Peek() != nextPair {
			pairSig.Set(nextPair)
		}
		return running
	})

	firstWatch := true
	ui.Watch(spec.ActivePageID, func(next, _ string) {
		if firstWatch {
			firstWatch = false
			return
		}
		started := st.SyncTarget(next, isReduced())
		nextPair, outA, inA := st.Snapshot()
		outAlphaSig.Set(outA)
		inAlphaSig.Set(inA)
		pairSig.Set(nextPair)
		if started {
			loop.Start()
		}
	})

	headerIDsMemo := ui.NewMemoFunc(func() []string {
		var kept []string
		if spec.KeptPageIDs != nil {
			kept = spec.KeptPageIDs()
		}
		return collectPageHeaderIDs(pairSig.Get(), kept)
	}, slices.Equal)

	ui.Box().Key("rail-page-header-slot").Style(
		s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
		s.Position(s.Relative), s.Overflow(s.Clip),
	).DragWindow().Children(func() {
		ui.For(headerIDsMemo, func(id string) string { return id }, func(pid string) {
			buildPageHeaderLayer(pid, pairSig, outAlphaSig, inAlphaSig, spec.RenderHeader)
		})
	})
}

func collectPageHeaderIDs(pair PageHeaderPair, kept []string) []string {
	ids := make([]string, 0, len(kept)+2)
	appendUnique := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	for _, id := range kept {
		appendUnique(id)
	}
	if pair.ShowLeaving {
		appendUnique(pair.LeavingID)
	}
	appendUnique(pair.CurrentID)
	return ids
}

func buildPageHeaderLayer(
	pid string,
	pairSig *ui.Signal[PageHeaderPair],
	outAlphaSig, inAlphaSig *ui.Signal[float32],
	renderHeader func(string),
) {
	isLeaving := func() bool {
		p := pairSig.Get()
		return p.ShowLeaving && p.LeavingID == pid
	}
	isHidden := func() bool {
		p := pairSig.Get()
		if p.ShowLeaving && p.LeavingID == pid {
			return false
		}
		if p.CurrentID == pid {
			return p.Active && p.ShowLeaving
		}
		return true
	}
	isInert := func() bool {
		return isHidden() || isLeaving()
	}
	ui.Row().Key("tsx-page-header-"+pid).Style(
		s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
		s.Align(s.Center), s.Gap(6), s.Overflow(s.Clip),
		s.When(func() bool {
			p := pairSig.Get()
			return p.Active && p.CurrentID == pid
		}, s.ZIndex(2)),
		s.When(isLeaving, s.ZIndex(1)),
		ui.LiveOpacity(func() float32 {
			p := pairSig.Get()
			if p.ShowLeaving && p.LeavingID == pid {
				return outAlphaSig.Get()
			}
			if p.Active && p.CurrentID == pid {
				return inAlphaSig.Get()
			}
			return 1
		}),
	).DragWindow().IgnoreInput(isInert).AccessHidden(isInert).Hidden(isHidden).Children(func() {
		if renderHeader != nil {
			renderHeader(pid)
		}
	})
}
