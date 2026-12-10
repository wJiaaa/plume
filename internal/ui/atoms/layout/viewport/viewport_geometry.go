// Package viewport 提供不等高有序行的虚拟列表几何纯函数（仅依赖 Go 标准库，零 UI 状态与副作用）。
//
// viewport_geometry.go 定义核心入口 VisibleRange、ScrollOffsetForRow 与 ClampScrollY，
// 供虚拟列表按行纵坐标区间计算可见下标范围与单行滚入视口的目标偏移。
package viewport

// ClampScrollY 将纵向滚动偏移 scrollY 钳制在 [0, max(0, contentH-viewH)] 内。
//
// 所有距离均使用同一布局单位，负值的 contentH 或 viewH 按 0 处理。
// 本函数为纯几何计算，不持有任何 UI 状态，也不直接触发滚动副作用。
func ClampScrollY(scrollY, contentH, viewH float32) float32 {
	maxScroll := max(float32(0), max(float32(0), contentH)-max(float32(0), viewH))
	return min(maxScroll, max(float32(0), scrollY))
}

// VisibleRange 返回与扩展视口 [max(0, scrollY-overscan), scrollY+viewH+overscan) 相交的行下标区间 [start, end)。
//
// 调用方须保证 0..count-1 行按纵向位置有序且距离使用同一布局单位；下沿等于视口起点的行和
// 上沿等于视口终点的行均排除。当 count <= 0、bounds == nil、扩展视口为空或无相交行时返回 0, 0；
// 负值的 viewH 或 overscan 按 0 处理。
//
// 查找通过两次二分定位按下标读取已有行上下沿，访问次数为 O(log n) 且不复制切片，
// 不持有任何 UI 状态，也不触发滚动副作用；最小视口高度与行身份等业务规则由调用方负责。
func VisibleRange(
	count int,
	bounds func(i int) (top, bottom float32),
	scrollY, viewH, overscan float32,
) (start, end int) {
	if count <= 0 || bounds == nil {
		return 0, 0
	}
	safeViewH := max(float32(0), viewH)
	safeOverscan := max(float32(0), overscan)
	minY := max(float32(0), scrollY-safeOverscan)
	maxY := scrollY + safeViewH + safeOverscan
	if maxY <= minY {
		return 0, 0
	}

	lo, hi := 0, count
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		_, bottom := bounds(mid)
		if bottom > minY {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	start = lo
	if start >= count {
		return 0, 0
	}

	lo, hi = start, count
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		top, _ := bounds(mid)
		if top >= maxY {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	end = lo
	if start >= end {
		return 0, 0
	}
	return start, end
}

// ScrollOffsetForRow 计算将目标行 [rowTop, rowBottom) 滚入视口后的目标纵向滚动偏移。
//
// 所有距离均使用同一布局单位，负值的 viewH 或 contentH 按 0 处理，返回值始终钳制在
// [0, max(0, contentH-viewH)] 内：
//   - 先将当前 scrollY 钳制至合法滚动范围，若目标行已完全落入当前视口则保持该偏移不变；
//   - 若目标行上沿 rowTop 位于视口上沿之上，则优先将视口上沿对齐 rowTop（当目标行高于视口
//     且同时超出上下沿时，仍遵循上沿优先）；
//   - 否则若目标行下沿 rowBottom 超出视口下沿，则将视口下沿对齐 rowBottom。
//
// 本函数为纯几何计算，不持有任何 UI 状态，也不直接调用 ScrollTo 等滚动副作用。
func ScrollOffsetForRow(rowTop, rowBottom, scrollY, viewH, contentH float32) float32 {
	safeViewH := max(float32(0), viewH)
	safeContentH := max(float32(0), contentH)
	y := ClampScrollY(scrollY, safeContentH, safeViewH)
	if rowTop < y {
		y = rowTop
	} else if rowBottom > y+safeViewH {
		y = rowBottom - safeViewH
	}
	return ClampScrollY(y, safeContentH, safeViewH)
}
