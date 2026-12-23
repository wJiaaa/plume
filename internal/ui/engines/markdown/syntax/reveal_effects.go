// reveal_effects.go 实现 5 种流式入场效果（Soft edge / Decode / Pixel trail / Blur in / Rise）的步进与逐字节样式采样。
package syntax

import (
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
)

// StreamSpanEffect 描述某源字节位置在当前帧应呈现的流式样式。
type StreamSpanEffect struct {
	Settled     bool
	Color       style.Color
	Alpha       float32
	Transparent bool
	BlurPx      float32
	OffsetY     float32
	ShadowAlpha float32
}

type markEffectCache struct {
	at           int
	settled      bool
	e            float32
	alphaRounded float32
	blurScale    float32
	dyScale      float32
	textA        float32
	shadowA      float32
}

// FrontRunes 返回当前前沿浮点字符游标，供 Soft edge / Decode / Pixel trail 计算距前沿字符距离。
func (rs *RevealState) FrontRunes() float64 {
	return rs.frontRunes
}

// RuneIndexAt 将源码字节偏移映射为当前可见源文本中的 rune 序号（二分查找 O(log N)）。
func (rs *RevealState) RuneIndexAt(srcByte int) int {
	rs.ensureRuneOffsets()
	offs := rs.runeOffsets
	if len(offs) == 0 || srcByte <= 0 {
		return 0
	}
	lo, hi := 0, len(offs)
	for lo < hi {
		m := (lo + hi) / 2
		if offs[m] <= srcByte {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo <= 0 {
		return 0
	}
	return lo - 1
}

// BirthAt 返回源字节偏移 srcByte 首次露出时的时间戳；已落定或未记录时返回零值。
func (rs *RevealState) BirthAt(srcByte int) time.Time {
	if len(rs.Marks) == 0 || srcByte < rs.Marks[0].At {
		return time.Time{}
	}
	lo, hi := 0, len(rs.Marks)
	for lo < hi {
		m := (lo + hi) / 2
		if rs.Marks[m].At <= srcByte {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return rs.Marks[lo-1].T
}

// HasMarkInRange 报告源码区间 [start, end) 内是否存在尚未过期的流式淡入或粒子标记。
func (rs *RevealState) HasMarkInRange(start, end int) bool {
	return len(rs.Marks) > 0 && end > rs.Marks[0].At && end > start
}

// SettledBefore 返回已保证完全落定的最大源字节边界（该偏移之前无需逐字采样流式效果或淡入）。
func (rs *RevealState) SettledBefore(reduceMotion bool, r *Reveal) int {
	if r == nil {
		r = &DefaultReveal
	}
	if r.StreamEffect == nil {
		if len(rs.Marks) == 0 {
			return len(rs.src)
		}
		return rs.Marks[0].At
	}
	cfg := r.StreamEffect().Normalized()
	if reduceMotion {
		if len(rs.Marks) == 0 {
			return len(rs.src)
		}
		return rs.Marks[0].At
	}
	switch cfg.Effect {
	case StreamEffectBlurIn, StreamEffectRise:
		if len(rs.Marks) == 0 {
			return len(rs.src)
		}
		return rs.Marks[0].At
	case StreamEffectSoftEdge:
		return rs.frontSettledBefore(2.4 * max(2.0, float64(cfg.SoftEdge.Edge)))
	case StreamEffectDecode:
		return rs.frontSettledBefore(float64(cfg.Decode.Tail))
	case StreamEffectPixelTrail:
		totalTail := float64(cfg.PixelTrail.Width + (cfg.PixelTrail.Width+1)/2)
		return rs.frontSettledBefore(totalTail)
	default:
		return len(rs.src)
	}
}

func (rs *RevealState) frontSettledBefore(tail float64) int {
	cutoffRune := int(math.Floor(rs.frontRunes-tail)) + 1
	if cutoffRune <= 0 {
		return rs.seededBytes
	}
	rs.ensureRuneOffsets()
	if cutoffRune >= len(rs.runeOffsets) {
		return len(rs.src)
	}
	return max(rs.seededBytes, rs.runeOffsets[cutoffRune])
}

func (rs *RevealState) ensureRuneOffsets() {
	if rs.runeOffsetSrc == rs.src && (len(rs.runeOffsets) > 0 || len(rs.src) == 0) {
		return
	}
	prevLen := len(rs.runeOffsetSrc)
	// 纯流式追加且前次末尾字符完整时，仅增量追加新后缀字节偏移，避免每帧 O(N) 重扫全文。
	if !rs.lastEdited && prevLen > 0 && len(rs.runeOffsets) > 0 && len(rs.src) > prevLen &&
		utf8.RuneStart(rs.src[prevLen]) &&
		utf8.FullRuneInString(rs.runeOffsetSrc[rs.runeOffsets[len(rs.runeOffsets)-1]:]) &&
		strings.HasPrefix(rs.src, rs.runeOffsetSrc) {
		for i := range rs.src[prevLen:] {
			rs.runeOffsets = append(rs.runeOffsets, prevLen+i)
		}
		rs.runeOffsetSrc = rs.src
		return
	}
	rs.runeOffsetSrc = rs.src
	rs.runeOffsets = rs.runeOffsets[:0]
	for i := range rs.src {
		rs.runeOffsets = append(rs.runeOffsets, i)
	}
}

func (rs *RevealState) byteOffsetAtRune(runeIdx int) int {
	if runeIdx <= 0 {
		return 0
	}
	rs.ensureRuneOffsets()
	if runeIdx >= len(rs.runeOffsets) {
		return len(rs.src)
	}
	return rs.runeOffsets[runeIdx]
}

func (rs *RevealState) stepStreamEffect(src string, streaming bool, now time.Time, reduceMotion bool, r *Reveal) (int, bool) {
	cfg := r.StreamEffect().Normalized()
	rs.Last = now
	if reduceMotion {
		if len(src) > rs.shown {
			if !r.CompleteTail {
				rs.Marks = append(rs.Marks, RevealMark{At: rs.shown, T: now})
				rs.visibleShown = len(src)
			}
			rs.shown = len(src)
		}
		total := float64(rs.runeCount(src))
		rs.frontRunes = total + cfg.FrontTailRunes()
		rs.pacer.FrontRunes = rs.frontRunes
		rs.pacerMore = false
		if !streaming {
			rs.revealing = false
		}
		return rs.shown, false
	}

	totalRunes := rs.runeCount(src)
	if totalRunes > rs.pacer.LastTotalRunes {
		prevRunes := rs.pacer.LastTotalRunes
		if prevRunes > 0 && rs.pacer.FrontRunes > float64(prevRunes) {
			// 此前因停顿已滑过清尾的前文锁入不可逆高水位，防止恢复吐字时旧字闪回半透明或乱码替身。
			if prevBytes := rs.byteOffsetAtRune(prevRunes); prevBytes > rs.seededBytes {
				rs.seededBytes = prevBytes
			}
			rs.pacer.FrontRunes = float64(prevRunes)
		}
		rs.pacer.LastTotalRunes = totalRunes
		rs.pacer.LastGrowthAt = now
	} else if rs.pacer.LastGrowthAt.IsZero() && totalRunes > 0 {
		rs.pacer.LastTotalRunes = totalRunes
		rs.pacer.LastGrowthAt = now
	}

	var front float64
	var pacerMore bool
	if r.Direct {
		if rs.pacer.FrontRunes < float64(totalRunes) {
			rs.pacer.FrontRunes = float64(totalRunes)
		}
		front, pacerMore = rs.pacer.AdvanceWithRush(now, totalRunes, streaming, cfg, r.Rush)
	} else {
		front, pacerMore = rs.pacer.AdvanceWithRush(now, totalRunes, streaming, cfg, r.Rush)
	}
	rs.frontRunes = front
	rs.pacerMore = pacerMore

	var next int
	if r.Direct {
		next = len(src)
	} else {
		budgetBytes := rs.byteOffsetAtRune(int(math.Floor(front)))
		next = StreamUnitBoundary(src, rs.shown, budgetBytes, cfg.ActiveUnit(), streaming)
		if !streaming && front >= float64(totalRunes) {
			next = len(src)
		}
	}
	if next > rs.shown {
		if !r.CompleteTail {
			rs.Marks = append(rs.Marks, RevealMark{At: rs.shown, T: now})
			rs.visibleShown = next
		}
		rs.shown = next
	}
	more := pacerMore || rs.shown < len(src)
	if !streaming && !more && (!r.CompleteTail || rs.visibleShown >= len(src)) {
		rs.revealing = false
		if r.Rush > 0 && rs.EndAt.IsZero() && len(rs.Marks) > 0 {
			rs.EndAt = now
		}
	}
	return rs.shown, more
}

// StreamEffectAt 返回供段落 span 构建器使用的逐字节效果计算器；无活跃流式效果时返回 nil。
func (rs *RevealState) StreamEffectAt(now time.Time, reduceMotion bool, darkMix float32, r *Reveal) func(src int, base style.Color, fontSize float32) StreamSpanEffect {
	if r == nil || r.StreamEffect == nil {
		return nil
	}
	cfg := r.StreamEffect().Normalized()
	markTTL := streamEffectMarkTTL(cfg, reduceMotion)
	if markTTL <= 0 {
		rs.Marks = rs.Marks[:0]
	} else if len(rs.Marks) > 0 {
		k := 0
		for k < len(rs.Marks) && !now.Before(markDoneAt(rs.Marks[k].T, markTTL, rs.EndAt, r.Rush)) {
			k++
		}
		rs.Marks = append(rs.Marks[:0], rs.Marks[k:]...)
	}

	if reduceMotion {
		return rs.reducedMotionEffectFn(now, markTTL, r.Rush)
	}
	switch cfg.Effect {
	case StreamEffectSoftEdge:
		return rs.softEdgeEffectFn(cfg.SoftEdge, darkMix)
	case StreamEffectDecode:
		return rs.frontTransparentEffectFn(float64(cfg.Decode.Tail), false)
	case StreamEffectPixelTrail:
		totalTail := float64(cfg.PixelTrail.Width + (cfg.PixelTrail.Width+1)/2)
		return rs.frontTransparentEffectFn(totalTail, true)
	case StreamEffectBlurIn:
		return rs.blurInEffectFn(now, cfg.BlurIn, r.Rush)
	case StreamEffectRise:
		return rs.riseEffectFn(now, cfg.Rise, r.Rush)
	default:
		return nil
	}
}

func streamEffectMarkTTL(cfg StreamTextConfig, reduceMotion bool) time.Duration {
	if reduceMotion {
		return 150 * time.Millisecond
	}
	switch cfg.Effect {
	case StreamEffectBlurIn:
		return time.Duration(cfg.BlurIn.Duration) * time.Millisecond
	case StreamEffectRise:
		return time.Duration(cfg.Rise.Duration) * time.Millisecond
	case StreamEffectPixelTrail:
		return 300 * time.Millisecond
	default:
		return 0
	}
}

func (rs *RevealState) markProgress(now, birth time.Time, ttl, rush time.Duration) float64 {
	done := markDoneAt(birth, ttl, rs.EndAt, rush)
	if !now.Before(done) {
		return 1
	}
	span := float64(done.Sub(birth))
	if span <= 0 {
		return 1
	}
	return min(1.0, max(0.0, float64(now.Sub(birth))/span))
}

func (rs *RevealState) lookupMarkEffect(src int) (markEffectCache, bool) {
	cache := rs.markCache
	if len(cache) == 0 || src < cache[0].at {
		return markEffectCache{}, false
	}
	lo, hi := 0, len(cache)
	for lo < hi {
		m := (lo + hi) / 2
		if cache[m].at <= src {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return cache[lo-1], true
}

func (rs *RevealState) reducedMotionEffectFn(now time.Time, ttl, rush time.Duration) func(int, style.Color, float32) StreamSpanEffect {
	if len(rs.Marks) == 0 {
		return nil
	}
	rs.markCache = rs.markCache[:0]
	for _, mk := range rs.Marks {
		p := rs.markProgress(now, mk.T, ttl, rush)
		if p >= 1 {
			rs.markCache = append(rs.markCache, markEffectCache{at: mk.At, settled: true})
			continue
		}
		rs.markCache = append(rs.markCache, markEffectCache{
			at:           mk.At,
			alphaRounded: float32(math.Round(p*100) / 100),
		})
	}
	return func(src int, _ style.Color, _ float32) StreamSpanEffect {
		me, ok := rs.lookupMarkEffect(src)
		if !ok || me.settled {
			return StreamSpanEffect{Settled: true, Alpha: 1}
		}
		return StreamSpanEffect{Alpha: me.alphaRounded}
	}
}

func (rs *RevealState) softEdgeEffectFn(params SoftEdgeParams, darkMix float32) func(int, style.Color, float32) StreamSpanEffect {
	if !rs.revealing && !rs.pacerMore {
		return nil
	}
	front := rs.frontRunes
	tailLimit := 2.4 * max(2.0, float64(params.Edge))
	if front >= float64(rs.runeCount(rs.src))+tailLimit {
		return nil
	}
	return func(src int, base style.Color, _ float32) StreamSpanEffect {
		if src < rs.seededBytes {
			return StreamSpanEffect{Settled: true, Alpha: 1}
		}
		dist := front - float64(rs.RuneIndexAt(src))
		if dist >= tailLimit {
			return StreamSpanEffect{Settled: true, Alpha: 1}
		}
		col, alpha := SoftEdgeColor(base, dist, darkMix, params)
		return StreamSpanEffect{Color: col, Alpha: alpha}
	}
}

func (rs *RevealState) frontTransparentEffectFn(tail float64, keepForMarks bool) func(int, style.Color, float32) StreamSpanEffect {
	if !rs.revealing && !rs.pacerMore && len(rs.Marks) == 0 {
		return nil
	}
	front := rs.frontRunes
	if front >= float64(rs.runeCount(rs.src))+tail && (!keepForMarks || len(rs.Marks) == 0) {
		return nil
	}
	return func(src int, _ style.Color, _ float32) StreamSpanEffect {
		if src < rs.seededBytes {
			return StreamSpanEffect{Settled: true, Alpha: 1}
		}
		dist := front - float64(rs.RuneIndexAt(src))
		if dist >= tail {
			return StreamSpanEffect{Settled: true, Alpha: 1}
		}
		return StreamSpanEffect{Transparent: true, Alpha: 0}
	}
}

func (rs *RevealState) blurInEffectFn(now time.Time, params BlurInParams, rush time.Duration) func(int, style.Color, float32) StreamSpanEffect {
	if len(rs.Marks) == 0 {
		return nil
	}
	ttl := time.Duration(params.Duration) * time.Millisecond
	maxScale := float32(params.Blur / 16.0)
	// 每帧仅按活跃 RevealMark 预计算一次缓出与模糊系数，避免段落逐字重复执行 Newton 迭代与 time.Add。
	rs.markCache = rs.markCache[:0]
	for _, mk := range rs.Marks {
		p := rs.markProgress(now, mk.T, ttl, rush)
		if p >= 1 {
			rs.markCache = append(rs.markCache, markEffectCache{at: mk.At, settled: true})
			continue
		}
		e := StreamEaseOut(p)
		blurP := min(1.0, p/0.6)
		rs.markCache = append(rs.markCache, markEffectCache{
			at:           mk.At,
			e:            float32(e),
			alphaRounded: float32(math.Round(e*100) / 100),
			blurScale:    float32((params.Blur / 16.0) * (1.0 - StreamEaseOut(blurP))),
		})
	}
	return func(src int, _ style.Color, fontSize float32) StreamSpanEffect {
		me, ok := rs.lookupMarkEffect(src)
		if !ok || me.settled {
			return StreamSpanEffect{Settled: true, Alpha: 1}
		}
		blurPx := me.blurScale * fontSize
		if blurPx <= 0.08 {
			return StreamSpanEffect{Alpha: me.alphaRounded}
		}
		maxPx := max(float32(0.5), maxScale*fontSize)
		ratio := min(float32(1), blurPx/maxPx)
		return StreamSpanEffect{
			Alpha:       max(float32(0.01), me.e*(1-ratio*0.85)),
			BlurPx:      blurPx,
			ShadowAlpha: me.e * ratio,
		}
	}
}

func (rs *RevealState) riseEffectFn(now time.Time, params RiseParams, rush time.Duration) func(int, style.Color, float32) StreamSpanEffect {
	if len(rs.Marks) == 0 {
		return nil
	}
	ttl := time.Duration(params.Duration) * time.Millisecond
	distParam := params.Distance
	rs.markCache = rs.markCache[:0]
	for _, mk := range rs.Marks {
		p := rs.markProgress(now, mk.T, ttl, rush)
		if p >= 1 {
			rs.markCache = append(rs.markCache, markEffectCache{at: mk.At, settled: true})
			continue
		}
		e := StreamEaseOut(p)
		blurP := min(1.0, p/0.65)
		var textA, shA float32
		if p > 0.85 {
			blend := float32((p - 0.85) / 0.15)
			textA = max(float32(0.01), float32(e)*blend)
			shA = float32(e) * (1 - blend)
		} else {
			textA = 0.01
			shA = float32(e)
		}
		rs.markCache = append(rs.markCache, markEffectCache{
			at:           mk.At,
			e:            float32(e),
			alphaRounded: float32(math.Round(e*100) / 100),
			blurScale:    float32((1.0 / 16.0) * (1.0 - StreamEaseOut(blurP))),
			dyScale:      float32((distParam / 16.0) * (1.0 - e)),
			textA:        textA,
			shadowA:      shA,
		})
	}
	return func(src int, _ style.Color, fontSize float32) StreamSpanEffect {
		me, ok := rs.lookupMarkEffect(src)
		if !ok || me.settled {
			return StreamSpanEffect{Settled: true, Alpha: 1}
		}
		dy := me.dyScale * fontSize
		blurPx := me.blurScale * fontSize
		if dy <= 0.05 && blurPx <= 0.05 {
			return StreamSpanEffect{Alpha: me.alphaRounded}
		}
		return StreamSpanEffect{
			Alpha:       me.textA,
			BlurPx:      blurPx,
			OffsetY:     dy,
			ShadowAlpha: me.shadowA,
		}
	}
}
