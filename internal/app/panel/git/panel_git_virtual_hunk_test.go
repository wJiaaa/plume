// panel_git_virtual_hunk_test.go 验证 Git 面板全展封顶、截断提示、二阶段 LRU 缺页自重载、分支过滤、历史分页及冲突徽章与单 Hunk 补丁操作。
package git

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestGitExpandAllCappedAndTruncatedFooter(t *testing.T) {
	repoRoot := t.TempDir()
	changes := make([]gitutil.FileChange, 0, 30)
	for i := range 30 {
		changes = append(changes, gitutil.FileChange{
			Path:          fmt.Sprintf("pkg/file_%02d.go", i),
			WorkTree:      'M',
			Unstaged:      true,
			UnstagedAdded: 1,
		})
	}
	st := &TabState{
		Cwd:       repoRoot,
		StatusRev: 1,
		Status: gitutil.Status{
			IsRepo:         true,
			Root:           repoRoot,
			Branch:         "main",
			Changes:        changes,
			TruncatedCount: 17,
		},
	}
	st.EnsureMaps()

	a := &state.App{}
	host := &Host{}
	host.setTabState(91, st)
	v := newView(a, host)

	v.toggleAllGitChanges(st, nil, changes)
	if len(st.OpenUnstaged) != maxExpandAllGitFiles {
		t.Fatalf("全展应封顶为 %d 个文件：got=%d", maxExpandAllGitFiles, len(st.OpenUnstaged))
	}
	toasts := a.PendingToasts
	if len(toasts) == 0 || !strings.Contains(toasts[len(toasts)-1].Title, fmt.Sprintf("%d", maxExpandAllGitFiles)) {
		t.Fatalf("全展封顶应弹出提示：toasts=%+v", toasts)
	}

	// 再次点击全展按钮应收起全部展开项。
	v.toggleAllGitChanges(st, nil, changes)
	if len(st.OpenUnstaged) != 0 {
		t.Fatalf("二次切换全展应收起全部文件：got=%d", len(st.OpenUnstaged))
	}

	// 截断提示行应在平铺改动与分支对比尾部渲染。
	st.Status.Changes = changes[:2]
	st.StatusRev++
	ref := statewf.PanelTabRef{ID: 91, Kind: string(statewf.PanelGit)}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildGitPane(a, host, ref)
	}, 720, 560, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	wantTrunc := locales.In("zh-Hans").GitDiffFilesTruncated(17, gitutil.MaxDiffFilesLimit)
	if !tt.HasText(wantTrunc) {
		t.Fatalf("改动列表超 500 截断时应渲染底部提示 %q：texts=%v", wantTrunc, tt.Texts())
	}
	assertReactiveClean(t, tt)
}

