// panel_git_lifecycle_safety_test.go 验证 Git 面板单侧大图超限、静默 fetch 代际围栏、提交前 AI 失败零脏副作用、状态/缓存/评论清理及无双算 Diff 摘录。
package git

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/theme"
)

func encodeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encodeTestPNG 失败：%v", err)
	}
	return buf.Bytes()
}

// buildPixelBombPNGHeader 构造仅含合法 IHDR 头（尺寸超 64M 像素）的极小 PNG 字节，验证 decodeGitDiffBitmap 像素炸弹拦截。
func buildPixelBombPNGHeader(t *testing.T, width, height uint32) []byte {
	t.Helper()
	raw := append([]byte(nil), encodeTestPNG(t, 1, 1)...)
	// PNG 头部：8 字节签名 + 4 字节长度(13) + 4 字节 "IHDR" + 13 字节数据 + 4 字节 CRC。
	binary.BigEndian.PutUint32(raw[16:20], width)
	binary.BigEndian.PutUint32(raw[20:24], height)
	crc := crc32.ChecksumIEEE(raw[12:29])
	binary.BigEndian.PutUint32(raw[29:33], crc)
	return raw
}

func runGitInDir(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Tester", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v 失败：%v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestGitSingleSideImageTooLargeAndPixelBomb(t *testing.T) {
	smallPNG := encodeTestPNG(t, 2, 2)
	bombPNG := buildPixelBombPNGHeader(t, 9000, 9000)

	bmp, _, _, tooLarge := decodeGitDiffBitmap(bombPNG)
	if bmp != nil || !tooLarge {
		t.Fatalf("像素炸弹 PNG 应标记 tooLarge=true 且拒绝解码：bmp=%v tooLarge=%v", bmp, tooLarge)
	}

	uiQueue := make(chan func(), 32)
	a := &state.App{RT: &state.Runtime{}}
	a.RT.BindDispatch(func(fn func()) { uiQueue <- fn })
	host := &Host{}
	v := newView(a, host)

	repoRoot := t.TempDir()
	st := &TabState{
		Cwd:       repoRoot,
		StatusRev: 1,
		Status: gitutil.Status{
			IsRepo: true,
			Root:   repoRoot,
			Branch: "main",
			Changes: []gitutil.FileChange{
				{Path: "hero.png", WorkTree: 'M', Unstaged: true},
			},
		},
	}
	st.EnsureMaps()
	st.OpenUnstaged["hero.png"] = true
	host.setTabState(81, st)

	key := GitChangeDiffKey("hero.png", false)
	v.loadGitDiffCacheEntry(st, key, "hero.png", 0, 0, false, func(context.Context, string) (gitutil.FileDiffDetail, error) {
		return gitutil.FileDiffDetail{
			IsImage: true,
			ImageData: &gitutil.ImageDiffData{
				OldBytes:    smallPNG,
				OldSize:     int64(len(smallPNG)),
				NewBytes:    bombPNG,
				NewSize:     int64(len(bombPNG)),
				OldTooLarge: false,
				NewTooLarge: false,
			},
		}, nil
	})
	drainUntil(t, uiQueue, func() bool {
		e := st.DiffCache[key]
		return e != nil && !e.Loading
	})

	entry := st.DiffCache[key]
	if entry.OldImageTooLarge || !entry.NewImageTooLarge || entry.OldImage == nil || entry.NewImage != nil {
		t.Fatalf("单侧像素炸弹应仅置 NewImageTooLarge=true 并保留 OldImage：%+v", entry)
	}

	ref := statewf.PanelTabRef{ID: 81, Kind: string(statewf.PanelGit)}
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		BuildGitPane(a, host, ref)
	}, 720, 560, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if !tt.HasText(locales.In("zh-Hans").GitP8ImageTooLarge()) {
		t.Fatalf("单侧大图超限时应渲染超限提示 %q：texts=%v", locales.In("zh-Hans").GitP8ImageTooLarge(), tt.Texts())
	}
	if tt.HasText(locales.In("zh-Hans").GitP8ImageEmpty()) {
		t.Fatalf("单侧大图超限时不得误显 %q：texts=%v", locales.In("zh-Hans").GitP8ImageEmpty(), tt.Texts())
	}
	assertReactiveClean(t, tt)
}

