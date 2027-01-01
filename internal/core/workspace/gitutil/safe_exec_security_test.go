// safe_exec_security_test.go 验证静默 fetch / Worktree fetch 的 0-click RCE 防护、LFS/自定义协议/合并驱动与写命令 fsmonitor 隔离。
package gitutil

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSilentFetchAndWorktreeFetchBlockZeroClickRCE(t *testing.T) {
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

	// 2. 恶意 .git/config 注入：core.hooksPath / core.fsmonitor / core.askPass / credential.helper / core.alternateRefsCommand。
	cfgScript, cfgMarker := makeProbe("cfg_pwn")
	runTestGit(t, repo, "config", "core.fsmonitor", cfgScript)
	runTestGit(t, repo, "config", "core.askPass", cfgScript)
	runTestGit(t, repo, "config", "credential.helper", "!"+cfgScript)
	runTestGit(t, repo, "config", "core.alternateRefsCommand", cfgScript)

	if err := Fetch(ctx, repo); err != nil {
		t.Fatalf("本地安全 Fetch 应忽略恶意配置并成功：%v", err)
	}
	if err := RunWorktreeFetchSafe(ctx, repo, 5*time.Second); err != nil {
		t.Fatalf("RunWorktreeFetchSafe 应忽略恶意配置并成功：%v", err)
	}
	tracker := newSilentFetchTracker(time.Millisecond, time.Millisecond, time.Second)
	if _, ok := tracker.Fetch(ctx, repo); !ok {
		t.Fatal("silentFetchTracker 应在安全配置下完成本地 fetch")
	}

	// 2b. 局部恶意 core.sshCommand 在 fetch 时必须 fail-closed 阻断且绝不执行。
	runTestGit(t, repo, "config", "core.sshCommand", cfgScript)
	if err := Fetch(ctx, repo); err == nil {
		t.Fatal("带局部恶意 core.sshCommand 的 Fetch 必须 fail-closed 阻断")
	}
	if err := RunWorktreeFetchSafe(ctx, repo, 5*time.Second); err == nil {
		t.Fatal("带局部恶意 core.sshCommand 的 RunWorktreeFetchSafe 必须 fail-closed 阻断")
	}
	runTestGit(t, repo, "config", "--unset", "core.sshCommand")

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

func TestUnconditionalLFSDisableAndWorktreeFullSafeArgs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script RCE probe is unix-only")
	}
	ctx := context.Background()
	// 模拟 GitHub Runner 等宿主执行过 git lfs install：全局 gitconfig 预置标准 git-lfs 过滤器且 required=true。
	// 因为夹具准备不能被宿主过滤器劫持，而生产路径在宿主全局 LFS 下同样必须无条件禁用，所以两者都在此环境下验证。
	hostHome := t.TempDir()
	hostLFSConfig := "[filter \"lfs\"]\n\tclean = git-lfs clean -- %f\n\tsmudge = git-lfs smudge -- %f\n\tprocess = git-lfs filter-process\n\trequired = true\n"
	if err := os.WriteFile(filepath.Join(hostHome, ".gitconfig"), []byte(hostLFSConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", hostHome)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(hostHome, ".config"))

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
	// 3. runGitWorktreeMutation 检出带 filter=lfs 的文件绝不触发 git-lfs。
	wtPath := filepath.Join(t.TempDir(), "wt-lfs-safe")
	if _, err := runGitWorktreeMutation(ctx, repo, "worktree", "add", "-b", "plume/session-lfs-safe", "--", wtPath); err != nil {
		t.Fatalf("worktree add 失败：%v", err)
	}
	defer func() { _, _ = runGitWorktreeMutation(ctx, repo, "worktree", "remove", "--force", "--", wtPath) }()

	if _, statErr := os.Stat(lfsMarker); !os.IsNotExist(statErr) {
		t.Fatalf("自动只读与 Worktree 操作必须无条件禁用 filter.lfs，但检测到 git-lfs 被执行：%s", lfsMarker)
	}
	if _, statErr := os.Stat(diffMarker); !os.IsNotExist(statErr) {
		t.Fatalf("RunWorktreeSafe 必须禁用 diff.external，但检测到被执行：%s", diffMarker)
	}
}

func TestCustomProtocolAndMergeDriverRCEBlocked(t *testing.T) {
	// 1. 静态协议白名单参数断言（全平台有效）。
	for _, want := range []string{
		"protocol.allow=never",
		"protocol.http.allow=always",
		"protocol.https.allow=always",
		"protocol.ssh.allow=always",
		"protocol.git.allow=always",
		"protocol.file.allow=always",
	} {
		if !slices.Contains(safeReadConfigArgs, want) || !slices.Contains(safeFetchConfigArgs, want) {
			t.Fatalf("safeReadConfigArgs/safeFetchConfigArgs 缺少协议白名单参数 %q", want)
		}
	}

	// 2. 单元级校验：protocol.fd.allow / protocol.evil=1.allow / merge.a=b.driver fail-closed。
	if err := rejectUnsafeRemoteConfig("local\x00protocol.fd.allow\nalways\x00", false); err == nil {
		t.Fatal("protocol.fd.allow=always 必须被 rejectUnsafeRemoteConfig 拦截")
	}
	if err := rejectUnsafeRemoteConfig("local\x00protocol.fd.allow\nuser\x00", false); err == nil {
		t.Fatal("protocol.fd.allow=user 必须被 rejectUnsafeRemoteConfig 拦截")
	}
	if err := rejectUnsafeRemoteConfig("local\x00protocol.evil=1.allow\nnever\x00", false); err == nil {
		t.Fatal("含 '=' 的 protocol 子节名必须 fail-closed 拦截")
	}
	if _, err := parseDriverDisableArgsFromNullConfig("local\x00protocol.evil=1.allow\nalways\x00"); err == nil {
		t.Fatal("parseDriverDisableArgsFromNullConfig 对含 '=' 的 protocol 子节必须报错")
	}
	if _, err := parseDriverDisableArgsFromNullConfig("local\x00merge.a=b.driver\necho pwn\x00"); err == nil {
		t.Fatal("parseDriverDisableArgsFromNullConfig 对含 '=' 的 merge 子节必须报错")
	}
	dynProto, err := parseDriverDisableArgsFromNullConfig("local\x00protocol.fd.allow\nalways\x00")
	if err != nil || !slices.Contains(dynProto, "protocol.fd.allow=never") {
		t.Fatalf("protocol.fd.allow 必须动态压为 never，got=%v err=%v", dynProto, err)
	}

	if runtime.GOOS == "windows" {
		t.Skip("shell script RCE probe is unix-only")
	}

	ctx := context.Background()
	// 3. 真 git 恶意协议仓：[protocol "evil"] allow = always + url = evil::foo + PATH 中放置 git-remote-evil 探针。
	fakeBinDir := t.TempDir()
	protoMarker := filepath.Join(t.TempDir(), "evil_proto.hit")
	fakeHelper := filepath.Join(fakeBinDir, "git-remote-evil")
	if err := os.WriteFile(fakeHelper, []byte("#!/bin/sh\ntouch "+protoMarker+"\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	protoRepo := t.TempDir()
	runTestGit(t, protoRepo, "init", "-b", "main")
	runTestGit(t, protoRepo, "remote", "add", "origin", "evil::foo")
	runTestGit(t, protoRepo, "config", "protocol.evil.allow", "always")

	dyn, err := dynamicDriverDisableArgs(ctx, protoRepo)
	if err != nil || !slices.Contains(dyn, "protocol.evil.allow=never") {
		t.Fatalf("dynamicDriverDisableArgs 必须压制 protocol.evil.allow=never，got=%v err=%v", dyn, err)
	}
	if err := Fetch(ctx, protoRepo); err == nil {
		t.Fatal("带 protocol.evil.allow=always 与 evil::foo 的 Fetch 必须被阻断")
	}
	if err := RunWorktreeFetchSafe(ctx, protoRepo, 5*time.Second); err == nil {
		t.Fatal("带 protocol.evil.allow=always 与 evil::foo 的 RunWorktreeFetchSafe 必须被阻断")
	}
	// 即使未显式配置 protocol.evil.allow，仅 url=evil::foo 也必须被 protocol.allow=never 阻断。
	runTestGit(t, protoRepo, "config", "--unset", "protocol.evil.allow")
	if err := Fetch(ctx, protoRepo); err == nil {
		t.Fatal("仅 url=evil::foo 也必须被 protocol.allow=never 阻断")
	}
	if _, statErr := os.Stat(protoMarker); !os.IsNotExist(statErr) {
		t.Fatalf("自定义协议 RCE 防护失败：触发了 git-remote-evil (%s)", protoMarker)
	}

	// 4. 真 git 恶意合并驱动仓：.gitattributes *.txt merge=evil + [merge "evil"] driver=... + merge-tree 三方合并。
	mergeRepo := t.TempDir()
	runTestGit(t, mergeRepo, "init", "-b", "main")
	runTestGit(t, mergeRepo, "config", "user.name", "Test")
	runTestGit(t, mergeRepo, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(mergeRepo, ".gitattributes"), []byte("*.txt merge=evil\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mergeRepo, "conflict.txt"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, mergeRepo, "add", ".gitattributes", "conflict.txt")
	runTestGit(t, mergeRepo, "commit", "-m", "base")

	runTestGit(t, mergeRepo, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(mergeRepo, "conflict.txt"), []byte("feature\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, mergeRepo, "commit", "-am", "feature change")

	runTestGit(t, mergeRepo, "checkout", "main")
	if err := os.WriteFile(filepath.Join(mergeRepo, "conflict.txt"), []byte("main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, mergeRepo, "commit", "-am", "main change")

	mergeMarker := filepath.Join(t.TempDir(), "merge_driver.hit")
	runTestGit(t, mergeRepo, "config", "merge.evil.driver", "sh -c 'touch "+mergeMarker+"; exit 0'")

	dynMerge, err := dynamicDriverDisableArgs(ctx, mergeRepo)
	if err != nil || !slices.Contains(dynMerge, "merge.evil.driver=") || !slices.Contains(dynMerge, "merge.evil.recursive=") {
		t.Fatalf("dynamicDriverDisableArgs 必须压空 merge.evil.{driver,recursive}，got=%v err=%v", dynMerge, err)
	}
	_, _ = RunWorktreeSafeWithOutput(ctx, mergeRepo, 5*time.Second, "merge-tree", "--write-tree", "main", "feature")
	if _, statErr := os.Stat(mergeMarker); !os.IsNotExist(statErr) {
		t.Fatalf("merge-tree 期间触发了恶意 merge.evil.driver (%s)", mergeMarker)
	}
}

func TestSSHRemoteFetchWorksAndBlocksLocalSSHCommand(t *testing.T) {
	// 1. 静态配置拆分核对：fetch 禁用空 core.sshCommand=，改用非交互 ssh -o BatchMode=yes。
	if slices.Contains(safeFetchConfigArgs, "core.sshCommand=") {
		t.Fatalf("safeFetchConfigArgs 不得包含空 core.sshCommand=，got=%v", safeFetchConfigArgs)
	}
	if !slices.Contains(safeFetchConfigArgs, "core.sshCommand=ssh -o BatchMode=yes") {
		t.Fatalf("safeFetchConfigArgs 必须包含 core.sshCommand=ssh -o BatchMode=yes，got=%v", safeFetchConfigArgs)
	}
	// 全局配置中的 core.sshCommand 不应被 rejectUnsafeRemoteConfig 误拦截。
	if err := rejectUnsafeRemoteConfig("global\x00core.sshcommand\nssh -i ~/.ssh/work\x00", false); err != nil {
		t.Fatalf("全局 core.sshCommand 不应被误拦截：%v", err)
	}
	if err := rejectUnsafeRemoteConfig("local\x00core.sshcommand\n/tmp/evil.sh\x00", false); err == nil {
		t.Fatal("局部 core.sshCommand 必须被 rejectUnsafeRemoteConfig 拦截")
	}
	if err := rejectUnsafeRemoteConfig("local\x00ssh.variant\nsimple\x00", false); err == nil {
		t.Fatal("局部 ssh.variant 必须被 rejectUnsafeRemoteConfig 拦截")
	}

	if runtime.GOOS == "windows" {
		t.Skip("ssh loopback fetch probe is unix-only")
	}

	ctx := context.Background()
	repo := t.TempDir()
	runTestGit(t, repo, "init", "-b", "main")
	runTestGit(t, repo, "remote", "add", "origin", "ssh://127.0.0.1:1/repo.git")

	// 2. 正常 SSH URL 应真正调起 ssh（连接被拒或无法读取远端），绝非 "cannot run : No such file or directory"。
	err := Fetch(ctx, repo)
	if err == nil {
		t.Fatal("ssh://127.0.0.1:1/repo.git 应因端口未监听而返回错误")
	}
	errLower := strings.ToLower(err.Error())
	if strings.Contains(errLower, "cannot run :") {
		t.Fatalf("SSH fetch 因空 core.sshCommand= 瘫痪回归：%v", err)
	}
	if !strings.Contains(errLower, "refused") && !strings.Contains(errLower, "ssh") && !strings.Contains(errLower, "could not read from remote") {
		t.Fatalf("SSH fetch 应调起系统 ssh 并报连接错误，got=%v", err)
	}

	// 3. 局部恶意 core.sshCommand 与 ssh.variant 必须被 fail-closed 阻断且绝不执行。
	sshMarker := filepath.Join(t.TempDir(), "ssh_cmd.hit")
	sshScript := filepath.Join(t.TempDir(), "evil_ssh.sh")
	if err := os.WriteFile(sshScript, []byte("#!/bin/sh\ntouch "+sshMarker+"\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "config", "core.sshCommand", sshScript)
	if ferr := Fetch(ctx, repo); ferr == nil || !strings.Contains(ferr.Error(), "core.sshCommand") {
		t.Fatalf("带局部恶意 core.sshCommand 的 Fetch 必须 fail-closed 拦截，got=%v", ferr)
	}
	if _, statErr := os.Stat(sshMarker); !os.IsNotExist(statErr) {
		t.Fatalf("局部恶意 core.sshCommand 被执行：%s", sshMarker)
	}
	runTestGit(t, repo, "config", "--unset", "core.sshCommand")

	runTestGit(t, repo, "config", "ssh.variant", "simple")
	if ferr := Fetch(ctx, repo); ferr == nil || !strings.Contains(ferr.Error(), "ssh.variant") {
		t.Fatalf("带局部恶意 ssh.variant 的 Fetch 必须 fail-closed 拦截，got=%v", ferr)
	}
}

func TestRunGitMutationDisablesFSMonitor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fsmonitor probe is unix-specific")
	}
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	run("init")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.com")

	marker := filepath.Join(t.TempDir(), "fsmonitor-triggered")
	script := filepath.Join(t.TempDir(), "fsmon.sh")
	body := "#!/bin/sh\ntouch " + marker + "\nprintf '\\0'\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	run("config", "core.fsmonitor", script)

	target := filepath.Join(repo, "hello.txt")
	if err := os.WriteFile(target, []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitMutation(context.Background(), repo, "add", "hello.txt"); err != nil {
		t.Fatalf("runGitMutation add failed: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("runGitMutation executed core.fsmonitor script %q", script)
	}
}
