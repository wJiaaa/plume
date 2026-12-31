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

// 装不进去的目录要在下载之前就说，不能让用户白等一整个安装包。
func TestPrepareStopsBeforeDownloadingWhenTargetIsReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("需要非 root 的 Unix 权限")
	}
	root := t.TempDir()
	installed := filepath.Join(root, "opt", "plume")
	if err := os.MkdirAll(installed, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{installed, filepath.Dir(installed)} {
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}
	for platform, target := range map[string]string{
		"linux": installed, "windows": installed, "darwin": filepath.Join(filepath.Dir(installed), "Plume.app"),
	} {
		eng := &Engine{cfg: EngineConfig{Platform: platform, CurrentAppPath: target, WorkDir: filepath.Join(root, "work")}}
		_, err := eng.Prepare(context.Background(), &CheckResult{Available: true}, func(ProgressEvent) {
			t.Errorf("%s：不该开始下载", platform)
		})
		if !errors.Is(err, os.ErrPermission) {
			t.Errorf("%s：应先报没有写入权限，实际 %v", platform, err)
		}
		// 只有 Linux 的系统安装包会装到用户永远写不了的目录，要改去下载页；另外两端换个位置就能更新。
		if errors.Is(err, ErrManualInstall) != (platform == "linux") {
			t.Errorf("%s：是否只能手动安装判断错了，实际 %v", platform, err)
		}
	}
	if pathExists(filepath.Join(root, "work")) {
		t.Error("没有开始更新就不该留下工作目录")
	}
}

// 包里的软链要按原样装上：变成普通文件后体积翻倍，指向目录的软链还会让整次更新失败。
func TestLinuxInstallKeepsSymlinksInsideTheInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 安装包里没有软链")
	}
	root := t.TempDir()
	current, incoming := filepath.Join(root, "installed"), filepath.Join(root, "incoming")
	writeTree(t, current, map[string]string{"plume": "old", "lib/libview.so": "old"})
	writeTree(t, incoming, map[string]string{"plume": "new", "lib/libview.so.2": "new", "share/v2/a.txt": "new"})
	for link, dest := range map[string]string{"lib/libview.so": "libview.so.2", "share/current": "v2"} {
		if err := os.Symlink(dest, filepath.Join(incoming, link)); err != nil {
			t.Fatal(err)
		}
	}
	install := func(rename func(src, dst string) error) error {
		return installLinuxTarget(context.Background(), InstallRequest{
			TargetPath: filepath.Join(current, "plume"), PackagePath: buildTestTarZstPackage(t, incoming), PackageFormat: FormatTarZstd,
			WorkDir: filepath.Join(root, "stage"),
		}, installerHooks{rename: rename})
	}

	// 中途失败要退回原来的普通文件。
	err := install(func(src, dst string) error {
		if strings.HasSuffix(dst, filepath.FromSlash("share/v2/a.txt")) {
			return errors.New("磁盘出错")
		}
		return atomicfile.RenameWithRetry(src, dst)
	})
	if err == nil {
		t.Fatal("应报告安装失败")
	}
	if info, err := os.Lstat(filepath.Join(current, "lib", "libview.so")); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("失败后应恢复成原来的普通文件：%v %v", info, err)
	}

	if err := install(atomicfile.RenameWithRetry); err != nil {
		t.Fatal(err)
	}
	for link, want := range map[string]string{"lib/libview.so": "libview.so.2", "share/current": "v2"} {
		if got, err := os.Readlink(filepath.Join(current, link)); err != nil || got != want {
			t.Errorf("%s 应是指向 %s 的软链，实际 %q %v", link, want, got, err)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(current, "share", "current", "a.txt")); err != nil || string(raw) != "new" {
		t.Errorf("经软链应能读到新内容：%q %v", raw, err)
	}
	if left := updaterBackups(t, current); len(left) != 0 {
		t.Errorf("装好后不该留下备份：%v", left)
	}
}

func TestSwapFailureIsReportedOnce(t *testing.T) {
	dir := t.TempDir()
	if ConsumeSwapFailure(dir) {
		t.Fatal("没有失败过")
	}
	if err := os.WriteFile(swapFailureMarkerPath(dir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !ConsumeSwapFailure(dir) || ConsumeSwapFailure(dir) {
		t.Fatal("失败只提示一次")
	}
	if ConsumeSwapFailure("") {
		t.Fatal("没有工作目录时不提示")
	}
}
