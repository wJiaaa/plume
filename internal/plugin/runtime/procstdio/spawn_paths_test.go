// spawn_paths_test.go 覆盖 ~/ 写白名单安全展开、${PLUME_TEMP_DIR} 参数注入、TempDirSeedFiles 受控拷贝与 Seatbelt 实测。
package procstdio

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/sandbox"
)

func TestValidateAllowWriteDirsHomeSubpathAndGuards(t *testing.T) {
	fakeHome := t.TempDir()
	dataDir := filepath.Join(fakeHome, ".plume-mygo")
	if err := os.MkdirAll(filepath.Join(fakeHome, ".gemini", "antigravity-cli"), 0o700); err != nil {
		t.Fatal(err)
	}
	origHome := spawnUserHomeDir
	t.Cleanup(func() { spawnUserHomeDir = origHome })
	spawnUserHomeDir = func() (string, error) { return fakeHome, nil }

	got, err := validateAllowWriteDirs([]string{"~/.gemini/antigravity-cli"}, dataDir)
	if err != nil {
		t.Fatalf("expected ~/.gemini/antigravity-cli allowed, got err=%v", err)
	}
	want := workspace.Canonical(filepath.Join(fakeHome, ".gemini", "antigravity-cli"))
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %v, want [%s]", got, want)
	}

	if runtime.GOOS != "windows" {
		outside := t.TempDir()
		symPath := filepath.Join(fakeHome, ".escape-link")
		if err := os.Symlink(outside, symPath); err != nil {
			t.Fatal(err)
		}
		if _, err := validateAllowWriteDirs([]string{"~/.escape-link/sub"}, dataDir); err == nil {
			t.Fatal("symlink escaping home must be rejected")
		}
	}

	badCases := []struct {
		raw  string
		code pluginapi.Code
	}{
		{"~", pluginapi.CodeInvalidArgument},
		{"~/", pluginapi.CodeInvalidArgument},
		{"~/.", pluginapi.CodePermissionDenied},
		{"~/../etc", pluginapi.CodeInvalidArgument},
		{"~/.ssh", pluginapi.CodePermissionDenied},
		{"~/.ssh/keys", pluginapi.CodePermissionDenied},
		{"~/.aws", pluginapi.CodePermissionDenied},
		{"~/.zshrc", pluginapi.CodePermissionDenied},
		{"~/.plume-mygo", pluginapi.CodePermissionDenied},
		{"~/.plume-mygo/plugin-data", pluginapi.CodePermissionDenied},
	}
	for _, tc := range badCases {
		_, err := validateAllowWriteDirs([]string{tc.raw}, dataDir)
		if err == nil {
			t.Fatalf("expected %q rejected, got nil", tc.raw)
		}
		var pe *pluginapi.Error
		if !errors.As(err, &pe) || pe.Code != tc.code {
			t.Fatalf("allowWriteDirs(%q) err=%v, want code %s", tc.raw, err, tc.code)
		}
	}
}

