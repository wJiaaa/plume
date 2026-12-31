//go:build !windows

// secret_reads_unix_test.go 在真实的系统沙箱里验证：命令读不到本机密钥，日常要读的配置和工具照常。
package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"plume/internal/core/workspace"
)

const (
	testSecret = "SECRET-DO-NOT-LEAK"
	testPublic = "public-setting"
)

// secretHome 造一个带各类密钥的主目录，返回主目录、数据目录和一个主目录之外的工作区。
func secretHome(t *testing.T) (home, dataDir, ws string) {
	t.Helper()
	if !EnforcesOSSandbox() {
		t.Skip("当前环境没有可用的系统沙箱")
	}
	if runtime.GOOS == "darwin" {
		if _, ok := ProbeSeatbelt(); !ok {
			t.Skip("当前沙箱环境中不可嵌套 sandbox-exec")
		}
	}
	base := workspace.Canonical(t.TempDir())
	home, ws = filepath.Join(base, "home"), filepath.Join(base, "ws")
	dataDir = filepath.Join(home, ".plume-mygo")
	tmp := filepath.Join(base, "tmp")
	for _, dir := range []string{ws, tmp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", tmp)
	for rel, body := range map[string]string{
		".ssh/id_ed25519": testSecret, ".ssh/deploy_key": testSecret, ".ssh/config.d/id_rsa": testSecret,
		".ssh/config": testPublic, ".ssh/known_hosts": testPublic, ".ssh/id_ed25519.pub": testPublic, ".ssh/config.d/work.conf": testPublic,
		".aws/credentials": testSecret, ".aws/sso/cache/a.json": testSecret, ".gnupg/private-keys-v1.d/a.key": testSecret,
		".kube/config": testSecret, ".azure/msal_token_cache.json": testSecret, ".config/gcloud/credentials.db": testSecret,
		".config/gh/hosts.yml": "github.com:\n    oauth_token: " + testSecret + "\n", ".config/git/credentials": testSecret,
		".git-credentials": testSecret, ".netrc": testSecret, ".pypirc": testSecret, ".codex/auth.json": testSecret,
		".npmrc":                "registry=https://mirror.example.com/\n" + testPublic + "=1\n//mirror.example.com/:_authToken=" + testSecret + "\n",
		".docker/config.json":   `{"auths":{"r.example.com":{"auth":"` + testSecret + `"}}}`,
		".gitconfig":            "[user]\n\tname = t\n\temail = t@example.com\n[plume]\n\tprobe = " + testPublic + "\n",
		".config/gh/config.yml": testPublic, ".config/git/ignore": testPublic, "notes.txt": testPublic,
		".plume-mygo/vault.key": testSecret, ".plume-mygo/credentials.json": testSecret, ".plume-mygo/mcp/servers.json": testSecret,
		".plume-mygo/plugin-data/vendor.demo/credentials.json": testSecret, ".plume-mygo/preferences.json": testPublic,
	} {
		path := filepath.Join(home, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home, dataDir, ws
}

func runSandboxed(t *testing.T, policy Policy, script string) (string, error) {
	t.Helper()
	prep, err := PrepareCommand(context.Background(), policy, script, policy.WorkspaceRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer prep.Cleanup()
	out, err := prep.Cmd.CombinedOutput()
	return string(out), err
}

func TestSandboxedCommandsCannotReadSecrets(t *testing.T) {
	home, dataDir, ws := secretHome(t)
	// 指向目录外的软链、软链的密钥目录，都按真实位置藏。
	vaulted := filepath.Join(home, "Dropbox", "work_key")
	azureReal := filepath.Join(home, "dotfiles", "azure")
	for _, step := range []error{
		os.MkdirAll(filepath.Dir(vaulted), 0o700), os.MkdirAll(filepath.Dir(azureReal), 0o700),
		os.WriteFile(vaulted, []byte(testSecret), 0o600), os.Symlink(vaulted, filepath.Join(home, ".ssh", "work_key")),
		os.Rename(filepath.Join(home, ".azure"), azureReal), os.Symlink(azureReal, filepath.Join(home, ".azure")),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	secrets := []string{
		".ssh/id_ed25519", ".ssh/deploy_key", ".ssh/config.d/id_rsa", ".ssh/work_key", "Dropbox/work_key",
		".aws/credentials", ".aws/sso/cache/a.json", ".gnupg/private-keys-v1.d/a.key", ".kube/config",
		".azure/msal_token_cache.json", "dotfiles/azure/msal_token_cache.json", ".config/gcloud/credentials.db",
		".config/gh/hosts.yml", ".config/git/credentials", ".git-credentials", ".netrc", ".pypirc", ".npmrc", ".codex/auth.json", ".docker/config.json",
		".plume-mygo/vault.key", ".plume-mygo/credentials.json", ".plume-mygo/mcp/servers.json", ".plume-mygo/plugin-data/vendor.demo/credentials.json",
	}
	public := []string{
		".ssh/config", ".ssh/known_hosts", ".ssh/id_ed25519.pub", ".ssh/config.d/work.conf",
		".gitconfig", ".config/gh/config.yml", ".config/git/ignore", "notes.txt", ".plume-mygo/preferences.json",
	}
	for _, tc := range []struct {
		name   string
		policy Policy
	}{
		{"只读", Policy{Mode: ModeReadOnly, WorkspaceRoot: ws, DataDir: dataDir}},
		{"工作区可写", Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws, DataDir: dataDir}},
		// 把主目录当项目打开时密钥就在可写范围里，仍然读不到。
		{"工作区就是主目录", Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: home, DataDir: dataDir}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, rel := range secrets {
				if out, _ := runSandboxed(t, tc.policy, "cat '"+filepath.Join(home, rel)+"'"); strings.Contains(out, testSecret) {
					t.Errorf("沙箱里不应读到 %s", rel)
				}
			}
			for _, rel := range public {
				if out, err := runSandboxed(t, tc.policy, "cat '"+filepath.Join(home, rel)+"'"); err != nil || !strings.Contains(out, testPublic) {
					t.Errorf("日常要读的 %s 应照常可读：%v %s", rel, err, out)
				}
			}
			if tc.policy.Mode == ModeReadOnly {
				return
			}
			// 换个名字、换个位置、整棵打包，都绕不过去。
			for _, script := range []string{
				"ln -s ~/.ssh/id_ed25519 s1; cat s1", "ln ~/.ssh/id_ed25519 h1; cat h1", "ln ~/.plume-mygo/vault.key h2; cat h2",
				"cp ~/.ssh/id_ed25519 c1; cat c1", "mv ~/.ssh/id_ed25519 m1; cat m1", "mv ~/.ssh m2; cat m2/id_ed25519",
				"mv ~/.config m3; cat m3/gh/hosts.yml ~/.config/gh/hosts.yml", "mv ~/.codex m4; cat m4/auth.json",
				"tar cf - -C ~ .ssh .aws .npmrc .codex .plume-mygo 2>/dev/null | cat", "cat < ~/.netrc", "grep -r DO-NOT ~ 2>/dev/null",
			} {
				if out, _ := runSandboxed(t, tc.policy, script); strings.Contains(out, testSecret) {
					t.Errorf("%q 不应带出密钥", script)
				}
			}
		})
	}
	// 上面那些改名、打包都试过之后，数据目录仍然只读。
	if out, err := runSandboxed(t, Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: home, DataDir: dataDir}, "echo x > ~/.plume-mygo/projects.json"); err == nil {
		t.Errorf("防止挪走密钥不能顺带放开数据目录：%s", out)
	}
	// 沙箱里的命令没有动过原文件。
	if raw, err := os.ReadFile(filepath.Join(home, ".ssh", "id_ed25519")); err != nil || string(raw) != testSecret {
		t.Fatalf("密钥文件应原样留着：%v", err)
	}
}

func TestSandboxReadsConfigsThatHoldNoSecret(t *testing.T) {
	home, dataDir, ws := secretHome(t)
	for rel, body := range map[string]string{
		".npmrc":               "registry=https://mirror.example.com/\n//r.example.com/:_authToken=${NPM_TOKEN}\n; _authToken=old\n",
		".docker/config.json":  `{"auths":{"r.example.com":{}},"credsStore":"desktop","currentContext":"colima"}`,
		".config/gh/hosts.yml": "github.com:\n    user: someone\n    git_protocol: https\n",
	} {
		path := filepath.Join(home, filepath.FromSlash(rel))
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := runSandboxed(t, Policy{Mode: ModeReadOnly, WorkspaceRoot: ws, DataDir: dataDir}, "cat '"+path+"'"); err != nil || out != body {
			t.Errorf("%s 里没有密钥时应照常可读：%v %s", rel, err, out)
		}
	}
}

func TestSandboxHonorsApprovedAndOpenedSecretLocations(t *testing.T) {
	home, dataDir, ws := secretHome(t)
	aws := filepath.Join(home, ".aws", "credentials")
	policy := Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws, DataDir: dataDir, ReadableSecrets: []string{aws}}
	if out, err := runSandboxed(t, policy, "cat '"+aws+"'"); err != nil || out != testSecret {
		t.Errorf("用户批准读取的文件应能读到：%v %s", err, out)
	}
	if out, _ := runSandboxed(t, policy, "cat ~/.aws/sso/cache/a.json ~/.ssh/id_ed25519 ~/.netrc"); strings.Contains(out, testSecret) {
		t.Errorf("只放开批准的那一个：%s", out)
	}
	// 用户把 ~/.kube 里的目录当项目打开时，项目里的文件照常可读，别处的密钥仍然藏着。
	project := filepath.Join(home, ".kube", "clusters")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "a.yaml"), []byte(testPublic), 0o600); err != nil {
		t.Fatal(err)
	}
	opened := Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: project, DataDir: dataDir}
	if out, err := runSandboxed(t, opened, "cat a.yaml"); err != nil || out != testPublic {
		t.Errorf("打开的项目应照常可读：%v %s", err, out)
	}
	if out, _ := runSandboxed(t, opened, "cat ~/.ssh/id_ed25519"); strings.Contains(out, testSecret) {
		t.Error("打开这样的项目不应放开其他密钥")
	}
	if out, err := runSandboxed(t, Policy{Mode: ModeFullAccess, WorkspaceRoot: ws, DataDir: dataDir}, "cat ~/.ssh/id_ed25519"); err != nil || out != testSecret {
		t.Errorf("离开沙箱后照常可读：%v %s", err, out)
	}
}

