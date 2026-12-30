// panel_git_changes_cache_test.go 回归验证 Git 改动视图派生缓存内聚于 TabState、复用与失效条件及 Leaf.Dispose 清理。
package git

import (
	"fmt"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/theme"
)

func TestGitChangesCacheReuseInvalidateAndDispose(t *testing.T) {
	stA := &TabState{
		Cwd:       "/repo-a",
		StatusRev: 2,
		Status: gitutil.Status{
			IsRepo: true,
			Root:   "/repo-a",
			Changes: []gitutil.FileChange{
				{Path: "pkg/a.go", Index: 'M', Staged: true, StagedAdded: 3, StagedRemoved: 1},
				{Path: "pkg/b.go", WorkTree: 'M', Unstaged: true, UnstagedAdded: 5, UnstagedRemoved: 2},
			},
		},
	}
	stB := &TabState{
		Cwd:       "/repo-a",
		StatusRev: 2,
		Status:    stA.Status,
	}
	h := &Host{}
	h.setTabState(11, stA)
	h.setTabState(12, stB)
	a := &state.App{}
	v := newView(a, h)

	// 1. 首次计算落入 stA.changesCache，同 StatusRev + 同 Cwd 下再次读取直接复用不重算。
	c1, _, _ := v.ensureGitChangesCache(stA)
	if c1 != &stA.changesCache {
		t.Fatal("期望缓存直接内聚保存在 TabState.changesCache 中")
	}
	if len(c1.stagedItems) != 1 || c1.stagedAdded != 3 || c1.stagedRemoved != 1 {
		t.Fatalf("staged 缓存统计异常：%+v", c1)
	}
	if len(c1.unstagedItems) != 1 || c1.unstagedAdded != 5 || c1.unstagedRemoved != 2 {
		t.Fatalf("unstaged 缓存统计异常：%+v", c1)
	}
	c1.stagedTree = gitutil.BuildCompactTree(c1.stagedItems)
	c1.unstagedTree = gitutil.BuildCompactTree(c1.unstagedItems)
	prevStagedItemPtr := &c1.stagedItems[0]
	prevUnstagedItemPtr := &c1.unstagedItems[0]
	prevStagedTree := c1.stagedTree
	prevUnstagedTree := c1.unstagedTree

	c2, _, _ := v.ensureGitChangesCache(stA)
	if c2 != c1 || &c2.stagedItems[0] != prevStagedItemPtr || &c2.unstagedItems[0] != prevUnstagedItemPtr {
		t.Fatal("同 StatusRev 与同 Cwd 下应复用已派生缓存切片，不应重算")
	}
	if c2.stagedTree != prevStagedTree || c2.unstagedTree != prevUnstagedTree {
		t.Fatal("同 StatusRev 与同 Cwd 下应保留已构建目录树缓存")
	}

	// 2. 仅 Cwd 变化时（即便 StatusRev 与文件数不变）必须失效重建并清空目录树。
	stA.Cwd = "/repo-b"
	c3, _, _ := v.ensureGitChangesCache(stA)
	if c3.cwd != "/repo-b" || c3.stagedTree != nil || c3.unstagedTree != nil {
		t.Fatalf("Cwd 变更后应重建缓存并清空目录树：cwd=%q stagedTree=%v unstagedTree=%v", c3.cwd, c3.stagedTree, c3.unstagedTree)
	}
	if &c3.stagedItems[0] == prevStagedItemPtr {
		t.Fatal("Cwd 变更后应重新派生 stagedItems")
	}

	// 3. 仅 StatusRev 变化时必须失效重建并清空目录树。
	c3.stagedTree = gitutil.BuildCompactTree(c3.stagedItems)
	c3.unstagedTree = gitutil.BuildCompactTree(c3.unstagedItems)
	stA.StatusRev = 3
	c4, _, _ := v.ensureGitChangesCache(stA)
	if c4.rev != 3 || c4.stagedTree != nil || c4.unstagedTree != nil {
		t.Fatalf("StatusRev 变更后应重建缓存并清空目录树：rev=%d stagedTree=%v unstagedTree=%v", c4.rev, c4.stagedTree, c4.unstagedTree)
	}

	// 4. Leaf.Dispose 精确清空目标 tabID 并重置其 changesCache，不影响其它 tab。
	v.ensureGitChangesCache(stB)
	leaf := NewLeaf(a, h)
	leaf.Dispose(999)
	leaf.Dispose(11)
	if h.tabState(11) != nil {
		t.Fatal("Dispose(11) 后 Host 不应残留 tabID=11")
	}
	if len(stA.changesCache.stagedItems) != 0 || len(stA.changesCache.unstagedItems) != 0 {
		t.Fatal("Dispose(11) 应同步重置原 TabState.changesCache")
	}
	if h.tabState(12) == nil || len(stB.changesCache.stagedItems) != 1 {
		t.Fatal("Dispose(11) 不应误删其它 tab 的状态与缓存")
	}
}

