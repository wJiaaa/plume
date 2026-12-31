//go:build darwin

// installer_darwin_test.go 验证 macOS 退出后延迟原子替换 .app、异常回滚、无 -n 重启与启动期暂存清理。
package ota

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func makeDarwinTestBundle(t *testing.T, root, marker string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Contents", "Info.plist"), []byte("<plist>"+marker+"</plist>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Contents", "MacOS", "Plume"), []byte("bin-"+marker), 0o755); err != nil {
		t.Fatal(err)
	}
}

func waitDarwinCond(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待条件超时（%s）", desc)
}

func TestDarwinOpenArgsOmitsNewInstanceFlag(t *testing.T) {
	gotPlain := darwinOpenArgs("/Applications/Plume.app", nil)
	if !slices.Equal(gotPlain, []string{"/Applications/Plume.app"}) {
		t.Fatalf("无附加参数时 open 参数异常：%v", gotPlain)
	}
	if slices.Contains(gotPlain, "-n") {
		t.Fatalf("open 参数绝不能包含 -n：%v", gotPlain)
	}

	gotWithArgs := darwinOpenArgs("/Applications/Plume.app", []string{"--updated", "1"})
	wantWithArgs := []string{"/Applications/Plume.app", "--args", "--updated", "1"}
	if !slices.Equal(gotWithArgs, wantWithArgs) {
		t.Fatalf("带附加参数时 open 参数异常：got=%v want=%v", gotWithArgs, wantWithArgs)
	}
	if slices.Contains(gotWithArgs, "-n") {
		t.Fatalf("open 参数绝不能包含 -n：%v", gotWithArgs)
	}
}

func TestDarwinInstallerDefersSwapUntilProcessExitsAndOpensWithoutNewInstance(t *testing.T) {
	sandbox := filepath.Join(t.TempDir(), "My Apps")
	targetApp := filepath.Join(sandbox, "Plume.app")
	makeDarwinTestBundle(t, targetApp, "v0.1.0")

	newSrc := filepath.Join(t.TempDir(), "Plume.app")
	makeDarwinTestBundle(t, newSrc, "v0.2.0")
	pkgPath := buildTestTarZstPackage(t, newSrc)

	argsOut := filepath.Join(t.TempDir(), "open-args.txt")
	argsTmp := argsOut + ".tmp"
	fakeOpen := filepath.Join(t.TempDir(), "fake-open.sh")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done > \"" + argsTmp + "\" && mv \"" + argsTmp + "\" \"" + argsOut + "\"\n"
	if err := os.WriteFile(fakeOpen, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	prevOpen := darwinOpenBinary
	darwinOpenBinary = fakeOpen
	t.Cleanup(func() { darwinOpenBinary = prevOpen })

	// 用由管道阻塞控制的真实子进程模拟正在运行的旧 Plume 进程，关闭管道即精确触发退出。
	holder := exec.Command("/bin/cat")
	stdin, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = holder.Process.Kill()
		_ = holder.Wait()
	})

	err = NewPlatformInstaller().Install(context.Background(), InstallRequest{
		TargetPath:    targetApp,
		PackagePath:   pkgPath,
		PackageFormat: FormatTarZstd,
		WorkDir:       filepath.Join(sandbox, "staging"),
		Relaunch:      true,
		RelaunchArgs:  []string{"--after-update"},
		WaitPID:       holder.Process.Pid,
		CodeSignVerifier: func(string) error {
			return nil
		},
	})
	if err != nil {
		t.Fatalf("macOS 延迟替换安装失败：%v", err)
	}

	// 旧进程存活期间，不得原位替换正在运行的 .app，也不得提前拉起新实例，且同卷暂存包已就位。
	gotWhileAlive, err := os.ReadFile(filepath.Join(targetApp, "Contents", "MacOS", "Plume"))
	if err != nil || string(gotWhileAlive) != "bin-v0.1.0" {
		t.Fatalf("旧进程退出前原 .app 必须保持 v0.1.0 不变，got=%q err=%v", string(gotWhileAlive), err)
	}
	stagedCount := 0
	aliveEntries, err := os.ReadDir(sandbox)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range aliveEntries {
		if strings.HasPrefix(entry.Name(), ".plume-ota-new-") {
			stagedCount++
		}
	}
	if stagedCount != 1 {
		t.Fatalf("旧进程退出前同卷父目录应保留 1 份已验签暂存 .app，got=%d", stagedCount)
	}
	if pathExists(argsOut) {
		t.Fatal("旧进程退出前不得提前触发 open 重启")
	}

	// 关闭管道结束旧进程，验证 helper 自动完成同卷原子替换并以不带 -n 的 open 拉起新版本。
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := holder.Wait(); err != nil {
		t.Fatalf("模拟旧进程退出异常：%v", err)
	}

	waitDarwinCond(t, 5*time.Second, "等待退出后替换并触发 open", func() bool {
		return pathExists(argsOut)
	})

	gotAfterExit, err := os.ReadFile(filepath.Join(targetApp, "Contents", "MacOS", "Plume"))
	if err != nil || string(gotAfterExit) != "bin-v0.2.0" {
		t.Fatalf("旧进程退出后 .app 必须已原子替换为 v0.2.0，got=%q err=%v", string(gotAfterExit), err)
	}
	if pathExists(targetApp + ".prev") {
		t.Fatal("替换成功后不得残留 .prev 目录")
	}
	entries, err := os.ReadDir(sandbox)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".plume-ota-new-") {
			t.Fatalf("替换成功后不得残留暂存目录：%s", entry.Name())
		}
	}

	rawArgs, err := os.ReadFile(argsOut)
	if err != nil {
		t.Fatal(err)
	}
	gotArgs := strings.Split(strings.TrimSuffix(string(rawArgs), "\n"), "\n")
	wantArgs := []string{targetApp, "--args", "--after-update"}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Fatalf("退出后 open 参数不符：got=%v want=%v", gotArgs, wantArgs)
	}
	if slices.Contains(gotArgs, "-n") {
		t.Fatalf("退出后重启绝不能携带 -n，否则会造成第二个 Dock 图标：%v", gotArgs)
	}
}