func TestGitDiffCacheTwoTierLRUEvictionAndAutoReload(t *testing.T) {
	repoRoot := t.TempDir()
	st := &TabState{
		Cwd:       repoRoot,
		StatusRev: 1,
		Status: gitutil.Status{
			IsRepo: true,
			Root:   repoRoot,
			Branch: "main",
			Changes: []gitutil.FileChange{
				{Path: "evicted.go", WorkTree: 'M', Unstaged: true, UnstagedAdded: 1},
			},
		},
	}
	st.EnsureMaps()

	// 1. 二阶段 LRU：当全部为展开项但无已挂载 DiffView 时，超过 64 条上限应淘汰最旧未挂载展开项，同时保护已挂载视图。
	mountedKey := GitChangeDiffKey("mounted.go", false)
	st.OpenUnstaged["mounted.go"] = true
	mountedEntry := &DiffEntry{
		Gen:          1,
		DiffDoc:      statewf.NewDiffDocument("mounted.go", "a\n", "b\n"),
		mountedDiffs: []*editor.DiffState{{}},
	}
	st.DiffCache[mountedKey] = mountedEntry
	st.touchDiffEntry(mountedEntry)

	oldestOpenKey := GitChangeDiffKey("open_000.go", false)
	for i := range maxDiffCacheEntries + 4 {
		p := fmt.Sprintf("open_%03d.go", i)
		st.OpenUnstaged[p] = true
		e := &DiffEntry{
			Gen:     1,
			DiffDoc: statewf.NewDiffDocument(p, "old\n", "new\n"),
		}
		st.DiffCache[GitChangeDiffKey(p, false)] = e
		st.touchDiffEntry(e)
	}
	st.evictDiffCache("")
	if len(st.DiffCache) > maxDiffCacheEntries {
		t.Fatalf("二阶段 LRU 应将总条目数压回 %d 以内：got=%d", maxDiffCacheEntries, len(st.DiffCache))
	}
	if st.DiffCache[oldestOpenKey] != nil {
		t.Fatal("最旧的未挂载展开项应被二阶段 LRU 淘汰")
	}
	if st.DiffCache[mountedKey] == nil {
		t.Fatal("当前正在屏幕挂载的 DiffEntry 不得被二阶段 LRU 淘汰")
	}

	// 2. 缺页自动重载：已展开文件的 DiffCache 条目为空时，挂载渲染必须经 c.Post 触发按需重载而非永久停在加载态。
	clear(st.OpenUnstaged)
	st.clearDiffCache()
	st.EnsureMaps()
	st.OpenUnstaged["evicted.go"] = true

	var reloaded atomic.Int32
	a := &state.App{}
	host := &Host{}
	v := newView(a, host)
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		v.buildGitDiffFileItem(gitDiffFileItemSpec{
			tabID:      92,
			st:         st,
			rowKey:     "evicted-row",
			diffKey:    GitChangeDiffKey("evicted.go", false),
			path:       "evicted.go",
			readItem:   func() gitutil.DiffItem { return gitutil.DiffItem{Key: "u:evicted.go", Path: "evicted.go", Status: 'M'} },
			openFn:     func() bool { return st.OpenUnstaged["evicted.go"] },
			canSplitFn: func() bool { return false },
			onEnsureLoad: func() {
				reloaded.Add(1)
				doc, fit := buildGitDiffDoc("evicted.go", gitutil.FileDiffDetail{OldText: "a\n", NewText: "b\n"}, 1, 1, true)
				st.DiffCache[GitChangeDiffKey("evicted.go", false)] = &DiffEntry{DiffDoc: doc, Fit: fit, Gen: 1}
				a.PanelSignals().BumpGit()
			},
		})
	}, 640, 400, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	if reloaded.Load() != 1 {
		t.Fatalf("DiffCache 缺页挂载后应自动触发一次按需重载：got=%d", reloaded.Load())
	}
	if e := st.DiffCache[GitChangeDiffKey("evicted.go", false)]; e == nil || e.DiffDoc == nil {
		t.Fatalf("自动重载后 DiffCache 应恢复可用 DiffDoc：entry=%+v", e)
	}
	assertReactiveClean(t, tt)
}

