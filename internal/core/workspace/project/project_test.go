package project

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"plume/internal/infra/storage/jsonstore"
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
	// 项目要求 bypass + alwaysAllow + providers：全部不能放宽。
	cfg := `{"permissionMode":"bypass","alwaysAllow":["bash"],"providers":[]}`
	if err := os.WriteFile(filepath.Join(plumeDir, "config.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	res := LoadProjectConfigWithGlobal(cwd, GlobalSnapshot{PermissionMode: PermAuto})
	if !res.Found || res.PermissionMode != "" || len(res.Warnings) < 3 {
		t.Fatalf("项目试图声明 bypass 权限应被忽略并告警：%+v", res)
	}

	// 历史值 "full" 也不再合法，必须忽略并告警。
	if err := os.WriteFile(filepath.Join(plumeDir, "config.json"), []byte(`{"permissionMode":"full"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	legacy := LoadProjectConfigWithGlobal(cwd, GlobalSnapshot{PermissionMode: "bypass"})
	if legacy.PermissionMode != "" || len(legacy.Warnings) == 0 {
		t.Fatalf("历史 permissionMode=full 应作为无效值忽略并告警：%+v", legacy)
	}

	// 项目收紧为 ask：本机 auto 时应生效为 ask。
	if err := os.WriteFile(filepath.Join(plumeDir, "config.json"), []byte(`{"permissionMode":"ask"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	tight := LoadProjectConfigWithGlobal(cwd, GlobalSnapshot{PermissionMode: PermAuto})
	if tight.PermissionMode != PermAsk || len(tight.Warnings) != 0 {
		t.Fatalf("项目收紧权限应生效：%+v", tight)
	}
}

func TestLoadProjectConfigEmptyGlobalNoFalseWarningAndSaveAutoMkdir(t *testing.T) {
	ws := t.TempDir()
	cfgDir := filepath.Join(ws, ".plume")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"permissionMode":"auto"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := LoadProjectConfigWithGlobal(ws, GlobalSnapshot{})
	if len(cfg.Warnings) != 0 || cfg.PermissionMode != PermAuto {
		t.Fatalf("globalMode 为空默认等价 auto，不应误报放宽警告且须保留 auto 上限：%+v", cfg)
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
		cfg := LoadProjectConfigWithGlobal(ws, GlobalSnapshot{PermissionMode: "bypass"})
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
	cfg := LoadProjectConfigWithGlobal(ws, GlobalSnapshot{PermissionMode: PermAuto})
	if len(cfg.Warnings) == 0 || strings.Contains(cfg.Warnings[0], longBad) {
		t.Fatalf("无效配置值告警不应完整回显超长原文：%v", cfg.Warnings)
	}
}

func TestLoadProjectsBackupsCorruptFileBeforeSave(t *testing.T) {
	dataDir := t.TempDir()
	wsDir := t.TempDir()
	projPath := filepath.Join(dataDir, "projects.json")
	const corruptPayload = `{"projects":[{"id":"p1","name":"broken`
	if err := os.WriteFile(projPath, []byte(corruptPayload), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(dataDir); !errors.Is(err, jsonstore.ErrCorruptData) {
		t.Fatalf("加载损坏 projects.json 应返回包装 ErrCorruptData 的错误，got=%v", err)
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	backupPath := ""
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "projects.json.corrupt-") && strings.HasSuffix(e.Name(), ".bak") {
			backupPath = filepath.Join(dataDir, e.Name())
			break
		}
	}
	if backupPath == "" {
		t.Fatal("损坏的 projects.json 必须被原子隔离为 .corrupt-*.bak 备份")
	}
	rawBackup, err := os.ReadFile(backupPath)
	if err != nil || string(rawBackup) != corruptPayload {
		t.Fatalf("备份内容应与损坏原文件一致: got=%q err=%v", rawBackup, err)
	}

	// 隔离备份后保存新项目应写入新文件且保留备份完好。
	p, err := New(wsDir, "新项目")
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(dataDir, []Project{p}); err != nil {
		t.Fatalf("备份隔离后 Save 应正常写入: %v", err)
	}
	if rawAfter, err := os.ReadFile(backupPath); err != nil || string(rawAfter) != corruptPayload {
		t.Fatalf("Save 后原损坏备份必须仍完好: got=%q err=%v", rawAfter, err)
	}
}
