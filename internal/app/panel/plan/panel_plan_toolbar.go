// panel_plan_toolbar.go 渲染计划面板固定顶栏、多计划下拉切换弹层与外部应用打开菜单。
package plan

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildPlanToolbar(
	tab *state.PanelTab,
	revTick func() uint64,
	extMenuOpen *ui.Signal[bool],
	extMenuEl *ui.Element,
	bump func(),
	p theme.Palette,
	m locales.Messages,
) {
	tabID := tab.Id
	ui.Row().Key(fmt.Sprintf("plan-bar-%d", tabID)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Height(36),
		s.Padding(0, 10, 0, 12), s.Gap(6), s.Align(s.Center),
		s.Background(p.Shell), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
	).Children(func() {
		ui.Dynamic(func() {
			_ = revTick()
			openNow := extMenuOpen.Get()
			st := tab.Plan
			if st == nil {
				return
			}
			_, _, totalChoices := a.syncPlanMetadata(st)

			ui.Icon(icons.FileText).Style(s.Width(13), s.Height(13), s.TextColor(p.Accent), s.NoShrink(true))
			label := st.Title
			if strings.TrimSpace(label) == "" {
				label = filepath.Base(st.FilePath)
			}
			if label == "" {
				label = m.PlanPanelTab()
			}
			if totalChoices > 1 {
				baseBg := s.Transparent
				if st.PickerOpen {
					baseBg = p.CardHover
				}
				btn := ui.ButtonBase().Key(fmt.Sprintf("plan-picker-btn-%d", tabID)).Ref(&st.PickerBtnHandle).
					Label(label).Tooltip(st.FilePath).
					Style(
						s.Padding(3, 6), s.Radius(p.RSM), s.Cursor(s.CursorPointer),
						s.Background(baseBg), s.Hover(s.Background(p.CardHover)),
						theme.HoverAttr(p.Animating),
					)
				btn.Children(func() {
					ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true))
						action.DropdownChevron(fmt.Sprintf("plan-picker-chev-%d", tabID), st.PickerOpen, 11, p.InkFaint, p.Reduced)
					})
				})
				btn.OnClick(func() {
					st.PickerOpen = !st.PickerOpen
					bump()
				})
			} else {
				ui.Text(label).Tooltip(st.FilePath).Style(
					s.FontSize(12.5), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true), s.NoShrink(true),
				)
			}

			if st.FilePath != "" {
				ui.Text(kit.ShortenHomePath(st.FilePath)).Tooltip(st.FilePath).Style(
					s.FontSize(11.5), s.TextColor(p.InkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
			} else {
				ui.Spacer().Style(s.MinWidth(4))
			}

			if st.FilePath != "" {
				openTip := m.PlanOpenExternalTip()
				if pref := strings.TrimSpace(a.Prefs.PreferredEditor); pref != kit.PreferredEditorReveal {
					if ed, ok := kit.PreferredEditorCachedFor(pref); ok {
						openTip = m.MdContextOpenInEditor(ed.Name)
					}
				}
				filePath := st.FilePath
				ui.Row().Key(fmt.Sprintf("plan-ext-grp-%d", tabID)).Style(s.NoShrink(true), s.Align(s.Center), s.Gap(1)).Children(func() {
					action.IconButton(p, action.IconSpec{
						Key:        fmt.Sprintf("plan-ext-%d", tabID),
						Icon:       icons.ExternalLink,
						Label:      openTip,
						Tooltip:    openTip,
						Size:       24,
						IconSize:   12.5,
						Radius:     p.RBtn,
						ShrinkZero: true,
						OnClick:    func() { a.openPlanFileExternal(filePath) },
					})
					kit.IconButton(p, kit.IconButtonSpec{
						Key:         fmt.Sprintf("plan-ext-menu-%d", tabID),
						Icon:        icons.ChevronDown,
						Label:       "切换外部应用",
						Tooltip:     "切换外部应用",
						Size:        20,
						IconSize:    11,
						Radius:      p.RBtn,
						Active:      openNow,
						Expanded:    openNow,
						HasExpanded: true,
						NoTooltip:   openNow,
						Ref:         extMenuEl,
						OnClick:     func() { extMenuOpen.Set(!extMenuOpen.Peek()) },
					})
				})
			}

			srcTip := m.PlanViewSourceTip()
			if st.ShowSource {
				srcTip = m.PlanViewDocumentTip()
			}
			action.IconButton(p, action.IconSpec{
				Key:        fmt.Sprintf("plan-src-toggle-%d", tabID),
				Icon:       icons.FileCode,
				Label:      srcTip,
				Tooltip:    srcTip,
				Size:       24,
				IconSize:   12.5,
				Radius:     p.RBtn,
				Active:     st.ShowSource,
				ShrinkZero: true,
				OnClick: func() {
					st.ShowSource = !st.ShowSource
					bump()
				},
			})
		})
	})
}

