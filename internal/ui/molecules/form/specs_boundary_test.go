// specs_boundary_test.go 覆盖 form 包全部 7 个单入口结构体（DateRangeSpec、FieldSpec、SearchBoxSpec、PopoverSearchSpec、SegmentedOption、SelectSpec、TextFieldSpec）的静态、热更新、nil、空串与 false 边界。
package form

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestFormSpecsBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)

	drStart := ui.NewSignal("2026-01-01")
	drEnd := ui.NewSignal("2026-01-07")
	drErr := ui.NewSignal("日期错误")
	fieldErr := ui.NewSignal("字段必填")
	searchVal := ui.NewSignal("abc")
	searchLbl := ui.NewSignal("搜索文件")
	searchPh := ui.NewSignal("输入关键词")
	searchClear := ui.NewSignal("清除搜索")
	popVal := ui.NewSignal("xyz")
	popPh := ui.NewSignal("过滤模型")
	popClear := ui.NewSignal("清空过滤")
	segSel := ui.NewSignal(0)
	segLbl := ui.NewSignal("列表")
	segTip := ui.NewSignal("列表视图")
	selVal := ui.NewSignal("简体中文")
	selOpen := ui.NewSignal(false)
	tfVal := ui.NewSignal("hello")
	tfLbl := ui.NewSignal("名称")
	tfPh := ui.NewSignal("输入名称")
	tfClear := ui.NewSignal("清除名称")

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(360), s.Gap(6)).Children(func() {
			// 1. DateRangeSpec: ErrorText 动态 + nil
			DateRangePicker(DateRangeSpec{
				Key:       "t3-dr-dyn",
				Start:     drStart,
				End:       drEnd,
				ErrorText: drErr.Get,
			})
			DateRangePicker(DateRangeSpec{
				Key:   "t3-dr-nil",
				Start: ui.NewSignal(""),
				End:   ui.NewSignal(""),
			})
			// 2. FieldSpec: Error 动态 + nil
			Field(FieldSpec{Key: "t3-fld-dyn", Label: "标题", Error: fieldErr.Get}, func() {
				ui.Box().Style(s.Height(20))
			})
			Field(FieldSpec{Key: "t3-fld-nil", Label: "默认"}, func() {
				ui.Box().Style(s.Height(20))
			})
			// 3. SearchBoxSpec: Label/Placeholder/ClearLabel 动态 + nil
			SearchBox(SearchBoxSpec{
				BoxKey:      "t3-sb-dyn",
				InputKey:    "t3-sb-in-dyn",
				ClearKey:    "t3-sb-clr-dyn",
				Query:       searchVal,
				Label:       searchLbl.Get,
				Placeholder: searchPh.Get,
				ClearLabel:  searchClear.Get,
			})
			SearchBox(SearchBoxSpec{
				BoxKey:   "t3-sb-nil",
				InputKey: "t3-sb-in-nil",
				ClearKey: "t3-sb-clr-nil",
				Query:    ui.NewSignal("q"),
			})
			// 4. PopoverSearchSpec: Placeholder/ClearLabel 动态 + nil
			PopoverSearchBar(PopoverSearchSpec{
				BarKey:      "t3-ps-dyn",
				InputKey:    "t3-ps-in-dyn",
				ClearKey:    "t3-ps-clr-dyn",
				Query:       popVal,
				Placeholder: popPh.Get,
				ClearLabel:  popClear.Get,
			})
			PopoverSearchBar(PopoverSearchSpec{
				BarKey:   "t3-ps-nil",
				InputKey: "t3-ps-in-nil",
				ClearKey: "t3-ps-clr-nil",
				Query:    ui.NewSignal("k"),
			})
			// 5. SegmentedOption: Label/Tooltip 动态 + nil
			SegmentedOptions("t3-seg-dyn", segSel, []SegmentedOption{
				{Label: segLbl.Get, Tooltip: segTip.Get},
				{},
			}, true)
			// 6. SelectSpec: Value/Open 动态 + nil
			Select(SelectSpec{
				Key:   "t3-sel-dyn",
				Value: selVal.Get,
				Open:  selOpen.Get,
			})
			Select(SelectSpec{Key: "t3-sel-nil", Placeholder: "请选择"})
			// 7. TextFieldSpec: Label/Placeholder/ClearLabel 动态 + nil
			TextField(TextFieldSpec{
				BoxKey:      "t3-tf-dyn",
				InputKey:    "t3-tf-in-dyn",
				ClearKey:    "t3-tf-clr-dyn",
				Value:       tfVal,
				Label:       tfLbl.Get,
				Placeholder: tfPh.Get,
				ClearLabel:  tfClear.Get,
				Clearable:   true,
			})
			TextField(TextFieldSpec{
				BoxKey:      "t3-tf-nil",
				InputKey:    "t3-tf-in-nil",
				ClearKey:    "t3-tf-clr-nil",
				Value:       ui.NewSignal("v"),
				Label:       func() string { return "" },
				Placeholder: func() string { return "空标签回退占位" },
				Clearable:   true,
			})
		})
	}, 420, 680)
	defer tt.Close()
	tt.Frame()

	for _, want := range []string{"日期错误", "字段必填", "列表", "简体中文", "请选择"} {
		if !tt.HasText(want) {
			t.Fatalf("初始表单文案缺失 %q: %v", want, tt.Texts())
		}
	}

	if err := tt.Focus("搜索文件"); err != nil {
		t.Fatalf("SearchBox 初始动态 Label 应可聚焦: %v", err)
	}
	if err := tt.Focus("空标签回退占位"); err != nil {
		t.Fatalf("TextField Label 返回空串时应回退到 Placeholder 作为无障碍标签: %v", err)
	}
	// 热更新全部动态字段
	drErr.Set("Invalid range")
	fieldErr.Set("Required")
	searchLbl.Set("Search files")
	searchPh.Set("Type keyword")
	searchClear.Set("Clear search")
	popPh.Set("Filter")
	popClear.Set("Reset")
	segLbl.Set("Grid")
	segTip.Set("Grid view")
	selVal.Set("English")
	selOpen.Set(true)
	tfLbl.Set("Name")
	tfPh.Set("Enter name")
	tfClear.Set("Clear name")
	tt.Frame()

	for _, want := range []string{"Invalid range", "Required", "Grid", "English"} {
		if !tt.HasText(want) {
			t.Fatalf("热更新表单文案未同步 %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Focus("Search files"); err != nil {
		t.Fatalf("SearchBox 热更新 Label 后应可按新标签聚焦: %v", err)
	}

	// 置空与 false 边界
	drErr.Set("")
	fieldErr.Set("")
	selVal.Set("")
	selOpen.Set(false)
	tt.Frame()
	if tt.HasText("Invalid range") || tt.HasText("Required") {
		t.Fatalf("错误文案置空后不应残留: %v", tt.Texts())
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects: %v", got)
	}
}
