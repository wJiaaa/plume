// layout.go 实现共享模型选择器的虚拟列表几何布局、可见窗口切片与键盘滚动定位计算。
package modelpicker

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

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

type pickerSnapshot struct {
	cat         pickerCatalog
	shownGroups []pickerGroup
	layout      pickerLayout
	followLabel string
	followHint  string
	selectedID  string
}

// visibleRow 描述当前虚拟视口内的一条可稳定比较行项，供 ui.For 复用零重建。
// 折叠态、选中态与高亮态不纳入结构体字段，而是由行内信号闭包细粒度驱动。
type visibleRow struct {
	key          string
	kind         flatItemKind
	optionIdx    int
	flatIdx      int
	topGap       float32
	provider     string
	groupCount   int
	title        string
	displayLabel string
	hint         string
	window       string
	brand        kit.ModelBrand
	optionID     string
}

type visibleWindow struct {
	topSpacer    float32
	bottomSpacer float32
	rows         []visibleRow
}

func sameVisibleWindow(a, b visibleWindow) bool {
	return a.topSpacer == b.topSpacer &&
		a.bottomSpacer == b.bottomSpacer &&
		slices.Equal(a.rows, b.rows)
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

func buildVisibleWindow(snap pickerSnapshot, popKey string, scrollY, viewH float32) visibleWindow {
	items := snap.layout.items
	if len(items) == 0 {
		return visibleWindow{}
	}
	clampedY := min(max(float32(0), snap.layout.totalH-viewH), max(float32(0), scrollY))
	startIdx, endIdx := visibleRange(items, clampedY, viewH)
	if startIdx >= endIdx {
		return visibleWindow{topSpacer: snap.layout.totalH}
	}
	first := items[startIdx]
	topSpacer := max(float32(0), first.top-first.topGap)
	last := items[endIdx-1]
	bottomSpacer := max(float32(0), snap.layout.totalH-(last.top+last.height))

	rows := make([]visibleRow, 0, endIdx-startIdx)
	for i := startIdx; i < endIdx; i++ {
		item := items[i]
		switch item.kind {
		case itemFollowDefault:
			rows = append(rows, visibleRow{
				key:       popKey + "-default",
				kind:      itemFollowDefault,
				optionIdx: followDefaultOptionIdx,
				flatIdx:   item.flatIdx,
				topGap:    item.topGap,
				title:     snap.followLabel,
				hint:      snap.followHint,
			})
		case itemOrphanSaved:
			rows = append(rows, visibleRow{
				key:       popKey + "-saved",
				kind:      itemOrphanSaved,
				optionIdx: orphanSelectedIdx,
				flatIdx:   item.flatIdx,
				topGap:    item.topGap,
				title:     snap.selectedID,
			})
		case itemSeparator:
			rows = append(rows, visibleRow{
				key:    popKey + "-sep",
				kind:   itemSeparator,
				topGap: item.topGap,
			})
		case itemSectionHead:
			g := snap.shownGroups[item.groupIdx]
			rows = append(rows, visibleRow{
				key:        popKey + "-sec-" + g.provider,
				kind:       itemSectionHead,
				topGap:     item.topGap,
				provider:   g.provider,
				groupCount: len(g.indices),
			})
		case itemModelRow:
			opt := snap.cat.options[item.optionIdx]
			title := optionTitle(opt)
			display := title
			if snap.cat.clashes[strings.ToLower(title)] && strings.TrimSpace(opt.Provider) != "" {
				display = title + " · " + strings.TrimSpace(opt.Provider)
			}
			rows = append(rows, visibleRow{
				key:          fmt.Sprintf("%s-row-%d", popKey, item.optionIdx),
				kind:         itemModelRow,
				optionIdx:    item.optionIdx,
				flatIdx:      item.flatIdx,
				topGap:       item.topGap,
				title:        title,
				displayLabel: display,
				window:       strings.TrimSpace(opt.Window),
				brand:        snap.cat.brands[item.optionIdx],
				optionID:     strings.TrimSpace(opt.ID),
			})
		}
	}
	return visibleWindow{
		topSpacer:    topSpacer,
		bottomSpacer: bottomSpacer,
		rows:         rows,
	}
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

func viewportHeightFromCard(cardH float32, searchable bool) float32 {
	if cardH > 64 {
		if searchable {
			return max(pickerRowHeight, cardH-49)
		}
		return max(pickerRowHeight, cardH-14)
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
	if st == nil || len(layout.reachable) == 0 {
		return
	}
	active := clampActive(st.Active, len(layout.reachable))
	if active < 0 || active >= len(layout.activeToItem) {
		return
	}
	scroll := st.EnsureScroll()
	item := layout.items[layout.activeToItem[active]]
	maxScroll := max(float32(0), layout.totalH-viewH)
	y := min(maxScroll, max(float32(0), ui.Untrack(scroll.Y)))
	if item.top < y {
		y = item.top
	} else if item.top+item.height > y+viewH {
		y = item.top + item.height - viewH
	}
	scroll.ScrollTo(0, min(maxScroll, max(float32(0), y)))
}
