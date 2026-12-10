// dropdown.go 提供开箱统一的受控下拉菜单分子组件（Dropdown），集成完整内容退场、
// 统一 Gap(2)、固定右勾占位槽、PointerHoverGate 防抢焦、键盘导航与 CustomRow/插槽扩展点。
package overlay

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// DropdownItem 描述 Dropdown 中的单个菜单条目。
type DropdownItem struct {
	Key                   string
	Title                 string
	Subtitle              string
	MultilineSubtitle     bool
	Label                 string
	Tooltip               string
	Icon                  *ui.SVG
	IconSize              float32
	IconSlotWidth         float32
	IconColor             s.Color
	TitleSize             float32
	TitleWeight           s.Weight
	Monospace             bool
	Selected              bool
	DisableHoverHighlight bool
	AccentIconActive      bool
	Danger                bool
	Disabled              bool
	TrailingIcon          *ui.SVG
	TrailingSize          float32
	TrailingColor         s.Color
	TrailingText          string
	Badge                 string
	SeparatorBefore       bool
	SectionBefore         string
	Data                  any
	OnSelect              func()
}

// DropdownRowState 传递给 CustomRow 的实时行状态与响应式键盘激活读取器。
type DropdownRowState struct {
	Index    int
	Selected bool
	Active   func() bool // 键盘激活态读取器（nil 表示未激活）
	Disabled bool
	Gate     *PointerHoverGate
	OnHover  func()
}

// DropdownSpec 描述统一受控下拉菜单的定位、动效预设、关闭策略、宽度策略、条目列表与扩展插槽。
type DropdownSpec struct {
	Key              string
	Open             func() bool
	Anchor           ui.Element
	AnchorRect       func() ui.Rect // 可选矩形锚点读取器（nil 表示使用元素 Anchor）
	FromPoint        bool
	Point            ui.Point
	Column           ui.Element
	Placement        PopoverPlacement
	Align            PopoverAlign
	NoGap            bool
	WidthMode        WidthMode
	Width            float32
	MinWidth         float32
	MaxWidth         float32
	Height           float32
	MaxHeight        float32
	Surface          PopoverSurface
	Role             ui.AccessRole
	Label            string
	MotionPreset     MotionPreset
	CustomMotion     *DropdownMotionConfig
	ClosePolicy      ClosePolicy
	ReserveCheckSlot *bool                 // nil 时自动为含 Selected 项的单选菜单启用固定 16px 右勾槽
	Items            func() []DropdownItem // 菜单条目源（nil 视为空列表）
	EmptyText        string
	Header           func()
	NoHeaderDivider  bool
	Search           func()
	Aside            func()
	Footer           func()
	CustomRow        func(item DropdownItem, st DropdownRowState, activate func())
	ScrollState      *ui.ScrollState
	ScrollEdgeFade   bool
	PointerGate      *PointerHoverGate
	HandleEscape     bool
	OnClose          func()
	OnCard           func(ui.Element)
}

// Dropdown 渲染遵循全站统一视觉与动效基线的受控下拉菜单，内置键盘 ↑/↓/Home/End/Enter/Esc、
// PointerHoverGate 防抢焦、Gap(2) 行距与固定右勾槽，并支持 CustomRow 与全套结构插槽扩展。
func Dropdown(spec DropdownSpec) {
	render := func() {
		renderDropdownPopover(spec)
	}
	if spec.Open != nil {
		PopoverHost(spec.Open, PopoverHostOptions{
			MotionPreset: spec.MotionPreset,
			CustomMotion: spec.CustomMotion,
		}, render)
		return
	}
	render()
}

