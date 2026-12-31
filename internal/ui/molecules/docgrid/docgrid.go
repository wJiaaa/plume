// Package docgrid 提供零业务依赖的纯 UI 虚拟化数据网格分子组件，
// 用于电子表格（XLSX/XLSB/XLS/ODS）与 SQLite 数据库只读预览：支持多表标签栏、表内搜索跳转、单元格选中与复制、跨行跨列合并、行号列、数字 tnum 右对齐、双向滚动与行数统计条。
package docgrid

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// Cell 表示数据网格中的单个只读单元格展示数据。
type Cell struct {
	Text         string
	Numeric      bool
	Null         bool
	MergeCols    int // 跨几列；不跨列为 0
	MergeRows    int // 跨几行；不跨行为 0
	MergeCovered bool
	MergeRange   string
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

// Labels 集中传入所有响应式本地化展示文案读取器，使分子组件彻底脱离业务与 i18n 包耦合且零重建切语言。
type Labels struct {
	EmptyNoTables     func() string
	EmptyTable        func() string
	RowCountText      func(count int) string
	RowPartialText    func(shown, total int) string
	ColTruncText      func(shown, total int) string
	TableTruncText    func(shown, total int) string
	ReadOnlyBadge     func() string
	SearchPlaceholder func() string
	SearchNoMatch     func() string
	SearchPrevLabel   func() string
	SearchNextLabel   func() string
	SearchClearLabel  func() string
	CopyCellLabel     func() string
	CopiedCellLabel   func() string
}

// State 持有单份文档预览网格的标签选中信号、搜索与单元格选中状态、1.0 双向滚动状态与列宽缓存。
type State struct {
	ActiveTab      *ui.Signal[int]
	SearchQuery    *ui.Signal[string]
	SearchMatchIdx *ui.Signal[int]
	SelectedCell   *ui.Signal[CellPos]
	TabScroll      *ui.ScrollState
	VScroll        *ui.ScrollState
	HScroll        *ui.ScrollState
	colWidthCache  map[int][]float32
}

// NewState 创建已初始化全部信号与滚动状态的文档预览网格状态对象。
func NewState() *State {
	return &State{
		ActiveTab:      ui.NewSignal(0),
		SearchQuery:    ui.NewSignal(""),
		SearchMatchIdx: ui.NewSignal(0),
		SelectedCell:   ui.NewSignal(CellPos{Row: -1, Col: -1}),
		TabScroll:      ui.NewScrollState(),
		VScroll:        ui.NewScrollState(),
		HScroll:        ui.NewScrollState(),
	}
}

func (st *State) ensureInit() {
	if st.ActiveTab == nil {
		st.ActiveTab = ui.NewSignal(0)
	}
	if st.SearchQuery == nil {
		st.SearchQuery = ui.NewSignal("")
	}
	if st.SearchMatchIdx == nil {
		st.SearchMatchIdx = ui.NewSignal(0)
	}
	if st.SelectedCell == nil {
		st.SelectedCell = ui.NewSignal(CellPos{Row: -1, Col: -1})
	}
	if st.TabScroll == nil {
		st.TabScroll = ui.NewScrollState()
	}
	if st.VScroll == nil {
		st.VScroll = ui.NewScrollState()
	}
	if st.HScroll == nil {
		st.HScroll = ui.NewScrollState()
	}
}

// SetActiveTab 切换当前激活表索引并重置双向滚动、匹配序号与单元格选中状态。
func (st *State) SetActiveTab(idx int) {
	st.ensureInit()
	if st.ActiveTab.Peek() == idx {
		return
	}
	st.ActiveTab.Set(idx)
	st.SearchMatchIdx.Set(0)
	st.SelectedCell.Set(CellPos{Row: -1, Col: -1})
	st.VScroll.ScrollTo(0, 0)
	st.HScroll.ScrollTo(0, 0)
}

func (st *State) resolveColWidths(tabIdx int, tbl TableData) []float32 {
	if st.colWidthCache != nil {
		if cached, ok := st.colWidthCache[tabIdx]; ok && len(cached) == len(tbl.Headers) {
			return cached
		}
	}
	w := ComputeColumnWidths(tbl.Headers, tbl.Rows)
	if st.colWidthCache == nil {
		st.colWidthCache = make(map[int][]float32)
	}
	st.colWidthCache[tabIdx] = w
	return w
}

// Spec 配置虚拟化只读数据网格的输入数据、交互回调与外观选项。
type Spec struct {
	Key             string
	Tables          []TableData
	TotalTables     int
	TruncatedTables bool
	Reduced         bool
	Labels          Labels
	OnCopy          func(text string)
}

var (
	dgRootBaseStyle    = s.Of(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	dgTabBarBaseStyle  = s.Of(s.NoShrink(true), s.Width(s.Fill), s.Height(34), s.BorderWidth(0, 0, 1, 0), s.Align(s.Center), s.Overflow(s.Clip))
	dgTabScrollStyle   = s.Of(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
	dgTabListStyle     = s.Of(s.Height(s.Fill), s.Padding(0, 8), s.Gap(2), s.Align(s.Center))
	dgTabContentStyle  = s.Of(s.Align(s.Center), s.Gap(5))
	dgTabIconStyle     = s.Of(s.Width(12), s.Height(12), s.NoShrink(true))
	dgTabLabelStyle    = s.Of(s.FontSize(12), s.SingleLine(true))
	dgFooterBaseStyle  = s.Of(s.NoShrink(true), s.Width(s.Fill), s.Height(28), s.Padding(0, 12), s.Gap(10), s.Align(s.Center), s.BorderWidth(1, 0, 0, 0))
	dgFooterCountStyle = s.Of(s.FontSize(11.5), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
	dgFooterDotStyle   = s.Of(s.FontSize(11.5), s.NoShrink(true))
	dgFooterNoteStyle  = s.Of(s.FontSize(11.5), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
	dgFooterBadgeStyle = s.Of(s.FontSize(11), s.SingleLine(true), s.NoShrink(true))
)

// Build 渲染完整的只读数据网格：表切换标签栏 + 双向虚拟化网格（横向滚动 + 原生 ui.List 纵向虚拟化）+ 底部统计条。
func Build(st *State, spec Spec) {
	r := theme.Reader()
	if st == nil {
		st = NewState()
	} else {
		st.ensureInit()
	}
	if len(spec.Tables) == 0 {
		emptyTitle := func() string {
			if spec.Labels.EmptyNoTables != nil {
				if txt := spec.Labels.EmptyNoTables(); txt != "" {
					return txt
				}
			}
			return "No sheets or tables found"
		}
		feedback.EmptyState(feedback.EmptySpec{
			Key:      spec.Key + "-empty-all",
			Icon:     icons.FileSpreadsheet,
			Title:    emptyTitle,
			Subtitle: spec.Labels.ReadOnlyBadge,
		})
		return
	}

	activeIdx := ui.NewMemo(func() int {
		idx := st.ActiveTab.Get()
		if idx < 0 || idx >= len(spec.Tables) {
			return 0
		}
		return idx
	})
	searchMemo := ui.NewMemoFunc(func() searchSnapshot {
		idx := activeIdx.Get()
		return computeSearchSnapshot(idx, spec.Tables[idx], st.SearchQuery.Get())
	}, func(a, b searchSnapshot) bool {
		return a.tabIdx == b.tabIdx && a.query == b.query && len(a.matches) == len(b.matches)
	})
	var searchInputEl ui.Element

	focusSearch := func() {
		if searchInputEl.Valid() {
			searchInputEl.Focus()
		}
	}
	root := ui.Column().Key(spec.Key).Style(dgRootBaseStyle, s.Background(s.Palette.Background))
	// 仅在焦点位于数据网格子树内时接管查找快捷键，避免遮蔽主对话区与其它面板的 Cmd/Ctrl+F 仲裁。
	root.OnShortcut(ui.Cmd, ui.KeyF, focusSearch)
	if ui.Cmd != ui.Ctrl {
		root.OnShortcut(ui.Ctrl, ui.KeyF, focusSearch)
	}
	root.Children(func() {
		// 1. 工作表 / 数据库表切换标签栏与紧凑表内搜索框（保留挂载不随切表重建）
		buildTabStrip(r, st, spec, activeIdx, searchMemo, &searchInputEl)

		// 2. 当前激活表的主网格视口、选中单元格详情条与底部统计条
		ui.DynamicOn(activeIdx.Get, func(tabIdx int) {
			active := spec.Tables[tabIdx]
			colWidths := st.resolveColWidths(tabIdx, active)
			buildGridViewport(r, st, spec, tabIdx, active, colWidths, searchMemo)
			buildSelectedCellBar(r, st, spec, active)
			buildFooterBar(r, spec, active)
		})
	})
}

func buildTabStrip(
	r ui.Reader[theme.Palette],
	st *State,
	spec Spec,
	activeIdx *ui.Memo[int],
	searchMemo *ui.Memo[searchSnapshot],
	searchInputRef *ui.Element,
) {
	strip := ui.Row().Key(spec.Key+"-tabs-bar").Style(
		dgTabBarBaseStyle,
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.Sidebar), s.BorderColor(cur.LineSoft))
		}),
	)
	strip.Children(func() {
		sc := ui.ScrollView().Key(spec.Key + "-tabs-scroll").Scrollbars(false).TrackScroll(st.TabScroll).Style(dgTabScrollStyle)
		sc.Children(func() {
			ui.Row().Style(dgTabListStyle).Children(func() {
				for idx, tbl := range spec.Tables {
					i := idx
					label := tbl.Name
					if strings.TrimSpace(label) == "" {
						label = fmt.Sprintf("Table %d", i+1)
					}
					ic := icons.FileSpreadsheet
					if tbl.Kind == "table" || tbl.Kind == "view" {
						ic = icons.Database
					}
					isActive := func() bool { return activeIdx.Get() == i }
					primitive.ClickableBox(primitive.ClickableBoxSpec{
						Key:        fmt.Sprintf("%s-tab-%d", spec.Key, i),
						Label:      func() string { return label },
						Tone:       primitive.ToneSubtle,
						Radius:     primitive.RadiusSM,
						Height:     26,
						Padding:    s.Padding(0, 10),
						ShrinkZero: true,
						Active:     isActive,
						ExtraStyle: []s.Attr{
							s.Dynamic(func() s.Attr {
								cur := r.Get()
								if isActive() {
									return s.Of(
										s.BorderWidth(1),
										s.BorderColor(cur.LineSoft),
										s.Background(cur.Card),
										s.TextColor(cur.Ink),
										s.FontWeight(theme.WeightMedium),
										s.Hover(s.Background(cur.Card), s.TextColor(cur.Ink)),
										s.Pressed(s.Background(cur.Card), s.TextColor(cur.Ink)),
									)
								}
								return s.Of(
									s.BorderWidth(1),
									s.BorderColor(s.Transparent),
									s.FontWeight(theme.WeightRegular),
								)
							}),
						},
						OnClick: func() {
							st.SetActiveTab(i)
						},
						Children: func(_ primitive.InteractiveState) {
							ui.Row().Style(dgTabContentStyle).Children(func() {
								ui.Icon(ic).Style(dgTabIconStyle)
								ui.Text(label).Style(dgTabLabelStyle)
							})
						},
					})
				}
			})
		})
		buildSearchBox(r, st, spec, activeIdx, searchMemo, searchInputRef)
	})
}

func buildFooterBar(r ui.Reader[theme.Palette], spec Spec, tbl TableData) {
	shownRows := len(tbl.Rows)
	totalRows := max(tbl.TotalRows, shownRows)
	countLabelFn := func() string {
		if tbl.TruncatedRows || totalRows > shownRows {
			if spec.Labels.RowPartialText != nil {
				if txt := spec.Labels.RowPartialText(shownRows, totalRows); txt != "" {
					return txt
				}
			}
			return fmt.Sprintf("Showing %d of %d rows", shownRows, totalRows)
		}
		if spec.Labels.RowCountText != nil {
			if txt := spec.Labels.RowCountText(shownRows); txt != "" {
				return txt
			}
		}
		return fmt.Sprintf("%d rows", shownRows)
	}

	var noteFns []func() string
	if tbl.TruncatedCols && tbl.TotalCols > len(tbl.Headers) {
		shownCols, totalCols := len(tbl.Headers), tbl.TotalCols
		noteFns = append(noteFns, func() string {
			if spec.Labels.ColTruncText != nil {
				if txt := spec.Labels.ColTruncText(shownCols, totalCols); txt != "" {
					return txt
				}
			}
			return fmt.Sprintf("Showing first %d of %d columns", shownCols, totalCols)
		})
	}
	if spec.TruncatedTables && spec.TotalTables > len(spec.Tables) {
		shownTables, totalTables := len(spec.Tables), spec.TotalTables
		noteFns = append(noteFns, func() string {
			if spec.Labels.TableTruncText != nil {
				if txt := spec.Labels.TableTruncText(shownTables, totalTables); txt != "" {
					return txt
				}
			}
			return fmt.Sprintf("Showing first %d of %d tables", shownTables, totalTables)
		})
	}

	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Key(spec.Key+"-footer").Style(
		dgFooterBaseStyle,
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.Sidebar), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Text(countLabelFn).Style(dgFooterCountStyle, s.TextColor(s.Palette.TextMuted))
		for _, noteFn := range noteFns {
			ui.Text("·").Style(dgFooterDotStyle, s.TextColor(inkFaint))
			ui.Text(noteFn).Style(dgFooterNoteStyle, s.TextColor(inkFaint))
		}
		ui.Spacer()
		if spec.Labels.ReadOnlyBadge != nil {
			ui.Show(func() bool { return spec.Labels.ReadOnlyBadge() != "" }, func() {
				ui.Text(spec.Labels.ReadOnlyBadge).Style(dgFooterBadgeStyle, s.TextColor(inkFaint))
			})
		}
	})
}
