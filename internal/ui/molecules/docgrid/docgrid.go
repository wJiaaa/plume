// Package docgrid 提供零业务依赖的纯 UI 虚拟化数据网格分子组件，
// 用于电子表格（XLSX/XLSB/XLS/ODS）与 SQLite 数据库只读预览：支持多表标签栏、行号列、数字 tnum 右对齐、双向滚动与行数统计条。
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

// State 持有单份文档预览网格的标签选中信号、1.0 双向滚动状态与列宽缓存。
type State struct {
	ActiveTab     *ui.Signal[int]
	TabScroll     *ui.ScrollState
	VScroll       *ui.ScrollState
	HScroll       *ui.ScrollState
	colWidthCache map[int][]float32
}

// NewState 创建已初始化全部信号与滚动状态的文档预览网格状态对象。
func NewState() *State {
	return &State{
		ActiveTab: ui.NewSignal(0),
		TabScroll: ui.NewScrollState(),
		VScroll:   ui.NewScrollState(),
		HScroll:   ui.NewScrollState(),
	}
}

func (st *State) ensureInit() {
	if st.ActiveTab == nil {
		st.ActiveTab = ui.NewSignal(0)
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

// SetActiveTab 切换当前激活表索引并重置双向滚动位置至表头起点。
func (st *State) SetActiveTab(idx int) {
	st.ensureInit()
	if st.ActiveTab.Peek() == idx {
		return
	}
	st.ActiveTab.Set(idx)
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

// Spec 配置虚拟化只读数据网格的输入数据与外观选项。
type Spec struct {
	Key             string
	Tables          []TableData
	TotalTables     int
	TruncatedTables bool
	Reduced         bool
	Labels          Labels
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

// Build 渲染完整的只读数据网格：表切换标签栏 + 双向虚拟化网格（layout.NativeScroll + ui.For 窗口切片）+ 底部统计条。
func Build(st *State, spec Spec) {
	r := theme.Reader()
	if st == nil {
		st = NewState()
	} else {
		st.ensureInit()
	}
	if len(spec.Tables) == 0 {
		emptyText := spec.Labels.EmptyNoTables
		if emptyText == "" {
			emptyText = "No sheets or tables found"
		}
		feedback.EmptyState(feedback.EmptySpec{
			Key:      spec.Key + "-empty-all",
			Icon:     icons.FileSpreadsheet,
			Title:    func() string { return emptyText },
			Subtitle: func() string { return spec.Labels.ReadOnlyBadge },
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

	ui.Column().Key(spec.Key).Style(dgRootBaseStyle, s.Background(s.Palette.Background)).Children(func() {
		// 1. 工作表 / 数据库表切换标签栏（保留挂载不随切表重建）
		buildTabStrip(r, st, spec, activeIdx)

		// 2. 当前激活表的主网格视口与底部统计条
		ui.DynamicOn(activeIdx.Get, func(tabIdx int) {
			active := spec.Tables[tabIdx]
			colWidths := st.resolveColWidths(tabIdx, active)
			buildGridViewport(r, st, spec, tabIdx, active, colWidths)
			buildFooterBar(r, spec, active)
		})
	})
}

func buildTabStrip(r ui.Reader[theme.Palette], st *State, spec Spec, activeIdx *ui.Memo[int]) {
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
	})
}

func buildFooterBar(r ui.Reader[theme.Palette], spec Spec, tbl TableData) {
	shownRows := len(tbl.Rows)
	totalRows := max(tbl.TotalRows, shownRows)
	var countLabel string
	if tbl.TruncatedRows || totalRows > shownRows {
		if spec.Labels.RowPartialText != nil {
			countLabel = spec.Labels.RowPartialText(shownRows, totalRows)
		} else {
			countLabel = fmt.Sprintf("显示 %d / %d 行", shownRows, totalRows)
		}
	} else if spec.Labels.RowCountText != nil {
		countLabel = spec.Labels.RowCountText(shownRows)
	} else {
		countLabel = fmt.Sprintf("%d 行", shownRows)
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

	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Key(spec.Key+"-footer").Style(
		dgFooterBaseStyle,
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.Sidebar), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Text(countLabel).Style(dgFooterCountStyle, s.TextColor(inkMuted))
		for _, note := range notes {
			ui.Text("·").Style(dgFooterDotStyle, s.TextColor(inkFaint))
			ui.Text(note).Style(dgFooterNoteStyle, s.TextColor(inkFaint))
		}
		ui.Spacer()
		if spec.Labels.ReadOnlyBadge != "" {
			ui.Text(spec.Labels.ReadOnlyBadge).Style(dgFooterBadgeStyle, s.TextColor(inkFaint))
		}
	})
}
