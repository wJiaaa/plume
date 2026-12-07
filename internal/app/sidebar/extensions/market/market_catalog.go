// market_catalog.go 渲染 Electron 风格在线市场目录卡片（1/2/3 列网格、右上角 +/安装/已安装状态、
// 2 行截断说明与贴底作者/技能数/货架元信息）以及分货架与平铺网格视图。
package market

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// CatalogCallbacks 聚合市场目录列表卡片触发的打开详情、一键安装回调以及本机插件来源/运行态快照。
type CatalogCallbacks struct {
	OnOpenDetail  func(entry coremarket.Entry)
	OnInstall     func(entry coremarket.Entry)
	OnBrowseAll   func()
	PluginSources []coremarket.ResolvedPluginSource
	PluginMeta    map[string]stateext.InstalledPluginMeta
}

// CountOutdatedEntries 统计目录快照中存在可用更新的已安装条目数量。
func CountOutdatedEntries(snap coremarket.CatalogSnapshot) int {
	return CountOutdatedEntriesForSources(snap, nil)
}

// BuildCatalogView 根据当前分类（插件按货架分节；技能/连接器平铺网格）渲染市场目录。
func BuildCatalogView(
	c *ui.Context, p theme.Palette, st *stateext.HubState,
	tab stateext.HubTab, cols int, entries []coremarket.Entry, query string,
	otherLabel string, cb CatalogCallbacks,
) {
	snap := st.Market.Catalog
	if errMsg := strings.TrimSpace(snap.CatalogError); errMsg != "" {
		ui.Box(c.Key("market-catalog-err-wrap")).FillWidth().Padding(theme.Space12, 0, 0, 0).Children(func() {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key: "market-catalog-err", Tone: feedback.BannerWarning, Icon: icons.TriangleAlert,
				Detail: "无法连接在线目录，当前显示已缓存条目：" + errMsg,
			})
		})
	}

	if st.Market.CatalogLoading && !snap.Loaded && len(entries) == 0 {
		ui.Box(c.Key("market-catalog-loading")).FillWidth().Padding(theme.Space24, 0, 0, 0).Children(func() {
			feedback.EmptyState(c, p, feedback.EmptySpec{
				Key: "market-loading-state", Icon: icons.Store, Title: "正在读取在线目录…",
				Subtitle: "正在连接插件市场索引，稍后将展示可安装的技能合集与连接器。",
			})
		})
		return
	}

	filter := st.Market.FilterFor(tab)
	filtered := make([]coremarket.Entry, 0, len(entries))
	for _, e := range entries {
		if filter != stateext.FilterAll && filter != stateext.FilterInstalled && e.EffectiveCategory() != filter {
			continue
		}
		if !coremarket.MatchesQuery(e, query) {
			continue
		}
		filtered = append(filtered, e)
	}

	if len(filtered) == 0 {
		title := "该分类暂无可展示条目"
		sub := "请稍后点击刷新重试，或切换到「已安装」查看本机项目。"
		if strings.TrimSpace(query) != "" {
			title = "没有匹配的结果"
			sub = fmt.Sprintf("搜索关键词：%q", strings.TrimSpace(query))
		}
		ui.Box(c.Key("market-catalog-empty-wrap")).FillWidth().Padding(theme.Space20, 0, 0, 0).Children(func() {
			feedback.EmptyState(c, p, feedback.EmptySpec{
				Key: "market-catalog-empty", Icon: icons.Store, Title: title, Subtitle: sub,
			})
		})
		return
	}

	// 插件分类在「全部分类」时按货架分节，技能与连接器分类平铺一张 1/2/3 列网格（完全对齐 Electron market.tsx）。
	if tab == stateext.TabPlugins && filter == stateext.FilterAll {
		shelves := coremarket.Shelves(filtered)
		ui.Column(c.Key("market-plugin-shelves")).FillWidth().Gap(theme.Space24).Padding(theme.Space20, 0, 0, 0).Children(func() {
			for _, shelf := range shelves {
				title := shelf.Category
				if title == coremarket.UnfiledCategory {
					title = otherLabel
				}
				items := shelf.Entries
				ui.Column(c.Key("market-shelf-" + shelf.Category)).FillWidth().Children(func() {
					BuildShelfHeader(c, p, "market-shelf-hd-"+shelf.Category, title, len(items), "", false, nil)
					BuildCardGrid(c, "market-shelf-grid-"+shelf.Category, cols, len(items), func(idx int) {
						BuildCatalogCard(c, p, items[idx], snap, st.Market.Icons[items[idx].IconURL], st.Market.BusyEntryID, otherLabel, cb)
					})
				})
			}
		})
		return
	}

	ui.Box(c.Key("market-flat-grid-wrap")).FillWidth().Padding(theme.Space20, 0, 0, 0).Children(func() {
		BuildCardGridWindowed(
			c, "market-flat-grid-"+string(tab)+"-"+filter, cols, len(filtered),
			st.HubScroll.Y, st.Market.ScrollContentTop, st.Market.ScrollContentReady, st.Market.ScrollViewH,
			func(idx int) {
				BuildCatalogCard(c, p, filtered[idx], snap, st.Market.Icons[filtered[idx].IconURL], st.Market.BusyEntryID, otherLabel, cb)
			},
		)
	})
}