func TestExpandTempDirInArgsAndSeedTempDirFiles(t *testing.T) {
	fakeHome := t.TempDir()
	dataDir := filepath.Join(fakeHome, ".plume-mygo")
	origHome := spawnUserHomeDir
	t.Cleanup(func() { spawnUserHomeDir = origHome })
	spawnUserHomeDir = func() (string, error) { return fakeHome, nil }

	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(fakeHome, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(filepath.Join(".gemini", "antigravity-cli", "settings.json"), `{"auth":{"type":"oauth"}}`)
	mustWrite(filepath.Join(".gemini", "antigravity-cli", "cache", "antigravity-keyring-unavailable"), `1`)
	markerTime := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(filepath.Join(fakeHome, ".gemini", "antigravity-cli", "cache", "antigravity-keyring-unavailable"), markerTime, markerTime); err != nil {
		t.Fatal(err)
	}
	mustWrite(filepath.Join(".gemini", "config", "config.json"), `{"ok":true}`)
	mustWrite(filepath.Join(".gemini", "antigravity-cli", "conversations", "private.db"), "secret-db")
	mustWrite(filepath.Join(".gemini", "antigravity-cli", "oversized.bin"), strings.Repeat("a", maxTempDirSeedBytes+10))
	mustWrite(filepath.Join(".ssh", "id_rsa"), "private-key")

	if runtime.GOOS != "windows" {
		symSrc := filepath.Join(t.TempDir(), "outside.json")
		_ = os.WriteFile(symSrc, []byte("escaped"), 0o600)
		_ = os.Symlink(symSrc, filepath.Join(fakeHome, ".gemini", "antigravity-cli", "sym.json"))
	}

	if _, err := expandTempDirInArgs([]string{"--gemini-dir", TempDirArgPlaceholder}, ""); err == nil {
		t.Fatal("placeholder without tempDir must fail")
	}
	expanded, err := expandTempDirInArgs([]string{"acp", "--gemini-dir", TempDirArgPlaceholder}, "/tmp/private-1")
	if err != nil {
		t.Fatalf("expandTempDirInArgs failed: %v", err)
	}
	if !slices.Equal(expanded, []string{"acp", "--gemini-dir", "/tmp/private-1"}) {
		t.Fatalf("unexpected expanded args: %v", expanded)
	}

	dstTemp := t.TempDir()
	seeds := []TempDirSeedFile{
		{Source: "~/.gemini/antigravity-cli/settings.json", Target: "antigravity-cli/settings.json"},
		{Source: "~/.gemini/antigravity-cli/cache/antigravity-keyring-unavailable", Target: "antigravity-cli/cache/antigravity-keyring-unavailable"},
		{Source: "~/.gemini/config/config.json", Target: "config/config.json"},
		{Source: "~/.gemini/antigravity-cli/missing-token", Target: "antigravity-cli/missing-token"},
		{Source: "~/.gemini/antigravity-cli/oversized.bin", Target: "antigravity-cli/oversized.bin"},
		{Source: "~/.gemini/antigravity-cli/sym.json", Target: "antigravity-cli/sym.json"},
	}
	if err := seedTempDirFiles(dstTemp, seeds, dataDir); err != nil {
		t.Fatalf("seedTempDirFiles failed: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dstTemp, "antigravity-cli", "settings.json"))
	if err != nil || string(b) != `{"auth":{"type":"oauth"}}` {
		t.Fatalf("expected settings.json seeded, got %q err=%v", string(b), err)
	}
	markerInfo, err := os.Stat(filepath.Join(dstTemp, "antigravity-cli", "cache", "antigravity-keyring-unavailable"))
	if err != nil {
		t.Fatalf("expected keyring marker seeded, err=%v", err)
	}
	if diff := markerInfo.ModTime().Sub(markerTime); diff < -2*time.Second || diff > 2*time.Second {
		t.Fatalf("expected seeded file mtime preserved (want ~%v, got %v)", markerTime, markerInfo.ModTime())
	}
	if _, err := os.Stat(filepath.Join(dstTemp, "config", "config.json")); err != nil {
		t.Fatalf("expected config.json seeded, err=%v", err)
	}
	for _, skipped := range []string{
		filepath.Join(dstTemp, "antigravity-cli", "missing-token"),
		filepath.Join(dstTemp, "antigravity-cli", "oversized.bin"),
		filepath.Join(dstTemp, "antigravity-cli", "sym.json"),
		filepath.Join(dstTemp, "antigravity-cli", "conversations", "private.db"),
	} {
		if _, err := os.Stat(skipped); !os.IsNotExist(err) {
			t.Fatalf("path %q must not exist in seeded tempDir, err=%v", skipped, err)
		}
	}

	// 安全拒绝：受保护路径、非法 target、相对穿越源路径均必须 fail-closed。
	if err := seedTempDirFiles(dstTemp, []TempDirSeedFile{{Source: "~/.ssh/id_rsa", Target: "id_rsa"}}, dataDir); err == nil {
		t.Fatal("seeding from ~/.ssh must fail")
	}
	if err := seedTempDirFiles(dstTemp, []TempDirSeedFile{{Source: "~/.gemini/config/config.json", Target: "../escape"}}, dataDir); err == nil {
		t.Fatal("seeding with .. target must fail")
	}
	if err := seedTempDirFiles(dstTemp, []TempDirSeedFile{{Source: "/etc/hosts", Target: "hosts"}}, dataDir); err == nil {
		t.Fatal("seeding with absolute non-home source must fail")
	}
}

func TestSpawnSeatbeltHomeAllowWriteAndTempDirArgExpansion(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Seatbelt real write enforcement test is macOS-only")
	}
	if _, ok := sandbox.ProbeSeatbelt(); !ok {
		t.Skip("sandbox-exec unavailable")
	}

	fakeHome := t.TempDir()
	allowedDir := filepath.Join(fakeHome, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(allowedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(allowedDir, "settings.json"), []byte(`{"seeded":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	origHome := spawnUserHomeDir
	t.Cleanup(func() { spawnUserHomeDir = origHome })
	spawnUserHomeDir = func() (string, error) { return fakeHome, nil }

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	helperPath := filepath.Join(binDir, "demo-cli")
	if err := os.Symlink(exe, helperPath); err != nil {
		t.Fatal(err)
	}

	col := newEventCollector()
	mgr := New(Config{DataDir: filepath.Join(fakeHome, ".plume-mygo"), OnEvent: col.onEvent})
	t.Cleanup(mgr.CloseAll)

	// 1. 允许写入 ~/.gemini/antigravity-cli 时，目标文件写入成功。
	targetOK := filepath.Join(allowedDir, "session.db")
	res1, err := mgr.Spawn(context.Background(), "com.test.acp", SpawnRequest{
		Binary:         "demo-cli",
		OverridePath:   helperPath,
		Args:           []string{"-test.run=^TestProcStdioHelperProcess$"},
		CWDMode:        CWDModeIsolatedEmpty,
		SandboxMode:    SandboxModeWorkspaceWrite,
		AllowWriteDirs: []string{"~/.gemini/antigravity-cli"},
		Env:            map[string]string{testHelperEnvKey: "write-file", "TARGET_FILE": targetOK},
	})
	if err != nil {
		t.Fatalf("spawn allowed write failed: %v", err)
	}
	ev1 := waitExitEvent(t, col, res1.ProcID, 10*time.Second)
	if ev1.ExitCode != 0 {
		t.Fatalf("expected allowed write exit 0, got %d", ev1.ExitCode)
	}
	if _, err := os.Stat(targetOK); err != nil {
		t.Fatalf("expected file written in ~/.gemini/antigravity-cli: %v", err)
	}

	// 2. 精确核对 Seatbelt profile 只放行 ~/.gemini/antigravity-cli，不放行整个 ~/.gemini 或同级 ~/.gemini/antigravity，且 DataDir 仍被禁止写入。
	policy := sandbox.Policy{
		Mode:          sandbox.ModeWorkspaceWrite,
		WorkspaceRoot: "/private/tmp/isolated-cwd",
		DataDir:       "/Users/tester/.plume-mygo",
		ScratchDirs:   []string{"/Users/tester/.gemini/antigravity-cli"},
	}
	prof := sandbox.SeatbeltProfile(policy)
	if !strings.Contains(prof, `(subpath "/Users/tester/.gemini/antigravity-cli")`) {
		t.Fatalf("expected SBPL profile to allow antigravity-cli, got %s", prof)
	}
	if strings.Contains(prof, `(subpath "/Users/tester/.gemini")`) || strings.Contains(prof, `(subpath "/Users/tester/.gemini/antigravity")`) {
		t.Fatalf("SBPL profile must not widen write access beyond antigravity-cli: %s", prof)
	}
	targetDeny := filepath.Join(fakeHome, ".plume-mygo", "blocked.db")
	if err := os.MkdirAll(filepath.Dir(targetDeny), 0o700); err != nil {
		t.Fatal(err)
	}
	res2, err := mgr.Spawn(context.Background(), "com.test.acp", SpawnRequest{
		Binary:         "demo-cli",
		OverridePath:   helperPath,
		Args:           []string{"-test.run=^TestProcStdioHelperProcess$"},
		CWDMode:        CWDModeIsolatedEmpty,
		SandboxMode:    SandboxModeWorkspaceWrite,
		AllowWriteDirs: []string{"~/.gemini/antigravity-cli"},
		Env:            map[string]string{testHelperEnvKey: "write-file", "TARGET_FILE": targetDeny},
	})
	if err != nil {
		t.Fatalf("spawn denied write failed: %v", err)
	}
	ev2 := waitExitEvent(t, col, res2.ProcID, 10*time.Second)
	if ev2.ExitCode == 0 {
		t.Fatal("expected write to DataDir blocked by Seatbelt even when ~/.gemini/antigravity-cli is allowed")
	}

	// 3. TempDir + ${PLUME_TEMP_DIR} 展开 + TempDirSeedFiles 拷贝，子进程可读种子文件且可在临时目录写入，退出后自动回收。
	res3, err := mgr.Spawn(context.Background(), "com.test.acp", SpawnRequest{
		Binary:       "demo-cli",
		OverridePath: helperPath,
		Args:         []string{"-test.run=^TestProcStdioHelperProcess$", "--", "--gemini-dir", TempDirArgPlaceholder},
		CWDMode:      CWDModeIsolatedEmpty,
		SandboxMode:  SandboxModeWorkspaceWrite,
		TempDir:      true,
		TempDirSeedFiles: []TempDirSeedFile{
			{Source: "~/.gemini/antigravity-cli/settings.json", Target: "antigravity-cli/settings.json"},
		},
		Env: map[string]string{testHelperEnvKey: "verify-seeded-dir"},
	})
	if err != nil {
		t.Fatalf("spawn seeded tempdir failed: %v", err)
	}
	if res3.TempDir == "" {
		t.Fatal("expected non-empty TempDir in SpawnResult")
	}
	ev3 := waitExitEvent(t, col, res3.ProcID, 10*time.Second)
	if ev3.ExitCode != 0 {
		t.Fatalf("expected seeded tempdir helper exit 0, got %d", ev3.ExitCode)
	}
	// 等待 reap 收尾后确认 TempDir 被彻底删除。
	deadline := time.After(3 * time.Second)
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		if _, statErr := os.Stat(res3.TempDir); os.IsNotExist(statErr) {
			return
		}
		select {
		case <-tick.C:
		case <-deadline:
			_, statErr := os.Stat(res3.TempDir)
			t.Fatalf("expected TempDir %q removed after exit, err=%v", res3.TempDir, statErr)
		}
	}
}

func waitExitEvent(t *testing.T, col *eventCollector, procID string, timeout time.Duration) pluginapi.ProcessStdioEvent {
	t.Helper()
	select {
	case ev := <-col.exitChan(procID):
		return ev
	case <-time.After(timeout):
		raw, _ := json.Marshal(col.byProc[procID])
		t.Fatalf("timed out waiting for exit of %s, events=%s", procID, string(raw))
		return pluginapi.ProcessStdioEvent{}
	}
}
