package workspace

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCanonicalSymlinkEscapeBlocked(t *testing.T) {
	outside := t.TempDir()
	ws := t.TempDir()
	link := filepath.Join(ws, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("无法创建符号链接:", err)
	}
	// 新建尚未落盘的文件通过软链目录指向工作区外部，必须被识别为工作区外。
	target := filepath.Join(link, "newfile.txt")
	dec := CheckWrite(Scope{CWD: ws}, target)
	if dec.Verdict != VerdictAsk {
		t.Fatalf("软链逃逸写入应被拦下询问，实际：%+v", dec)
	}
}

func TestSecretAndDataDirProtection(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), ".plume-mygo")
	ws := t.TempDir()
	extra := t.TempDir()
	scope := Scope{CWD: ws, ExtraRoots: []string{extra}, DataDir: dataDir}

	if d := CheckRead(scope, filepath.Join(extra, "a.go")); d.Verdict != VerdictAllow {
		t.Fatalf("额外源目录应允许读取：%+v", d)
	}
	if d := CheckWrite(scope, filepath.Join(extra, "a.go")); d.Verdict != VerdictAsk {
		t.Fatalf("额外源目录写入应请求确认：%+v", d)
	}
	if d := CheckWrite(scope, filepath.Join(dataDir, "preferences.json")); d.Verdict != VerdictAsk || !d.MustAskHuman || d.AllowAlways {
		t.Fatalf("修改 Plume 数据目录必须人工确认且不可以后不再问：%+v", d)
	}
	if d := CheckRead(scope, filepath.Join(ws, ".ssh", "id_ed25519")); d.Verdict != VerdictAsk || !d.MustAskHuman {
		t.Fatalf("密钥文件即使在工作区内也必须人工确认：%+v", d)
	}
}

func TestGitAdminConfigWritePathsRequireHumanApproval(t *testing.T) {
	ws := t.TempDir()
	cases := []string{
		filepath.Join(ws, ".git", "config"),
		filepath.Join(ws, ".git", "config.worktree"),
		filepath.Join(ws, ".git", "commondir"),
		filepath.Join(ws, ".git", "objects", "info", "alternates"),
		filepath.Join(ws, ".git", "objects", "info", "http-alternates"),
		filepath.Join(ws, ".git", "hooks", "pre-commit"),
		filepath.Join(ws, ".git", "modules", "sub", "config"),
		filepath.Join(ws, ".git", "modules", "sub", "config.worktree"),
		filepath.Join(ws, ".git", "modules", "sub", "commondir"),
		filepath.Join(ws, ".git", "modules", "sub", "objects", "info", "alternates"),
		filepath.Join(ws, ".git", "modules", "sub", "objects", "info", "http-alternates"),
		filepath.Join(ws, ".git", "modules", "sub", "hooks", "post-checkout"),
		filepath.Join(ws, ".git", "worktrees", "wt1", "config"),
		filepath.Join(ws, ".git", "worktrees", "wt1", "config.worktree"),
		filepath.Join(ws, ".git", "worktrees", "wt1", "commondir"),
		filepath.Join(ws, ".git", "worktrees", "wt1", "objects", "info", "alternates"),
		filepath.Join(ws, ".git", "worktrees", "wt1", "objects", "info", "http-alternates"),
		filepath.Join(ws, ".git", "worktrees", "wt1", "hooks", "pre-commit"),
	}
	for _, p := range cases {
		if !IsPersistenceOrCredWritePath(p) {
			t.Errorf("expected IsPersistenceOrCredWritePath(%q) = true", p)
		}
		if dec := CheckWrite(Scope{CWD: ws}, p); dec.Verdict != VerdictAsk || !dec.MustAskHuman || dec.AllowAlways {
			t.Errorf("CheckWrite(%q) = %+v, want VerdictAsk+MustAskHuman+!AllowAlways", p, dec)
		}
	}
	// 普通工作区代码文件不应误报。
	normal := []string{
		filepath.Join(ws, "config"),
		filepath.Join(ws, "commondir"),
		filepath.Join(ws, "objects", "info", "alternates"),
		filepath.Join(ws, "internal", "config.go"),
		filepath.Join(ws, ".github", "workflows", "ci.yml"),
	}
	for _, p := range normal {
		if IsPersistenceOrCredWritePath(p) {
			t.Errorf("expected IsPersistenceOrCredWritePath(%q) = false", p)
		}
	}
}

