package prompt

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func initTestGitRepo(t *testing.T, dir string) {
	t.Helper()
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
		return string(out)
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test User")
	readme := filepath.Join(dir, "README.md")
	if err := os.WriteFile(readme, []byte("# demo\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "init")
}

func gitStatusShort(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git status failed: %v\n%s", err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestSharedInstructionReadWritePreservesPermAndFullContent(t *testing.T) {
	repo := t.TempDir()
	initTestGitRepo(t, repo)

	agentsPath := filepath.Join(repo, "AGENTS.md")
	initial := strings.Repeat("rule-line-0123456789\n", 6000) // > 100 KiB
	if err := os.WriteFile(agentsPath, []byte(initial), 0o644); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(agentsPath, 0o644); err != nil {
			t.Fatalf("chmod AGENTS.md: %v", err)
		}
	}

	doc, err := ReadProjectInstruction(ReadProjectInstructionInput{
		CWD:   repo,
		Scope: InstructionScopeShared,
	})
	if err != nil {
		t.Fatalf("ReadProjectInstruction failed: %v", err)
	}
	if !doc.Exists {
		t.Fatalf("expected shared instruction to exist")
	}
	if doc.Content != initial {
		t.Fatalf("expected full untruncated content (%d bytes), got %d bytes", len(initial), len(doc.Content))
	}
	if doc.Fingerprint == "" {
		t.Fatalf("expected non-empty fingerprint")
	}

	updated := "# Team Rules\nAlways run tests.\n"
	saved, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 repo,
		Scope:               InstructionScopeShared,
		Content:             updated,
		ExpectedFingerprint: doc.Fingerprint,
	})
	if err != nil {
		t.Fatalf("SaveProjectInstruction failed: %v", err)
	}
	if saved.Content != updated || !saved.Exists || saved.Fingerprint == doc.Fingerprint {
		t.Fatalf("unexpected saved doc: %+v", saved)
	}

	gotBytes, err := os.ReadFile(agentsPath)
	if err != nil {
		t.Fatalf("read saved AGENTS.md: %v", err)
	}
	if string(gotBytes) != updated {
		t.Fatalf("disk content mismatch: got %q want %q", string(gotBytes), updated)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Lstat(agentsPath)
		if err != nil {
			t.Fatalf("lstat AGENTS.md: %v", err)
		}
		if gotPerm := info.Mode().Perm(); gotPerm != 0o644 {
			t.Fatalf("expected perm 0644 preserved, got %04o", gotPerm)
		}
	}
}

func TestSharedInstructionCreatesAgentsMDOnlyOnSave(t *testing.T) {
	repo := t.TempDir()
	initTestGitRepo(t, repo)
	sub := filepath.Join(repo, "pkg", "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}

	doc, err := ReadProjectInstruction(ReadProjectInstructionInput{
		CWD:   sub,
		Scope: InstructionScopeShared,
	})
	if err != nil {
		t.Fatalf("ReadProjectInstruction failed: %v", err)
	}
	if doc.Exists || doc.Content != "" || doc.Fingerprint != "" {
		t.Fatalf("expected empty non-existent doc, got %+v", doc)
	}
	wantPath := filepath.Join(repo, "AGENTS.md")
	if _, err := os.Lstat(wantPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read must not create AGENTS.md, lstat err=%v", err)
	}

	saved, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 sub,
		Scope:               InstructionScopeShared,
		Content:             "# Shared\nUse gofmt.\n",
		ExpectedFingerprint: doc.Fingerprint,
	})
	if err != nil {
		t.Fatalf("SaveProjectInstruction failed: %v", err)
	}
	if filepath.Clean(saved.Path) != filepath.Clean(wantPath) {
		t.Fatalf("expected AGENTS.md at repo root %q, got %q", wantPath, saved.Path)
	}
	raw, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("read created AGENTS.md: %v", err)
	}
	if string(raw) != "# Shared\nUse gofmt.\n" {
		t.Fatalf("unexpected created content: %q", string(raw))
	}
}

