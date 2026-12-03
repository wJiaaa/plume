// overlays.go 渲染环境卡片的全部子浮层菜单与确认弹窗（打开方式、Git 分支、Git 操作、分区显隐与默认分支确认）。
package environment

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	openInMenuIconSlotW   float32 = 18
	openInMenuBitmapSize  float32 = 16
	openInMenuSVGSize     float32 = 14
	openInMenuCheckSize   float32 = 13.5
	sectionsMenuHeaderPad float32 = 4
)

// BuildOverlays 在顶层 Overlay 中挂载当前已打开的环境卡片子菜单与默认分支确认弹窗，由主窗口全局浮层入口统一调用。
func BuildOverlays(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, sections []SectionSnapshot) {
	if st == nil {
		return
	}
	if st.OpenInMenu {
		buildOpenInPopover(c, p, m, st, host)
	}
	if st.BranchMenu {
		buildBranchPopover(c, p, m, st, host)
	}
	if st.GitActionsMenu {
		buildGitActionsPopover(c, p, m, st, host)
	}
	if st.SectionsMenu {
		buildSectionsPopover(c, p, m, st, host, sections)
	}
	if st.GitWork.ConfirmDefault != nil {
		buildDefaultBranchConfirmDialog(c, p, m, st, host)
	}
}

func buildOpenInPopover(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	if len(host.OpenTargets) == 0 {
		st.OpenInMenu = false
		return
	}
	cur := selectOpenTarget(host.OpenTargets, host.SelectedOpenID)
	menuW := overlay.PopoverWidthDefault
	if r := st.OpenInAnchor.Bounds(c); r.W > 0 {
		menuW = r.W
	}

	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "env-openin-popover",
		AnchorHandle: st.OpenInAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        menuW,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        m.EnvSectionOpenIn(),
		OnClose: func() {
			st.OpenInMenu = false
		},
		Body: func(ui.Element) {
			for _, target := range host.OpenTargets {
				t := target
				selected := t.ID == cur.ID
				onPick := func() {
					st.OpenInMenu = false
					if host.OnSelectOpenTarget != nil {
						host.OnSelectOpenTarget(t.ID)
					}
					if host.OnOpenProject != nil {
						host.OnOpenProject(t.ID, host.CWD)
					}
				}
				if t.Icon != nil {
					buildBitmapMenuItem(c, p, "env-openin-item-"+t.ID, t.Label, t.Icon, selected, onPick)
					continue
				}
				iconSVG, _ := openTargetIcons(t)
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:      "env-openin-item-" + t.ID,
					Title:    t.Label,
					Icon:     iconSVG,
					IconSize: openInMenuSVGSize,
					Selected: selected,
					OnClick:  onPick,
				})
			}
		},
	})
}

func buildSectionsPopover(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, sections []SectionSnapshot) {
	catalog := MenuCatalog(sections)
	if len(catalog) == 0 {
		st.SectionsMenu = false
		st.UsePointAnchor = false
		return
	}

	spec := overlay.PopoverSpec{
		Key:       "env-sections-popover",
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignStart,
		Width:     overlay.PopoverWidthDefault,
		MaxHeight: overlay.PopoverMaxHeight,
		Surface:   overlay.SurfaceMenu,
		Role:      ui.RoleMenu,
		Label:     m.EnvSectionsTitle(),
		OnClose: func() {
			st.SectionsMenu = false
			st.UsePointAnchor = false
		},
		Body: func(ui.Element) {
			overlay.MenuSection(c, p, "env-sections-title", m.EnvSectionsTitle(), sectionsMenuHeaderPad)
			for _, meta := range catalog {
				secID := meta.ID
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:      "env-sec-toggle-" + string(secID),
					Title:    meta.Label,
					Selected: !host.Prefs.IsHidden(secID),
					OnClick: func() {
						// 若菜单原本锚定空态按钮，恢复分区会让空态按钮卸载；提前固化为坐标锚点确保可连续勾选。
						if !st.UsePointAnchor {
							if r := st.SectionsAnchor.Bounds(c); r.W > 0 || r.H > 0 {
								st.UsePointAnchor = true
								st.SectionsPoint = ui.Point{X: r.X, Y: r.Y + r.H + overlay.PopoverGap}
							}
						}
						if host.OnSavePrefs != nil {
							host.OnSavePrefs(host.Prefs.ToggleHidden(secID))
						}
					},
				})
			}
		},
	}
	if st.UsePointAnchor {
		spec.FromPoint = true
		spec.Point = st.SectionsPoint
	} else {
		spec.AnchorHandle = st.SectionsAnchor
	}
	overlay.Popover(c, p, spec)
}

func buildBitmapMenuItem(c *ui.Context, p theme.Palette, key, title string, bmp *ui.Bitmap, selected bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).FillWidth().Height(overlay.PopoverMenuRowH).
		Padding(0, theme.Space8).Radius(overlay.PopoverRowRadius(p)).
		Cursor(ui.CursorPointer).Role(ui.RoleMenuItem).Label(title)

	bg := ui.Transparent
	if btn.Pressed() {
		bg = p.Elevated
	} else if btn.Hovered() {
		bg = p.CardHover
	}
	p.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(openInMenuIconSlotW).Shrink(0).Center().Children(func() {
				ui.Image(c, bmp).Size(openInMenuBitmapSize, openInMenuBitmapSize).Fit(ui.Contain)
			})
			ui.Text(c, title).FontSize(theme.FontTitle).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
			if selected {
				ui.Icon(c, icons.Check).Size(openInMenuCheckSize, openInMenuCheckSize).
					TextColor(p.Accent).Shrink(0)
			}
		})
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
}
