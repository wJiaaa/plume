// effort_footer_layout.go 计算推理强度点阵滑杆下方刻度的三级响应式无碰撞排布：
// 空间充裕时全量对齐，仅个别长词超宽时局部槽宽省略并在聚焦时完整展开，整体过密时自动降级为稀疏关键刻度。
package overlay

import (
	"math"
	"sort"

	s "github.com/egoist/mygo/style"
)

const (
	effortLabelMinGap    float32 = 4
	effortLabelMinBtnW   float32 = 20
	effortLabelPadX      float32 = 4
	effortLabelMinTruncW float32 = 36
)

type effortLabelTier uint8

const (
	effortTierFull effortLabelTier = iota
	effortTierEllipsis
	effortTierSparse
)

type effortLabelSlot struct {
	visible   bool
	left      float32
	width     float32
	justify   s.Alignment
	truncated bool
}

type effortLabelLayout struct {
	tier  effortLabelTier
	slots []effortLabelSlot
}

type effortNaturalSlot struct {
	cx        float32
	left      float32
	width     float32
	right     float32
	justify   s.Alignment
	truncated bool
}

func sameEffortLabelLayout(a, b effortLabelLayout) bool {
	if a.tier != b.tier || len(a.slots) != len(b.slots) {
		return false
	}
	for i := range a.slots {
		sa, sb := a.slots[i], b.slots[i]
		if sa.visible != sb.visible || sa.justify != sb.justify || sa.truncated != sb.truncated {
			return false
		}
		if math.Abs(float64(sa.left-sb.left)) >= 0.25 || math.Abs(float64(sa.width-sb.width)) >= 0.25 {
			return false
		}
	}
	return true
}

func effortStopTickX(idx, maxIdx int, totalW float32) float32 {
	if maxIdx <= 0 {
		return totalW / 2
	}
	return effortSliderInsetX + (totalW-effortSliderInsetX*2)*float32(idx)/float32(maxIdx)
}

func buildNaturalEffortSlots(textWidths []float32, totalW float32) []effortNaturalSlot {
	n := len(textWidths)
	maxIdx := n - 1
	out := make([]effortNaturalSlot, n)
	for i, tw := range textWidths {
		rawW := max(tw+effortLabelPadX, effortLabelMinBtnW)
		btnW := min(totalW, rawW)
		cx := effortStopTickX(i, maxIdx, totalW)
		left := max(float32(0), min(totalW-btnW, cx-btnW/2))
		justify := s.Center
		switch {
		case left <= 0.5 && cx < btnW/2:
			justify = s.Start
		case left+btnW >= totalW-0.5 && cx > totalW-btnW/2:
			justify = s.End
		}
		out[i] = effortNaturalSlot{
			cx:        cx,
			left:      left,
			width:     btnW,
			right:     left + btnW,
			justify:   justify,
			truncated: btnW < rawW-0.5,
		}
	}
	return out
}

func naturalToEffortSlots(natural []effortNaturalSlot) []effortLabelSlot {
	out := make([]effortLabelSlot, len(natural))
	for i, it := range natural {
		out[i] = effortLabelSlot{
			visible:   true,
			left:      it.left,
			width:     it.width,
			justify:   it.justify,
			truncated: it.truncated,
		}
	}
	return out
}

func hasNaturalSlotCollision(natural []effortNaturalSlot) bool {
	for i := 0; i < len(natural)-1; i++ {
		if natural[i].right+effortLabelMinGap > natural[i+1].left {
			return true
		}
	}
	return false
}

func hasVisibleSlotCollision(slots []effortLabelSlot) bool {
	prevRight := float32(-1e9)
	hasPrev := false
	for _, sl := range slots {
		if !sl.visible {
			continue
		}
		if hasPrev && prevRight+effortLabelMinGap > sl.left+0.05 {
			return true
		}
		prevRight = sl.left + sl.width
		hasPrev = true
	}
	return false
}

func effortEdgeJustify(idx, maxIdx int) s.Alignment {
	switch {
	case idx == 0:
		return s.Start
	case idx == maxIdx:
		return s.End
	default:
		return s.Center
	}
}

