// view.go 渲染右侧面板「开始」页的居中主界面：胶囊搜索/网址框 + ⋮ 按钮、快捷入口与插件扩展行。
package startpane

import (
	"strings"
	"time"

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
	colorAnimDuration         = 160 * time.Millisecond
)

// Build 渲染水平居中的右侧面板「开始」页内容区。
func Build(c *ui.Context, p theme.Palette, st *state.StartPaneState, data ViewData, host Host) {
	if st == nil {
		return
	}
	lbl := LabelsFor(c.Locale())
	reduced := p.Reduced || data.Reduced
	colorAnim := ui.Animation{Duration: colorAnimDuration, Ease: ui.EaseOut, NonMotion: true}

	filteredQuick := FilterQuickEntries(data.Quick, data.PluginItems, st.Query)
	filteredSec := BuildFilteredSections(data.Sections, host.IsSectionHidden, st.Query, lbl)
	searching := strings.TrimSpace(st.Query) != ""

	layout.NativeScroll(c, p, data.ScrollKey, data.Scroll, layout.NativeScrollOptions{
		Reduced:     reduced,
		TopInset:    6,
		BottomInset: 10,
	}, func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Column(c.Key(data.KeyPrefix+"panel-start-inner")).FillWidth().MaxWidth(startPaneMaxWidth).
				Padding(theme.Space16, theme.Space16, theme.Space24, theme.Space16).Gap(theme.Space2).Children(func() {
				buildSearchHeader(c, p, st, data.KeyPrefix, lbl, filteredQuick, filteredSec.Sections, host)

				ui.Box(c).Height(theme.Space6).Shrink(0)

				if len(filteredQuick) > 0 {
					buildQuickEntries(c, p, data.KeyPrefix, filteredQuick, colorAnim, reduced)
				}
				if !searching {
					buildPluginsRow(c, p, st, data.KeyPrefix, lbl, colorAnim, reduced)
				}

				for _, sec := range filteredSec.Sections {
					buildDynamicSection(c, p, st, data.KeyPrefix, sec, lbl, searching, colorAnim, reduced)
				}

				if searching && len(filteredQuick) == 0 && len(filteredSec.Sections) == 0 {
					buildBrowserFallbackRow(c, p, data.KeyPrefix, st.Query, lbl, host, colorAnim, reduced)
				} else if !searching && filteredSec.HasAnyNonEmpty && len(filteredSec.Sections) == 0 && filteredSec.HiddenNonEmpty > 0 {
					buildAllHiddenBanner(c, p, data.KeyPrefix, lbl, host)
				}
			})
		})
	})
}

func buildSearchHeader(
	c *ui.Context,
	p theme.Palette,
	st *state.StartPaneState,
	keyPrefix string,
	lbl Labels,
	filteredQuick []QuickEntry,
	filteredSections []SectionSnapshot,
	host Host,
) {
	ui.Row(c.Key(keyPrefix + "panel-start-search-row")).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
		ui.Box(c).Grow(1).MinWidth(0).Children(func() {
			_, _ = form.TextField(c, p, form.TextFieldSpec{
				BoxKey:      keyPrefix + "panel-start-search-box",
				InputKey:    keyPrefix + "panel-start-search-input",
				ClearKey:    keyPrefix + "panel-start-search-clear",
				Value:       &st.Query,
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
				Handle:      &st.QueryHandle,
				OnTextKey: func(k ui.TextKey) bool {
					switch k.Key {
					case ui.KeyEnter:
						return HandleOmniboxSubmit(c, st.Query, filteredQuick, filteredSections, host)
					case ui.KeyEscape:
						if strings.TrimSpace(st.Query) != "" {
							st.Query = ""
							return true
						}
					}
					return false
				},
			})
		})

		action.IconButton(c, p, action.IconSpec{
			Key:        keyPrefix + "panel-start-customize-btn",
			Icon:       icons.MoreVertical,
			Label:      lbl.CustomizeSections,
			Tooltip:    lbl.CustomizeSections,
			Size:       30,
			IconSize:   15,
			Radius:     15,
			Active:     st.CustomizeMenuOpen,
			ShrinkZero: true,
			Handle:     &st.CustomizeBtnHandle,
			OnClick: func() {
				next := !st.CustomizeMenuOpen
				st.CloseMenus()
				st.CustomizeMenuOpen = next
			},
		})
	})
}