func TestGitChangesCacheNilStateSafe(t *testing.T) {
	v := newView(&state.App{}, &Host{})
	cache, staged, unstaged := v.ensureGitChangesCache(nil)
	if cache == nil || len(staged) != 0 || len(unstaged) != 0 {
		t.Fatalf("nil TabState 下应安全返回空临时缓存，got=%+v", cache)
	}
}

func TestGitChangesTreeViewUsesTabCacheAndDisposesCleanly(t *testing.T) {
	repoRoot := t.TempDir()
	st := &TabState{
		Cwd:       repoRoot,
		StatusRev: 4,
		Status: gitutil.Status{
			IsRepo: true,
			Root:   repoRoot,
			Branch: "main",
			Changes: []gitutil.FileChange{
				{Path: "dir/staged.go", Index: 'A', Staged: true, StagedAdded: 4},
				{Path: "dir/unstaged.go", WorkTree: 'M', Unstaged: true, UnstagedAdded: 2, UnstagedRemoved: 1},
			},
		},
	}
	st.EnsureMaps()
	a := &state.App{Prefs: prefs.NewStore(prefs.Preferences{DiffTreeView: true})}
	h := &Host{
		Deps: Deps{
			PlumeEditorTheme: func(_ theme.Palette, bg s.Color) *editor.Theme { return &editor.Theme{Background: bg} },
		},
	}
	h.setTabState(27, st)
	ref := statewf.PanelTabRef{ID: 27, Kind: string(statewf.PanelGit)}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildGitPane(a, h, ref)
	}, 720, 560, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()
	assertReactiveClean(t, tt)

	if st.changesCache.stagedTree == nil || st.changesCache.unstagedTree == nil {
		t.Fatalf("树形视图渲染后应在 TabState.changesCache 中缓存两棵目录树，got=%+v", st.changesCache)
	}
	NewLeaf(a, h).Dispose(27)
	if h.tabState(27) != nil || st.changesCache.stagedTree != nil || st.changesCache.unstagedTree != nil {
		t.Fatal("Dispose(27) 后应清空 TabState 及目录树缓存")
	}
}

func TestGitGraphCachePerTabReuseInvalidateAndDispose(t *testing.T) {
	commits := []gitutil.CommitEntry{
		{SHA: "aaaa1111", ShortSHA: "aaaa111", Subject: "feat: head", Parents: []string{"bbbb2222"}},
		{SHA: "bbbb2222", ShortSHA: "bbbb222", Subject: "chore: root"},
	}
	stA := &TabState{
		Cwd:           "/repo-graph",
		View:          ViewHistory,
		HistoryLoaded: true,
		CommitsRev:    1,
		Commits:       commits,
	}
	stB := &TabState{
		Cwd:           "/repo-graph",
		View:          ViewHistory,
		HistoryLoaded: true,
		CommitsRev:    1,
		Commits:       commits,
	}
	h := &Host{}
	h.setTabState(41, stA)
	h.setTabState(42, stB)
	a := &state.App{}
	v := newView(a, h)

	// 1. 首次构建写入 stA.changesCache.graph* 槽位，同版本复读直接命中同一底层切片。
	rows1, widths1 := v.ensureGitGraphCache(stA)
	if len(rows1) != 2 || len(widths1) != 2 {
		t.Fatalf("期望生成 2 行提交图布局，got rows=%d widths=%d", len(rows1), len(widths1))
	}
	if stA.changesCache.graphRev != 1 || stA.changesCache.graphCount != 2 || stA.changesCache.graphHeadSHA != "aaaa1111" {
		t.Fatalf("TabState.changesCache graph 元数据异常：%+v", stA.changesCache)
	}
	prevRowPtr := &rows1[0]
	prevWidthPtr := &widths1[0]

	rows2, widths2 := v.ensureGitGraphCache(stA)
	if &rows2[0] != prevRowPtr || &widths2[0] != prevWidthPtr {
		t.Fatal("CommitsRev/数量/headSHA 未变时应直接复用已缓存提交图切片")
	}

	// 2. headSHA 变化或 CommitsRev 递增时触发失效重算。
	stA.Commits = []gitutil.CommitEntry{
		{SHA: "cccc3333", ShortSHA: "cccc333", Subject: "fix: new head", Parents: []string{"aaaa1111"}},
		{SHA: "aaaa1111", ShortSHA: "aaaa111", Subject: "feat: head"},
	}
	rows3, _ := v.ensureGitGraphCache(stA)
	if &rows3[0] == prevRowPtr || stA.changesCache.graphHeadSHA != "cccc3333" {
		t.Fatal("headSHA 变化后应重建提交图缓存")
	}

	prevRow3Ptr := &rows3[0]
	stA.CommitsRev = 2
	rows4, _ := v.ensureGitGraphCache(stA)
	if &rows4[0] == prevRow3Ptr || stA.changesCache.graphRev != 2 {
		t.Fatal("CommitsRev 递增后应重建提交图缓存")
	}

	// 3. Dispose 同步释放目标 tab 的提交图缓存且不影响其它 tab。
	v.ensureGitGraphCache(stB)
	NewLeaf(a, h).Dispose(41)
	if h.tabState(41) != nil || len(stA.changesCache.graphRows) != 0 {
		t.Fatal("Dispose(41) 应释放提交图与改动联合缓存")
	}
	if stBLoaded := h.tabState(42); stBLoaded == nil || len(stBLoaded.changesCache.graphRows) != 2 {
		t.Fatalf("Dispose(41) 不应影响 tabID=42 的提交图缓存：%+v", stBLoaded)
	}
}

