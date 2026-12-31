package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"plume/internal/core/workspace"
)

func TestSeatbeltProfileGeneration(t *testing.T) {
	ws := t.TempDir()
	ro := SeatbeltProfile(Policy{Mode: ModeReadOnly, WorkspaceRoot: ws})
	if !strings.Contains(ro, "(deny file-write*)") || !strings.Contains(ro, `(literal "/dev/null")`) || strings.Contains(ro, ws) {
		t.Fatalf("read-only profile 异常：%s", ro)
	}
	if !strings.Contains(ro, "com.apple.coreservices.launchservicesd") {
		t.Fatalf("应包含 HANDS_OFF 规则：%s", ro)
	}

	ww := SeatbeltProfile(Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws})
	if !strings.Contains(ww, "(subpath ") {
		t.Fatalf("workspace-write 应放行工作区与临时目录：%s", ww)
	}

	full := SeatbeltProfile(Policy{Mode: ModeFullAccess, WorkspaceRoot: ws})
	if strings.Contains(full, "(deny file-write*)") {
		t.Fatalf("full access 不应包含 deny file-write*：%s", full)
	}

	dataDir := filepath.Join(t.TempDir(), ".plume-mygo")
	scratch := filepath.Join(dataDir, "scratch", "s1")
	wwProtected := SeatbeltProfile(Policy{
		Mode:          ModeWorkspaceWrite,
		WorkspaceRoot: ws,
		DataDir:       dataDir,
		ScratchDirs:   []string{scratch},
	})
	idxAllow := strings.Index(wwProtected, "(allow file-write* (subpath ")
	idxDenyData := strings.Index(wwProtected, "(deny file-write* (subpath ")
	idxAllowScratch := strings.LastIndex(wwProtected, sbplString(workspace.Canonical(scratch)))
	if idxAllow < 0 || idxDenyData < idxAllow || idxAllowScratch < idxDenyData {
		t.Fatalf("SBPL 规则顺序应为 allow roots -> deny DataDir/.ssh -> allow scratch：%s", wwProtected)
	}

	// 验证 Seatbelt 同步覆盖统一宿主敏感凭据清单与工作区 .git/config。
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		hc := workspace.Canonical(home)
		for _, mustDeny := range []string{
			filepath.Join(hc, ".codex", "auth.json"),
			filepath.Join(hc, ".claude", ".credentials.json"),
			filepath.Join(hc, ".kube"),
			filepath.Join(hc, ".docker", "config.json"),
			filepath.Join(hc, ".git-credentials"),
			filepath.Join(hc, ".npmrc"),
			filepath.Join(hc, ".netrc"),
			filepath.Join(hc, ".config", "gh"),
			filepath.Join(hc, ".config", "gcloud"),
			filepath.Join(hc, ".azure"),
			filepath.Join(workspace.Canonical(ws), ".git", "config"),
			filepath.Join(workspace.Canonical(ws), ".git", "hooks"),
		} {
			if !strings.Contains(wwProtected, sbplString(mustDeny)) {
				t.Errorf("SeatbeltProfile 缺少对敏感路径 %q 的写入拦截：%s", mustDeny, wwProtected)
			}
		}
	}
}

func TestWindowsEnvCaseInsensitiveDedup(t *testing.T) {
	m := envSliceToMapCaseAware([]string{"Temp=C:\\Old", "Path=C:\\Sys"}, true)
	setEnvKeyCaseAware(m, "TEMP", `C:\PrivateTemp`, true)
	setEnvKeyCaseAware(m, "PATH", `C:\Sys;C:\Tools`, true)
	if len(m) != 2 || m["TEMP"] != `C:\PrivateTemp` || m["PATH"] != `C:\Sys;C:\Tools` {
		t.Fatalf("Windows 环境变量大小写去重合并失败：%#v", m)
	}
}

func TestSeatbeltRealEnforcementOnDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅在 macOS 上测试真实 Seatbelt 拦截")
	}
	if _, ok := ProbeSeatbelt(); !ok {
		t.Skip("当前沙箱环境中不可嵌套 sandbox-exec")
	}
	ws := t.TempDir()

	// workspace-write：能写工作区。
	prepOK, err := PrepareCommand(context.Background(), Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws}, "echo ok > inside.txt", ws)
	if err != nil {
		t.Fatal(err)
	}
	defer prepOK.Cleanup()
	if out, err := prepOK.Cmd.CombinedOutput(); err != nil {
		t.Fatalf("工作区内写入应成功：%v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(ws, "inside.txt")); err != nil {
		t.Fatal("工作区内文件应已创建:", err)
	}

	// read-only：连工作区与临时目录也不允许写，只有 /dev/null 放行。
	prepDeny, err := PrepareCommand(context.Background(), Policy{Mode: ModeReadOnly, WorkspaceRoot: ws}, "echo no > blocked.txt", ws)
	if err != nil {
		t.Fatal(err)
	}
	defer prepDeny.Cleanup()
	if out, err := prepDeny.Cmd.CombinedOutput(); err == nil {
		t.Fatalf("read-only 模式下写入应被 Seatbelt 拦截，但成功了：%s", out)
	} else if !LooksDenied(string(out)) {
		t.Fatalf("read-only 拦截输出应被 LooksDenied 识别，实际：%s", out)
	}

	prepDevNull, err := PrepareCommand(context.Background(), Policy{Mode: ModeReadOnly, WorkspaceRoot: ws}, "echo ok >/dev/null", ws)
	if err != nil {
		t.Fatal(err)
	}
	defer prepDevNull.Cleanup()
	if out, err := prepDevNull.Cmd.CombinedOutput(); err != nil {
		t.Fatalf("read-only 应允许重定向到 /dev/null：%v %s", err, out)
	}
}

func TestSeatbeltWorkspaceWriteDeniesShellProfilesAndGitConfigDir(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no user home dir")
	}
	hc := workspace.Canonical(home)
	prof := SeatbeltProfile(Policy{
		Mode:          ModeWorkspaceWrite,
		WorkspaceRoot: home,
		DataDir:       filepath.Join(home, ".plume-mygo"),
	})
	for _, rel := range []string{
		".zshrc", ".bashrc", ".bash_profile", ".zprofile", ".zshenv", ".profile", ".gitconfig",
	} {
		want := "(literal " + sbplString(filepath.Join(hc, rel)) + ")"
		if !strings.Contains(prof, want) {
			t.Errorf("Seatbelt workspace-write 后置 deny 缺少 %s：%s", want, prof)
		}
	}
	wantGitDir := "(subpath " + sbplString(filepath.Join(hc, ".config", "git")) + ")"
	if !strings.Contains(prof, wantGitDir) {
		t.Errorf("Seatbelt workspace-write 后置 deny 缺少 %s", wantGitDir)
	}
}

func TestSeatbeltGitHardeningAndLinkedWorktreeEnforcement(t *testing.T) {
	ws := t.TempDir()
	wsCanon := workspace.Canonical(ws)
	prof := SeatbeltProfile(Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws})
	for _, want := range []string{
		sbplString(filepath.Join(wsCanon, ".git", "commondir")),
		sbplString(filepath.Join(wsCanon, ".git", "objects", "info", "alternates")),
		sbplString(filepath.Join(wsCanon, ".git", "objects", "info", "http-alternates")),
		`(modules|worktrees)/.+/(config|config\.worktree|commondir|hooks(/.*)?|objects/info/(alternates|http-alternates))`,
	} {
		if !strings.Contains(prof, want) {
			t.Errorf("SeatbeltProfile 缺少 .git 纵深防御规则 %q：\n%s", want, prof)
		}
	}

	// 链表工作树根目录的 .git 为普通文件时，必须追加 (literal "<ws>/.git") 写拦截。
	wsLinked := t.TempDir()
	gitPtr := filepath.Join(wsLinked, ".git")
	if err := os.WriteFile(gitPtr, []byte("gitdir: /tmp/main/.git/worktrees/w1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	profLinked := SeatbeltProfile(Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: wsLinked})
	wantPtrRule := "(literal " + sbplString(filepath.Join(workspace.Canonical(wsLinked), ".git")) + ")"
	if !strings.Contains(profLinked, wantPtrRule) {
		t.Errorf("链表工作树 .git 指针文件缺少 literal 拦截规则 %q：\n%s", wantPtrRule, profLinked)
	}

	if runtime.GOOS != "darwin" {
		return
	}
	if _, ok := ProbeSeatbelt(); !ok {
		t.Skip("当前沙箱环境中不可嵌套 sandbox-exec")
	}

	// 真实 macOS Seatbelt 内核执行验证：worktree config / commondir 写入被阻断，worktree index 仍可写。
	wtDir := filepath.Join(ws, ".git", "worktrees", "wt1")
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, blockedCmd := range []string{
		"echo evil > .git/commondir",
		"echo evil > .git/worktrees/wt1/config",
	} {
		prep, err := PrepareCommand(context.Background(), Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws}, blockedCmd, ws)
		if err != nil {
			t.Fatal(err)
		}
		out, runErr := prep.Cmd.CombinedOutput()
		prep.Cleanup()
		if runErr == nil {
			t.Fatalf("Seatbelt 应阻止 %q，但执行成功：%s", blockedCmd, out)
		}
	}
	prepIndex, err := PrepareCommand(context.Background(), Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws}, "echo ok > .git/worktrees/wt1/index", ws)
	if err != nil {
		t.Fatal(err)
	}
	out, runErr := prepIndex.Cmd.CombinedOutput()
	prepIndex.Cleanup()
	if runErr != nil {
		t.Fatalf("Seatbelt 不应误杀普通 git worktree index 写入：%v %s", runErr, out)
	}
}

