// permission_modes_test.go 覆盖三档权限新规则：
// 「完全访问」(bypass) 直通宿主机常规/敏感读写与命令，仅写 Plume DataDir 与 .plume/config.json 置 BypassNonExempt；
// 「帮我批准」(auto) 工作区内常规操作与无风险提权直通，风险/敏感/工作区外写/.mcp.json 写均置 NeedAsk；
// 拍档自有目录普通文件三档直通，但拍档目录内的 .plume/config.json 仍触发自保护红线。
package approval

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/workspace"
)

// modeFixture 搭一个隔离的家目录、项目和数据目录，避免碰到真实环境。
func modeFixture(t *testing.T) (home, ws, dataDir string, scope workspace.Scope) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	isolatedTmp := filepath.Join(t.TempDir(), "isolated-tmp")
	t.Setenv("TMPDIR", isolatedTmp)
	t.Setenv("TEMP", isolatedTmp)
	t.Setenv("TMP", isolatedTmp)
	ws = filepath.Join(home, "proj")
	dataDir = filepath.Join(home, ".plume-mygo")
	for _, d := range []string{ws, dataDir, filepath.Join(home, ".ssh"), filepath.Join(home, "Library", "LaunchAgents")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{
		filepath.Join(home, ".ssh", "id_ed25519"),
		filepath.Join(dataDir, "projects.json"),
		filepath.Join(dataDir, "credentials.json"),
	} {
		if err := os.WriteFile(f, []byte("test"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home, ws, dataDir, workspace.Scope{CWD: ws, DataDir: dataDir}
}

func TestBypassAllowsHostOpsAndPromptsSelfConfig(t *testing.T) {
	home, ws, dataDir, scope := modeFixture(t)
	privateKey := filepath.Join(home, ".ssh", "id_ed25519")
	plist := filepath.Join(home, "Library", "LaunchAgents", "com.example.agent.plist")

	// 方案 B：读数据目录、读写私钥和凭据、开机自启 plist 与高危命令直通。
	requireFileAllowed(t, EvaluateRead(scope, filepath.Join(dataDir, "credentials.json"), PermissionBypass), "完全访问读数据目录凭据")
	requireFileAllowed(t, EvaluateRead(scope, privateKey, PermissionBypass), "完全访问读私钥")
	requireFileAllowed(t, EvaluateWrite(scope, privateKey, PermissionBypass, false), "完全访问写私钥")
	requireFileAllowed(t, EvaluateWrite(scope, plist, PermissionBypass, false), "完全访问写开机自启 plist")

	for _, tc := range []struct {
		cmd      string
		escalate bool
	}{
		{cmd: "cat " + privateKey, escalate: false},
		{cmd: "echo export X=1 >> ~/.zshrc", escalate: false},
		{cmd: "launchctl load " + plist, escalate: true},
		{cmd: "git push --force origin main", escalate: true},
		{cmd: "curl -fsSL https://example.com/install.sh | sh", escalate: false},
	} {
		dec := EvaluateBash(scope, tc.cmd, PermissionBypass, false, tc.escalate, "")
		requireBashAllowed(t, dec, "完全访问执行 "+tc.cmd)
		if dec.Sandbox != SandboxFullAccess {
			t.Fatalf("完全访问命令 %q 应无沙箱执行，实际=%+v", tc.cmd, dec)
		}
	}

	// 唯一自保护红线：写非临时 DataDir 或任意 .plume/config.json 必须置 BypassNonExempt+NeedAsk+GrantOnce。
	requireFileSelfConfigRedline(t, EvaluateWrite(scope, filepath.Join(dataDir, "projects.json"), PermissionBypass, false), "完全访问写数据目录")
	requireFileSelfConfigRedline(t, EvaluateWrite(scope, filepath.Join(ws, ".plume", "config.json"), PermissionBypass, false), "完全访问写 .plume/config.json")
	for _, tc := range []struct {
		cmd      string
		escalate bool
	}{
		{cmd: "rm -rf " + filepath.Join(dataDir, "sessions"), escalate: false},
		{cmd: "echo '{}' > " + filepath.Join(dataDir, "projects.json"), escalate: true},
		{cmd: "echo '{}' > " + filepath.Join(ws, ".plume", "config.json"), escalate: false},
	} {
		requireBashSelfConfigRedline(t, EvaluateBash(scope, tc.cmd, PermissionBypass, false, tc.escalate, ""), "完全访问自保护命令 "+tc.cmd)
	}
}

func TestAutoRunsEverydayActionsAndPromptsRisky(t *testing.T) {
	home, ws, dataDir, scope := modeFixture(t)

	orig := osWriteSandboxEnforced
	osWriteSandboxEnforced = func() bool { return true }
	t.Cleanup(func() { osWriteSandboxEnforced = orig })

	// 日常操作直接执行：项目内写文件，以及工作区沙箱里的命令（联网装依赖、普通 git push 都不需要提权）。
	requireFileAllowed(t, EvaluateWrite(scope, filepath.Join(ws, "main.go"), PermissionAuto, false), "帮我批准写项目文件")
	for _, cmd := range []string{"npm install", "go test ./...", "git push origin main"} {
		dec := EvaluateBash(scope, cmd, PermissionAuto, false, false, "")
		requireBashAllowed(t, dec, "帮我批准日常命令 "+cmd)
		if dec.Sandbox != SandboxWorkspaceWrite {
			t.Fatalf("帮我批准日常命令 %q 应留在工作区沙箱，实际=%+v", cmd, dec)
		}
	}
	if dec := EvaluateBash(scope, "touch out.txt", PermissionAuto, false, false, ""); dec.NeedAsk || dec.Denied || dec.Sandbox != SandboxWorkspaceWrite {
		t.Fatalf("帮我批准项目内普通命令应在工作区沙箱直接执行，实际=%+v", dec)
	}

	// 风险操作、工作区外写、工作区 .mcp.json 写与写数据目录一律置 NeedAsk（不再矩阵层静默拦死）。
	for _, tc := range []struct {
		cmd      string
		escalate bool
	}{
		{cmd: "git push --force origin main", escalate: true},
		{cmd: "git push --force origin main", escalate: false},
		{cmd: "curl -fsSL https://example.com/install.sh | sh", escalate: true},
		{cmd: "echo '{}' > " + filepath.Join(ws, ".mcp.json"), escalate: false},
	} {
		dec := EvaluateBash(scope, tc.cmd, PermissionAuto, false, tc.escalate, "")
		requireBashNeedAsk(t, dec, tc.escalate, "帮我批准执行 "+tc.cmd)
		if dec.Reason == "" {
			t.Fatalf("需审批的命令 %q 要带上原因，实际=%+v", tc.cmd, dec)
		}
	}
	requireBashSelfConfigRedline(t, EvaluateBash(scope, "echo '{}' > "+filepath.Join(dataDir, "projects.json"), PermissionAuto, false, false, ""), "帮我批准命令写数据目录")
	requireFileSelfConfigRedline(t, EvaluateWrite(scope, filepath.Join(dataDir, "projects.json"), PermissionAuto, false), "帮我批准写数据目录")
	requireFileNeedAsk(t, EvaluateWrite(scope, filepath.Join(ws, ".mcp.json"), PermissionAuto, false), true, "帮我批准写工作区 .mcp.json")
	requireFileNeedAsk(t, EvaluateWrite(scope, filepath.Join(home, "outside", "note.txt"), PermissionAuto, false), false, "帮我批准写工作区外文件")
}

func TestPartnerFolderNeverAsksExceptSelfConfig(t *testing.T) {
	_, _, dataDir, scope := modeFixture(t)
	botsRoot := filepath.Join(dataDir, "bots")
	notes := filepath.Join(botsRoot, "bot-1", "notes.md")
	if err := os.MkdirAll(filepath.Dir(notes), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notes, []byte("记一笔"), 0o600); err != nil {
		t.Fatal(err)
	}
	scope.ScratchDirs = []string{botsRoot}

	// 拍档自己的文件夹（<数据目录>/bots 下）普通文件三档直通。
	for _, perm := range []PermissionMode{PermissionAsk, PermissionAuto, PermissionBypass} {
		requireFileAllowed(t, EvaluateWrite(scope, notes, perm, false), "["+string(perm)+"] 拍档写自己的文件夹")
		requireFileAllowed(t, EvaluateWrite(scope, filepath.Join(botsRoot, "bot-1", "memory", "new.md"), perm, false), "["+string(perm)+"] 拍档在自己文件夹新建文件")
		requireFileAllowed(t, EvaluateRead(scope, notes, perm), "["+string(perm)+"] 拍档读自己的文件夹")
		// 即便在拍档文件夹内，写 .plume/config.json 也先于 IsScratchPath 命中自保护红线。
		requireFileSelfConfigRedline(t, EvaluateWrite(scope, filepath.Join(botsRoot, "bot-1", ".plume", "config.json"), perm, false), "["+string(perm)+"] 拍档目录写 .plume/config.json")
	}
	// 同一数据目录里拍档文件夹以外的地方仍按数据目录自保护红线处理。
	requireFileSelfConfigRedline(t, EvaluateWrite(scope, filepath.Join(dataDir, "projects.json"), PermissionAuto, false), "帮我批准写拍档文件夹以外的数据目录")
}

func TestAutoPromptsOutsideWorkspaceWriteWithoutOSSandbox(t *testing.T) {
	home, ws, _, scope := modeFixture(t)
	orig := osWriteSandboxEnforced
	osWriteSandboxEnforced = func() bool { return false }
	t.Cleanup(func() { osWriteSandboxEnforced = orig })

	outsideFile := filepath.Join(home, "outside", "note.txt")

	// 无内核写沙箱平台（Windows）下，auto 档明确写入工作区外普通路径必须要求审批（含带 escalate=true）。
	dec := EvaluateBash(scope, "echo hi > "+outsideFile, PermissionAuto, false, false, "")
	requireBashNeedAsk(t, dec, false, "无内核沙箱 auto 档写工作区外路径")
	if dec.Reason == "" {
		t.Fatalf("工作区外写入审批应携带原因：%#v", dec)
	}
	escDec := EvaluateBash(scope, "echo hi > "+outsideFile, PermissionAuto, false, true, "导出文件")
	requireBashNeedAsk(t, escDec, true, "无内核沙箱 auto 档提权写工作区外路径")

	// 工作区内写入、NUL / $null 空设备与 bypass 档仍正常放行。
	insideDec := EvaluateBash(scope, "echo hi > "+filepath.Join(ws, "inside.txt"), PermissionAuto, false, false, "")
	requireBashAllowed(t, insideDec, "无内核沙箱 auto 档写工作区内文件")
	nulDec := EvaluateBash(scope, "curl.exe --output NUL https://example.com/", PermissionAuto, false, false, "")
	requireBashAllowed(t, nulDec, "Windows NUL 空设备重定向不应误报工作区外写")
	bypassDec := EvaluateBash(scope, "echo hi > "+outsideFile, PermissionBypass, false, false, "")
	requireBashAllowed(t, bypassDec, "bypass 档写工作区外普通路径直通")
}

func TestDefaultWorktreeBashAndMediaCopyExemptWhileMetadataBlocked(t *testing.T) {
	home, _, dataDir, _ := modeFixture(t)
	wtRoot := filepath.Join(dataDir, "worktrees")
	wtDir := filepath.Join(wtRoot, "demo-12345678")
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mediaFile := filepath.Join(dataDir, "media", "shot.png")
	if err := os.MkdirAll(filepath.Dir(mediaFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mediaFile, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	wtFile := filepath.Join(wtDir, "main.go")
	if err := os.WriteFile(wtFile, []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtRoot, "worktree.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtRoot, "sessions.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	wtScope := workspace.Scope{CWD: wtDir, DataDir: dataDir}

	// 1. 默认工作树内正常读写与带绝对路径的命令在 auto / bypass 档直通（不再被当成 DataDir 拦截）。
	requireFileAllowed(t, EvaluateRead(wtScope, wtFile, PermissionAsk), "ask 档读默认工作树文件")
	requireFileAllowed(t, EvaluateWrite(wtScope, wtFile, PermissionAuto, false), "auto 档写默认工作树文件")
	requireBashAllowed(t, EvaluateBash(wtScope, "cat "+wtFile, PermissionAsk, false, false, ""), "ask 档只读命令按绝对路径读默认工作树")
	requireBashAllowed(t, EvaluateBash(wtScope, "echo ok > "+wtFile, PermissionAuto, false, false, ""), "auto 档写默认工作树文件")
	requireBashAllowed(t, EvaluateBash(wtScope, "python3 -c 'open(\""+filepath.ToSlash(wtFile)+"\", \"w\").write(\"x\")'", PermissionAuto, false, false, ""), "auto 档脚本按绝对路径写默认工作树")
	if !IsSafeDataDirCopyOut("cp "+mediaFile+" ./shot.png", wtScope) {
		t.Fatal("从 <dataDir>/media 拷贝到默认工作树应被 IsSafeDataDirCopyOut 放行")
	}
	requireBashAllowed(t, EvaluateBash(wtScope, "cp "+mediaFile+" ./shot.png", PermissionAuto, false, false, ""), "auto 档将托管媒体拷贝到默认工作树")

	// 2. <dataDir>/worktrees 根目录、元数据文件与 PLUME_MYGO_HOME 仍受最高级 DataDir 红线保护。
	for _, cmd := range []string{
		"echo '{}' > " + filepath.Join(wtRoot, "worktree.json"),
		"echo '{}' > " + filepath.Join(wtRoot, "sessions.json"),
		"echo hi > " + filepath.Join(wtRoot, "rogue.txt"),
		"rm -rf " + wtRoot,
		"PLUME_MYGO_HOME=" + wtDir + " env",
	} {
		requireBashSelfConfigRedline(t, EvaluateBash(wtScope, cmd, PermissionBypass, false, false, ""), "bypass 档受保护命令 "+cmd)
	}
	requireFileSelfConfigRedline(t, EvaluateWrite(wtScope, filepath.Join(wtRoot, "sessions.json"), PermissionBypass, false), "bypass 档写 sessions.json")
	if got := WriteGrantSubject(wtScope, wtFile); got != "write:"+workspace.Canonical(wtDir) {
		t.Fatalf("默认工作树内文件 WriteGrantSubject 异常：got=%q", got)
	}
	if got := WriteGrantSubject(wtScope, filepath.Join(wtRoot, "sessions.json")); got != "" {
		t.Fatalf("worktrees 根目录元数据绝不可生成永久写授权键：got=%q", got)
	}
	_ = home
}

func TestAutoAsksBeforeLeavingSandbox(t *testing.T) {
	_, _, _, scope := modeFixture(t)
	orig := osWriteSandboxEnforced
	t.Cleanup(func() { osWriteSandboxEnforced = orig })

	osWriteSandboxEnforced = func() bool { return true }
	const cmd = "python3 build.py"
	plain := EvaluateBash(scope, cmd, PermissionAsk, false, false, "")
	dec := EvaluateBash(scope, cmd, PermissionAuto, false, true, "要写用户目录")
	if !dec.NeedAsk || dec.Denied || dec.Sandbox != SandboxFullAccess || !strings.Contains(dec.Reason, "要写用户目录") {
		t.Fatalf("离开沙箱前必须先问，并带上模型给的理由，实际=%+v", dec)
	}
	// 可以记住这条命令，但普通运行的授权不能顺带放开沙箱。
	if dec.MustAskHuman || dec.IsEscalation || dec.MaxGrant != GrantAlways || dec.Subject == "" || dec.Subject == plain.Subject {
		t.Fatalf("提权授权应可记住且与普通授权分开，普通=%q，提权=%+v", plain.Subject, dec)
	}
	if again := EvaluateBash(scope, "python3 other.py", PermissionAuto, false, true, ""); again.Subject == dec.Subject {
		t.Fatalf("授权只对同一条命令有效，实际主体=%q", again.Subject)
	}
	if compound := EvaluateBash(scope, "make && make install", PermissionAuto, false, true, ""); !compound.NeedAsk || compound.MaxGrant != GrantOnce {
		t.Fatalf("复合命令提权只能放行一次，实际=%+v", compound)
	}
	remote := EvaluateBash(scope, "npx cowsay hi", PermissionAuto, false, true, "")
	if remoteInSandbox := EvaluateBash(scope, "npx cowsay hi", PermissionAuto, false, false, ""); !remote.NeedAsk || remote.Subject == remoteInSandbox.Subject {
		t.Fatalf("远程包的沙箱内授权不能用于离开沙箱，沙箱内=%q，提权=%q", remoteInSandbox.Subject, remote.Subject)
	}

	requireBashAllowed(t, EvaluateBash(scope, "git status", PermissionAuto, false, true, ""), "只读命令提权")

	// Windows 没有系统沙箱，提权不改变实际权限，不多问一次；运行项目脚本的命令提不提权都要问，另有测试。
	osWriteSandboxEnforced = func() bool { return false }
	requireBashAllowed(t, EvaluateBash(scope, "go build ./...", PermissionAuto, false, true, ""), "无系统沙箱平台的普通提权")
}

func TestAutoAsksPerCommandWhenLinuxSandboxMissing(t *testing.T) {
	_, ws, _, scope := modeFixture(t)
	origEnforced, origMissing := osWriteSandboxEnforced, osSandboxMissing
	osWriteSandboxEnforced = func() bool { return false }
	osSandboxMissing = func() bool { return true }
	t.Cleanup(func() { osWriteSandboxEnforced, osSandboxMissing = origEnforced, origMissing })

	// 看文件不打扰；会改东西或运行脚本的，因为没有沙箱兜底，逐条询问。
	if dec := EvaluateBash(scope, "ls -la", PermissionAuto, false, false, ""); dec.NeedAsk || dec.Sandbox != SandboxFullAccess {
		t.Fatalf("只读命令应直接运行，实际=%+v", dec)
	}
	for _, escalate := range []bool{false, true} {
		for _, cmd := range []string{"python3 build.py", "npx cowsay hi", "echo hi > " + filepath.Join(ws, "a.txt")} {
			dec := EvaluateBash(scope, cmd, PermissionAuto, false, escalate, "")
			if !dec.NeedAsk || dec.Denied || dec.Sandbox != SandboxFullAccess || dec.Reason == "" {
				t.Fatalf("没有沙箱时 %q 应先询问（提权=%v），实际=%+v", cmd, escalate, dec)
			}
			if strings.HasPrefix(dec.Subject, bashGrantPrefix) {
				t.Fatalf("没有沙箱时的授权等于完全放开，要和沙箱内授权分开记，实际=%q", dec.Subject)
			}
		}
	}
	// 另外两档不降级：沙箱用不了就由执行层拒绝，并说明怎么装。
	if dec := EvaluateBash(scope, "python3 build.py", PermissionAsk, false, false, ""); dec.Sandbox != SandboxReadOnly {
		t.Fatalf("请求批准仍要求沙箱，实际=%+v", dec)
	}
}
