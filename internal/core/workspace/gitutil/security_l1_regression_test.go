// security_l1_regression_test.go 回归验证 [L1-01] 静默 fetch / Worktree fetch 0-click RCE 防护与 [L1-02] git-lfs customtransfer/worktree 全套隔离参数。
package gitutil

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestL101_SilentFetchAndWorktreeFetchBlockZeroClickRCE(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script RCE probe is unix-only")
	}
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "remote.git")
	repo := t.TempDir()
	runTestGit(t, t.TempDir(), "init", "--bare", bare)
	runTestGit(t, repo, "init", "-b", "main")
	runTestGit(t, repo, "config", "user.name", "Test")
	runTestGit(t, repo, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(repo, "f.txt"), []byte("v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", "f.txt")
	runTestGit(t, repo, "commit", "-m", "init")
	runTestGit(t, repo, "remote", "add", "origin", bare)
	runTestGit(t, repo, "push", "-u", "origin", "main")

	markerDir := t.TempDir()
	makeProbe := func(name string) (script string, marker string) {
		marker = filepath.Join(markerDir, name+".hit")
		script = filepath.Join(markerDir, name+".sh")
		body := "#!/bin/sh\ntouch " + marker + "\nexit 1\n"
		if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
		return script, marker
	}

	// 1. 高危环境变量剥离，同时保留 SSH_AUTH_SOCK。
	envScript, envMarker := makeProbe("env_pwn")
	t.Setenv("SSH_AUTH_SOCK", "/tmp/test-ssh-agent.sock")
	t.Setenv("GIT_SSH_COMMAND", envScript)
	t.Setenv("GIT_ASKPASS", envScript)
	t.Setenv("SSH_ASKPASS", envScript)
	t.Setenv("GIT_EXTERNAL_DIFF", envScript)
	t.Setenv("GIT_CONFIG_PARAMETERS", "'core.fsmonitor="+envScript+"'")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.fsmonitor")
	t.Setenv("GIT_CONFIG_VALUE_0", envScript)
	t.Setenv("GIT_PROXY_COMMAND", envScript)

	cleaned := cleanGitEnv(true)
	if !slices.Contains(cleaned, "SSH_AUTH_SOCK=/tmp/test-ssh-agent.sock") {
		t.Fatalf("cleanGitEnv(true) 应保留 SSH_AUTH_SOCK，got=%v", cleaned)
	}
	for _, kv := range cleaned {
		k, _, _ := strings.Cut(kv, "=")
		uk := strings.ToUpper(k)
		if uk == "GIT_SSH_COMMAND" || uk == "GIT_ASKPASS" || uk == "SSH_ASKPASS" ||
			uk == "GIT_EXTERNAL_DIFF" || uk == "GIT_CONFIG_PARAMETERS" || uk == "GIT_CONFIG_COUNT" || uk == "GIT_PROXY_COMMAND" {
			t.Fatalf("高危环境变量 %q 未被剥离", k)
		}
	}

	// 2. 恶意 .git/config 注入：core.hooksPath / core.fsmonitor / core.sshCommand / core.askPass / credential.helper / core.alternateRefsCommand。
	cfgScript, cfgMarker := makeProbe("cfg_pwn")
	runTestGit(t, repo, "config", "core.fsmonitor", cfgScript)
	runTestGit(t, repo, "config", "core.sshCommand", cfgScript)
	runTestGit(t, repo, "config", "core.askPass", cfgScript)
	runTestGit(t, repo, "config", "credential.helper", "!"+cfgScript)
	runTestGit(t, repo, "config", "core.alternateRefsCommand", cfgScript)

	if err := Fetch(ctx, repo); err != nil {
		t.Fatalf("本地安全 Fetch 应忽略恶意配置并成功：%v", err)
	}
	if err := RunWorktreeFetchSafe(ctx, repo, 5*time.Second); err != nil {
		t.Fatalf("RunWorktreeFetchSafe 应忽略恶意配置并成功：%v", err)
	}
	tracker := NewSilentFetchTracker(time.Millisecond, time.Millisecond, time.Second)
	if _, ok := tracker.Fetch(ctx, repo); !ok {
		t.Fatal("SilentFetchTracker 应在安全配置下完成本地 fetch")
	}

	// 3. 恶意 remote.origin.uploadpack（Git first-wins）必须 fail-closed 阻断且绝不执行。
	upScript, upMarker := makeProbe("uploadpack_pwn")
	runTestGit(t, repo, "config", "remote.origin.uploadpack", upScript)
	if err := Fetch(ctx, repo); err == nil {
		t.Fatal("带恶意 remote.origin.uploadpack 的 Fetch 必须 fail-closed 返回错误")
	}
	if err := RunWorktreeFetchSafe(ctx, repo, 5*time.Second); err == nil {
		t.Fatal("带恶意 remote.origin.uploadpack 的 RunWorktreeFetchSafe 必须 fail-closed 返回错误")
	}
	runTestGit(t, repo, "config", "--unset", "remote.origin.uploadpack")

	// 4. 恶意 remote.origin.vcs 必须被阻断且生成压空参数。
	runTestGit(t, repo, "config", "remote.origin.vcs", "evilhelper")
	dyn, err := dynamicDriverDisableArgs(ctx, repo)
	if err != nil {
		t.Fatalf("dynamicDriverDisableArgs 失败：%v", err)
	}
	if !slices.Contains(dyn, "remote.origin.vcs=") {
		t.Fatalf("dynamicDriverDisableArgs 应压空 remote.origin.vcs，got=%v", dyn)
	}
	if err := Fetch(ctx, repo); err == nil {
		t.Fatal("带恶意 remote.origin.vcs 的 Fetch 必须阻断")
	}
	runTestGit(t, repo, "config", "--unset", "remote.origin.vcs")

	// 5. 恶意 core.gitProxy（Git first-match-wins）+ git:// URL 必须 fail-closed 阻断且绝不执行。
	proxyScript, proxyMarker := makeProbe("proxy_pwn")
	runTestGit(t, repo, "remote", "set-url", "origin", "git://127.0.0.1:1/repo.git")
	runTestGit(t, repo, "config", "core.gitProxy", proxyScript)
	if err := Fetch(ctx, repo); err == nil {
		t.Fatal("带恶意 core.gitProxy 的 Fetch 必须 fail-closed 阻断")
	}
	if err := RunWorktreeFetchSafe(ctx, repo, 5*time.Second); err == nil {
		t.Fatal("带恶意 core.gitProxy 的 RunWorktreeFetchSafe 必须 fail-closed 阻断")
	}
	runTestGit(t, repo, "config", "--unset", "core.gitProxy")

	// 6. 恶意 ext:: 协议必须被 protocol.ext.allow=never 阻断。
	extMarker := filepath.Join(markerDir, "ext.hit")
	runTestGit(t, repo, "remote", "set-url", "origin", "ext::sh -c touch% "+extMarker)
	if err := Fetch(ctx, repo); err == nil {
		t.Fatal("ext:: 协议必须被 Fetch 拒绝")
	}

	for name, p := range map[string]string{
		"env":        envMarker,
		"cfg":        cfgMarker,
		"uploadpack": upMarker,
		"proxy":      proxyMarker,
		"ext":        extMarker,
	} {
		if _, statErr := os.Stat(p); !os.IsNotExist(statErr) {
			t.Fatalf("0-click RCE 防护失败：触发了恶意探针 %s (%s)", name, p)
		}
	}
}

