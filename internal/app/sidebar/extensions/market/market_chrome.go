// market_chrome.go 实现 Electron 1:1 风格的「插件市场」窗口顶行面包屑、
// 大标题字分类页头（插件 / 技能 / 连接器）、独立搜索框、项目/添加弹出菜单与单行货架筛选条。
package market

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var marketKindTabColorAnim = ui.Animation{
	Duration:  200 * time.Millisecond,
	Ease:      ui.CubicBezier(0.165, 0.84, 0.44, 1),
	NonMotion: true,
}

// 插件市场字阶（主分类页签对齐全站独立页 FontH1=20，详情标题=21，正文=14，辅助=13，说明=12）。
const (
	marketFontDisplay float32 = theme.FontH1
	marketFontHeading float32 = 21
	marketFontLabel   float32 = theme.FontTitle
	marketFontDetail  float32 = theme.FontControl
	marketFontCaption float32 = theme.FontCaption
)

// KindHeaderSpec 配置「插件市场」页头的三类文案、右侧工具栏动作与回调。
type KindHeaderSpec struct {
	TabPluginsLabel    string
	TabSkillsLabel     string
	TabConnectorsLabel string
	SearchPlaceholder  string
	ClearSearchLabel   string
	RefreshLabel       string
	AddSkillLabel      string
	AddConnectorLabel  string
	PersonalLabel      string
	ProjectsLabel      string
	WriteSkillLabel    string
	WriteSkillDetail   string
	OpenSkillDirLabel  string
	OpenSkillDirDetail string

	Projects       []stateext.ProjectOption
	LoadingCatalog bool
	ShowRefresh    bool
	ShowProject    bool
	ShowAddSkill   bool
	ShowAddConn    bool
	ShowNewPlugin  bool
	OutdatedCount  int

	OnSelectTab       func(tab stateext.HubTab)
	OnRefresh         func()
	OnSelectProject   func(path string)
	OnWriteSkill      func()
	OnOpenSkillDir    func()
	OnAddConnector    func()
	OnCreatePlugin    func()
	OnPickLocalPlugin func()
	OnUpdateAll       func()
}

// BuildBreadcrumbs 绘制窗口顶行（或无顶栏兜底）面包屑：「插件市场 › 分类 [› 名称]」。
func BuildBreadcrumbs(c *ui.Context, p theme.Palette, st *stateext.HubState, rootLabel, tabLabel, leafLabel string) {
	if st == nil {
		return
	}
	crumbs := st.Breadcrumbs(rootLabel, tabLabel, leafLabel)
	ui.Row(c.Key("market-breadcrumbs")).AlignItems(ui.Center).Gap(theme.Space4).MinWidth(0).Children(func() {
		for i, crumb := range crumbs {
			if i > 0 {
				ui.Icon(c, icons.Chevron).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
			}
			if i == len(crumbs)-1 {
				ui.Text(c, crumb.Label).FontSize(marketFontLabel).FontWeight(theme.WeightRegular).
					TextColor(p.Ink).SingleLine().MaxWidth(320)
				continue
			}
			item := crumb
			btn := ui.ButtonBase(c.Key("market-crumb-"+item.ID)).Height(theme.HeightCompact).
				Padding(0, theme.Space8).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(item.Label)
			bg, fg := ui.Transparent, p.InkMuted
			if btn.Hovered() {
				bg, fg = p.CardHover, p.Ink
			}
			p.Hover(btn.Background(bg))
			btn.OnClick(func() {
				st.Market.CloseDetail()
				if item.ID == "root" {
					st.SetTab(stateext.TabPlugins)
					return
				}
				st.SetTab(item.TargetTab)
				if item.DrillCollectionID == "" {
					st.ExitCollection()
				}
			})
			btn.Children(func() {
				ui.Text(c, item.Label).FontSize(marketFontLabel).FontWeight(theme.WeightRegular).TextColor(fg).SingleLine()
			})
		}
	})
}