func TestGitDiffCacheLRUEvictionProtectsOpenAndLoading(t *testing.T) {
	st := &TabState{
		ExpandedCommit: "deadbeef",
		CompareBase:    "main",
		CompareHead:    "feat",
	}
	st.EnsureMaps()
	st.OpenStaged["staged_open.go"] = true
	st.OpenUnstaged["unstaged_open.go"] = true
	st.CommitOpenFiles["hist_open.go"] = true
	st.CompareOpenFiles["cmp_open.go"] = true

	put := func(key string, textSize int, loading bool) *DiffEntry {
		e := &DiffEntry{
			Loading: loading,
			OldText: strings.Repeat("a", textSize),
			NewText: strings.Repeat("b", textSize),
			Gen:     1,
		}
		if textSize > 0 {
			e.DiffDoc = &statewf.DiffDocument{}
		}
		st.DiffCache[key] = e
		st.touchDiffEntry(e)
		return e
	}

	// 1. 条目数超限时只淘汰最久未使用的非展开非加载项，保留全部展开与加载中条目。
	protectedKeys := []string{
		"s:staged_open.go",
		"u:unstaged_open.go",
		"c:deadbeef:hist_open.go",
		"r:main..feat:cmp_open.go",
		"u:loading_item.go",
	}
	put(protectedKeys[0], 16, false)
	put(protectedKeys[1], 16, false)
	put(protectedKeys[2], 16, false)
	put(protectedKeys[3], 16, false)
	put(protectedKeys[4], 16, true)

	oldestEvictable := put("u:oldest.go", 32, false)
	for i := range maxDiffCacheEntries + 5 {
		put(fmt.Sprintf("u:closed_%03d.go", i), 16, false)
	}
	st.evictDiffCache("")

	if len(st.DiffCache) > maxDiffCacheEntries {
		t.Fatalf("条目数超限后应回落至上限以内：got=%d max=%d", len(st.DiffCache), maxDiffCacheEntries)
	}
	if _, stillThere := st.DiffCache["u:oldest.go"]; stillThere {
		t.Fatal("最久未使用的非展开条目应被淘汰")
	}
	if oldestEvictable.DiffDoc != nil || oldestEvictable.OldText != "" || oldestEvictable.NewText != "" || oldestEvictable.Gen != 2 {
		t.Fatalf("被淘汰条目应释放指针与文本并递增世代号：%+v", oldestEvictable)
	}
	for _, k := range protectedKeys {
		if st.DiffCache[k] == nil {
			t.Fatalf("受保护条目 %q 不得被淘汰", k)
		}
	}

	// 2. 字节预算超限时（条目数未超限）仍应淘汰最旧的大条目。
	bigOld := put("u:big_old.go", 3<<20, false) // Old+New*2 = 12 MiB
	put("u:big_new.go", 3<<20, false)           // 再加 12 MiB -> 24 MiB > 16 MiB
	st.evictDiffCache("u:big_new.go")
	if _, exists := st.DiffCache["u:big_old.go"]; exists || bigOld.DiffDoc != nil {
		t.Fatal("超出字节预算时应淘汰旧的大条目并释放 DiffDoc")
	}
	if st.DiffCache["u:big_new.go"] == nil {
		t.Fatal("当前 keepKey 对应的大条目应保留")
	}
}

