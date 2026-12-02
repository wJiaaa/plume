package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"plume/internal/gitutil"
	"plume/internal/locales"
)

func TestGitCompactTreeAndCommitGraphAlgorithms(t *testing.T) {
	items := []gitDiffItem{
		{Key: "u:packages/builtin/git/panel.go", Path: "packages/builtin/git/panel.go", Status: 'M', Added: 10, Removed: 3},
		{Key: "u:packages/builtin/git/view.go", Path: "packages/builtin/git/view.go", Status: 'A', Added: 25, Removed: 0},
		{Key: "u:README.md", Path: "README.md", Status: 'M', Added: 2, Removed: 1},
	}
	tree := buildGitCompactTree(items)
	if len(tree.Children) != 2 {
		t.Fatalf("根节点应含 1 个折叠目录 + 1 个文件，实际 %d", len(tree.Children))
	}
	dir := tree.Children[0]
	if dir.IsFile || dir.Name != "packages/builtin/git" || dir.Added != 35 || dir.Removed != 3 {
		t.Fatalf("单子目录链折叠与统计汇总异常：%+v", dir)
	}
	if !tree.Children[1].IsFile || tree.Children[1].Name != "README.md" {
		t.Fatalf("目录应排在文件之前，第二项实际为 %+v", tree.Children[1])
	}

	commits := []gitutil.CommitEntry{
		{SHA: "c3", ShortSHA: "c3", Subject: "merge feat", Parents: []string{"c2", "f1"}, Date: time.Now()},
		{SHA: "f1", ShortSHA: "f1", Subject: "feat work", Parents: []string{"c1"}, Date: time.Now().Add(-time.Hour)},
		{SHA: "c2", ShortSHA: "c2", Subject: "main work", Parents: []string{"c1"}, Date: time.Now().Add(-2 * time.Hour)},
		{SHA: "c1", ShortSHA: "c1", Subject: "init", Date: time.Now().Add(-3 * time.Hour)},
	}
	rows := buildGitCommitGraph(commits)
	if len(rows) != 4 {
		t.Fatalf("图谱行数应为 4，实际 %d", len(rows))
	}
	if len(rows[0].out) != 2 {
		t.Fatalf("合并提交应分出 2 条父连线，实际 %+v", rows[0].out)
	}
	widths := gitCommitGraphWidths(rows, gitGraphLaneWidth)
	if widths[0] < 2*gitGraphLaneWidth {
		t.Fatalf("合并分叉后图谱宽度应至少占 2 列，实际 %v", widths)
	}

	m := locales.In("zh-Hans")
	two := 2
	plan := computeGitSyncPlan(gitutil.Status{
		IsRepo:      true,
		Branch:      "mygo",
		Upstream:    "origin/mygo",
		Ahead:       2,
		Behind:      1,
		RemoteState: gitutil.RemoteTracking,
		Unpushed:    &two,
	}, m)
	if !plan.push.emphasis || !plan.pull.emphasis || !plan.canPush || plan.detail != "origin/mygo" {
		t.Fatalf("tracking 同步计划异常：%+v", plan)
	}
	unpub := computeGitSyncPlan(gitutil.Status{
		IsRepo:      true,
		Branch:      "feat/new",
		RemoteState: gitutil.RemoteNoUpstream,
		Remote:      "origin",
		Unpushed:    nil,
	}, m)
	if !unpub.neverPublished || !unpub.push.emphasis || !unpub.pull.disabled {
		t.Fatalf("未发布分支同步计划异常：%+v", unpub)
	}
}

