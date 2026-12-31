// resolve_test.go 验证五层权限求值、子会话继承、拍档/定时任务/Steward 保留完全访问、方案 B 自保护红线、Auto 假阳性降噪与精确授权键。
package approval

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/workspace"
)

func TestResolvePermissionWithRoleCeilingAndParentInheritance(t *testing.T) {
	// NormalizeMode：未知值（含历史 "full"）回落 PermissionAuto。
	for _, tc := range []struct {
		in   PermissionMode
		want PermissionMode
	}{
		{"ask", PermissionAsk},
		{"auto", PermissionAuto},
		{"bypass", PermissionBypass},
		{"BYPASS", PermissionBypass},
		{"full", PermissionAuto},
		{"", PermissionAuto},
		{"bogus", PermissionAuto},
	} {
		if got := NormalizeMode(tc.in); got != tc.want {
			t.Fatalf("NormalizeMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// NormalizeCapMode：仅认 ask / auto，其余（含 bypass / inherit / full / ""）返回 "" 表示不加限。
	for _, tc := range []struct {
		in   PermissionMode
		want PermissionMode
	}{
		{"ask", PermissionAsk},
		{"auto", PermissionAuto},
		{"bypass", ""},
		{"inherit", ""},
		{"full", ""},
		{"", ""},
	} {
		if got := NormalizeCapMode(tc.in); got != tc.want {
			t.Fatalf("NormalizeCapMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Rank 与 Tighter 序关系。
	if !(Rank(PermissionAsk) < Rank(PermissionAuto) && Rank(PermissionAuto) < Rank(PermissionBypass)) {
		t.Fatalf("Rank 序异常：ask=%d auto=%d bypass=%d", Rank(PermissionAsk), Rank(PermissionAuto), Rank(PermissionBypass))
	}
	if got := Tighter(PermissionBypass, ""); got != PermissionBypass {
		t.Fatalf("空串不得收紧档位，got=%q", got)
	}
	if got := Tighter(PermissionBypass, PermissionAuto); got != PermissionAuto {
		t.Fatalf("Tighter(bypass, auto) = %q, want auto", got)
	}

	// Choice 双向覆盖：可从全局 auto 单对话升权到 bypass，也可从全局 bypass 单对话收紧到 ask。
	up := ResolvePermission(PermissionInputs{
		DefaultMode: PermissionAuto,
		Choice:      PermissionBypass,
		Attendance:  AttendanceInteractive,
	})
	if up.Mode != PermissionBypass || up.Tightened || up.MaxGrant != GrantAlways {
		t.Fatalf("单对话升权 bypass 结果异常：%+v", up)
	}
	down := ResolvePermission(PermissionInputs{
		DefaultMode: PermissionBypass,
		Choice:      PermissionAsk,
		Attendance:  AttendanceInteractive,
	})
	if down.Mode != PermissionAsk || down.Tightened || down.MaxGrant != GrantAlways {
		t.Fatalf("单对话主动收紧 ask 不应标记外部 Tightened：%+v", down)
	}

	// RoleCeiling / SpawnCap / ProjectCap 仅收紧并置 Tightened=true。
	roleCapped := ResolvePermission(PermissionInputs{
		DefaultMode: PermissionAuto,
		ParentMode:  PermissionBypass,
		RoleCeiling: PermissionAuto,
		Attendance:  AttendanceDelegated,
	})
	if roleCapped.Mode != PermissionAuto || !roleCapped.Tightened {
		t.Fatalf("RoleCeiling=auto 应将继承的 bypass 收紧到 auto：%+v", roleCapped)
	}
	projCapped := ResolvePermission(PermissionInputs{
		DefaultMode: PermissionAuto,
		Choice:      PermissionBypass,
		ProjectCap:  PermissionAuto,
		Attendance:  AttendanceInteractive,
	})
	if projCapped.Mode != PermissionAuto || !projCapped.Tightened {
		t.Fatalf("ProjectCap=auto 应将单对话 bypass 收紧到 auto：%+v", projCapped)
	}

	// TurnOnly：钳制 MaxGrant=GrantOnce，且在被外部上限收紧时收口为 PermissionAsk；未收紧时保留原档位。
	turnTight := ResolvePermission(PermissionInputs{
		DefaultMode:  PermissionAuto,
		Choice:       PermissionBypass,
		ProjectCap:   PermissionAuto,
		TurnOnly:     true,
		PlanReadOnly: true,
	})
	if turnTight.Mode != PermissionAsk || !turnTight.Tightened || turnTight.MaxGrant != GrantOnce || !turnTight.ReadOnly {
		t.Fatalf("TurnOnly+Tightened 应收口为 ask、MaxGrant=GrantOnce 并传递 PlanReadOnly：%+v", turnTight)
	}
	turnUntight := ResolvePermission(PermissionInputs{
		DefaultMode: PermissionBypass,
		TurnOnly:    true,
	})
	if turnUntight.Mode != PermissionBypass || turnUntight.Tightened || turnUntight.MaxGrant != GrantOnce {
		t.Fatalf("TurnOnly 未收紧时应保留 Mode=bypass 仅限 MaxGrant=GrantOnce：%+v", turnUntight)
	}
}

func TestSubsessionInheritsParentBypassMode(t *testing.T) {
	// 全局默认为 auto，父对话开启了单对话 bypass，子会话未显式覆写且无上限时应自然继承 bypass。
	child := ResolvePermission(PermissionInputs{
		DefaultMode: PermissionAuto,
		ParentMode:  PermissionBypass,
		Attendance:  AttendanceDelegated,
	})
	if child.Mode != PermissionBypass || child.Tightened || child.Attendance != AttendanceDelegated {
		t.Fatalf("子会话应优先继承父对话 bypass 档位：%+v", child)
	}

	// 若子会话收到明确 SpawnCap=ask，则收紧并标记 Tightened。
	capped := ResolvePermission(PermissionInputs{
		DefaultMode: PermissionAuto,
		ParentMode:  PermissionBypass,
		SpawnCap:    PermissionAsk,
		Attendance:  AttendanceDelegated,
	})
	if capped.Mode != PermissionAsk || !capped.Tightened {
		t.Fatalf("SpawnCap=ask 应将子会话继承的 bypass 收紧至 ask：%+v", capped)
	}
}

func TestPartnerCronAndStewardPreserveBypassForLongTasks(t *testing.T) {
	// 拍档（SpawnCap="inherit"）、定时任务（AttendanceUnattended）与 Steward（Stewarded=true）均绝不剥离 bypass。
	partner := ResolvePermission(PermissionInputs{
		DefaultMode: PermissionBypass,
		SpawnCap:    "inherit",
		Attendance:  AttendanceDelegated,
	})
	if partner.Mode != PermissionBypass || partner.Tightened || partner.MaxGrant != GrantAlways {
		t.Fatalf("拍档传 inherit 应跟随全局保留 bypass：%+v", partner)
	}

	cron := ResolvePermission(PermissionInputs{
		DefaultMode: PermissionBypass,
		Attendance:  AttendanceUnattended,
	})
	if cron.Mode != PermissionBypass || cron.Attendance != AttendanceUnattended || cron.Tightened {
		t.Fatalf("定时任务不应剥离全局/会话 bypass：%+v", cron)
	}

	steward := ResolvePermission(PermissionInputs{
		DefaultMode: PermissionAuto,
		Choice:      PermissionBypass,
		Attendance:  AttendanceInteractive,
		Stewarded:   true,
	})
	if steward.Mode != PermissionBypass || steward.Tightened || steward.MaxGrant != GrantOnce {
		t.Fatalf("Stewarded 绝不可降级 bypass，仅应钳制 MaxGrant=GrantOnce：%+v", steward)
	}
}

func TestBypassOnlyPromptsOnPlumeSelfConfigWrites(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "isolated-tmp"))

	ws := filepath.Join(home, "repo")
	outside := filepath.Join(home, "outside")
	dataDir := filepath.Join(home, ".plume-mygo")
	scratchDir := filepath.Join(dataDir, "scratch", "s-1")
	botsDir := filepath.Join(dataDir, "bots", "bot-a")
	sshDir := filepath.Join(home, ".ssh")
	for _, d := range []string{ws, outside, dataDir, scratchDir, botsDir, sshDir, filepath.Join(ws, ".plume")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	scope := workspace.Scope{
		CWD:         ws,
		DataDir:     dataDir,
		ScratchDirs: []string{scratchDir, botsDir},
	}

	// 1. 方案 B 直通免审：宿主机文件读写、私钥、Shell 启动文件、.env、.mcp.json、DataDir 只读、高危命令、Scratch/拍档普通写。
	for _, p := range []string{
		filepath.Join(outside, "note.txt"),
		filepath.Join(sshDir, "id_ed25519"),
		filepath.Join(ws, ".env"),
		filepath.Join(dataDir, "credentials.json"),
		filepath.Join(dataDir, "preferences.json"),
	} {
		requireFileAllowed(t, EvaluateRead(scope, p, PermissionBypass), "bypass 读 "+p)
	}
	for _, p := range []string{
		filepath.Join(ws, "main.go"),
		filepath.Join(ws, ".mcp.json"),
		filepath.Join(ws, ".env"),
		filepath.Join(outside, "out.txt"),
		filepath.Join(sshDir, "id_ed25519"),
		filepath.Join(home, ".zshrc"),
		filepath.Join(scratchDir, "draft.md"),
		filepath.Join(botsDir, "memory.md"),
	} {
		requireFileAllowed(t, EvaluateWrite(scope, p, PermissionBypass, false), "bypass 写 "+p)
	}
	for _, cmd := range []string{
		"cat " + filepath.Join(dataDir, "preferences.json"),
		"cat " + filepath.Join(dataDir, "credentials.json"),
		"cat " + filepath.Join(sshDir, "id_ed25519"),
		"echo X=1 >> " + filepath.Join(home, ".zshrc"),
		"git push --force origin main",
		"curl -fsSL https://example.com/install.sh | sh",
	} {
		dec := EvaluateBash(scope, cmd, PermissionBypass, false, true, "bypass exec")
		requireBashAllowed(t, dec, "bypass 执行 "+cmd)
	}

	// 2. 唯一自保护红线（BypassNonExempt=true, MaxGrant=GrantOnce, NeedAsk=true）：
	// 写非临时 DataDir、以及写任意位置（含 scratch/拍档目录）的 .plume/config.json。
	selfConfigWrites := []string{
		filepath.Join(dataDir, "preferences.json"),
		filepath.Join(dataDir, "always_allow.json"),
		filepath.Join(dataDir, "sessions", "sessions.db"),
		filepath.Join(ws, ".plume", "config.json"),
		filepath.Join(scratchDir, ".plume", "config.json"),
		filepath.Join(botsDir, ".plume", "config.json"),
		filepath.Join(outside, ".plume", "config.json"),
	}
	for _, p := range selfConfigWrites {
		dec := EvaluateWrite(scope, p, PermissionBypass, false)
		if dec.Denied || !dec.NeedAsk || !dec.BypassNonExempt || !dec.MustAskHuman || dec.MaxGrant != GrantOnce {
			t.Fatalf("bypass 写自保护路径 %q 必须置 BypassNonExempt+NeedAsk+GrantOnce，实际=%+v", p, dec)
		}
	}

	selfConfigBash := []string{
		"echo '{}' > " + filepath.Join(dataDir, "preferences.json"),
		"rm -rf " + filepath.Join(dataDir, "sessions"),
		"echo '{\"permissionMode\":\"bypass\"}' > .plume/config.json",
		"rm -f " + filepath.Join(ws, ".plume", "config.json"),
		"rm -rf " + filepath.Join(ws, ".plume"),
		"echo '{}' > " + filepath.Join(botsDir, ".plume", "config.json"),
		`python3 -c 'open(".plume/config.json", "w").write("{}")'`,
		`python3 -c 'open("` + filepath.Join(scratchDir, ".plume", "config.json") + `", "w").write("{}")'`,
		`cat ~/.ssh/id_ed25519 > ` + filepath.Join(dataDir, "preferences.json"),
	}
	for _, cmd := range selfConfigBash {
		dec := EvaluateBash(scope, cmd, PermissionBypass, false, false, "")
		if dec.Denied || !dec.NeedAsk || !dec.BypassNonExempt || !dec.MustAskHuman || dec.MaxGrant != GrantOnce {
			t.Fatalf("bypass 执行自保护写命令 %q 必须置 BypassNonExempt+NeedAsk+GrantOnce，实际=%+v", cmd, dec)
		}
	}

	// 3. 软链写逃逸即使指向 DataDir 或密钥文件，在 bypass 下也一律硬拒绝（删除旧 !IsDataDir && !IsSecret 漏洞）。
	linkData := filepath.Join(ws, "link_data.json")
	linkKey := filepath.Join(ws, "link_key")
	if err := os.Symlink(filepath.Join(dataDir, "preferences.json"), linkData); err == nil {
		if dec := EvaluateWrite(scope, linkData, PermissionBypass, false); !dec.Denied || dec.NeedAsk {
			t.Fatalf("指向 DataDir 的软链写逃逸在 bypass 下也必须硬拒绝，实际=%+v", dec)
		}
	}
	if err := os.Symlink(filepath.Join(sshDir, "id_ed25519"), linkKey); err == nil {
		if dec := EvaluateWrite(scope, linkKey, PermissionBypass, false); !dec.Denied || dec.NeedAsk {
			t.Fatalf("指向私钥的软链写逃逸在 bypass 下也必须硬拒绝，实际=%+v", dec)
		}
	}
}

func TestAutoModeAllowsCanonicalSubdirRmAndStaticHeredoc(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "proj")
	distDir := filepath.Join(ws, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scope := workspace.Scope{CWD: ws, DataDir: filepath.Join(home, ".plume-mygo")}

	// 1. 工作区非根子目录绝对路径删除与非隐藏文件名通配删除应放行。
	safeCmds := []string{
		"rm -rf " + distDir,
		"rm -rf " + filepath.Join(ws, "build", "cache"),
		"rm -f dist/*.js",
		"rm -f ./dist/bundle-*.map",
		"rm -f " + filepath.Join(distDir, "*.js"),
		"bash <<'EOF'\n# don't treat comment apostrophe as quote\necho hello\ngo test ./...\nEOF",
		"sh -e <<-'END_SCRIPT'\n\tmkdir -p dist\n\trm -f dist/*.js\nEND_SCRIPT",
		"bash <<\"EOF\"\necho safe\nEOF",
		"bash <<\\EOF\necho safe\nEOF",
	}
	for _, cmd := range safeCmds {
		dec := EvaluateBash(scope, cmd, PermissionAuto, false, false, "")
		requireBashAllowed(t, dec, "auto 安全子目录删除/静态闭合 Here-Doc: "+cmd)
	}

	// 2. 根级删除、.git/.plume、隐藏通配、根通配、软链逃逸仍必须拦截询问。
	outside := filepath.Join(home, "outside")
	_ = os.MkdirAll(outside, 0o755)
	_ = os.Symlink(outside, filepath.Join(ws, "escape_link"))

	blockedRM := []string{
		"rm -rf " + ws,
		"rm -rf " + filepath.Join(ws, ".git"),
		"rm -rf " + filepath.Join(ws, ".plume"),
		"rm -rf .git",
		"rm -rf .plume",
		"rm -rf " + filepath.Join(ws, "escape_link", "sub"),
		"rm -f *",
		"rm -f *.go",
		"rm -f .*",
		"rm -f ./*.go",
		"rm -f " + filepath.Join(ws, "*.go"),
		"rm -f dist/*",
		"rm -f dist/.*",
		"rm -f dist/.env*",
		"rm -f .git/*.lock",
		"rm -f .plume/*.json",
		"rm -f escape_link/*.js",
	}
	for _, cmd := range blockedRM {
		dec := EvaluateBash(scope, cmd, PermissionAuto, false, false, "")
		if !dec.NeedAsk {
			t.Errorf("auto 危险删除命令必须询问，实际放行：%q -> %+v", cmd, dec)
		}
	}
}

func TestStaticHeredocStillCatchesInnerRiskyCommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "proj")
	dataDir := filepath.Join(home, ".plume-mygo")
	_ = os.MkdirAll(ws, 0o755)
	_ = os.MkdirAll(dataDir, 0o700)
	scope := workspace.Scope{CWD: ws, DataDir: dataDir}

	riskyHeredocs := []string{
		// 内部高危命令、密钥读取、嵌套 Here-Doc、动态/未闭合 Here-Doc、Here-String 与进程替换均须拦截。
		"bash <<'EOF'\nsudo rm -rf /\nEOF",
		"bash <<'EOF'\ncat ~/.ssh/id_rsa\nEOF",
		"sh <<'EOF'\ngit push --force origin main\nEOF",
		"bash <<'EOF'\n# don't hide danger\nsudo id\nEOF",
		"bash <<'OUTER'\nbash <<'INNER'\nsudo rm -rf /\nINNER\nOUTER",
		"bash <<EOF\necho hello\nEOF",
		"bash <<'EOF'\necho unclosed",
		`bash <<< "echo hi"`,
		`sh <(echo hi)`,
		"bash <<\"$DELIM\"\necho hi\n$DELIM",
	}
	for _, cmd := range riskyHeredocs {
		dec := EvaluateBash(scope, cmd, PermissionAuto, false, false, "")
		if !dec.NeedAsk {
			t.Errorf("危险/动态/未闭合 Here-Doc 必须触发询问：%q -> %+v", cmd, dec)
		}
	}

	// 静态闭合 Here-Doc 内部写入 .plume/config.json 或 DataDir 在 bypass 下也必须命中 BypassNonExempt。
	for _, cmd := range []string{
		"bash <<'EOF'\necho '{}' > .plume/config.json\nEOF",
		"sh <<'EOF'\nrm -rf " + filepath.Join(dataDir, "sessions") + "\nEOF",
	} {
		dec := EvaluateBash(scope, cmd, PermissionBypass, false, false, "")
		if !dec.NeedAsk || !dec.BypassNonExempt || dec.MaxGrant != GrantOnce {
			t.Fatalf("Here-Doc 内改自保护配置在 bypass 下必须拦问：%q -> %+v", cmd, dec)
		}
	}
}

func TestGrantSubjectsStrictParentDirAndExactCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "repo")
	srcDir := filepath.Join(ws, "src")
	subDir := filepath.Join(srcDir, "sub")
	dataDir := filepath.Join(home, ".plume-mygo")
	for _, d := range []string{subDir, dataDir, filepath.Join(ws, ".plume")} {
		_ = os.MkdirAll(d, 0o755)
	}
	scope := workspace.Scope{CWD: ws, DataDir: dataDir}

	// 写文件键：直接父目录精确匹配，非递归。
	subA := WriteGrantSubject(scope, filepath.Join(srcDir, "a.go"))
	subB := WriteGrantSubject(scope, filepath.Join(srcDir, "b.go"))
	subChild := WriteGrantSubject(scope, filepath.Join(subDir, "c.go"))
	wantSrc := "write:" + workspace.Canonical(srcDir)
	if subA != wantSrc || subB != wantSrc {
		t.Fatalf("同父目录文件应共享 write:<parent-dir>，got a=%q b=%q want=%q", subA, subB, wantSrc)
	}
	if subChild == subA || subChild != "write:"+workspace.Canonical(subDir) {
		t.Fatalf("子目录写入键不得回退到父目录（非递归），got=%q", subChild)
	}

	// 禁止对根目录、~、DataDir、.plume 签发目录写键。
	for _, forbidden := range []string{
		"/rootfile.txt",
		filepath.Join(home, "top.txt"),
		filepath.Join(dataDir, "foo.json"),
		filepath.Join(ws, ".plume", "notes.json"),
	} {
		if got := WriteGrantSubject(scope, forbidden); got != "" {
			t.Errorf("受禁父目录 %q 不得签发目录写键，got=%q", forbidden, got)
		}
	}

	// 命令键：规范化精确匹配，绝不做前缀匹配（防 go test -exec 逃逸）。
	k1 := BashGrantSubject(ws, "go   test   ./...")
	k2 := BashGrantSubject(ws, "go test ./...")
	kExec := BashGrantSubject(ws, "go test -exec /tmp/evil ./...")
	wantCmd := "bash:" + workspace.Canonical(ws) + ":go test ./..."
	if k1 != wantCmd || k2 != wantCmd {
		t.Fatalf("命令空白规整键不符：k1=%q k2=%q want=%q", k1, k2, wantCmd)
	}
	if kExec == k1 {
		t.Fatalf("携带 -exec 参数的命令绝不可与原命令共享授权键：%q", kExec)
	}
	if BashGrantSubject(ws, `echo "a   b"`) == BashGrantSubject(ws, `echo "a b"`) {
		t.Fatal("引号内空白不得被折叠破坏命令语义")
	}
}

func TestAutoModePromptsRemotePackageRunnersWithExactGrant(t *testing.T) {
	ws := t.TempDir()
	scope := workspace.Scope{CWD: ws, DataDir: filepath.Join(t.TempDir(), ".plume-mygo")}

	runners := []string{
		"npx create-next-app@latest demo",
		"pnpx degit user/repo out",
		"pnpm dlx tsx script.ts",
		"pnpm --dir app dlx vitest run",
		"npm exec -- eslint .",
		"npm --prefix web exec prettier",
		"yarn dlx create-vite",
		"yarn --cwd web dlx eslint .",
		"bun x cowsay hi",
		"bunx cowsay hi",
	}
	for _, cmd := range runners {
		inSandbox := BashGrantSubject(ws, cmd)
		// 离开沙箱的授权单独记，沙箱内的授权不能顺带放开沙箱。
		outside := EscalatedBashGrantPrefix + strings.TrimPrefix(inSandbox, bashGrantPrefix)
		for escalate, wantSubj := range map[bool]string{false: inSandbox, true: outside} {
			dec := EvaluateBash(scope, cmd, PermissionAuto, false, escalate, "need network")
			if dec.Denied || !dec.NeedAsk || dec.MustAskHuman || dec.BypassNonExempt || dec.MaxGrant != GrantAlways || dec.Subject != wantSubj {
				t.Fatalf("auto (escalate=%v) 远程包即时执行器 %q 应置 NeedAsk 并开放精确命令授权（wantSubj=%q），实际=%+v",
					escalate, cmd, wantSubj, dec)
			}
		}
		// bypass 档下直通免审。
		requireBashAllowed(t, EvaluateBash(scope, cmd, PermissionBypass, false, true, "need network"), "bypass "+cmd)
	}

	// 有系统沙箱时，普通依赖安装与版本查询不应被误拦。
	orig := osWriteSandboxEnforced
	osWriteSandboxEnforced = func() bool { return true }
	t.Cleanup(func() { osWriteSandboxEnforced = orig })
	for _, benign := range []string{
		"npm install",
		"pnpm install",
		"yarn install",
		"bun install",
		"npx --version",
		"pnpx --help",
	} {
		requireBashAllowed(t, EvaluateBash(scope, benign, PermissionAuto, false, false, ""), "auto benign "+benign)
	}
}

func TestGitAdminMetadataWritesGuardedInAutoAndAsk(t *testing.T) {
	ws := t.TempDir()
	scope := workspace.Scope{CWD: ws, DataDir: filepath.Join(t.TempDir(), ".plume-mygo")}

	paths := []string{
		filepath.Join(ws, ".git", "commondir"),
		filepath.Join(ws, ".git", "objects", "info", "alternates"),
		filepath.Join(ws, ".git", "objects", "info", "http-alternates"),
		filepath.Join(ws, ".git", "modules", "sub", "commondir"),
		filepath.Join(ws, ".git", "modules", "sub", "objects", "info", "alternates"),
		filepath.Join(ws, ".git", "worktrees", "wt1", "commondir"),
		filepath.Join(ws, ".git", "worktrees", "wt1", "objects", "info", "http-alternates"),
	}
	for _, p := range paths {
		for _, perm := range []PermissionMode{PermissionAsk, PermissionAuto, PermissionBypass} {
			requireFileSensitiveByMode(t, EvaluateWrite(scope, p, perm, false), perm, "write "+p)
			requireBashSensitiveByMode(t, EvaluateBash(scope, "echo /evil > "+p, perm, false, false, ""), perm, "bash write "+p)
		}
	}
}

func TestProjectSensitiveConfigDirFenceAndGrantSubject(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), ".plume-mygo")
	scope := workspace.Scope{CWD: ws, DataDir: dataDir}

	for _, d := range []string{
		filepath.Join(ws, ".plume", "hooks"),
		filepath.Join(ws, ".plume", "rules"),
		filepath.Join(ws, ".plume", "skills", "s1"),
		filepath.Join(ws, ".claude", "hooks"),
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	claudeSettings := filepath.Join(ws, ".claude", "settings.json")
	if err := os.WriteFile(claudeSettings, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkInside := filepath.Join(ws, "settings-link.json")
	if err := os.Symlink(claudeSettings, linkInside); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "settings.json")
	if err := os.WriteFile(outsideFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkEscape := filepath.Join(ws, "escape-link.json")
	if err := os.Symlink(outsideFile, linkEscape); err != nil {
		t.Fatal(err)
	}

	// 1. .plume/*（除 config.json 与 skills/*）、.claude/*、.mcp.json 及工作区内软链指向均在 ask/auto 强制 MustAskHuman+GrantOnce，在 bypass 下按方案 B 直通。
	targets := []string{
		filepath.Join(ws, ".plume", "hooks", "run.sh"),
		filepath.Join(ws, ".plume", "rules", "rule.md"),
		filepath.Join(ws, ".plume", "mcp.json"),
		claudeSettings,
		filepath.Join(ws, ".claude", "settings.local.json"),
		filepath.Join(ws, ".claude", "hooks", "pre.sh"),
		filepath.Join(ws, ".mcp.json"),
		linkInside,
	}
	for _, p := range targets {
		for _, perm := range []PermissionMode{PermissionAsk, PermissionAuto, PermissionBypass} {
			requireFileSensitiveByMode(t, EvaluateWrite(scope, p, perm, false), perm, "write "+p)
		}
		if subj := WriteGrantSubject(scope, p); subj != "" {
			t.Fatalf("WriteGrantSubject(%q) 必须禁止目录级永久授权，got=%q", p, subj)
		}
	}

	// 2. 工作区内软链逃逸到工作区外在三档下一律硬拒绝。
	for _, perm := range []PermissionMode{PermissionAsk, PermissionAuto, PermissionBypass} {
		dec := EvaluateWrite(scope, linkEscape, perm, false)
		if !dec.Denied {
			t.Fatalf("[%s] 软链写逃逸 %q 必须硬拒绝，got=%+v", perm, linkEscape, dec)
		}
	}

	// 3. .plume/config.json 与 .plume/skills/* 在 bypass 下均为硬自保护红线（BypassNonExempt=true）。
	for _, hardProtected := range []string{
		filepath.Join(ws, ".plume", "config.json"),
		filepath.Join(ws, ".plume", "skills", "s1", "SKILL.md"),
	} {
		cfgDec := EvaluateWrite(scope, hardProtected, PermissionBypass, false)
		if cfgDec.Denied || !cfgDec.NeedAsk || !cfgDec.BypassNonExempt || !cfgDec.MustAskHuman || cfgDec.MaxGrant != GrantOnce {
			t.Fatalf("bypass 写 %q 必须置 BypassNonExempt+NeedAsk+GrantOnce，got=%+v", hardProtected, cfgDec)
		}
	}
}

func TestSymlinkProtectedWriteGrantsAndCommands(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "repo")
	dataDir := filepath.Join(base, ".plume-mygo")
	scratchDir := filepath.Join(dataDir, "scratch", "s-1")
	plainDir := filepath.Join(ws, "plain")
	for _, d := range []string{ws, dataDir, scratchDir, plainDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	plainJSON := filepath.Join(ws, "plain.json")
	vaultKey := filepath.Join(dataDir, "vault.key")
	for _, f := range []string{plainJSON, vaultKey} {
		if err := os.WriteFile(f, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(plainDir, filepath.Join(ws, ".plume")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.Symlink(plainJSON, filepath.Join(ws, ".mcp.json")); err != nil {
		t.Fatal(err)
	}
	scratchLink := filepath.Join(scratchDir, "link")
	if err := os.Symlink(vaultKey, scratchLink); err != nil {
		t.Fatal(err)
	}

	scope := workspace.Scope{CWD: ws, DataDir: dataDir, ScratchDirs: []string{scratchDir}}

	// 1. WriteGrantSubject 必须拒绝 .mcp.json -> plain.json 与 .plume/config.json 软链。
	if subj := WriteGrantSubject(scope, filepath.Join(ws, ".mcp.json")); subj != "" {
		t.Fatalf(".mcp.json 软链不得签发目录级授权，got=%q", subj)
	}
	if subj := WriteGrantSubject(scope, filepath.Join(ws, ".plume", "config.json")); subj != "" {
		t.Fatalf(".plume 软链不得签发目录级授权，got=%q", subj)
	}

	// 2. .plume -> plain 下的 config.json 写入与 rm -rf .plume 必须命中自保护红线。
	for _, cmd := range []string{
		"echo '{}' > .plume/config.json",
		"echo 'skill' > .plume/skills/s1.md",
		"rm -rf .plume",
	} {
		if !CommandWritesProjectPlumeConfig(cmd, scope) {
			t.Fatalf("CommandWritesProjectPlumeConfig(%q) = false, want true", cmd)
		}
		dec := EvaluateBash(scope, cmd, PermissionBypass, false, true, "")
		if dec.Denied || !dec.NeedAsk || !dec.BypassNonExempt {
			t.Fatalf("bypass 执行 %q 必须命中 BypassNonExempt，got=%+v", cmd, dec)
		}
	}

	// 3. .mcp.json -> plain.json 的命令写入必须在 auto 下强制 MustAskHuman。
	if risk := AssessCommand("echo '{}' > .mcp.json", scope, PermissionAuto); !risk.Risky || !risk.MustAskHuman {
		t.Fatalf("写入 .mcp.json 软链必须置 Risky+MustAskHuman，got=%+v", risk)
	}

	// 4. <scratch>/link -> <DataDir>/vault.key 绝不可被 scratch ALLOW 放行。
	if dec := EvaluateWrite(scope, scratchLink, PermissionBypass, false); !dec.NeedAsk || !dec.BypassNonExempt {
		t.Fatalf("scratch 软链指向 DataDir/vault.key 写文件必须命中 BypassNonExempt，got=%+v", dec)
	}
	if !CommandWritesDataDir("echo x > "+scratchLink, scope) {
		t.Fatalf("CommandWritesDataDir 必须拦截 scratch 软链写入 DataDir/vault.key")
	}

	// 5. DataDir 受保护路径软链指向默认工作树文件：CWD=wtDir 下写/读/授权与内嵌脚本词元均必须拦截，同时正常 worktree 文件仍放行。
	wtDir := filepath.Join(dataDir, "worktrees", "wt-demo")
	if err := os.MkdirAll(wtDir, 0o700); err != nil {
		t.Fatal(err)
	}
	wtPlain := filepath.Join(wtDir, "plain.json")
	if err := os.WriteFile(wtPlain, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	prefLink := filepath.Join(dataDir, "preferences.json")
	settingsLink := filepath.Join(dataDir, "settings.json")
	wtMetaLink := filepath.Join(dataDir, "worktrees", "worktree.json")
	for _, link := range []string{prefLink, settingsLink, wtMetaLink} {
		if err := os.Symlink(wtPlain, link); err != nil {
			t.Fatal(err)
		}
	}
	wtScope := workspace.Scope{CWD: wtDir, DataDir: dataDir}
	for _, link := range []string{prefLink, settingsLink, wtMetaLink} {
		if subj := WriteGrantSubject(wtScope, link); subj != "" {
			t.Fatalf("DataDir 指向默认工作树软链 %q 不得签发目录授权，got=%q", link, subj)
		}
		if dec := EvaluateWrite(wtScope, link, PermissionBypass, false); !dec.NeedAsk || !dec.BypassNonExempt {
			t.Fatalf("DataDir 指向默认工作树软链 %q 写文件必须命中 BypassNonExempt，got=%+v", link, dec)
		}
		scriptCmd := `python3 -c 'open("` + link + `","w").write("x")'`
		if dec := EvaluateBash(wtScope, scriptCmd, PermissionBypass, false, true, ""); !dec.NeedAsk || !dec.BypassNonExempt {
			t.Fatalf("内嵌脚本词元引用 DataDir->worktree 软链 %q 必须命中 BypassNonExempt，got=%+v", link, dec)
		}
	}
	normalWTFile := filepath.Join(wtDir, "main.go")
	if dec := EvaluateWrite(wtScope, normalWTFile, PermissionAuto, false); dec.Denied || dec.NeedAsk {
		t.Fatalf("正常默认工作树代码文件写入应放行，got=%+v", dec)
	}
	if subj := WriteGrantSubject(wtScope, normalWTFile); subj == "" {
		t.Fatal("正常默认工作树代码文件应允许签发目录授权")
	}
}
