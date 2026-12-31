// comments_image_test.go 验证 Diff 评论防漂移、动态反引号围栏 Prompt 拼接、评论条与图片 Diff 渲染。
package diffstream

import (
	"image"
	"image/color"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestCommentStore_RowKeyReconcileAndRepoIsolation(t *testing.T) {
	store := NewCommentStore()
	repoA := "/tmp/repo-a"
	repoB := "/tmp/repo-b"

	c1 := store.Add(repoA, DiffComment{
		Path:       "src/app.go",
		Side:       CommentSideNew,
		StartLine:  10,
		EndLine:    12,
		AnchorText: "return err",
		Excerpt:    []string{"+if err != nil {", "+    log.Println(err)", "+    return err"},
		Body:       "请包装错误上下文",
	})
	wantKey := "src/app.go\x00+12\x00return err"
	if c1.AnchorKey != wantKey {
		t.Fatalf("AnchorKey=%q, want %q", c1.AnchorKey, wantKey)
	}
	store.Add(repoB, DiffComment{
		Path:      "README.md",
		Side:      CommentSideOld,
		StartLine: 1,
		EndLine:   1,
		Body:      "other repo",
	})

	if store.Count(repoA) != 1 || store.Count(repoB) != 1 {
		t.Fatalf("repo isolation broken: A=%d B=%d", store.Count(repoA), store.Count(repoB))
	}

	// 在文件上方插入 5 行，原第 10-12 行下移至 15-17 行：ReconcileFile 应自动防漂移重定位。
	newLines := make([]string, 20)
	newLines[14] = "if err != nil {"
	newLines[15] = "    log.Println(err)"
	newLines[16] = "return err"
	store.ReconcileFile(repoA, "src/app.go", nil, newLines)

	got := store.ListForFile(repoA, "src/app.go")
	if len(got) != 1 || got[0].StartLine != 15 || got[0].EndLine != 17 || got[0].Stale {
		t.Fatalf("expected relocated to 15-17 without stale, got %+v", got)
	}
	if got[0].AnchorKey != "src/app.go\x00+17\x00return err" {
		t.Fatalf("relocated AnchorKey mismatch: %q", got[0].AnchorKey)
	}

	// 若锚点行被删除，标记 Stale=true 但仍保留评论不丢用户内容。
	store.ReconcileFile(repoA, "src/app.go", nil, []string{"package main"})
	got = store.ListForFile(repoA, "src/app.go")
	if len(got) != 1 || !got[0].Stale {
		t.Fatalf("expected stale=true when line removed, got %+v", got)
	}
}

func TestFormatCommentsPrompt_OrderingAndDynamicFence(t *testing.T) {
	comments := []DiffComment{
		{
			ID:        "c2",
			Path:      "b.md",
			Side:      CommentSideNew,
			StartLine: 4,
			EndLine:   6,
			Excerpt:   []string{"+```go", "+fmt.Println(\"hi\")", "+```"},
			Body:      "代码块里本来就有三个反引号",
		},
		{
			ID:        "c1",
			Path:      "a.go",
			Side:      CommentSideOld,
			StartLine: 2,
			EndLine:   2,
			Excerpt:   []string{"-oldLine()"},
			Body:      "先修这个",
		},
	}

	prompt := FormatCommentsPrompt("/workspace/demo", comments)
	if !strings.Contains(prompt, "Workspace: `/workspace/demo`") {
		t.Fatalf("missing workspace path in prompt:\n%s", prompt)
	}
	idxA := strings.Index(prompt, "(1) `a.go:2`")
	idxB := strings.Index(prompt, "(2) `b.md:4-6`")
	if idxA < 0 || idxB < 0 || idxA > idxB {
		t.Fatalf("expected deterministic sort (1) a.go before (2) b.md:\n%s", prompt)
	}
	if !strings.Contains(prompt, "````diff\n+```go\n") {
		t.Fatalf("expected dynamic 4-backtick fence for code containing triple backticks:\n%s", prompt)
	}
}

func TestImageDiffAndCommentsBarRender(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	imgA := image.NewRGBA(image.Rect(0, 0, 8, 8))
	imgA.Set(0, 0, color.RGBA{R: 255, A: 255})
	bmpA := ui.NewBitmap(imgA)
	bmpB := ui.NewBitmap(imgA)

	cleared := false
	sent := false
	draft := ui.NewSignal("请改成异步")
	saved := false

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ImageDiff(ImageDiffSpec{
				Key:          "img-side",
				Mode:         ImageDiffSideBySide,
				OldBmp:       bmpA,
				NewBmp:       bmpB,
				OldWidth:     8,
				OldHeight:    8,
				NewWidth:     8,
				NewHeight:    8,
				OldSizeBytes: 512,
				NewSizeBytes: 1024,
				BeforeLabel:  func() string { return "改动前" },
				AfterLabel:   func() string { return "改动后" },
			})
			ImageDiff(ImageDiffSpec{
				Key:                "img-bin",
				Mode:               ImageDiffSideBySide,
				BinaryFallbackText: func() string { return "二进制文件 (2.0 KB)" },
			})
			CommentComposer(CommentComposerSpec{
				Key:         "cc-1",
				RangeLabel:  "L10-12",
				Draft:       draft,
				Placeholder: func() string { return "写评论" },
				CancelLabel: func() string { return "取消" },
				SaveLabel:   func() string { return "保存评论" },
				OnSave:      func() { saved = true },
			})
			CommentsBar(CommentsBarSpec{
				Key:        "cbar",
				Count:      2,
				CountLabel: func() string { return "2 条评论" },
				ClearLabel: func() string { return "清除" },
				SendLabel:  func() string { return "发给 Agent" },
				OnClear:    func() { cleared = true },
				OnSend:     func() { sent = true },
			})
		})
	}, 640, 720)

	tt.Frame()
	if !tt.HasText("改动前") || !tt.HasText("改动后") || !tt.HasText("二进制文件 (2.0 KB)") {
		t.Fatalf("expected image diff and binary fallback texts, got %v", tt.Texts())
	}
	if err := tt.Click("保存评论"); err != nil {
		t.Fatalf("click save comment: %v", err)
	}
	if !saved {
		t.Fatal("expected OnSave invoked")
	}
	if err := tt.Click("发给 Agent"); err != nil {
		t.Fatalf("click send comments: %v", err)
	}
	if !sent {
		t.Fatal("expected OnSend invoked")
	}
	if err := tt.Click("清除"); err != nil {
		t.Fatalf("click clear comments: %v", err)
	}
	if !cleared {
		t.Fatal("expected OnClear invoked")
	}
	assertNoReactiveIssues(t, tt)
}