func TestSharedInstructionFollowsLoaderCandidatePriority(t *testing.T) {
	repo := t.TempDir()
	initTestGitRepo(t, repo)

	plumePath := filepath.Join(repo, "PLUME.md")
	agentsPath := filepath.Join(repo, "AGENTS.md")
	if err := os.WriteFile(plumePath, []byte("from plume\n"), 0o644); err != nil {
		t.Fatalf("write PLUME.md: %v", err)
	}
	if err := os.WriteFile(agentsPath, []byte("from agents\n"), 0o644); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}

	loaded := LoadProjectInstructions(repo)
	if len(loaded) != 1 || filepath.Base(loaded[0].Path) != "PLUME.md" {
		t.Fatalf("expected loader to pick PLUME.md, got %+v", loaded)
	}

	doc, err := ReadProjectInstruction(ReadProjectInstructionInput{
		CWD:   repo,
		Scope: InstructionScopeShared,
	})
	if err != nil {
		t.Fatalf("ReadProjectInstruction failed: %v", err)
	}
	if filepath.Clean(doc.Path) != filepath.Clean(plumePath) || doc.Content != "from plume\n" {
		t.Fatalf("expected to read PLUME.md, got %+v", doc)
	}

	if _, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 repo,
		Scope:               InstructionScopeShared,
		Content:             "updated plume\n",
		ExpectedFingerprint: doc.Fingerprint,
	}); err != nil {
		t.Fatalf("SaveProjectInstruction failed: %v", err)
	}

	gotPlume, _ := os.ReadFile(plumePath)
	gotAgents, _ := os.ReadFile(agentsPath)
	if string(gotPlume) != "updated plume\n" {
		t.Fatalf("expected PLUME.md updated, got %q", string(gotPlume))
	}
	if string(gotAgents) != "from agents\n" {
		t.Fatalf("AGENTS.md should stay untouched, got %q", string(gotAgents))
	}
}

func TestSharedInstructionSaveConflictDoesNotOverwriteAndAllowsRetry(t *testing.T) {
	repo := t.TempDir()
	initTestGitRepo(t, repo)

	agentsPath := filepath.Join(repo, "AGENTS.md")
	if err := os.WriteFile(agentsPath, []byte("v1\n"), 0o644); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}

	doc, err := ReadProjectInstruction(ReadProjectInstructionInput{
		CWD:   repo,
		Scope: InstructionScopeShared,
	})
	if err != nil {
		t.Fatalf("ReadProjectInstruction failed: %v", err)
	}

	if err := os.WriteFile(agentsPath, []byte("external-v2\n"), 0o644); err != nil {
		t.Fatalf("external edit failed: %v", err)
	}

	_, err = SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 repo,
		Scope:               InstructionScopeShared,
		Content:             "stale-edit\n",
		ExpectedFingerprint: doc.Fingerprint,
	})
	if !errors.Is(err, ErrInstructionConflict) {
		t.Fatalf("expected ErrInstructionConflict, got %v", err)
	}

	raw, _ := os.ReadFile(agentsPath)
	if string(raw) != "external-v2\n" {
		t.Fatalf("disk content must keep external version, got %q", string(raw))
	}

	// 冲突后重新读取并以最新指纹重试应成功。
	latest, err := ReadProjectInstruction(ReadProjectInstructionInput{
		CWD:   repo,
		Scope: InstructionScopeShared,
	})
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if _, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 repo,
		Scope:               InstructionScopeShared,
		Content:             "merged-v3\n",
		ExpectedFingerprint: latest.Fingerprint,
	}); err != nil {
		t.Fatalf("retry save with fresh fingerprint failed: %v", err)
	}
	raw, _ = os.ReadFile(agentsPath)
	if string(raw) != "merged-v3\n" {
		t.Fatalf("expected merged-v3 after retry, got %q", string(raw))
	}
}

func TestSharedInstructionRejectsSymlinkWithoutModifyingLinkOrTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privilege on Windows")
	}
	repo := t.TempDir()
	initTestGitRepo(t, repo)

	outsideDir := t.TempDir()
	target := filepath.Join(outsideDir, "secret.md")
	if err := os.WriteFile(target, []byte("original-target\n"), 0o600); err != nil {
		t.Fatalf("write target: %v", err)
	}
	linkPath := filepath.Join(repo, "AGENTS.md")
	if err := os.Symlink(target, linkPath); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	doc, err := ReadProjectInstruction(ReadProjectInstructionInput{
		CWD:   repo,
		Scope: InstructionScopeShared,
	})
	if err != nil {
		t.Fatalf("ReadProjectInstruction failed: %v", err)
	}
	if doc.Content != "" {
		t.Fatalf("must not read symlink target content, got %q", doc.Content)
	}

	_, err = SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 repo,
		Scope:               InstructionScopeShared,
		Content:             "should-fail\n",
		ExpectedFingerprint: doc.Fingerprint,
	})
	if !errors.Is(err, ErrInstructionSymlink) {
		t.Fatalf("expected ErrInstructionSymlink, got %v", err)
	}

	info, err := os.Lstat(linkPath)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("AGENTS.md symlink must remain intact, err=%v mode=%v", err, info)
	}
	linkDst, err := os.Readlink(linkPath)
	if err != nil || linkDst != target {
		t.Fatalf("symlink destination changed: got %q want %q err=%v", linkDst, target, err)
	}
	gotTarget, _ := os.ReadFile(target)
	if string(gotTarget) != "original-target\n" {
		t.Fatalf("symlink target content changed: got %q", string(gotTarget))
	}
}

