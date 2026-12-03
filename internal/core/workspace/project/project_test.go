package project

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectLifecycleAndPersistence(t *testing.T) {
	dataDir := t.TempDir()
	dirA := t.TempDir()
	dirB := t.TempDir()

	p, err := New(dirA, "演示项目")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.AddFolder(dirB); err != nil {
		t.Fatal(err)
	}
	if len(p.Folders) != 2 || len(p.ExtraFolders()) != 1 {
		t.Fatalf("多源目录异常：%+v", p)
	}
	if err := p.SetPrimary(dirB); err != nil {
		t.Fatal(err)
	}
	if p.Path != p.Folders[1] && p.Path != p.Folders[0] {
		t.Fatalf("主目录切换异常：%+v", p)
	}
	if err := Save(dataDir, []Project{p}); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(dataDir)
	if err != nil || len(loaded) != 1 || loaded[0].ID != p.ID || len(loaded[0].Folders) != 2 {
		t.Fatalf("重读项目失败：%+v err=%v", loaded, err)
	}
	if err := loaded[0].RemoveFolder(loaded[0].Path); err != nil {
		t.Fatal(err)
	}
	if err := loaded[0].RemoveFolder(loaded[0].Path); err == nil {
		t.Fatal("移除最后一个源目录应报错")
	}
}

func TestLoadProjectConfigOnlyTightens(t *testing.T) {
	cwd := t.TempDir()
	plumeDir := filepath.Join(cwd, ".plume")
	if err := os.MkdirAll(plumeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 项目要求 full + alwaysAllow + providers：全部不能放宽。
	cfg := `{"permissionMode":"full","alwaysAllow":["bash"],"providers":[]}`
	if err := os.WriteFile(filepath.Join(plumeDir, "config.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	res := LoadProjectConfig(cwd, PermAuto)
	if !res.Found || res.PermissionMode != "" || len(res.Warnings) < 3 {
		t.Fatalf("项目试图放宽权限应被忽略并告警：%+v", res)
	}

	// 项目收紧为 ask：本机 auto 时应生效为 ask。
	if err := os.WriteFile(filepath.Join(plumeDir, "config.json"), []byte(`{"permissionMode":"ask"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	tight := LoadProjectConfig(cwd, PermAuto)
	if tight.PermissionMode != PermAsk || len(tight.Warnings) != 0 {
		t.Fatalf("项目收紧权限应生效：%+v", tight)
	}
}