func TestCommentStoreFileRevAndFilteredList(t *testing.T) {
	store := NewCommentStore()
	repo := "/repo/filter-rev"

	if rev := store.FileRev(repo, "a.go"); rev != 0 {
		t.Fatalf("empty store FileRev=%d want 0", rev)
	}
	c1 := store.Add(repo, DiffComment{Path: "a.go", Side: CommentSideNew, StartLine: 10, EndLine: 10, Excerpt: []string{"+a"}, Body: "note a2"})
	revA1 := store.FileRev(repo, "a.go")
	revB0 := store.FileRev(repo, "b.go")
	if revA1 == 0 || revB0 != 0 {
		t.Fatalf("adding a.go should only bump a.go rev: revA=%d revB=%d", revA1, revB0)
	}

	store.Add(repo, DiffComment{Path: "a.go", Side: CommentSideNew, StartLine: 2, EndLine: 2, Body: "note a1"})
	store.Add(repo, DiffComment{Path: "b.go", Side: CommentSideNew, StartLine: 1, EndLine: 1, Body: "note b"})
	if store.FileRev(repo, "b.go") == 0 {
		t.Fatal("expected b.go FileRev incremented")
	}

	listA := store.ListForFile(repo, "a.go")
	if len(listA) != 2 || listA[0].StartLine != 2 || listA[1].StartLine != 10 {
		t.Fatalf("ListForFile(a.go) should return sorted matching comments only: %+v", listA)
	}
	if listMissing := store.ListForFile(repo, "missing.go"); listMissing != nil {
		t.Fatalf("missing file should return nil, got %+v", listMissing)
	}

	revBeforeUpdate := store.FileRev(repo, "a.go")
	if !store.Update(repo, c1.ID, "updated") || store.FileRev(repo, "a.go") <= revBeforeUpdate {
		t.Fatal("Update should bump target file rev")
	}
	revBeforeDelete := store.FileRev(repo, "a.go")
	if !store.Delete(repo, c1.ID) || store.FileRev(repo, "a.go") <= revBeforeDelete {
		t.Fatal("Delete should bump target file rev")
	}
	revBeforeClear := store.FileRev(repo, "b.go")
	store.Clear(repo)
	if store.FileRev(repo, "b.go") <= revBeforeClear {
		t.Fatal("Clear should bump repo clear rev visible to all files")
	}
}