func TestGitPanelElectronAlignedViewsAndInteractions(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("系统未安装 git")
	}
	h := newHarness(t)
	h.app.prefs.PanelWidth = 600

	// 1. 非仓库目录展示 Electron 风格空态（「初始化仓库」+「让 Agent 处理」），点击初始化后进入仓库视图。
	plainDir := t.TempDir()
	h.app.openGitPanelFor(nil, plainDir)
	h.applyUntil("非仓库空态检测完成", func() bool {
		tab := h.app.findPanelTabByKind(panelGit)
		return tab != nil && tab.git != nil && !tab.git.loading
	})
	h.settle()
	if !h.tester.HasText("未检测到 Git 仓库") || !h.tester.HasText("初始化仓库") || !h.tester.HasText("让 Agent 处理") {
		t.Fatalf("非仓库目录应展示 Electron 风格空态与动作按钮，实际画面=%q", h.tester.Texts())
	}

	// 2. 真实 Git 仓库：验证改动视图工具栏、树状切换、手风琴 Diff、提交弹窗、历史图谱与分支对比。
	repo := t.TempDir()
	mustGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败：%v\n%s", args, err, out)
		}
	}
	mustGit("init", "-b", "main")
	mustGit("config", "user.name", "Plume Test")
	mustGit("config", "user.email", "test@plume.local")
	if err := os.MkdirAll(filepath.Join(repo, "pkg/ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg/ui/widget.go"), []byte("package ui\n\nconst V = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit("add", "-A")
	mustGit("commit", "-m", "chore: initial widget")
	mustGit("branch", "feature/compare")
	if err := os.WriteFile(filepath.Join(repo, "pkg/ui/widget.go"), []byte("package ui\n\nconst V = 2\nconst Extra = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.md"), []byte("# Notes\nhello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h.app.openGitPanelFor(nil, repo)
	h.applyUntil("仓库状态加载完成", func() bool {
		tab := h.app.findPanelTabByKind(panelGit)
		return tab != nil && tab.git != nil && !tab.git.loading && tab.git.status.IsRepo && len(tab.git.status.Changes) == 2
	})
	h.settle()

	for _, want := range []string{"main", "改动", "历史", "分支", "2 个文件", "未暂存", "widget.go", "notes.md"} {
		if !h.tester.HasText(want) {
			t.Fatalf("改动视图缺少预期元素 %q，画面=%q", want, h.tester.Texts())
		}
	}

	// 切换树状视图，验证紧凑目录链 pkg/ui 渲染。
	if err := h.tester.Click("切换为树状视图"); err != nil {
		t.Fatalf("点击树状视图切换失败：%v", err)
	}
	h.settle()
	if !h.app.prefs.DiffTreeView || !h.tester.HasText("pkg/ui") {
		t.Fatalf("开启树状视图后应显示紧凑目录 pkg/ui，prefs=%v 画面=%q", h.app.prefs.DiffTreeView, h.tester.Texts())
	}

	// 点击全部展开，确认两个文件的手风琴 Diff 加载完成。
	if err := h.tester.Click("全部展开"); err != nil {
		t.Fatalf("点击全部展开失败：%v", err)
	}
	gitTab := h.app.findPanelTabByKind(panelGit)
	h.applyUntil("全部展开 Diff 加载完", func() bool {
		e1 := gitTab.git.diffCache[gitChangeDiffKey("pkg/ui/widget.go", false)]
		e2 := gitTab.git.diffCache[gitChangeDiffKey("notes.md", false)]
		return e1 != nil && !e1.loading && e1.diffState != nil && e2 != nil && !e2.loading && e2.diffState != nil
	})
	h.settle()

	// 切换到历史视图，验证提交记录展示与点击展开提交文件清单。
	if err := h.tester.Click("历史"); err != nil {
		t.Fatalf("切换到历史视图失败：%v", err)
	}
	h.applyUntil("历史提交加载完", func() bool {
		return gitTab.git.historyLoaded && !gitTab.git.historyLoading && len(gitTab.git.commits) == 1
	})
	h.settle()
	if !h.tester.HasText("chore: initial widget") {
		t.Fatalf("历史视图应渲染提交标题，画面=%q", h.tester.Texts())
	}
	if err := h.tester.Click("chore: initial widget"); err != nil {
		t.Fatalf("点击展开提交记录失败：%v", err)
	}
	h.applyUntil("提交文件清单加载完", func() bool {
		return !gitTab.git.commitFilesLoading && len(gitTab.git.commitFiles) == 1
	})
	h.settle()
	if !h.tester.HasText("widget.go") {
		t.Fatalf("展开提交后应显示变更文件 widget.go，画面=%q", h.tester.Texts())
	}

	// 切换到分支视图，验证本地分支列表与新建分支按钮及深色主题无崩溃渲染。
	if err := h.tester.Click("分支"); err != nil {
		t.Fatalf("切换到分支视图失败：%v", err)
	}
	h.applyUntil("分支列表加载完", func() bool {
		return gitTab.git.branchesLoaded && !gitTab.git.branchesLoading && len(gitTab.git.branches.Local) == 2
	})
	h.settle()
	for _, want := range []string{"本地", "当前", "feature/compare"} {
		if !h.tester.HasText(want) {
			t.Fatalf("分支视图缺少 %q，画面=%q", want, h.tester.Texts())
		}
	}

	// 切换深色主题验证全视图渲染与颜色插值无 panic。
	h.tester.SetDark(true)
	h.app.prefs.Theme = "dark"
	h.settle()
}

func TestGitDiffHeaderStableHeightAndStickyScroll(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("系统未安装 git")
	}
	h := newHarness(t)
	h.app.prefs.PanelWidth = 600
	h.app.prefs.DiffTreeView = false
	h.app.prefs.DiffSplit = true

	repo := t.TempDir()
	mustGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败：%v\n%s", args, err, out)
		}
	}
	mustGit("init", "-b", "main")
	mustGit("config", "user.name", "Plume Test")
	mustGit("config", "user.email", "test@plume.local")

	var oldLines, newLines strings.Builder
	for i := 1; i <= 120; i++ {
		oldLines.WriteString(fmt.Sprintf("func line%03d() int { return %d }\n", i, i))
		if i%6 == 0 {
			newLines.WriteString(fmt.Sprintf("func line%03d() int { return %d }\n", i, i*10))
		} else {
			newLines.WriteString(fmt.Sprintf("func line%03d() int { return %d }\n", i, i))
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "alpha.go"), []byte(oldLines.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "beta.go"), []byte(oldLines.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit("add", "-A")
	mustGit("commit", "-m", "init")

	if err := os.WriteFile(filepath.Join(repo, "alpha.go"), []byte(newLines.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "beta.go"), []byte(newLines.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	h.tester.SetDark(true)
	h.app.prefs.Theme = "dark"
	h.app.openGitPanelFor(nil, repo)
	h.applyUntil("仓库状态加载完成", func() bool {
		tab := h.app.findPanelTabByKind(panelGit)
		return tab != nil && tab.git != nil && !tab.git.loading && tab.git.status.IsRepo && len(tab.git.status.Changes) == 2
	})
	h.settle()

	accAlphaBefore, ok := h.tester.Access("alpha.go")
	if !ok {
		t.Fatalf("收起态未找到 alpha.go 按钮")
	}
	accBetaBefore, ok := h.tester.Access("beta.go")
	if !ok {
		t.Fatalf("收起态未找到 beta.go 按钮")
	}
	if accAlphaBefore.Bounds.H != 32 {
		t.Fatalf("收起态文件头高度应为 32，实际 %.2f", accAlphaBefore.Bounds.H)
	}
	if pitch := accBetaBefore.Bounds.Y - accAlphaBefore.Bounds.Y; pitch != 33 {
		t.Fatalf("收起态相邻文件行距应为 33（32 头部 + 1 底边），实际 %.2f", pitch)
	}

	// 展开 alpha.go，校验文件头高度和位置完全不变。
	if err := h.tester.Click("alpha.go"); err != nil {
		t.Fatalf("点击展开 alpha.go 失败：%v", err)
	}
	gitTab := h.app.findPanelTabByKind(panelGit)
	h.applyUntil("alpha.go Diff 加载完成", func() bool {
		e := gitTab.git.diffCache[gitChangeDiffKey("alpha.go", false)]
		return e != nil && !e.loading && e.diffState != nil
	})
	h.settle()

	accAlphaOpen, ok := h.tester.Access("alpha.go")
	if !ok {
		t.Fatalf("展开态未找到 alpha.go 按钮")
	}
	if accAlphaOpen.Bounds.H != accAlphaBefore.Bounds.H {
		t.Fatalf("展开后文件头高度不应变化：收起=%.2f 展开=%.2f", accAlphaBefore.Bounds.H, accAlphaOpen.Bounds.H)
	}
	if accAlphaOpen.Bounds.Y != accAlphaBefore.Bounds.Y {
		t.Fatalf("未滚动时展开前后文件头 Y 不应跳动：收起=%.2f 展开=%.2f", accAlphaBefore.Bounds.Y, accAlphaOpen.Bounds.Y)
	}
	if gitTab.git.changesScroll.MaxY <= 200 {
		t.Fatalf("长文件展开后外层列表应可滚动，实际 MaxY=%.2f", gitTab.git.changesScroll.MaxY)
	}

	// 向下滚动列表，校验展开的文件头贴顶保持在滚动视口顶部，而不是随内容滚出画面。
	scrollX := accAlphaOpen.Bounds.X + 40
	scrollY := accAlphaOpen.Bounds.Y + 80
	h.tester.Scroll(scrollX, scrollY, 0, 240)
	h.settle()

	accAlphaSticky, ok := h.tester.Access("alpha.go")
	if !ok {
		t.Fatalf("向下滚动后未找到贴顶的 alpha.go 按钮")
	}
	rToolbar, _ := h.tester.Find("2 个文件")
	if gitTab.git.changesScroll.Y < 100 {
		t.Fatalf("滚轮事件未驱动改动列表滚动：scrollY=%.2f", gitTab.git.changesScroll.Y)
	}
	// 贴顶后 alpha.go 应紧贴 DiffToolbar 下沿（滚动视口顶部），不随内容滚出画面。
	if accAlphaSticky.Bounds.Y < rToolbar.Y {
		t.Fatalf("展开文件头应贴顶保留在滚动视口顶部，实际滚出工具栏上方：alpha.Y=%.2f toolbar.Y=%.2f", accAlphaSticky.Bounds.Y, rToolbar.Y)
	}
	if accAlphaSticky.Bounds.Y >= accAlphaOpen.Bounds.Y {
		t.Fatalf("向下滚动超过分区头后，文件头应上移并贴到滚动视口顶部：滚动前Y=%.2f 滚动后Y=%.2f", accAlphaOpen.Bounds.Y, accAlphaSticky.Bounds.Y)
	}
	if accAlphaSticky.Bounds.H != 32 {
		t.Fatalf("贴顶态文件头高度应保持 32，实际 %.2f", accAlphaSticky.Bounds.H)
	}
	stickyTopY := accAlphaSticky.Bounds.Y

	// 再展开 beta.go 并滚到 beta.go 的 Diff 中段，确认 beta.go 顶替贴顶在同一 Top(0) 位置。
	h.app.toggleGitChangeFile(gitTab.git, gitTab.git.status.Changes[1], false)
	h.applyUntil("beta.go Diff 加载完成", func() bool {
		e := gitTab.git.diffCache[gitChangeDiffKey("beta.go", false)]
		return e != nil && !e.loading && e.diffState != nil
	})
	h.settle()
	h.tester.Scroll(scrollX, scrollY, 0, 2900)
	h.settle()

	accBetaSticky, ok := h.tester.Access("beta.go")
	if !ok {
		t.Fatalf("滚到第二文件后未找到贴顶的 beta.go 按钮")
	}
	if accBetaSticky.Bounds.Y != stickyTopY || accBetaSticky.Bounds.H != 32 {
		t.Fatalf("第二展开文件滚动后应以 32px 高度贴顶在 Y=%.2f，实际 %+v", stickyTopY, accBetaSticky.Bounds)
	}

	// 点击贴顶后的文件头应能正常收起。
	if err := h.tester.Click("beta.go"); err != nil {
		t.Fatalf("点击贴顶的 beta.go 失败：%v", err)
	}
	h.settle()
	if gitTab.git.openUnstaged["beta.go"] {
		t.Fatalf("点击贴顶文件头后应收起 beta.go")
	}
}
