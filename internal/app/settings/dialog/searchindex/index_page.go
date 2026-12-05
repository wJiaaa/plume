// index_page.go 渲染「设置 › 索引库与语言服务」页面主体：工作区符号索引统计卡片、40,000 符号截断告警、
// 一键「重建索引」、试搜输入框（FocusBind 真失焦 + 严格校验 ≥ 2 字符）与符号结果列表。
package searchindex

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/core/commands/symbols"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

// BuildIndexPage 渲染「设置 › 索引库与语言服务」主体页面。
func BuildIndexPage(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost) {
	if st == nil {
		return
	}
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	wsRoot, wsName := activeWorkspace(st, host)
	ensureIndexLoaded(st, host, wsRoot)
	ensureLSPProbed(st, host, wsRoot)

	ui.Column(c.Key("index-settings-page")).FillWidth().Gap(theme.Space16).Children(func() {
		ui.Column(c).FillWidth().Gap(theme.Space4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				ui.Icon(c, ic.Code).Size(17, 17).TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, lbl.IndexTitle).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			})
			ui.Text(c, lbl.IndexSubtitle).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
		})

		buildWorkspaceToolbar(c, p, st, host, wsRoot, wsName, lbl, ic)

		if wsRoot == "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "index-no-workspace",
				Tone:   feedback.BannerInfo,
				Icon:   ic.Folder,
				Detail: lbl.NoWorkspaceHint,
			})
		} else {
			if st.StatsError != "" {
				feedback.Banner(c, p, feedback.BannerSpec{
					Key:    "index-stats-error",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Detail: st.StatsError,
				})
			}

			if st.HasStats && st.Stats.Truncated {
				feedback.Banner(c, p, feedback.BannerSpec{
					Key:    "index-truncated-banner",
					Tone:   feedback.BannerWarning,
					Icon:   ic.Alert,
					Title:  lbl.TruncatedTitle,
					Detail: lbl.TruncatedDetail,
				})
			}

			buildStatsCard(c, p, st, lbl)
			buildTrySearchCard(c, p, st, host, wsRoot, lbl, ic)
		}

		buildLSPSection(c, p, st, host, wsRoot, lbl, ic)
	})
}

func buildWorkspaceToolbar(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost, wsRoot, wsName string, lbl Labels, ic Icons) {
	ui.Row(c.Key("index-ws-toolbar")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
		if len(host.Projects) > 1 {
			form.Select(c, p, form.SelectSpec{
				Key:    "index-ws-select",
				Label:  lbl.WorkspaceLabel,
				Value:  wsName,
				Width:  240,
				Open:   st.ProjectMenuOpen,
				Anchor: &st.ProjectAnchor,
				OnClick: func() {
					st.ProjectMenuOpen = !st.ProjectMenuOpen
				},
			})
		} else if wsRoot != "" {
			ui.Row(c).Grow(1).Basis(180).MinWidth(0).MaxWidthPercent(100).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Icon(c, ic.Folder).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, wsName).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine().Shrink(0)
				ui.Text(c, wsRoot).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			})
		}
		ui.Spacer(c)
		rebuildLabel := lbl.RebuildAction
		if st.Rebuilding {
			rebuildLabel = lbl.RebuildingAction
		}
		action.Button(c, p, action.ButtonSpec{
			Key:      "index-rebuild-btn",
			Label:    rebuildLabel,
			Icon:     ic.Refresh,
			Tone:     action.TonePrimary,
			Size:     action.SizeMD,
			Disabled: wsRoot == "" || st.Rebuilding,
			OnClick: func() {
				_ = RebuildIndex(st, host, wsRoot) // 错误写入 st.StatsError 横幅。
			},
		})
	})
}

