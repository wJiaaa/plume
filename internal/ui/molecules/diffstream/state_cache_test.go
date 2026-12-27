package diffstream

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestBuildEditorDiffStateOptionsFitContentAndUntracked(t *testing.T) {
	if ds := BuildEditorDiffState("empty.go", "", ""); ds != nil {
		t.Fatal("双边空文本应返回 nil")
	}

	small := BuildEditorDiffState("dir/sample.go", "package sample\nvar a = 1\n", "package sample\nvar a = 2\n")
	if small == nil {
		t.Fatal("有效 Go 文本应构建非空 DiffState")
	}
	if small.Inline != editor.DiffInlineWordAlt {
		t.Fatalf("Inline = %v, want DiffInlineWordAlt", small.Inline)
	}
	if small.Indicators != editor.DiffBars {
		t.Fatalf("Indicators = %v, want DiffBars", small.Indicators)
	}
	if small.ContextLines != 3 {
		t.Fatalf("ContextLines = %d, want 3", small.ContextLines)
	}
	if !small.FitContent {
		t.Fatal("<= 800 行变更应启用 FitContent")
	}

	// 超过 800 行变更时 FitContent 应为 false。
	var bigNew strings.Builder
	for i := 0; i < DefaultDiffFitContentMaxLines+5; i++ {
		fmt.Fprintf(&bigNew, "line %d\n", i)
	}
	large := BuildEditorDiffState("big.txt", "", bigNew.String())
	if large == nil {
		t.Fatal("大文本应构建非空 DiffState")
	}
	if large.FitContent {
		t.Fatal("> 800 行变更应关闭 FitContent")
	}

	// 在 MyGo 视图渲染上下文中构建 DiffState，验证零 Untracked/OwnedWrites/StaticEffects。
	var built *editor.DiffState
	tester := ui.NewTester(func() {
		ui.Box().Children(func() {
			built = BuildEditorDiffState("main.go", "old\n", "new\n")
		})
	}, 320, 200)
	defer tester.Close()
	tester.Frame()
	if built == nil {
		t.Fatal("视图构建期内构建 DiffState 失败")
	}
	assertNoReactiveIssues(t, tester)
}
