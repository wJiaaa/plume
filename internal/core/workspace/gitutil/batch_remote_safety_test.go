package gitutil

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initTestRepoWithOrigin(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "a.txt")
	run("commit", "-m", "init")
	run("remote", "add", "origin", "https://example.invalid/repo.git")
	return dir
}

func TestSafeReadBatchCachesDynamicDriverArgs(t *testing.T) {
	dir := initTestRepoWithOrigin(t)
	ctx := WithSafeReadBatch(context.Background())

	first, err := resolveBatchDriverDisableArgs(ctx, dir)
	if err != nil {
		t.Fatalf("first resolve failed: %v", err)
	}

	// 在批次内追加恶意 filter 配置：同一批次应命中缓存，新上下文必须重新读取并压空。
	cmd := exec.Command("git", "config", "filter.evil.smudge", "echo pwned")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git config failed: %v\n%s", err, string(out))
	}

	second, err := resolveBatchDriverDisableArgs(ctx, dir)
	if err != nil {
		t.Fatalf("second resolve failed: %v", err)
	}
	if len(second) != len(first) {
		t.Fatalf("batch cache miss: first=%v second=%v", first, second)
	}

	fresh, err := resolveBatchDriverDisableArgs(context.Background(), dir)
	if err != nil {
		t.Fatalf("fresh resolve failed: %v", err)
	}
	joined := strings.Join(fresh, " ")
	if !strings.Contains(joined, "filter.evil.smudge=") {
		t.Fatalf("fresh resolve should disable new filter driver, got %q", joined)
	}
}

func TestRemoteOpsBlockUnsafeLocalConfig(t *testing.T) {
	cases := []struct {
		name  string
		key   string
		value string
		op    func(ctx context.Context, root string) error
	}{
		{
			name:  "pull_local_ssh_command",
			key:   "core.sshCommand",
			value: "touch pwned_ssh",
			op:    Pull,
		},
		{
			name:  "pull_git_proxy",
			key:   "core.gitProxy",
			value: "touch pwned_proxy",
			op:    Pull,
		},
		{
			name:  "push_receivepack",
			key:   "remote.origin.receivepack",
			value: "touch pwned_receivepack",
			op:    Push,
		},
		{
			name:  "pull_uploadpack",
			key:   "remote.origin.uploadpack",
			value: "touch pwned_uploadpack",
			op:    Pull,
		},
		{
			name:  "push_ext_protocol",
			key:   "protocol.ext.allow",
			value: "always",
			op:    Push,
		},
		{
			name:  "pull_local_credential_helper",
			key:   "credential.helper",
			value: "!touch pwned_cred",
			op:    Pull,
		},
		{
			name:  "push_scoped_local_credential_helper",
			key:   "credential.https://example.invalid.helper",
			value: "!touch pwned_scoped_cred",
			op:    Push,
		},
		{
			name:  "pull_local_askpass",
			key:   "core.askPass",
			value: "/tmp/pwned_askpass.sh",
			op:    Pull,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := initTestRepoWithOrigin(t)
			cmd := exec.Command("git", "config", tc.key, tc.value)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git config %s failed: %v\n%s", tc.key, err, string(out))
			}
			err := tc.op(context.Background(), dir)
			if err == nil {
				t.Fatalf("expected unsafe config %s to be blocked", tc.key)
			}
			if !strings.Contains(err.Error(), "blocked") {
				t.Fatalf("expected security block error for %s, got: %v", tc.key, err)
			}
		})
	}
}

