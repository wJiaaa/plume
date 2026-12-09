// rows.go 渲染共享模型选择器的顶部搜索条、左侧品牌筛选轨、供应商折叠分组头及单条模型行。
package modelpicker

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type pickerRenderCtx struct {
	p             theme.Palette
	m             locales.Messages
	st            *State
	popKey        string
	rowGroupLabel string
	rowRadius     float32
	searchable    bool
	reduced       bool
	selectedMemo  *ui.Memo[string]
	layoutMemo    *ui.Memo[pickerSnapshot]
	activeSel     *ui.Selector[int]
	choose        func(optIdx int)
	moveActive    func(delta int)
	commitActive  func()
	closeMenu     func()
	pointerGate   *kit.PointerHoverGate
	onRowHover    func(flatIdx int)
}

func buildSearchBar(rc *pickerRenderCtx) {
	st := rc.st
	querySig := st.QuerySignal()
	resetList := func() {
		st.PrevQuery = ""
		rc.pointerGate.LockKeyboard()
		st.SetActive(0, false)
		st.EnsureScroll().ScrollTo(0, 0)
	}
	kit.BuildPopoverSearchBarEx(rc.p, kit.PopoverSearchBarSpec{
		BarKey:      rc.popKey + "-search-bar",
		InputKey:    rc.popKey + "-search-input",
		ClearKey:    rc.popKey + "-search-clear",
		Query:       querySig,
		Ref:         &st.SearchHandle,
		Placeholder: rc.m.ModelMenuSearchPlaceholder(),
		ClearLabel:  rc.m.ModelMenuClearSearch(),
		FontSize:    14,
		AutoFocus:   true,
		OnChange: func(q string) {
			if st.Query != q || st.PrevQuery != q {
				st.Query = q
				st.PrevQuery = q
				rc.pointerGate.LockKeyboard()
				st.SetActive(0, false)
				st.EnsureScroll().ScrollTo(0, 0)
			}
		},
		OnClear:  resetList,
		OnEscape: rc.closeMenu,
		OnKey: func(k ui.TextKey) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyDown:
				rc.moveActive(1)
				return true
			case ui.KeyUp:
				rc.moveActive(-1)
				return true
			case ui.KeyEnter:
				rc.commitActive()
				return true
			case ui.KeyEscape:
				if k.Text() != "" || querySig.Peek() != "" {
					k.SetText("")
					st.SetQuery("")
					return true
				}
				return false
			}
			return false
		},
	})
}

func buildBrandRail(rc *pickerRenderCtx, housesMemo *ui.Memo[[]kit.ModelBrand], pickSel *ui.Selector[string]) {
	p := rc.p
	st := rc.st
	ui.Column().Key(rc.popKey+"-rail").Style(
		s.Width(38), s.NoShrink(true), s.Height(s.Fill),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(p.LineFloat),
	).Children(func() {
		anim.NativeScroll(p, rc.popKey+"-rail-scroll", nil, anim.NativeScrollOptions{
			Reduced:       rc.reduced,
			HideScrollbar: true,
			GuardNested:   true,
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(6), s.Gap(2), s.Align(s.Center)).Children(func() {
				allActive := func() bool { return pickSel.Is(railPickAll) }
				buildRailButton(p, st, rc.popKey+"-rail-all", rc.m.ModelMenuAll(), allActive, func() {
					ui.Icon(icons.Grid2x2).Style(
						s.Width(15), s.Height(15),
						s.TextColor(p.InkFaint),
						s.GroupHover(s.TextColor(p.Ink)),
						s.When(allActive, s.TextColor(p.Ink)),
						theme.HoverAttr(p.Animating),
					)
				}, func() {
					st.SetPick(railPickAll)
				})
				ui.Box().Style(s.Margin(4, 0), s.Width(20), s.Height(1), s.NoShrink(true), s.Background(p.LineFloat))
				ui.For(housesMemo, func(h kit.ModelBrand) kit.ModelBrand { return h }, func(h kit.ModelBrand) {
					key := string(h)
					isActive := func() bool { return pickSel.Is(key) }
					buildRailButton(p, st, rc.popKey+"-rail-"+key, kit.BrandDisplayName(rc.m, h), isActive, func() {
						kit.BuildModelBrandIcon(h, 16, p)
					}, func() {
						st.SetPick(key)
					})
				})
			})
		})
	})
}

