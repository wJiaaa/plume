// market_menus.go 实现插件市场页头右侧的下拉菜单按钮（项目作用域切换、添加技能与新建插件菜单）。
package market

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildProjectScopeButton(p theme.Palette, st *stateext.HubState, sig *HubSignals, spec KindHeaderSpec) {
	projects := func() []stateext.ProjectOption {
		if spec.ProjectsFunc != nil {
			return spec.ProjectsFunc()
		}
		return spec.Projects
	}
	menuOpenFn := func() bool { return sig.OpenMenu.Get() == "project" }
	btn := ui.ButtonBase().Key("market-project-scope").Ref(&st.Market.ProjectMenuAnchor).Style(
		s.Height(theme.HeightForm), s.MaxWidth(240), s.Padding(0, theme.Space12),
		s.Radius(p.RBtn), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
		s.BorderWidth(1), s.BorderColor(p.Line),
		s.Hover(s.Background(p.CardHover)), s.When(menuOpenFn, s.Background(p.CardHover)),
		theme.HoverAttr(p.Animating),
	).Label(spec.PersonalLabel)
	btn.OnClick(func() {
		st.Market.ToggleMenu("project")
		sig.SyncFromState()
	})
	btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
			ui.Dynamic(func() {
				_ = sig.SelectedProjectPath.Get()
				_ = sig.Rev.Get()
				chosen := st.Market.ResolveProject(projects())
				label, ic := spec.PersonalLabel, icons.Monitor
				if chosen != nil {
					label, ic = chosen.Name, icons.Folder
				}
				ui.Icon(ic).Style(s.Width(14), s.Height(14), s.TextColor(p.InkMuted), s.NoShrink(true))
				ui.Text(label).Style(s.FontSize(marketFontLabel), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			})
			action.DropdownChevron("market-project-chev", menuOpenFn, 13, p.InkFaint, p.Reduced)
		})
	})

	overlay.PopoverHost(p, menuOpenFn, overlay.PopoverHostOptions{}, func() {
		list := projects()
		chosen := st.Market.ResolveProject(list)
		overlay.Popover(p, overlay.PopoverSpec{
			Key: "market-project-popover", Anchor: st.Market.ProjectMenuAnchor,
			Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
			Width: overlay.PopoverWidthDefault, MaxHeight: overlay.PopoverMaxHeight,
			HandleEscape: true, OnClose: func() { st.Market.CloseMenu(); sig.SyncFromState() },
			Body: func(_ ui.Element) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					overlay.MenuItem(p, overlay.MenuItemSpec{
						Key: "market-proj-personal", Title: spec.PersonalLabel, Icon: icons.Monitor,
						Selected: chosen == nil, ReserveCheckSlot: true,
						OnClick: func() {
							st.Market.SelectedProjectPath = ""
							st.Market.CloseMenu()
							sig.SyncFromState()
							if spec.OnSelectProject != nil {
								spec.OnSelectProject("")
							}
						},
					})
					if len(list) > 0 {
						overlay.MenuSeparator(p)
						overlay.MenuSection(p, "market-proj-sec", spec.ProjectsLabel, 4)
						for _, proj := range list {
							pr := proj
							overlay.MenuItem(p, overlay.MenuItemSpec{
								Key: "market-proj-" + pr.ID, Title: pr.Name, Icon: icons.Folder,
								Selected: chosen != nil && chosen.Path == pr.Path, ReserveCheckSlot: true,
								OnClick: func() {
									st.Market.SelectedProjectPath = pr.Path
									st.Market.CloseMenu()
									sig.SyncFromState()
									if spec.OnSelectProject != nil {
										spec.OnSelectProject(pr.Path)
									}
								},
							})
						}
					}
				})
			},
		})
	})
}

