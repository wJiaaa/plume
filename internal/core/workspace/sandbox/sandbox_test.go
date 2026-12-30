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
