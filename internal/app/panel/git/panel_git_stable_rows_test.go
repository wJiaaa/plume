// panel_git_stable_rows_test.go 验证 Git 改动视图稳定行身份 (repo, section, path)、树形模式与同步按钮在 StatusRev 递增时不重建节点并实时更新元数据。
package git

import (
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestGitChangesStatusRefreshPreservesFileRowIdentityAndUpdatesMeta(t *testing.T) {
	repoA := t.TempDir()
	repoB := t.TempDir()

	docAlpha, fitAlpha := buildGitDiffDoc("pkg/alpha.go", gitutil.FileDiffDetail{
		OldText: "package pkg\nfunc a() int { return 1 }\n",
		NewText: "package pkg\nfunc a() int { return 2 }\n",
	})
	st := &TabState{
		Cwd:       repoA,
		StatusRev: 1,
		Status: gitutil.Status{
			IsRepo:      true,
			Root:        repoA,
			Branch:      "main",
			Upstream:    "origin/main",
			RemoteState: gitutil.RemoteTracking,
			Changes: []gitutil.FileChange{
				{Path: "pkg/alpha.go", Index: 'M', Staged: true, StagedAdded: 3, StagedRemoved: 1},
				{Path: "pkg/beta.go", WorkTree: '?', Untracked: true, Unstaged: true, UnstagedAdded: 2},
			},
		},
	}
	st.EnsureMaps()
	st.OpenStaged["pkg/alpha.go"] = true
	st.DiffCache[GitChangeDiffKey("pkg/alpha.go", true)] = &DiffEntry{
		OldText: "package pkg\nfunc a() int { return 1 }\n",
		NewText: "package pkg\nfunc a() int { return 2 }\n",
		DiffDoc: docAlpha,
		Fit:     fitAlpha,
	}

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
	h.setTabState(61, st)
	ref := statewf.PanelTabRef{ID: 61, Kind: string(statewf.PanelGit)}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildGitPane(a, h, ref)
	}, 720, 620, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	alphaBefore, ok := tt.AccessNamed("pkg/alpha.go")
	if !ok || alphaBefore.ID == 0 {
		t.Fatalf("未找到已暂存文件行 pkg/alpha.go：ok=%v info=%+v", ok, alphaBefore)
	}
	betaBefore, ok := tt.AccessNamed("pkg/beta.go")
	if !ok || betaBefore.ID == 0 {
		t.Fatalf("未找到未暂存文件行 pkg/beta.go：ok=%v info=%+v", ok, betaBefore)
	}
	themeCallsBefore := themeCalls

	// 悬停 pkg/alpha.go 并点击复制路径，建立行内局部状态 copied=true，用于证明刷新后行实例未重建。
	if err := tt.Hover("pkg/alpha.go"); err != nil {
		t.Fatalf("悬停 pkg/alpha.go 失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click(locales.GitDiffCopyPath()); err != nil {
		t.Fatalf("点击复制路径按钮失败：%v", err)
	}
	tt.Frame()
	if tt.Clipboard() != "pkg/alpha.go" {
		t.Fatalf("点击复制路径应写入剪贴板：got=%q", tt.Clipboard())
	}

	// 递增 StatusRev 并同时更新同路径增删统计、状态徽章与新增兄弟文件。
	st.StatusRev++
	st.Status.Changes = []gitutil.FileChange{
		{Path: "pkg/alpha.go", Index: 'A', Staged: true, StagedAdded: 14, StagedRemoved: 5},
		{Path: "pkg/beta.go", WorkTree: 'M', Untracked: false, Unstaged: true, UnstagedAdded: 9, UnstagedRemoved: 4},
		{Path: "pkg/gamma.go", WorkTree: 'M', Unstaged: true, UnstagedAdded: 1},
	}
	a.PanelSignals().BumpGit()
	tt.Frame()

	alphaAfter, ok := tt.AccessNamed("pkg/alpha.go")
	if !ok || alphaAfter.ID != alphaBefore.ID {
		t.Fatalf("StatusRev 递增后 pkg/alpha.go 行实例身份不得重建：before=%d after=%d ok=%v", alphaBefore.ID, alphaAfter.ID, ok)
	}
	betaAfter, ok := tt.AccessNamed("pkg/beta.go")
	if !ok || betaAfter.ID != betaBefore.ID {
		t.Fatalf("StatusRev 递增后 pkg/beta.go 行实例身份不得重建：before=%d after=%d ok=%v", betaBefore.ID, betaAfter.ID, ok)
	}
	if themeCalls != themeCallsBefore {
		t.Fatalf("StatusRev 递增不应导致展开的 DiffView 重建重排：before=%d after=%d", themeCallsBefore, themeCalls)
	}
	if !tt.HasText("+14") || !tt.HasText("−5") || !tt.HasText("+9") || !tt.HasText("−4") || !tt.HasText("gamma.go") {
		t.Fatalf("StatusRev 递增后行内统计与新增兄弟文件应实时更新：texts=%v", tt.Texts())
	}
	// 行内状态徽章应从 U 切为 M，且 alpha.go 的局部 copied=true 仍保留（按钮说明保持为已复制提示）。
	if slices.Contains(tt.Texts(), "U") {
		t.Fatalf("pkg/beta.go 状态改为 M 后不应残留旧徽章 U：texts=%v", tt.Texts())
	}
	if copyAcc, found := tt.AccessNamed(locales.GitDiffCopyPath()); !found || copyAcc.Description != locales.GitDiffCopiedPath() {
		t.Fatalf("pkg/alpha.go 行实例未被重建时应保留局部 copied 状态：found=%v info=%+v", found, copyAcc)
	}

	// 操作回调应从当前最新快照读取 FileChange，而非挂载时的旧闭包（Untracked=false, WorkTree='M'）。
	if err := tt.Hover("pkg/beta.go"); err != nil {
		t.Fatalf("悬停 pkg/beta.go 失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click(locales.GitDiscardChange()); err != nil {
		t.Fatalf("点击放弃改动按钮失败：%v", err)
	}
	tt.Frame()
	if st.DiscardConfirm == nil || st.DiscardConfirm.Path != "pkg/beta.go" || st.DiscardConfirm.Untracked || st.DiscardConfirm.WorkTree != 'M' {
		t.Fatalf("操作回调应读取当前快照而非旧闭包：got=%+v", st.DiscardConfirm)
	}
	st.DiscardConfirm = nil
	a.PanelSignals().BumpPanelModal()
	tt.Frame()

	// 切换仓库根目录后同相对路径 pkg/alpha.go 归属新 (repo, section, path) 身份，必须替换实例且不串旧状态。
	st.Cwd = repoB
	st.Status.Root = repoB
	st.StatusRev++
	st.Status.Changes = []gitutil.FileChange{
		{Path: "pkg/alpha.go", Index: 'M', Staged: true, StagedAdded: 2},
	}
	a.PanelSignals().BumpGit()
	tt.Frame()
	alphaRepoB, ok := tt.AccessNamed("pkg/alpha.go")
	if !ok || alphaRepoB.ID == alphaBefore.ID {
		t.Fatalf("切换仓库后同路径行应具备新身份避免串态：old=%d new=%d ok=%v", alphaBefore.ID, alphaRepoB.ID, ok)
	}
	assertReactiveClean(t, tt)
}

func TestGitChangesTreeModePreservesRowIdentityOnStatusRefresh(t *testing.T) {
	repoRoot := t.TempDir()
	doc, fit := buildGitDiffDoc("dir/file.go", gitutil.FileDiffDetail{OldText: "a\n", NewText: "b\n"})
	st := &TabState{
		Cwd:       repoRoot,
		StatusRev: 1,
		Status: gitutil.Status{
			IsRepo: true,
			Root:   repoRoot,
			Branch: "main",
			Changes: []gitutil.FileChange{
				{Path: "dir/file.go", Index: 'A', Staged: true, StagedAdded: 4},
			},
		},
	}
	st.EnsureMaps()
	st.OpenStaged["dir/file.go"] = true
	st.DiffCache[GitChangeDiffKey("dir/file.go", true)] = &DiffEntry{
		OldText: "a\n", NewText: "b\n", DiffDoc: doc, Fit: fit,
	}

	themeCalls := 0
	a := &state.App{Prefs: prefs.NewStore(prefs.Preferences{DiffTreeView: true})}
	h := &Host{
		Deps: Deps{
			PlumeEditorTheme: func(_ theme.Palette, bg s.Color) *editor.Theme {
				themeCalls++
				return &editor.Theme{Background: bg}
			},
		},
	}
	h.setTabState(62, st)
	ref := statewf.PanelTabRef{ID: 62, Kind: string(statewf.PanelGit)}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildGitPane(a, h, ref)
	}, 720, 560, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.Frame()

	dirBefore, okDir := tt.AccessNamed("dir")
	fileBefore, okFile := tt.AccessNamed("dir/file.go")
	if !okDir || !okFile {
		t.Fatalf("树形模式应挂载目录与文件节点：dir=%v file=%v", okDir, okFile)
	}
	themeCallsBefore := themeCalls

	st.StatusRev++
	st.Status.Changes = []gitutil.FileChange{
		{Path: "dir/file.go", Index: 'M', Staged: true, StagedAdded: 11, StagedRemoved: 2},
	}
	a.PanelSignals().BumpGit()
	tt.Frame()

	dirAfter, okDir := tt.AccessNamed("dir")
	fileAfter, okFile := tt.AccessNamed("dir/file.go")
	if !okDir || dirAfter.ID != dirBefore.ID {
		t.Fatalf("树形模式下 StatusRev 递增不应重建目录节点：before=%d after=%d ok=%v", dirBefore.ID, dirAfter.ID, okDir)
	}
	if !okFile || fileAfter.ID != fileBefore.ID {
		t.Fatalf("树形模式下 StatusRev 递增不应重建文件行节点：before=%d after=%d ok=%v", fileBefore.ID, fileAfter.ID, okFile)
	}
	if themeCalls != themeCallsBefore {
		t.Fatalf("树形模式下 StatusRev 递增不应重排展开的 DiffView：before=%d after=%d", themeCallsBefore, themeCalls)
	}
	if !tt.HasText("+11") || !tt.HasText("−2") {
		t.Fatalf("树形模式下目录与文件行统计应实时刷新为 +11/−2：texts=%v", tt.Texts())
	}
	assertReactiveClean(t, tt)
}

func TestGitSyncControlsPreserveIdentityAcrossStatusRefresh(t *testing.T) {
	repoRoot := t.TempDir()
	st := &TabState{
		Cwd:       repoRoot,
		StatusRev: 1,
		Status: gitutil.Status{
			IsRepo:      true,
			Root:        repoRoot,
			Branch:      "main",
			Upstream:    "origin/main",
			RemoteState: gitutil.RemoteTracking,
			Behind:      1,
			Ahead:       2,
			Changes: []gitutil.FileChange{
				{Path: "main.go", WorkTree: 'M', Unstaged: true, UnstagedAdded: 1},
			},
		},
	}
	st.EnsureMaps()
	a := &state.App{}
	h := &Host{}
	h.setTabState(63, st)
	ref := statewf.PanelTabRef{ID: 63, Kind: string(statewf.PanelGit)}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildGitPane(a, h, ref)
	}, 520, 480, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	pullBefore, okPull := tt.AccessNamed(locales.In("zh-Hans").GitSyncPullFf(1))
	pushBefore, okPush := tt.AccessNamed(locales.In("zh-Hans").GitSyncPushToUpstream("origin/main"))
	refreshBefore, okRef := tt.AccessNamed(locales.In("zh-Hans").GitRefreshRemote())
	if !okPull || !okPush || !okRef {
		t.Fatalf("未找到同步区按钮：pull=%v push=%v refresh=%v all=%v", okPull, okPush, okRef, tt.Texts())
	}

	st.StatusRev++
	st.Status.Behind = 3
	st.Status.Ahead = 5
	st.Status.Changes[0].UnstagedAdded = 8
	a.PanelSignals().BumpGit()
	tt.Frame()

	pullAfter, okPull := tt.AccessNamed(locales.In("zh-Hans").GitSyncPullFf(3))
	pushAfter, okPush := tt.AccessNamed(locales.In("zh-Hans").GitSyncPushToUpstream("origin/main"))
	refreshAfter, okRef := tt.AccessNamed(locales.In("zh-Hans").GitRefreshRemote())
	if !okPull || pullAfter.ID != pullBefore.ID {
		t.Fatalf("StatusRev 递增不应重建拉取按钮：before=%d after=%d ok=%v", pullBefore.ID, pullAfter.ID, okPull)
	}
	if !okPush || pushAfter.ID != pushBefore.ID {
		t.Fatalf("StatusRev 递增不应重建推送按钮：before=%d after=%d ok=%v", pushBefore.ID, pushAfter.ID, okPush)
	}
	if !okRef || refreshAfter.ID != refreshBefore.ID {
		t.Fatalf("StatusRev 递增不应重建刷新按钮：before=%d after=%d ok=%v", refreshBefore.ID, refreshAfter.ID, okRef)
	}
	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "拉取 3") || !strings.Contains(joined, "推送 5") {
		t.Fatalf("同步区按钮计数应原地响应式刷新为 3/5：texts=\n%s", joined)
	}
	assertReactiveClean(t, tt)
}
