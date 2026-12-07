// index_page.go 渲染「设置 › 索引库与语言服务」页面主体（Satin 方案 A）：
// 简洁页头、工作区符号索引单卡（工作区切换 + 无框三栏统计 + 多色语言占比条 + 内嵌实时试搜栏）与 LSP 探测区块。
package searchindex

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"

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

	ui.Column(c.Key("index-settings-page")).FillWidth().Gap(theme.Space20).Children(func() {
		ui.Column(c.Key("index-header")).FillWidth().Gap(theme.Space4).Children(func() {
			ui.Text(c, lbl.IndexTitle).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, lbl.IndexSubtitle).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
		})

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

			buildWorkspaceIndexSection(c, p, st, host, wsRoot, wsName, lbl, ic)
		}

		buildLSPSection(c, p, st, host, wsRoot, lbl, ic)
	})
}

func buildWorkspaceIndexSection(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost, wsRoot, wsName string, lbl Labels, ic Icons) {
	ui.Column(c.Key("index-ws-section")).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Text(c, lbl.IndexSectionTitle).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
			TextColor(p.InkMuted).Padding(0, theme.Space2)

		ui.Column(c.Key("index-stats-card")).FillWidth().Radius(p.RCard).Background(p.Card).
			Border(1, p.LineSoft).Clip().Children(func() {
			buildWorkspaceHeaderRow(c, p, st, host, wsRoot, wsName, lbl, ic)
			buildStatsStrip(c, p, st, lbl)
			buildLanguageCoverage(c, p, st, lbl)
			buildEmbeddedSearchFooter(c, p, st, host, wsRoot, lbl, ic)
		})
	})
}

func buildWorkspaceHeaderRow(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost, wsRoot, wsName string, lbl Labels, ic Icons) {
	ui.Row(c.Key("index-ws-toolbar")).FillWidth().Padding(theme.Space12, theme.Space16).
		AlignItems(ui.Center).GapX(theme.Space12).GapY(theme.Space8).Wrap().Children(func() {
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
		} else {
			ui.Row(c).Grow(1).Basis(200).MinWidth(0).MaxWidthPercent(100).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Icon(c, ic.Folder).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, wsName).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine().Shrink(0)
				ui.Text(c, wsRoot).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			})
		}
		if len(host.Projects) > 1 {
			ui.Spacer(c)
		}
		rebuildLabel := lbl.RebuildAction
		if st.Rebuilding {
			rebuildLabel = lbl.RebuildingAction
		}
		action.Button(c, p, action.ButtonSpec{
			Key:      "index-rebuild-btn",
			Label:    rebuildLabel,
			Icon:     ic.Refresh,
			Tone:     action.ToneOutline,
			Size:     action.SizeMD,
			Disabled: wsRoot == "" || st.Rebuilding,
			OnClick: func() {
				_ = RebuildIndex(st, host, wsRoot) // 错误写入 st.StatsError 横幅。
			},
		})
	})
}

func buildStatsStrip(c *ui.Context, p theme.Palette, st *IndexState, lbl Labels) {
	cacheText := lbl.CacheColdText
	cacheSub := lbl.CacheColdSub
	cacheDot := p.InkFaint
	if st.HasStats {
		if st.Stats.CacheHit {
			cacheText = lbl.CacheHitText
			cacheSub = lbl.CacheHitSub
			cacheDot = p.Ok
		} else {
			cacheText = lbl.CacheReadyText
			cacheSub = lbl.CacheReadySub
			cacheDot = p.Accent
		}
	}

	pct := 0
	if symbols.MaxSymbols > 0 && st.Stats.SymbolCount > 0 {
		pct = min(100, int(math.Round(float64(st.Stats.SymbolCount)*100/float64(symbols.MaxSymbols))))
	}

	ui.Row(c.Key("index-stats-strip")).FillWidth().Padding(theme.Space12, theme.Space16).
		GapX(theme.Space16).GapY(theme.Space10).Wrap().
		BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Column(c.Key("index-stat-files")).Grow(1).Basis(130).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, lbl.StatFilesLabel).FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine()
			ui.Text(c, formatGroupedInt(st.Stats.FileCount)).Font("monospace").FontFeatures("tnum").
				FontSize(17).FontWeight(theme.WeightSemibold).TextColor(p.Ink).SingleLine()
			ui.Text(c, lbl.SkippedSummary(st.Stats.SkippedLarge, st.Stats.SkippedBinary)).
				FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine().Ellipsis("…")
		})

		ui.Column(c.Key("index-stat-symbols")).Grow(1).Basis(150).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, lbl.StatSymbolsLabel).FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine()
			ui.Row(c).AlignItems(ui.Baseline).Gap(theme.Space4).Children(func() {
				ui.Text(c, formatGroupedInt(st.Stats.SymbolCount)).Font("monospace").FontFeatures("tnum").
					FontSize(17).FontWeight(theme.WeightSemibold).TextColor(p.Ink).SingleLine()
				ui.Text(c, "/ "+formatGroupedInt(symbols.MaxSymbols)).Font("monospace").FontFeatures("tnum").
					FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine()
			})
			ui.Text(c, lbl.CapacitySummary(pct)).FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine()
		})

		ui.Column(c.Key("index-stat-cache")).Grow(1).Basis(120).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, lbl.StatCacheLabel).FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine()
			ui.Row(c).Height(22).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				feedback.StatusDot(c, 6, cacheDot, false)
				ui.Text(c, cacheText).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
			})
			ui.Text(c, cacheSub).FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine().Ellipsis("…")
		})
	})
}

