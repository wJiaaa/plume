// Package docgrid 提供零业务依赖的纯 UI 虚拟化数据网格分子组件，
// 用于电子表格（XLSX/XLSB/XLS/ODS）与 SQLite 数据库只读预览：支持多表标签栏、行号列、数字 tnum 右对齐、双向滚动与行数统计条。
package docgrid

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// Cell 表示数据网格中的单个只读单元格展示数据。
type Cell struct {
	Text    string
	Numeric bool
	Null    bool
}

// TableData 描述单张工作表、数据库表或数据库视图的网格只读数据。
type TableData struct {
	Name           string
	Kind           string // "sheet" | "table" | "view"
	Headers        []string
	ShowRowNumbers bool
	RowNumbers     []int // 1-based 行号；为空时默认 1..len(Rows)
	Rows           [][]Cell
	TotalRows      int
	TotalCols      int
	TruncatedRows  bool
	TruncatedCols  bool
}

// Labels 集中传入所有本地化展示文案，使分子组件彻底脱离业务与 i18n 包耦合。
type Labels struct {
	EmptyNoTables  string
	EmptyTable     string
	RowCountText   func(count int) string
	RowPartialText func(shown, total int) string
	ColTruncText   func(shown, total int) string
	TableTruncText func(shown, total int) string
	ReadOnlyBadge  string
}

// State 持有单份文档预览网格的标签选中态、双向滚动位置与列宽缓存。
type State struct {
	ActiveTab    int
	TabScroll    ui.ScrollState
	VScroll      ui.ScrollState
	HScroll      ui.ScrollState
	colWidthTab  int
	colWidthCols int
	colWidths    []float32
}

// Spec 配置虚拟化只读数据网格的输入数据与外观选项。
type Spec struct {
	Key             string
	Tables          []TableData
	TotalTables     int
	TruncatedTables bool
	Reduced         bool
	Labels          Labels
}

// Build 渲染完整的只读数据网格：表切换标签栏 + 双向虚拟化网格（layout.NativeScroll + 水平滚动）+ 底部统计条。
func Build(c *ui.Context, p theme.Palette, st *State, spec Spec) {
	if c == nil {
		return
	}
	if st == nil {
		st = &State{}
	}
	if len(spec.Tables) == 0 {
		emptyText := spec.Labels.EmptyNoTables
		if emptyText == "" {
			emptyText = "No sheets or tables found"
		}
		feedback.EmptyState(c, p, feedback.EmptySpec{
			Key:      spec.Key + "-empty-all",
			Icon:     icons.FileSpreadsheet,
			Title:    emptyText,
			Subtitle: spec.Labels.ReadOnlyBadge,
		})
		return
	}
	if st.ActiveTab < 0 || st.ActiveTab >= len(spec.Tables) {
		st.ActiveTab = 0
	}
	active := spec.Tables[st.ActiveTab]
	colWidths := resolveCachedColWidths(st, active)

	ui.Column(c.Key(spec.Key)).Grow(1).MinHeight(0).FillWidth().Background(p.Shell).Children(func() {
		// 1. 工作表 / 数据库表切换标签栏
		buildTabStrip(c, p, st, spec)

		// 2. 主网格视口（支持水平与垂直双向滚动，垂直强制使用 layout.NativeScroll，行窗口虚拟化）
		buildGridViewport(c, p, st, spec, active, colWidths)

		// 3. 底部行数统计与只读截断提示条
		buildFooterBar(c, p, spec, active)
	})
}

func resolveCachedColWidths(st *State, tbl TableData) []float32 {
	if st.colWidthTab == st.ActiveTab && st.colWidthCols == len(tbl.Headers) && len(st.colWidths) == len(tbl.Headers) {
		return st.colWidths
	}
	w := ComputeColumnWidths(tbl.Headers, tbl.Rows)
	st.colWidthTab = st.ActiveTab
	st.colWidthCols = len(tbl.Headers)
	st.colWidths = w
	return w
}

