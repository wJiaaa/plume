package approval

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/workspace"
)

// withoutOSSandbox 模拟 Windows：系统不能拦住工作区外的写入，也不是 Linux 缺 bubblewrap。
func withoutOSSandbox(t *testing.T) {
	t.Helper()
	origEnforced, origMissing := osWriteSandboxEnforced, osSandboxMissing
	osWriteSandboxEnforced, osSandboxMissing = func() bool { return false }, func() bool { return false }
	t.Cleanup(func() { osWriteSandboxEnforced, osSandboxMissing = origEnforced, origMissing })
}

func projectCodeFixture(t *testing.T) workspace.Scope {
	t.Helper()
	_, ws, _, scope := modeFixture(t)
	for _, rel := range []string{"build.py", "build.js", "build.ps1", "gradlew.bat", "pkg/__init__.py", "docs/readme.txt", "package.json"} {
		p := filepath.Join(ws, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return scope
}

func TestAutoAsksBeforeRunningProjectScriptsWithoutOSSandbox(t *testing.T) {
	scope := projectCodeFixture(t)
	outside := filepath.ToSlash(filepath.Join(filepath.Dir(scope.CWD), "tools", "gen.py"))

	runsScripts := []string{
		"python build.py", "python3 -u tools/gen.py --fast", "py -3 build.py", "python.exe build.py", "python -m pytest",
		"python " + filepath.ToSlash(filepath.Join(scope.CWD, "build.py")),
		"node build.js", "node --test", "ruby x.rb", "perl x.pl", "php x.php", "deno run x.ts", "tsx x.ts",
		"bash build.sh", "sh ./build.sh", "bash -e scripts/ci.sh", "source ./env.sh", ". ./env.sh",
		"powershell -File build.ps1", "pwsh -NoProfile -ExecutionPolicy Bypass -File .\\build.ps1", `powershell -Command ".\build.ps1"`,
		"npm install", "npm ci", "npm test", "npm run build", "npm.cmd run build", "pnpm i", "yarn", "yarn build", "bun install", "bun run dev",
		"pip install -e .", "pytest -v", "uv run x.py", "make", "make test",
		"./build.sh", "./gradlew build", `.\gradlew.bat build`, "gradlew.bat build", "node_modules/.bin/vite build", ".venv/Scripts/python.exe x.py",
		"./node --version", "source .env", `iex "npm test"`, "iex (Get-Content build.ps1 -Raw)", "Import-Module .\\tools.psm1",
		"cmd /c gradlew.bat", "cmd //c build.cmd", "Start-Process python -ArgumentList build.py", "start build.cmd",
		// 前面有别的命令、换了目录、套了包装、接了管道，都不影响判断。
		"cd web && npm run build", "CI=1 npm test", "timeout 60 npm test", "bash -c 'npm test'", "npm test 2>&1 | tail -20",
		"for f in *.py; do python $f; done", "(npm test)", "Get-ChildItem *.py | ForEach-Object { python $_ }", "$out = python build.py",
		"cat build.py | python", "python < build.py",
		// 写在命令里的代码又去加载项目里的脚本。
		`python -c "import build"`, `python -c "from pkg import x"`, `python -c "exec(open('build.py').read())"`, `node -e "require('./build')"`,
		"python - <<'PY'\nimport build\nPY", "cat > a.txt <<'EOF'\nhi\nEOF\nnpm test", "echo '<<EOF'\nnpm test\nEOF", "bash <<'EOF'\nnpm test\nEOF",
	}
	unrelated := []string{
		// 看文件、git、编译，以及不碰项目脚本的内联代码和工作区外的脚本。
		"ls -la", "git status", "git commit -m x", "go build ./...", "go version", "cargo build", "mkdir -p out && cp a.txt out/",
		"python --version", "node -v", "npm --version", "npm ls", "npm view react version", "npm config get registry", "yarn --version", "pip list", "make --version",
		`python -c "print(1)"`, `node -e "console.log(1)"`, `python -c "import json; print(json.load(open('package.json')))"`,
		"python - <<'PY'\nimport json\nprint(1)\nPY",
		"git commit -F - <<'EOF'\nmake the build pass\nnpm install 说明\nEOF", "cat > notes.md <<EOF\npython build.py\nEOF",
		"python " + outside, "bash -c 'echo hi'", "powershell -Command Get-ChildItem", "awk '{print $1}' docs/readme.txt",
		"$files = Get-ChildItem; $files.Count", "code build.py", "notepad build.py",
		"start https://example.com/a/b", "start docs/readme.txt", "[IO.File]::ReadAllText('docs/readme.txt')", "test -f ./build.sh && echo yes",
	}
	check := func(t *testing.T, wantScripts bool) {
		t.Helper()
		for _, escalate := range []bool{false, true} {
			for _, cmd := range runsScripts {
				if dec := EvaluateBash(scope, cmd, PermissionAuto, false, escalate, ""); wantScripts && (!dec.NeedAsk || dec.Denied || dec.Reason == "") {
					t.Errorf("%q 会运行项目里的脚本，应先问一次（提权=%v），实际=%+v", cmd, escalate, dec)
				}
			}
			for _, cmd := range unrelated {
				if dec := EvaluateBash(scope, cmd, PermissionAuto, false, escalate, ""); dec.NeedAsk && (wantScripts || !escalate) {
					t.Errorf("%q 不运行项目脚本，不应打扰（提权=%v），实际=%+v", cmd, escalate, dec)
				}
			}
		}
	}

	// macOS 和装了 bubblewrap 的 Linux 有系统沙箱，照旧直接在沙箱里运行。
	orig := osWriteSandboxEnforced
	t.Cleanup(func() { osWriteSandboxEnforced = orig })
	osWriteSandboxEnforced = func() bool { return true }
	for _, cmd := range []string{"python build.py", "npm install", "make test", "bash build.sh"} {
		requireBashAllowed(t, EvaluateBash(scope, cmd, PermissionAuto, false, false, ""), "有系统沙箱时运行 "+cmd)
	}

	withoutOSSandbox(t)
	check(t, true)

	// 另外两档不变：完全访问不问，请求批准本来就逐条问。
	requireBashAllowed(t, EvaluateBash(scope, "python build.py", PermissionBypass, false, false, ""), "完全访问运行脚本")
	if dec := EvaluateBash(scope, "python build.py", PermissionAsk, false, false, ""); dec.Sandbox != SandboxReadOnly || !dec.NeedAsk {
		t.Fatalf("请求批准的判法不变，实际=%+v", dec)
	}
}

func TestProjectScriptApprovalCanBeRemembered(t *testing.T) {
	scope := projectCodeFixture(t)
	withoutOSSandbox(t)

	for _, cmd := range []string{"python build.py", "npm install", "make test", "bash build.sh", "powershell -NoProfile -File build.ps1"} {
		plain := EvaluateBash(scope, cmd, PermissionAuto, false, false, "")
		if plain.MaxGrant != GrantAlways || !strings.HasPrefix(plain.Subject, EscalatedBashGrantPrefix) || plain.MustAskHuman {
			t.Fatalf("%q 应能选「以后不再问」，并按没有沙箱来记，实际=%+v", cmd, plain)
		}
		// 带不带提权参数，在没有沙箱的电脑上是同一件事，记住一次就够。
		if esc := EvaluateBash(scope, cmd, PermissionAuto, false, true, "要联网"); esc.Subject != plain.Subject {
			t.Fatalf("%q 提权与否应共用一条授权，普通=%q，提权=%q", cmd, plain.Subject, esc.Subject)
		}
	}
	if a, b := EvaluateBash(scope, "python build.py", PermissionAuto, false, false, ""), EvaluateBash(scope, "python build.py --force", PermissionAuto, false, false, ""); a.Subject == b.Subject {
		t.Fatalf("授权只对一模一样的命令有效，实际都是 %q", a.Subject)
	}
	// 一条命令里还有别的动作时只能放行这一次。
	for _, cmd := range []string{"cd web && npm test", "bash -c 'npm test'", "npm test | tee out.txt"} {
		if dec := EvaluateBash(scope, cmd, PermissionAuto, false, false, ""); !dec.NeedAsk || dec.MaxGrant != GrantOnce || dec.Subject != "" {
			t.Fatalf("%q 不能记成长期授权，实际=%+v", cmd, dec)
		}
	}
}
