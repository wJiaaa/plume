// model_menu_cache.go 提供模型目录衍生元数据缓存与模型菜单列表虚拟化布局计算。
package modelmenu

import (
	"sort"
	"strings"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
)

const (
	modelMenuFavHeadHeight     float32 = 26
	modelMenuSectionHeadHeight float32 = 24
	modelMenuRowGap            float32 = 2
	modelMenuOverscan          float32 = 56
)

// ensureModelMenuCache 校验并在模型目录变化时重建派生元数据，同时回填 composerModel 的品牌与归一化索引字段。
// 除 modelsGen 外还核对切片首址、长度与首尾 id，确保单测直接改写 a.models 时也会自动失效重建。
func (a *view) ensureModelMenuCache() *state.ModelMenuCache {
	var ptr *state.ComposerModel
	var firstID, lastID string
	n := len(a.Models)
	if n > 0 {
		ptr = &a.Models[0]
		firstID = a.Models[0].Id
		lastID = a.Models[n-1].Id
	}
	c := &a.Overlays.ModelCache
	if c.Valid && c.Gen == a.Overlays.ModelsGen && c.Count == n && c.Ptr == ptr && c.FirstID == firstID && c.LastID == lastID {
		return c
	}

	c.Valid = true
	c.Gen = a.Overlays.ModelsGen
	c.Ptr = ptr
	c.Count = n
	c.FirstID = firstID
	c.LastID = lastID

	groups := make([]state.ModelGroup, 0, 8)
	byProvider := make(map[string]int, 8)
	seenName := make(map[string]string, n)
	clashes := make(map[string]bool)
	seenHouse := make(map[kit.ModelBrand]bool, 8)
	houses := make([]kit.ModelBrand, 0, 8)
	hasOther := false
	indexMap := make(map[string]int, n)

	for i := range a.Models {
		m := &a.Models[i]
		m.Brand = kit.BrandOfModel(m.ModelID, m.Name)
		m.LowerName = strings.ToLower(strings.TrimSpace(m.Name))
		m.NormName = normalizeModelSearch(m.Name)
		m.NormModelID = normalizeModelSearch(m.ModelID)

		indexMap[m.Id] = i

		if gi, ok := byProvider[m.Provider]; ok {
			groups[gi].Models = append(groups[gi].Models, i)
		} else {
			byProvider[m.Provider] = len(groups)
			groups = append(groups, state.ModelGroup{
				Provider:     m.Provider,
				NormProvider: normalizeModelSearch(m.Provider),
				Models:       []int{i},
			})
		}

		if owner, ok := seenName[m.LowerName]; !ok {
			seenName[m.LowerName] = m.Provider
		} else if owner != m.Provider {
			clashes[m.LowerName] = true
		}

		if !seenHouse[m.Brand] {
			seenHouse[m.Brand] = true
			if m.Brand == kit.BrandOther {
				hasOther = true
			} else {
				houses = append(houses, m.Brand)
			}
		}
	}
	if hasOther {
		houses = append(houses, kit.BrandOther)
	}

	byHouse := make(map[kit.ModelBrand][]state.ModelGroup, len(houses))
	for _, h := range houses {
		var filtered []state.ModelGroup
		for _, g := range groups {
			var matched []int
			for _, idx := range g.Models {
				if a.Models[idx].Brand == h {
					matched = append(matched, idx)
				}
			}
			if len(matched) > 0 {
				filtered = append(filtered, state.ModelGroup{
					Provider:     g.Provider,
					NormProvider: g.NormProvider,
					Models:       matched,
				})
			}
		}
		byHouse[h] = filtered
	}

	c.Groups = groups
	c.Clashes = clashes
	c.Houses = houses
	c.ByHouse = byHouse
	c.IndexMap = indexMap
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

func modelBrandOf(m state.ComposerModel) kit.ModelBrand {
	if m.Brand != "" {
		return m.Brand
	}
	return kit.BrandOfModel(m.ModelID, m.Name)
}

func modelLowerName(m state.ComposerModel) string {
	if m.LowerName != "" {
		return m.LowerName
	}
	return strings.ToLower(strings.TrimSpace(m.Name))
}

func normalizeModelSearch(str string) string {
	str = strings.ToLower(strings.TrimSpace(str))
	var b strings.Builder
	b.Grow(len(str))
	for _, r := range str {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '_' || r == '-' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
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

func modelMenuViewportHeight(cardH float32, searchable bool) float32 {
	if cardH > 60 {
		overhead := float32(14)
		if searchable {
			// 卡片上下边框 2 + 搜索头 34 + 搜索底线 1 + 滚动区上下外边距 12 = 49。
			overhead = 49
		}
		if h := cardH - overhead; h > 20 {
			return h
		}
	}
	if searchable {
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
func (a *view) scrollModelMenuActiveIntoView(layout modelMenuLayout, viewH float32) {
	if !a.Overlays.ModelMenuKeyed || len(layout.reachable) == 0 {
		return
	}
	active := clampModelMenuActive(a.Overlays.ModelMenuActive, len(layout.reachable))
	if active < 0 || active >= len(layout.activeToItem) {
		return
	}
	scroll := kit.EnsureScroll(&a.Overlays.ModelMenuScroll)
	item := layout.items[layout.activeToItem[active]]
	maxScroll := max(float32(0), layout.totalH-viewH)
	y := min(maxScroll, max(float32(0), scroll.Y()))
	if item.top < y {
		y = item.top
	} else if item.top+item.height > y+viewH {
		y = item.top + item.height - viewH
	}
	scroll.ScrollTo(0, min(maxScroll, max(float32(0), y)))
}
