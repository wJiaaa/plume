package diffstream

import (
	"testing"

	"github.com/egoist/mygo/style"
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
	rightClicked := false
	copiedPath := ""
	splitMode := false
	if SplitMinWidth != 720 {
		t.Fatalf("SplitMinWidth = %v, want 720", SplitMinWidth)
	}
	canSplit := false // 模拟 <720px 禁用分栏

	p := theme.Compute(false, style.Hex("#339cff"), 0.5)
	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(style.Background(p.Shell))
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			Toolbar(ToolbarSpec{
				Key:            "ds-bar",
				FileCountText:  func() string { return "2 个文件" },
				TotalAdded:     12,
				TotalRemoved:   3,
				AnyExpanded:    true,
				CanSplit:       canSplit,
				Split:          func() bool { return splitMode },
				Wrap:           false,
				ExpandAllTip:   func() string { return "全部展开" },
				CollapseAllTip: func() string { return "全部折叠" },
				UnifiedLabel:   func() string { return "统一视图" },
				SplitLabel:     func() string { return "分栏视图" },
				WrapTip:        func() string { return "自动换行" },
				OnToggleAll:    func() { toggledAll = true },
				OnSplitChange:  func(s bool) { splitMode = s },
				OnWrapToggle:   func() { wrapToggled = true },
			})
			FileItem(FileItemSpec{
				Key:          "ds-item-0",
				Path:         "internal/app/main.go",
				Icon:         icons.FileCode,
				Added:        10,
				Removed:      2,
				StatusBadge:  "M",
				Open:         true,
				ShowDir:      true,
				CopyTip:      func() string { return "复制路径" },
				CopiedTip:    func() string { return "已复制" },
				OnToggle:     func() { itemToggled = true },
				OnCopy:       func(path string) { copiedPath = path },
				OnRightClick: func(_, _ float32) { rightClicked = true },
				Body: func() {
					ui.Text("+added line").Style(style.Font("monospace"), style.FontSize(12), style.TextColor(p.Ink))
				},
			})
		})
	}, 480, 320)
	tester.Frame()

	// <720px 时分栏切换按钮不应存在。
	if err := tester.Click("分栏视图"); err == nil {
		t.Fatal("窄宽（<720px）下分栏切换按钮必须隐藏禁用")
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
	// 悬停行头后点击复制路径与右键菜单。
	if rowRect, ok := tester.Find("internal/app/main.go"); ok {
		tester.MoveTo(ui.Point{X: rowRect.X + 20, Y: rowRect.Y + rowRect.H/2})
		tester.Frame()
		if err := tester.Click("复制路径"); err != nil || copiedPath != "internal/app/main.go" {
			t.Fatalf("悬停后点击复制路径失败：err=%v copied=%q", err, copiedPath)
		}
		tester.RightClickAt(ui.Point{X: rowRect.X + 20, Y: rowRect.Y + rowRect.H/2})
		tester.Frame()
		if !rightClicked {
			t.Fatal("右键点击文件头应触发 OnRightClick")
		}
	}
	assertNoReactiveIssues(t, tester)
}

func TestToolbarSplitFuncSyncsSegmentedSelection(t *testing.T) {
	splitSig := ui.NewSignal(false)
	var gotSplit []bool

	tt := ui.NewTester(func() {
		Toolbar(ToolbarSpec{
			Key:           "tb-split-sync",
			FileCountText: func() string { return "2 files" },
			CanSplit:      true,
			Split:         splitSig.Get,
			Reduced:       true,
			UnifiedLabel:  func() string { return "Unified" },
			SplitLabel:    func() string { return "Split" },
			WrapTip:       func() string { return "Wrap" },
			ExpandAllTip:  func() string { return "Expand" },
			OnSplitChange: func(sp bool) {
				gotSplit = append(gotSplit, sp)
				splitSig.Set(sp)
			},
		})
	}, 640, 120)
	defer tt.Close()
	tt.Frame()

	// 外部切换 splitSig 后，分段器同步更新且零响应式告警。
	splitSig.Set(true)
	tt.Frame()
	if err := tt.Click("Unified"); err != nil {
		t.Fatalf("click Unified failed: %v", err)
	}
	tt.Frame()
	if len(gotSplit) != 1 || gotSplit[0] != false {
		t.Fatalf("clicking Unified after external splitSig=true should trigger OnSplitChange(false), got %v", gotSplit)
	}
	assertNoReactiveIssues(t, tt)
}

