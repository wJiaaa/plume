// view.go 渲染右侧面板「开始」页的居中主界面：胶囊搜索/网址框 + ⋮ 按钮、快捷入口与插件扩展行。
package startpane

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	startPaneMaxWidth float32 = 480
	omniboxHeight     float32 = 36
	omniboxRadius     float32 = 18
	sectionRowHeight  float32 = 30
	quickRowHeight    float32 = theme.HeightLG
)

func resolveStartPaneRev(host Host) (*ui.Signal[uint64], func()) {
	rev := host.Revision
	if rev == nil {
		rev = ui.NewSignal[uint64](0)
	}
	notify := func() {
		if host.OnNotify != nil {
			host.OnNotify()
		}
		if host.Revision == nil || host.OnNotify == nil {
			rev.Set(rev.Peek() + 1)
		}
	}
	return rev, notify
}

// Build 渲染水平居中的右侧面板「开始」页内容区。
func Build(p theme.Palette, st *state.StartPaneState, data ViewData, host Host) {
	if st == nil {
		return
	}
	c := ui.Current()
	lbl := LabelsFor(c.Locale())
	reduced := p.Reduced || data.Reduced
	rev, notify := resolveStartPaneRev(host)
	querySig := ui.NewSignal(st.Query)

	ui.Watch(rev.Get, func(_, _ uint64) {
		if st.Query != querySig.Peek() {
			querySig.Set(st.Query)
		}
	})

	scrollSt := data.Scroll
	if scrollSt == nil {
		scrollSt = ui.NewScrollState()
	}

	layout.NativeScroll(p, data.ScrollKey, scrollSt, layout.NativeScrollOptions{
		Reduced:     reduced,
		TopInset:    6,
		BottomInset: 10,
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Column().Key(data.KeyPrefix+"panel-start-inner").Style(
				s.Width(s.Fill), s.MaxWidth(startPaneMaxWidth),
				s.Padding(theme.Space16, theme.Space16, theme.Space24, theme.Space16),
				s.Gap(theme.Space2),
			).Children(func() {
				buildSearchHeader(p, st, data, lbl, querySig, rev, notify, host)

				ui.Box().Style(s.Height(theme.Space6), s.NoShrink(true))

				ui.Dynamic(func() {
					_ = rev.Get()
					q := querySig.Get()
					filteredQuick := FilterQuickEntries(data.Quick, data.PluginItems, q)
					filteredSec := BuildFilteredSections(data.Sections, host.IsSectionHidden, q, lbl)
					searching := strings.TrimSpace(q) != ""

					if len(filteredQuick) > 0 {
						buildQuickEntries(p, data.KeyPrefix, filteredQuick, reduced)
					}
					if !searching {
						buildPluginsRow(p, st, data.KeyPrefix, lbl, notify, reduced)
					}

					for _, sec := range filteredSec.Sections {
						buildDynamicSection(p, st, data.KeyPrefix, sec, lbl, searching, notify, reduced)
					}

					if searching && len(filteredQuick) == 0 && len(filteredSec.Sections) == 0 {
						buildBrowserFallbackRow(p, data.KeyPrefix, q, lbl, host, reduced)
					} else if !searching && filteredSec.HasAnyNonEmpty && len(filteredSec.Sections) == 0 && filteredSec.HiddenNonEmpty > 0 {
						buildAllHiddenBanner(p, data.KeyPrefix, lbl, host, notify)
					}
				})
			})
		})
	})
}

func buildSearchHeader(
	p theme.Palette,
	st *state.StartPaneState,
	data ViewData,
	lbl Labels,
	querySig *ui.Signal[string],
	rev *ui.Signal[uint64],
	notify func(),
	host Host,
) {
	keyPrefix := data.KeyPrefix
	ui.Row().Key(keyPrefix+"panel-start-search-row").Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6),
	).Children(func() {
		ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			_, _ = form.TextField(p, form.TextFieldSpec{
				BoxKey:      keyPrefix + "panel-start-search-box",
				InputKey:    keyPrefix + "panel-start-search-input",
				ClearKey:    keyPrefix + "panel-start-search-clear",
				Value:       querySig,
				Label:       lbl.SearchPlaceholder,
				Placeholder: lbl.SearchPlaceholder,
				ClearLabel:  lbl.ClearSearch,
				PrefixIcon:  icons.Search,
				Height:      omniboxHeight,
				FontSize:    theme.FontBody,
				PadX:        theme.Space12,
				Radius:      omniboxRadius,
				CardBg:      true,
				FocusAccent: true,
				Clearable:   true,
				Ref:         &st.QueryHandle,
				OnChange: func(v string) {
					st.Query = v
					notify()
				},
				OnTextKey: func(k ui.TextKey) bool {
					switch k.Key {
					case ui.KeyEnter:
						curQ := k.Text()
						st.Query = curQ
						fq := FilterQuickEntries(data.Quick, data.PluginItems, curQ)
						fs := BuildFilteredSections(data.Sections, host.IsSectionHidden, curQ, lbl)
						return HandleOmniboxSubmit(curQ, fq, fs.Sections, host)
					case ui.KeyEscape:
						if strings.TrimSpace(querySig.Peek()) != "" {
							st.Query = ""
							querySig.Set("")
							notify()
							return true
						}
					}
					return false
				},
			})
		})

		ui.DynamicOn(func() bool {
			_ = rev.Get()
			return st.CustomizeMenuOpen
		}, func(active bool) {
			action.IconButton(p, action.IconSpec{
				Key:        keyPrefix + "panel-start-customize-btn",
				Icon:       icons.MoreVertical,
				Label:      lbl.CustomizeSections,
				Tooltip:    lbl.CustomizeSections,
				Size:       30,
				IconSize:   15,
				Radius:     15,
				Active:     active,
				ShrinkZero: true,
				Ref:        &st.CustomizeBtnHandle,
				OnClick: func() {
					next := !st.CustomizeMenuOpen
					st.CloseMenus()
					st.CustomizeMenuOpen = next
					notify()
				},
			})
		})
	})
}

