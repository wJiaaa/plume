package workspace

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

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
		t.Fatalf("经软链父目录的相对断裂软链逃逸写入必须拦截审批，实际：%+v", dec)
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
	// 大小写变体绕过与敏感目录内 .env.example 回归校验。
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
