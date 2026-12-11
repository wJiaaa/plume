// delta_index.go 实现二进制差分所需的锚点哈希索引构建、最长前缀匹配检索与 BSDiff 双向模糊扩展算法。
package ota

import "encoding/binary"

const (
	anchorWindow    = 8
	maxMatchLen     = 64 << 10
	maxHashChain    = 12
	maxHashTablePow = 24 // 16M slots (64 MiB int32)
)

type anchorIndex struct {
	stride int
	mask   uint64
	head   []int32
	prev   []int32
}

func buildAnchorIndex(oldData []byte) anchorIndex {
	n := len(oldData)
	stride := 1
	switch {
	case n > 128<<20:
		stride = 16
	case n > 32<<20:
		stride = 8
	case n > 8<<20:
		stride = 4
	case n > 1<<20:
		stride = 2
	}
	maxStart := n - anchorWindow
	anchorCount := maxStart/stride + 1

	tablePow := 10
	for (1<<tablePow) < anchorCount*2 && tablePow < maxHashTablePow {
		tablePow++
	}
	tableSize := 1 << tablePow
	mask := uint64(tableSize - 1)

	head := make([]int32, tableSize)
	for i := range head {
		head[i] = -1
	}
	prev := make([]int32, anchorCount)
	for i := 0; i < anchorCount; i++ {
		p := i * stride
		slot := hashAnchor8(oldData[p:p+anchorWindow]) & mask
		prev[i] = head[slot]
		head[slot] = int32(i)
	}
	return anchorIndex{
		stride: stride,
		mask:   mask,
		head:   head,
		prev:   prev,
	}
}

func (idx *anchorIndex) search(oldData, newData []byte, scan, lastOffset int) (bestLen, bestPos int) {
	if scan+anchorWindow > len(newData) {
		return 0, 0
	}
	rem := min(len(newData)-scan, maxMatchLen)
	target := newData[scan : scan+rem]

	// 优先探测上一匹配偏移处的顺延位置，命中长连续匹配时可避免哈希链遍历。
	if pred := scan + lastOffset; pred >= 0 && pred+anchorWindow <= len(oldData) {
		if binary.LittleEndian.Uint64(oldData[pred:]) == binary.LittleEndian.Uint64(target) {
			bestLen = matchPrefixLen(oldData[pred:], target)
			bestPos = pred
			if bestLen >= maxMatchLen {
				return bestLen, bestPos
			}
		}
	}

	key := binary.LittleEndian.Uint64(target)
	slot := mixHash64(key) & idx.mask
	cur := idx.head[slot]
	for steps := 0; cur >= 0 && steps < maxHashChain; steps++ {
		cand := int(cur) * idx.stride
		if binary.LittleEndian.Uint64(oldData[cand:]) == key {
			ml := matchPrefixLen(oldData[cand:], target)
			if ml > bestLen {
				bestLen = ml
				bestPos = cand
				if bestLen >= maxMatchLen {
					return bestLen, bestPos
				}
			}
		}
		cur = idx.prev[cur]
	}
	return bestLen, bestPos
}

func extendForward(oldData, newData []byte, lastPos, lastScan, scan int) int {
	lenF := 0
	score := 0
	best := 0
	for i := 0; lastScan+i < scan && lastPos+i < len(oldData); {
		if oldData[lastPos+i] == newData[lastScan+i] {
			score++
		}
		i++
		if score*2-i > best*2-lenF {
			best = score
			lenF = i
		}
	}
	return lenF
}

func extendBackward(oldData, newData []byte, pos, scan, lastScan int) int {
	lenB := 0
	score := 0
	best := 0
	for i := 1; scan >= lastScan+i && pos >= i; i++ {
		if oldData[pos-i] == newData[scan-i] {
			score++
		}
		if score*2-i > best*2-lenB {
			best = score
			lenB = i
		}
	}
	return lenB
}

func resolveOverlap(oldData, newData []byte, oldA, newA, oldB, newB, overlap int) int {
	score := 0
	best := 0
	lenS := 0
	for i := 0; i < overlap; i++ {
		if newData[newA+i] == oldData[oldA+i] {
			score++
		}
		if newData[newB+i] == oldData[oldB+i] {
			score--
		}
		if score > best {
			best = score
			lenS = i + 1
		}
	}
	return lenS
}

func matchPrefixLen(a, b []byte) int {
	n := min(len(a), len(b))
	i := 0
	for ; i+8 <= n; i += 8 {
		if binary.LittleEndian.Uint64(a[i:]) != binary.LittleEndian.Uint64(b[i:]) {
			break
		}
	}
	for ; i < n; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

func hashAnchor8(b []byte) uint64 {
	return mixHash64(binary.LittleEndian.Uint64(b))
}

func mixHash64(x uint64) uint64 {
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	x *= 0xc4ceb9fe1a85ec53
	x ^= x >> 33
	return x
}
