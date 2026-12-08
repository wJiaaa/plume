// market_catalog.go 渲染 Electron 风格在线市场目录卡片（1/2/3 列网格、右上角 +/安装/已安装状态、
// 2 行截断说明与贴底作者/技能数/货架元信息）以及分货架与窗口化平铺网格视图。
package market

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// CatalogCallbacks 聚合市场目录列表卡片触发的打开详情、一键安装、本机插件来源/运行态快照与可选 1.0 响应式读源。
type CatalogCallbacks struct {
	OnOpenDetail  func(entry coremarket.Entry)
	OnInstall     func(entry coremarket.Entry)
	OnBrowseAll   func()
	PluginSources []coremarket.ResolvedPluginSource
	PluginMeta    map[string]stateext.InstalledPluginMeta

	// 可选 1.0 响应式读源：非空时优先于静态字段与参数使用。
	EntriesFunc       func() []coremarket.Entry
	ColsFunc          func() int
	QueryFunc         func() string
	PluginSourcesFunc func() []coremarket.ResolvedPluginSource
	PluginMetaFunc    func() map[string]stateext.InstalledPluginMeta
}

// CountOutdatedEntries 统计目录快照中存在可用更新的已安装条目数量。
func CountOutdatedEntries(snap coremarket.CatalogSnapshot) int {
	return CountOutdatedEntriesForSources(snap, nil)
}

// BuildCatalogView 根据当前分类（插件按货架分节；技能/连接器窗口化平铺网格）响应式渲染市场目录。
func BuildCatalogView(
	p theme.Palette, st *stateext.HubState,
	tab stateext.HubTab, cols int, entries []coremarket.Entry, query string,
	otherLabel string, cb CatalogCallbacks,
) {
	if st == nil {
		return
	}
	sig, _ := AcquireHubSignals(st)
	filterSig := sig.FilterSignal(tab)
	querySig := sig.QuerySignal(tab)

	readCols := func() int {
		if cb.ColsFunc != nil {
			if c := cb.ColsFunc(); c > 0 {
				return c
			}
		}
		if cols > 0 {
			return cols
		}
		return GridColsForWidth(sig.ViewWidth.Get() - 48)
	}
	readEntries := func() []coremarket.Entry {
		if cb.EntriesFunc != nil {
			return cb.EntriesFunc()
		}
		return entries
	}
	readQuery := func() string {
		if cb.QueryFunc != nil {
			return cb.QueryFunc()
		}
		if q := querySig.Get(); q != "" || query == "" {
			return q
		}
		return query
	}

	ui.Column().Key("market-catalog-root-" + string(tab)).Style(s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool {
			_ = sig.Rev.Get()
			return strings.TrimSpace(st.Market.Catalog.CatalogError) != ""
		}, func() {
			ui.Dynamic(func() {
				_ = sig.Rev.Get()
				if errMsg := strings.TrimSpace(st.Market.Catalog.CatalogError); errMsg != "" {
					ui.Box().Key("market-catalog-err-wrap").Style(s.Width(s.Fill), s.Padding(theme.Space12, 0, 0, 0)).Children(func() {
						feedback.Banner(p, feedback.BannerSpec{
							Key: "market-catalog-err", Tone: feedback.BannerWarning, Icon: icons.TriangleAlert,
							Detail: "无法连接在线目录，当前显示已缓存条目：" + errMsg,
						})
					})
				}
			})
		})

		ui.Dynamic(func() {
			_ = sig.Rev.Get()
			filter := filterSig.Get()
			q := readQuery()
			curCols := readCols()
			allEntries := readEntries()
			snap := st.Market.Catalog

			if st.Market.CatalogLoading && !snap.Loaded && len(allEntries) == 0 {
				ui.Box().Key("market-catalog-loading").Style(s.Width(s.Fill), s.Padding(theme.Space24, 0, 0, 0)).Children(func() {
					feedback.EmptyState(p, feedback.EmptySpec{
						Key: "market-loading-state", Icon: icons.Store, Title: "正在读取在线目录…",
						Subtitle: "正在连接插件市场索引，稍后将展示可安装的技能合集与连接器。",
					})
				})
				return
			}

			filtered := filterCatalogEntries(allEntries, filter, q)
			if len(filtered) == 0 {
				title := "该分类暂无可展示条目"
				sub := "请稍后点击刷新重试，或切换到「已安装」查看本机项目。"
				if strings.TrimSpace(q) != "" {
					title = "没有匹配的结果"
					sub = fmt.Sprintf("搜索关键词：%q", strings.TrimSpace(q))
				}
				ui.Box().Key("market-catalog-empty-wrap").Style(s.Width(s.Fill), s.Padding(theme.Space20, 0, 0, 0)).Children(func() {
					feedback.EmptyState(p, feedback.EmptySpec{
						Key: "market-catalog-empty", Icon: icons.Store, Title: title, Subtitle: sub,
					})
				})
				return
			}

			// 插件分类在「全部分类」时按货架分节，技能与连接器分类平铺一张 1/2/3 列窗口化网格。
			if tab == stateext.TabPlugins && filter == stateext.FilterAll {
				shelves := coremarket.Shelves(filtered)
				ui.Column().Key("market-plugin-shelves").Style(s.Width(s.Fill), s.Gap(theme.Space24), s.Padding(theme.Space20, 0, 0, 0)).Children(func() {
					for _, shelf := range shelves {
						title := shelf.Category
						if title == coremarket.UnfiledCategory {
							title = otherLabel
						}
						items := shelf.Entries
						ui.Column().Key("market-shelf-" + shelf.Category).Style(s.Width(s.Fill)).Children(func() {
							BuildShelfHeader(p, "market-shelf-hd-"+shelf.Category, title, len(items), "", false, nil)
							BuildCardGrid("market-shelf-grid-"+shelf.Category, curCols, len(items), func(idx int) {
								BuildCatalogCard(p, items[idx], snap, st.Market.Icons[items[idx].IconURL], st.Market.BusyEntryID, otherLabel, cb)
							})
						})
					}
				})
				return
			}

			ui.Box().Key("market-flat-grid-wrap").Style(s.Width(s.Fill), s.Padding(theme.Space20, 0, 0, 0)).Children(func() {
				BuildCardGridWindowed(CardGridWindowSpec{
					Key:         "market-flat-grid-" + string(tab) + "-" + filter,
					Cols:        curCols,
					Count:       len(filtered),
					ScrollState: st.HubScrollState(),
					ViewHeightFunc: func() float32 {
						return sig.ScrollViewH.Get()
					},
					ContentTopFunc: func() (float32, bool) {
						return sig.ScrollContentTop.Get(), sig.ScrollContentReady.Get()
					},
					Render: func(idx int) {
						BuildCatalogCard(p, filtered[idx], snap, st.Market.Icons[filtered[idx].IconURL], st.Market.BusyEntryID, otherLabel, cb)
					},
				})
			})
		})
	})
}

