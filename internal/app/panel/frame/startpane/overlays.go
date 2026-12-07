// overlays.go 渲染开始页的两类浮层菜单：「自定义分区」（Customize Sections）勾选菜单与「插件 >」扩展子菜单。
package startpane

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	customizePopoverWidth float32 = 228
	customizePopoverMaxH  float32 = 420
	pluginsPopoverWidth   float32 = 236
	pluginsPopoverMaxH    float32 = 340
)

// BuildOverlays 在主窗口浮层树中按需渲染开始页打开的自定义分区菜单或插件子菜单。
func BuildOverlays(c *ui.Context, p theme.Palette, st *state.StartPaneState, data ViewData, host Host) {
	if st == nil || !st.HasOpenMenu() {
		return
	}
	lbl := LabelsFor(c.Locale())
	if st.CustomizeMenuOpen {
		buildCustomizePopover(c, p, st, data, lbl, host)
	}
	if st.PluginsMenuOpen {
		buildPluginsPopover(c, p, st, data, lbl, host)
	}
}

func buildCustomizePopover(
	c *ui.Context,
	p theme.Palette,
	st *state.StartPaneState,
	data ViewData,
	lbl Labels,
	host Host,
) {
	counts := make(map[SectionID]int, len(data.Sections))
	for _, sec := range data.Sections {
		if sec.ID != "" && len(sec.Items) > 0 {
			counts[sec.ID] = sec.Count()
		}
	}
	total := len(SectionCatalog)
	if st.CustomizeMenuIdx >= total {
		st.CustomizeMenuIdx = -1
	}

	hiddenCount := 0
	if host.HiddenCount != nil {
		hiddenCount = host.HiddenCount()
	}

	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:             data.KeyPrefix + "panel-start-customize-menu",
		AnchorHandle:    st.CustomizeBtnHandle,
		Placement:       overlay.PlacementBottom,
		Align:           overlay.AlignEnd,
		Width:           customizePopoverWidth,
		MaxHeight:       customizePopoverMaxH,
		Surface:         overlay.SurfaceMenu,
		Role:            ui.RoleMenu,
		Label:           lbl.CustomizeSections,
		NoHeaderDivider: true,
		HandleEscape:    true,
		OnClose: func() {
			st.CustomizeMenuOpen = false
			st.CustomizeMenuIdx = -1
		},
		OnCard: func(card ui.Element) {
			card.Focusable().FocusRing(false).Bind(&st.CustomizeMenuHandle)
			hitEsc := card.OverlayShortcut(0, ui.KeyEscape)
			hitDown := card.OverlayShortcut(0, ui.KeyDown)
			hitUp := card.OverlayShortcut(0, ui.KeyUp)
			hitHome := card.OverlayShortcut(0, ui.KeyHome)
			hitEnd := card.OverlayShortcut(0, ui.KeyEnd)
			hitConfirm := card.OverlayShortcut(0, ui.KeyEnter) || card.OverlayShortcut(0, ui.KeySpace)
			switch {
			case hitEsc:
				st.CustomizeMenuOpen = false
				st.CustomizeMenuIdx = -1
				st.CustomizeBtnHandle.Focus(c)
			case hitConfirm && st.CustomizeMenuIdx >= 0 && st.CustomizeMenuIdx < total:
				if host.ToggleSectionHidden != nil {
					host.ToggleSectionHidden(SectionCatalog[st.CustomizeMenuIdx].ID)
				}
			case hitHome && total > 0:
				st.CustomizeMenuIdx = 0
			case hitEnd && total > 0:
				st.CustomizeMenuIdx = total - 1
			case hitDown && total > 0:
				st.CustomizeMenuIdx = (st.CustomizeMenuIdx + 1) % total
			case hitUp && total > 0:
				if st.CustomizeMenuIdx <= 0 {
					st.CustomizeMenuIdx = total - 1
				} else {
					st.CustomizeMenuIdx--
				}
			}
		},
		Header: func() {
			ui.Row(c.Key(data.KeyPrefix+"panel-start-customize-hdr")).FillWidth().
				Padding(theme.Space8, theme.Space10, theme.Space2, theme.Space10).
				AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Text(c, lbl.CustomizeSections).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
					TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
				if hiddenCount > 0 && host.ShowAllSections != nil {
					reset := ui.ButtonBase(c.Key(data.KeyPrefix+"panel-start-customize-reset")).
						Height(20).Padding(0, theme.Space4).Radius(p.RSM).Cursor(ui.CursorPointer).
						Label(lbl.ShowAllSections)
					fg := p.Accent
					if reset.Hovered() {
						p.Hover(reset.Background(p.CardHover))
					} else {
						p.Hover(reset.Background(ui.Transparent))
					}
					reset.Children(func() {
						ui.Text(c, lbl.ShowAllSections).FontSize(11).FontWeight(theme.WeightMedium).
							TextColor(fg).SingleLine()
					})
					reset.OnClick(func() {
						host.ShowAllSections()
					})
				}
			})
		},
		Body: func(_ ui.Element) {
			for i, spec := range SectionCatalog {
				itemSpec := spec
				visible := host.IsSectionHidden == nil || !host.IsSectionHidden(itemSpec.ID)
				badge := ""
				if cnt := counts[itemSpec.ID]; cnt > 0 {
					badge = strconv.Itoa(cnt)
				}
				idx := i
				title := lbl.SectionTitle(itemSpec.ID)
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:       data.KeyPrefix + "panel-start-cust-item-" + string(itemSpec.ID),
					Title:     title,
					Label:     lbl.ToggleSectionAria(title),
					TitleSize: theme.FontBody,
					Badge:     badge,
					Selected:  visible,
					Active:    st.CustomizeMenuIdx == idx,
					OnHover: func() {
						st.CustomizeMenuIdx = idx
					},
					OnClick: func() {
						if host.ToggleSectionHidden != nil {
							host.ToggleSectionHidden(itemSpec.ID)
						}
					},
				})
			}
		},
	})
}