// BuildCatalogCard 绘制单张市场目录卡片（40×40 真实 PNG Logo 或彩底首字母、单行标题、动作按钮、2 行截断说明与贴底元信息）。
func BuildCatalogCard(
	c *ui.Context, p theme.Palette, entry coremarket.Entry,
	snap coremarket.CatalogSnapshot, logo *ui.Bitmap, busyID string, otherLabel string, cb CatalogCallbacks,
) {
	item := entry
	itemState := ResolveCatalogItemState(snap, item, cb.PluginSources, cb.PluginMeta)
	busy := busyID == item.ID

	card := ui.Row(c.Key("market-card-"+item.ID)).FillWidth().Height(124).
		Padding(theme.Space12, theme.Space12+2).Gap(theme.Space12).
		Radius(p.RCard).AlignItems(ui.Start)
	bg, border := CardSurfaceColors(p, card.Hovered(), false)
	p.Hover(card.Background(bg).Border(1, border))

	card.Children(func() {
		BuildEntryIcon(c, p, item.Name, logo, 40, p.RBtn, false)

		ui.Column(c).Grow(1).MinWidth(0).FillHeight().Gap(theme.Space4).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).MinHeight(26).Children(func() {
				titleBtn := ui.ButtonBase(c.Key("market-card-open-" + item.ID)).Grow(1).MinWidth(0).
					Cursor(ui.CursorPointer).Label(item.Name)
				titleBtn.OnClick(func() {
					if cb.OnOpenDetail != nil {
						cb.OnOpenDetail(item)
					}
				})
				titleBtn.Children(func() {
					ui.Text(c, item.Name).FontSize(marketFontLabel).FontWeight(theme.WeightMedium).
						TextColor(p.Ink).SingleLine().FillWidth()
				})
				buildCatalogCardAction(c, p, item, itemState, busy, cb.OnInstall, cb.OnOpenDetail)
			})

			desc := strings.TrimSpace(item.Description)
			if desc == "" {
				desc = "暂无说明"
			}
			descBtn := ui.ButtonBase(c.Key("market-card-desc-" + item.ID)).FillWidth().Cursor(ui.CursorPointer).Label(item.Name)
			descBtn.OnClick(func() {
				if cb.OnOpenDetail != nil {
					cb.OnOpenDetail(item)
				}
			})
			descBtn.Children(func() {
				ui.Text(c, desc).FontSize(marketFontDetail).LineHeight(1.48).
					TextColor(p.InkMuted).MaxLines(2).FillWidth()
			})

			ui.Spacer(c).MinHeight(theme.Space4)
			buildCatalogCardFooter(c, p, item, otherLabel)
		})
	})
}