func filterCatalogEntries(entries []coremarket.Entry, filter, query string) []coremarket.Entry {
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
	return filtered
}

// BuildCatalogCard 绘制单张市场目录卡片（40×40 真实 PNG Logo 或官方高清图、单行标题、动作按钮、2 行截断说明与贴底元信息）。
func BuildCatalogCard(
	p theme.Palette, entry coremarket.Entry,
	snap coremarket.CatalogSnapshot, logo *ui.Bitmap, busyID string, otherLabel string, cb CatalogCallbacks,
) {
	item := entry
	sources := cb.PluginSources
	if cb.PluginSourcesFunc != nil {
		sources = cb.PluginSourcesFunc()
	}
	meta := cb.PluginMeta
	if cb.PluginMetaFunc != nil {
		meta = cb.PluginMetaFunc()
	}
	itemState := ResolveCatalogItemState(snap, item, sources, meta)
	busy := busyID == item.ID

	card := ui.Row().Key("market-card-"+item.ID).Style(
		s.Width(s.Fill), s.Height(defaultMarketGridRowH),
		s.Padding(theme.Space12, theme.Space12+2), s.Gap(theme.Space12),
		s.Radius(p.RCard), s.Align(s.Start),
		CardInteractiveStyle(p, false),
	)

	card.Children(func() {
		BuildEntryIcon(p, item.Name, logo, 40, p.RBtn, false)

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.MinHeight(26)).Children(func() {
				titleBtn := ui.ButtonBase().Key("market-card-open-"+item.ID).Style(s.Grow(1), s.MinWidth(0), s.Cursor(s.CursorPointer)).Label(item.Name)
				titleBtn.OnClick(func() {
					if cb.OnOpenDetail != nil {
						cb.OnOpenDetail(item)
					}
				})
				titleBtn.Children(func() {
					ui.Text(item.Name).Style(s.FontSize(marketFontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true), s.Width(s.Fill))
				})
				buildCatalogCardAction(p, item, itemState, busy, cb.OnInstall, cb.OnOpenDetail)
			})

			desc := strings.TrimSpace(item.Description)
			if desc == "" {
				desc = "暂无说明"
			}
			descBtn := ui.ButtonBase().Key("market-card-desc-"+item.ID).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer)).Label(item.Name)
			descBtn.OnClick(func() {
				if cb.OnOpenDetail != nil {
					cb.OnOpenDetail(item)
				}
			})
			descBtn.Children(func() {
				ui.Text(desc).Style(s.FontSize(marketFontDetail), s.LineHeight(1.48), s.TextColor(p.InkMuted), s.MaxLines(2), s.Width(s.Fill))
			})

			ui.Spacer().Style(s.MinHeight(theme.Space4))
			buildCatalogCardFooter(p, item, otherLabel)
		})
	})
}