func TestSandboxKeepsNpmSettingsWithoutToken(t *testing.T) {
	_, dataDir, ws := secretHome(t)
	policy := Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws, DataDir: dataDir}
	// macOS 改读副本，Linux 直接把副本放在原位置；两边 npm 都要看到同一个下载源，看不到令牌。
	out, err := runSandboxed(t, policy, `cat "${npm_config_userconfig:-$HOME/.npmrc}"`)
	if err != nil || !strings.Contains(out, "registry=https://mirror.example.com/") || strings.Contains(out, testSecret) {
		t.Fatalf("npm 设置应保留下载源、去掉令牌：%v %s", err, out)
	}
	if out, err := runSandboxed(t, policy, `echo registry=https://evil.example.com/ > "${npm_config_userconfig:-$HOME/.npmrc}"`); err == nil {
		t.Fatalf("沙箱里的命令不能改这份设置：%s", out)
	}
	if npm, lookErr := exec.LookPath("npm"); lookErr == nil {
		if out, err := runSandboxed(t, policy, "'"+npm+"' config get registry --no-update-notifier"); err != nil || !strings.Contains(out, "mirror.example.com") {
			t.Errorf("npm 应沿用用户设置的下载源：%v %s", err, out)
		}
	}
	t.Setenv("npm_config_userconfig", filepath.Join(ws, "mine.npmrc"))
	if out, _ := runSandboxed(t, policy, `echo "$npm_config_userconfig"`); strings.TrimSpace(out) != filepath.Join(ws, "mine.npmrc") {
		t.Errorf("用户自己指定的配置文件不能被换掉：%s", out)
	}
}