func TestDiffStreamSpecsReactiveLabels(t *testing.T) {
	fileCount := ui.NewSignal("2 个文件")
	expandTip := ui.NewSignal("全部展开")
	unifiedLbl := ui.NewSignal("统一")
	splitLbl := ui.NewSignal("分栏")
	wrapTip := ui.NewSignal("换行")
	copyTip := ui.NewSignal("复制路径")
	copiedTip := ui.NewSignal("已复制")
	countLbl := ui.NewSignal("1 条评论")
	clearLbl := ui.NewSignal("清除")
	sendLbl := ui.NewSignal("发送")
	staleLbl := ui.NewSignal("已过期")
	editTip := ui.NewSignal("编辑")
	delTip := ui.NewSignal("删除")
	phLbl := ui.NewSignal("输入评审意见")
	cancelLbl := ui.NewSignal("取消")
	saveLbl := ui.NewSignal("保存")
	draft := ui.NewSignal("note")

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			Toolbar(ToolbarSpec{
				Key:           "dyn-tb",
				FileCountText: fileCount.Get,
				CanSplit:      true,
				ExpandAllTip:  expandTip.Get,
				UnifiedLabel:  unifiedLbl.Get,
				SplitLabel:    splitLbl.Get,
				WrapTip:       wrapTip.Get,
			})
			FileItem(FileItemSpec{
				Key:       "dyn-fi",
				Path:      "a/b.go",
				Open:      true,
				ShowDir:   true,
				CopyTip:   copyTip.Get,
				CopiedTip: copiedTip.Get,
				OnCopy:    func(string) {},
			})
			CommentCard(CommentCardSpec{
				Key:        "dyn-cc",
				RangeLabel: "L1",
				Body:       "body",
				Stale:      true,
				StaleLabel: staleLbl.Get,
				EditTip:    editTip.Get,
				DeleteTip:  delTip.Get,
				OnEdit:     func() {},
				OnDelete:   func() {},
			})
			CommentComposer(CommentComposerSpec{
				Key:         "dyn-comp",
				RangeLabel:  "L2",
				Draft:       draft,
				Placeholder: phLbl.Get,
				CancelLabel: cancelLbl.Get,
				SaveLabel:   saveLbl.Get,
			})
			CommentsBar(CommentsBarSpec{
				Key:        "dyn-bar",
				Count:      1,
				CountLabel: countLbl.Get,
				ClearLabel: clearLbl.Get,
				SendLabel:  sendLbl.Get,
			})
		})
	}, 640, 520)
	defer tt.Close()
	tt.Frame()

	for _, want := range []string{"2 个文件", "1 条评论", "清除", "发送", "已过期", "取消", "保存"} {
		if !tt.HasText(want) {
			t.Fatalf("初始文案缺失 %q，实际=%v", want, tt.Texts())
		}
	}

	fileCount.Set("2 files")
	expandTip.Set("Expand all")
	unifiedLbl.Set("Unified")
	splitLbl.Set("Split")
	wrapTip.Set("Wrap")
	copyTip.Set("Copy path")
	copiedTip.Set("Copied")
	countLbl.Set("1 comment")
	clearLbl.Set("Clear")
	sendLbl.Set("Send")
	staleLbl.Set("Outdated")
	editTip.Set("Edit")
	delTip.Set("Delete")
	phLbl.Set("Write review")
	cancelLbl.Set("Cancel")
	saveLbl.Set("Save")
	tt.Frame()

	for _, want := range []string{"2 files", "1 comment", "Clear", "Send", "Outdated", "Cancel", "Save"} {
		if !tt.HasText(want) {
			t.Fatalf("热更新后文案缺失 %q，实际=%v", want, tt.Texts())
		}
	}
	assertNoReactiveIssues(t, tt)
}