func TestPersonalInstructionWorktreeCanonicalIsolationAndClearDeletes(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	mainRepo := filepath.Join(base, "main-repo")
	worktreeDir := filepath.Join(base, "wt-branch")
	if err := os.MkdirAll(mainRepo, 0o755); err != nil {
		t.Fatalf("mkdir mainRepo: %v", err)
	}
	initTestGitRepo(t, mainRepo)

	cmd := exec.Command("git", "worktree", "add", "-b", "feature-wt", worktreeDir)
	cmd.Dir = mainRepo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree add failed: %v\n%s", err, string(out))
	}

	initial, err := ReadProjectInstruction(ReadProjectInstructionInput{
		CWD:     mainRepo,
		DataDir: dataDir,
		Scope:   InstructionScopePersonal,
	})
	if err != nil {
		t.Fatalf("read initial personal failed: %v", err)
	}
	if initial.Exists || initial.Content != "" || initial.Fingerprint != "" {
		t.Fatalf("expected empty personal doc initially, got %+v", initial)
	}

	saved, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 mainRepo,
		DataDir:             dataDir,
		Scope:               InstructionScopePersonal,
		Content:             "Always explain diffs briefly.\n",
		ExpectedFingerprint: initial.Fingerprint,
	})
	if err != nil {
		t.Fatalf("save personal failed: %v", err)
	}
	if !saved.Exists || saved.Content != "Always explain diffs briefly.\n" {
		t.Fatalf("unexpected saved personal doc: %+v", saved)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Lstat(saved.Path)
		if err != nil {
			t.Fatalf("lstat personal file: %v", err)
		}
		if gotPerm := info.Mode().Perm(); gotPerm != 0o600 {
			t.Fatalf("expected personal file perm 0600, got %04o", gotPerm)
		}
	}

	fromWT, err := ReadProjectInstruction(ReadProjectInstructionInput{
		CWD:     worktreeDir,
		DataDir: dataDir,
		Scope:   InstructionScopePersonal,
	})
	if err != nil {
		t.Fatalf("read personal from worktree failed: %v", err)
	}
	if fromWT.Content != saved.Content || filepath.Clean(fromWT.Path) != filepath.Clean(saved.Path) {
		t.Fatalf("worktree personal mismatch: got %+v want %+v", fromWT, saved)
	}

	// 另一无关项目目录必须隔离，不读到主仓的个人规范。
	otherRepo := filepath.Join(base, "other-repo")
	if err := os.MkdirAll(otherRepo, 0o755); err != nil {
		t.Fatalf("mkdir otherRepo: %v", err)
	}
	otherDoc, err := ReadProjectInstruction(ReadProjectInstructionInput{
		CWD:     otherRepo,
		DataDir: dataDir,
		Scope:   InstructionScopePersonal,
	})
	if err != nil || otherDoc.Exists || otherDoc.Content != "" {
		t.Fatalf("other repo must be isolated, got doc=%+v err=%v", otherDoc, err)
	}

	// 主仓与 worktree 的 git status 均不得出现新文件。
	if st := gitStatusShort(t, mainRepo); st != "" {
		t.Fatalf("main repo must stay clean, got git status: %q", st)
	}
	if st := gitStatusShort(t, worktreeDir); st != "" {
		t.Fatalf("worktree must stay clean, got git status: %q", st)
	}

	// 用旧指纹重复提交应返回冲突错误。
	if _, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 mainRepo,
		DataDir:             dataDir,
		Scope:               InstructionScopePersonal,
		Content:             "duplicate-stale\n",
		ExpectedFingerprint: initial.Fingerprint,
	}); !errors.Is(err, ErrInstructionConflict) {
		t.Fatalf("expected ErrInstructionConflict on stale repeat submit, got %v", err)
	}

	// 清空后保存等于删除。
	cleared, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 worktreeDir,
		DataDir:             dataDir,
		Scope:               InstructionScopePersonal,
		Content:             "   \n\t ",
		ExpectedFingerprint: fromWT.Fingerprint,
	})
	if err != nil {
		t.Fatalf("clear personal failed: %v", err)
	}
	if cleared.Exists || cleared.Content != "" || cleared.Fingerprint != "" {
		t.Fatalf("expected cleared personal doc empty, got %+v", cleared)
	}
	if _, err := os.Lstat(saved.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("personal file must be removed after clearing, lstat err=%v", err)
	}

	afterClear, err := ReadProjectInstruction(ReadProjectInstructionInput{
		CWD:     mainRepo,
		DataDir: dataDir,
		Scope:   InstructionScopePersonal,
	})
	if err != nil || afterClear.Exists || afterClear.Content != "" {
		t.Fatalf("read after clear must be empty without error, got doc=%+v err=%v", afterClear, err)
	}
}