func TestGitSilentFetchGenerationFenceAndWorkspaceBump(t *testing.T) {
	remoteDir := t.TempDir()
	runGitInDir(t, remoteDir, "init", "--bare")

	localDir := t.TempDir()
	runGitInDir(t, localDir, "clone", remoteDir, ".")
	runGitInDir(t, localDir, "checkout", "-b", "main")
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitInDir(t, localDir, "add", "a.txt")
	runGitInDir(t, localDir, "commit", "-m", "init")
	runGitInDir(t, localDir, "push", "-u", "origin", "main")

	// 通过第二份克隆向裸仓库推送一次提交，使 localDir 落后 1 个提交。
	peerDir := t.TempDir()
	runGitInDir(t, peerDir, "clone", "-b", "main", remoteDir, ".")
	if err := os.WriteFile(filepath.Join(peerDir, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitInDir(t, peerDir, "add", "a.txt")
	runGitInDir(t, peerDir, "commit", "-m", "remote update")
	runGitInDir(t, peerDir, "push", "origin", "main")

	uiQueue := make(chan func(), 32)
	rt := &state.Runtime{}
	rt.BindDispatch(func(fn func()) { uiQueue <- fn })
	a := &state.App{RT: rt}
	a.SetGitStatusSnapshot(localDir, gitutil.Status{
		IsRepo:      true,
		Root:        localDir,
		Branch:      "main",
		Upstream:    "origin/main",
		RemoteState: gitutil.RemoteTracking,
	})
	v := newView(a, &Host{})
	st := &TabState{
		Cwd: localDir,
		Status: gitutil.Status{
			IsRepo:      true,
			Root:        localDir,
			Branch:      "main",
			Upstream:    "origin/main",
			RemoteState: gitutil.RemoteTracking,
		},
	}
	st.EnsureMaps()

	revBefore := a.Workspace.WatchWorkspaceRev()

	// 1. 先对另一个临时目录发起第 1 次静默 fetch 并等其回调入队（避免同一 localDir 命中 60s 冷却节流），暂不执行该旧回调。
	staleDir := t.TempDir()
	v.triggerSilentGitFetch(st, staleDir)
	var staleCallback func()
	select {
	case staleCallback = <-uiQueue:
	case <-time.After(5 * time.Second):
		t.Fatal("等待第 1 次静默 fetch 回调超时")
	}

	// 2. 对目标仓库启动第 2 次静默 fetch（推进 SilentFetchGen），再补放第 1 次旧回调：不得误清第 2 次运行态。
	v.triggerSilentGitFetch(st, localDir)
	if !st.SilentFetching || st.SilentFetchCancel == nil {
		t.Fatal("第 2 次静默 fetch 启动后应处于运行态")
	}
	staleCallback()
	if !st.SilentFetching || st.SilentFetchCancel == nil {
		t.Fatal("旧代际静默 fetch 回调不得清除新一代 SilentFetching 与 SilentFetchCancel")
	}

	// 3. 排空第 2 次回调：应更新 Behind=1、刷新 WorkspaceCache 并递增 WorkspaceRev。
	drainUntil(t, uiQueue, func() bool { return !st.SilentFetching })
	if st.Status.Behind != 1 {
		t.Fatalf("静默 fetch 完成后 Behind 应为 1：got=%d", st.Status.Behind)
	}
	cachedBehind := -1
	for _, entry := range a.Workspace.WorkspaceCache {
		if entry != nil && entry.HasGit && filepath.Clean(entry.GitStatus.Root) == filepath.Clean(localDir) {
			cachedBehind = entry.GitStatus.Behind
			break
		}
	}
	if cachedBehind != 1 {
		t.Fatalf("WorkspaceCache 应同步更新 Behind=1：got=%d", cachedBehind)
	}
	if revAfter := a.Workspace.WatchWorkspaceRev(); revAfter <= revBefore {
		t.Fatalf("静默 fetch 更新 WorkspaceCache 后应调用 BumpWorkspace：before=%d after=%d", revBefore, revAfter)
	}
}

func TestGitCommitDialogAndEnvFlowAbortBeforeMutationOnAIFailure(t *testing.T) {
	newDirtyUnstagedRepo := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		runGitInDir(t, dir, "init", "-b", "main")
		if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitInDir(t, dir, "add", "app.go")
		runGitInDir(t, dir, "commit", "-m", "chore: init")
		if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\nfunc Work() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	t.Run("commit_dialog_ai_failure_leaves_clean_branch_and_index", func(t *testing.T) {
		ctx := context.Background()
		repo := newDirtyUnstagedRepo(t)
		store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		sess, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: repo, Title: "Dialog Fail"})
		if err != nil {
			t.Fatal(err)
		}
		rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir(), Store: store})
		rt.Agent = agent.NewKernel(store, nil)
		t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
		a := &state.App{
			RT:        rt,
			CurrentID: sess.ID,
		}
		a.ReplaceModels([]pane.ComposerModel{{
			Id:         "codex/gpt-5.4",
			AgentID:    "codex",
			ProviderID: "codex",
			ModelID:    "gpt-5.4",
			EngineCaps: pluginapi.EngineCapabilities{OneshotText: true},
		}})
		a.SetModelIdx(0)

		status, err := gitutil.Inspect(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		st := &TabState{
			Cwd:                   repo,
			Status:                status,
			CommitDialogOpen:      true,
			CommitIncludeUnstaged: true,
			CommitTargetNew:       true,
			CommitNewBranch:       "feat/should-not-exist",
		}
		st.EnsureMaps()
		v := newView(a, &Host{
			Deps: Deps{
				RunOneshotText: func(context.Context, pane.ComposerModel, string, string, string, string) (string, pluginapi.EngineTurnUsage, error) {
					return "", pluginapi.EngineTurnUsage{}, errors.New("mock ai failure")
				},
			},
		})

		v.submitGitCommitDialog(st, false)

		after, err := gitutil.Inspect(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		if after.Branch != "main" {
			t.Fatalf("AI 生成失败时不得切换或创建新分支：got branch=%q", after.Branch)
		}
		branches, err := gitutil.ListBranches(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		for _, br := range branches.Local {
			if br == "feat/should-not-exist" {
				t.Fatal("AI 生成失败时不得残留新分支 feat/should-not-exist")
			}
		}
		for _, ch := range after.Changes {
			if ch.Staged {
				t.Fatalf("AI 生成失败时不得污染暂存区：got staged change=%+v", ch)
			}
		}
	})

	t.Run("env_card_commit_flow_ai_failure_leaves_unstaged_intact", func(t *testing.T) {
		ctx := context.Background()
		repo := newDirtyUnstagedRepo(t)
		uiQueue := make(chan func(), 32)
		rt := &state.Runtime{}
		rt.BindDispatch(func(fn func()) { uiQueue <- fn })
		a := &state.App{
			RT: rt,
		}
		a.ReplaceModels([]pane.ComposerModel{{
			Id:         "codex/gpt-5.4",
			AgentID:    "codex",
			ProviderID: "codex",
			ModelID:    "gpt-5.4",
			EngineCaps: pluginapi.EngineCapabilities{OneshotText: true},
		}})
		a.SetModelIdx(0)
		host := &Host{
			Deps: Deps{
				RunOneshotText: func(context.Context, pane.ComposerModel, string, string, string, string) (string, pluginapi.EngineTurnUsage, error) {
					return "", pluginapi.EngineTurnUsage{}, errors.New("mock env ai failure")
				},
			},
		}
		v := newView(a, host)

		v.runEnvGitCommitFlow(a.MainWindow(), repo, false)
		drainUntil(t, uiQueue, func() bool {
			return host.envCommit != nil && host.envCommit.CommitDialogOpen && a.MainWindow().EnvCard.GitWork.ProgressLabel == ""
		})

		after, err := gitutil.Inspect(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		for _, ch := range after.Changes {
			if ch.Staged {
				t.Fatalf("环境卡 AI 提交文案失败时不得提前暂存工作区文件：got=%+v", ch)
			}
		}
		if len(after.Changes) != 1 || !after.Changes[0].Unstaged {
			t.Fatalf("未暂存改动应保持原样：got=%+v", after.Changes)
		}
	})
}

func TestGitPanelCleanupScrollEvictionAndCommentSync(t *testing.T) {
	a := &state.App{}
	hostA := &Host{}
	hostB := &Host{}
	repoA := t.TempDir()
	repoB := t.TempDir()

	// 1. Host 级评论仓库严格隔离，互不串扰。
	hostA.DiffCommentStore().Add(repoA, diffstream.DiffComment{
		Path: scopedDiffCommentPath("u:a.go", "a.go"), Side: diffstream.CommentSideNew,
		StartLine: 1, EndLine: 1, Body: "only in hostA",
	})
	if hostB.DiffCommentStore().Count(repoA) != 0 {
		t.Fatal("不同 Host 实例的 DiffCommentStore 必须相互隔离")
	}

	// 2. switchGitPanelCWD 必须同时复位 ChangesScroll / HistoryScroll / BranchesScroll。
	changesSc := ui.NewScrollState()
	changesSc.ScrollTo(0, 120)
	historySc := ui.NewScrollState()
	historySc.ScrollTo(0, 240)
	branchesSc := ui.NewScrollState()
	branchesSc.ScrollTo(0, 80)
	st := &TabState{
		Cwd:            repoA,
		ChangesScroll:  changesSc,
		HistoryScroll:  historySc,
		BranchesScroll: branchesSc,
		Status:         gitutil.Status{IsRepo: true, Root: repoA},
	}
	st.EnsureMaps()
	v := newView(a, hostA)
	v.switchGitPanelCWD(st, repoB)
	checkReset := func(name string, sc *ui.ScrollState) {
		_, ty, ok := sc.Target()
		if sc.Y() != 0 || (ok && ty != 0) {
			t.Fatalf("switchGitPanelCWD 应复位 %s 到 0：y=%v targetY=%v ok=%v", name, sc.Y(), ty, ok)
		}
	}
	checkReset("ChangesScroll", st.ChangesScroll)
	checkReset("HistoryScroll", st.HistoryScroll)
	checkReset("BranchesScroll", st.BranchesScroll)

	// 3. reconcileGitOpenDiffs 移除消失文件时应调用 releaseDiffEntry 并在变更清空时清 s:/u: 缓存与孤儿评论。
	st.Cwd = repoA
	st.Status = gitutil.Status{
		IsRepo: true,
		Root:   repoA,
		Changes: []gitutil.FileChange{
			{Path: "keep.go", WorkTree: 'M', Unstaged: true},
		},
	}
	goneEntry := &DiffEntry{
		Gen:     1,
		DiffDoc: statewf.NewDiffDocument("gone.go", "old\n", "new\n"),
	}
	keepEntry := &DiffEntry{
		Gen:     1,
		DiffDoc: statewf.NewDiffDocument("keep.go", "old\n", "new\n"),
	}
	st.OpenUnstaged["gone.go"] = true
	st.OpenUnstaged["keep.go"] = true
	st.DiffCache["u:gone.go"] = goneEntry
	st.DiffCache["u:keep.go"] = keepEntry
	hostA.DiffCommentStore().Add(repoA, diffstream.DiffComment{
		Path: scopedDiffCommentPath("u:keep.go", "keep.go"), Side: diffstream.CommentSideNew,
		StartLine: 1, EndLine: 1, Body: "keep comment",
	})
	hostA.DiffCommentStore().Add(repoA, diffstream.DiffComment{
		Path: scopedDiffCommentPath("u:gone.go", "gone.go"), Side: diffstream.CommentSideNew,
		StartLine: 1, EndLine: 1, Body: "orphan comment",
	})
	v.reconcileGitOpenDiffs(st)
	if goneEntry.DiffDoc != nil || goneEntry.Gen != 2 || st.DiffCache["u:gone.go"] != nil {
		t.Fatalf("reconcileGitOpenDiffs 移除消失文件时应调用 releaseDiffEntry：entry=%+v", goneEntry)
	}
	if hostA.DiffCommentStore().Count(repoA) != 1 || len(hostA.DiffCommentStore().ListForFile(repoA, diffCommentScopeUnstaged+"keep.go")) != 1 {
		t.Fatalf("应仅保留仍在变更集中的 keep.go 评论并清理 gone.go/a.go 孤儿评论：remaining=%+v", hostA.DiffCommentStore().List(repoA))
	}

	// 变更全部清空时清 s:/u: 缓存，但保留历史 c: 缓存。
	histEntry := &DiffEntry{Gen: 1, DiffDoc: statewf.NewDiffDocument("h.go", "a\n", "b\n")}
	st.DiffCache["c:abc:h.go"] = histEntry
	st.Status.Changes = nil
	v.reconcileGitOpenDiffs(st)
	if st.DiffCache["u:keep.go"] != nil || keepEntry.DiffDoc != nil {
		t.Fatal("工作区变更清空时应清理 s:/u: 缓存并释放 DiffDoc")
	}
	if st.DiffCache["c:abc:h.go"] == nil {
		t.Fatal("清理工作区缓存时不应误删历史提交缓存")
	}

	// 4. 暂存 / 取消暂存 / 丢弃 / 提交同步迁移或清理评论，无幽灵评论残留。
	store := hostA.DiffCommentStore()
	store.Clear(repoA)
	store.Add(repoA, diffstream.DiffComment{
		Path: scopedDiffCommentPath("u:mod.go", "mod.go"), Side: diffstream.CommentSideNew,
		StartLine: 2, EndLine: 2, Body: "review note",
	})
	v.syncCommentsAfterStage(repoA, "mod.go")
	if len(store.ListForFile(repoA, diffCommentScopeStaged+"mod.go")) != 1 || len(store.ListForFile(repoA, diffCommentScopeUnstaged+"mod.go")) != 0 {
		t.Fatalf("暂存后评论应从 unstaged 迁至 staged：%v", store.List(repoA))
	}
	v.syncCommentsAfterUnstage(repoA, gitutil.FileChange{Path: "mod.go"})
	if len(store.ListForFile(repoA, diffCommentScopeUnstaged+"mod.go")) != 1 || len(store.ListForFile(repoA, diffCommentScopeStaged+"mod.go")) != 0 {
		t.Fatalf("取消暂存后评论应从 staged 迁回 unstaged：%v", store.List(repoA))
	}
	v.syncCommentsAfterDiscard(repoA, "mod.go")
	if store.Count(repoA) != 0 {
		t.Fatalf("丢弃文件改动后应删除对应评论：%v", store.List(repoA))
	}
	store.Add(repoA, diffstream.DiffComment{Path: diffCommentScopeStaged + "s.go", Side: diffstream.CommentSideNew, StartLine: 1, EndLine: 1, Body: "staged"})
	store.Add(repoA, diffstream.DiffComment{Path: diffCommentScopeUnstaged + "u.go", Side: diffstream.CommentSideNew, StartLine: 1, EndLine: 1, Body: "unstaged"})
	v.syncCommentsAfterCommit(repoA, false)
	if len(store.ListForFile(repoA, diffCommentScopeStaged+"s.go")) != 0 || len(store.ListForFile(repoA, diffCommentScopeUnstaged+"u.go")) != 1 {
		t.Fatalf("仅提交暂存区时应只清理 staged 评论并保留 unstaged 评论：%v", store.List(repoA))
	}
	v.syncCommentsAfterCommit(repoA, true)
	if store.Count(repoA) != 0 {
		t.Fatalf("包含未暂存提交后应清空全部评论：%v", store.List(repoA))
	}

	// 5. 收起提交或合并重读前文件已收起时，不得遗留 CommitOpenFiles 或触发多余后台重读。
	st.ExpandedCommit = "sha1"
	st.CommitOpenFiles["a.go"] = true
	v.toggleGitHistoryCommit(st, "sha1")
	if len(st.CommitOpenFiles) != 0 || st.ExpandedCommit != "" {
		t.Fatalf("收起提交后应清空 CommitOpenFiles：open=%v exp=%q", st.CommitOpenFiles, st.ExpandedCommit)
	}

	uiQueue := make(chan func(), 32)
	rt := &state.Runtime{}
	rt.BindDispatch(func(fn func()) { uiQueue <- fn })
	a2 := &state.App{RT: rt}
	v2 := newView(a2, &Host{})
	st2 := &TabState{Cwd: repoA, StatusRev: 1, Status: gitutil.Status{IsRepo: true, Root: repoA}}
	st2.EnsureMaps()
	st2.OpenUnstaged["collapse.go"] = true
	started := make(chan struct{})
	release := make(chan struct{})
	reloaded := false
	key := GitChangeDiffKey("collapse.go", false)
	v2.loadGitDiffCacheEntry(st2, key, "collapse.go", 1, 1, true, func(context.Context, string) (gitutil.FileDiffDetail, error) {
		close(started)
		<-release
		return gitutil.FileDiffDetail{OldText: "a\n", NewText: "b\n"}, nil
	})
	<-started
	st2.StatusRev = 2
	v2.loadGitDiffCacheEntry(st2, key, "collapse.go", 1, 1, true, func(context.Context, string) (gitutil.FileDiffDetail, error) {
		reloaded = true
		return gitutil.FileDiffDetail{OldText: "a\n", NewText: "c\n"}, nil
	})
	// 在途收起文件，回调到达时应跳过合并重读。
	delete(st2.OpenUnstaged, "collapse.go")
	close(release)
	drainUntil(t, uiQueue, func() bool { return !st2.DiffCache[key].Loading })
	if reloaded {
		t.Fatal("文件在途收起后不得再触发合并重读")
	}
}

func TestGitDiffDocFitFromNumstatAndBufferCommentExcerpt(t *testing.T) {
	// 2000 行大文件但 numstat 仅 +5/-3：依据 numstat 直接判定 Fit=true，不再同步双算 DiffState.Stats()。
	var oldB, newB strings.Builder
	for i := range 2000 {
		if i == 10 {
			oldB.WriteString("old line 11\r\n")
			newB.WriteString("new line 11\r\n")
			continue
		}
		line := "unchanged context line\r\n"
		oldB.WriteString(line)
		newB.WriteString(line)
	}
	doc, fit := buildGitDiffDoc("big.go", gitutil.FileDiffDetail{OldText: oldB.String(), NewText: newB.String()}, 5, 3, true)
	if doc == nil || !fit {
		t.Fatalf("大文件小改动（numstat 5+3<=1200）应直接判定 Fit=true：doc=%v fit=%v", doc != nil, fit)
	}
	_, fitOver := buildGitDiffDoc("big.go", gitutil.FileDiffDetail{OldText: oldB.String(), NewText: newB.String()}, 1000, 201, true)
	if fitOver {
		t.Fatal("numstat 超过 1200 行时应判定 Fit=false")
	}
	_, fitNoStats := buildGitDiffDoc("big.go", gitutil.FileDiffDetail{OldText: oldB.String(), NewText: newB.String()}, 0, 0, false)
	if fitNoStats {
		t.Fatal("无 numstat 且文本超过 1200 行时应判定 Fit=false")
	}

	// 删除 DiffEntry.OldText/NewText 后，评论摘录应直接从 DiffDoc.Old/New Buffer 精确切片读取。
	entry := &DiffEntry{DiffDoc: doc, Fit: fit}
	anchorNew, excerptNew := buildDiffCommentExcerpt(entry, diffstream.CommentSideNew, 10, 11)
	if anchorNew != "new line 11" || len(excerptNew) != 2 || excerptNew[1] != "+new line 11" {
		t.Fatalf("New 侧 Buffer 评论摘录异常：anchor=%q excerpt=%v", anchorNew, excerptNew)
	}
	anchorOld, excerptOld := buildDiffCommentExcerpt(entry, diffstream.CommentSideOld, 11, 11)
	if anchorOld != "old line 11" || len(excerptOld) != 1 || excerptOld[0] != "-old line 11" {
		t.Fatalf("Old 侧 Buffer 评论摘录异常：anchor=%q excerpt=%v", anchorOld, excerptOld)
	}
}