func buildQuickEntries(
	c *ui.Context,
	p theme.Palette,
	keyPrefix string,
	entries []QuickEntry,
	colorAnim ui.Animation,
	reduced bool,
) {
	for _, item := range entries {
		entry := item
		rowKey := keyPrefix + "panel-start-item-" + entry.Key
		row := ui.ButtonBase(c.Key(rowKey)).FillWidth().Height(quickRowHeight).
			Padding(0, theme.Space10).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(entry.Title)
		if entry.Description != "" {
			theme.AttachTooltip(c, row, entry.Description, theme.TooltipLeft)
		}
		hovered := row.Hovered()
		pressed := row.Pressed()
		bg := ui.Transparent
		if pressed {
			bg = p.Elevated
		} else if hovered {
			bg = p.CardHover
		}
		p.Hover(row.Background(bg))
		theme.ApplyPressMotion(row, pressed, reduced)

		targetIconFg := p.Icon
		targetHintFg := p.InkFaint
		if hovered || pressed {
			targetIconFg = p.Ink
			targetHintFg = p.InkMuted
		}
		iconFg := p.AnimateColor(row, "icon-fg", targetIconFg, colorAnim)
		hintFg := p.AnimateColor(row, "hint-fg", targetHintFg, colorAnim)

		row.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
				ui.Box(c).Width(18).Shrink(0).Center().Children(func() {
					action.AnimatedIcon(c, keyPrefix+"panel-start-ic-"+entry.Key, entry.Icon, 15, iconFg, hovered, reduced)
				})
				ui.Text(c, entry.Title).FontSize(theme.FontBody).FontWeight(theme.WeightRegular).
					TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
				if entry.ShortcutHint != "" {
					ui.Text(c, entry.ShortcutHint).FontSize(theme.FontLabel).FontFeatures("tnum").
						TextColor(hintFg).SingleLine().Shrink(0)
				}
			})
		})
		row.OnClick(func() {
			if entry.OnClick != nil {
				entry.OnClick(c)
			}
		})
	}
}

func buildPluginsRow(
	c *ui.Context,
	p theme.Palette,
	st *state.StartPaneState,
	keyPrefix string,
	lbl Labels,
	colorAnim ui.Animation,
	reduced bool,
) {
	row := ui.ButtonBase(c.Key(keyPrefix+"panel-start-plugins-btn")).FillWidth().Height(quickRowHeight).
		Padding(0, theme.Space10).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(lbl.PluginsEntry).
		Bind(&st.PluginsBtnHandle)
	hovered := row.Hovered()
	pressed := row.Pressed()
	bg := ui.Transparent
	if pressed || st.PluginsMenuOpen {
		bg = p.Elevated
	} else if hovered {
		bg = p.CardHover
	}
	p.Hover(row.Background(bg))
	theme.ApplyPressMotion(row, pressed, reduced)

	targetIconFg := p.Icon
	targetChevronFg := p.InkFaint
	if hovered || pressed || st.PluginsMenuOpen {
		targetIconFg = p.Ink
		targetChevronFg = p.InkMuted
	}
	iconFg := p.AnimateColor(row, "icon-fg", targetIconFg, colorAnim)
	chevronFg := p.AnimateColor(row, "chev-fg", targetChevronFg, colorAnim)

	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
			ui.Box(c).Width(18).Shrink(0).Center().Children(func() {
				action.AnimatedIcon(c, keyPrefix+"panel-start-ic-plugins", icons.Puzzle, 15, iconFg, hovered, reduced)
			})
			ui.Text(c, lbl.PluginsEntry).FontSize(theme.FontBody).FontWeight(theme.WeightRegular).
				TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
			ui.Icon(c, icons.Chevron).Size(13, 13).TextColor(chevronFg).Shrink(0)
		})
	})
	row.OnClick(func() {
		next := !st.PluginsMenuOpen
		st.CloseMenus()
		st.PluginsMenuOpen = next
	})
}