func TestGitBranchFilterAndHistoryPagination(t *testing.T) {
	// 1. 分支虚拟列表本地/远端过滤框与空匹配提示。
	repoRoot := t.TempDir()
	st := &TabState{
		Cwd:            repoRoot,
		View:           ViewBranches,
		BranchesLoaded: true,
		Status:         gitutil.Status{IsRepo: true, Root: repoRoot, Branch: "main"},
		Branches: gitutil.BranchList{
			Current: "main",
			Local:   []string{"main", "feat/search"},
			Remote:  []string{"origin/release-2"},
		},
	}
	st.EnsureMaps()
	a := &state.App{}
	host := &Host{}
	host.setTabState(93, st)
	ref := statewf.PanelTabRef{ID: 93, Kind: string(statewf.PanelGit)}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildGitPane(a, host, ref)
	}, 680, 520, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	st.BranchFilter = "release"
	a.PanelSignals().BumpGit()
	tt.Frame()
	if !tt.HasText("origin/release-2") || tt.HasText("feat/search") {
		t.Fatalf("分支过滤应仅保留匹配项 origin/release-2：texts=%v", tt.Texts())
	}
	if !tt.HasText("0") {
		t.Fatalf("过滤无匹配本地分支时本地分组头计数应同步显示为 0：texts=%v", tt.Texts())
	}

	st.BranchFilter = "nonexistent-xyz"
	a.PanelSignals().BumpGit()
	tt.Frame()
	if !tt.HasText(locales.In("zh-Hans").GitBranchesFilterEmpty()) {
		t.Fatalf("无匹配分支时应显示空匹配提示：texts=%v", tt.Texts())
	}
	assertReactiveClean(t, tt)

	// 2. 历史列表按 80 条分页增量加载（使用 git fast-import 快速构造 95 个提交）。
	histRepo := t.TempDir()
	runGitInDir(t, histRepo, "init", "-b", "main")
	var stream strings.Builder
	for i := 1; i <= 95; i++ {
		msg := fmt.Sprintf("commit #%03d\n", i)
		body := fmt.Sprintf("line %d\n", i)
		fmt.Fprintf(&stream, "commit refs/heads/main\nmark :%d\ncommitter Tester <test@example.com> %d +0000\ndata %d\n%s",
			i, 1700000000+i, len(msg), msg)
		if i > 1 {
			fmt.Fprintf(&stream, "from :%d\n", i-1)
		}
		fmt.Fprintf(&stream, "M 100644 inline log.txt\ndata %d\n%s\n", len(body), body)
	}
	fi := exec.Command("git", "fast-import", "--quiet")
	fi.Dir = histRepo
	fi.Stdin = strings.NewReader(stream.String())
	if out, err := fi.CombinedOutput(); err != nil {
		t.Fatalf("git fast-import 失败：%v\n%s", err, out)
	}

	uiQueue := make(chan func(), 32)
	rt := &state.Runtime{}
	rt.BindDispatch(func(fn func()) { uiQueue <- fn })
	aHist := &state.App{RT: rt}
	vHist := newView(aHist, &Host{})
	stHist := &TabState{
		Cwd:    histRepo,
		View:   ViewHistory,
		Status: gitutil.Status{IsRepo: true, Root: histRepo, Branch: "main"},
	}
	stHist.EnsureMaps()

	vHist.loadGitHistory(stHist, true)
	drainUntil(t, uiQueue, func() bool { return stHist.HistoryLoaded && !stHist.HistoryLoading })
	if len(stHist.Commits) != gitHistoryPageSize || !stHist.HistoryHasMore {
		t.Fatalf("首屏历史应加载 %d 条且 HistoryHasMore=true：got len=%d hasMore=%v",
			gitHistoryPageSize, len(stHist.Commits), stHist.HistoryHasMore)
	}

	vHist.loadMoreGitHistory(stHist)
	drainUntil(t, uiQueue, func() bool { return !stHist.HistoryLoadingMore && len(stHist.Commits) == 95 })
	if len(stHist.Commits) != 95 || stHist.HistoryHasMore {
		t.Fatalf("加载下一页后应补齐全部 95 条且 HistoryHasMore=false：got len=%d hasMore=%v",
			len(stHist.Commits), stHist.HistoryHasMore)
	}
}