func buildStatsCard(c *ui.Context, p theme.Palette, st *IndexState, lbl Labels) {
	cacheText := lbl.CacheColdText
	cacheTone := display.BadgeNeutral
	if st.HasStats {
		if st.Stats.CacheHit {
			cacheText = lbl.CacheHitText
			cacheTone = display.BadgeSuccess
		} else {
			cacheText = lbl.CacheReadyText
			cacheTone = display.BadgeInfo
		}
	}

	ui.Column(c.Key("index-stats-card")).FillWidth().Padding(theme.Space16).Gap(theme.Space12).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().Gap(theme.Space12).Wrap().Children(func() {
			buildMetricTile(c, p, "index-stat-files", lbl.StatFilesLabel, strconv.Itoa(st.Stats.FileCount),
				lbl.SkippedSummary(st.Stats.SkippedLarge, st.Stats.SkippedBinary))
			buildMetricTile(c, p, "index-stat-symbols", lbl.StatSymbolsLabel, strconv.Itoa(st.Stats.SymbolCount),
				fmt.Sprintf("上限 %d", symbols.MaxSymbols))
			ui.Column(c.Key("index-stat-cache")).Grow(1).MinWidth(160).Padding(theme.Space10, theme.Space12).Gap(theme.Space6).
				Radius(p.RBtn).Background(p.Elevated.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))).Children(func() {
				ui.Text(c, lbl.StatCacheLabel).FontSize(theme.FontLabel).TextColor(p.InkFaint)
				display.Badge(c, p, display.BadgeSpec{Text: cacheText, Tone: cacheTone, Dot: true})
			})
		})

		ui.Column(c.Key("index-lang-dist")).FillWidth().Gap(theme.Space6).
			Padding(theme.Space10, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
			ui.Text(c, lbl.LanguagesTitle).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			if !st.HasStats || len(st.Stats.ByLanguage) == 0 {
				ui.Text(c, lbl.NoLanguagesHint).FontSize(theme.FontCaption).TextColor(p.InkFaint)
				return
			}
			type langPair struct {
				Lang  string
				Count int
			}
			pairs := make([]langPair, 0, len(st.Stats.ByLanguage))
			for k, v := range st.Stats.ByLanguage {
				pairs = append(pairs, langPair{Lang: k, Count: v})
			}
			sort.Slice(pairs, func(i, j int) bool {
				if pairs[i].Count != pairs[j].Count {
					return pairs[i].Count > pairs[j].Count
				}
				return pairs[i].Lang < pairs[j].Lang
			})
			ui.Row(c).FillWidth().Wrap().Gap(theme.Space6).Children(func() {
				for _, item := range pairs {
					display.Badge(c, p, display.BadgeSpec{
						Key:      "index-lang-" + item.Lang,
						Text:     fmt.Sprintf("%s: %d", item.Lang, item.Count),
						Tone:     display.BadgeNeutral,
						Outlined: true,
					})
				}
			})
		})
	})
}

func buildMetricTile(c *ui.Context, p theme.Palette, key, label, value, sub string) {
	ui.Column(c.Key(key)).Grow(1).MinWidth(140).Padding(theme.Space10, theme.Space12).Gap(theme.Space2).
		Radius(p.RBtn).Background(p.Elevated.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))).Children(func() {
		ui.Text(c, label).FontSize(theme.FontLabel).TextColor(p.InkFaint)
		ui.Text(c, value).Font("monospace").FontFeatures("tnum").FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
		if sub != "" {
			ui.Text(c, sub).FontSize(theme.FontMicro).TextColor(p.InkFaint)
		}
	})
}