func TestRemoteOpsDisableLFSAndHooksAndPreserveStdPackValues(t *testing.T) {
	// 1. 验证 safeRemoteBaseConfigArgs 静态压空 LFS、hooks、GPG 与子模块递归。
	joined := strings.Join(safeRemoteBaseConfigArgs, " ")
	for _, want := range []string{
		"filter.lfs.smudge=",
		"filter.lfs.clean=",
		"filter.lfs.process=",
		"lfs.standalonetransferagent=",
		"gpg.program=",
		"gpg.ssh.program=",
		"core.hooksPath=",
		"submodule.recurse=false",
		"fetch.recurseSubmodules=false",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("safeRemoteBaseConfigArgs missing %q: %s", want, joined)
		}
	}

	// 2. 验证 dangerousExecEnvKeys 覆盖 GIT_ALLOW_PROTOCOL 与 GIT_SSH_VARIANT。
	for _, envKey := range []string{"GIT_ALLOW_PROTOCOL", "GIT_SSH_VARIANT"} {
		if _, ok := dangerousExecEnvKeys[envKey]; !ok {
			t.Fatalf("dangerousExecEnvKeys missing %q", envKey)
		}
	}

	// 3. 验证合法标准值 remote.origin.uploadpack=git-upload-pack / receivepack=git-receive-pack 在远端模式下不被压空。
	raw := "local\x00remote.origin.uploadpack\ngit-upload-pack\x00local\x00remote.origin.receivepack\ngit-receive-pack\x00"
	if err := rejectUnsafeRemoteConfig(raw, false); err != nil {
		t.Fatalf("standard pack values should pass validation, got: %v", err)
	}
	dyn, err := parseDriverDisableArgs(raw, true)
	if err != nil {
		t.Fatalf("parseDriverDisableArgs failed: %v", err)
	}
	dynJoined := strings.Join(dyn, " ")
	if strings.Contains(dynJoined, "remote.origin.uploadpack=") || strings.Contains(dynJoined, "remote.origin.receivepack=") {
		t.Fatalf("standard uploadpack/receivepack must not be overwritten empty: %q", dynJoined)
	}

	// 4. 验证 submodule/unknown scope 下的局部危险配置也被 fail-closed 拦截。
	for _, scope := range []string{"submodule", "unknown"} {
		subRaw := scope + "\x00core.sshcommand\ntouch pwn\x00"
		if err := rejectUnsafeRemoteConfig(subRaw, false); err == nil || !strings.Contains(err.Error(), "blocked") {
			t.Fatalf("scope %q core.sshCommand must be blocked, got: %v", scope, err)
		}
	}
}

func TestFreshSafeReadBatchIgnoresParentCache(t *testing.T) {
	dir := initTestRepoWithOrigin(t)
	parent := WithSafeReadBatch(context.Background())
	if _, err := resolveBatchDriverDisableArgs(parent, dir); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "config", "filter.fresh.smudge", "echo pwned")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git config failed: %v\n%s", err, string(out))
	}
	freshCtx := WithFreshSafeReadBatch(parent)
	got, err := resolveBatchDriverDisableArgs(freshCtx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(got, " "), "filter.fresh.smudge=") {
		t.Fatalf("WithFreshSafeReadBatch should bypass parent cache and see new filter: %v", got)
	}
}

// TestRemoteOpsAllowAppleBundledKeychainHelper 校验苹果自带 Git 随附的钥匙串助手不会让拉取和推送失败，同名的仓库局部配置与其他取值仍被拦截。
func TestRemoteOpsAllowAppleBundledKeychainHelper(t *testing.T) {
	for _, tc := range []struct {
		scope, key, val string
		blocked         bool
	}{
		{"unknown", "credential.helper", "osxkeychain", false},
		{"global", "credential.helper", "osxkeychain", false},
		{"unknown", "credential.helper", "!touch pwned", true},
		{"unknown", "credential.helper", "/tmp/osxkeychain", true},
		{"unknown", "credential.https://example.invalid.helper", "osxkeychain", true},
		{"local", "credential.helper", "osxkeychain", true},
		{"worktree", "credential.helper", "osxkeychain", true},
	} {
		raw := tc.scope + "\x00" + tc.key + "\n" + tc.val + "\x00"
		if err := rejectUnsafeRemoteConfig(raw, true); (err != nil) != tc.blocked {
			t.Errorf("来源 %s 的 %s=%q：应拦截=%v，实际 err=%v", tc.scope, tc.key, tc.val, tc.blocked, err)
		}
	}
}

// TestPushAndPullWorkWithDefaultGitConfig 校验在本机默认 Git 配置下，正常仓库能真正推送和拉取。
func TestPushAndPullWorkWithDefaultGitConfig(t *testing.T) {
	bare := t.TempDir()
	dir := initTestRepoWithOrigin(t)
	for _, args := range [][]string{
		{"init", "--bare", bare},
		{"remote", "set-url", "origin", bare},
		{"push", "-u", "origin", "HEAD"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--allow-empty", "-m", "next"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v：%v\n%s", args, err, out)
		}
	}
	if err := Push(context.Background(), dir); err != nil {
		t.Fatalf("推送失败：%v", err)
	}
	if _, ahead, _ := upstreamDistance(context.Background(), dir); ahead != 0 {
		t.Fatalf("推送后仍领先远端 %d 个提交", ahead)
	}
	if err := Pull(context.Background(), dir); err != nil {
		t.Fatalf("拉取失败：%v", err)
	}
}