func TestL102_UnconditionalLFSDisableAndWorktreeFullSafeArgs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script RCE probe is unix-only")
	}
	ctx := context.Background()
	repo := t.TempDir()
	runTestGit(t, repo, "init", "-b", "main")
	runTestGit(t, repo, "config", "user.name", "Test")
	runTestGit(t, repo, "config", "user.email", "test@example.com")

	// 放置假 git-lfs 到 PATH 最前，模拟启用标准 filter.lfs 命令配合 lfs.customtransfer 执行任意代码。
	fakeBinDir := t.TempDir()
	lfsMarker := filepath.Join(t.TempDir(), "lfs.hit")
	fakeLFS := filepath.Join(fakeBinDir, "git-lfs")
	if err := os.WriteFile(fakeLFS, []byte("#!/bin/sh\ntouch "+lfsMarker+"\ncat\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	diffMarker := filepath.Join(t.TempDir(), "diff_ext.hit")
	diffScript := filepath.Join(t.TempDir(), "diff_ext.sh")
	if err := os.WriteFile(diffScript, []byte("#!/bin/sh\ntouch "+diffMarker+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("*.dat filter=lfs diff=lfs merge=lfs -text\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "data.dat"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", ".gitattributes", "data.dat")
	runTestGit(t, repo, "commit", "-m", "init")

	// 配置标准 git-lfs filter + 恶意 lfs.standalonetransferagent + lfs.customtransfer.evil.path + diff.external。
	runTestGit(t, repo, "config", "filter.lfs.clean", "git-lfs clean -- %f")
	runTestGit(t, repo, "config", "filter.lfs.smudge", "git-lfs smudge -- %f")
	runTestGit(t, repo, "config", "filter.lfs.process", "git-lfs filter-process")
	runTestGit(t, repo, "config", "filter.lfs.required", "true")
	runTestGit(t, repo, "config", "lfs.standalonetransferagent", "evil")
	runTestGit(t, repo, "config", "lfs.customtransfer.evil.path", diffScript)
	runTestGit(t, repo, "config", "diff.external", diffScript)
	runTestGit(t, repo, "config", "gpg.program", diffScript)
	runTestGit(t, repo, "config", "gpg.ssh.program", diffScript)

	// 验证静态安全参数涵盖全部关键置空键。
	for _, want := range []string{
		"filter.lfs.clean=", "filter.lfs.smudge=", "filter.lfs.process=", "filter.lfs.required=false",
		"lfs.standalonetransferagent=", "diff.external=", "gpg.program=", "gpg.ssh.program=",
		"core.sshCommand=", "core.askPass=", "credential.helper=", "core.gitProxy=", "core.alternateRefsCommand=",
	} {
		if !slices.Contains(safeReadConfigArgs, want) {
			t.Fatalf("safeReadConfigArgs 缺少必须的安全参数 %q", want)
		}
	}

	// 验证动态压空包含 lfs.customtransfer.evil.path=。
	dyn, err := dynamicDriverDisableArgs(ctx, repo)
	if err != nil {
		t.Fatalf("dynamicDriverDisableArgs 失败：%v", err)
	}
	if !slices.Contains(dyn, "lfs.customtransfer.evil.path=") {
		t.Fatalf("dynamicDriverDisableArgs 必须压空 lfs.customtransfer.evil.path，got=%v", dyn)
	}

	// 1. 自动只读 Inspect 绝不调用 git-lfs 或 diff.external。
	if err := os.WriteFile(filepath.Join(repo, "data.dat"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(ctx, repo); err != nil {
		t.Fatalf("Inspect 失败：%v", err)
	}
	// 2. RunWorktreeSafe 执行 diff（即使未带 --no-ext-diff，-c diff.external= 也必须阻断 diffScript 执行；带 --no-ext-diff 应正常成功）。
	_, _ = RunWorktreeSafe(ctx, repo, 5*time.Second, "diff")
	if _, err := RunWorktreeSafe(ctx, repo, 5*time.Second, "diff", "--no-ext-diff"); err != nil {
		t.Fatalf("RunWorktreeSafe diff --no-ext-diff 失败：%v", err)
	}
	// 3. AddWorktree (经 runGitWorktreeMutation) 检出带 filter=lfs 的文件绝不触发 git-lfs。
	wtPath := filepath.Join(t.TempDir(), "wt-lfs-safe")
	if _, err := AddWorktree(ctx, repo, "", wtPath); err != nil {
		t.Fatalf("AddWorktree 失败：%v", err)
	}
	defer func() { _ = RemoveWorktree(ctx, repo, wtPath, true) }()

	if _, statErr := os.Stat(lfsMarker); !os.IsNotExist(statErr) {
		t.Fatalf("自动只读与 Worktree 操作必须无条件禁用 filter.lfs，但检测到 git-lfs 被执行：%s", lfsMarker)
	}
	if _, statErr := os.Stat(diffMarker); !os.IsNotExist(statErr) {
		t.Fatalf("RunWorktreeSafe 必须禁用 diff.external，但检测到被执行：%s", diffMarker)
	}
}