func buildCatalogCardAction(
	c *ui.Context, p theme.Palette, item coremarket.Entry,
	st CatalogItemState, busy bool,
	onInstall func(coremarket.Entry), onOpen func(coremarket.Entry),
) {
	if !st.Installed {
		if !item.CanDirectInstall() {
			action.Button(c, p, action.ButtonSpec{
				Key: "market-card-view-" + item.ID, Label: "查看", Tone: action.ToneOutline, Size: action.SizeSM,
				OnClick: func() {
					if onOpen != nil {
						onOpen(item)
					}
				},
			})
			return
		}
		if item.Kind == coremarket.KindSkill {
			action.IconButton(c, p, action.IconSpec{
				Key: "market-card-plus-" + item.ID, Icon: icons.Plus, Label: "安装 " + item.Name, Tooltip: "安装",
				Size: theme.HeightSM, IconSize: 13.5, Radius: p.RSM, Tone: action.IconToneSubtle, Disabled: busy,
				OnClick: func() {
					if onInstall != nil {
						onInstall(item)
					}
				},
			})
			return
		}
		lbl := "安装"
		if busy {
			lbl = "安装中…"
		}
		action.Button(c, p, action.ButtonSpec{
			Key: "market-card-install-" + item.ID, Label: lbl, Tone: action.ToneOutline, Size: action.SizeSM, Disabled: busy,
			OnClick: func() {
				if onInstall != nil {
					onInstall(item)
				}
			},
		})
		return
	}

	if st.CanUpdate {
		lbl := "更新"
		if busy {
			lbl = "更新中…"
		}
		action.Button(c, p, action.ButtonSpec{
			Key: "market-card-update-" + item.ID, Label: lbl, Tone: action.ToneAccent, Size: action.SizeSM, Disabled: busy,
			OnClick: func() {
				if onInstall != nil {
					onInstall(item)
				}
			},
		})
		return
	}

	if st.Failed {
		ui.Row(c).AlignItems(ui.Center).Shrink(0).Height(theme.HeightSM).Children(func() {
			ui.Text(c, "加载失败").FontSize(marketFontCaption).TextColor(p.Danger).SingleLine()
		})
		return
	}
	if st.PendingTrust {
		ui.Row(c).AlignItems(ui.Center).Shrink(0).Height(theme.HeightSM).Children(func() {
			ui.Text(c, "待授权").FontSize(marketFontCaption).TextColor(p.Warning).SingleLine()
		})
		return
	}
	if st.Disabled {
		ui.Row(c).AlignItems(ui.Center).Shrink(0).Height(theme.HeightSM).Children(func() {
			ui.Text(c, "已停用").FontSize(marketFontCaption).TextColor(p.InkFaint).SingleLine()
		})
		return
	}
	if originLbl := CatalogOriginLabel(st.Origin); originLbl != "" {
		tone, outlined := display.BadgeInfo, false
		if st.Origin == coremarket.OriginBuiltin {
			tone, outlined = display.BadgeNeutral, true
		}
		ui.Row(c).AlignItems(ui.Center).Shrink(0).Height(theme.HeightSM).Children(func() {
			display.Badge(c, p, display.BadgeSpec{Text: originLbl, Tone: tone, Outlined: outlined, FontSize: theme.FontCaption})
		})
		return
	}

	ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).Shrink(0).Height(theme.HeightSM).Children(func() {
		ui.Icon(c, icons.Check).Size(11, 11).TextColor(p.InkFaint).Shrink(0)
		ui.Text(c, "已安装").FontSize(marketFontCaption).TextColor(p.InkFaint).SingleLine()
	})
}

func buildCatalogCardFooter(c *ui.Context, p theme.Palette, item coremarket.Entry, otherLabel string) {
	if item.Kind == coremarket.KindSkill {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
			if item.SkillsCount > 0 {
				ui.Row(c).AlignItems(ui.Center).Gap(3).Shrink(0).Children(func() {
					ui.Icon(c, icons.Layers).Size(11, 11).TextColor(p.InkFaint).Shrink(0)
					ui.Text(c, fmt.Sprintf("%d 技能", item.SkillsCount)).FontSize(marketFontCaption).TextColor(p.InkFaint).SingleLine()
				})
			}
			if item.Author != "" {
				ui.Row(c).AlignItems(ui.Center).Gap(3).MinWidth(0).Shrink(1).Children(func() {
					ui.Icon(c, icons.User).Size(11, 11).TextColor(p.InkFaint).Shrink(0)
					ui.Text(c, item.Author).FontSize(marketFontCaption).TextColor(p.InkFaint).SingleLine()
				})
			}
			if cat := strings.TrimSpace(item.Category); cat != "" && cat != coremarket.UnfiledCategory {
				ui.Text(c, cat).FontSize(marketFontCaption).TextColor(p.InkFaint).SingleLine().Shrink(0)
			}
		})
		return
	}
	if item.Author != "" || (item.Category != "" && item.Category != coremarket.UnfiledCategory) {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			if item.Author != "" {
				ui.Text(c, item.Author).FontSize(marketFontCaption).TextColor(p.InkFaint).SingleLine().Shrink(1)
			}
			if cat := strings.TrimSpace(item.Category); cat != "" && cat != coremarket.UnfiledCategory && cat != otherLabel {
				ui.Text(c, cat).FontSize(marketFontCaption).TextColor(p.InkFaint).SingleLine().Shrink(0)
			}
		})
	}
}

