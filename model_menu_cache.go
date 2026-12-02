// model_menu_cache.go 提供模型目录衍生元数据缓存与模型菜单列表虚拟化布局计算。
package main

import (
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
)

const (
	modelMenuFavHeadHeight     float32 = 26
	modelMenuSectionHeadHeight float32 = 24
	modelMenuRowGap            float32 = 2
	modelMenuOverscan          float32 = 56
)

// modelMenuCache 缓存只随模型列表变化的派生结果，避免每帧重复跑 11 条品牌正则和重建分组/冲突 map。
type modelMenuCache struct {
	valid   bool
	gen     uint64
	ptr     *composerModel
	count   int
	firstID string
	lastID  string

	groups   []modelGroup
	clashes  map[string]bool
	houses   []modelBrand
	byHouse  map[modelBrand][]modelGroup
	indexMap map[string]int
}

// ensureModelMenuCache 校验并在模型目录变化时重建派生元数据，同时回填 composerModel 的品牌与归一化索引字段。
// 除 modelsGen 外还核对切片首址、长度与首尾 id，确保单测直接改写 a.models 时也会自动失效重建。
func (a *app) ensureModelMenuCache() *modelMenuCache {
	var ptr *composerModel
	var firstID, lastID string
	n := len(a.models)
	if n > 0 {
		ptr = &a.models[0]
		firstID = a.models[0].id
		lastID = a.models[n-1].id
	}
	c := &a.modelCache
	if c.valid && c.gen == a.modelsGen && c.count == n && c.ptr == ptr && c.firstID == firstID && c.lastID == lastID {
		return c
	}

	c.valid = true
	c.gen = a.modelsGen
	c.ptr = ptr
	c.count = n
	c.firstID = firstID
	c.lastID = lastID

	groups := make([]modelGroup, 0, 8)
	byProvider := make(map[string]int, 8)
	seenName := make(map[string]string, n)
	clashes := make(map[string]bool)
	seenHouse := make(map[modelBrand]bool, 8)
	houses := make([]modelBrand, 0, 8)
	hasOther := false
	indexMap := make(map[string]int, n)

	for i := range a.models {
		m := &a.models[i]
		m.brand = brandOfModel(m.modelID, m.name)
		m.lowerName = strings.ToLower(strings.TrimSpace(m.name))
		m.normName = normalizeModelSearch(m.name)
		m.normModelID = normalizeModelSearch(m.modelID)

		indexMap[m.id] = i

		if gi, ok := byProvider[m.provider]; ok {
			groups[gi].models = append(groups[gi].models, i)
		} else {
			byProvider[m.provider] = len(groups)
			groups = append(groups, modelGroup{
				provider:     m.provider,
				normProvider: normalizeModelSearch(m.provider),
				models:       []int{i},
			})
		}

		if owner, ok := seenName[m.lowerName]; !ok {
			seenName[m.lowerName] = m.provider
		} else if owner != m.provider {
			clashes[m.lowerName] = true
		}

		if !seenHouse[m.brand] {
			seenHouse[m.brand] = true
			if m.brand == brandOther {
				hasOther = true
			} else {
				houses = append(houses, m.brand)
			}
		}
	}
	if hasOther {
		houses = append(houses, brandOther)
	}

	byHouse := make(map[modelBrand][]modelGroup, len(houses))
	for _, h := range houses {
		var filtered []modelGroup
		for _, g := range groups {
			var matched []int
			for _, idx := range g.models {
				if a.models[idx].brand == h {
					matched = append(matched, idx)
				}
			}
			if len(matched) > 0 {
				filtered = append(filtered, modelGroup{
					provider:     g.provider,
					normProvider: g.normProvider,
					models:       matched,
				})
			}
		}
		byHouse[h] = filtered
	}

	c.groups = groups
	c.clashes = clashes
	c.houses = houses
	c.byHouse = byHouse
	c.indexMap = indexMap
	return c
}

// favouriteIndicesFromMap 利用缓存的 id→下标映射提取收藏列表，避免未过滤场景每帧新建临时 map。
func favouriteIndicesFromMap(indexMap map[string]int, starred []string) []int {
	if len(starred) == 0 || len(indexMap) == 0 {
		return nil
	}
	rows := make([]int, 0, len(starred))
	for _, id := range starred {
		if idx, ok := indexMap[id]; ok {
			rows = append(rows, idx)
		}
	}
	return rows
}

func modelBrandOf(m composerModel) modelBrand {
	if m.brand != "" {
		return m.brand
	}
	return brandOfModel(m.modelID, m.name)
}

func modelLowerName(m composerModel) string {
	if m.lowerName != "" {
		return m.lowerName
	}
	return strings.ToLower(strings.TrimSpace(m.name))
}