func tryEffortEllipsisLayout(natural []effortNaturalSlot, totalW float32, focusIdx int) ([]effortLabelSlot, bool) {
	n := len(natural)
	maxIdx := n - 1
	if maxIdx <= 1 {
		return nil, false
	}
	pitch := max(float32(1), totalW-effortSliderInsetX*2) / float32(maxIdx)
	outliers := make([]bool, n)
	outlierCount := 0
	for i := range natural {
		hitLeft := i > 0 && natural[i-1].right+effortLabelMinGap > natural[i].left
		hitRight := i < maxIdx && natural[i].right+effortLabelMinGap > natural[i+1].left
		if (hitLeft || hitRight) && natural[i].width > pitch*0.92 {
			outliers[i] = true
			outlierCount++
		}
	}
	if outlierCount == 0 || outlierCount > 2 || outlierCount >= n-1 {
		return nil, false
	}

	// 若非异常的常规刻度之间也存在碰撞，说明整体空间已过密，直接回退至稀疏模式避免全行碎截断。
	prevNonOut := -1
	for i := range natural {
		if outliers[i] {
			continue
		}
		if prevNonOut >= 0 && natural[prevNonOut].right+effortLabelMinGap > natural[i].left {
			return nil, false
		}
		prevNonOut = i
	}

	slots := naturalToEffortSlots(natural)
	focusedIsOutlier := focusIdx >= 0 && focusIdx < n && outliers[focusIdx]
	for oi := range natural {
		if !outliers[oi] {
			continue
		}
		if focusedIsOutlier && oi == focusIdx {
			// 当前聚焦（悬停或选中）的是超长自定义档位时，让其完整展开并仅柔和让开紧邻碰撞项。
			for j := range slots {
				if j == oi || !slots[j].visible {
					continue
				}
				sep := slots[j].left - (slots[oi].left + slots[oi].width)
				if j < oi {
					sep = slots[oi].left - (slots[j].left + slots[j].width)
				}
				if sep < effortLabelMinGap {
					slots[j].visible = false
				}
			}
			continue
		}

		lo := float32(0)
		hi := totalW
		if oi > 0 {
			if outliers[oi-1] {
				lo = (natural[oi-1].cx+natural[oi].cx)/2 + effortLabelMinGap/2
			} else {
				lo = natural[oi-1].right + effortLabelMinGap
			}
		}
		if oi < maxIdx {
			if outliers[oi+1] {
				hi = (natural[oi].cx+natural[oi+1].cx)/2 - effortLabelMinGap/2
			} else {
				hi = natural[oi+1].left - effortLabelMinGap
			}
		}
		avail := hi - lo
		if avail < effortLabelMinTruncW {
			return nil, false
		}
		wClamped := min(natural[oi].width, avail)
		var left float32
		switch {
		case oi == 0:
			left = lo
		case oi == maxIdx:
			left = hi - wClamped
		default:
			left = max(lo, min(hi-wClamped, natural[oi].cx-wClamped/2))
		}
		slots[oi].left = left
		slots[oi].width = wClamped
		slots[oi].truncated = natural[oi].truncated || wClamped < natural[oi].width-0.5
		slots[oi].justify = effortEdgeJustify(oi, maxIdx)
	}
	if hasVisibleSlotCollision(slots) {
		return nil, false
	}
	return slots, true
}

func buildSparseEffortLayout(natural []effortNaturalSlot, focusIdx int) []effortLabelSlot {
	n := len(natural)
	maxIdx := n - 1
	placed := make([]bool, n)

	canPlace := func(idx int) bool {
		if idx < 0 || idx >= n || placed[idx] {
			return false
		}
		cand := natural[idx]
		for j, ok := range placed {
			if !ok {
				continue
			}
			other := natural[j]
			if cand.right+effortLabelMinGap > other.left && other.right+effortLabelMinGap > cand.left {
				return false
			}
		}
		return true
	}

	safeFocus := min(max(0, focusIdx), maxIdx)
	placed[safeFocus] = true
	if canPlace(0) {
		placed[0] = true
	}
	if canPlace(maxIdx) {
		placed[maxIdx] = true
	}

	type indexSpan struct {
		left  int
		right int
	}
	for {
		var placedIndices []int
		for i, ok := range placed {
			if ok {
				placedIndices = append(placedIndices, i)
			}
		}
		var spans []indexSpan
		for k := 0; k < len(placedIndices)-1; k++ {
			a, b := placedIndices[k], placedIndices[k+1]
			if b-a > 1 {
				spans = append(spans, indexSpan{left: a, right: b})
			}
		}
		sort.Slice(spans, func(i, j int) bool {
			return (spans[i].right - spans[i].left) > (spans[j].right - spans[j].left)
		})
		progressed := false
		for _, sp := range spans {
			mid := (sp.left + sp.right) / 2
			if canPlace(mid) {
				placed[mid] = true
				progressed = true
				continue
			}
			for delta := 1; delta < sp.right-sp.left; delta++ {
				if rightCand := mid + delta; rightCand < sp.right && canPlace(rightCand) {
					placed[rightCand] = true
					progressed = true
					break
				}
				if leftCand := mid - delta; leftCand > sp.left && canPlace(leftCand) {
					placed[leftCand] = true
					progressed = true
					break
				}
			}
		}
		if !progressed {
			break
		}
	}

	slots := naturalToEffortSlots(natural)
	for i := range slots {
		slots[i].visible = placed[i]
	}
	return slots
}

// computeEffortStopLabelLayout 根据实时文本宽度、容器净宽与当前焦点档位计算无碰撞刻度布局。
func computeEffortStopLabelLayout(textWidths []float32, totalW float32, focusIdx int) effortLabelLayout {
	if len(textWidths) == 0 {
		return effortLabelLayout{}
	}
	safeW := max(totalW, effortLabelMinBtnW)
	natural := buildNaturalEffortSlots(textWidths, safeW)
	if !hasNaturalSlotCollision(natural) {
		return effortLabelLayout{
			tier:  effortTierFull,
			slots: naturalToEffortSlots(natural),
		}
	}
	if slots, ok := tryEffortEllipsisLayout(natural, safeW, focusIdx); ok {
		return effortLabelLayout{
			tier:  effortTierEllipsis,
			slots: slots,
		}
	}
	return effortLabelLayout{
		tier:  effortTierSparse,
		slots: buildSparseEffortLayout(natural, focusIdx),
	}
}