func buildQuickEntries(
	p theme.Palette,
	keyPrefix string,
	entries []QuickEntry,
	reduced bool,
) {
	hoverAttr := theme.HoverAttr(p.Animating)
	for _, item := range entries {
		entry := item
		rowKey := keyPrefix + "panel-start-item-" + entry.Key
		row := ui.ButtonBase().Key(rowKey).Group().Label(entry.Title).Style(
			s.Width(s.Fill), s.Height(quickRowHeight),
			s.Padding(0, theme.Space10), s.Radius(p.RBtn),
			s.Cursor(s.CursorPointer),
			s.Background(s.Transparent),
			s.Hover(s.Background(p.CardHover)),
			s.Pressed(s.Background(p.Elevated)),
			hoverAttr,
		)
		if entry.Description != "" {
			theme.AttachTooltip(row, entry.Description, theme.TooltipLeft)
		}
		theme.ApplyPressMotion(row, reduced)

		row.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
				ui.Box().Style(
					s.Width(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
					s.TextColor(p.Icon), s.GroupHover(s.TextColor(p.Ink)), s.GroupPressed(s.TextColor(p.Ink)),
					hoverAttr,
				).Children(func() {
					action.AnimatedIconGroup(keyPrefix+"panel-start-ic-"+entry.Key, entry.Icon, 15, s.Color{}, reduced)
				})
				ui.Text(entry.Title).Style(
					s.FontSize(theme.FontBody), s.FontWeight(theme.WeightRegular),
					s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				if entry.ShortcutHint != "" {
					ui.Text(entry.ShortcutHint).Style(
						s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
						s.TextColor(p.InkFaint), s.GroupHover(s.TextColor(p.InkMuted)), s.GroupPressed(s.TextColor(p.InkMuted)),
						hoverAttr, s.SingleLine(true), s.NoShrink(true),
					)
				}
			})
		})
		row.OnClick(func() {
			if entry.OnClick != nil {
				entry.OnClick()
			}
		})
	}
}

func buildPluginsRow(
	p theme.Palette,
	st *state.StartPaneState,
	keyPrefix string,
	lbl Labels,
	notify func(),
	reduced bool,
) {
	hoverAttr := theme.HoverAttr(p.Animating)
	baseBg := s.Transparent
	iconBase := p.Icon
	chevBase := p.InkFaint
	if st.PluginsMenuOpen {
		baseBg = p.Elevated
		iconBase = p.Ink
		chevBase = p.InkMuted
	}

	row := ui.ButtonBase().Key(keyPrefix+"panel-start-plugins-btn").Group().
		Label(lbl.PluginsEntry).Ref(&st.PluginsBtnHandle).Style(
		s.Width(s.Fill), s.Height(quickRowHeight),
		s.Padding(0, theme.Space10), s.Radius(p.RBtn),
		s.Cursor(s.CursorPointer),
		s.Background(baseBg),
		s.Hover(s.Background(p.CardHover)),
		s.Pressed(s.Background(p.Elevated)),
		hoverAttr,
	)
	theme.ApplyPressMotion(row, reduced)

	row.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
			ui.Box().Style(
				s.Width(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
				s.TextColor(iconBase), s.GroupHover(s.TextColor(p.Ink)), s.GroupPressed(s.TextColor(p.Ink)),
				hoverAttr,
			).Children(func() {
				action.AnimatedIconGroup(keyPrefix+"panel-start-ic-plugins", icons.Puzzle, 15, s.Color{}, reduced)
			})
			ui.Text(lbl.PluginsEntry).Style(
				s.FontSize(theme.FontBody), s.FontWeight(theme.WeightRegular),
				s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			ui.Icon(icons.Chevron).Style(
				s.Width(13), s.Height(13), s.NoShrink(true),
				s.TextColor(chevBase), s.GroupHover(s.TextColor(p.InkMuted)), s.GroupPressed(s.TextColor(p.InkMuted)),
				hoverAttr,
			)
		})
	})
	row.OnClick(func() {
		next := !st.PluginsMenuOpen
		st.CloseMenus()
		st.PluginsMenuOpen = next
		notify()
	})
}
