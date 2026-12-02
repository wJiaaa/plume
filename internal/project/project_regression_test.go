package project

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLoadProjectConfigEmptyGlobalNoFalseWarningAndSaveAutoMkdir(t *testing.T) {
	ws := t.TempDir()
	cfgDir := filepath.Join(ws, ".plume")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"permissionMode":"auto"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := LoadProjectConfig(ws, "")
	if len(cfg.Warnings) != 0 {
		t.Fatalf("globalMode 为空默认等价 auto，不应误报放宽警告：%v", cfg.Warnings)
	}

	nestedDataDir := filepath.Join(t.TempDir(), "nested-data")
	p, err := New(ws, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(nestedDataDir, []Project{p}); err != nil {
		t.Fatalf("Save 自动建目录写盘失败：%v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(nestedDataDir, "projects.json"))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("projects.json 权限 = %o, want 0600", info.Mode().Perm())
		}
	}
}