func TestGitDiffSyncKeyIsolationAndThemeQuantization(t *testing.T) {
	repoRoot := t.TempDir()
	DiffCommentStore().Clear(repoRoot)
	defer DiffCommentStore().Clear(repoRoot)

	docA, fitA := buildGitDiffDoc("a.go", gitutil.FileDiffDetail{OldText: "a1\n", NewText: "a2\n"})
	docB, fitB := buildGitDiffDoc("b.go", gitutil.FileDiffDetail{OldText: "b1\n", NewText: "b2\n"})
	st := &TabState{
		Cwd:       repoRoot,
		StatusRev: 1,
		Status: gitutil.Status{
			IsRepo: true,
			Root:   repoRoot,
			Branch: "main",
			Changes: []gitutil.FileChange{
				{Path: "a.go", WorkTree: 'M', Unstaged: true},
				{Path: "b.go", WorkTree: 'M', Unstaged: true},
			},
		},
	}
	st.EnsureMaps()
	st.OpenUnstaged["a.go"] = true
	st.OpenUnstaged["b.go"] = true
	st.DiffCache[GitChangeDiffKey("a.go", false)] = &DiffEntry{OldText: "a1\n", NewText: "a2\n", DiffDoc: docA, Fit: fitA}
	st.DiffCache[GitChangeDiffKey("b.go", false)] = &DiffEntry{OldText: "b1\n", NewText: "b2\n", DiffDoc: docB, Fit: fitB}

	themeCalls := 0
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			PlumeEditorTheme: func(_ theme.Palette, bg s.Color) *editor.Theme {
				themeCalls++
				return &editor.Theme{Background: bg}
			},
		},
	}
	h.setTabState(51, st)
	ref := statewf.PanelTabRef{ID: 51, Kind: string(statewf.PanelGit)}
	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	darkPal := theme.Compute(true, theme.AccentBlue, 0.5)
	palSig := ui.NewSignal(lightPal)

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildGitPane(a, h, ref)
	}, 720, 560, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. 无关 GitRev 刷新不得唤醒已展开的 DiffView 重跑 applyDS/Relayout。
	callsAfterMount := themeCalls
	for range 5 {
		a.PanelSignals().BumpGit()
		tt.Frame()
	}
	if themeCalls != callsAfterMount {
		t.Fatalf("无关 GitRev 刷新不应触发 DiffView 重排：before=%d after=%d", callsAfterMount, themeCalls)
	}

	// 2. 仅给 a.go 新增评论后，只有 a.go 同步（+1），兄弟文件 b.go 零开销。
	DiffCommentStore().Add(repoRoot, diffstream.DiffComment{
		Path:      scopedDiffCommentPath(GitChangeDiffKey("a.go", false), "a.go"),
		Side:      diffstream.CommentSideNew,
		StartLine: 1,
		EndLine:   1,
		Body:      "只应唤醒 a.go",
	})
	a.PanelSignals().BumpGit()
	tt.Frame()
	if themeCalls != callsAfterMount+1 {
		t.Fatalf("单文件评论变更应只同步目标文件 1 次：want=%d got=%d", callsAfterMount+1, themeCalls)
	}

	// 3. 主题过渡动画期间同一量化档多帧插值不得反复触发 DiffView 重排，动画结束后补齐精确主题。
	callsBeforeAnim := themeCalls
	for _, mix := range []float32{0.02, 0.05, 0.10} {
		f := lightPal
		f.Animating = true
		f.DarkMix = mix
		f.CodeBg = lightPal.CodeBg.MixOklab(darkPal.CodeBg, mix)
		palSig.Set(f)
		tt.Frame()
	}
	if themeCalls != callsBeforeAnim {
		t.Fatalf("同量化档动画帧不应触发 DiffView 重排：before=%d after=%d", callsBeforeAnim, themeCalls)
	}
	palSig.Set(darkPal)
	tt.Frame()
	if themeCalls != callsBeforeAnim+2 {
		t.Fatalf("动画结束后两个展开文件应各精确同步 1 次：want=%d got=%d", callsBeforeAnim+2, themeCalls)
	}
	assertReactiveClean(t, tt)
}
