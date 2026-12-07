// market_filters.go 渲染 Electron 1:1 风格单行货架筛选条（「已安装」｜「全部分类」+ 各货架 + 溢出「更多」弹层）。
package market

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildTabFilterBar 按当前一级分类提取货架名并根据视口宽度自适应计算内联货架数后渲染筛选条。
func BuildTabFilterBar(c *ui.Context, p theme.Palette, st *stateext.HubState, installedLabel, allLabel, moreLabel, otherLabel string) {
	if st == nil {
		return
	}
	BuildTabFilterBarFor(c, p, st, stateext.NormalizeHubTab(st.ActiveTab), true, installedLabel, allLabel, moreLabel, otherLabel)
}

// BuildTabFilterBarFor 为指定一级分类渲染筛选条；interactive 为 false（滑轨退场层）时跳过共享句柄绑定与弹层渲染。
func BuildTabFilterBarFor(c *ui.Context, p theme.Palette, st *stateext.HubState, tab stateext.HubTab, interactive bool, installedLabel, allLabel, moreLabel, otherLabel string) {
	if st == nil {
		return
	}
	tab = stateext.NormalizeHubTab(tab)
	kind := coremarket.KindPlugin
	if tab == stateext.TabSkills {
		kind = coremarket.KindSkill
	} else if tab == stateext.TabConnectors {
		kind = coremarket.KindConnector
	}
	shelves := coremarket.Shelves(coremarket.EntriesByKind(st.Market.Catalog.Entries, kind))
	names := make([]string, 0, len(shelves))
	for _, s := range shelves {
		names = append(names, s.Category)
	}
	maxInline := 5
	if st.Market.LastWidth > 0 && st.Market.LastWidth < 760 {
		maxInline = 2
	} else if st.Market.LastWidth > 0 && st.Market.LastWidth < 960 {
		maxInline = 4
	}
	buildFilterBar(c, p, st, tab, names, installedLabel, allLabel, moreLabel, otherLabel, maxInline, interactive)
}

// BuildFilterBar 渲染单行筛选条：「已安装」（Blocks 图标）｜「全部分类」（LayoutGrid 图标）+ 货架签（超出收进「更多」）。
func BuildFilterBar(
	c *ui.Context, p theme.Palette, st *stateext.HubState, tab stateext.HubTab,
	shelves []string, installedLabel, allLabel, moreLabel, otherLabel string, maxInline int,
) {
	buildFilterBar(c, p, st, tab, shelves, installedLabel, allLabel, moreLabel, otherLabel, maxInline, true)
}

func buildFilterBar(
	c *ui.Context, p theme.Palette, st *stateext.HubState, tab stateext.HubTab,
	shelves []string, installedLabel, allLabel, moreLabel, otherLabel string, maxInline int, interactive bool,
) {
	if st == nil {
		return
	}
	cur := st.Market.FilterFor(tab)
	shown := shelves
	if len(shown) <= 1 {
		shown = nil
	}
	if maxInline < 1 {
		maxInline = 5
	}
	visible := shown
	var overflow []string
	if len(shown) > maxInline {
		visible = shown[:maxInline]
		overflow = shown[maxInline:]
	}
	nameOf := func(cat string) string {
		if cat == coremarket.UnfiledCategory {
			return otherLabel
		}
		return cat
	}

	ui.Row(c.Key("market-filters-" + string(tab))).FillWidth().AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
		buildFilterChip(c, p, "market-f-installed-"+string(tab), installedLabel, icons.Blocks, cur == stateext.FilterInstalled, func() {
			st.Market.ToggleFilter(tab, stateext.FilterInstalled)
		})
		ui.Box(c).Width(1).Height(16).Background(p.Line).Margin(0, theme.Space6).Shrink(0)
		buildFilterChip(c, p, "market-f-all-"+string(tab), allLabel, icons.LayoutGrid, cur == stateext.FilterAll, func() {
			st.Market.SetFilter(tab, stateext.FilterAll)
		})
		for _, cat := range visible {
			shelf := cat
			buildFilterChip(c, p, "market-f-shelf-"+string(tab)+"-"+shelf, nameOf(shelf), shelfIconFor(shelf), cur == shelf, func() {
				st.Market.ToggleFilter(tab, shelf)
			})
		}
		if len(overflow) > 0 {
			moreText := moreLabel
			moreIcon := icons.MoreHorizontal
			moreActive := false
			for _, cat := range overflow {
				if cur == cat {
					moreText = nameOf(cat)
					moreIcon = shelfIconFor(cat)
					moreActive = true
					break
				}
			}
			btn := ui.ButtonBase(c.Key("market-f-more-"+string(tab))).
				Height(theme.HeightForm).Padding(0, 14).Radius(16).
				Cursor(ui.CursorPointer).Label(moreText)
			if interactive {
				btn.Bind(&st.Market.MoreShelvesAnchor)
			}
			bg, fg, icFg, weight := ui.Transparent, p.InkMuted, p.Icon, theme.WeightRegular
			if moreActive {
				bg, fg, icFg, weight = p.CardHover, p.Ink, p.Ink, theme.WeightMedium
			} else if interactive && btn.Hovered() {
				bg, fg, icFg = p.CardHover.Alpha(0.6), p.Ink, p.Ink
			}
			p.Hover(btn.Background(bg))
			if interactive {
				btn.OnClick(func() { st.Market.ToggleMenu("more-shelves") })
			}
			moreHov := interactive && (btn.Hovered() || st.Market.OpenMenu == "more-shelves")
			btn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					action.AnimatedIcon(c, "market-f-more-ico-"+string(tab), moreIcon, 15, icFg, moreHov, p.Reduced)
					ui.Text(c, moreText).FontSize(marketFontLabel).FontWeight(weight).TextColor(fg).SingleLine()
					action.AnimatedIcon(c, "market-f-more-chev-"+string(tab), icons.ChevronDown, 13, p.IconMuted, moreHov, p.Reduced)
				})
			})
			if interactive && st.Market.OpenMenu == "more-shelves" {
				overlay.Popover(c, p, overlay.PopoverSpec{
					Key: "market-more-shelves-pop", AnchorHandle: st.Market.MoreShelvesAnchor,
					Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
					Width: overlay.PopoverWidthCompact, MaxHeight: overlay.PopoverMaxHeight,
					HandleEscape: true, OnClose: st.Market.CloseMenu,
					Body: func(_ ui.Element) {
						for _, cat := range overflow {
							shelf := cat
							overlay.MenuItem(c, p, overlay.MenuItemSpec{
								Key: "market-more-" + shelf, Title: nameOf(shelf), Icon: shelfIconFor(shelf), Selected: cur == shelf,
								OnClick: func() {
									st.Market.ToggleFilter(tab, shelf)
								},
							})
						}
					},
				})
			}
		}
	})
}

