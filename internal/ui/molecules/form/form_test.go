package form

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestFormComponentsRenderAndInteract(t *testing.T) {
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	name := "Plume"
	query := "abc"
	popQuery := "xyz"
	checked := false
	seg := 0
	segChanged := false
	iconSeg := 0
	escaped := false

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).FillWidth().Padding(16).Gap(10).Children(func() {
			Field(c, p, FieldSpec{
				Key:      "f-name",
				Label:    "项目名称",
				Required: true,
				Error:    "名称不能为空",
			}, func() {
				TextField(c, p, TextFieldSpec{
					InputKey:    "tf-name",
					Value:       &name,
					Label:       "项目名称",
					Placeholder: "输入名称",
					Clearable:   true,
					ClearLabel:  "清空名称",
					Invalid:     true,
				})
			})
			SearchBox(c, p, SearchBoxSpec{
				BoxKey:      "sb-box",
				InputKey:    "sb-input",
				ClearKey:    "sb-clear",
				Query:       &query,
				Label:       "搜索文件",
				Placeholder: "搜索",
				ClearLabel:  "清空搜索",
			})
			PopoverSearchBar(c, p, PopoverSearchSpec{
				BarKey:      "ps-bar",
				InputKey:    "ps-input",
				ClearKey:    "ps-clear",
				Query:       &popQuery,
				Placeholder: "筛选模型",
				ClearLabel:  "清空浮层搜索",
				OnEscape:    func() { escaped = true },
			})
			Switch(c, p, "sw-auto", "自动保存", checked, true, func(v bool) { checked = v })
			if Segmented(c, p, "seg-view", &seg, []string{"列表", "网格", "树形"}, false, true) {
				segChanged = true
			}
			SegmentedOptions(c, p, "seg-diff-layout", &iconSeg, []SegmentedOption{
				{Label: "统一视图", Icon: icons.Rows3, IconOnly: true},
				{Label: "分栏视图", Icon: icons.Columns, IconOnly: true},
			}, true, true)
		})
	}, 520, 460)
	tester.Frame()

	for _, want := range []string{"项目名称", "*", "名称不能为空"} {
		if !tester.HasText(want) {
			t.Fatalf("表单字段缺少预期文案 %q，实际=%q", want, tester.Texts())
		}
	}
	if err := tester.Click("清空名称"); err != nil {
		t.Fatalf("点击 TextField 清除按钮失败：%v", err)
	}
	if err := tester.Click("清空搜索"); err != nil {
		t.Fatalf("点击 SearchBox 清除按钮失败：%v", err)
	}
	if err := tester.Click("清空浮层搜索"); err != nil {
		t.Fatalf("点击 PopoverSearchBar 清除按钮失败：%v", err)
	}
	if err := tester.Click("网格"); err != nil {
		t.Fatalf("点击 Segmented 选项失败：%v", err)
	}
	if err := tester.Click("分栏视图"); err != nil {
		t.Fatalf("点击图标 SegmentedOptions 失败：%v", err)
	}
	tester.Frame()

	if name != "" || query != "" || popQuery != "" {
		t.Fatalf("清空按钮未重置绑定值：name=%q query=%q popQuery=%q", name, query, popQuery)
	}
	if seg != 1 || !segChanged {
		t.Fatalf("Segmented 状态未切换：seg=%d changed=%v", seg, segChanged)
	}
	if iconSeg != 1 {
		t.Fatalf("SegmentedOptions 图标分段器未切换：iconSeg=%d", iconSeg)
	}
	if escaped {
		t.Fatal("未按 Esc 时不应触发 OnEscape")
	}
}

func TestSegmentedUnselectedMinusOneCanPickFirstOption(t *testing.T) {
	selected := -1
	changed := false
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Padding(16).Children(func() {
			if Segmented(c, p, "seg-unselected", &selected, []string{"关闭", "低", "中", "高"}, false, true) {
				changed = true
			}
		})
	}, 400, 120)

	tester.Frame()
	if selected != -1 {
		t.Fatalf("未命中项不应被强行改写成 0，got=%d", selected)
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatalf("点击第 0 项失败：%v", err)
	}
	tester.Frame()
	if !changed || selected != 0 {
		t.Fatalf("无选中态(-1)点击第 0 项应成功触发变更：selected=%d changed=%v", selected, changed)
	}
}
