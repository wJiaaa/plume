package workspace

import (
	"os"
	"path/filepath"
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