func TestImageDiffSingleSideTooLargeShowsTooLargeLabel(t *testing.T) {
	imgA := image.NewRGBA(image.Rect(0, 0, 8, 8))
	imgA.Set(0, 0, color.RGBA{R: 255, A: 255})
	bmpA := ui.NewBitmap(imgA)

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ImageDiff(ImageDiffSpec{
				Key:           "img-one-side-large",
				Mode:          ImageDiffSideBySide,
				OldBmp:        bmpA,
				OldWidth:      8,
				OldHeight:     8,
				OldSizeBytes:  1024,
				NewBmp:        nil,
				NewSizeBytes:  5 << 20,
				NewTooLarge:   true,
				BeforeLabel:   func() string { return "改动前" },
				AfterLabel:    func() string { return "改动后" },
				EmptyLabel:    func() string { return "无此版本" },
				TooLargeLabel: func() string { return "图片超限无法对比" },
			})
			ImageDiff(ImageDiffSpec{
				Key:           "img-after-only-large",
				Mode:          ImageDiffAfterOnly,
				NewSizeBytes:  6 << 20,
				NewTooLarge:   true,
				AfterLabel:    func() string { return "新增大图" },
				EmptyLabel:    func() string { return "无此版本" },
				TooLargeLabel: func() string { return "单侧新增超限" },
			})
		})
	}, 640, 640)
	t.Cleanup(tt.Close)
	tt.Frame()

	if !tt.HasText("图片超限无法对比") || !tt.HasText("单侧新增超限") {
		t.Fatalf("单侧超限时应显示 TooLargeLabel，实际文本=%v", tt.Texts())
	}
	if tt.HasText("无此版本") {
		t.Fatalf("单侧超限时不得误显 EmptyLabel（无此版本），实际文本=%v", tt.Texts())
	}
	assertNoReactiveIssues(t, tt)
}

func TestCommentStoreDeleteAndMoveHelpers(t *testing.T) {
	store := NewCommentStore()
	repo := "/repo/move-delete"
	store.Add(repo, DiffComment{Path: "unstaged::a.go", Side: CommentSideNew, StartLine: 2, EndLine: 2, AnchorText: "x", Body: "u-a"})
	store.Add(repo, DiffComment{Path: "unstaged::b.go", Side: CommentSideNew, StartLine: 3, EndLine: 3, AnchorText: "y", Body: "u-b"})
	store.Add(repo, DiffComment{Path: "staged::c.go", Side: CommentSideNew, StartLine: 4, EndLine: 4, AnchorText: "z", Body: "s-c"})

	if moved := store.MoveFile(repo, "unstaged::a.go", "staged::a.go"); moved != 1 {
		t.Fatalf("MoveFile 应迁移 1 条，got=%d", moved)
	}
	if got := store.ListForFile(repo, "staged::a.go"); len(got) != 1 || got[0].AnchorKey != BuildRowKey("staged::a.go", CommentSideNew, 2, "x") {
		t.Fatalf("MoveFile 后 AnchorKey 未更新：%+v", got)
	}
	if removed := store.DeleteForFile(repo, "unstaged::b.go"); removed != 1 || store.Count(repo) != 2 {
		t.Fatalf("DeleteForFile 异常：removed=%d count=%d", removed, store.Count(repo))
	}
	if moved := store.MoveByPrefix(repo, "staged::", "unstaged::"); moved != 2 {
		t.Fatalf("MoveByPrefix 应迁移 2 条，got=%d", moved)
	}
	if removed := store.DeleteByPrefix(repo, "unstaged::"); removed != 2 || store.Count(repo) != 0 {
		t.Fatalf("DeleteByPrefix 应清空 2 条，removed=%d count=%d", removed, store.Count(repo))
	}
}
