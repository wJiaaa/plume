package ota

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"plume/internal/infra/storage/atomicfile"
)

func TestLinuxDirectoryPayloadUpdatesBundledAssets(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "installed")
	incoming := filepath.Join(root, "incoming")
	for _, version := range []struct{ path, marker string }{{current, "old"}, {incoming, "new"}} {
		if err := os.MkdirAll(filepath.Join(version.path, "tools"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"plume", "rg", "plume-plugin", "tools/runtime.js"} {
			if err := os.WriteFile(filepath.Join(version.path, name), []byte(version.marker+"-"+name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	unrelated := filepath.Join(current, "unrelated.txt")
	if err := os.WriteFile(unrelated, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	payload := buildTestTarZstPackage(t, incoming)
	var launched string
	err := installLinuxTarget(context.Background(), InstallRequest{
		TargetPath: filepath.Join(current, "plume"), PackagePath: payload,
		PackageFormat: FormatTarZstd, WorkDir: filepath.Join(root, "stage"),
		Relaunch: true,
	}, installerHooks{
		rename: atomicfile.RenameWithRetry,
		launchProcess: func(path string, _ []string) error {
			launched = path
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if launched != filepath.Join(current, "plume") {
		t.Fatalf("Linux 多文件更新重启目标错误 got=%q", launched)
	}
	for _, name := range []string{"plume", "rg", "plume-plugin", "tools/runtime.js"} {
		got, err := os.ReadFile(filepath.Join(current, name))
		if err != nil || string(got) != "new-"+name {
			t.Errorf("资源未更新 %s got=%q err=%v", name, got, err)
		}
		if pathExists(filepath.Join(current, name+".old")) {
			t.Errorf("Linux 更新完成后不应残留 .old 备份: %s.old", name)
		}
	}
	if got, err := os.ReadFile(unrelated); err != nil || string(got) != "keep" {
		t.Fatalf("非独占目录的无关文件必须保留 got=%q err=%v", got, err)
	}

	// ExecutableName 为空时，Linux 多文件目录重启仍应定位 Linux 可执行文件而非 Windows .exe。
	launched = ""
	if err := replaceDirectoryFiles(context.Background(), InstallRequest{
		TargetPath: current,
		Relaunch:   true,
	}, installerHooks{
		rename: atomicfile.RenameWithRetry,
		launchProcess: func(path string, _ []string) error {
			launched = path
			return nil
		},
	}, directoryPayload{targetDir: current, extractDir: incoming, linux: true}); err != nil {
		t.Fatalf("Linux 空 ExecutableName 多文件重启失败: %v", err)
	}
	if launched != filepath.Join(current, "plume") {
		t.Fatalf("Linux 空 ExecutableName 应定位 plume，got=%q", launched)
	}
}

func TestLinuxDirectoryTargetSucceedsWhenParentDirReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires non-root Unix permissions")
	}
	root := t.TempDir()
	roParent := filepath.Join(root, "opt")
	installDir := filepath.Join(roParent, "plume")
	incoming := filepath.Join(root, "incoming")
	stageDir := filepath.Join(root, "stage")
	for _, d := range []string{installDir, incoming} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(installDir, "plume"), []byte("old-bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installDir, ".mygo-files"), []byte("plume\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(incoming, "plume"), []byte("new-bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(incoming, ".mygo-files"), []byte("plume\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	payload := buildTestTarZstPackage(t, incoming)
	if err := os.Chmod(roParent, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roParent, 0o755) })

	err := installLinuxTarget(context.Background(), InstallRequest{
		TargetPath:    installDir,
		PackagePath:   payload,
		PackageFormat: FormatTarZstd,
		WorkDir:       stageDir,
	}, installerHooks{rename: atomicfile.RenameWithRetry})
	if err != nil {
		t.Fatalf("install into writable subdir under read-only parent failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(installDir, "plume"))
	if err != nil || string(got) != "new-bin" {
		t.Fatalf("expected updated binary, got=%q err=%v", got, err)
	}
}

func TestWindowsNSISBaselineIgnoresUninstallExeAndCleansResourceOldBackups(t *testing.T) {
	root := t.TempDir()
	releaseV1 := filepath.Join(root, "release-v1")
	installedV1 := filepath.Join(root, "installed-v1")
	releaseV2 := filepath.Join(root, "release-v2")
	for _, dir := range []struct {
		path   string
		marker string
	}{
		{releaseV1, "v1"},
		{installedV1, "v1"},
		{releaseV2, "v2"},
	} {
		licDir := filepath.Join(dir.path, "tools", "licenses", "ripgrep")
		if err := os.MkdirAll(licDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, rel := range []string{
			"Plume.exe",
			"rg.exe",
			"plume-plugin.exe",
			"icon.png",
			".mygo-files",
			"tools/licenses/ripgrep/LICENSE-MIT",
		} {
			if err := os.WriteFile(filepath.Join(dir.path, filepath.FromSlash(rel)), []byte(dir.marker+"-"+rel), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	// 模拟 Windows NSIS 原生安装生成的 Uninstall.exe。
	if err := os.WriteFile(filepath.Join(installedV1, "Uninstall.exe"), []byte("nsis-uninstaller"), 0o755); err != nil {
		t.Fatal(err)
	}

	wantBase, err := ComputeBaselineHash(releaseV1)
	if err != nil {
		t.Fatal(err)
	}
	gotBase, err := ComputeBaselineHash(installedV1)
	if err != nil {
		t.Fatal(err)
	}
	if gotBase.SHA256 != wantBase.SHA256 || gotBase.Size != wantBase.Size {
		t.Fatalf("带 Uninstall.exe 的 Windows 原生安装目录基线必须匹配发版包：got=%+v want=%+v", gotBase, wantBase)
	}

	pkgV2 := buildTestTarZstPackage(t, releaseV2)
	if err := installWindowsDirectory(context.Background(), InstallRequest{
		TargetPath:    installedV1,
		PackagePath:   pkgV2,
		PackageFormat: FormatTarZstd,
		WorkDir:       filepath.Join(root, "stage"),
	}, installerHooks{rename: atomicfile.RenameWithRetry}); err != nil {
		t.Fatalf("Windows 增量目录替换失败: %v", err)
	}
	if !pathExists(filepath.Join(installedV1, "Plume.exe.old")) || !pathExists(filepath.Join(installedV1, "rg.exe.old")) {
		t.Fatal("Windows 可执行文件应保留 .old 备份供退出后清理")
	}
	if pathExists(filepath.Join(installedV1, "tools", "licenses", "ripgrep", "LICENSE-MIT.old")) {
		t.Fatal("Windows 静态随包工具资源替换后必须立即移除 .old 备份，避免干扰完整性校验")
	}
	if got, err := os.ReadFile(filepath.Join(installedV1, "tools", "licenses", "ripgrep", "LICENSE-MIT")); err != nil || string(got) != "v2-tools/licenses/ripgrep/LICENSE-MIT" {
		t.Fatalf("随包工具资源未更新: got=%q err=%v", got, err)
	}
}

func TestResolveLinuxAppPathRequiresInstalledExecutable(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "plume")
	if got := ResolveLinuxAppPath(executable); got != executable {
		t.Fatalf("独立文件路径改变 got=%q", got)
	}
	for _, manifest := range []struct{ contents, want string }{
		{"rg\ntools\n", executable},
		{"plume\nrg\ntools\n", root},
	} {
		if err := os.WriteFile(filepath.Join(root, ".mygo-files"), []byte(manifest.contents), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := ResolveLinuxAppPath(executable); got != manifest.want {
			t.Fatalf("安装路径解析 got=%q want=%q", got, manifest.want)
		}
	}
}
