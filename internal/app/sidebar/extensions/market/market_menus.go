// market_menus.go 实现插件市场页头右侧浅色全圆角胶囊连体按钮组（Arc ButtonGroup）与二级筛选栏辅助操作菜单。
package market

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildSecondaryFilterActions 在二级筛选条最右端渲染条件性辅助操作（「技能 › 已安装」的项目作用域切换与「全部更新」），
// 避免条件控件侵入顶部主工具条导致搜索框与刷新按钮横向跳动。
func BuildSecondaryFilterActions(st *stateext.HubState, tab stateext.HubTab, interactive bool, spec KindHeaderSpec) {
	if st == nil || !interactive {
		return
	}
	sig, _ := AcquireHubSignals(st)
	showProject := func() bool {
		if tab != stateext.TabSkills || spec.ShowProject == nil {
			return false
		}
		_ = sig.SkillsFilter.Get()
		_ = sig.Rev.Get()
		return spec.ShowProject()
	}
	showUpdateAll := func() bool {
		_ = sig.ActiveTab.Get()
		_ = sig.Rev.Get()
		if spec.OnUpdateAll == nil || spec.OutdatedCount == nil {
			return false
		}
		return spec.OutdatedCount() > 0
	}
	ui.Show(func() bool { return showProject() || showUpdateAll() }, func() {
		ui.Spacer().Style(s.MinWidth(theme.Space8))
		ui.Row().Key("market-filter-extras-"+string(tab)).Style(s.Align(s.Center), s.Gap(theme.Space8), s.NoShrink(true)).Children(func() {
			ui.Show(showProject, func() {
				buildProjectScopeButton(st, sig, spec)
			})
			ui.Show(showUpdateAll, func() {
				action.Button(action.ButtonSpec{
					Key:     "market-update-all",
					Label:   locales.ExtMarketUpdateAll,
					Icon:    icons.Download,
					Tone:    action.ToneAccent,
					Size:    action.SizeMD,
					OnClick: spec.OnUpdateAll,
				})
			})
		})
	})
}

// bindHubMenuOpen 为单个 MenuBase 触发器创建与 st.Market.OpenMenu 双向同步的开关信号。
func bindHubMenuOpen(st *stateext.HubState, sig *HubSignals, menuID string) *ui.Signal[bool] {
	openSig := ui.NewSignal(sig.OpenMenu.Peek() == menuID)
	syncing := false
	WatchAfterInit(sig.OpenMenu.Get, func(cur string) {
		if syncing {
			return
		}
		want := cur == menuID
		if openSig.Peek() != want {
			syncing = true
			openSig.Set(want)
			syncing = false
		}
	})
	WatchAfterInit(openSig.Get, func(open bool) {
		if syncing {
			return
		}
		syncing = true
		if open {
			if st.Market.OpenMenu != menuID {
				st.Market.OpenMenu = menuID
				sig.SyncFromState()
			}
		} else if st.Market.OpenMenu == menuID {
			st.Market.CloseMenu()
			sig.SyncFromState()
		}
		syncing = false
	})
	return openSig
}