// BuildKindHeader 渲染 Electron KindTabs 大标题字页头（插件 / 技能 / 连接器）与右端工具条。
func BuildKindHeader(c *ui.Context, p theme.Palette, st *stateext.HubState, spec KindHeaderSpec) {
	tabs := []struct {
		id    stateext.HubTab
		label string
	}{
		{stateext.TabPlugins, spec.TabPluginsLabel},
		{stateext.TabSkills, spec.TabSkillsLabel},
		{stateext.TabConnectors, spec.TabConnectorsLabel},
	}

	ui.Row(c.Key("market-kind-header")).FillWidth().Wrap().AlignItems(ui.Center).
		Gap(theme.Space16).Padding(theme.Space20, 0, theme.Space16, 0).Children(func() {
		ui.Row(c.Key("market-kind-tabs")).AlignItems(ui.Center).Gap(theme.Space20).Shrink(0).Children(func() {
			for _, t := range tabs {
				tab := t
				active := st.ActiveTab == tab.id
				btn := ui.ButtonBase(c.Key("market-kind-tab-"+string(tab.id))).
					Padding(theme.Space2, 0).Cursor(ui.CursorPointer).Label(tab.label)
				targetFg := p.InkFaint
				if active {
					targetFg = p.Ink
				} else if btn.Hovered() || btn.Pressed() {
					targetFg = p.InkMuted
				}
				fg := p.AnimateColor(btn, "market-kind-tab-fg", targetFg, marketKindTabColorAnim)
				theme.ApplyPressMotion(btn, btn.Pressed(), p.Reduced)
				btn.OnClick(func() {
					st.SetTab(tab.id)
					if spec.OnSelectTab != nil {
						spec.OnSelectTab(tab.id)
					}
				})
				btn.Children(func() {
					ui.Text(c, tab.label).FontSize(marketFontDisplay).FontWeight(theme.WeightSemibold).TextColor(fg).SingleLine()
				})
			}
		})

		ui.Spacer(c).MinWidth(theme.Space8)

		ui.Row(c.Key("market-kind-trailing")).AlignItems(ui.Center).Gap(theme.Space8).Shrink(0).Children(func() {
			buildSearchField(c, p, st, spec.SearchPlaceholder, spec.ClearSearchLabel)
			if spec.ShowProject {
				buildProjectScopeButton(c, p, st, spec)
			}
			if spec.ShowRefresh && spec.OnRefresh != nil {
				action.IconButton(c, p, action.IconSpec{
					Key: "market-refresh", Icon: icons.RefreshCw, Label: spec.RefreshLabel, Tooltip: spec.RefreshLabel,
					Size: theme.HeightForm, IconSize: 14, Radius: p.RBtn, Tone: action.IconToneMuted,
					OnClick: func() {
						st.ActionError = ""
						st.ActionNotice = ""
						spec.OnRefresh()
					},
				})
			}
			if spec.ShowAddSkill {
				buildAddSkillButton(c, p, st, spec)
			}
			if spec.ShowAddConn && spec.OnAddConnector != nil {
				action.Button(c, p, action.ButtonSpec{
					Key: "market-add-connector", Label: spec.AddConnectorLabel, Icon: icons.Plus,
					Tone: action.TonePrimary, Size: action.SizeXL,
					OnClick: func() {
						st.Market.CloseMenu()
						spec.OnAddConnector()
					},
				})
			}
			if spec.OutdatedCount > 0 && spec.OnUpdateAll != nil {
				action.Button(c, p, action.ButtonSpec{
					Key: "market-update-all", Label: "全部更新", Icon: icons.Download,
					Tone: action.ToneAccent, Size: action.SizeXL,
					OnClick: spec.OnUpdateAll,
				})
			}
			if spec.ShowNewPlugin && (spec.OnCreatePlugin != nil || spec.OnPickLocalPlugin != nil) {
				buildNewPluginButton(c, p, st, spec)
			}
		})
	})
}