func buildPluginsPopover(
	c *ui.Context,
	p theme.Palette,
	st *state.StartPaneState,
	data ViewData,
	lbl Labels,
	host Host,
) {
	var panels, pages []PluginMenuItem
	for _, it := range data.PluginItems {
		if it.Group == "page" {
			pages = append(pages, it)
		} else {
			panels = append(panels, it)
		}
	}

	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          data.KeyPrefix + "panel-start-plugins-menu",
		AnchorHandle: st.PluginsBtnHandle,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        pluginsPopoverWidth,
		MaxHeight:    pluginsPopoverMaxH,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        lbl.PluginsEntry,
		HandleEscape: true,
		OnClose: func() {
			st.PluginsMenuOpen = false
			st.PluginsMenuIdx = -1
		},
		OnCard: func(card ui.Element) {
			card.Focusable().FocusRing(false).Bind(&st.PluginsMenuHandle)
			if card.OverlayShortcut(0, ui.KeyEscape) {
				st.PluginsMenuOpen = false
				st.PluginsMenuIdx = -1
				st.PluginsBtnHandle.Focus(c)
			}
		},
		Body: func(_ ui.Element) {
			hasItems := len(panels) > 0 || len(pages) > 0
			if len(panels) > 0 {
				overlay.MenuSection(c, p, data.KeyPrefix+"start-plug-panels-hdr", lbl.PluginsGroupPanels, theme.Space2)
				for _, raw := range panels {
					item := raw
					overlay.MenuItem(c, p, overlay.MenuItemSpec{
						Key:          data.KeyPrefix + "start-plug-panel-" + item.Key,
						Title:        item.Title,
						Tooltip:      item.Description,
						Icon:         item.Icon,
						TrailingText: item.ShortcutHint,
						OnClick: func() {
							st.PluginsMenuOpen = false
							if item.OnClick != nil {
								item.OnClick(c)
							}
						},
					})
				}
			}
			if len(pages) > 0 {
				topPad := float32(theme.Space2)
				if len(panels) > 0 {
					topPad = theme.Space6
				}
				overlay.MenuSection(c, p, data.KeyPrefix+"start-plug-pages-hdr", lbl.PluginsGroupPages, topPad)
				for _, raw := range pages {
					item := raw
					overlay.MenuItem(c, p, overlay.MenuItemSpec{
						Key:          data.KeyPrefix + "start-plug-page-" + item.Key,
						Title:        item.Title,
						Tooltip:      item.Description,
						Icon:         item.Icon,
						TrailingText: item.ShortcutHint,
						OnClick: func() {
							st.PluginsMenuOpen = false
							if item.OnClick != nil {
								item.OnClick(c)
							}
						},
					})
				}
			}
			if !hasItems {
				ui.Box(c.Key(data.KeyPrefix+"start-plug-empty")).FillWidth().
					Padding(theme.Space8, theme.Space10).Children(func() {
					ui.Text(c, lbl.PluginsEmpty).FontSize(theme.FontLabel).TextColor(p.InkFaint)
				})
			}
			if host.OpenPluginMarket != nil {
				ui.Box(c).FillWidth().Padding(theme.Space4, theme.Space6).Children(func() {
					ui.Box(c).FillWidth().Height(1).Background(p.LineFloat)
				})
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:   data.KeyPrefix + "start-plug-market",
					Title: lbl.OpenPluginMarket,
					Icon:  icons.Store,
					OnClick: func() {
						st.PluginsMenuOpen = false
						host.OpenPluginMarket(c)
					},
				})
			}
		},
	})
}