func buildProjectScopeButton(st *stateext.HubState, sig *HubSignals, spec KindHeaderSpec) {
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	projects := func() []stateext.ProjectOption {
		if spec.Projects != nil {
			return spec.Projects()
		}
		return nil
	}
	openSig := bindHubMenuOpen(st, sig, "project")
	menuOpenFn := openSig.Get
	type scopeSnap struct {
		label  string
		isProj bool
	}
	scopeMemo := ui.NewMemo(func() scopeSnap {
		_ = sig.SelectedProjectPath.Get()
		_ = sig.Rev.Get()
		if chosen := st.Market.ResolveProject(projects()); chosen != nil {
			return scopeSnap{label: chosen.Name, isProj: true}
		}
		return scopeSnap{label: readLabel(spec.PersonalLabel), isProj: false}
	})
	btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:      "market-project-scope",
		Label:    labelReader(spec.PersonalLabel),
		Ref:      &st.Market.ProjectMenuAnchor,
		Tone:     primitive.ToneOutline,
		Radius:   primitive.RadiusBtn,
		Height:   theme.HeightForm,
		MaxWidth: 240,
		Padding:  s.Padding(0, theme.Space12),
		Active:   menuOpenFn,
		Expanded: menuOpenFn,
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
				ui.DynamicOn(func() bool { return scopeMemo.Get().isProj }, func(isProj bool) {
					ic := icons.Monitor
					if isProj {
						ic = icons.Folder
					}
					ui.Icon(ic).Style(s.Width(14), s.Height(14), s.TextColor(inkMuted), s.NoShrink(true))
				})
				ui.Text(func() string { return scopeMemo.Get().label }).Style(s.FontSize(marketFontLabel), s.TextColor(ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				action.DropdownChevron("market-project-chev", menuOpenFn, 13, inkFaint)
			})
		},
	})

	scopedPal, hasScoped := theme.Scoped()
	m := btn.MenuBase(openSig)
	// 因为 MenuBase 会将 RoleButton 改写为 RoleMenuButton，所以显式保持 RoleButton + HasPopup(PopupMenu) 以兼容既有无障碍契约。
	btn.Role(ui.RoleButton).HasPopup(ui.PopupMenu)

	renderPopup := func(panel ui.Element) {
		panel.Label(labelReader(spec.PersonalLabel))
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key:       "market-project-popover",
			Anchor:    btn,
			Align:     overlay.AlignEnd,
			Width:     overlay.PopoverWidthCompact,
			MaxHeight: overlay.PopoverMaxHeight,
		}, func() {
			ui.DynamicOn(locales.ActiveLocale, func(_ string) {
				list := ui.Untrack(projects)
				chosen := st.Market.ResolveProject(list)
				personalTitle := ui.Untrack(func() string { return readLabel(spec.PersonalLabel) })
				projectsTitle := ui.Untrack(func() string { return readLabel(spec.ProjectsLabel) })
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
						Key:              "market-proj-personal",
						Title:            personalTitle,
						Icon:             icons.Monitor,
						Selected:         func() bool { return chosen == nil },
						ReserveCheckSlot: true,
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
						overlay.StyleMenuSeparator(m.Separator())
						overlay.MenuSection("market-proj-sec", projectsTitle, 4)
						for _, proj := range list {
							pr := proj
							overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
								Key:              "market-proj-" + pr.ID,
								Title:            pr.Name,
								Icon:             icons.Folder,
								Selected:         func() bool { return chosen != nil && chosen.Path == pr.Path },
								ReserveCheckSlot: true,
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
			})
		})
	}

	m.Popup(func(panel ui.Element) {
		// 因为 MenuBase 弹层回调在独立 layer 根执行、脱离外层 theme.With 作用域，所以这里透传局部主题快照。
		if hasScoped {
			theme.With(scopedPal, func() { renderPopup(panel) })
			return
		}
		renderPopup(panel)
	}, overlay.MenuPopupPlacement(overlay.AlignEnd, false))
}

func primaryMenuIDForTab(tab stateext.HubTab) string {
	switch stateext.NormalizeHubTab(tab) {
	case stateext.TabSkills:
		return "add-skill"
	case stateext.TabConnectors:
		return "add-connector"
	default:
		return "new-plugin"
	}
}

// buildKindActionButtonGroup 渲染复刻 Arc UI 的浅色全圆角胶囊连体按钮组（[+ 主动作 | ⌄ 更多菜单]），
// 外壳常驻不重建，跨页签切换时主分段文案原地执行交叉微升换字动效并锁定最小宽保证几何零跳动。
func buildKindActionButtonGroup(st *stateext.HubState, sig *HubSignals, spec KindHeaderSpec) {
	var groupAnchor ui.Element
	activeMenuID := func() string { return primaryMenuIDForTab(sig.ActiveTab.Get()) }
	menuOpenFn := func() bool {
		open := sig.OpenMenu.Get()
		return open != "" && open == activeMenuID()
	}
	primaryLabel := func() string {
		switch sig.ActiveTab.Get() {
		case stateext.TabSkills:
			if v := readLabel(spec.AddSkillLabel); v != "" {
				return v
			}
			return locales.ExtAddSkillLabel()
		case stateext.TabConnectors:
			if v := readLabel(spec.AddConnectorLabel); v != "" {
				return v
			}
			return locales.ExtAddConnector()
		default:
			return locales.ExtMarketNewPlugin()
		}
	}
	toggleCurrentMenu := func() {
		st.Market.ToggleMenu(primaryMenuIDForTab(sig.ActiveTab.Peek()))
		sig.SyncFromState()
	}

	action.ButtonGroup(action.ButtonGroupSpec{
		Key:      "market-primary-action-group",
		Variant:  action.ButtonGroupOutline,
		Pill:     true,
		Height:   theme.HeightLG,
		PadX:     theme.Space12,
		FontSize: marketFontLabel,
		Anchor:   &groupAnchor,
		Segments: []action.ButtonGroupSegment{
			{
				ID:       "primary",
				Key:      "market-primary-action-seg",
				Label:    primaryLabel,
				Icon:     func() *ui.SVG { return icons.Plus },
				IconSize: 14,
				MinWidth: marketPrimaryActionMinW,
				OnClick: func() {
					switch sig.ActiveTab.Peek() {
					case stateext.TabConnectors:
						st.Market.CloseMenu()
						sig.SyncFromState()
						if spec.OnAddConnector != nil {
							spec.OnAddConnector()
						}
					default:
						toggleCurrentMenu()
					}
				},
			},
		},
		Menu: &action.ButtonGroupMenuTrigger{
			Key:      "market-primary-action-more",
			Label:    locales.CommonMoreActions,
			Open:     menuOpenFn,
			OnToggle: toggleCurrentMenu,
		},
	})

	// 同步三类菜单锚点，选用 PopoverWidthPanel（300px）完整呈现副说明避免末尾省略号截断。
	overlay.Popover(overlay.PopoverSpec{
		Key:          "market-primary-action-popover",
		Open:         menuOpenFn,
		Anchor:       groupAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        overlay.PopoverWidthPanel,
		HandleEscape: true,
		OnClose:      WithSync(st.Market.CloseMenu, sig.SyncFromState),
		Body: func(_ ui.Element) {
			ui.DynamicOn(func() string {
				return locales.ActiveLocale() + "|" + string(sig.ActiveTab.Get()) + "|" + sig.ConnectorsFilter.Get()
			}, func(_ string) {
				tab := ui.Untrack(sig.ActiveTab.Get)
				switch tab {
				case stateext.TabSkills:
					buildAddSkillMenuItems(st, sig, spec)
				case stateext.TabConnectors:
					buildAddConnectorMenuItems(st, sig, spec)
				default:
					buildNewPluginMenuItems(st, sig, spec)
				}
			})
		},
	})
}