func buildSearchField(c *ui.Context, p theme.Palette, st *stateext.HubState, placeholder, clearLabel string) {
	tab := st.ActiveTab
	queryPtr := st.QueryPtr(tab)
	handle := st.SearchHandleFor(tab)
	focusPtr := st.FocusFieldPtr(tab)
	focusTag := stateext.SearchFocusTag(tab)

	box := ui.Row(c.Key("ext-search-box-"+string(tab))).Width(220).Height(theme.HeightLG).
		Padding(0, theme.Space12).Gap(theme.Space6).Radius(p.RBtn).
		Background(p.Card.Alpha(theme.Lerp(0.7, 0.55, p.DarkMix))).AlignItems(ui.Center)
	border := p.LineSoft
	if handle.Focused(c) {
		border = p.Accent.Alpha(0.55)
	} else if box.Hovered() {
		border = p.Line
	}
	p.HoverWith(box.Border(1, border), motion.FieldFocus())

	box.Children(func() {
		ui.Icon(c, icons.Search).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
		in := ui.TextInputBase(c.Key("ext-search-input-"+string(tab)), queryPtr).
			Bind(handle).FocusBind(focusPtr, focusTag).
			Label(placeholder).Placeholder(placeholder).PlaceholderColor(p.InkFaint).
			FontSize(marketFontLabel).TextColor(p.Ink).Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods == 0 && k.Key == ui.KeyEscape {
				*focusPtr = ""
				return true
			}
			return false
		})
		if *queryPtr != "" {
			action.IconButton(c, p, action.IconSpec{
				Key: "ext-search-clear-" + string(tab), Icon: icons.Close, Label: clearLabel,
				Size: 18, IconSize: 11, Radius: p.RSM,
				OnClick: func() {
					*queryPtr = ""
					*focusPtr = focusTag
				},
			})
		}
	})
}

func buildProjectScopeButton(c *ui.Context, p theme.Palette, st *stateext.HubState, spec KindHeaderSpec) {
	chosen := st.Market.ResolveProject(spec.Projects)
	label := spec.PersonalLabel
	ic := icons.Monitor
	if chosen != nil {
		label = chosen.Name
		ic = icons.Folder
	}
	btn := ui.ButtonBase(c.Key("market-project-scope")).Bind(&st.Market.ProjectMenuAnchor).
		Height(theme.HeightForm).MaxWidth(240).Padding(0, theme.Space12).Radius(p.RBtn).
		Cursor(ui.CursorPointer).Label(label)
	bg, border := ui.Transparent, p.Line
	if st.Market.OpenMenu == "project" || btn.Hovered() {
		bg = p.CardHover
	}
	p.Hover(btn.Background(bg).Border(1, border))
	btn.OnClick(func() { st.Market.ToggleMenu("project") })
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).MinWidth(0).Children(func() {
			ui.Icon(c, ic).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
			ui.Text(c, label).FontSize(marketFontLabel).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
			ui.Icon(c, icons.ChevronDown).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
		})
	})

	if st.Market.OpenMenu == "project" {
		overlay.Popover(c, p, overlay.PopoverSpec{
			Key: "market-project-popover", AnchorHandle: st.Market.ProjectMenuAnchor,
			Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
			Width: overlay.PopoverWidthDefault, MaxHeight: overlay.PopoverMaxHeight,
			HandleEscape: true, OnClose: st.Market.CloseMenu,
			Body: func(_ ui.Element) {
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key: "market-proj-personal", Title: spec.PersonalLabel, Icon: icons.Monitor,
					Selected: chosen == nil,
					OnClick: func() {
						st.Market.SelectedProjectPath = ""
						st.Market.CloseMenu()
						if spec.OnSelectProject != nil {
							spec.OnSelectProject("")
						}
					},
				})
				if len(spec.Projects) > 0 {
					overlay.MenuSeparator(c, p)
					overlay.MenuSection(c, p, "market-proj-sec", spec.ProjectsLabel, 4)
					for _, proj := range spec.Projects {
						pr := proj
						overlay.MenuItem(c, p, overlay.MenuItemSpec{
							Key: "market-proj-" + pr.ID, Title: pr.Name, Icon: icons.Folder,
							Selected: chosen != nil && chosen.Path == pr.Path,
							OnClick: func() {
								st.Market.SelectedProjectPath = pr.Path
								st.Market.CloseMenu()
								if spec.OnSelectProject != nil {
									spec.OnSelectProject(pr.Path)
								}
							},
						})
					}
				}
			},
		})
	}
}