func buildFilterChip(c *ui.Context, p theme.Palette, key, label string, icon *ui.SVG, active bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Height(theme.HeightForm).Padding(0, 14).
		Radius(16).Cursor(ui.CursorPointer).Label(label)
	bg, fg, icFg, weight := ui.Transparent, p.InkMuted, p.Icon, theme.WeightRegular
	if active {
		bg, fg, icFg, weight = p.CardHover, p.Ink, p.Ink, theme.WeightMedium
	} else if btn.Hovered() {
		bg, fg, icFg = p.CardHover.Alpha(0.6), p.Ink, p.Ink
	}
	p.Hover(btn.Background(bg))
	btn.OnClick(onClick)
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			if icon != nil {
				action.AnimatedIcon(c, key+"-ico", icon, 15, icFg, btn.Hovered(), p.Reduced)
			}
			ui.Text(c, label).FontSize(marketFontLabel).FontWeight(weight).TextColor(fg).SingleLine()
		})
	})
}

// shelfIconFor 按货架名返回与 Electron SHELF_ICONS 一致的矢量图标，未匹配时回退 Shapes。
func shelfIconFor(name string) *ui.SVG {
	switch name {
	case "开发":
		return icons.Code2
	case "工作流":
		return icons.Workflow
	case "工具":
		return icons.Wrench
	case "连接":
		return icons.Cable
	case "外观":
		return icons.Paintbrush
	case "游戏":
		return icons.Gamepad2
	case "浏览器":
		return icons.Globe
	case "搜索":
		return icons.Search
	case "文档":
		return icons.FileText
	case "数据":
		return icons.Database
	case "设计":
		return icons.Palette
	case "办公":
		return icons.Briefcase
	case "协作":
		return icons.Users
	case "思考":
		return icons.Lightbulb
	case "科研":
		return icons.FlaskConical
	case "云与运维":
		return icons.Cloud
	case "安全":
		return icons.Shield
	case "媒体":
		return icons.Image
	case "本机":
		return icons.Monitor
	default:
		return icons.Shapes
	}
}