func renderDropdownPopover(spec DropdownSpec) {
	gate := spec.PointerGate
	if gate == nil {
		gate = NewPointerHoverGate()
	} else {
		gate.Reset()
	}
	scroll := spec.ScrollState
	if scroll == nil {
		scroll = ui.NewScrollState()
	}

	readItems := func() []DropdownItem {
		if spec.Items != nil {
			return spec.Items()
		}
		return nil
	}
	initItems := ui.Untrack(readItems)
	initActive := firstEnabledDropdownIndex(initItems, true)
	activeSig := ui.NewSignal(initActive)
	keyedSig := ui.NewSignal(false)
	rowEls := map[int]ui.Element{}

	scrollIntoView := func(idx int, card ui.Element) {
		el, ok := rowEls[idx]
		if !ok || !el.Valid() || !card.Valid() {
			return
		}
		rb, cb := el.Bounds(), card.Bounds()
		if rb.H <= 0 || cb.H <= 0 {
			return
		}
		curY := ui.Untrack(scroll.Y)
		topMargin := cb.Y + PopoverMenuInset + 4
		botMargin := cb.Y + cb.H - PopoverMenuInset - 4
		if rb.Y < topMargin {
			scroll.ScrollTo(0, max(float32(0), curY-(topMargin-rb.Y)))
		} else if rb.Y+rb.H > botMargin {
			scroll.ScrollTo(0, curY+(rb.Y+rb.H-botMargin))
		}
	}

	moveActive := func(delta int, card ui.Element) {
		items := ui.Untrack(readItems)
		if len(items) == 0 {
			return
		}
		cur := activeSig.Peek()
		next := stepEnabledDropdownIndex(items, cur, delta)
		if next < 0 {
			return
		}
		gate.LockKeyboard()
		keyedSig.Set(true)
		activeSig.Set(next)
		scrollIntoView(next, card)
	}

	activateItem := func(idx int) {
		items := ui.Untrack(readItems)
		if idx < 0 || idx >= len(items) || items[idx].Disabled {
			return
		}
		if spec.ClosePolicy == CloseOnSelect && spec.OnClose != nil {
			spec.OnClose()
		}
		if items[idx].OnSelect != nil {
			items[idx].OnSelect()
		}
	}

	maxH := spec.MaxHeight
	if maxH <= 0 && spec.Height <= 0 {
		maxH = PopoverMaxHeight
	}
	var popLabelFn func() string
	if spec.Label != "" {
		lbl := spec.Label
		popLabelFn = func() string { return lbl }
	}
	Popover(PopoverSpec{
		Key: spec.Key, Anchor: spec.Anchor, AnchorRect: spec.AnchorRect,
		FromPoint: spec.FromPoint, Point: spec.Point, Column: spec.Column,
		Placement: spec.Placement, Align: spec.Align, NoGap: spec.NoGap,
		WidthMode: spec.WidthMode, Width: spec.Width, MinWidth: spec.MinWidth, MaxWidth: spec.MaxWidth, Height: spec.Height, MaxHeight: maxH,
		Surface: spec.Surface, Role: spec.Role, Label: popLabelFn,
		MotionPreset: spec.MotionPreset, CustomMotion: spec.CustomMotion, ClosePolicy: spec.ClosePolicy,
		ScrollState: scroll, ScrollEdgeFade: spec.ScrollEdgeFade,
		Header: spec.Header, NoHeaderDivider: spec.NoHeaderDivider, Search: spec.Search, Aside: spec.Aside, Footer: spec.Footer,
		HandleEscape: spec.HandleEscape, OnClose: spec.OnClose,
		OnCard: func(card ui.Element) {
			card.OnPointerMove(func(lx, ly float32) { gate.ObserveMove(card, lx, ly) })
			card.OverlayShortcut(0, ui.KeyDown, func() { moveActive(1, card) })
			card.OverlayShortcut(0, ui.KeyUp, func() { moveActive(-1, card) })
			card.OverlayShortcut(0, ui.KeyHome, func() {
				if idx := firstEnabledDropdownIndex(ui.Untrack(readItems), false); idx >= 0 {
					gate.LockKeyboard()
					keyedSig.Set(true)
					activeSig.Set(idx)
					scrollIntoView(idx, card)
				}
			})
			card.OverlayShortcut(0, ui.KeyEnd, func() {
				if idx := lastEnabledDropdownIndex(ui.Untrack(readItems)); idx >= 0 {
					gate.LockKeyboard()
					keyedSig.Set(true)
					activeSig.Set(idx)
					scrollIntoView(idx, card)
				}
			})
			card.OverlayShortcut(0, ui.KeyEnter, func() { activateItem(activeSig.Peek()) })
			if spec.OnCard != nil {
				spec.OnCard(card)
			}
		},
		Body: func(_ ui.Element) {
			renderDropdownBody(spec, gate, activeSig, keyedSig, rowEls, activateItem)
		},
	})
}

