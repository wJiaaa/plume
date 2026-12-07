// sections.go 渲染开始页的 11 类会话动态分区、单条记录行、查看全部展开条、浏览器直搜建议与全隐藏提示。
package startpane

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildDynamicSection(
	c *ui.Context,
	p theme.Palette,
	st *state.StartPaneState,
	keyPrefix string,
	sec SectionSnapshot,
	lbl Labels,
	searching bool,
	colorAnim ui.Animation,
	reduced bool,
) {
	secKey := keyPrefix + "panel-start-sec-" + string(sec.ID)
	expanded := searching || st.IsExpanded(string(sec.ID))
	visible := sec.Items
	if !expanded && len(visible) > DefaultPreviewLimit {
		visible = visible[:DefaultPreviewLimit]
	} else if len(visible) > MaxExpandedItems {
		visible = visible[:MaxExpandedItems]
	}

	ui.Column(c.Key(secKey)).FillWidth().Padding(theme.Space16, 0, 0, 0).Gap(theme.Space2).Children(func() {
		// 分区标题行：淡灰标题 + 圆角数字计数徽章（带可选运行态圆点）。
		ui.Row(c.Key(secKey+"-hdr")).FillWidth().Height(24).Padding(0, theme.Space10).
			AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.SectionTitle(sec.ID)).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
				TextColor(p.InkMuted).SingleLine().Shrink(0)
			if sec.Running {
				feedback.StatusDot(c, 6, p.Accent, false)
			}
			ui.Box(c.Key(secKey+"-cnt")).Padding(1, 6).Radius(999).Background(p.Elevated).Shrink(0).Children(func() {
				ui.Text(c, strconv.Itoa(sec.Count())).FontSize(11).FontFeatures("tnum").
					FontWeight(theme.WeightMedium).TextColor(p.InkMuted).SingleLine()
			})
		})

		for idx, rawItem := range visible {
			buildSectionItemRow(c, p, secKey, idx, rawItem, colorAnim, reduced)
		}

		// 超出 4 条时底部显示「查看全部 / 收起」（对齐参考图），展开时若存在专属面板则附轻量直达按钮。
		hasMore := !searching && len(sec.Items) > DefaultPreviewLimit
		if hasMore || (expanded && sec.OnViewAll != nil && sec.Count() > DefaultPreviewLimit) {
			buildSectionFooter(c, p, st, secKey, sec, lbl, expanded, hasMore, colorAnim)
		}
	})
}

func buildSectionFooter(
	c *ui.Context,
	p theme.Palette,
	st *state.StartPaneState,
	secKey string,
	sec SectionSnapshot,
	lbl Labels,
	expanded, hasMore bool,
	colorAnim ui.Animation,
) {
	ui.Row(c.Key(secKey+"-foot")).FillWidth().Padding(theme.Space2, theme.Space10, 0, theme.Space10).
		AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
		if hasMore {
			toggleText := lbl.ViewAll
			if expanded {
				toggleText = lbl.ShowLess
			}
			btn := ui.ButtonBase(c.Key(secKey+"-toggle")).Height(24).Padding(0, theme.Space2).
				Radius(p.RSM).Cursor(ui.CursorPointer).Label(toggleText)
			fg := p.InkMuted
			if btn.Hovered() || btn.Pressed() {
				fg = p.Ink
			}
			btn.Children(func() {
				ui.Text(c, toggleText).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
					TextColor(p.AnimateColor(btn, "fg", fg, colorAnim)).SingleLine()
			})
			btn.OnClick(func() {
				st.ToggleExpanded(string(sec.ID))
				c.Invalidate()
			})
		}
		if expanded && sec.OnViewAll != nil {
			panelLabel := sec.ViewAllLabel
			if panelLabel == "" {
				panelLabel = lbl.OpenInPanel
			}
			openBtn := ui.ButtonBase(c.Key(secKey+"-open-panel")).Height(24).Padding(0, theme.Space2).
				Radius(p.RSM).Cursor(ui.CursorPointer).Label(panelLabel)
			fg := p.InkFaint
			if openBtn.Hovered() || openBtn.Pressed() {
				fg = p.Accent
			}
			openBtn.Children(func() {
				ui.Text(c, panelLabel).FontSize(theme.FontLabel).
					TextColor(p.AnimateColor(openBtn, "fg", fg, colorAnim)).SingleLine()
			})
			openBtn.OnClick(func() {
				sec.OnViewAll(c)
			})
		}
	})
}