func buildRailButton(p theme.Palette, st *State, key, label string, isActive func() bool, icon func(), onPress func()) {
	btn := ui.ButtonBase().Key(key).Group().Style(
		s.Width(26), s.Height(26), s.Radius(p.RBtn),
		s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		s.Hover(s.Background(p.CardHover)),
		s.When(isActive, s.Background(p.CardHover)),
		theme.HoverAttr(p.Animating),
	).Label(label).Tooltip(label)
	btn.Children(icon)
	btn.OnClick(func() {
		onPress()
		if st.SearchHandle.Valid() {
			st.SearchHandle.Focus()
		}
	})
}

func buildSectionHead(rc *pickerRenderCtx, row visibleRow) {
	p := rc.p
	st := rc.st
	title := row.provider
	if title == "" {
		title = rc.m.ModelBrandOther()
	}
	openFn := func() bool {
		_ = st.collapseRev.Get()
		return st.querySig.Get() != "" || !st.IsCollapsed(row.provider)
	}
	head := ui.ButtonBase().Key(row.key).Group().Style(
		s.Width(s.Fill), s.Height(pickerSectionHeadH),
		s.Padding(0, 8), s.Gap(6), s.Radius(rc.rowRadius), s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)),
		theme.HoverAttr(p.Animating),
	).Expanded(openFn)

	head.Children(func() {
		anim.RotatingChevron(openFn, 11, p.InkFaint, 0, rc.reduced).Style(
			s.GroupHover(s.TextColor(p.InkMuted)),
			theme.HoverAttr(p.Animating),
		)
		ui.Text(title).Style(
			s.FontSize(12), s.TextColor(p.InkFaint), s.GroupHover(s.TextColor(p.InkMuted)),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			theme.HoverAttr(p.Animating),
		)
		ui.Text(fmt.Sprintf("%d", row.groupCount)).Style(
			s.FontSize(12), s.TextColor(p.InkFaint), s.GroupHover(s.TextColor(p.InkMuted)),
			s.FontFeatures("tnum"), s.NoShrink(true),
			theme.HoverAttr(p.Animating),
		)
	})
	head.OnClick(func() {
		folded := st.querySig.Peek() == "" && st.IsCollapsed(row.provider)
		st.SetCollapsed(row.provider, !folded)
	})
}

func rowBackground(p theme.Palette, selected, isActive, hovered, useActive bool) s.Color {
	if useActive {
		switch {
		case selected && isActive:
			return p.Accent.Alpha(0.20)
		case selected:
			return p.Accent.Alpha(0.12)
		case isActive:
			return p.CardHover
		}
		return s.Transparent
	}
	switch {
	case selected && hovered:
		return p.Accent.Alpha(0.20)
	case selected:
		return p.Accent.Alpha(0.12)
	case hovered:
		return p.CardHover
	}
	return s.Transparent
}