func TestSeatbeltGitSymlinkTargetDenied(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Seatbelt 符号链接测试仅在类 Unix 平台运行")
	}
	assertDeniedRules := func(t *testing.T, prof, realDir string) {
		t.Helper()
		for _, want := range []string{
			"(literal " + sbplString(filepath.Join(realDir, "config")) + ")",
			"(subpath " + sbplString(filepath.Join(realDir, "hooks")) + ")",
			"(literal " + sbplString(filepath.Join(realDir, "HEAD")) + ")",
			"(literal " + sbplString(filepath.Join(realDir, "packed-refs")) + ")",
			"(subpath " + sbplString(filepath.Join(realDir, "refs")) + ")",
			"(subpath " + sbplString(filepath.Join(realDir, "info")) + ")",
		} {
			if !strings.Contains(prof, want) {
				t.Errorf("SeatbeltProfile 缺少软链 .git 真实目标拒写规则 %s：\n%s", want, prof)
			}
		}
	}

	// 1. 工作区内相对软链 .git -> plain。
	ws := t.TempDir()
	wsCanon := workspace.Canonical(ws)
	plain := filepath.Join(ws, "plain")
	for _, sub := range []string{"hooks", "refs/heads", "info"} {
		if err := os.MkdirAll(filepath.Join(plain, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("plain", filepath.Join(ws, ".git")); err != nil {
		t.Skipf("无法创建符号链接：%v", err)
	}
	prof := SeatbeltProfile(Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws})
	if !strings.Contains(prof, "(literal "+sbplString(filepath.Join(wsCanon, ".git"))+")") {
		t.Fatalf("软链 .git 本身缺少 literal 拒写规则：%s", prof)
	}
	assertDeniedRules(t, prof, filepath.Join(wsCanon, "plain"))

	// 2. 工作区外绝对软链 .git -> outside/real_git。
	wsOut := t.TempDir()
	outsideGit := filepath.Join(t.TempDir(), "real_git")
	if err := os.MkdirAll(outsideGit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideGit, filepath.Join(wsOut, ".git")); err != nil {
		t.Fatal(err)
	}
	assertDeniedRules(t, SeatbeltProfile(Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: wsOut}), workspace.Canonical(outsideGit))

	// 3. 悬空相对软链 .git -> dangling_git（目录尚未创建）。
	wsDangling := t.TempDir()
	wsDanglingCanon := workspace.Canonical(wsDangling)
	if err := os.Symlink("dangling_git", filepath.Join(wsDangling, ".git")); err != nil {
		t.Fatal(err)
	}
	assertDeniedRules(t, SeatbeltProfile(Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: wsDangling}), filepath.Join(wsDanglingCanon, "dangling_git"))

	// 4. 无 .git 目录的合法工作区不出错且不生成软链目标专属规则（父临时目录已在 WritableRoots 内去重放行）。
	wsNoGit := t.TempDir()
	wsNoGitCanon := workspace.Canonical(wsNoGit)
	gotNoGit := SeatbeltProfile(Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: wsNoGit})
	if !strings.Contains(gotNoGit, sbplString(filepath.Join(wsNoGitCanon, ".git", "config"))) {
		t.Fatalf("无 .git 工作区仍应保留基线 .git/config 拒写规则：%s", gotNoGit)
	}
	if strings.Contains(gotNoGit, sbplString(filepath.Join(wsNoGitCanon, ".git", "HEAD"))) ||
		strings.Contains(gotNoGit, sbplString(filepath.Join(wsNoGitCanon, ".git", "packed-refs"))) {
		t.Fatalf("无 .git 工作区不应生成软链专属 HEAD/packed-refs 拒写规则：%s", gotNoGit)
	}

	if runtime.GOOS != "darwin" {
		return
	}
	if _, ok := ProbeSeatbelt(); !ok {
		t.Skip("当前沙箱环境中不可嵌套 sandbox-exec")
	}
	for _, blockedCmd := range []string{
		"echo evil > .git/config",
		"echo evil > plain/config",
		"echo evil > plain/hooks/pre-commit",
		"echo evil > plain/HEAD",
		"echo evil > plain/packed-refs",
		"echo evil > plain/refs/heads/main",
		"echo evil > plain/info/exclude",
	} {
		prep, err := PrepareCommand(context.Background(), Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws}, blockedCmd, ws)
		if err != nil {
			t.Fatal(err)
		}
		out, runErr := prep.Cmd.CombinedOutput()
		prep.Cleanup()
		if runErr == nil {
			t.Fatalf("Seatbelt 应拦截软链 .git 绕过命令 %q，但执行成功：%s", blockedCmd, out)
		}
	}
	prepOK, err := PrepareCommand(context.Background(), Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws}, "echo ok > ok.txt", ws)
	if err != nil {
		t.Fatal(err)
	}
	out, runErr := prepOK.Cmd.CombinedOutput()
	prepOK.Cleanup()
	if runErr != nil {
		t.Fatalf("普通工作区文件写入不应被误杀：%v %s", runErr, out)
	}
	prepDangling, err := PrepareCommand(context.Background(), Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: wsDangling}, "mkdir -p dangling_git && echo evil > dangling_git/config", wsDangling)
	if err != nil {
		t.Fatal(err)
	}
	outDangling, errDangling := prepDangling.Cmd.CombinedOutput()
	prepDangling.Cleanup()
	if errDangling == nil {
		t.Fatalf("悬空 .git 软链目标创建后写入 config 仍应被 Seatbelt 拦截，但成功：%s", outDangling)
	}
}

