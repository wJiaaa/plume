// model_menu_chrome.go 渲染模型菜单顶部的搜索栏与左侧厂商筛选轨（MyGo 1.0 Retained Mode）。
package modelmenu

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildModelMenuSearch(
	p theme.Palette, m locales.Messages, querySig *ui.Signal[string],
	resetList func(), moveActive func(int), commitActive func(),
) {
	kit.BuildPopoverSearchBarEx(p, kit.PopoverSearchBarSpec{
		BarKey:      "model-menu-search-bar",
		InputKey:    "model-menu-search-input",
		ClearKey:    "model-search-clear",
		Query:       querySig,
		Ref:         &a.Overlays.ModelSearchHandle,
		Placeholder: m.ModelMenuSearchPlaceholder(),
		ClearLabel:  m.ModelMenuClearSearch(),
		FontSize:    14,
		AutoFocus:   true,
		OnChange: func(q string) {
			if a.Overlays.ModelMenuQuery != q || a.Overlays.ModelMenuPrevQuery != q {
				a.Overlays.ModelMenuQuery = q
				resetList()
			}
		},
		OnClear:  func() { a.Overlays.ModelMenuQuery = ""; resetList() },
		OnEscape: a.closeModelMenu,
		OnKey: func(k ui.TextKey) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyDown:
				moveActive(1)
				return true
			case ui.KeyUp:
				moveActive(-1)
				return true
			case ui.KeyEnter:
				commitActive()
				return true
			case ui.KeyEscape:
				if k.Text() != "" || querySig.Peek() != "" {
					k.SetText("")
					a.Overlays.ModelMenuQuery = ""
					querySig.Set("")
					resetList()
					return true
				}
				return false
			}
			return false
		},
	})
}

func (a *view) buildModelRail(
	p theme.Palette, m locales.Messages, housesMemo *ui.Memo[[]kit.ModelBrand],
	hasStarredMemo *ui.Memo[bool], pickSel *ui.Selector[state.ModelRailPick],
	pickSig *ui.Signal[state.ModelRailPick], resetList func(), reduced bool,
) {
	selectPick := func(next state.ModelRailPick) {
		a.Overlays.ModelMenuPick = next
		pickSig.Set(next)
		resetList()
		if a.Overlays.ModelSearchHandle.Valid() {
			a.Overlays.ModelSearchHandle.Focus()
		}
	}
	ui.Box().Key("model-rail-aside").Style(
		s.Width(39), s.NoShrink(true), s.Height(s.Fill),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(p.LineFloat),
	).Children(func() {
		anim.NativeScroll(p, "model-rail-scroll", nil, anim.NativeScrollOptions{
			HideScrollbar: true, Reduced: reduced,
		}, func() {
			ui.Column().Style(s.Padding(6), s.Gap(2), s.Align(s.Center)).Children(func() {
				allAct := func() bool { return pickSel.Is(state.RailPickAll) }
				buildModelRailButton(p, "rail-all", m.ModelMenuAll(), allAct, func() {
					ui.Icon(icons.Grid2x2).Style(
						s.Width(15), s.Height(15), s.TextColor(p.InkFaint),
						s.GroupHover(s.TextColor(p.Ink)), s.When(allAct, s.TextColor(p.Ink)),
						theme.HoverAttr(p.Animating),
					)
				}, func() { selectPick(state.RailPickAll) })

				ui.Show(hasStarredMemo, func() {
					favAct := func() bool { return pickSel.Is(state.RailPickFavourites) }
					buildModelRailButton(p, "rail-fav", m.ModelMenuFavorites(), favAct, func() {
						ui.Icon(icons.Star).Style(
							s.Width(15), s.Height(15), s.TextColor(p.InkFaint),
							s.GroupHover(s.TextColor(p.Ink)), s.When(favAct, s.TextColor(p.Ink)),
							theme.HoverAttr(p.Animating),
						)
					}, func() { selectPick(state.RailPickFavourites) })
				})

				ui.Box().Style(s.Margin(4, 0), s.Width(20), s.Height(1), s.NoShrink(true), s.Background(p.LineFloat))
				ui.For(housesMemo, func(h kit.ModelBrand) kit.ModelBrand { return h }, func(h kit.ModelBrand) {
					pick := state.ModelRailPick(h)
					act := func() bool { return pickSel.Is(pick) }
					buildModelRailButton(p, "rail-"+string(h), kit.BrandDisplayName(m, h), act, func() {
						kit.BuildModelBrandIcon(h, 16, p)
					}, func() { selectPick(pick) })
				})
			})
		})
	})
}

func buildModelRailButton(p theme.Palette, key, label string, active func() bool, icon func(), onPress func()) {
	btn := ui.ButtonBase().Key(key).Group().Style(
		s.Width(26), s.Height(26), s.Radius(p.RBtn), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), s.Background(s.Transparent),
		s.Hover(s.Background(p.CardHover)), s.When(active, s.Background(p.CardHover)),
		theme.HoverAttr(p.Animating),
	).Label(label).Tooltip(label)
	btn.Children(icon)
	btn.OnClick(onPress)
}