func buildSpecialRow(rc *pickerRenderCtx, row visibleRow) {
	p := rc.p
	st := rc.st
	accessLabel := row.title
	if rc.rowGroupLabel != "" {
		accessLabel = rc.rowGroupLabel + " · " + row.title
	}
	isSelected := func() bool {
		if row.kind == itemOrphanSaved {
			return true
		}
		return rc.selectedMemo.Get() == ""
	}
	hovered := ui.NewSignal(false)
	attrs := []s.Attr{
		s.Width(s.Fill), s.Height(pickerRowHeight), s.Radius(rc.rowRadius),
		s.Padding(0, 10, 0, 8), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			useAct := rc.searchable || st.keyedSig.Get()
			return rowBackground(p, isSelected(), useAct && rc.activeSel.Is(row.flatIdx), hovered.Get(), useAct)
		}),
		theme.HoverAttr(p.Animating),
	}
	if row.topGap > 0 {
		attrs = append(attrs, s.Margin(row.topGap, 0, 0, 0))
	}
	btn := ui.ButtonBase().Key(row.key).Style(attrs...).Role(ui.RoleMenuItem).Label(accessLabel)
	btn.OnHover(func(in bool) {
		hovered.Set(in)
		if in && rc.pointerGate.CanHoverSelect() {
			rc.onRowHover(row.flatIdx)
		}
	})
	btn.OnPointerMove(func(lx, ly float32) {
		if rc.pointerGate.OnPointerMove(btn, lx, ly) {
			rc.onRowHover(row.flatIdx)
		}
	})
	btn.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.MinWidth(0)).Children(func() {
			ui.Box().Style(s.Width(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Icon(icons.Sparkles).Style(s.Width(13.5), s.Height(13.5), s.TextColor(p.InkMuted))
			})
			ui.Text(row.title).Style(s.FontSize(14), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			if h := strings.TrimSpace(row.hint); h != "" {
				ui.Text(h).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(130), s.Shrink(1))
			}
			ui.Show(isSelected, func() {
				ui.Icon(icons.Check).Style(s.Width(13), s.Height(13), s.TextColor(p.Accent), s.NoShrink(true))
			})
		})
	})
	btn.OnClick(func() {
		rc.choose(row.optionIdx)
	})
}

func buildModelRow(rc *pickerRenderCtx, row visibleRow) {
	p := rc.p
	st := rc.st
	accessLabel := row.title
	if rc.rowGroupLabel != "" {
		accessLabel = rc.rowGroupLabel + " · " + row.title
	}
	isSelected := func() bool {
		return rc.selectedMemo.Get() == row.optionID
	}
	hovered := ui.NewSignal(false)
	attrs := []s.Attr{
		s.Width(s.Fill), s.Height(pickerRowHeight), s.Radius(rc.rowRadius),
		s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			useAct := rc.searchable || st.keyedSig.Get()
			return rowBackground(p, isSelected(), useAct && rc.activeSel.Is(row.flatIdx), hovered.Get(), useAct)
		}),
		theme.HoverAttr(p.Animating),
	}
	if row.topGap > 0 {
		attrs = append(attrs, s.Margin(row.topGap, 0, 0, 0))
	}
	btn := ui.ButtonBase().Key(row.key).Style(attrs...).Role(ui.RoleMenuItem).Label(accessLabel)
	btn.OnHover(func(in bool) {
		hovered.Set(in)
		if in && rc.pointerGate.CanHoverSelect() {
			rc.onRowHover(row.flatIdx)
		}
	})
	btn.OnPointerMove(func(lx, ly float32) {
		if rc.pointerGate.OnPointerMove(btn, lx, ly) {
			rc.onRowHover(row.flatIdx)
		}
	})
	btn.Children(func() {
		ui.Row().Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
			s.Padding(0, 4, 0, 8), s.Gap(8), s.Align(s.Center),
		).Children(func() {
			ui.Box().Style(s.Width(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				kit.BuildModelBrandIcon(row.brand, 14, p)
			})
			anim.PlumeScrollText(row.key+"-name", func() string {
				_ = st.openSig.Get()
				return row.displayLabel
			}, 14, 400, p.Ink, hovered, rc.reduced)
		})
		ui.Show(func() bool { return row.window != "" || isSelected() }, func() {
			ui.Row().Style(
				s.Height(s.Fill), s.NoShrink(true),
				s.Padding(0, 10, 0, 8), s.Gap(6), s.Align(s.Center),
			).Children(func() {
				if row.window != "" {
					ui.Text(row.window).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.InkFaint))
				}
				ui.Show(isSelected, func() {
					ui.Icon(icons.Check).Style(s.Width(13), s.Height(13), s.TextColor(p.Accent), s.NoShrink(true))
				})
			})
		})
	})
	btn.OnClick(func() {
		rc.choose(row.optionIdx)
	})
}