func TestGitHistoryRefreshUpdatesRefsAndGraphWithoutRowRebuild(t *testing.T) {
	repoRoot := t.TempDir()
	st := &TabState{
		Cwd:            repoRoot,
		View:           ViewHistory,
		HistoryLoaded:  true,
		HistoryHasMore: true,
		CommitsRev:     1,
		Status:         gitutil.Status{IsRepo: true, Root: repoRoot, Branch: "main"},
		Commits: []gitutil.CommitEntry{
			{
				SHA:      "1111111111111111111111111111111111111111",
				ShortSHA: "1111111",
				Subject:  "commit C1",
				Author:   "Tester",
				Refs:     []string{"HEAD -> main", "old-branch"},
			},
		},
	}
	st.EnsureMaps()
	st.ExpandedCommit = st.Commits[0].SHA
	st.CommitFiles = []gitutil.RefFileChange{{Path: "app.go", Status: 'M', Added: 1}}

	a := &state.App{}
	host := &Host{}
	host.setTabState(95, st)
	ref := statewf.PanelTabRef{ID: 95, Kind: string(statewf.PanelGit)}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildGitPane(a, host, ref)
	}, 680, 520, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// HistoryHasMore=true 但未在途加载（例如加载失败后）时，不应常驻「正在加载更多提交…」。
	if tt.HasText(locales.In("zh-Hans").GitHistoryLoadingMore()) {
		t.Fatalf("未处于 HistoryLoadingMore 时不应渲染加载更多提示：texts=%v", tt.Texts())
	}

	findButton := func(name string) (ui.AccessInfo, bool) {
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == name {
				return info, true
			}
		}
		return ui.AccessInfo{}, false
	}

	c1Before, ok := findButton("commit C1")
	if !ok || c1Before.ID == 0 {
		t.Fatalf("未找到已挂载提交行按钮 commit C1：ok=%v info=%+v", ok, c1Before)
	}
	fileBefore, ok := findButton("app.go")
	if !ok || fileBefore.ID == 0 {
		t.Fatalf("未找到展开提交文件行按钮 app.go：ok=%v info=%+v", ok, fileBefore)
	}
	if !tt.HasText("HEAD -> main") || !tt.HasText("old-branch") {
		t.Fatalf("初始挂载应显示 C1 的 Refs 徽章：texts=%v", tt.Texts())
	}

	// 模拟新建合并提交 C0（双父提交产生第 2 条分支轨道）并刷新历史，C1 移除 HEAD -> main 与 old-branch，改为新标签 v1.0。
	st.Commits = []gitutil.CommitEntry{
		{
			SHA:      "0000000000000000000000000000000000000000",
			ShortSHA: "0000000",
			Subject:  "merge C0",
			Author:   "Tester",
			Parents:  []string{"1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"},
			Refs:     []string{"HEAD -> main"},
		},
		{
			SHA:      "1111111111111111111111111111111111111111",
			ShortSHA: "1111111",
			Subject:  "commit C1",
			Author:   "Tester",
			Refs:     []string{"tag: v1.0"},
		},
		{
			SHA:      "2222222222222222222222222222222222222222",
			ShortSHA: "2222222",
			Subject:  "branch C2",
			Author:   "Tester",
		},
	}
	st.CommitsRev++
	a.PanelSignals().BumpGit()
	tt.Frame()

	c1After, ok := findButton("commit C1")
	if !ok || c1After.ID != c1Before.ID {
		t.Fatalf("刷新提交历史后既有提交行 C1 不应重建实例：before=%d after=%d ok=%v", c1Before.ID, c1After.ID, ok)
	}
	fileAfter, ok := findButton("app.go")
	if !ok || fileAfter.ID != fileBefore.ID {
		t.Fatalf("刷新提交历史后已展开文件行 app.go 不应重建实例：before=%d after=%d ok=%v", fileBefore.ID, fileAfter.ID, ok)
	}
	if c1After.Bounds.X-c1Before.Bounds.X < GitGraphLaneWidth-0.5 {
		t.Fatalf("新增并行分支轨道后 C1 图谱宽度应增大 1 轨并推动提交行右移：beforeX=%v afterX=%v", c1Before.Bounds.X, c1After.Bounds.X)
	}
	if fileAfter.Bounds.X-fileBefore.Bounds.X < GitGraphLaneWidth-0.5 {
		t.Fatalf("新增并行分支轨道后展开文件行 tgBox 图谱宽度应同步增大 1 轨：beforeX=%v afterX=%v", fileBefore.Bounds.X, fileAfter.Bounds.X)
	}
	if tt.HasText("old-branch") || !tt.HasText("tag: v1.0") {
		t.Fatalf("C1 的 Refs 徽章应原地更新（移除 old-branch、显示 tag: v1.0）：texts=%v", tt.Texts())
	}
	headCount := 0
	for _, txt := range tt.Texts() {
		if txt == "HEAD -> main" {
			headCount++
		}
	}
	if headCount != 1 {
		t.Fatalf("HEAD -> main 徽章应仅在新提交 C0 出现 1 次，不得残留在旧行 C1：count=%d texts=%v", headCount, tt.Texts())
	}
	assertReactiveClean(t, tt)
}