func TestDarwinDeferredSwapRollsBackWhenStagedBundleMissing(t *testing.T) {
	sandbox := t.TempDir()
	targetApp := filepath.Join(sandbox, "Plume.app")
	makeDarwinTestBundle(t, targetApp, "v0.1.0")

	argsOut := filepath.Join(t.TempDir(), "open-args.txt")
	fakeOpen := filepath.Join(t.TempDir(), "fake-open.sh")
	if err := os.WriteFile(fakeOpen, []byte("#!/bin/sh\necho called > \""+argsOut+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	prevOpen := darwinOpenBinary
	darwinOpenBinary = fakeOpen
	t.Cleanup(func() { darwinOpenBinary = prevOpen })

	holder := exec.Command("/bin/cat")
	stdin, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	_ = stdin.Close()
	_ = holder.Wait()

	missingNew := filepath.Join(sandbox, ".plume-ota-new-missing.app")
	cmd := exec.Command("/bin/sh", buildDarwinDeferredSwapArgs(darwinDeferredSwapRequest{
		WaitPID:      holder.Process.Pid,
		TargetApp:    targetApp,
		StagedNewApp: missingNew,
		Relaunch:     true,
	})...)
	if err := cmd.Run(); err == nil {
		t.Fatal("暂存新包缺失时退出后替换脚本必须返回非零退出码")
	}
	if pathExists(targetApp + ".prev") {
		t.Fatal("回滚完成后不得残留 .prev 目录")
	}
	got, err := os.ReadFile(filepath.Join(targetApp, "Contents", "MacOS", "Plume"))
	if err != nil || string(got) != "bin-v0.1.0" {
		t.Fatalf("新包移入失败时必须从 .prev 完整回滚原 .app，got=%q err=%v", string(got), err)
	}
	if pathExists(argsOut) {
		t.Fatal("替换失败回滚后不得拉起 open")
	}
}

func TestDarwinStartupCleanupRemovesStaleNewBundles(t *testing.T) {
	sandbox := t.TempDir()
	targetApp := filepath.Join(sandbox, "Plume.app")
	makeDarwinTestBundle(t, targetApp, "v0.2.0")

	stalePrev := targetApp + ".prev"
	staleNew := filepath.Join(sandbox, ".plume-ota-new-12345.app")
	makeDarwinTestBundle(t, stalePrev, "v0.1.0")
	makeDarwinTestBundle(t, staleNew, "v0.2.0-aborted")

	if err := CleanupPendingOldFilesInDir(targetApp); err != nil {
		t.Fatalf("CleanupPendingOldFilesInDir failed: %v", err)
	}
	if pathExists(stalePrev) {
		t.Fatal("启动期清理必须移除残留 .prev")
	}
	if pathExists(staleNew) {
		t.Fatal("启动期清理必须移除异常中断残留的 .plume-ota-new-*.app")
	}
	if !pathExists(targetApp) {
		t.Fatal("启动期清理不得误删正式 Plume.app")
	}
}

// 旧进程迟迟不退时不能无限等下去：放弃这次替换、保留旧版本，并留下记号供下次启动提示。
func TestDarwinSwapGivesUpWhenOldProcessNeverExits(t *testing.T) {
	prevLimit := darwinSwapWaitLimit
	darwinSwapWaitLimit = 300 * time.Millisecond
	t.Cleanup(func() { darwinSwapWaitLimit = prevLimit })

	sandbox := t.TempDir()
	targetApp, stagedApp := filepath.Join(sandbox, "Plume.app"), filepath.Join(sandbox, ".plume-ota-new-1.app")
	makeDarwinTestBundle(t, targetApp, "v0.1.0")
	makeDarwinTestBundle(t, stagedApp, "v0.2.0")
	holder := exec.Command("/bin/sleep", "60")
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = holder.Process.Kill()
		_ = holder.Wait()
	})

	if err := spawnDarwinDeferredSwap(darwinDeferredSwapRequest{
		WaitPID: holder.Process.Pid, TargetApp: targetApp, StagedNewApp: stagedApp, FailureMarker: swapFailureMarkerPath(sandbox),
	}); err != nil {
		t.Fatal(err)
	}
	waitDarwinCond(t, 10*time.Second, "放弃等待并留下记号", func() bool { return pathExists(swapFailureMarkerPath(sandbox)) })
	if pathExists(stagedApp) {
		t.Error("放弃后应清掉暂存的新版本")
	}
	if raw, err := os.ReadFile(filepath.Join(targetApp, "Contents", "MacOS", "Plume")); err != nil || string(raw) != "bin-v0.1.0" {
		t.Errorf("旧版本必须原样保留：%q %v", raw, err)
	}
}