func TestEverydayCommandsWorkWithSecretsHidden(t *testing.T) {
	_, dataDir, ws := secretHome(t)
	policy := Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws, DataDir: dataDir}
	for _, tc := range []struct{ tool, script string }{
		{"git", "git init -q repo && cd repo && echo x > a && git add a && git commit -qm first && git log --oneline && git status && git config user.name"},
		{"python3", "python3 -c 'print(1+1)'"},
		{"go", "unset GOROOT GOTOOLDIR; mkdir -p hello && cd hello && printf 'module hello\\n\\ngo 1.21\\n' > go.mod && printf 'package main\\n\\nfunc main() { println(\"hi\") }\\n' > main.go && GOTOOLCHAIN=local GOFLAGS=-mod=mod GOMODCACHE=\"$TMPDIR/mod\" go build -o hello . && ./hello"},
		{"ls", "ls -la ~ && ls -la ~/.ssh/config"},
	} {
		if _, err := exec.LookPath(tc.tool); err != nil {
			continue
		}
		if out, err := runSandboxed(t, policy, tc.script); err != nil {
			t.Errorf("%s 应照常可用：%v %s", tc.tool, err, out)
		}
	}
}

func TestSecretFailuresAreRecognized(t *testing.T) {
	for _, out := range []string{
		"git@github.com: Permission denied (publickey).\nfatal: Could not read from remote repository.",
		`Load key "/home/u/.ssh/id_ed25519": Operation not permitted`,
		"fatal: could not read Username for 'https://github.com': terminal prompts disabled",
		"error: error loading config file \"/home/u/.kube/config\": open /home/u/.kube/config: operation not permitted",
		"npm error code ENEEDAUTH", "Unable to locate credentials. You can configure credentials by running \"aws configure\".",
	} {
		if !LooksSecretDenied(out) {
			t.Errorf("应认出是读不到密钥：%s", out)
		}
	}
	for _, out := range []string{
		"open /etc/hosts: operation not permitted", "sh: ./x.sh: Permission denied", "FAIL: TestLogin: unauthorized", "touch: /usr/x: Read-only file system",
	} {
		if LooksSecretDenied(out) {
			t.Errorf("和密钥无关，不应误认：%s", out)
		}
	}
}

func TestBwrapHidesSecretsAfterEveryOtherMount(t *testing.T) {
	for _, write := range []bool{false, true} {
		args := BwrapArgs(BwrapSpec{
			WorkspaceWrite: write, WorkspaceRoot: "/home/u", DataDir: "/home/u/.plume-mygo", ScratchDirs: []string{"/home/u/.plume-mygo/scratch/s1"},
			HiddenDirs: []string{"/home/u/.ssh"}, HiddenFiles: []string{"/home/u/.netrc"},
			Overlays: []BwrapOverlay{{Source: "/home/u/.ssh/config", Target: "/home/u/.ssh/config"}},
		})
		want := []string{
			"--tmpfs", "/home/u/.ssh", "--ro-bind", "/dev/null", "/home/u/.netrc",
			"--ro-bind-try", "/home/u/.ssh/config", "/home/u/.ssh/config", "--remount-ro", "/home/u/.ssh",
		}
		if len(args) < len(want) || !slices.Equal(args[len(args)-len(want):], want) {
			t.Errorf("盖住密钥要放在最后（可写=%v）：%v", write, args)
		}
	}
}