func buildAddSkillButton(c *ui.Context, p theme.Palette, st *stateext.HubState, spec KindHeaderSpec) {
	btn := ui.ButtonBase(c.Key("market-add-skill")).Bind(&st.Market.AddSkillMenuAnchor).
		Height(theme.HeightLG).Padding(0, theme.Space16).Radius(p.RBtn).
		Cursor(ui.CursorPointer).Label(spec.AddSkillLabel)
	bg := p.Ink
	if btn.Hovered() {
		bg = p.Ink.Alpha(0.88)
	}
	p.Hover(btn.Background(bg))
	btn.OnClick(func() { st.Market.ToggleMenu("add-skill") })
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Icon(c, icons.Plus).Size(14, 14).TextColor(p.Shell).Shrink(0)
			ui.Text(c, spec.AddSkillLabel).FontSize(marketFontLabel).FontWeight(theme.WeightMedium).TextColor(p.Shell).SingleLine()
		})
	})

	if st.Market.OpenMenu == "add-skill" {
		overlay.Popover(c, p, overlay.PopoverSpec{
			Key: "market-add-skill-popover", AnchorHandle: st.Market.AddSkillMenuAnchor,
			Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
			Width: overlay.PopoverWidthWide, HandleEscape: true, OnClose: st.Market.CloseMenu,
			Body: func(_ ui.Element) {
				if spec.OnWriteSkill != nil {
					overlay.MenuItem(c, p, overlay.MenuItemSpec{
						Key: "market-skill-write-ai", Title: spec.WriteSkillLabel, Subtitle: spec.WriteSkillDetail,
						Icon: icons.Sparkles,
						OnClick: func() {
							st.Market.CloseMenu()
							spec.OnWriteSkill()
						},
					})
				}
				if spec.OnOpenSkillDir != nil {
					overlay.MenuItem(c, p, overlay.MenuItemSpec{
						Key: "market-skill-open-dir", Title: spec.OpenSkillDirLabel, Subtitle: spec.OpenSkillDirDetail,
						Icon: icons.FolderOpen,
						OnClick: func() {
							st.Market.CloseMenu()
							spec.OnOpenSkillDir()
						},
					})
				}
			},
		})
	}
}

func buildNewPluginButton(c *ui.Context, p theme.Palette, st *stateext.HubState, spec KindHeaderSpec) {
	btn := ui.ButtonBase(c.Key("market-create-plugin")).Bind(&st.NewPluginMenuAnchor).
		Height(theme.HeightLG).Padding(0, theme.Space16).Radius(p.RBtn).Cursor(ui.CursorPointer).Label("新建插件")
	bg := p.Ink
	if btn.Hovered() {
		bg = p.Ink.Alpha(0.88)
	}
	p.Hover(btn.Background(bg))
	btn.OnClick(func() { st.Market.ToggleMenu("new-plugin") })
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Icon(c, icons.Plus).Size(14, 14).TextColor(p.Shell).Shrink(0)
			ui.Text(c, "新建插件").FontSize(marketFontLabel).FontWeight(theme.WeightMedium).TextColor(p.Shell).SingleLine()
			ui.Icon(c, icons.ChevronDown).Size(13, 13).TextColor(p.Shell.Alpha(0.75)).Shrink(0)
		})
	})
	if st.Market.OpenMenu != "new-plugin" {
		return
	}
	overlay.Popover(c, p, overlay.PopoverSpec{
		Key: "market-new-plugin-popover", AnchorHandle: st.NewPluginMenuAnchor,
		Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
		Width: overlay.PopoverWidthWide, HandleEscape: true, OnClose: st.Market.CloseMenu,
		Body: func(_ ui.Element) {
			if spec.OnCreatePlugin != nil {
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key: "market-plugin-write-ai", Title: "让 Agent 写一个", Subtitle: "新建对话并预填 $plume-plugin 技能引导", Icon: icons.Sparkles,
					OnClick: func() { st.Market.CloseMenu(); spec.OnCreatePlugin() },
				})
			}
			if spec.OnPickLocalPlugin != nil {
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key: "market-plugin-upload-local", Title: "从本地上传", Subtitle: "选择本地 v2 插件目录并审阅权限与 SHA-256 指纹", Icon: icons.FolderOpen,
					OnClick: func() { st.Market.CloseMenu(); spec.OnPickLocalPlugin() },
				})
			}
		},
	})
}
