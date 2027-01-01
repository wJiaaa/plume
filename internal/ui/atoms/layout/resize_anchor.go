// resize_anchor.go 提供面向虚拟列表的宽度变更阅读锚点锁定器，配合 MyGo ui.List.HoldRow 消除拖拽调宽时的内容上下窜动。
package layout

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// ResizeScrollAnchor 在虚拟列表宽度变化（拖拽分栏、缩放窗口）导致文本重新折行时，
// 配合 ui.List.HoldRow 将当前视口顶部阅读锚点稳稳锁定在原屏幕纵坐标，并在真实用户滚屏时自动解锁。
type ResizeScrollAnchor struct {
	rows       map[ui.Element]func() int
	heldEl     ui.Element
	heldFixedY float32
	heldValid  bool
	locked     bool
	lastW      float32
}

// NewResizeScrollAnchor 创建用于单个虚拟列表的宽度重排阅读锚点锁定器。
func NewResizeScrollAnchor() *ResizeScrollAnchor {
	return &ResizeScrollAnchor{rows: map[ui.Element]func() int{}}
}

// TrackRow 注册当前挂载列表行的句柄与实时下标读取器，并在行卸载时自动清理，零 Untracked 信号读。
func (a *ResizeScrollAnchor) TrackRow(indexFn func() int, el ui.Element) {
	if a == nil || indexFn == nil || !el.Valid() {
		return
	}
	a.rows[el] = indexFn
	ui.OnCleanup(func() {
		delete(a.rows, el)
		if a.heldEl == el {
			a.heldEl, a.heldValid, a.locked = ui.Element{}, false, false
		}
	})
}

// OnWidth 在列表宽度发生有效变化（>0.5px）时持久锁定当前阅读锚点，直到用户主动滚屏或跳转时解锁。
func (a *ResizeScrollAnchor) OnWidth(w float32) {
	if a == nil || w <= 0 {
		return
	}
	if a.lastW > 0 && (w-a.lastW > 0.5 || a.lastW-w > 0.5) {
		a.locked = true
	}
	a.lastW = w
}

// ClearLock 在用户主动滚动或跳转时解除宽度重排锚点锁，允许立即捕获新视口顶部章节/段落。
func (a *ResizeScrollAnchor) ClearLock() {
	if a != nil {
		a.locked = false
	}
}

func (a *ResizeScrollAnchor) heldOffset(h float32) float32 {
	return min(max(float32(0), a.heldFixedY), max(float32(0), h-1))
}

// Resolve 供 ui.List.HoldRow 调用：宽度变更期间持续返回同一锚点的最新行内纵坐标；常规滚屏帧重新采样视口顶部锚点。
func (a *ResizeScrollAnchor) Resolve(listBounds func() ui.Rect, visible func() (int, int), scrollY func() float32, allow func() bool) (int, float32, bool) {
	if a == nil || (allow != nil && !allow()) {
		if a != nil {
			a.heldValid, a.locked = false, false
		}
		return 0, 0, false
	}
	if a.locked && a.heldValid && a.heldEl.Valid() {
		if idxFn, ok := a.rows[a.heldEl]; ok {
			if idx := ui.Untrack(idxFn); idx >= 0 {
				h := a.heldEl.Bounds().H
				if a.heldFixedY > 0 && a.lastW > 0 {
					// 宽变时 MyGo heightAt 不回写旧 Bounds().H，按新宽即时量算避免行变矮后偏移越界。
					if _, mh := a.heldEl.MeasureWithin(a.lastW, math.MaxFloat32); mh > 0 {
						h = mh
					}
				}
				if h > 0 {
					return idx, a.heldOffset(h), true
				}
			}
		}
		a.heldValid, a.locked = false, false
	}
	if scrollY != nil && scrollY() <= 1 {
		a.heldValid = false
		return 0, 0, false
	}
	lr := listBounds()
	first, last := visible()
	if lr.H <= 0 || last <= first {
		return 0, 0, false
	}
	var firstEl, nextEl ui.Element
	for el, idxFn := range a.rows {
		if !el.Valid() {
			continue
		}
		idx := ui.Untrack(idxFn)
		if idx == first {
			firstEl = el
		} else if idx == first+1 {
			nextEl = el
		}
	}
	// 1. 若首可见行顶边在视口内（above <= 0）或仅微露出顶部（above <= 56 且剩余可见高度 > 28px），
	//    使用定距偏移（at = +4px >= 0，满足 MyGo noteHeld 要求）钉死该行，标题与首行 0.0px 漂移。
	var firstVisBelow float32
	if firstEl.Valid() {
		if r := firstEl.Bounds(); r.H > 0 {
			firstVisBelow = r.Y + r.H - lr.Y
			above := lr.Y - r.Y
			if above <= 0 {
				a.heldEl, a.heldFixedY, a.heldValid = firstEl, 0, true
				return first, 0, true
			}
			if firstVisBelow > 28 && above <= 56 {
				y := min(above+4, max(float32(0), r.H-1))
				a.heldEl, a.heldFixedY, a.heldValid = firstEl, y, true
				return first, y, true
			}
		}
	}
	// 2. 若首行已滚过顶边超过 56px 或即将滑出，且紧随其后的首个完整可见块位于视口上半区（或首行仅剩 <=28px），
	//    直接锁定 nextEl 顶边（y=0），避免上方部分可见图片/气泡重排高度变化及 beta.8 heightAt 未回写 Bounds().H 导致漂移。
	if nextEl.Valid() && first+1 < last {
		if r := nextEl.Bounds(); r.H > 0 && r.Y >= lr.Y-2 {
			if !firstEl.Valid() || firstVisBelow <= 28 || r.Y < lr.Y+lr.H*0.5 {
				a.heldEl, a.heldFixedY, a.heldValid = nextEl, 0, true
				return first + 1, 0, true
			}
		}
	}
	// 3. 单条超高块占满视口上半区（无 nextEl 进入上半区）：锁定视口顶下定距偏移，
	//    保证 keepHeld 与 noteHeld 读取一致的固定 y，避免比例偏移滞后一帧产生单向累积漂移。
	if firstEl.Valid() {
		if r := firstEl.Bounds(); r.H > 0 && firstVisBelow > 28 {
			above := lr.Y - r.Y
			y := min(max(float32(0), above+4), max(float32(0), r.H-1))
			a.heldEl, a.heldFixedY, a.heldValid = firstEl, y, true
			return first, y, true
		}
	}
	return 0, 0, false
}
