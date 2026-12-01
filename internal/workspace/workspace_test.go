package workspace

import (
	"os"
	"path/filepath"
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
