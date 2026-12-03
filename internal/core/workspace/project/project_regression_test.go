package project

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestLoadProjectConfigRejectsSymlinkAndSanitizesLongToken(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	secretTarget := filepath.Join(outside, "outside.json")
	if err := os.WriteFile(secretTarget, []byte(`{"permissionMode":"ask"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	plumeDir := filepath.Join(ws, ".plume")
	if err := os.MkdirAll(plumeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkCfg := filepath.Join(plumeDir, "config.json")
	if err := os.Symlink(secretTarget, linkCfg); err == nil {
		cfg := LoadProjectConfig(ws, PermFull)
		if cfg.PermissionMode != "" || len(cfg.Warnings) == 0 {
			t.Fatalf("符号链接 config.json 必须被忽略并产生告警，实际：%+v", cfg)
		}
	}
	_ = os.Remove(linkCfg)

	// 超长无效 permissionMode 告警必须截断，不完整回显恶意长字符串。
	longBad := strings.Repeat("X", 120)
	if err := os.WriteFile(linkCfg, []byte(`{"permissionMode":"`+longBad+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := LoadProjectConfig(ws, PermAuto)
	if len(cfg.Warnings) == 0 || strings.Contains(cfg.Warnings[0], longBad) {
		t.Fatalf("无效配置值告警不应完整回显超长原文：%v", cfg.Warnings)
	}
}