func buildTabStrip(c *ui.Context, p theme.Palette, st *State, spec Spec) {
	strip := ui.Row(c.Key(spec.Key+"-tabs-bar")).Shrink(0).FillWidth().Height(34).
		Background(p.Sidebar).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).
		AlignItems(ui.Center).Clip()
	strip.Children(func() {
		sc := ui.ScrollHorizontal(c.Key(spec.Key + "-tabs-scroll")).Grow(1).MinWidth(0).FillHeight().
			Scrollbars(false).TrackScroll(&st.TabScroll)
		sc.Children(func() {
			ui.Row(c).FillHeight().Padding(0, 8).Gap(2).AlignItems(ui.Center).Children(func() {
				for idx, tbl := range spec.Tables {
					i := idx
					selected := i == st.ActiveTab
					label := tbl.Name
					if strings.TrimSpace(label) == "" {
						label = fmt.Sprintf("Table %d", i+1)
					}
					btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-tab-%d", spec.Key, i))).Height(26).
						Padding(0, 10).Radius(p.RSM).Shrink(0).AlignItems(ui.Center).
						Cursor(ui.CursorPointer).Label(label)
					bg := ui.Transparent
					fg := p.InkMuted
					weight := theme.WeightRegular
					if selected {
						bg = p.Card
						fg = p.Ink
						weight = theme.WeightMedium
					} else if btn.Hovered() {
						bg = p.CardHover
						fg = p.Ink
					}
					if selected {
						btn.Border(1, p.LineSoft)
					}
					p.Hover(btn.Background(bg))
					btn.Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
							ic := icons.FileSpreadsheet
							if tbl.Kind == "table" || tbl.Kind == "view" {
								ic = icons.Database
							}
							ui.Icon(c, ic).Size(12, 12).TextColor(fg).Shrink(0)
							ui.Text(c, label).FontSize(12).FontWeight(weight).TextColor(fg).SingleLine()
						})
					})
					btn.OnClick(func() {
						if st.ActiveTab != i {
							st.ActiveTab = i
							st.VScroll = ui.ScrollState{}
							st.HScroll = ui.ScrollState{}
							st.colWidthTab = -1
							c.Invalidate()
						}
					})
				}
			})
		})
	})
}

func buildGridViewport(c *ui.Context, p theme.Palette, st *State, spec Spec, tbl TableData, colWidths []float32) {
	if len(tbl.Headers) == 0 || len(tbl.Rows) == 0 {
		emptyText := spec.Labels.EmptyTable
		if emptyText == "" {
			emptyText = "Empty"
		}
		ui.Column(c.Key(spec.Key + "-empty-body")).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
			ui.Text(c, emptyText).FontSize(13).TextColor(p.InkFaint)
		})
		return
	}

	var totalW float32
	if tbl.ShowRowNumbers {
		totalW += RowNumColWidth
	}
	for _, w := range colWidths {
		totalW += w
	}

	host := ui.Box(c.Key(spec.Key + "-grid-host")).Grow(1).MinHeight(0).FillWidth().Clip()
	viewH := host.Bounds().H
	if viewH <= HeaderHeight+8 {
		viewH = 560
	}
	bodyViewH := viewH - HeaderHeight

	host.Children(func() {
		hsc := ui.ScrollHorizontal(c.Key(spec.Key + "-hscroll")).Fill().Scrollbars(false).TrackScroll(&st.HScroll)
		hsc.Children(func() {
			ui.Column(c.Key(spec.Key + "-hinner")).MinWidthPercent(100).Width(totalW).FillHeight().Children(func() {
				// 固定列头（0 竖线，仅 1px 底横线）
				buildHeaderRow(c, p, spec.Key, tbl, colWidths, totalW)

				// 竖向滚动正文：使用全站统一 layout.NativeScroll + 虚拟化窗口切片
				layout.NativeScroll(c, p, fmt.Sprintf("%s-vscroll-%d", spec.Key, st.ActiveTab), &st.VScroll, layout.NativeScrollOptions{
					Reduced:     spec.Reduced,
					TopInset:    4,
					BottomInset: 10,
				}, func() {
					start, end := VisibleRange(st.VScroll.Y, bodyViewH, RowHeight, len(tbl.Rows), VirtualOverscan)
					topH := float32(start) * RowHeight
					botH := float32(len(tbl.Rows)-end) * RowHeight
					ui.Column(c.Key(fmt.Sprintf("%s-vrows-%d", spec.Key, st.ActiveTab))).Width(totalW).Children(func() {
						if topH > 0 {
							ui.Box(c.Key("dg-sp-top")).Width(totalW).Height(topH).Shrink(0)
						}
						for rIdx := start; rIdx < end; rIdx++ {
							buildDataRow(c, p, spec.Key, st.ActiveTab, rIdx, tbl, colWidths, totalW)
						}
						if botH > 0 {
							ui.Box(c.Key("dg-sp-bot")).Width(totalW).Height(botH).Shrink(0)
						}
					})
				})
			})
		})
		table.HorizontalScrollThumb(c, p, spec.Key+"-hthumb", &st.HScroll, hsc.Bounds().W, totalW, host.Hovered(), spec.Reduced)
	})
}

func buildHeaderRow(c *ui.Context, p theme.Palette, key string, tbl TableData, colWidths []float32, totalW float32) {
	ui.Row(c.Key(key+"-hdr")).Shrink(0).Width(totalW).Height(HeaderHeight).
		Background(p.Sidebar).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).
		AlignItems(ui.Center).Children(func() {
		if tbl.ShowRowNumbers {
			ui.Row(c).Width(RowNumColWidth).Shrink(0).Padding(0, 10, 0, 8).Justify(ui.End).Children(func() {
				ui.Text(c, "#").FontSize(11.5).FontWeight(theme.WeightMedium).FontFeatures("tnum").
					TextColor(p.InkFaint).SingleLine()
			})
		}
		for i, h := range tbl.Headers {
			w := colWidths[i]
			ui.Row(c.Key(fmt.Sprintf("%s-hc-%d", key, i))).Width(w).Shrink(0).Padding(0, 10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, h).FontSize(12).FontWeight(theme.WeightMedium).TextColor(p.InkMuted).
					SingleLine().Tooltip(h)
			})
		}
	})
}