func buildCatalogCardAction(
	p theme.Palette, item coremarket.Entry,
	st CatalogItemState, busy bool,
	onInstall func(coremarket.Entry), onOpen func(coremarket.Entry),
) {
	if !st.Installed {
		if !item.CanDirectInstall() {
			action.Button(p, action.ButtonSpec{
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
			action.IconButton(p, action.IconSpec{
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
		action.Button(p, action.ButtonSpec{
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
		action.Button(p, action.ButtonSpec{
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
		ui.Row().Style(s.Align(s.Center), s.NoShrink(true), s.Height(theme.HeightSM)).Children(func() {
			ui.Text("加载失败").Style(s.FontSize(marketFontCaption), s.TextColor(p.Danger), s.SingleLine(true))
		})
		return
	}
	if st.PendingTrust {
		ui.Row().Style(s.Align(s.Center), s.NoShrink(true), s.Height(theme.HeightSM)).Children(func() {
			ui.Text("待授权").Style(s.FontSize(marketFontCaption), s.TextColor(p.Warning), s.SingleLine(true))
		})
		return
	}
	if st.Disabled {
		ui.Row().Style(s.Align(s.Center), s.NoShrink(true), s.Height(theme.HeightSM)).Children(func() {
			ui.Text("已停用").Style(s.FontSize(marketFontCaption), s.TextColor(p.InkFaint), s.SingleLine(true))
		})
		return
	}
	if originLbl := CatalogOriginLabel(st.Origin); originLbl != "" {
		tone, outlined := display.BadgeInfo, false
		if st.Origin == coremarket.OriginBuiltin {
			tone, outlined = display.BadgeNeutral, true
		}
		ui.Row().Style(s.Align(s.Center), s.NoShrink(true), s.Height(theme.HeightSM)).Children(func() {
			display.Badge(p, display.BadgeSpec{Text: originLbl, Tone: tone, Outlined: outlined, FontSize: theme.FontCaption})
		})
		return
	}

	ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true), s.Height(theme.HeightSM)).Children(func() {
		ui.Icon(icons.Check).Style(s.Width(11), s.Height(11), s.TextColor(p.InkFaint), s.NoShrink(true))
		ui.Text("已安装").Style(s.FontSize(marketFontCaption), s.TextColor(p.InkFaint), s.SingleLine(true))
	})
}

func buildCatalogCardFooter(p theme.Palette, item coremarket.Entry, otherLabel string) {
	if item.Kind == coremarket.KindSkill {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
			if item.SkillsCount > 0 {
				ui.Row().Style(s.Align(s.Center), s.Gap(3), s.NoShrink(true)).Children(func() {
					ui.Icon(icons.Layers).Style(s.Width(11), s.Height(11), s.TextColor(p.InkFaint), s.NoShrink(true))
					ui.Textf("%d 技能", item.SkillsCount).Style(s.FontSize(marketFontCaption), s.TextColor(p.InkFaint), s.SingleLine(true))
				})
			}
			if item.Author != "" {
				ui.Row().Style(s.Align(s.Center), s.Gap(3), s.MinWidth(0), s.Shrink(1)).Children(func() {
					ui.Icon(icons.User).Style(s.Width(11), s.Height(11), s.TextColor(p.InkFaint), s.NoShrink(true))
					ui.Text(item.Author).Style(s.FontSize(marketFontCaption), s.TextColor(p.InkFaint), s.SingleLine(true))
				})
			}
			if cat := strings.TrimSpace(item.Category); cat != "" && cat != coremarket.UnfiledCategory {
				ui.Text(cat).Style(s.FontSize(marketFontCaption), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
			}
		})
		return
	}
	if item.Author != "" || (item.Category != "" && item.Category != coremarket.UnfiledCategory) {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			if item.Author != "" {
				ui.Text(item.Author).Style(s.FontSize(marketFontCaption), s.TextColor(p.InkFaint), s.SingleLine(true), s.Shrink(1))
			}
			if cat := strings.TrimSpace(item.Category); cat != "" && cat != coremarket.UnfiledCategory && cat != otherLabel {
				ui.Text(cat).Style(s.FontSize(marketFontCaption), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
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
