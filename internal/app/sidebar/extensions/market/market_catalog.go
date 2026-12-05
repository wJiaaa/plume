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
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// CatalogCallbacks 聚合市场目录列表卡片触发的打开详情与一键安装回调。
type CatalogCallbacks struct {
	OnOpenDetail func(entry coremarket.Entry)
	OnInstall    func(entry coremarket.Entry)
	OnBrowseAll  func()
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
	_, installed := snap.IsInstalled(item.ID)
	outdated := snap.IsOutdated(item)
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
				buildCatalogCardAction(c, p, item, installed, outdated, busy, cb.OnInstall, cb.OnOpenDetail)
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
	installed, outdated, busy bool,
	onInstall func(coremarket.Entry), onOpen func(coremarket.Entry),
) {
	if !installed {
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

	if outdated && item.CanDirectInstall() {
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
