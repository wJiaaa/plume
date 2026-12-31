package approval

import (
	"path/filepath"
	"slices"
	"testing"

	"plume/internal/core/workspace"
)

func requireReadOnly(t *testing.T, want bool, commands ...string) {
	t.Helper()
	for _, cmd := range commands {
		if got := IsReadOnlyCommand(cmd); got != want {
			t.Errorf("IsReadOnlyCommand(%q) = %v，期望 %v", cmd, got, want)
		}
	}
}

func TestReadOnlyCommandTrustsOnlySystemPrograms(t *testing.T) {
	// 仓库里可以放一个名叫 ls 的脚本，所以带路径的程序只认系统目录。
	requireReadOnly(t, false,
		"./ls", "./cat README.md", "bin/git status", "/tmp/x/ls", "~/bin/ls", "../ls",
		"./node --version", "cd sub && ./ls", "cat a.txt | ./grep x", "(./ls)", "./cd sub && ls",
		"/usr/bin/../../tmp/x/ls", `.\git.exe status`,
	)
	requireReadOnly(t, true,
		"ls -la", "git status", "node --version", "/bin/ls", "/usr/bin/git status",
		"/usr/local/bin/rg foo", "/opt/homebrew/bin/jq . a.json", "(cd sub && ls)",
	)

	// 风险识别仍按程序名匹配，换成完整路径不能躲过去。
	ws := t.TempDir()
	scope := workspace.Scope{CWD: ws, DataDir: filepath.Join(t.TempDir(), "data")}
	if risk := AssessCommand("/bin/rm -rf /", scope, PermissionAuto); !risk.Risky {
		t.Fatalf("带完整路径的 rm 仍应判为高风险，实际=%+v", risk)
	}
	for _, readOnly := range []bool{false, true} {
		dec := EvaluateBash(scope, "./ls", PermissionAsk, readOnly, false, "")
		if !dec.NeedAsk && !dec.Denied {
			t.Fatalf("仓库自带的 ./ls 不能免审批执行（计划模式=%v），实际=%+v", readOnly, dec)
		}
	}
}

func TestReadOnlyCommandKeepsEnvironmentSecretsPrivate(t *testing.T) {
	requireReadOnly(t, false,
		"printenv", "printenv OPENAI_API_KEY", "echo $OPENAI_API_KEY", `echo "key: ${GITHUB_TOKEN}"`,
		"printf %s $DB_PASSWORD", "echo ${!OPENAI_API_KEY}", "echo ${ANTHROPIC_API_KEY:0:8}",
		"grep $AWS_SECRET_ACCESS_KEY a.txt", "ls | grep $npm_token", "echo ${(P)name}",
		"ps eww", "ps auxe", "ps -E", "cat /proc/self/environ", "cat /proc/1/environ",
		"jq -n env", "jq -n '$ENV.OPENAI_API_KEY'", "yq -n 'env(GITHUB_TOKEN)'", "yq -n 'strenv(X)'",
		"write-output $env:OPENAI_API_KEY", "get-childitem env:", "get-content Env:PATH",
	)
	requireReadOnly(t, true,
		"printenv PATH", "printenv HOME LANG", "echo $HOME", `echo "${PWD}/src"`, "ls $GOPATH/src",
		"grep '$API_KEY' main.go", `grep "\$API_KEY" main.go`, "grep API_KEY .", "ps aux", "ps -ef",
		"jq .env package.json", "jq '.environment' a.json", "cat environ.txt",
	)
}

func TestReadOnlyGitCommandRejectsProgramLaunchingOptions(t *testing.T) {
	requireReadOnly(t, false,
		"git --git-dir=evil.git status", "git --git-dir evil.git status", "git --work-tree=. status",
		"git --namespace x status", "git -p log", "git -C $DIR status", "git -C ~other status",
		"git diff --ext-diff", "git show --textconv", "git log -p --ext-d", "git diff --submodule=diff",
		"git status --ignore-submodules=none", "git ls-files --recurse-submodules",
		"git cat-file --filters HEAD:a.txt", "git diff --outp=/tmp/x", "git remote show origin",
	)
	requireReadOnly(t, true,
		"git status -s", "git --no-pager log -5", "git -C sub status", "git diff --text", "git diff --stat HEAD~1",
		"git log --oneline --relative", "git rev-list --filter=blob:none --count HEAD",
		"git diff --ignore-submodules", "git diff --ignore-submodules=all", "git remote -v", "git remote get-url origin",
	)
}

func TestReadOnlyGitDirsCoversEveryPossibleDirectory(t *testing.T) {
	ws := workspace.Canonical(t.TempDir())
	sub, deep := filepath.Join(ws, "sub"), filepath.Join(ws, "sub", "deep")
	for _, tc := range []struct {
		cmd  string
		want []string
		ok   bool
	}{
		{"ls -la", nil, true},
		{"git status", []string{ws}, true},
		{"git -C sub status", []string{sub}, true},
		{"git -C sub -C deep status", []string{deep}, true},
		// cd 可能失败，也可能在子 Shell 里，所以切换前后的目录都要算。
		{"cd sub && git status", []string{ws, sub}, true},
		{"(cd sub; ls); git log", []string{ws, sub}, true},
		{"cd - && git status", nil, false},
		{"cd $DIR && git status", nil, false},
		{"cd $DIR && ls", nil, true},
	} {
		got, ok := ReadOnlyGitDirs(tc.cmd, ws)
		if ok != tc.ok || (ok && !slices.Equal(got, tc.want)) {
			t.Errorf("ReadOnlyGitDirs(%q) = %v, %v，期望 %v, %v", tc.cmd, got, ok, tc.want, tc.ok)
		}
	}
}