func buildTrySearchCard(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost, wsRoot string, lbl Labels, ic Icons) {
	ui.Column(c.Key("index-trysearch-card")).FillWidth().Padding(theme.Space16).Gap(theme.Space12).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Children(func() {
		ui.Text(c, lbl.TrySearchTitle).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).TextColor(p.Ink)

		ui.Row(c.Key("index-search-row")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			box := ui.Row(c.Key("index-search-box")).Grow(1).MinWidth(0).Height(theme.HeightForm).
				Padding(0, theme.Space10).Gap(theme.Space6).Radius(p.RBtn).Background(p.Input).AlignItems(ui.Center)
			focused := st.SearchHandle.Focused(c)
			p.HoverWith(box.Border(1, fieldBorder(p, focused, box.Hovered())), motion.FieldFocus())
			box.Children(func() {
				ui.Icon(c, ic.Search).Size(14, 14).TextColor(p.InkFaint).Shrink(0)
				in := ui.TextInputBase(c.Key("index-search-in"), &st.Query).
					Bind(&st.SearchHandle).
					FocusBind(&st.FocusField, "index-query").
					Label(lbl.TrySearchTitle).
					Placeholder(lbl.TrySearchPlaceholder).PlaceholderColor(p.InkFaint).
					Font("monospace").FontSize(theme.FontControl).TextColor(p.Ink).Grow(1).MinWidth(0).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						st.FocusField = ""
						return true
					}
					if k.Mods == 0 && k.Key == ui.KeyEnter {
						_ = RunInteractiveSearch(st, host, wsRoot) // 提示与错误由界面内联展示。
						return true
					}
					return false
				})
				if in.Changed() {
					_ = RunInteractiveSearch(st, host, wsRoot) // 提示与错误由界面内联展示。
				}
				if st.Query != "" {
					action.IconButton(c, p, action.IconSpec{
						Key:      "index-search-clear",
						Icon:     ic.Close,
						Label:    "清空试搜词",
						Size:     18,
						IconSize: 11,
						OnClick: func() {
							st.Query = ""
							_ = RunInteractiveSearch(st, host, wsRoot)
						},
					})
				}
			})

			action.Button(c, p, action.ButtonSpec{
				Key:   "index-search-submit",
				Label: lbl.TrySearchAction,
				Icon:  ic.Search,
				Tone:  action.ToneOutline,
				Size:  action.SizeMD,
				OnClick: func() {
					_ = RunInteractiveSearch(st, host, wsRoot) // 提示与错误由界面内联展示。
				},
			})
		})

		if st.QueryHint != "" {
			ui.Text(c, st.QueryHint).FontSize(theme.FontCaption).TextColor(p.Warning)
		}
		if st.SearchError != "" {
			ui.Text(c, st.SearchError).FontSize(theme.FontCaption).TextColor(p.Danger)
		}

		if st.HasResult {
			buildSearchResultsList(c, p, st.Result, host, wsRoot, lbl)
		}
	})
}

func buildSearchResultsList(c *ui.Context, p theme.Palette, res symbols.SearchResult, host IndexHost, wsRoot string, lbl Labels) {
	if len(res.Hits) == 0 {
		ui.Text(c, lbl.SearchNoResults).FontSize(theme.FontCaption).TextColor(p.InkFaint)
		return
	}
	ui.Column(c.Key("index-search-results")).FillWidth().Gap(theme.Space6).Children(func() {
		ui.Text(c, lbl.SearchMatchSummary(len(res.Hits), res.TotalMatches)).FontSize(theme.FontLabel).TextColor(p.InkFaint)
		ui.Column(c).FillWidth().Radius(p.RBtn).Background(p.Shell).Border(1, p.LineSoft).Clip().Children(func() {
			for idx, raw := range res.Hits {
				sym := raw.Symbol
				loc := fmt.Sprintf("%s:%d", sym.File, sym.Line)
				symTitle := sym.Name
				if sym.Container != "" {
					symTitle = sym.Container + "." + sym.Name
				}
				row := ui.ButtonBase(c.Key(fmt.Sprintf("index-hit-%d-%s-%d", idx, sym.File, sym.Line))).
					FillWidth().Padding(theme.Space8, theme.Space12).Cursor(ui.CursorPointer).
					Label(fmt.Sprintf("%s %s", symTitle, loc))
				if idx > 0 {
					row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
				}
				bg := ui.Transparent
				if row.Hovered() {
					bg = p.CardHover.Alpha(0.7)
				}
				p.Hover(row.Background(bg))
				row.OnClick(func() {
					if host.OnOpenFileAtLine != nil {
						target := sym.File
						if wsRoot != "" {
							target = filepath.Join(wsRoot, filepath.FromSlash(sym.File))
						}
						host.OnOpenFileAtLine(target, sym.Line)
					}
				})
				row.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
						display.Badge(c, p, display.BadgeSpec{Text: string(sym.Kind), Tone: kindBadgeTone(sym.Kind)})
						ui.Text(c, symTitle).Font("monospace").FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
							TextColor(p.Ink).SingleLine().Ellipsis("…").Shrink(1).MinWidth(40)
						display.Badge(c, p, display.BadgeSpec{Text: sym.Language, Tone: display.BadgeNeutral})
						ui.Spacer(c)
						ui.Text(c, loc).Font("monospace").FontFeatures("tnum").FontSize(theme.FontLabel).
							TextColor(p.InkMuted).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					})
				})
			}
		})
	})
}