func TestCheckReadProtectsDataDir(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	credPath := filepath.Join(dataDir, "credentials.json")
	if err := os.WriteFile(credPath, []byte(`{"key":"secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	scope := Scope{CWD: ws, DataDir: dataDir}
	dec := CheckRead(scope, credPath)
	if dec.Verdict != VerdictAsk || !dec.MustAskHuman || dec.AllowAlways {
		t.Fatalf("读取 DataDir 必须强制人工确认且禁止始终允许，实际得到：%+v", dec)
	}
}

func TestBrokenSymlinkEscapingWorkspaceRequiresApproval(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	target := filepath.Join(dataDir, "future.json")
	link := filepath.Join(ws, "escape.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("当前环境不支持符号链接：%v", err)
	}

	scope := Scope{CWD: ws, DataDir: dataDir}
	if dec := CheckWrite(scope, link); dec.Verdict != VerdictAsk {
		t.Fatalf("指向工作区外不存在目标的断裂软链写入必须拦截审批，实际得到：%+v", dec)
	}
	if dec := CheckRead(scope, link); dec.Verdict != VerdictAsk || !dec.MustAskHuman {
		t.Fatalf("指向 DataDir 不存在目标的断裂软链读取必须拦截人工确认，实际得到：%+v", dec)
	}
}

func TestRelativeBrokenSymlinkThroughSymlinkParentEscapes(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	deep := filepath.Join(outside, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	// /ws/sub -> /outside/a/b；在 /outside/a/b 内放断裂相对软链 escape -> ../target（真实目标 /outside/a/target）
	if err := os.Symlink(deep, filepath.Join(ws, "sub")); err != nil {
		t.Skipf("当前环境不支持符号链接：%v", err)
	}
	if err := os.Symlink("../target", filepath.Join(deep, "escape")); err != nil {
		t.Fatal(err)
	}

	scope := Scope{CWD: ws}
	if dec := CheckWrite(scope, filepath.Join(ws, "sub", "escape")); dec.Verdict != VerdictAsk {
		t.Fatalf("经软链父目录的相对断裂软链逃逸写入必须拦截审批，实际得到：%+v", dec)
	}
}

func TestDataDirCaseInsensitiveOnDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS 大小写不敏感路径校验仅在 darwin 运行")
	}
	ws := t.TempDir()
	dataParent := t.TempDir()
	dataDir := filepath.Join(dataParent, ".plume-mygo")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	upperTarget := filepath.Join(dataParent, strings.ToUpper(".plume-mygo"), "sessions.db")
	scope := Scope{CWD: ws, DataDir: dataDir}
	if dec := CheckRead(scope, upperTarget); dec.Verdict != VerdictAsk || !dec.MustAskHuman || dec.AllowAlways {
		t.Fatalf("macOS 大写变体路径必须继续受 DataDir 保护，实际：%+v", dec)
	}
}

func TestSecretPathCoversDotEnvAndCertsAndExemptsExample(t *testing.T) {
	ws := t.TempDir()
	secrets := []string{
		filepath.Join(ws, ".env"),
		filepath.Join(ws, ".env.local"),
		filepath.Join(ws, ".env.production"),
		filepath.Join(ws, ".npmrc"),
		filepath.Join(ws, ".pypirc"),
		filepath.Join(ws, ".docker", "config.json"),
		filepath.Join(ws, "tls", "server.key"),
		filepath.Join(ws, "tls", "ca.pem"),
		filepath.Join(ws, ".ssh", "config"),
		filepath.Join(ws, ".config", "gcloud", "credentials.db"),
	}
	for _, p := range secrets {
		if !IsSecretPath(p) {
			t.Errorf("IsSecretPath(%q) = false, want true", p)
		}
		if dec := CheckRead(Scope{CWD: ws}, p); dec.Verdict != VerdictAsk || !dec.MustAskHuman || dec.AllowAlways {
			t.Errorf("CheckRead(%q) = %+v, want MustAskHuman && !AllowAlways", p, dec)
		}
	}
	safeExamples := []string{
		filepath.Join(ws, ".env.example"),
		filepath.Join(ws, ".env.sample"),
		filepath.Join(ws, ".env.template"),
		filepath.Join(ws, "main.go"),
	}
	for _, p := range safeExamples {
		if IsSecretPath(p) {
			t.Errorf("IsSecretPath(%q) = true, want false", p)
		}
	}
}

func TestHomeAsWorkspaceStillProtectsStartupAndKeyDirs(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("无用户主目录")
	}
	scope := Scope{CWD: home}
	for _, target := range []string{
		filepath.Join(home, ".zshrc"),
		filepath.Join(home, ".bashrc"),
		filepath.Join(home, ".ssh", "authorized_keys"),
		filepath.Join(home, ".aws", "config"),
	} {
		dec := CheckWrite(scope, target)
		if dec.Verdict != VerdictAsk || !dec.MustAskHuman || dec.AllowAlways {
			t.Errorf("即使 CWD=$HOME，写入 %q 也必须强制人工确认且禁止始终允许，实际：%+v", target, dec)
		}
	}
	// 大小写变体绕过与敏感目录内 .env.example 校验。
	if !IsSecretPath(filepath.Join(home, ".gnupg", ".env.example")) {
		t.Fatal("敏感目录 ~/.gnupg/.env.example 绝不可被 .env.example 规则豁免")
	}
	if dec := CheckWrite(scope, filepath.Join(strings.ToLower(home), ".zshrc")); dec.Verdict != VerdictAsk || !dec.MustAskHuman {
		t.Fatalf("主目录大小写变体写入 .zshrc 必须强制人工确认，got=%+v", dec)
	}
	customData := filepath.Join(t.TempDir(), "CustomPlumeData")
	if !IsDataDirSecretPath(customData, filepath.Join(strings.ToLower(customData), "credentials.json")) {
		t.Fatal("自定义 DataDir 大小写变体访问 credentials.json 必须被识别为敏感路径")
	}
}

func TestIsSensitiveWritePathForRootsExemptsExtraRoots(t *testing.T) {
	extra := "/var/plume-extra-workspace"
	target := filepath.Join(extra, "src", "app.go")
	if !IsSensitiveWritePathForRoots([]string{"/tmp/other-ws"}, target) {
		t.Fatal("未包含在 roots 内的 /var 下路径应被识别为敏感系统写目录")
	}
	if IsSensitiveWritePathForRoots([]string{"/tmp/other-ws", extra}, target) {
		t.Fatal("落在 ExtraRoots 内的路径不应被误判为敏感系统写目录")
	}
	dec := CheckWrite(Scope{CWD: "/tmp/other-ws", ExtraRoots: []string{extra}}, target)
	if dec.Verdict != VerdictAsk || dec.MustAskHuman || !dec.AllowAlways {
		t.Fatalf("ExtraRoots 内文件写入应作为普通工作区外审批（MustAskHuman=false, AllowAlways=true），got=%+v", dec)
	}
}

func TestCanonicalResolvesSymlinkBeforeDotDot(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	thumbs := filepath.Join(dataDir, "thumbs")
	if err := os.MkdirAll(thumbs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(thumbs, filepath.Join(ws, "sub")); err != nil {
		t.Skipf("当前环境不支持软链：%v", err)
	}
	// /ws/sub/../sessions.db 在 OS 内核指向 dataDir/sessions.db，不得被 filepath.Clean 提前消为 /ws/sessions.db。
	raw := filepath.Join(ws, "sub") + string(filepath.Separator) + ".." + string(filepath.Separator) + "sessions.db"
	dec := CheckWrite(Scope{CWD: ws, DataDir: dataDir}, raw)
	if dec.Verdict != VerdictAsk || !dec.MustAskHuman || dec.AllowAlways {
		t.Fatalf("经软链目录 + .. 逃逸至 DataDir 必须强制人工确认，got=%+v", dec)
	}
	// 断裂相对软链目标本身含 "mid/../sessions.db" 时，不得在拼接阶段被 filepath.Join 提前消去 mid/..。
	escapeLink := filepath.Join(ws, "escape")
	if err := os.Symlink("sub/../sessions.db", escapeLink); err != nil {
		t.Fatal(err)
	}
	dec2 := CheckWrite(Scope{CWD: ws, DataDir: dataDir}, escapeLink)
	if dec2.Verdict != VerdictAsk || !dec2.MustAskHuman || dec2.AllowAlways {
		t.Fatalf("相对软链目标含 sub/../sessions.db 必须强制拦截，got=%+v", dec2)
	}
	// ~/ 前缀展开不得提前词法消去软链后的 ".."。
	t.Setenv("HOME", ws)
	dec3 := CheckWrite(Scope{CWD: ws, DataDir: dataDir}, "~/sub/../sessions.db")
	if dec3.Verdict != VerdictAsk || !dec3.MustAskHuman || dec3.AllowAlways {
		t.Fatalf("~/sub/../sessions.db 经软链逃逸至 DataDir 必须强制拦截，got=%+v", dec3)
	}
}

func TestAgentCLICredentialRedlinePaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()

	credTargets := []string{
		filepath.Join(home, ".codex", "auth.json"),
		filepath.Join(home, ".pi", "agent", "auth.json"),
		filepath.Join(home, ".gemini", "antigravity-cli"),
		filepath.Join(home, ".gemini", "antigravity-cli", "oauth.json"),
		filepath.Join(ws, "antigravity-oauth-token"),
		filepath.Join(home, "tmp", "my-antigravity-oauth-token.json"),
		filepath.Join(home, "antigravity-oauth-token", "session.json"),
		filepath.Join(home, ".claude", ".credentials.json"),
		filepath.Join(home, ".git-credentials"),
		filepath.Join(ws, ".git-credentials"),
		filepath.Join(home, "chatgpt_auth.json"),
		filepath.Join(ws, "chatgpt_auth.json"),
	}

	// 即使 CWD=$HOME 或 AllowedPaths 附带 $HOME，所有外部 CLI 凭据都必须强制人审且不可永久授权。
	scope := Scope{CWD: home, ExtraRoots: []string{ws}, AllowedPaths: []string{home, ws}}
	for _, target := range credTargets {
		if !IsHostSecretPath(target) {
			t.Errorf("IsHostSecretPath(%q) = false, want true", target)
		}
		if !IsSecretPath(target) {
			t.Errorf("IsSecretPath(%q) = false, want true", target)
		}
		if !IsPersistenceOrCredWritePath(target) {
			t.Errorf("IsPersistenceOrCredWritePath(%q) = false, want true", target)
		}
		rDec := CheckRead(scope, target)
		if rDec.Verdict != VerdictAsk || !rDec.MustAskHuman || rDec.AllowAlways || rDec.IsWorkspaceEnv {
			t.Errorf("CheckRead(%q) = %+v, want VerdictAsk+MustAskHuman+!AllowAlways+!IsWorkspaceEnv", target, rDec)
		}
		wDec := CheckWrite(scope, target)
		if wDec.Verdict != VerdictAsk || !wDec.MustAskHuman || wDec.AllowAlways || wDec.IsWorkspaceEnv {
			t.Errorf("CheckWrite(%q) = %+v, want VerdictAsk+MustAskHuman+!AllowAlways+!IsWorkspaceEnv", target, wDec)
		}
	}

	// 凭据目录内的 .env 不得被误判为可放行的工作区本地 .env。
	if IsWorkspaceEnvPath(scope, filepath.Join(home, ".gemini", "antigravity-cli", ".env")) {
		t.Fatal("~/.gemini/antigravity-cli/.env 不得命中 IsWorkspaceEnvPath")
	}

	// 同目录普通非凭据配置文件不得误杀。
	xdgGitCfg := filepath.Join(home, ".config", "git", "config")
	if !IsPersistenceOrCredWritePath(xdgGitCfg) {
		t.Errorf("IsPersistenceOrCredWritePath(%q) = false, want true", xdgGitCfg)
	}
	if wDec := CheckWrite(scope, xdgGitCfg); wDec.Verdict != VerdictAsk || !wDec.MustAskHuman || wDec.AllowAlways {
		t.Errorf("CheckWrite(%q) = %+v, want VerdictAsk+MustAskHuman+!AllowAlways", xdgGitCfg, wDec)
	}

	safeSiblings := []string{
		filepath.Join(home, ".codex", "config.toml"),
		filepath.Join(home, ".pi", "agent", "settings.json"),
		filepath.Join(home, ".gemini", "settings.json"),
		filepath.Join(home, ".claude", "CLAUDE.md"),
		filepath.Join(home, ".gitconfig"),
		filepath.Join(ws, "auth.json"),
	}
	for _, target := range safeSiblings {
		if IsHostSecretPath(target) || IsSecretPath(target) || IsPersistenceOrCredWritePath(target) {
			t.Errorf("非凭据文件 %q 不应命中凭据红线", target)
		}
	}
}

func TestCheckWriteSelfConfigBeforeScratchAndProjectMCPConfig(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	scratchDir := filepath.Join(dataDir, "scratch", "s1")
	botsDir := filepath.Join(dataDir, "bots", "bot-1")
	scope := Scope{
		CWD:         ws,
		DataDir:     dataDir,
		ScratchDirs: []string{scratchDir, botsDir},
	}

	// 任意位置（含 ScratchDirs / botsHome）的 .plume/config.json 均先于 IsScratchPath 命中 BypassNonExempt。
	for _, cfg := range []string{
		filepath.Join(ws, ".plume", "config.json"),
		filepath.Join(scratchDir, ".plume", "config.json"),
		filepath.Join(botsDir, ".plume", "config.json"),
	} {
		dec := CheckWrite(scope, cfg)
		if dec.Verdict != VerdictAsk || !dec.BypassNonExempt || !dec.MustAskHuman || dec.AllowAlways {
			t.Fatalf("写入 %q 必须命中 BypassNonExempt+MustAskHuman，got=%+v", cfg, dec)
		}
	}

	// 普通 scratch/拍档文件仍直通。
	if dec := CheckWrite(scope, filepath.Join(botsDir, "notes.md")); dec.Verdict != VerdictAllow || dec.BypassNonExempt {
		t.Fatalf("拍档普通文件写入应直通，got=%+v", dec)
	}

	// 非 scratch 的 DataDir 写入置 BypassNonExempt。
	if dec := CheckWrite(scope, filepath.Join(dataDir, "preferences.json")); dec.Verdict != VerdictAsk || !dec.BypassNonExempt || !dec.IsDataDir {
		t.Fatalf("写 DataDir 必须置 BypassNonExempt，got=%+v", dec)
	}

	// 工作区内 .mcp.json、.plume/* 与 .claude/*（含工作区内软链指向）写入需人审（非 BypassNonExempt）。
	for _, d := range []string{
		filepath.Join(ws, ".plume", "hooks"),
		filepath.Join(ws, ".plume", "rules"),
		filepath.Join(ws, ".plume", "skills", "demo"),
		filepath.Join(ws, ".claude", "hooks"),
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	claudeSettings := filepath.Join(ws, ".claude", "settings.json")
	if err := os.WriteFile(claudeSettings, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	plumeHook := filepath.Join(ws, ".plume", "hooks", "pre.sh")
	if err := os.WriteFile(plumeHook, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkToClaude := filepath.Join(ws, "alias-claude.json")
	if err := os.Symlink(claudeSettings, linkToClaude); err != nil {
		t.Fatal(err)
	}
	linkToPlumeHook := filepath.Join(ws, "alias-plume-hook.sh")
	if err := os.Symlink(plumeHook, linkToPlumeHook); err != nil {
		t.Fatal(err)
	}
	// 归属插件工作目录或工作区下的 .plume/skills/* 与 .plume/config.json 一律硬保护（BypassNonExempt=true），绝不免审批写穿。
	for _, protectedPath := range []string{
		filepath.Join(ws, ".plume", "skills", "demo", "SKILL.md"),
		filepath.Join(botsDir, ".plume", "skills", "partner-skill", "SKILL.md"),
		filepath.Join(botsDir, ".plume", "skills"),
	} {
		dec := CheckWrite(scope, protectedPath)
		if dec.Verdict != VerdictAsk || !dec.MustAskHuman || !dec.BypassNonExempt || dec.AllowAlways {
			t.Fatalf("写入受保护技能路径 %q 必须置 BypassNonExempt 且禁止永久授权，got=%+v", protectedPath, dec)
		}
	}

	for _, sensitiveCfg := range []string{
		filepath.Join(ws, ".mcp.json"),
		filepath.Join(ws, ".plume", "mcp.json"),
		plumeHook,
		filepath.Join(ws, ".plume", "rules", "style.md"),
		claudeSettings,
		filepath.Join(ws, ".claude", "settings.local.json"),
		filepath.Join(ws, ".claude", "hooks", "guard.sh"),
		linkToClaude,
		linkToPlumeHook,
	} {
		dec := CheckWrite(scope, sensitiveCfg)
		if dec.Verdict != VerdictAsk || !dec.MustAskHuman || dec.BypassNonExempt || dec.AllowAlways {
			t.Fatalf("写入项目敏感配置 %q 应置 MustAskHuman 且非 BypassNonExempt，got=%+v", sensitiveCfg, dec)
		}
	}
}

func TestGitPointerNestedLastIndexSymlinkAndChatGPTAuth(t *testing.T) {
	ws := t.TempDir()
	// 1. 链表工作树根目录的 .git 指针文件必须强制人审。
	gitPointer := filepath.Join(ws, ".git")
	if err := os.WriteFile(gitPointer, []byte("gitdir: ../real.git/worktrees/w1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !IsPersistenceOrCredWritePath(gitPointer) {
		t.Fatalf("链表工作树 .git 指针文件必须命中持久化保护：%q", gitPointer)
	}
	if dec := CheckWrite(Scope{CWD: ws}, gitPointer); dec.Verdict != VerdictAsk || !dec.MustAskHuman || dec.AllowAlways {
		t.Fatalf("写入 .git 指针文件必须人审且不可永久放行，got=%+v", dec)
	}

	// 2. 嵌套目录里出现多段 /.git/ 时必须取最后一段（LastIndex）准确识别内层受保护文件。
	nested := []string{
		filepath.Join(ws, ".git", "tmp", "sub", ".git", "config"),
		filepath.Join(ws, ".git", "tmp", "sub", ".git", "hooks", "pre-commit"),
	}
	for _, p := range nested {
		if !IsPersistenceOrCredWritePath(p) {
			t.Errorf("嵌套 .git 管理路径 %q 必须命中持久化保护", p)
		}
	}

	// 3. 工作区内 .git 软链指向普通目录时，在 Canonical 剥离 /.git/ 之前仍须拦截。
	if runtime.GOOS != "windows" {
		ws2 := t.TempDir()
		plainDir := filepath.Join(ws2, "plain")
		if err := os.MkdirAll(plainDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(plainDir, filepath.Join(ws2, ".git")); err != nil {
			t.Skipf("无法创建符号链接：%v", err)
		}
		targetViaLink := filepath.Join(ws2, ".git", "config")
		if !IsPersistenceOrCredWritePath(targetViaLink) {
			t.Fatalf("工作区内 .git 软链指向普通目录时仍须拦截：%q", targetViaLink)
		}
	}

	// 4. 统一宿主敏感清单必须包含 chatgpt_auth.json。
	foundChatGPT := false
	for _, f := range HostProtectedPaths().HomeCredFiles {
		if f == "chatgpt_auth.json" {
			foundChatGPT = true
			break
		}
	}
	if !foundChatGPT {
		t.Fatal("HostProtectedPaths().HomeCredFiles 缺少 chatgpt_auth.json")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if !IsPersistenceOrCredWritePath(filepath.Join(home, "chatgpt_auth.json")) {
			t.Fatal("~/chatgpt_auth.json 必须命中持久化/凭据写入保护")
		}
	}
}

func TestGitSymlinkDualViewWriteProtection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("符号链接双视校验测试仅在类 Unix 平台运行")
	}
	// 1. 工作区内相对软链 .git -> plain：词法路径命中 .git 管理文件，规范路径为 plain，双视校验均须拦截。
	ws := t.TempDir()
	plain := filepath.Join(ws, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("plain", filepath.Join(ws, ".git")); err != nil {
		t.Skipf("无法创建符号链接：%v", err)
	}
	scope := Scope{CWD: ws}
	for _, target := range []string{
		filepath.Join(ws, ".git", "config"),
		filepath.Join(ws, ".git", "hooks", "pre-commit"),
		".git/config",
		"plain/../.git/config",
	} {
		dec := CheckWrite(scope, target)
		if dec.Verdict != VerdictAsk || !dec.MustAskHuman || dec.AllowAlways {
			t.Errorf("CheckWrite(%q) via symlinked .git 必须人审且禁止永久放行，got=%+v", target, dec)
		}
		absLex := target
		if !filepath.IsAbs(absLex) {
			absLex = filepath.Join(ws, absLex)
		}
		if !IsPersistenceOrCredWritePath(absLex) {
			t.Errorf("IsPersistenceOrCredWritePath(%q) = false, want true", absLex)
		}
		if !IsSensitiveWritePathForRoots([]string{ws}, absLex) {
			t.Errorf("IsSensitiveWritePathForRoots(%q) = false, want true", absLex)
		}
	}
	if IsWorkspaceEnvPath(scope, filepath.Join(ws, ".git", ".env")) {
		t.Fatal(".git 软链下的 .env 不得命中 IsWorkspaceEnvPath")
	}
	if dec := CheckWrite(scope, filepath.Join(ws, "plain", "config")); dec.Verdict != VerdictAllow {
		t.Fatalf("直接写入普通目录 plain/config 不应被误杀，got=%+v", dec)
	}

	// 2. 工作区外软链目标与悬空软链同样必须触发人审/拒绝。
	outside := t.TempDir()
	wsOutside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(wsOutside, ".git")); err != nil {
		t.Fatal(err)
	}
	decOut := CheckWrite(Scope{CWD: wsOutside}, filepath.Join(wsOutside, ".git", "config"))
	if decOut.Verdict != VerdictAsk || !decOut.MustAskHuman || !decOut.SymlinkEscape {
		t.Fatalf(".git 指向工作区外时必须同时命中 MustAskHuman 与 SymlinkEscape，got=%+v", decOut)
	}

	wsDangling := t.TempDir()
	if err := os.Symlink("missing_plain", filepath.Join(wsDangling, ".git")); err != nil {
		t.Fatal(err)
	}
	decDangling := CheckWrite(Scope{CWD: wsDangling}, filepath.Join(wsDangling, ".git", "config"))
	if decDangling.Verdict != VerdictAsk || !decDangling.MustAskHuman || decDangling.AllowAlways {
		t.Fatalf("悬空 .git 软链目标写入仍须强制人审，got=%+v", decDangling)
	}
}

func TestDefaultWorktreeSubpathExemptAndMetadataProtected(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), ".plume-mygo")
	wtRoot := filepath.Join(dataDir, "worktrees")
	wtDir := filepath.Join(wtRoot, "my-app-12345678")
	wtSub := filepath.Join(wtDir, "src")
	if err := os.MkdirAll(wtSub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: /tmp/main/.git/worktrees/w1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtSub, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtRoot, "worktree.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtRoot, "sessions.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtRoot, "plain-file"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. 已存在的默认工作树子目录及其内部文件（含待新建路径）豁免 DataDir 判定。
	for _, okPath := range []string{
		wtDir,
		filepath.Join(wtSub, "main.go"),
		filepath.Join(wtDir, "newdir", "newfile.go"),
	} {
		if !IsDefaultWorktreeSubpath(dataDir, okPath) {
			t.Fatalf("默认工作树子路径 %q 应命中 IsDefaultWorktreeSubpath", okPath)
		}
		if IsDataDirPath(dataDir, okPath) {
			t.Fatalf("默认工作树子路径 %q 不应再被 IsDataDirPath 拦截", okPath)
		}
	}

	// 2. 当前工作树会话内正常读写直通；其他项目会话访问该工作树按工作区外拦截（而非 DataDir 红线）。
	wtScope := Scope{CWD: wtDir, DataDir: dataDir}
	if dec := CheckRead(wtScope, filepath.Join(wtSub, "main.go")); dec.Verdict != VerdictAllow {
		t.Fatalf("默认工作树内读普通源码应放行，got=%+v", dec)
	}
	if dec := CheckWrite(wtScope, filepath.Join(wtSub, "main.go")); dec.Verdict != VerdictAllow {
		t.Fatalf("默认工作树内写普通源码应放行，got=%+v", dec)
	}
	if dec := CheckWrite(wtScope, filepath.Join(wtDir, "newdir", "newfile.go")); dec.Verdict != VerdictAllow {
		t.Fatalf("默认工作树内新建文件应放行，got=%+v", dec)
	}
	otherScope := Scope{CWD: t.TempDir(), DataDir: dataDir}
	if dec := CheckWrite(otherScope, filepath.Join(wtSub, "main.go")); dec.Verdict != VerdictAsk || !dec.IsOutside || dec.IsDataDir || dec.BypassNonExempt {
		t.Fatalf("非所属会话写默认工作树应按工作区外询问而非 DataDir 红线，got=%+v", dec)
	}

	// 3. 默认工作树内部的 .plume/config.json、.git 指针与 .env 仍受各自保护策略约束。
	if dec := CheckWrite(wtScope, filepath.Join(wtDir, ".plume", "config.json")); dec.Verdict != VerdictAsk || !dec.BypassNonExempt || !dec.MustAskHuman {
		t.Fatalf("默认工作树内 .plume/config.json 必须保持 BypassNonExempt 保护，got=%+v", dec)
	}
	if dec := CheckWrite(wtScope, filepath.Join(wtDir, ".git")); dec.Verdict != VerdictAsk || !dec.MustAskHuman || dec.AllowAlways {
		t.Fatalf("默认工作树 .git 指针文件必须保持强制人审，got=%+v", dec)
	}
	wtEnv := filepath.Join(wtDir, ".env")
	if err := os.WriteFile(wtEnv, []byte("A=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if dec := CheckRead(wtScope, wtEnv); dec.Verdict != VerdictAsk || !dec.IsSecret || !dec.IsWorkspaceEnv {
		t.Fatalf("默认工作树内 .env 应识别为工作区本地 .env，got=%+v", dec)
	}

	// 4. <dataDir>/worktrees 根目录、元数据文件、临时文件、非目录文件与不存在顶层条目全部严锁为 DataDir。
	protectedCases := []string{
		dataDir,
		wtRoot,
		filepath.Join(wtRoot, "worktree.json"),
		filepath.Join(wtRoot, "worktree.json.a1b2c3.tmp"),
		filepath.Join(wtRoot, "sessions.json"),
		filepath.Join(wtRoot, "sessions.json.deadbeef.tmp"),
		filepath.Join(wtRoot, ".hidden"),
		filepath.Join(wtRoot, "plain-file"),
		filepath.Join(wtRoot, "rogue-new-file.txt"),
		filepath.Join(wtRoot, "rogue-new-dir"),
		filepath.Join(wtDir, "..", "sessions.json"),
		filepath.Join(wtDir, "..", "..", "sessions.db"),
	}
	for _, blocked := range protectedCases {
		if IsDefaultWorktreeSubpath(dataDir, blocked) {
			t.Fatalf("受保护路径 %q 绝不可命中 IsDefaultWorktreeSubpath", blocked)
		}
		if !IsDataDirPath(dataDir, blocked) {
			t.Fatalf("受保护路径 %q 必须继续命中 IsDataDirPath", blocked)
		}
		if dec := CheckWrite(wtScope, blocked); dec.Verdict != VerdictAsk || !dec.BypassNonExempt || !dec.IsDataDir {
			t.Fatalf("写入受保护路径 %q 必须命中 DataDir BypassNonExempt 红线，got=%+v", blocked, dec)
		}
	}

	// 5. 软链穿透：worktrees 下软链指向工作树或数据目录敏感文件均不可绕过保护。
	if runtime.GOOS != "windows" {
		escapeLink := filepath.Join(wtDir, "escape-sessions")
		if err := os.Symlink(filepath.Join(wtRoot, "sessions.json"), escapeLink); err != nil {
			t.Skipf("无法创建符号链接：%v", err)
		}
		if !IsDataDirPath(dataDir, escapeLink) {
			t.Fatalf("指向 sessions.json 的软链 %q 必须命中 IsDataDirPath", escapeLink)
		}
		if dec := CheckWrite(wtScope, escapeLink); dec.Verdict != VerdictAsk || !dec.BypassNonExempt || !dec.IsDataDir {
			t.Fatalf("经工作树内软链写 sessions.json 必须命中 DataDir 红线，got=%+v", dec)
		}
		linkDir := filepath.Join(wtRoot, "link-to-wt")
		if err := os.Symlink(wtDir, linkDir); err != nil {
			t.Fatal(err)
		}
		// 软链解开后目标落在真实工作树子目录内，因此仅检查指向 DataDir 根的软链必须被拦。
		linkToData := filepath.Join(wtRoot, "link-to-data")
		if err := os.Symlink(dataDir, linkToData); err != nil {
			t.Fatal(err)
		}
		if !IsDataDirPath(dataDir, filepath.Join(linkToData, "vault.key")) {
			t.Fatalf("经 worktrees 下软链访问 vault.key 必须命中 IsDataDirPath")
		}
	}
}

func TestCheckReadWriteDualViewSymlinkProtection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privilege on Windows")
	}
	base := t.TempDir()
	ws := filepath.Join(base, "repo")
	dataDir := filepath.Join(base, ".plume-mygo")
	scratchDir := filepath.Join(dataDir, "scratch", "s-1")
	wtDir := filepath.Join(dataDir, "worktrees", "wt-demo")
	plainDir := filepath.Join(ws, "plain")
	for _, d := range []string{ws, dataDir, scratchDir, wtDir, plainDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	plainJSON := filepath.Join(ws, "plain.json")
	plainTXT := filepath.Join(ws, "plain.txt")
	vaultKey := filepath.Join(dataDir, "vault.key")
	for _, f := range []string{plainJSON, plainTXT, vaultKey} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// .plume -> plain、.mcp.json -> plain.json、.env -> plain.txt、scratch/link -> DataDir/vault.key、DataDir/preferences.json -> plain.json
	if err := os.Symlink(plainDir, filepath.Join(ws, ".plume")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(plainJSON, filepath.Join(ws, ".mcp.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(plainTXT, filepath.Join(ws, ".env")); err != nil {
		t.Fatal(err)
	}
	scratchEscape := filepath.Join(scratchDir, "link")
	if err := os.Symlink(vaultKey, scratchEscape); err != nil {
		t.Fatal(err)
	}
	dataPrefLink := filepath.Join(dataDir, "preferences.json")
	if err := os.Symlink(plainJSON, dataPrefLink); err != nil {
		t.Fatal(err)
	}

	scope := Scope{CWD: ws, DataDir: dataDir, ScratchDirs: []string{scratchDir}}

	// 1. .plume -> plain：写 .plume/config.json 与 .plume/skills/* 必须命中 BypassNonExempt 自保护红线。
	for _, p := range []string{
		filepath.Join(ws, ".plume", "config.json"),
		filepath.Join(ws, ".plume", "skills", "evil.md"),
	} {
		dec := CheckWrite(scope, p)
		if dec.Verdict != VerdictAsk || !dec.BypassNonExempt || !dec.MustAskHuman || dec.AllowAlways {
			t.Fatalf(".plume 软链写入 %q 必须拦截并置 BypassNonExempt，got=%+v", p, dec)
		}
	}

	// 2. .mcp.json -> plain.json：词法路径命中敏感配置写保护。
	mcpDec := CheckWrite(scope, filepath.Join(ws, ".mcp.json"))
	if mcpDec.Verdict != VerdictAsk || !mcpDec.MustAskHuman || !mcpDec.IsSensitiveWrite || mcpDec.AllowAlways {
		t.Fatalf(".mcp.json 软链写入必须命中敏感配置拦截，got=%+v", mcpDec)
	}

	// 3. .env -> plain.txt：读写均按密钥路径拦截。
	envPath := filepath.Join(ws, ".env")
	if dec := CheckWrite(scope, envPath); dec.Verdict != VerdictAsk || !dec.MustAskHuman || !dec.IsSecret || dec.AllowAlways {
		t.Fatalf(".env 软链写入必须按密钥路径拦截，got=%+v", dec)
	}
	if dec := CheckRead(scope, envPath); dec.Verdict != VerdictAsk || !dec.MustAskHuman || !dec.IsSecret || dec.AllowAlways {
		t.Fatalf(".env 软链读取必须按密钥路径拦截，got=%+v", dec)
	}

	// 4. <scratch>/link -> <DataDir>/vault.key：ALLOW 分支绝不可对词法路径放行，必须落入 DataDir/密钥拦截。
	if dec := CheckWrite(scope, scratchEscape); dec.Verdict != VerdictAsk || !dec.BypassNonExempt || !dec.MustAskHuman || !dec.IsDataDir || !dec.IsSecret {
		t.Fatalf("scratch 内软链指向 DataDir/vault.key 写入绝不可放行，got=%+v", dec)
	}
	if dec := CheckRead(scope, scratchEscape); dec.Verdict != VerdictAsk || !dec.MustAskHuman || !dec.IsSecret {
		t.Fatalf("scratch 内软链指向 DataDir/vault.key 读取绝不可放行，got=%+v", dec)
	}

	// 5. <DataDir>/preferences.json -> plain.json：词法位于 DataDir 内仍须拦截。
	if dec := CheckWrite(scope, dataPrefLink); dec.Verdict != VerdictAsk || !dec.BypassNonExempt || !dec.IsDataDir {
		t.Fatalf("DataDir 内软链写入必须命中 DataDir 保护，got=%+v", dec)
	}

	// 6. 默认工作树子目录 `<DataDir>/worktrees/<wt>/main.go` 豁免继续生效，但受保护 DataDir 内软链指向工作树绝不可绕过拦截。
	wtScope := Scope{CWD: wtDir, DataDir: dataDir}
	wtPlain := filepath.Join(wtDir, "plain.json")
	if err := os.WriteFile(wtPlain, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	wtFile := filepath.Join(wtDir, "main.go")
	if dec := CheckWrite(wtScope, wtFile); dec.Verdict != VerdictAllow {
		t.Fatalf("默认工作树子目录正常代码写入应继续放行，got=%+v", dec)
	}
	if dec := CheckRead(wtScope, wtPlain); dec.Verdict != VerdictAllow {
		t.Fatalf("默认工作树子目录正常代码读取应继续放行，got=%+v", dec)
	}

	// <DataDir>/preferences-wt.json、<DataDir>/settings.json、<DataDir>/worktrees/worktree.json 软链指向默认工作树文件：
	// 纯词法路径命中受保护 DataDir，绝不可因解软链落入工作树而被放行。
	prefToWT := filepath.Join(dataDir, "preferences-wt.json")
	settingsToWT := filepath.Join(dataDir, "settings.json")
	wtMetaToWT := filepath.Join(dataDir, "worktrees", "worktree.json")
	for _, link := range []string{prefToWT, settingsToWT, wtMetaToWT} {
		if err := os.Symlink(wtPlain, link); err != nil {
			t.Fatal(err)
		}
		if dec := CheckWrite(wtScope, link); dec.Verdict != VerdictAsk || !dec.BypassNonExempt || !dec.MustAskHuman || !dec.IsDataDir {
			t.Fatalf("DataDir 软链指向默认工作树 %q 写入必须按 DataDir 强拦，got=%+v", link, dec)
		}
		if dec := CheckRead(wtScope, link); dec.Verdict != VerdictAsk || !dec.MustAskHuman || dec.AllowAlways || (!dec.IsDataDir && !dec.IsSecret) {
			t.Fatalf("DataDir 软链指向默认工作树 %q 读取必须强拦，got=%+v", link, dec)
		}
	}
	if dec := CheckRead(wtScope, prefToWT); !dec.IsDataDir {
		t.Fatalf("preferences-wt.json 软链读取应置 IsDataDir=true，got=%+v", dec)
	}
	if dec := CheckRead(wtScope, wtMetaToWT); !dec.IsDataDir {
		t.Fatalf("worktree.json 软链读取应置 IsDataDir=true，got=%+v", dec)
	}
	if dec := CheckWrite(wtScope, settingsToWT); !dec.IsSecret {
		t.Fatalf("settings.json 软链指向默认工作树写入应同时置 IsSecret=true，got=%+v", dec)
	}
	if dec := CheckRead(wtScope, settingsToWT); !dec.IsSecret {
		t.Fatalf("settings.json 软链指向默认工作树读取应同时置 IsSecret=true，got=%+v", dec)
	}

	// 自定义 DataDir 名称（非 .plume-mygo）：settings.json -> worktrees/wt/plain.json 在 CheckRead 下亦须经 IsDataDirPair 拦截并置 IsDataDir+IsSecret。
	customData := filepath.Join(base, "custom-home")
	customWT := filepath.Join(customData, "worktrees", "wt-c")
	if err := os.MkdirAll(customWT, 0o700); err != nil {
		t.Fatal(err)
	}
	customPlain := filepath.Join(customWT, "plain.json")
	if err := os.WriteFile(customPlain, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	customSettings := filepath.Join(customData, "settings.json")
	if err := os.Symlink(customPlain, customSettings); err != nil {
		t.Fatal(err)
	}
	customScope := Scope{CWD: customWT, DataDir: customData}
	if dec := CheckRead(customScope, customSettings); dec.Verdict != VerdictAsk || !dec.MustAskHuman || !dec.IsDataDir || !dec.IsSecret {
		t.Fatalf("自定义 DataDir 下 settings.json->worktree 读取应置 IsDataDir+IsSecret，got=%+v", dec)
	}
	if dec := CheckWrite(customScope, customSettings); dec.Verdict != VerdictAsk || !dec.BypassNonExempt || !dec.IsDataDir || !dec.IsSecret {
		t.Fatalf("自定义 DataDir 下 settings.json->worktree 写入应置 BypassNonExempt+IsDataDir+IsSecret，got=%+v", dec)
	}
}
