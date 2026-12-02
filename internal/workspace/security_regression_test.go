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
