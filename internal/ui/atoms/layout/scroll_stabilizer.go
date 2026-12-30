// scroll_stabilizer.go 让滑块位移只跟随用户的滚动：内容变长、行高量准引起的变化分多帧平滑补上，不在一帧里跳过去。
package layout

import (
	"math"
	"time"
)

const (
	scrollbarIntentWindow    = 240 * time.Millisecond
	scrollbarMaxShrinkStep   = float32(3.5) // 每帧
	scrollbarMaxGrowStep     = float32(5)
	scrollbarEdgeSnapEpsilon = float32(0.5)
	scrollbarEaseTime        = 0.09  // 秒；内容变化后滑块追上真实位置的时间常数
	scrollbarEaseSpeed       = 480.0 // 每秒最多补这么多，差距很大时也不会窜
	scrollbarSettled         = float32(0.25)
)

// scrollbarStabilizer 记录滑块显示到了哪里：滚动时按剩余路程比例推进，方向始终与滚动一致；
// 触顶归 0、触底贴底、调头与松开拖拽都从当前位置接着走。
type scrollbarStabilizer struct {
	initialized bool
	trackH      float32
	dispTop     float32
	dispH       float32
	lastY       float32
	lastMaxY    float32
	lastAt      time.Time
	intentDir   int
	intentAt    time.Time
	easing      bool // 显示位置与真实位置还有差距，需要继续出帧
}

// scrollSampleInput 是一次滑块计算的输入。
type scrollSampleInput struct {
	now                          time.Time
	viewH, topInset, bottomInset float32
	scrollY, maxY, overscroll    float32
	snap                         bool // 滑块此刻看不见或减少动态效果：直接到位
	extDir                       int
	extAt                        time.Time
}

func (s *scrollbarStabilizer) noteIntent(dir int, now time.Time) {
	if dir != 0 {
		s.intentDir, s.intentAt = dir, now
	}
}

func (s *scrollbarStabilizer) syncFromDrag(top, h, trackH, scrollY, maxY float32) {
	s.initialized = trackH > overlayBarMinSquish+4 && maxY > 1
	s.trackH, s.dispTop, s.dispH = trackH, top, h
	s.lastY, s.lastMaxY, s.intentDir, s.easing = scrollY, maxY, 0, false
}

func (s *scrollbarStabilizer) activeDir(in scrollSampleInput) int {
	if in.extDir != 0 && !in.extAt.IsZero() && in.now.Sub(in.extAt) <= scrollbarIntentWindow {
		return in.extDir
	}
	if s.intentDir != 0 && !s.intentAt.IsZero() && in.now.Sub(s.intentAt) <= scrollbarIntentWindow {
		return s.intentDir
	}
	dY, dMaxY := in.scrollY-s.lastY, in.maxY-s.lastMaxY
	if abs32(dMaxY) <= 1 {
		if dY < -0.5 {
			return -1
		}
		if dY > 0.5 {
			return 1
		}
		return 0
	}
	if dDist := dMaxY - dY; dMaxY > 1 && dY > 0.5 && dDist <= 0.5 {
		return 1
	}
	return 0
}

// scrolled 估出这一帧里用户真正滚动了多少。上方行高变化只影响到顶部的距离，下方内容增长只影响到底部的距离，
// 两种算法里较小的正值不含内容变化；少算的部分随后平滑补上。
func (s *scrollbarStabilizer) scrolled(dir int, scrollY, maxY float32) float32 {
	byTop := (scrollY - s.lastY) * float32(dir)
	byBottom := ((s.lastMaxY - s.lastY) - (maxY - scrollY)) * float32(dir)
	switch {
	case abs32(byTop) < 0.01 || abs32(byBottom) < 0.01:
		return 0 // 离某一端的距离没变，说明变的只是内容
	case byTop < 0 || byBottom < 0:
		return max(0, byTop, byBottom)
	}
	return min(byTop, byBottom)
}

func (s *scrollbarStabilizer) show(in scrollSampleInput, top, h, trackH float32, easing bool) overlayBarMetrics {
	s.trackH, s.dispTop, s.dispH, s.easing = trackH, top, h, easing
	s.lastY, s.lastMaxY, s.lastAt = in.scrollY, in.maxY, in.now
	return buildOverlayBarMetrics(in.viewH, trackH, top, h, max(float32(0), trackH-h))
}

func (s *scrollbarStabilizer) resolve(in scrollSampleInput) overlayBarMetrics {
	raw := computeOverlayBarMetrics(in.viewH, in.topInset, in.bottomInset, in.scrollY, in.maxY, in.overscroll)
	if raw.trackH <= overlayBarMinSquish+4 || in.maxY <= 1 {
		s.initialized, s.easing = false, false
		return raw
	}
	if abs32(in.overscroll) >= 0.5 {
		s.lastY, s.lastMaxY, s.lastAt = in.scrollY, in.maxY, in.now
		return raw
	}
	dir := s.activeDir(in)
	if !s.initialized || abs32(raw.trackH-s.trackH) > 1 || in.snap && dir == 0 {
		s.initialized = true
		s.show(in, raw.thumbTop, raw.thumbH, raw.trackH, false)
		return raw
	}
	elapsed := min(0.032, max(0, in.now.Sub(s.lastAt).Seconds()))
	k := float32(1 - math.Exp(-elapsed/scrollbarEaseTime))
	nextH := s.easeHeight(raw, k, in.snap)
	travel := max(float32(0), raw.trackH-nextH)
	settledH := abs32(nextH-raw.thumbH) < scrollbarSettled
	switch {
	case in.scrollY <= scrollbarEdgeSnapEpsilon:
		return s.show(in, 0, nextH, raw.trackH, !settledH)
	case in.maxY-in.scrollY <= scrollbarEdgeSnapEpsilon:
		return s.show(in, travel, nextH, raw.trackH, !settledH)
	}
	top := s.dispTop
	if dir != 0 {
		top = s.follow(dir, in, travel)
	}
	// 补上与真实位置的差距；滚动中只朝滚动方向补，滑块不会反着走。
	if gap := min(raw.thumbTop, travel) - top; dir == 0 || gap*float32(dir) > 0 {
		if abs32(gap) < scrollbarSettled {
			top += gap
		} else {
			pace := float32(scrollbarEaseSpeed * elapsed)
			top += max(-pace, min(pace, gap*k))
		}
	}
	top = min(travel, max(0, top))
	return s.show(in, top, nextH, raw.trackH, !settledH || abs32(raw.thumbTop-top) >= scrollbarSettled)
}

// follow 按用户滚动量推进滑块：剩余路程走完时正好触顶或触底。
func (s *scrollbarStabilizer) follow(dir int, in scrollSampleInput, travel float32) float32 {
	step := s.scrolled(dir, in.scrollY, in.maxY)
	if step <= 0 {
		return s.dispTop
	}
	if dir < 0 {
		return s.dispTop - s.dispTop*(step/(in.scrollY+step))
	}
	rest := max(float32(0), travel-s.dispTop)
	return s.dispTop + rest*(step/(in.maxY-in.scrollY+step))
}

func (s *scrollbarStabilizer) easeHeight(raw overlayBarMetrics, k float32, snap bool) float32 {
	d := raw.thumbH - s.dispH
	if snap || abs32(d) < scrollbarSettled {
		return raw.thumbH
	}
	step := max(-scrollbarMaxShrinkStep, min(scrollbarMaxGrowStep, d*k))
	return min(raw.trackH, max(overlayBarMinThumb, s.dispH+step))
}