func buildDetailStewardSection(c *ui.Context, p theme.Palette, st *stateext.HubState, entry coremarket.Entry, installed bool, cb DetailCallbacks) {
	isCurrent := cb.StewardActivePluginID != "" && cb.StewardActivePluginID == entry.ID
	otherActive := cb.StewardActivePluginID != "" && !isCurrent
	statusText, statusTone := "未开启", display.BadgeNeutral
	if isCurrent {
		statusText, statusTone = "当前代管中", display.BadgeWarning
	} else if otherActive {
		holder := cb.StewardDisplayName
		if holder == "" {
			holder = cb.StewardActivePluginID
		}
		statusText, statusTone = "由 "+holder+" 代管", display.BadgeInfo
	}
	disabled := (!installed && !isCurrent) || (!isCurrent && cb.OnClaimSteward == nil) || (isCurrent && cb.OnStopSteward == nil)

	ui.Row(c.Key("market-detail-steward")).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space12).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icons.ShieldAlert).Size(18, 18).TextColor(p.Warning).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Text(c, "独占代管会话（Steward）").FontSize(marketFontLabel).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				display.Badge(c, p, display.BadgeSpec{Key: "market-detail-steward-status", Text: statusText, Tone: statusTone, Dot: true})
			})
			ui.Text(c, "安全边界：代管插件发起的转话一律标注为「来源未核实」，且代管期间永久禁用「以后不再问」永久授权；全局仅允许一个插件独占代管。").
				FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
			if !installed && !isCurrent {
				ui.Text(c, "请先安装该插件后再开启独占代管授权。").FontSize(theme.FontCaption).TextColor(p.InkFaint)
			}
		})
		swLabel := "开启独占代管"
		if isCurrent {
			swLabel = "停止独占代管"
		}
		buildStewardSwitch(c, p, "market-detail-steward-switch", swLabel, isCurrent, disabled, func() {
			if isCurrent {
				if cb.OnStopSteward != nil {
					cb.OnStopSteward()
					st.ActionError = ""
					st.ActionNotice = "已停止插件会话代管。"
				}
				return
			}
			st.OpenStewardConfirm(entry.ID, entry.Name)
		})
	})
}

func buildStewardSwitch(c *ui.Context, p theme.Palette, key, label string, checked, disabled bool, onToggle func()) {
	bg := p.Line
	if checked {
		bg = p.Warning
	}
	track := ui.ButtonBase(c.Key(key)).Width(38).Height(22).Padding(3).Radius(11).
		Label(label).Disabled(disabled)
	if !disabled {
		track.Cursor(ui.CursorPointer)
		if track.Hovered() {
			bg = bg.Alpha(0.86)
		}
		if onToggle != nil {
			track.OnClick(onToggle)
		}
	} else {
		track.Opacity(0.42)
	}
	p.Hover(track.Background(bg))
	track.Children(func() {
		row := ui.Row(c).Fill().AlignItems(ui.Center)
		if checked {
			row.Justify(ui.End)
		} else {
			row.Justify(ui.Start)
		}
		row.Children(func() {
			ui.Box(c).Size(16, 16).Radius(8).Background(p.Shell)
		})
	})
}

// BuildStewardConfirmDialog 渲染开启 Steward 独占代管前的二次确认弹窗，强制告知安全边界。
func BuildStewardConfirmDialog(c *ui.Context, p theme.Palette, st *stateext.HubState, onClaim func(pluginID string) error) {
	if st == nil || strings.TrimSpace(st.StewardConfirmPluginID) == "" {
		return
	}
	pid := st.StewardConfirmPluginID
	name := st.StewardConfirmName
	if name == "" {
		name = pid
	}
	overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
		BackdropKey:  "market-steward-confirm-backdrop",
		DialogKey:    "market-steward-confirm-dialog",
		Label:        "确认开启 Steward 独占代管",
		Width:        460,
		Icon:         icons.ShieldAlert,
		IconColor:    p.Warning,
		Title:        fmt.Sprintf("授权「%s」独占代管会话？", name),
		Detail:       "开启后该插件将独占接管会话调度，若已有其他插件代管将立即切换。\n• 代管转话一律标注为「来源未核实」\n• 代管期间永久禁用审批中的「以后不再问」永久授权",
		CancelKey:    "market-steward-confirm-cancel",
		CancelLabel:  "取消",
		ConfirmKey:   "market-steward-confirm-ok",
		ConfirmLabel: "确认开启代管",
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel:     st.CloseStewardConfirm,
		OnConfirm: func() {
			st.CloseStewardConfirm()
			if onClaim == nil {
				return
			}
			if err := onClaim(pid); err != nil {
				st.ActionError = err.Error()
				return
			}
			st.ActionError = ""
			st.ActionNotice = fmt.Sprintf("已授权「%s」独占代管会话。", name)
		},
	})
}

func detailHasObserveAll(entry coremarket.Entry, observeScope string) bool {
	if strings.EqualFold(strings.TrimSpace(observeScope), "all") {
		return true
	}
	for _, raw := range entry.Permissions {
		norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
		if norm == "observe:all" || norm == "observe=all" || norm == "session.observe" || norm == "sessions.observe" {
			return true
		}
	}
	return false
}

func detailHasManageSessions(entry coremarket.Entry, manageScope string) bool {
	if strings.EqualFold(strings.TrimSpace(manageScope), "sessions") {
		return true
	}
	for _, raw := range entry.Permissions {
		norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
		if norm == "manage:sessions" || norm == "manage=sessions" || norm == "session.manage" || norm == "sessions.manage" || norm == "steward" {
			return true
		}
	}
	return false
}