func TestProjectInstructionValidationErrors(t *testing.T) {
	if _, err := ReadProjectInstruction(ReadProjectInstructionInput{Scope: InstructionScopeShared}); !errors.Is(err, ErrInstructionProjectRequired) {
		t.Fatalf("expected ErrInstructionProjectRequired, got %v", err)
	}
	if _, err := ReadProjectInstruction(ReadProjectInstructionInput{CWD: t.TempDir(), Scope: InstructionScopePersonal}); !errors.Is(err, ErrInstructionDataDirRequired) {
		t.Fatalf("expected ErrInstructionDataDirRequired, got %v", err)
	}
	if _, err := ReadProjectInstruction(ReadProjectInstructionInput{CWD: t.TempDir(), Scope: "unknown"}); !errors.Is(err, ErrInstructionInvalidScope) {
		t.Fatalf("expected ErrInstructionInvalidScope, got %v", err)
	}
}

func TestSharedInstructionNonGitDirectoryUsesCWD(t *testing.T) {
	dir := t.TempDir()
	doc, err := ReadProjectInstruction(ReadProjectInstructionInput{
		CWD:   dir,
		Scope: InstructionScopeShared,
	})
	if err != nil || doc.Exists {
		t.Fatalf("expected non-existent doc in non-git dir, got doc=%+v err=%v", doc, err)
	}
	saved, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 dir,
		Scope:               InstructionScopeShared,
		Content:             "non-git rules\n",
		ExpectedFingerprint: doc.Fingerprint,
	})
	if err != nil {
		t.Fatalf("save in non-git dir failed: %v", err)
	}
	want := filepath.Join(dir, "AGENTS.md")
	if filepath.Clean(saved.Path) != filepath.Clean(want) {
		t.Fatalf("expected %q, got %q", want, saved.Path)
	}
}

func TestPersonalInstructionTruncationAndSymlinkRejection(t *testing.T) {
	dataDir := t.TempDir()
	repo := t.TempDir()
	longBody := strings.Repeat("个人规范条目-0123456789\n", 5000) // > 100 KiB

	saved, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:     repo,
		DataDir: dataDir,
		Scope:   InstructionScopePersonal,
		Content: longBody,
	})
	if err != nil {
		t.Fatalf("save long personal instruction failed: %v", err)
	}
	doc, err := ReadProjectInstruction(ReadProjectInstructionInput{
		CWD:     repo,
		DataDir: dataDir,
		Scope:   InstructionScopePersonal,
	})
	if err != nil || doc.Content != longBody {
		t.Fatalf("ReadProjectInstruction must return full untruncated personal content, len=%d want=%d err=%v", len(doc.Content), len(longBody), err)
	}

	loaded, ok := LoadPersonalProjectInstruction(dataDir, repo)
	if !ok {
		t.Fatalf("expected LoadPersonalProjectInstruction ok")
	}
	if !strings.Contains(loaded.Content, "Instructions truncated at 100 KiB") {
		t.Fatalf("expected LoadPersonalProjectInstruction to truncate at 100 KiB")
	}

	if runtime.GOOS == "windows" {
		return
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("keep-me\n"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if err := os.Remove(saved.Path); err != nil {
		t.Fatalf("remove personal file: %v", err)
	}
	if err := os.Symlink(outside, saved.Path); err != nil {
		t.Fatalf("symlink personal file: %v", err)
	}
	if _, ok := LoadPersonalProjectInstruction(dataDir, repo); ok {
		t.Fatalf("LoadPersonalProjectInstruction must skip symlink")
	}
	if _, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:     repo,
		DataDir: dataDir,
		Scope:   InstructionScopePersonal,
		Content: "overwrite-attempt\n",
	}); !errors.Is(err, ErrInstructionSymlink) {
		t.Fatalf("expected ErrInstructionSymlink, got %v", err)
	}
	gotOutside, _ := os.ReadFile(outside)
	if string(gotOutside) != "keep-me\n" {
		t.Fatalf("outside target modified: %q", string(gotOutside))
	}
}