func renderDropdownBody(
	spec DropdownSpec,
	gate *PointerHoverGate,
	activeSig *ui.Signal[int],
	keyedSig *ui.Signal[bool],
	rowEls map[int]ui.Element,
	activateItem func(idx int),
) {
	buildItems := func(items []DropdownItem) {
		clear(rowEls)
		if len(items) == 0 {
			if spec.EmptyText != "" {
				MenuEmpty(spec.EmptyText)
			}
			return
		}
		reserveCheck := shouldReserveCheckSlot(spec.ReserveCheckSlot, items)
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			for i, item := range items {
				idx, it := i, item
				if it.SeparatorBefore {
					MenuSeparator()
				}
				if it.SectionBefore != "" {
					MenuSection(fmt.Sprintf("%s-sec-%d", spec.Key, idx), it.SectionBefore, theme.Space4)
				}
				activeFn := func() bool { return keyedSig.Get() && activeSig.Get() == idx }
				onRowHover := func() {
					gate.MarkPointerSelect(idx)
					keyedSig.Set(false)
					activeSig.Set(idx)
				}
				if spec.CustomRow != nil {
					spec.CustomRow(it, DropdownRowState{
						Index:    idx,
						Selected: it.Selected,
						Active:   activeFn,
						Disabled: it.Disabled,
						Gate:     gate,
						OnHover:  onRowHover,
					}, func() { activateItem(idx) })
					continue
				}
				rowKey := it.Key
				if rowKey == "" {
					rowKey = fmt.Sprintf("%s-item-%d", spec.Key, idx)
				}
				var ref ui.Element
				var selFn func() bool
				if it.Selected {
					selFn = func() bool { return true }
				}
				MenuItem(MenuItemSpec{
					Key: rowKey, Title: it.Title, Subtitle: it.Subtitle, MultilineSubtitle: it.MultilineSubtitle,
					Label: it.Label, Tooltip: it.Tooltip,
					Icon: it.Icon, IconSize: it.IconSize, IconSlotWidth: it.IconSlotWidth, IconColor: it.IconColor,
					TitleSize: it.TitleSize, TitleWeight: it.TitleWeight, Monospace: it.Monospace,
					Selected: selFn, ReserveCheckSlot: reserveCheck, Active: activeFn,
					DisableHoverHighlight: it.DisableHoverHighlight, AccentIconActive: it.AccentIconActive,
					Danger: it.Danger, Disabled: it.Disabled,
					TrailingIcon: it.TrailingIcon, TrailingSize: it.TrailingSize, TrailingColor: it.TrailingColor,
					TrailingText: it.TrailingText, Badge: it.Badge,
					Ref: &ref, PointerGate: gate, OnHover: onRowHover, OnClick: func() { activateItem(idx) },
				})
				rowEls[idx] = ref
			}
		})
	}

	if spec.Items == nil {
		buildItems(nil)
		return
	}
	var latestItems []DropdownItem
	ui.DynamicOn(func() string {
		latestItems = spec.Items()
		return dropdownItemsSignature(latestItems)
	}, func(_ string) {
		buildItems(latestItems)
	})
}

func dropdownItemsSignature(items []DropdownItem) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%t%t%t%t%p%p|",
			it.Key, it.Title, it.Subtitle, it.Label, it.Tooltip, it.TrailingText, it.Badge, it.SectionBefore,
			it.Selected, it.Disabled, it.Danger, it.SeparatorBefore, it.Icon, it.TrailingIcon)
	}
	return b.String()
}

func shouldReserveCheckSlot(explicit *bool, items []DropdownItem) bool {
	if explicit != nil {
		return *explicit
	}
	for _, it := range items {
		if it.Selected {
			return true
		}
	}
	return false
}

func firstEnabledDropdownIndex(items []DropdownItem, preferSelected bool) int {
	if preferSelected {
		for i, it := range items {
			if it.Selected && !it.Disabled {
				return i
			}
		}
	}
	for i, it := range items {
		if !it.Disabled {
			return i
		}
	}
	return -1
}

func lastEnabledDropdownIndex(items []DropdownItem) int {
	for i := len(items) - 1; i >= 0; i-- {
		if !items[i].Disabled {
			return i
		}
	}
	return -1
}

func stepEnabledDropdownIndex(items []DropdownItem, cur, delta int) int {
	n := len(items)
	if n == 0 {
		return -1
	}
	start := cur
	if start < 0 || start >= n {
		if delta > 0 {
			start = -1
		} else {
			start = n
		}
	}
	for step := 1; step <= n; step++ {
		idx := (start + delta*step) % n
		if idx < 0 {
			idx += n
		}
		if !items[idx].Disabled {
			return idx
		}
	}
	return -1
}