func TestGitConflictBadgeAndHunkStageUnstageDiscard(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	runGitInDir(t, repo, "init", "-b", "main")

	// 构造两个相距足够远（>10 行上下文）的独立 Hunk，验证单块暂存/取消暂存/丢弃精确不串扰。
	var baseLines []string
	for i := 1; i <= 30; i++ {
		baseLines = append(baseLines, fmt.Sprintf("line-%02d", i))
	}
	baseText := strings.Join(baseLines, "\n") + "\n"
	modLines := append([]string(nil), baseLines...)
	modLines[1] = "line-02-hunk1"
	modLines[27] = "line-28-hunk2"
	modText := strings.Join(modLines, "\n") + "\n"

	filePath := filepath.Join(repo, "multi.txt")
	if err := os.WriteFile(filePath, []byte(baseText), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitInDir(t, repo, "add", "multi.txt")
	runGitInDir(t, repo, "commit", "-m", "init multi")
	if err := os.WriteFile(filePath, []byte(modText), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. 验证 HunkActions 仅在改动视图 'M' 启用，且与 LineSelection 评论完全解耦；冲突 '!' 与历史 'c:' 均禁用。
	doc, _ := buildGitDiffDoc("multi.txt", gitutil.FileDiffDetail{OldText: baseText, NewText: modText}, 2, 2, true)
	entry := &DiffEntry{DiffDoc: doc, Fit: true}
	st := &TabState{
		Cwd: repo,
		Status: gitutil.Status{
			IsRepo: true,
			Root:   repo,
			Branch: "main",
			Changes: []gitutil.FileChange{
				{Path: "conflict.txt", Index: 'U', WorkTree: 'U', Conflict: true, Unstaged: true},
			},
		},
	}
	st.EnsureMaps()
	a := &state.App{}
	host := &Host{}
	v := newView(a, host)

	dsMod := &editor.DiffState{Old: doc.Old, New: doc.New}
	v.wireGitDiffComments(94, st, gitutil.DiffItem{Key: "u:multi.txt", Path: "multi.txt"}, entry, dsMod)
	v.wireGitDiffHunkActions(94, st, "u:multi.txt", "multi.txt", 'M', entry, dsMod, true)
	if !dsMod.HunkActions || dsMod.RenderHunkActions == nil || !dsMod.LineSelection || dsMod.OnLineSelection == nil {
		t.Fatalf("已跟踪修改文件应同时启用 HunkActions 与 LineSelection：hunk=%v sel=%v", dsMod.HunkActions, dsMod.LineSelection)
	}

	dsConflict := &editor.DiffState{Old: doc.Old, New: doc.New}
	v.wireGitDiffHunkActions(94, st, "u:conflict.txt", "conflict.txt", '!', entry, dsConflict, true)
	if dsConflict.HunkActions || dsConflict.RenderHunkActions != nil {
		t.Fatal("冲突文件不得启用 HunkActions")
	}
	dsHist := &editor.DiffState{Old: doc.Old, New: doc.New}
	v.wireGitDiffHunkActions(94, st, "c:abc:multi.txt", "multi.txt", 'M', entry, dsHist, false)
	if dsHist.HunkActions || dsHist.RenderHunkActions != nil {
		t.Fatal("只读历史视图不得启用 HunkActions")
	}

	// 验证冲突文件在 UI 渲染独立 '!' 徽章而非 'M'。
	host.setTabState(94, st)
	ref := statewf.PanelTabRef{ID: 94, Kind: string(statewf.PanelGit)}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildGitPane(a, host, ref)
	}, 640, 400, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText("!") {
		t.Fatalf("未合并冲突文件应显示 '!' 冲突徽章：texts=%v", tt.Texts())
	}
	assertReactiveClean(t, tt)

	// 2. 真实仓库执行单 Hunk 暂存（仅 Hunk 1 进入暂存区，Hunk 2 保留在工作区）。
	hunk1 := editor.DiffHunk{OldStart: 1, OldEnd: 2, NewStart: 1, NewEnd: 2}
	hunk2 := editor.DiffHunk{OldStart: 27, OldEnd: 28, NewStart: 27, NewEnd: 28}

	stagePatch := buildSingleHunkPatch("multi.txt", doc.Old, doc.New, hunk1, false)
	if err := gitutil.ApplyPatch(ctx, repo, stagePatch, true, false); err != nil {
		t.Fatalf("单 Hunk 暂存失败：%v\npatch:\n%s", err, stagePatch)
	}
	stagedDiff := runGitInDir(t, repo, "diff", "--cached")
	unstagedDiff := runGitInDir(t, repo, "diff")
	if !strings.Contains(stagedDiff, "line-02-hunk1") || strings.Contains(stagedDiff, "line-28-hunk2") {
		t.Fatalf("暂存区应仅包含 Hunk 1：\n%s", stagedDiff)
	}
	if !strings.Contains(unstagedDiff, "line-28-hunk2") || strings.Contains(unstagedDiff, "line-02-hunk1") {
		t.Fatalf("工作区应仅剩 Hunk 2 未暂存：\n%s", unstagedDiff)
	}

	// 3. 单 Hunk 取消暂存（撤销 Hunk 1 暂存，保留工作区双块修改）。
	stagedDoc, _ := buildGitDiffDoc("multi.txt", gitutil.FileDiffDetail{
		OldText: baseText,
		NewText: runGitInDir(t, repo, "show", ":multi.txt") + "\n",
	}, 1, 1, true)
	unstagePatch := buildSingleHunkPatch("multi.txt", stagedDoc.Old, stagedDoc.New, hunk1, true)
	if err := gitutil.ApplyPatch(ctx, repo, unstagePatch, true, true); err != nil {
		t.Fatalf("单 Hunk 取消暂存失败：%v\npatch:\n%s", err, unstagePatch)
	}
	if afterUnstage := runGitInDir(t, repo, "diff", "--cached"); afterUnstage != "" {
		t.Fatalf("取消暂存 Hunk 1 后暂存区应为空：\n%s", afterUnstage)
	}

	// 4. 单 Hunk 丢弃（仅撤销工作区 Hunk 2，保留 Hunk 1）。
	discardPatch := buildSingleHunkPatch("multi.txt", doc.Old, doc.New, hunk2, true)
	if err := gitutil.ApplyPatch(ctx, repo, discardPatch, false, true); err != nil {
		t.Fatalf("单 Hunk 丢弃失败：%v\npatch:\n%s", err, discardPatch)
	}
	gotContent, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotContent), "line-02-hunk1") || strings.Contains(string(gotContent), "line-28-hunk2") || !strings.Contains(string(gotContent), "line-28\n") {
		t.Fatalf("丢弃 Hunk 2 后应保留 Hunk 1 并恢复第 28 行：\n%s", string(gotContent))
	}
}