func buildAddSkillMenuItems(st *stateext.HubState, sig *HubSignals, spec KindHeaderSpec) {
	writeTitle := ui.Untrack(func() string { return readLabel(spec.WriteSkillLabel) })
	writeSub := ui.Untrack(func() string { return readLabel(spec.WriteSkillDetail) })
	openTitle := ui.Untrack(func() string { return readLabel(spec.OpenSkillDirLabel) })
	openSub := ui.Untrack(func() string { return readLabel(spec.OpenSkillDirDetail) })
	if spec.OnWriteSkill != nil {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: "market-skill-write-ai", Title: writeTitle, Subtitle: writeSub,
			Icon: icons.Sparkles,
			OnClick: func() {
				st.Market.CloseMenu()
				sig.SyncFromState()
				spec.OnWriteSkill()
			},
		})
	}
	if spec.OnOpenSkillDir != nil {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: "market-skill-open-dir", Title: openTitle, Subtitle: openSub,
			Icon: icons.FolderOpen,
			OnClick: func() {
				st.Market.CloseMenu()
				sig.SyncFromState()
				spec.OnOpenSkillDir()
			},
		})
	}
	appendManageSourcesMenuItem(st, sig, spec)
}

func buildAddConnectorMenuItems(st *stateext.HubState, sig *HubSignals, spec KindHeaderSpec) {
	msgs := locales.In(ui.Untrack(locales.ActiveLocale))
	addTitle := ui.Untrack(func() string { return readLabel(spec.AddConnectorLabel) })
	if addTitle == "" {
		addTitle = msgs.ExtAddConnector()
	}
	if spec.OnAddConnector != nil {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: "market-connector-add-new", Title: addTitle, Icon: icons.Plus,
			OnClick: func() {
				st.Market.CloseMenu()
				sig.SyncFromState()
				spec.OnAddConnector()
			},
		})
	}
	curFilter := ui.Untrack(sig.ConnectorsFilter.Get)
	if spec.OnToggleConnectorFilter != nil {
		title := msgs.ExtFilterInstalled()
		icon := icons.CheckCircle
		if curFilter == stateext.FilterInstalled {
			title = msgs.ExtFilterAll()
			icon = icons.Store
		}
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: "market-connector-toggle-filter", Title: title, Icon: icon,
			OnClick: func() {
				st.Market.CloseMenu()
				sig.SyncFromState()
				spec.OnToggleConnectorFilter()
			},
		})
	}
	appendManageSourcesMenuItem(st, sig, spec)
}

func buildNewPluginMenuItems(st *stateext.HubState, sig *HubSignals, spec KindHeaderSpec) {
	msgs := locales.In(ui.Untrack(locales.ActiveLocale))
	if spec.OnCreatePlugin != nil {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: "market-plugin-write-ai", Title: msgs.ExtMarketWritePluginWithAI(), Subtitle: msgs.ExtMarketWritePluginWithAIDesc(), Icon: icons.Sparkles,
			OnClick: func() {
				st.Market.CloseMenu()
				sig.SyncFromState()
				spec.OnCreatePlugin()
			},
		})
	}
	if spec.OnPickLocalPlugin != nil {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: "market-plugin-upload-local", Title: msgs.ExtMarketUploadLocal(), Subtitle: msgs.ExtMarketUploadLocalDesc(), Icon: icons.FolderOpen,
			OnClick: func() {
				st.Market.CloseMenu()
				sig.SyncFromState()
				spec.OnPickLocalPlugin()
			},
		})
	}
	appendManageSourcesMenuItem(st, sig, spec)
}

func appendManageSourcesMenuItem(st *stateext.HubState, sig *HubSignals, spec KindHeaderSpec) {
	if spec.OnOpenSources == nil {
		return
	}
	msgs := locales.In(ui.Untrack(locales.ActiveLocale))
	overlay.MenuSeparator()
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:      "market-manage-sources",
		Title:    msgs.ExtMarketManageSources(),
		Subtitle: msgs.ExtMarketManageSourcesDesc(),
		Icon:     icons.Globe,
		OnClick: func() {
			st.Market.CloseMenu()
			sig.SyncFromState()
			spec.OnOpenSources()
		},
	})
}