func buildDarkMenuButton(
	p theme.Palette, st *stateext.HubState, sig *HubSignals,
	key, menuID, label string, showChevron bool, anchorRef *ui.Element, body func(ui.Element),
) {
	btn := ui.ButtonBase().Key(key).Ref(anchorRef).Style(
		s.Height(theme.HeightLG), s.Padding(0, theme.Space16), s.Radius(p.RBtn),
		s.Cursor(s.CursorPointer), s.Background(p.Ink),
		s.Hover(s.Background(p.Ink.Alpha(0.88))), theme.HoverAttr(p.Animating),
	).Label(label)
	btn.OnClick(func() {
		st.Market.ToggleMenu(menuID)
		sig.SyncFromState()
	})
	btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Icon(icons.Plus).Style(s.Width(14), s.Height(14), s.TextColor(p.Shell), s.NoShrink(true))
			ui.Text(label).Style(s.FontSize(marketFontLabel), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Shell), s.SingleLine(true))
			if showChevron {
				action.DropdownChevron(key+"-chev", func() bool { return sig.OpenMenu.Get() == menuID }, 13, p.Shell.Alpha(0.75), p.Reduced)
			}
		})
	})
	overlay.Popover(p, overlay.PopoverSpec{
		Key: key + "-popover", Open: func() bool { return sig.OpenMenu.Get() == menuID }, Anchor: *anchorRef,
		Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
		Width: overlay.PopoverWidthWide, HandleEscape: true,
		OnClose: func() { st.Market.CloseMenu(); sig.SyncFromState() },
		Body:    body,
	})
}

func buildAddSkillButton(p theme.Palette, st *stateext.HubState, sig *HubSignals, spec KindHeaderSpec) {
	buildDarkMenuButton(p, st, sig, "market-add-skill", "add-skill", spec.AddSkillLabel, false, &st.Market.AddSkillMenuAnchor, func(_ ui.Element) {
		if spec.OnWriteSkill != nil {
			overlay.MenuItem(p, overlay.MenuItemSpec{
				Key: "market-skill-write-ai", Title: spec.WriteSkillLabel, Subtitle: spec.WriteSkillDetail,
				Icon: icons.Sparkles,
				OnClick: func() {
					st.Market.CloseMenu()
					sig.SyncFromState()
					spec.OnWriteSkill()
				},
			})
		}
		if spec.OnOpenSkillDir != nil {
			overlay.MenuItem(p, overlay.MenuItemSpec{
				Key: "market-skill-open-dir", Title: spec.OpenSkillDirLabel, Subtitle: spec.OpenSkillDirDetail,
				Icon: icons.FolderOpen,
				OnClick: func() {
					st.Market.CloseMenu()
					sig.SyncFromState()
					spec.OnOpenSkillDir()
				},
			})
		}
	})
}

func buildNewPluginButton(p theme.Palette, st *stateext.HubState, sig *HubSignals, spec KindHeaderSpec) {
	buildDarkMenuButton(p, st, sig, "market-create-plugin", "new-plugin", "新建插件", true, &st.NewPluginMenuAnchor, func(_ ui.Element) {
		if spec.OnCreatePlugin != nil {
			overlay.MenuItem(p, overlay.MenuItemSpec{
				Key: "market-plugin-write-ai", Title: "让 Agent 写一个", Subtitle: "新建对话并预填 $plume-plugin 技能引导", Icon: icons.Sparkles,
				OnClick: func() {
					st.Market.CloseMenu()
					sig.SyncFromState()
					spec.OnCreatePlugin()
				},
			})
		}
		if spec.OnPickLocalPlugin != nil {
			overlay.MenuItem(p, overlay.MenuItemSpec{
				Key: "market-plugin-upload-local", Title: "从本地上传", Subtitle: "选择本地 v2 插件目录并审阅权限与 SHA-256 指纹", Icon: icons.FolderOpen,
				OnClick: func() {
					st.Market.CloseMenu()
					sig.SyncFromState()
					spec.OnPickLocalPlugin()
				},
			})
		}
	})
}