func TestSharedInstructionEmptyPlumeMDRoundTrip(t *testing.T) {
	repo := t.TempDir()
	initTestGitRepo(t, repo)

	plumePath := filepath.Join(repo, "PLUME.md")
	agentsPath := filepath.Join(repo, "AGENTS.md")
	if err := os.WriteFile(plumePath, nil, 0o644); err != nil {
		t.Fatalf("create empty PLUME.md: %v", err)
	}

	// LoadProjectInstructions 仍必须跳过空白文件。
	if loaded := LoadProjectInstructions(repo); len(loaded) != 0 {
		t.Fatalf("LoadProjectInstructions 应跳过空 PLUME.md，got=%+v", loaded)
	}

	// 编辑器必须定位到空 PLUME.md 而非漂移到 AGENTS.md。
	doc, err := ReadProjectInstruction(ReadProjectInstructionInput{CWD: repo, Scope: InstructionScopeShared})
	if err != nil {
		t.Fatalf("ReadProjectInstruction failed: %v", err)
	}
	if !doc.Exists || filepath.Clean(doc.Path) != filepath.Clean(plumePath) || doc.Content != "" || doc.Fingerprint == "" {
		t.Fatalf("空 PLUME.md 应识别为已存在文件，got=%+v", doc)
	}

	// 保存内容必须回写 PLUME.md 且不创建 AGENTS.md。
	saved, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 repo,
		Scope:               InstructionScopeShared,
		Content:             "# Project Rules\nKeep tests green.\n",
		ExpectedFingerprint: doc.Fingerprint,
	})
	if err != nil {
		t.Fatalf("SaveProjectInstruction into empty PLUME.md failed: %v", err)
	}
	if filepath.Clean(saved.Path) != filepath.Clean(plumePath) {
		t.Fatalf("期望保存到 PLUME.md，got=%q", saved.Path)
	}
	if _, err := os.Lstat(agentsPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("编辑空 PLUME.md 不应额外创建 AGENTS.md，lstat err=%v", err)
	}

	// 清空保存为纯空白后再往返读取和填回，仍应稳定锁定 PLUME.md。
	cleared, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 repo,
		Scope:               InstructionScopeShared,
		Content:             "   \n",
		ExpectedFingerprint: saved.Fingerprint,
	})
	if err != nil {
		t.Fatalf("clear PLUME.md failed: %v", err)
	}
	if loaded := LoadProjectInstructions(repo); len(loaded) != 0 {
		t.Fatalf("LoadProjectInstructions 应跳过纯空白 PLUME.md，got=%+v", loaded)
	}
	reloaded, err := ReadProjectInstruction(ReadProjectInstructionInput{CWD: repo, Scope: InstructionScopeShared})
	if err != nil || !reloaded.Exists || filepath.Clean(reloaded.Path) != filepath.Clean(plumePath) || reloaded.Fingerprint != cleared.Fingerprint {
		t.Fatalf("清空后重新读取应仍指向 PLUME.md，got=%+v err=%v", reloaded, err)
	}
	if _, err := SaveProjectInstruction(SaveProjectInstructionInput{
		CWD:                 repo,
		Scope:               InstructionScopeShared,
		Content:             "# Restored\n",
		ExpectedFingerprint: reloaded.Fingerprint,
	}); err != nil {
		t.Fatalf("往返重新保存 PLUME.md 失败：%v", err)
	}
	raw, _ := os.ReadFile(plumePath)
	if string(raw) != "# Restored\n" {
		t.Fatalf("PLUME.md 往返保存结果不匹配：%q", string(raw))
	}
}