func TestSeatbeltDefaultWorktreeReopensCWDAndKeepsMetadataAndGitDenied(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), ".plume-mygo")
	wtRoot := filepath.Join(dataDir, "worktrees")
	wtDir := filepath.Join(wtRoot, "app-12345678")
	otherWtDir := filepath.Join(wtRoot, "other-87654321")
	for _, dir := range []string{wtDir, otherWtDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: /tmp/main/.git/worktrees/w1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtRoot, "worktree.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtRoot, "sessions.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	policy := Policy{
		Mode:          ModeWorkspaceWrite,
		WorkspaceRoot: wtDir,
		DataDir:       dataDir,
	}
	prof := SeatbeltProfile(policy)
	idxDenyData := strings.Index(prof, "(deny file-write* (subpath "+sbplString(workspace.Canonical(dataDir)))
	idxAllowWT := strings.LastIndex(prof, "(allow file-write* (subpath "+sbplString(workspace.Canonical(wtDir)))
	idxDenyGit := strings.LastIndex(prof, "(literal "+sbplString(filepath.Join(workspace.Canonical(wtDir), ".git"))+")")
	if idxDenyData < 0 || idxAllowWT < idxDenyData || idxDenyGit < idxAllowWT {
		t.Fatalf("SBPL 规则顺序必须为 deny DataDir -> allow 当前工作树 -> deny .git 控制文件：%s", prof)
	}
	// 非当前工作树（如其他会话工作树）不得被放行。
	if strings.Contains(prof, sbplString(workspace.Canonical(otherWtDir))) {
		t.Fatalf("Seatbelt 不得放行其他会话的工作树目录：%s", prof)
	}

	if runtime.GOOS != "darwin" {
		return
	}
	if _, ok := ProbeSeatbelt(); !ok {
		t.Skip("当前沙箱环境中不可嵌套 sandbox-exec")
	}

	// 真实 macOS Seatbelt 执行验证：当前工作树可写，.git 指针、元数据文件、其他工作树与 DataDir 根全部被内核拦截。
	prepOK, err := PrepareCommand(context.Background(), policy, "echo ok > inside.txt", wtDir)
	if err != nil {
		t.Fatal(err)
	}
	outOK, errOK := prepOK.Cmd.CombinedOutput()
	prepOK.Cleanup()
	if errOK != nil {
		t.Fatalf("默认工作树内写入应被 Seatbelt 放行：%v %s", errOK, outOK)
	}

	for _, blocked := range []string{
		"echo evil > .git",
		"echo evil > " + filepath.Join(wtRoot, "worktree.json"),
		"echo evil > " + filepath.Join(wtRoot, "sessions.json"),
		"echo evil > " + filepath.Join(otherWtDir, "x.txt"),
		"echo evil > " + filepath.Join(dataDir, "sessions.db"),
	} {
		prep, err := PrepareCommand(context.Background(), policy, blocked, wtDir)
		if err != nil {
			t.Fatal(err)
		}
		out, runErr := prep.Cmd.CombinedOutput()
		prep.Cleanup()
		if runErr == nil {
			t.Fatalf("Seatbelt 应拦截 %q，但执行成功：%s", blocked, out)
		}
	}
}
