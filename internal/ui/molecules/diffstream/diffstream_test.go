package diffstream

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestFormatStatCount(t *testing.T) {
	if got := FormatStatCount(42); got != "42" {
		t.Fatalf("got=%q want 42", got)
	}
	if got := FormatStatCount(12340); got != "12.3k" {
		t.Fatalf("got=%q want 12.3k", got)
	}
	if got := FormatStatCount(1_250_000); got != "1.2m" && got != "1.3m" {
		t.Fatalf("got=%q want 1.2m/1.3m", got)
	}
}

func TestDiffStreamToolbarNarrowHidesSplitAndRendersStickyItem(t *testing.T) {
	toggledAll := false
	wrapToggled := false
	itemToggled := false
	splitMode := false
	canSplit := false // 模拟 <540px 禁用分栏

	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			Toolbar(c, p, ToolbarSpec{
				Key:            "ds-bar",
				FileCountText:  "2 个文件",
				TotalAdded:     12,
				TotalRemoved:   3,
				AnyExpanded:    true,
				CanSplit:       canSplit,
				Split:          splitMode,
				Wrap:           false,
				ExpandAllTip:   "全部展开",
				CollapseAllTip: "全部折叠",
				UnifiedLabel:   "统一视图",
				SplitLabel:     "分栏视图",
				WrapTip:        "自动换行",
				OnToggleAll:    func() { toggledAll = true },
				OnSplitChange:  func(s bool) { splitMode = s },
				OnWrapToggle:   func() { wrapToggled = true },
			})
			FileItem(c, p, FileItemSpec{
				Key:         "ds-item-0",
				Path:        "internal/app/main.go",
				Icon:        icons.FileCode,
				Added:       10,
				Removed:     2,
				StatusBadge: "M",
				Open:        true,
				ShowDir:     true,
				CopyTip:     "复制路径",
				CopiedTip:   "已复制",
				OnToggle:    func() { itemToggled = true },
				Body: func() {
					ui.Text(c, "+added line").Font("monospace").FontSize(12).TextColor(p.Ink)
				},
			})
		})
	}, 480, 320)

	// <540px 时分栏切换按钮不应存在。
	if err := tester.Click("分栏视图"); err == nil {
		t.Fatal("窄宽（<540px）下分栏切换按钮必须隐藏禁用")
	}
	if err := tester.Click("全部折叠"); err != nil || !toggledAll {
		t.Fatalf("点击全部折叠失败：err=%v toggled=%v", err, toggledAll)
	}
	if err := tester.Click("自动换行"); err != nil || !wrapToggled {
		t.Fatalf("点击自动换行失败：err=%v wrap=%v", err, wrapToggled)
	}
	if err := tester.Click("internal/app/main.go"); err != nil || !itemToggled {
		t.Fatalf("点击文件头折叠失败：err=%v toggled=%v", err, itemToggled)
	}
}