func clampModelMenuActive(active, count int) int {
	if count <= 0 {
		return -1
	}
	if active < 0 {
		return 0
	}
	if active >= count {
		return count - 1
	}
	return active
}

// modelMenuFlatItem 描述模型菜单虚拟列表中的一条可绘制项（分组头或模型行）及其确定几何位置。
type modelMenuFlatItem struct {
	isHead     bool
	sectionIdx int
	folded     bool
	modelIndex int
	flatIdx    int
	top        float32
	height     float32
	topGap     float32
}

// modelMenuLayout 保存当前模型菜单扁平化后的虚拟列表几何与可达模型索引。
type modelMenuLayout struct {
	items        []modelMenuFlatItem
	reachable    []int
	activeToItem []int // flatIdx -> items 下标
	totalH       float32
}

func buildModelMenuLayout(sections []modelMenuSection, opened func(modelMenuSection) bool) modelMenuLayout {
	capItems := len(sections)
	capRows := 0
	for _, s := range sections {
		if opened(s) {
			capItems += len(s.models)
			capRows += len(s.models)
		}
	}
	out := modelMenuLayout{
		items:        make([]modelMenuFlatItem, 0, capItems),
		reachable:    make([]int, 0, capRows),
		activeToItem: make([]int, 0, capRows),
	}
	var y float32
	for si, section := range sections {
		folded := !opened(section)
		headH := modelMenuSectionHeadHeight
		if !section.foldable {
			headH = modelMenuFavHeadHeight
		}
		out.items = append(out.items, modelMenuFlatItem{
			isHead:     true,
			sectionIdx: si,
			folded:     folded,
			flatIdx:    -1,
			top:        y,
			height:     headH,
		})
		y += headH
		if folded {
			continue
		}
		for offset, modelIndex := range section.models {
			gap := float32(0)
			if offset > 0 {
				gap = modelMenuRowGap
				y += gap
			}
			flatIdx := len(out.reachable)
			itemIdx := len(out.items)
			out.reachable = append(out.reachable, modelIndex)
			out.activeToItem = append(out.activeToItem, itemIdx)
			out.items = append(out.items, modelMenuFlatItem{
				sectionIdx: si,
				modelIndex: modelIndex,
				flatIdx:    flatIdx,
				top:        y,
				height:     modelMenuRowHeight,
				topGap:     gap,
			})
			y += modelMenuRowHeight
		}
	}
	out.totalH = y
	return out
}

func modelMenuViewportHeight(c *ui.Context, scroll *ui.ScrollState, searchable bool) float32 {
	if scroll != nil {
		if b := scroll.Handle.Bounds(c); b.H > 20 {
			return b.H
		}
	}
	if searchable {
		// 固定卡片 420 - 上下边框 2 - 搜索头 34 - 搜索底线 1 - 滚动区上下外边距 12 = 371。
		return modelMenuMaxHeight - 49
	}
	return modelMenuMaxHeight - 14
}

// visibleModelMenuRange 二分计算与 [scrollY-overscan, scrollY+viewH+overscan] 相交的连续条目区间 [start, end)。
func visibleModelMenuRange(items []modelMenuFlatItem, scrollY, viewH, overscan float32) (int, int) {
	n := len(items)
	if n == 0 {
		return 0, 0
	}
	minY := max(float32(0), scrollY-overscan)
	maxY := scrollY + max(viewH, modelMenuRowHeight) + overscan
	start := sort.Search(n, func(i int) bool {
		return items[i].top+items[i].height > minY
	})
	end := sort.Search(n, func(i int) bool {
		return items[i].top >= maxY
	})
	if start > end {
		return end, end
	}
	return start, end
}

// scrollModelMenuActiveIntoView 按虚拟列表几何直接把键盘高亮行滚入视口，使离屏行无需先挂载也能精确滚动。
func (a *app) scrollModelMenuActiveIntoView(layout modelMenuLayout, viewH float32) {
	if !a.modelMenuKeyed || len(layout.reachable) == 0 {
		return
	}
	active := clampModelMenuActive(a.modelMenuActive, len(layout.reachable))
	if active < 0 || active >= len(layout.activeToItem) {
		a.modelMenuKeyed = false
		return
	}
	item := layout.items[layout.activeToItem[active]]
	maxScroll := max(float32(0), layout.totalH-viewH)
	y := min(maxScroll, max(float32(0), a.modelMenuScroll.Y))
	if item.top < y {
		y = item.top
	} else if item.top+item.height > y+viewH {
		y = item.top + item.height - viewH
	}
	a.modelMenuScroll.Y = min(maxScroll, max(float32(0), y))
	a.modelMenuKeyed = false
}