func buildDataRow(c *ui.Context, p theme.Palette, key string, tabIdx, rIdx int, tbl TableData, colWidths []float32, totalW float32) {
	rowNum := rIdx + 1
	if rIdx < len(tbl.RowNumbers) && tbl.RowNumbers[rIdx] > 0 {
		rowNum = tbl.RowNumbers[rIdx]
	}
	cells := tbl.Rows[rIdx]
	rowEl := ui.Row(c.Key(fmt.Sprintf("%s-r-%d-%d", key, tabIdx, rIdx))).Width(totalW).Height(RowHeight).Shrink(0).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft)
	bg := ui.Transparent
	if rowEl.Hovered() {
		bg = p.CardHover
	}
	p.Hover(rowEl.Background(bg))
	rowEl.Children(func() {
		if tbl.ShowRowNumbers {
			ui.Row(c).Width(RowNumColWidth).Shrink(0).Padding(0, 10, 0, 8).Justify(ui.End).Children(func() {
				ui.Text(c, strconv.Itoa(rowNum)).FontSize(11.5).FontFeatures("tnum").
					TextColor(p.InkFaint).SingleLine()
			})
		}
		for cIdx, w := range colWidths {
			var cell Cell
			if cIdx < len(cells) {
				cell = cells[cIdx]
			}
			cellRow := ui.Row(c.Key(fmt.Sprintf("%s-c-%d-%d-%d", key, tabIdx, rIdx, cIdx))).Width(w).Shrink(0).
				Padding(0, 10).AlignItems(ui.Center)
			if cell.Numeric {
				cellRow.Justify(ui.End)
			} else {
				cellRow.Justify(ui.Start)
			}
			cellRow.Children(func() {
				if cell.Text == "" {
					return
				}
				fg := p.Ink
				if cell.Null {
					fg = p.InkFaint
				}
				txt := ui.Text(c, cell.Text).FontSize(12.5).TextColor(fg).SingleLine()
				if cell.Numeric {
					txt.FontFeatures("tnum")
				}
			})
		}
	})
}

func buildFooterBar(c *ui.Context, p theme.Palette, spec Spec, tbl TableData) {
	shownRows := len(tbl.Rows)
	totalRows := tbl.TotalRows
	if totalRows < shownRows {
		totalRows = shownRows
	}
	var countLabel string
	if tbl.TruncatedRows || totalRows > shownRows {
		if spec.Labels.RowPartialText != nil {
			countLabel = spec.Labels.RowPartialText(shownRows, totalRows)
		} else {
			countLabel = fmt.Sprintf("显示 %d / %d 行", shownRows, totalRows)
		}
	} else {
		if spec.Labels.RowCountText != nil {
			countLabel = spec.Labels.RowCountText(shownRows)
		} else {
			countLabel = fmt.Sprintf("%d 行", shownRows)
		}
	}

	var notes []string
	if tbl.TruncatedCols && tbl.TotalCols > len(tbl.Headers) {
		if spec.Labels.ColTruncText != nil {
			notes = append(notes, spec.Labels.ColTruncText(len(tbl.Headers), tbl.TotalCols))
		} else {
			notes = append(notes, fmt.Sprintf("仅展示前 %d 列（共 %d 列）", len(tbl.Headers), tbl.TotalCols))
		}
	}
	if spec.TruncatedTables && spec.TotalTables > len(spec.Tables) {
		if spec.Labels.TableTruncText != nil {
			notes = append(notes, spec.Labels.TableTruncText(len(spec.Tables), spec.TotalTables))
		} else {
			notes = append(notes, fmt.Sprintf("仅展示前 %d 个表（共 %d 个）", len(spec.Tables), spec.TotalTables))
		}
	}

	ui.Row(c.Key(spec.Key+"-footer")).Shrink(0).FillWidth().Height(28).Padding(0, 12).Gap(10).
		AlignItems(ui.Center).Background(p.Sidebar).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Text(c, countLabel).FontSize(11.5).FontFeatures("tnum").TextColor(p.InkMuted).SingleLine().Shrink(0)
		for _, note := range notes {
			ui.Text(c, "·").FontSize(11.5).TextColor(p.InkFaint).Shrink(0)
			ui.Text(c, note).FontSize(11.5).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine().Shrink(1).MinWidth(0)
		}
		ui.Spacer(c)
		if spec.Labels.ReadOnlyBadge != "" {
			ui.Text(c, spec.Labels.ReadOnlyBadge).FontSize(11).TextColor(p.InkFaint).SingleLine().Shrink(0)
		}
	})
}