func buildSectionItemRow(
	c *ui.Context,
	p theme.Palette,
	secKey string,
	idx int,
	item SectionItem,
	colorAnim ui.Animation,
	reduced bool,
) {
	itemKey := item.Key
	if itemKey == "" {
		itemKey = fmt.Sprintf("row-%d", idx)
	}
	rowKey := secKey + "-it-" + itemKey
	row := ui.ButtonBase(c.Key(rowKey)).FillWidth().Height(sectionRowHeight).
		Padding(0, theme.Space10).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(item.Title)
	if item.Tooltip != "" {
		theme.AttachTooltip(c, row, item.Tooltip, theme.TooltipLeft)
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

	icon := item.Icon
	if icon == nil {
		icon = icons.FileText
	}
	iconFg := item.IconColor
	if iconFg == (ui.Color{}) {
		target := p.Icon
		if hovered || pressed {
			target = p.Ink
		}
		iconFg = p.AnimateColor(row, "icon-fg", target, colorAnim)
	}

	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Box(c).Width(16).Shrink(0).Center().Children(func() {
				action.AnimatedIcon(c, rowKey+"-ic", icon, 14, iconFg, hovered, reduced)
			})
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				titleEl := ui.Text(c, item.Title).FontSize(theme.FontBody).FontWeight(theme.WeightRegular).
					TextColor(p.Ink).SingleLine()
				if item.Subtitle == "" {
					titleEl.Grow(1).MinWidth(0)
				} else {
					titleEl.Shrink(1).MinWidth(0)
					ui.Text(c, item.Subtitle).FontSize(theme.FontLabel).TextColor(p.InkFaint).
						SingleLine().Grow(1).MinWidth(0)
				}
			})
			if item.Running {
				feedback.StatusDot(c, 6, toneColor(p, item.Tone, p.Accent), false)
			}
			if item.Trailing != "" {
				ui.Text(c, item.Trailing).FontSize(11).FontFeatures("tnum").
					TextColor(toneColor(p, item.Tone, p.InkFaint)).SingleLine().Shrink(0)
			}
		})
	})
	row.OnClick(func() {
		if item.OnClick != nil {
			item.OnClick(c)
		}
	})
}

func buildBrowserFallbackRow(
	c *ui.Context,
	p theme.Palette,
	keyPrefix, query string,
	lbl Labels,
	host Host,
	colorAnim ui.Animation,
	reduced bool,
) {
	trimmed := strings.TrimSpace(query)
	icon := icons.Search
	text := lbl.SearchInBrowser(trimmed)
	if LooksLikeDirectURL(trimmed) {
		icon = icons.Globe
		text = lbl.OpenURLInBrowser(trimmed)
	}
	row := ui.ButtonBase(c.Key(keyPrefix+"panel-start-browser-fallback")).FillWidth().Height(quickRowHeight).
		Padding(0, theme.Space10).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(text)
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

	iconFg := p.AnimateColor(row, "icon-fg", p.Accent, colorAnim)
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
			ui.Box(c).Width(18).Shrink(0).Center().Children(func() {
				action.AnimatedIcon(c, keyPrefix+"panel-start-fallback-ic", icon, 15, iconFg, hovered, reduced)
			})
			ui.Text(c, text).FontSize(theme.FontBody).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
			ui.Icon(c, icons.ExternalLink).Size(12, 12).TextColor(p.InkFaint).Shrink(0)
		})
	})
	row.OnClick(func() {
		if host.OpenBrowserOmnibox != nil {
			host.OpenBrowserOmnibox(c, trimmed)
		}
	})
}

func buildAllHiddenBanner(
	c *ui.Context,
	p theme.Palette,
	keyPrefix string,
	lbl Labels,
	host Host,
) {
	ui.Row(c.Key(keyPrefix+"panel-start-all-hidden")).FillWidth().
		Padding(theme.Space16, theme.Space10, 0, theme.Space10).
		AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
		ui.Text(c, lbl.AllHiddenHint).FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)
		action.Button(c, p, action.ButtonSpec{
			Key:   keyPrefix + "panel-start-restore-all",
			Label: lbl.RestoreAllSections,
			Icon:  icons.RotateCcw,
			Tone:  action.ToneGhost,
			Size:  action.SizeXS,
			OnClick: func() {
				if host.ShowAllSections != nil {
					host.ShowAllSections()
				}
			},
		})
	})
}

func toneColor(p theme.Palette, tone ItemTone, fallback ui.Color) ui.Color {
	switch tone {
	case ToneAccent:
		return p.Accent
	case ToneOK:
		return p.Ok
	case ToneWarn:
		return p.Warning
	case ToneDanger:
		return p.Danger
	default:
		return fallback
	}
}