func buildLanguageCoverage(c *ui.Context, p theme.Palette, st *IndexState, lbl Labels) {
	ui.Column(c.Key("index-lang-dist")).FillWidth().Padding(0, theme.Space16, theme.Space12, theme.Space16).
		Gap(theme.Space8).Children(func() {
		if !st.HasStats || len(st.Stats.ByLanguage) == 0 {
			ui.Text(c, lbl.NoLanguagesHint).FontSize(theme.FontCaption).TextColor(p.InkFaint)
			return
		}
		type langPair struct {
			Lang  string
			Count int
		}
		pairs := make([]langPair, 0, len(st.Stats.ByLanguage))
		total := 0
		for k, v := range st.Stats.ByLanguage {
			if v <= 0 {
				continue
			}
			pairs = append(pairs, langPair{Lang: k, Count: v})
			total += v
		}
		if total == 0 {
			ui.Text(c, lbl.NoLanguagesHint).FontSize(theme.FontCaption).TextColor(p.InkFaint)
			return
		}
		sort.Slice(pairs, func(i, j int) bool {
			if pairs[i].Count != pairs[j].Count {
				return pairs[i].Count > pairs[j].Count
			}
			return pairs[i].Lang < pairs[j].Lang
		})

		segments := make([]display.BarSegment, 0, len(pairs))
		for _, item := range pairs {
			segments = append(segments, display.BarSegment{
				Key:   item.Lang,
				Value: float32(item.Count),
				Color: indexLanguageColor(item.Lang, p),
			})
		}
		display.SegmentedBar(c, p, display.SegmentedBarSpec{
			Key:        "index-lang-bar",
			Height:     6,
			Gap:        2,
			TrackColor: p.Elevated,
			Total:      float32(total),
			Segments:   segments,
		})

		ui.Row(c).FillWidth().Wrap().GapX(theme.Space12).GapY(theme.Space4).Children(func() {
			for _, item := range pairs {
				col := indexLanguageColor(item.Lang, p)
				pct := float64(item.Count) * 100 / float64(total)
				ui.Row(c.Key("index-lang-" + item.Lang)).AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
					feedback.StatusDot(c, 6, col, false)
					ui.Text(c, indexLanguageLabel(item.Lang)).FontSize(theme.FontLabel).TextColor(p.InkMuted).SingleLine()
					ui.Text(c, fmt.Sprintf("%s (%.1f%%)", formatGroupedInt(item.Count), pct)).
						Font("monospace").FontFeatures("tnum").FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine()
				})
			}
		})
	})
}

func buildEmbeddedSearchFooter(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost, wsRoot string, lbl Labels, ic Icons) {
	footerBg := p.Elevated.Alpha(theme.Lerp(0.32, 0.28, p.DarkMix))
	ui.Column(c.Key("index-trysearch-card")).FillWidth().
		Padding(theme.Space10, theme.Space16, theme.Space12, theme.Space16).Gap(theme.Space8).
		Background(footerBg).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		box := ui.Row(c.Key("index-search-box")).FillWidth().Height(theme.HeightForm).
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
			} else if winW, _ := c.Size(); winW <= 0 || winW >= 560 {
				ui.Text(c, lbl.SearchLiveHint).FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine().Shrink(0)
			}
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
		ui.Column(c).FillWidth().Radius(p.RBtn).Background(p.Shell).Border(1, p.LineSoft).
			Dividers(1, p.LineSoft).Gap(1).Clip().Children(func() {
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
						ui.Spacer(c)
						ui.Text(c, loc).Font("monospace").FontFeatures("tnum").FontSize(theme.FontLabel).
							TextColor(p.InkMuted).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					})
				})
			}
		})
	})
}
