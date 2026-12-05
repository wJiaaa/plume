// layout.go 实现共享模型选择器的厂商分组、搜索过滤与虚拟列表几何布局计算。
package modelpicker

import (
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

func optionBrand(opt Option) kit.ModelBrand {
	mid := strings.TrimSpace(opt.ModelID)
	if mid == "" {
		mid = strings.TrimSpace(opt.ID)
	}
	return kit.BrandOfModel(mid, opt.Name)
}

func optionTitle(opt Option) string {
	if name := strings.TrimSpace(opt.Name); name != "" {
		return name
	}
	return strings.TrimSpace(opt.ID)
}

func normalizeSearch(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '_' || r == '-' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

type pickerGroup struct {
	provider     string
	normProvider string
	indices      []int
}

type pickerCatalog struct {
	groups       []pickerGroup
	clashes      map[string]bool
	houses       []kit.ModelBrand
	byHouse      map[kit.ModelBrand][]pickerGroup
	brands       []kit.ModelBrand
	matchedSaved bool
}

func buildCatalog(options []Option, selectedID string) pickerCatalog {
	n := len(options)
	groups := make([]pickerGroup, 0, 8)
	byProvider := make(map[string]int, 8)
	seenName := make(map[string]string, n)
	clashes := make(map[string]bool)
	seenHouse := make(map[kit.ModelBrand]bool, 8)
	houses := make([]kit.ModelBrand, 0, 8)
	hasOther := false
	brands := make([]kit.ModelBrand, n)
	sel := strings.TrimSpace(selectedID)
	matchedSaved := sel == ""

	for i, opt := range options {
		id := strings.TrimSpace(opt.ID)
		if id == "" {
			continue
		}
		if id == sel {
			matchedSaved = true
		}
		brand := optionBrand(opt)
		brands[i] = brand
		prov := strings.TrimSpace(opt.Provider)
		if gi, ok := byProvider[prov]; ok {
			groups[gi].indices = append(groups[gi].indices, i)
		} else {
			byProvider[prov] = len(groups)
			groups = append(groups, pickerGroup{
				provider:     prov,
				normProvider: normalizeSearch(prov),
				indices:      []int{i},
			})
		}

		lower := strings.ToLower(optionTitle(opt))
		if owner, ok := seenName[lower]; !ok {
			seenName[lower] = prov
		} else if owner != prov {
			clashes[lower] = true
		}

		if !seenHouse[brand] {
			seenHouse[brand] = true
			if brand == kit.BrandOther {
				hasOther = true
			} else {
				houses = append(houses, brand)
			}
		}
	}
	if hasOther {
		houses = append(houses, kit.BrandOther)
	}

	byHouse := make(map[kit.ModelBrand][]pickerGroup, len(houses))
	for _, h := range houses {
		var filtered []pickerGroup
		for _, g := range groups {
			var matched []int
			for _, idx := range g.indices {
				if brands[idx] == h {
					matched = append(matched, idx)
				}
			}
			if len(matched) > 0 {
				filtered = append(filtered, pickerGroup{
					provider:     g.provider,
					normProvider: g.normProvider,
					indices:      matched,
				})
			}
		}
		byHouse[h] = filtered
	}

	return pickerCatalog{
		groups:       groups,
		clashes:      clashes,
		houses:       houses,
		byHouse:      byHouse,
		brands:       brands,
		matchedSaved: matchedSaved,
	}
}

func filterGroups(options []Option, groups []pickerGroup, query string) []pickerGroup {
	needle := normalizeSearch(query)
	if needle == "" {
		return groups
	}
	var out []pickerGroup
	for _, g := range groups {
		if g.normProvider != "" && strings.Contains(g.normProvider, needle) {
			out = append(out, g)
			continue
		}
		var matched []int
		for _, idx := range g.indices {
			opt := options[idx]
			if strings.Contains(normalizeSearch(optionTitle(opt)), needle) ||
				strings.Contains(normalizeSearch(opt.ModelID), needle) ||
				strings.Contains(normalizeSearch(opt.ID), needle) {
				matched = append(matched, idx)
			}
		}
		if len(matched) > 0 {
			out = append(out, pickerGroup{
				provider:     g.provider,
				normProvider: g.normProvider,
				indices:      matched,
			})
		}
	}
	return out
}

type flatItemKind uint8

const (
	itemFollowDefault flatItemKind = iota
	itemOrphanSaved
	itemSeparator
	itemSectionHead
	itemModelRow
)

type flatItem struct {
	kind      flatItemKind
	groupIdx  int
	folded    bool
	optionIdx int // >=0 指向 options 下标；-1 跟随默认；-2 已保存但不在列表中
	flatIdx   int
	top       float32
	height    float32
	topGap    float32
}

type pickerLayout struct {
	items        []flatItem
	reachable    []int // flatIdx -> optionIdx（含 -1 / -2）
	activeToItem []int // flatIdx -> items 下标
	totalH       float32
}

func buildPickerLayout(
	showFollowDefault bool,
	showOrphanSaved bool,
	groups []pickerGroup,
	opened func(pickerGroup) bool,
) pickerLayout {
	out := pickerLayout{}
	var y float32

	addSelectable := func(kind flatItemKind, groupIdx, optIdx int, gap float32) {
		if gap > 0 {
			y += gap
		}
		flatIdx := len(out.reachable)
		itemIdx := len(out.items)
		out.reachable = append(out.reachable, optIdx)
		out.activeToItem = append(out.activeToItem, itemIdx)
		out.items = append(out.items, flatItem{
			kind:      kind,
			groupIdx:  groupIdx,
			optionIdx: optIdx,
			flatIdx:   flatIdx,
			top:       y,
			height:    pickerRowHeight,
			topGap:    gap,
		})
		y += pickerRowHeight
	}

	hasTopSpecial := false
	if showFollowDefault {
		addSelectable(itemFollowDefault, -1, followDefaultOptionIdx, 0)
		hasTopSpecial = true
	}
	if showOrphanSaved {
		gap := float32(0)
		if hasTopSpecial {
			gap = pickerRowGap
		}
		addSelectable(itemOrphanSaved, -1, orphanSelectedIdx, gap)
		hasTopSpecial = true
	}
	if hasTopSpecial && len(groups) > 0 {
		out.items = append(out.items, flatItem{
			kind:    itemSeparator,
			flatIdx: -1,
			top:     y,
			height:  pickerSeparatorH,
		})
		y += pickerSeparatorH
	}

	for gi, g := range groups {
		showHead := g.provider != "" || len(groups) > 1
		folded := showHead && !opened(g)
		if showHead {
			out.items = append(out.items, flatItem{
				kind:     itemSectionHead,
				groupIdx: gi,
				folded:   folded,
				flatIdx:  -1,
				top:      y,
				height:   pickerSectionHeadH,
			})
			y += pickerSectionHeadH
		}
		if folded {
			continue
		}
		for offset, idx := range g.indices {
			gap := float32(0)
			if offset > 0 {
				gap = pickerRowGap
			}
			addSelectable(itemModelRow, gi, idx, gap)
		}
	}
	out.totalH = y
	return out
}

func clampActive(active, count int) int {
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

func viewportHeight(c *ui.Context, scroll *ui.ScrollState, searchable bool) float32 {
	if scroll != nil {
		if b := scroll.Handle.Bounds(c); b.H > 20 {
			return b.H
		}
	}
	if searchable {
		return pickerMaxHeight - 49
	}
	return pickerMaxHeight - 14
}

func visibleRange(items []flatItem, scrollY, viewH float32) (int, int) {
	n := len(items)
	if n == 0 {
		return 0, 0
	}
	minY := max(float32(0), scrollY-pickerOverscan)
	maxY := scrollY + max(viewH, pickerRowHeight) + pickerOverscan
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

func scrollActiveIntoView(st *State, layout pickerLayout, viewH float32) {
	if st == nil || !st.Keyed || len(layout.reachable) == 0 {
		return
	}
	active := clampActive(st.Active, len(layout.reachable))
	if active < 0 || active >= len(layout.activeToItem) {
		st.Keyed = false
		return
	}
	item := layout.items[layout.activeToItem[active]]
	maxScroll := max(float32(0), layout.totalH-viewH)
	y := min(maxScroll, max(float32(0), st.Scroll.Y))
	if item.top < y {
		y = item.top
	} else if item.top+item.height > y+viewH {
		y = item.top + item.height - viewH
	}
	st.Scroll.Y = min(maxScroll, max(float32(0), y))
	st.Keyed = false
}