// RuntimeDisplayLabel 将清单运行轨道键归一化为可读徽标文案（Node / Native）。
func RuntimeDisplayLabel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case coremarket.RuntimeNode:
		return "Node"
	case coremarket.RuntimeNativeBin:
		return "Native"
	default:
		return strings.TrimSpace(raw)
	}
}

// PluginSourceCardCallbacks 聚合已安装插件来源卡片触发的详情跳转与本地卸载回调。
type PluginSourceCardCallbacks struct {
	OnOpenDetail     func(id string)
	OnUninstallLocal func(pluginID string) error
}

// BuildPluginSourceCard 渲染已安装插件来源卡片，支持点击进入详情页，对本地上传插件提供卸载本地版（及恢复市场版）操作按钮。
func BuildPluginSourceCard(
	c *ui.Context, p theme.Palette, st *stateext.HubState,
	src coremarket.ResolvedPluginSource, cb PluginSourceCardCallbacks,
) {
	originText := "市场"
	switch src.Origin {
	case coremarket.OriginLocal:
		originText = "本地"
	case coremarket.OriginEnvPath:
		originText = "开发路径"
	case coremarket.OriginBuiltin:
		originText = "内置"
	}
	shadowsMarket := false
	for _, sh := range src.Shadows {
		if strings.HasPrefix(sh, string(coremarket.OriginMarket)+":") {
			shadowsMarket = true
			break
		}
	}

	id := src.ID
	card := ui.Row(c.Key("ext-plugin-src-"+id)).FillWidth().FillHeight().MinHeight(92).
		Padding(theme.Space12, theme.Space12+2).Gap(theme.Space12).Radius(p.RCard).AlignItems(ui.Start)
	bg, border := CardSurfaceColors(p, card.Hovered(), false)
	p.Hover(card.Background(bg).Border(1, border))
	card.Children(func() {
		BuildEntryIcon(c, p, id, st.Market.IconForEntryOrID(id, src.Dir, ""), 40, p.RBtn, false)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				titleBtn := ui.ButtonBase(c.Key("ext-plugin-src-open-" + id)).Grow(1).MinWidth(0).Label(id)
				if cb.OnOpenDetail != nil {
					titleBtn.Cursor(ui.CursorPointer).OnClick(func() { cb.OnOpenDetail(id) })
				}
				titleBtn.Children(func() {
					ui.Text(c, id).Font("monospace").FontSize(theme.FontTitle).
						FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine().FillWidth()
				})
				display.Badge(c, p, display.BadgeSpec{Text: originText, Tone: display.BadgeInfo})
				if shadowsMarket {
					display.Badge(c, p, display.BadgeSpec{Text: "覆盖市场版", Tone: display.BadgeWarning})
				}
			})
			detail := src.Dir
			if src.SDKCompat.Notice != "" {
				detail = src.SDKCompat.Notice
			}
			if detail != "" {
				if cb.OnOpenDetail != nil {
					descBtn := ui.ButtonBase(c.Key("ext-plugin-src-desc-" + id)).FillWidth().
						Cursor(ui.CursorPointer).Label("查看详情 " + id)
					descBtn.OnClick(func() { cb.OnOpenDetail(id) })
					descBtn.Children(func() {
						ui.Text(c, detail).FontSize(theme.FontControl).TextColor(p.InkFaint).MaxLines(2).FillWidth()
					})
				} else {
					ui.Text(c, detail).FontSize(theme.FontControl).TextColor(p.InkFaint).MaxLines(2)
				}
			}
			if src.Origin == coremarket.OriginLocal && cb.OnUninstallLocal != nil {
				btnLabel, btnIcon := "卸载本地版", icons.Trash2
				if shadowsMarket {
					btnLabel, btnIcon = "卸载本地版并恢复市场版", icons.RotateCcw
				}
				ui.Row(c).FillWidth().Padding(theme.Space4, 0, 0, 0).Children(func() {
					action.Button(c, p, action.ButtonSpec{
						Key: "ext-plugin-uninstall-local-" + id, Label: btnLabel, Icon: btnIcon,
						Tone: action.ToneDangerOutline, Size: action.SizeSM,
						OnClick: func() {
							if err := cb.OnUninstallLocal(id); err != nil {
								st.ActionError = err.Error()
							}
						},
					})
				})
			}
		})
	})
}
