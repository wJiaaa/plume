package gitutil

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestClassifyRemoteStatesAndDefaults(t *testing.T) {
	if st, rem := classifyRemote("main", "main", "origin/main", "rebase", []string{"origin"}); st != RemoteInProgress || rem != "" {
		t.Fatalf("in-progress 分类错误：st=%q rem=%q", st, rem)
	}
	if st, _ := classifyRemote("HEAD (no branch)", "", "", "", []string{"origin"}); st != RemoteDetached {
		t.Fatalf("detached 分类错误：st=%q", st)
	}
	if st, _ := classifyRemote("No commits yet on main", "main", "", "", []string{"origin"}); st != RemoteNoCommits {
		t.Fatalf("no-commits 分类错误：st=%q", st)
	}
	if st, rem := classifyRemote("main...origin/main", "main", "origin/main", "", []string{"origin", "upstream"}); st != RemoteTracking || rem != "origin" {
		t.Fatalf("tracking 分类错误：st=%q rem=%q", st, rem)
	}
	if st, rem := classifyRemote("main", "main", "", "", nil); st != RemoteNone || rem != "" {
		t.Fatalf("none 分类错误：st=%q rem=%q", st, rem)
	}
	if st, rem := classifyRemote("feat", "feat", "", "", []string{"upstream"}); st != RemoteNoUpstream || rem != "upstream" {
		t.Fatalf("单远端 no-upstream 应选中该远端：st=%q rem=%q", st, rem)
	}
	if st, rem := classifyRemote("feat", "feat", "", "", []string{"fork", "upstream"}); st != RemoteNoUpstream || rem != "" {
		t.Fatalf("多远端无 origin 时应返回空远端：st=%q rem=%q", st, rem)
	}
	if st, rem := classifyRemote("feat", "feat", "", "", []string{"fork", "origin"}); st != RemoteNoUpstream || rem != "origin" {
		t.Fatalf("多远端含 origin 时应默认选 origin：st=%q rem=%q", st, rem)
	}
}

func TestPerFileStatsHistoryBranchesAndCompare(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("系统未安装 git")
	}
	ctx := context.Background()
	repo := t.TempDir()
	mustGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败：%v\n%s", args, err, out)
		}
	}

	if err := InitRepo(ctx, repo); err != nil {
		t.Fatalf("InitRepo 失败：%v", err)
	}
	mustGit("config", "user.name", "Plume Test")
	mustGit("config", "user.email", "test@plume.local")
	if err := os.WriteFile(filepath.Join(repo, "alpha.go"), []byte("package demo\n\nfunc A() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Stage(ctx, repo, ""); err != nil {
		t.Fatal(err)
	}
	if err := Commit(ctx, repo, "initial commit"); err != nil {
		t.Fatal(err)
	}

	// 验证 CreateBranch、二次提交、Log、CommitFiles 与 CommitFileDiffDetail。
	if err := CreateBranch(ctx, repo, "feat/ui"); err != nil {
		t.Fatalf("CreateBranch 失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "alpha.go"), []byte("package demo\n\nfunc A() int { return 2 }\nfunc B() int { return 3 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "beta.txt"), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 验证单文件暂存与未暂存增删统计各自准确。
	if err := Stage(ctx, repo, "alpha.go"); err != nil {
		t.Fatal(err)
	}
	st, err := Inspect(ctx, repo)
	if err != nil || !st.IsRepo || st.RemoteState != RemoteNone {
		t.Fatalf("Inspect 异常：%+v err=%v", st, err)
	}
	var foundAlpha, foundBeta bool
	for _, ch := range st.Changes {
		switch ch.Path {
		case "alpha.go":
			foundAlpha = true
			if !ch.Staged || ch.StagedAdded != 2 || ch.StagedRemoved != 1 {
				t.Fatalf("alpha.go 暂存行数应为 +2/-1，实际 %+v", ch)
			}
		case "beta.txt":
			foundBeta = true
			if !ch.Unstaged || !ch.Untracked || ch.UnstagedAdded != 2 {
				t.Fatalf("beta.txt 未跟踪行数应为 +2，实际 %+v", ch)
			}
		}
	}
	if !foundAlpha || !foundBeta {
		t.Fatalf("未在 Changes 中同时找到 alpha.go 和 beta.txt：%+v", st.Changes)
	}

	if err := Stage(ctx, repo, ""); err != nil {
		t.Fatal(err)
	}
	if err := Commit(ctx, repo, "feat: add B and beta"); err != nil {
		t.Fatal(err)
	}

	commits, err := Log(ctx, repo, 20)
	if err != nil || len(commits) != 2 {
		t.Fatalf("Log 应返回 2 条提交，实际 %d err=%v", len(commits), err)
	}
	if commits[0].Subject != "feat: add B and beta" || len(commits[0].Parents) != 1 {
		t.Fatalf("最新提交解析异常：%+v", commits[0])
	}
	cFiles, err := CommitFiles(ctx, repo, commits[0].SHA)
	if err != nil || len(cFiles) != 2 {
		t.Fatalf("CommitFiles 应返回 2 个文件，实际 %+v err=%v", cFiles, err)
	}
	detail, err := CommitFileDiffDetail(ctx, repo, commits[0].SHA, cFiles[0])
	if err != nil || detail.Binary || detail.OldText == "" || detail.NewText == "" {
		t.Fatalf("CommitFileDiffDetail 异常：%+v err=%v", detail, err)
	}

	// 验证双分支比较与删除分支。
	brs, err := ListBranches(ctx, repo)
	if err != nil || len(brs.Local) != 2 {
		t.Fatalf("ListBranches 异常：%+v err=%v", brs, err)
	}
	baseBranch := brs.Local[0]
	if baseBranch == "feat/ui" {
		baseBranch = brs.Local[1]
	}
	refFiles, err := RefDiffFiles(ctx, repo, baseBranch, "feat/ui")
	if err != nil || len(refFiles) != 2 {
		t.Fatalf("RefDiffFiles 应返回 2 个差异文件，实际 %+v err=%v", refFiles, err)
	}
	refDetail, err := RefFileDiffDetail(ctx, repo, baseBranch, "feat/ui", refFiles[0])
	if err != nil || refDetail.NewText == "" {
		t.Fatalf("RefFileDiffDetail 异常：%+v err=%v", refDetail, err)
	}
	if err := SwitchBranch(ctx, repo, baseBranch); err != nil {
		t.Fatal(err)
	}
	mustGit("merge", "--ff-only", "feat/ui")
	if err := DeleteBranch(ctx, repo, "feat/ui"); err != nil {
		t.Fatalf("DeleteBranch 失败：%v", err)
	}
	wts, err := ListWorktrees(ctx, repo)
	if err != nil || len(wts) != 1 {
		t.Fatalf("ListWorktrees 应返回主工作区，实际 %+v err=%v", wts, err)
	}
}
