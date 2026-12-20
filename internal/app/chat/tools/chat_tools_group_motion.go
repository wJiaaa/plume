// chat_tools_group_motion.go 实现工具组 1→2 分支切换高度承接与满 8 行滑动窗口的旧首行收起/新末行展开同步动效。
package tools

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/ui/tokens/theme"
)

type toolRowRole struct {
	exiting  bool
	entering bool
	startH   float32
}

// toolRowDisplay 描述滑动窗口渲染列表中单行的稳定身份与成员信息。
type toolRowDisplay struct {
	key  string
	item indexedToolMember
}

// toolWindowAnimator 协调满 8 行实时滑动窗口：旧首行高度与透明度同步收至 0，新末行从 startH 同步展开至自然高度。
// 角色表通过响应式信号下发，使已有行切换为退场或入场行时无需重建节点即可挂上/撤掉裁切与绝对定位。
type toolWindowAnimator struct {
	itemsSig    *ui.Signal[[]toolRowDisplay]
	rolesSig    *ui.Signal[map[string]toolRowRole]
	progressSig *ui.Signal[float32]
	heights     map[string]float32
	seenKeys    map[string]bool
	prevShown   []indexedToolMember
	prevShowAll bool
	active      bool
	ramp        anim.Spring
	shown       anim.Spring
	loop        *ui.FrameLoop
	isReduced   func() bool
	isLive      func() bool
	latestShown func() []indexedToolMember
}

func newToolWindowAnimator(
	initItems []indexedToolMember,
	isLive func() bool,
	isReduced func() bool,
	latestShown func() []indexedToolMember,
) *toolWindowAnimator {
	seen := make(map[string]bool, len(initItems))
	initDisplay := make([]toolRowDisplay, 0, len(initItems))
	for _, it := range initItems {
		k := memberStableKey(it)
		seen[k] = true
		initDisplay = append(initDisplay, toolRowDisplay{key: k, item: it})
	}
	w := &toolWindowAnimator{
		itemsSig:    ui.NewSignalFunc(initDisplay, nil),
		rolesSig:    ui.NewSignalFunc(map[string]toolRowRole{}, nil),
		progressSig: ui.NewSignal(float32(1)),
		heights:     make(map[string]float32, len(initItems)+2),
		seenKeys:    seen,
		prevShown:   append([]indexedToolMember(nil), initItems...),
		isLive:      isLive,
		isReduced:   isReduced,
		latestShown: latestShown,
	}
	w.loop = ui.OnFrame(func(f ui.Frame) bool {
		if !w.active {
			return false
		}
		if w.isReduced() {
			w.snap(w.latestShown())
			return false
		}
		dtMs := min(50.0, float64(f.Delta)/float64(time.Millisecond))
		if dtMs > 0 {
			omega := 1.0 / anim.RevealRowsTauMs
			anim.AdvanceSpring(&w.ramp, 0, omega, dtMs)
			anim.AdvanceSpring(&w.shown, w.ramp.At, 2*omega, dtMs)
		}
		if w.shown.At < 0.012 && w.ramp.At < 0.012 {
			w.snap(w.latestShown())
			return false
		}
		p := float32(max(0.0, min(1.0, 1.0-w.shown.At)))
		w.progressSig.Set(p)
		return true
	})
	w.loop.Stop()
	ui.OnCleanup(w.loop.Stop)
	return w
}

func (w *toolWindowAnimator) roleOf(key string) toolRowRole {
	return w.rolesSig.Peek()[key]
}

func (w *toolWindowAnimator) recordHeight(key string, h float32) {
	if h > 0.5 {
		w.heights[key] = h
	}
}

func (w *toolWindowAnimator) currentVisibleH(key string, role toolRowRole, p float32) float32 {
	full := w.heights[key]
	if role.exiting {
		return role.startH * (1 - p)
	}
	if role.entering {
		return role.startH + (full-role.startH)*p
	}
	return full
}

func (w *toolWindowAnimator) snap(next []indexedToolMember) {
	w.active = false
	w.ramp, w.shown = anim.Spring{}, anim.Spring{}
	if w.loop != nil {
		w.loop.Stop()
	}
	out := make([]toolRowDisplay, 0, len(next))
	for _, it := range next {
		k := memberStableKey(it)
		w.seenKeys[k] = true
		out = append(out, toolRowDisplay{key: k, item: it})
	}
	w.prevShown = append([]indexedToolMember(nil), next...)
	w.rolesSig.Set(map[string]toolRowRole{})
	w.progressSig.Set(1)
	w.itemsSig.Set(out)
}