func (a *view) buildPlanPickerPopover(
	tab *state.PanelTab,
	revTick func() uint64,
	bump func(),
	p theme.Palette,
	m locales.Messages,
) {
	st := tab.Plan
	if st == nil {
		return
	}
	tabID := tab.Id
	kit.Popover(p, kit.PopoverSpec{
		Key:       fmt.Sprintf("plan-picker-%d", tabID),
		Anchor:    st.PickerBtnHandle,
		Placement: kit.PopoverBottom,
		Align:     kit.PopoverAlignStart,
		Width:     kit.PopoverWidthWide,
		Label:     m.PlanPanelTab(),
		OnClose: func() {
			st.PickerOpen = false
			bump()
		},
		Body: func(_ ui.Element) {
			ui.Dynamic(func() {
				_ = revTick()
				pending, _, _ := a.syncPlanMetadata(st)
				if pending != nil && pending.PlanPayload != nil {
					pp := pending.PlanPayload
					reqID := pending.Req.ID
					label := pp.Title
					if strings.TrimSpace(label) == "" {
						label = m.PlanPanelTab()
					}
					kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
						Key:      fmt.Sprintf("plan-pick-pending-%d", tabID),
						Icon:     icons.FileText,
						Title:    label,
						Selected: st.RequestID != "" && st.RequestID == reqID,
						OnClick: func() {
							st.Title = pp.Title
							st.FilePath = pp.File
							st.Markdown = pp.Plan
							st.RequestID = reqID
							st.Loading = false
							st.ResetScroll()
							st.PickerOpen = false
							a.loadPlanContentIfNeeded(st)
							bump()
						},
					})
				}
				for idx, item := range st.Plans {
					pl := item
					kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
						Key:      fmt.Sprintf("plan-pick-%d-%d", tabID, idx),
						Icon:     icons.FileText,
						Title:    pl.Title,
						Selected: st.RequestID == "" && pl.File == st.FilePath,
						OnClick: func() {
							st.Title = pl.Title
							st.FilePath = pl.File
							st.Markdown = pl.Plan
							st.RequestID = ""
							st.Loading = false
							st.ResetScroll()
							st.PickerOpen = false
							a.loadPlanContentIfNeeded(st)
							bump()
						},
					})
				}
			})
		},
	})
}

func (a *view) openPlanFileExternal(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	pref := strings.TrimSpace(a.Prefs.PreferredEditor)
	if pref != kit.PreferredEditorReveal {
		if ed, ok := kit.PreferredEditorFor(pref); ok {
			if err := kit.OpenPathInEditor(ed, path, 0); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			return
		}
	}
	if err := mygo.Shell.OpenPath(path); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

func (a *view) buildPlanExternalAppMenu(
	tabID int,
	filePath string,
	anchor *ui.Element,
	open *ui.Signal[bool],
	p theme.Palette,
	m locales.Messages,
) {
	editors := kit.DetectInstalledEditors()
	pref := strings.TrimSpace(a.Prefs.PreferredEditor)
	var anchorEl ui.Element
	if anchor != nil {
		anchorEl = *anchor
	}
	kit.Popover(p, kit.PopoverSpec{
		Key:       fmt.Sprintf("plan-ext-pop-%d", tabID),
		Anchor:    anchorEl,
		Placement: kit.PopoverBottom,
		Align:     kit.PopoverAlignEnd,
		Width:     200,
		Role:      ui.RoleMenu,
		Label:     "切换外部应用",
		OnClose:   func() { open.Set(false) },
		Body: func(_ ui.Element) {
			for _, item := range editors {
				ed := item
				kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
					Key:      fmt.Sprintf("plan-ext-ed-%d-%s", tabID, ed.ID),
					Icon:     icons.ExternalLink,
					Title:    ed.Name,
					Selected: pref == ed.ID,
					OnClick: func() {
						open.Set(false)
						a.Prefs.PreferredEditor = ed.ID
						a.SavePreferences()
						if err := kit.OpenPathInEditor(ed, filePath, 0); err != nil {
							a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
						}
					},
				})
			}
			kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
				Key:      fmt.Sprintf("plan-ext-sys-%d", tabID),
				Icon:     icons.FileText,
				Title:    m.PreviewOpenDefault(),
				Selected: pref == "",
				OnClick: func() {
					open.Set(false)
					if err := mygo.Shell.OpenPath(filePath); err != nil {
						a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					}
				},
			})
			kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
				Key:   fmt.Sprintf("plan-ext-reveal-%d", tabID),
				Icon:  icons.FolderOpen,
				Title: kit.PreferredEditorRevealLabel(m),
				OnClick: func() {
					open.Set(false)
					mygo.Shell.ShowItemInFolder(filePath)
				},
			})
		},
	})
}
