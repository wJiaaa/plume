package form

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func assertNoReactiveIssues(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现绑定/视图内非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func TestFormComponentsRenderAndInteract(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	name := ui.NewSignal("Plume")
	query := ui.NewSignal("abc")
	popQuery := ui.NewSignal("xyz")
	checked := ui.NewSignal(false)
	switchChanged := false
	seg := ui.NewSignal(0)
	segChanged := false
	iconSeg := ui.NewSignal(0)
	escaped := false

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
			Field(p, FieldSpec{
				Key:      "f-name",
				Label:    "项目名称",
				Required: true,
				Error:    "名称不能为空",
			}, func() {
				TextField(p, TextFieldSpec{
					InputKey:    "tf-name",
					Value:       name,
					Label:       "项目名称",
					Placeholder: "输入名称",
					Clearable:   true,
					ClearLabel:  "清空名称",
					Invalid:     true,
				})
			})
			SearchBox(p, SearchBoxSpec{
				BoxKey:      "sb-box",
				InputKey:    "sb-input",
				ClearKey:    "sb-clear",
				Query:       query,
				Label:       "搜索文件",
				Placeholder: "搜索",
				ClearLabel:  "清空搜索",
			})
			PopoverSearchBar(p, PopoverSearchSpec{
				BarKey:      "ps-bar",
				InputKey:    "ps-input",
				ClearKey:    "ps-clear",
				Query:       popQuery,
				Placeholder: "筛选模型",
				ClearLabel:  "清空浮层搜索",
				OnEscape:    func() { escaped = true },
			})
			Switch(p, "sw-auto", "自动保存", checked, true, func(v bool) { switchChanged = v })
			Segmented(p, "seg-view", seg, []string{"列表", "网格", "树形"}, false, true, func(int) {
				segChanged = true
			})
			SegmentedOptions(p, "seg-diff-layout", iconSeg, []SegmentedOption{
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
	if err := tester.Click("自动保存"); err != nil {
		t.Fatalf("点击 Switch 失败：%v", err)
	}
	if err := tester.Click("网格"); err != nil {
		t.Fatalf("点击 Segmented 选项失败：%v", err)
	}
	if err := tester.Click("分栏视图"); err != nil {
		t.Fatalf("点击图标 SegmentedOptions 失败：%v", err)
	}
	tester.Frame()

	if name.Peek() != "" || query.Peek() != "" || popQuery.Peek() != "" {
		t.Fatalf("清空按钮未重置绑定值：name=%q query=%q popQuery=%q", name.Peek(), query.Peek(), popQuery.Peek())
	}
	if !checked.Peek() || !switchChanged {
		t.Fatalf("Switch 状态未切换：checked=%v onChange=%v", checked.Peek(), switchChanged)
	}
	if seg.Peek() != 1 || !segChanged {
		t.Fatalf("Segmented 状态未切换：seg=%d changed=%v", seg.Peek(), segChanged)
	}
	if iconSeg.Peek() != 1 {
		t.Fatalf("SegmentedOptions 图标分段器未切换：iconSeg=%d", iconSeg.Peek())
	}
	if escaped {
		t.Fatal("未按 Esc 时不应触发 OnEscape")
	}
	assertNoReactiveIssues(t, tester)
}

func TestSegmentedUnselectedMinusOneCanPickFirstOption(t *testing.T) {
	selected := ui.NewSignal(-1)
	changed := false
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			Segmented(p, "seg-unselected", selected, []string{"关闭", "低", "中", "高"}, false, true, func(int) {
				changed = true
			})
		})
	}, 400, 120)

	tester.Frame()
	if selected.Peek() != -1 {
		t.Fatalf("未命中项不应被强行改写成 0，got=%d", selected.Peek())
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatalf("点击第 0 项失败：%v", err)
	}
	tester.Frame()
	if !changed || selected.Peek() != 0 {
		t.Fatalf("无选中态(-1)点击第 0 项应成功触发变更：selected=%d changed=%v", selected.Peek(), changed)
	}
	assertNoReactiveIssues(t, tester)
}
