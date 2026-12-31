// installer_backup_test.go 验证 Linux 多文件安装的启动清理只删更新器自己留下的备份，用户文件和中断更新的旧版本都留着。
package ota

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"plume/internal/infra/storage/atomicfile"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func assertTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil || string(got) != want {
			t.Errorf("%s：got=%q want=%q err=%v", name, got, want, err)
		}
	}
}

func updaterBackups(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !linuxBackupName.MatchString(d.Name()) {
			return err
		}
		raw, err := os.ReadFile(p)
		out[p] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func linuxRelease(marker string) map[string]string {
	return map[string]string{
		".mygo-files":      "plume\nrg\ntools\n",
		"plume":            marker + "-plume",
		"rg":               marker + "-rg",
		"tools/runtime.js": marker + "-runtime",
	}
}

// userFiles 是把压缩包解到自己目录的人可能放在一起的文件，名字刻意带 .old / .prev。
var userFiles = map[string]string{
	"notes.old":            "我的旧笔记",
	"mydir.prev/photo.jpg": "照片",
	"mydir.prev/a.old":     "目录里的旧文件",
	"tools/mine.old":       "放进程序目录的文件",
	"plume.conf.old":       "和程序名前缀相同",
	"work.1-2.old":         "像带时间戳的备份",
}

func installLinuxRelease(t *testing.T, target, marker string, rename func(src, dst string) error) error {
	t.Helper()
	src := t.TempDir()
	writeTree(t, src, linuxRelease(marker))
	return installLinuxTarget(context.Background(), InstallRequest{
		TargetPath: target, PackagePath: buildTestTarZstPackage(t, src), PackageFormat: FormatTarZstd, WorkDir: t.TempDir(),
	}, installerHooks{rename: rename})
}

func TestLinuxCleanupKeepsUserFiles(t *testing.T) {
	target := t.TempDir()
	writeTree(t, target, linuxRelease("v1"))
	writeTree(t, target, userFiles)
	for _, marker := range []string{"v2", "v3"} {
		if err := installLinuxRelease(t, target, marker, atomicfile.RenameWithRetry); err != nil {
			t.Fatal(err)
		}
		if err := cleanupLinuxInstall(target); err != nil {
			t.Fatal(err)
		}
		assertTree(t, target, linuxRelease(marker))
		assertTree(t, target, userFiles)
		if left := updaterBackups(t, target); len(left) != 0 {
			t.Fatalf("%s 更新后不应残留备份：%v", marker, left)
		}
		if pathExists(filepath.Join(target, linuxBackupManifest)) {
			t.Fatal("备份全部清掉后应移除清单")
		}
	}
}

func TestLinuxInstallKeepsUserFileNamedLikeBackup(t *testing.T) {
	target := t.TempDir()
	writeTree(t, target, linuxRelease("v1"))
	writeTree(t, target, map[string]string{"rg.old": "用户自己留的 rg"})
	if err := installLinuxRelease(t, target, "v2", atomicfile.RenameWithRetry); err != nil {
		t.Fatal(err)
	}
	assertTree(t, target, map[string]string{"rg.old": "用户自己留的 rg", "rg": "v2-rg"})
}

// TestLinuxCleanupKeepsBackupsOfInterruptedUpdate 模拟更新装到一半断电：没有清单，旧版本文件必须全部留着。
func TestLinuxCleanupKeepsBackupsOfInterruptedUpdate(t *testing.T) {
	target := t.TempDir()
	writeTree(t, target, linuxRelease("v1"))
	powerLoss := errors.New("power loss")
	func() {
		defer func() {
			if got := recover(); got != powerLoss {
				t.Fatalf("应在替换 rg 时中断，got=%v", got)
			}
		}()
		_ = installLinuxRelease(t, target, "v2", func(src, dst string) error {
			if dst == filepath.Join(target, "rg") {
				panic(powerLoss)
			}
			return atomicfile.RenameWithRetry(src, dst)
		})
	}()
	before := updaterBackups(t, target)
	if len(before) != 3 {
		t.Fatalf("中断时应已备份三个文件：%v", before)
	}
	if err := cleanupLinuxInstall(target); err != nil {
		t.Fatal(err)
	}
	after := updaterBackups(t, target)
	for p, body := range before {
		if after[p] != body || !strings.Contains(body, "v1-") && !strings.HasPrefix(filepath.Base(p), ".mygo-files") {
			t.Fatalf("中断更新的旧版本文件被动过：%s got=%q want=%q", p, after[p], body)
		}
	}
}

func TestLinuxCleanupFollowsBackupList(t *testing.T) {
	target := t.TempDir()
	writeTree(t, target, linuxRelease("v2"))
	writeTree(t, target, userFiles)
	outside := filepath.Join(filepath.Dir(target), "outside.plume-ota-1-1.old")
	if err := os.WriteFile(outside, []byte("目录外"), 0o644); err != nil {
		t.Fatal(err)
	}
	listed := filepath.Join(target, "tools", "runtime.js.plume-ota-7-3.old")
	unlisted := filepath.Join(target, "rg.plume-ota-9-1.old")
	writeTree(t, target, map[string]string{"tools/runtime.js.plume-ota-7-3.old": "v1", "rg.plume-ota-9-1.old": "v0"})
	err := writeLinuxBackups(target, []string{
		"tools/runtime.js.plume-ota-7-3.old", "gone.plume-ota-7-4.old", "notes.old", "mydir.prev", ".", "",
		"../outside.plume-ota-1-1.old", filepath.ToSlash(outside),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := cleanupLinuxInstall(target); err != nil {
		t.Fatal(err)
	}
	if pathExists(listed) || pathExists(filepath.Join(target, linuxBackupManifest)) {
		t.Fatal("清单登记的备份和清单本身都应清掉")
	}
	if !pathExists(unlisted) || !pathExists(outside) {
		t.Fatal("清单以外和安装目录以外的文件都不能删")
	}
	assertTree(t, target, userFiles)
	assertTree(t, target, linuxRelease("v2"))
}

func TestLinuxCleanupDeletesNothingWhenListIsBroken(t *testing.T) {
	target := t.TempDir()
	writeTree(t, target, linuxRelease("v2"))
	kept := map[string]string{"plume.old": "v1", "rg.plume-ota-7-1.old": "v1", linuxBackupManifest: `{"backups": ["rg.plume-ota-7-1.old"`}
	writeTree(t, target, kept)
	if err := cleanupLinuxInstall(target); err == nil {
		t.Fatal("清单损坏应报错")
	}
	assertTree(t, target, kept)
}

func TestLinuxCleanupRetriesBackupsItCouldNotRemove(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("需要目录只读权限生效")
	}
	target := t.TempDir()
	writeTree(t, target, linuxRelease("v2"))
	const rel = "tools/runtime.js.plume-ota-7-1.old"
	writeTree(t, target, map[string]string{rel: "v1"})
	tools := filepath.Join(target, "tools")
	if err := os.Chmod(tools, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tools, 0o755) })
	if err := commitLinuxBackups(target, []string{filepath.Join(target, filepath.FromSlash(rel))}); err == nil {
		t.Fatal("删不掉的备份应报错")
	}
	if list, err := readLinuxBackups(target); err != nil || len(list) != 1 || list[0] != rel {
		t.Fatalf("删不掉的备份应留在清单里：%v err=%v", list, err)
	}
	if err := os.Chmod(tools, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cleanupLinuxInstall(target); err != nil || pathExists(filepath.Join(target, filepath.FromSlash(rel))) {
		t.Fatalf("下次启动应删掉：%v", err)
	}
}

// TestLinuxCleanupLegacyBackupsByRegisteredName 验证没有备份清单时，只清旧版本留下且登记过名字的备份。
func TestLinuxCleanupLegacyBackupsByRegisteredName(t *testing.T) {
	target := t.TempDir()
	writeTree(t, target, linuxRelease("v2"))
	writeTree(t, target, userFiles)
	writeTree(t, target, map[string]string{".mygo-files": "plume\nrg\ntools\nmissing\n"})
	legacy := map[string]string{"plume.old": "v1", "rg.1700000000-3.old": "v1", "plume.prev": "v0", ".mygo-files.old": "v1"}
	onlyCopy := map[string]string{"missing.old": "正式文件不在了，这是仅剩的一份"}
	writeTree(t, target, legacy)
	writeTree(t, target, onlyCopy)
	if err := cleanupLinuxInstall(target); err != nil {
		t.Fatal(err)
	}
	for name := range legacy {
		if pathExists(filepath.Join(target, name)) {
			t.Errorf("旧版本遗留的 %s 应清掉", name)
		}
	}
	assertTree(t, target, userFiles)
	assertTree(t, target, onlyCopy)

	// 文件清单缺失时一个都不删。
	if err := os.Remove(filepath.Join(target, ".mygo-files")); err != nil {
		t.Fatal(err)
	}
	writeTree(t, target, legacy)
	if err := cleanupLinuxInstall(target); err != nil {
		t.Fatal(err)
	}
	assertTree(t, target, legacy)
}