func (w *toolWindowAnimator) update(next []indexedToolMember, showAll bool, maxRows int) {
	prevShowAll := w.prevShowAll
	w.prevShowAll = showAll
	nextSet := make(map[string]bool, len(next))
	for _, it := range next {
		nextSet[memberStableKey(it)] = true
	}
	prevSet := make(map[string]bool, len(w.prevShown))
	for _, it := range w.prevShown {
		prevSet[memberStableKey(it)] = true
	}
	hasRemoved, hasAdded := false, false
	for k := range prevSet {
		if !nextSet[k] {
			hasRemoved = true
			break
		}
	}
	for k := range nextSet {
		if !prevSet[k] {
			hasAdded = true
			break
		}
	}

	isSlide := !showAll && !prevShowAll && len(w.prevShown) == maxRows && len(next) == maxRows && hasRemoved && hasAdded
	if !isSlide || !w.isLive() || w.isReduced() {
		w.snap(next)
		return
	}

	// 计算中断前各行此刻的真实可见高度，确保连续快速追加（如 8→9 未收敛又来 10）不回缩不闪跳。
	curP := w.progressSig.Peek()
	curRoles := w.rolesSig.Peek()
	nextRoles := make(map[string]toolRowRole, 4)
	var nextDisplay []toolRowDisplay
	for _, d := range w.itemsSig.Peek() {
		role := curRoles[d.key]
		if role.exiting && !nextSet[d.key] {
			if vh := w.currentVisibleH(d.key, role, curP); vh > 0.5 {
				nextRoles[d.key] = toolRowRole{exiting: true, startH: vh}
				nextDisplay = append(nextDisplay, d)
			}
		}
	}
	for _, it := range w.prevShown {
		k := memberStableKey(it)
		if !nextSet[k] {
			startH := w.heights[k]
			if prev, ok := curRoles[k]; ok && (prev.entering || prev.exiting) {
				startH = w.currentVisibleH(k, prev, curP)
			}
			if startH > 0.5 {
				nextRoles[k] = toolRowRole{exiting: true, startH: startH}
				nextDisplay = append(nextDisplay, toolRowDisplay{key: k, item: it})
			}
		}
	}
	for _, it := range next {
		k := memberStableKey(it)
		if prev, ok := curRoles[k]; ok && prev.entering {
			vh := w.currentVisibleH(k, prev, curP)
			nextRoles[k] = toolRowRole{entering: true, startH: vh}
		} else if !prevSet[k] {
			nextRoles[k] = toolRowRole{entering: true, startH: 0}
		}
		nextDisplay = append(nextDisplay, toolRowDisplay{key: k, item: it})
	}
	w.prevShown = append([]indexedToolMember(nil), next...)
	w.active = true
	w.ramp = anim.Spring{At: 1}
	w.shown = anim.Spring{At: 1}
	w.progressSig.Set(0)
	w.rolesSig.Set(nextRoles)
	w.itemsSig.Set(nextDisplay)
	w.loop.Start()
}

// attachToolRowWindowStyle 通过响应式角色读取器挂接/撤掉退场与入场裁切；稳态行不订阅 progressSig，零额外开销。
func (w *toolWindowAnimator) attachToolRowWindowStyle(rowWrap ui.Element, d toolRowDisplay, innerFn func()) {
	roleMemo := ui.NewMemo(func() toolRowRole {
		return w.rolesSig.Get()[d.key]
	})
	isAnimating := func() bool {
		r := roleMemo.Get()
		return r.exiting || r.entering
	}
	inner := ui.Column().Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.When(isAnimating, s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0)),
	)
	innerSz := inner.Size()
	ui.Watch(func() float32 { return innerSz.Get().Height }, func(h, _ float32) {
		w.recordHeight(d.key, h)
	})
	inner.Children(innerFn)
	rowWrap.Style(s.Dynamic(func() s.Attr {
		role := roleMemo.Get()
		if !role.exiting && !role.entering {
			return s.Attr{}
		}
		p := w.progressSig.Get()
		if role.exiting {
			return s.Of(s.Overflow(s.ClipY), s.Height(max(float32(0), role.startH*(1-p))), s.Opacity(max(float32(0), 1-p)))
		}
		full := innerSz.Get().Height
		if full <= 0 {
			full = w.heights[d.key]
		}
		return s.Of(s.Overflow(s.ClipY), s.Height(max(float32(0), role.startH+(full-role.startH)*p)), s.Opacity(p))
	}))
}

// mountToolBranchMorph 在单工具详情分支切换为多行分组分支时，从原分支实测高度平滑承接至新分支自然高度。
func mountToolBranchMorph(key string, fromH float32, isReduced func() bool, fn func()) {
	r := theme.Reader()
	if fromH <= 0.5 || isReduced() || r.Peek().Reduced {
		fn()
		return
	}
	type morphState struct {
		active bool
		h      float32
	}
	stSig := ui.NewSignal(morphState{active: true, h: fromH})
	clip := ui.Column().Key(key).Style(s.Width(s.Fill), s.NoShrink(true))
	var inner ui.Element
	clip.Children(func() {
		inner = ui.Column().Style(
			s.Width(s.Fill), s.NoShrink(true),
			s.When(func() bool { return stSig.Get().active }, s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0)),
		)
		inner.Children(fn)
	})
	clip.Style(s.Dynamic(func() s.Attr {
		st := stSig.Get()
		if !st.active {
			return s.Attr{}
		}
		return s.Of(s.Overflow(s.ClipY), s.Height(max(float32(0), st.h)))
	}))
	measured, emptyFrames := false, 0
	curH := float64(fromH)
	targetH := float64(fromH)
	var ramp, shown anim.Spring
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if isReduced() || r.Peek().Reduced {
			stSig.Set(morphState{})
			return false
		}
		ih := float64(inner.Bounds().H)
		if !measured {
			if ih <= 0.5 {
				if emptyFrames++; emptyFrames >= 3 {
					stSig.Set(morphState{})
					return false
				}
				return true
			}
			measured = true
		}
		if ih > 0.5 && ih != targetH {
			diff := ih - targetH
			ramp.At += diff
			shown.At += diff
			targetH = ih
		}
		if dtMs := min(50.0, float64(f.Delta)/float64(time.Millisecond)); dtMs > 0 {
			omega := 1.0 / anim.RevealRowsTauMs
			anim.AdvanceSpring(&ramp, 0, omega, dtMs)
			anim.AdvanceSpring(&shown, ramp.At, 2*omega, dtMs)
			curH = targetH - shown.At
			if absFloat64(shown.At) < 0.5 && absFloat64(ramp.At) < 0.5 {
				stSig.Set(morphState{})
				return false
			}
		}
		stSig.Set(morphState{active: true, h: float32(max(0.0, curH))})
		return true
	})
	ui.OnCleanup(loop.Stop)
}

func absFloat64(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
