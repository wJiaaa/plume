// resolve_paths_test.go 跨平台验证声明式 SearchHints 解析、自然版本号降序、越界拒绝及六大工具链目录发现。
package procstdio

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/host/capgate"
)

func createStubFile(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(p), err)
	}
	if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func TestNaturalVersionSortOrder(t *testing.T) {
	items := []string{
		"v0.9.9",
		"v0.10.2",
		"v0.10.10",
		"v2.0.0-beta.2",
		"v2.0.0-beta.10",
		"v2.0.0-rc.1",
		"v2.0.0",
		"current",
		"1.2.0",
		"v1.10.0",
	}
	slices.SortFunc(items, compareNaturalVersionDesc)
	want := []string{
		"v2.0.0",
		"v2.0.0-rc.1",
		"v2.0.0-beta.10",
		"v2.0.0-beta.2",
		"v1.10.0",
		"1.2.0",
		"v0.10.10",
		"v0.10.2",
		"v0.9.9",
		"current",
	}
	if !slices.Equal(items, want) {
		t.Fatalf("natural version sort mismatch:\n got: %v\nwant: %v", items, want)
	}
}

func TestExpandSearchHintsValidAndTraversalRejected(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	localApp := filepath.Join(root, "LocalApp")
	progFiles := filepath.Join(root, "ProgramFiles")
	fakeApps := filepath.Join(root, "Applications")
	fakeOpt := filepath.Join(root, "opt")
	fakeUsrLocal := filepath.Join(root, "usrlocal")

	origRoots := searchHintSystemRoots
	t.Cleanup(func() { searchHintSystemRoots = origRoots })
	searchHintSystemRoots = systemAnchorRoots{applications: fakeApps, opt: fakeOpt, usrLocal: fakeUsrLocal}

	// 构造带自然版本号的通配目录，验证降序展开。
	v09 := filepath.Join(home, ".vendor", "releases", "v0.9.9", "bin")
	v010 := filepath.Join(home, ".vendor", "releases", "v0.10.2", "bin")
	storeV1 := filepath.Join(localApp, "Packages", "Vendor.Tool_1.9", "LocalCache", "bin")
	storeV10 := filepath.Join(localApp, "Packages", "Vendor.Tool_1.10", "LocalCache", "bin")
	appBin := filepath.Join(fakeApps, "Sample.app", "Contents", "MacOS")
	for _, d := range []string{v09, v010, storeV1, storeV10, appBin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// macOS 展开：HOME glob 降序 + APPLICATIONS + OPT + USR_LOCAL，跳过 windows 专用提示。
	darwinHints := []pluginapi.BinarySearchHint{
		{Root: pluginapi.SearchHintRootHome, Subpath: ".vendor/releases", Glob: "v*/bin"},
		{Root: pluginapi.SearchHintRootApplications, Subpath: "Sample.app/Contents/MacOS", OS: "darwin"},
		{Root: pluginapi.SearchHintRootOpt, Subpath: "tools/bin", OS: "darwin"},
		{Root: pluginapi.SearchHintRootUsrLocal, Subpath: "bin"},
		{Root: pluginapi.SearchHintRootProgramFiles, Subpath: "Vendor/bin", OS: "windows"},
	}
	gotDarwin, err := ExpandSearchHints(darwinHints, "darwin", map[string]string{"HOME": home})
	if err != nil {
		t.Fatalf("ExpandSearchHints(darwin) failed: %v", err)
	}
	wantDarwin := []string{v010, v09, appBin, filepath.Join(fakeOpt, "tools", "bin"), filepath.Join(fakeUsrLocal, "bin")}
	if !slices.Equal(gotDarwin, wantDarwin) {
		t.Fatalf("darwin hint dirs mismatch:\n got: %v\nwant: %v", gotDarwin, wantDarwin)
	}

	// Windows 展开：LOCALAPPDATA Store 通配目录自然版本降序 + PROGRAMFILES。
	winHints := []pluginapi.BinarySearchHint{
		{Root: pluginapi.SearchHintRootLocalAppData, Subpath: "Packages", Glob: "Vendor.Tool_*/LocalCache/bin", OS: "windows"},
		{Root: pluginapi.SearchHintRootProgramFiles, Subpath: "Vendor/Tool/bin", OS: "windows"},
	}
	gotWin, err := ExpandSearchHints(winHints, "windows", map[string]string{
		"LOCALAPPDATA": localApp,
		"ProgramFiles": progFiles,
	})
	if err != nil {
		t.Fatalf("ExpandSearchHints(windows) failed: %v", err)
	}
	wantWin := []string{storeV10, storeV1, filepath.Join(progFiles, "Vendor", "Tool", "bin")}
	if !slices.Equal(gotWin, wantWin) {
		t.Fatalf("windows hint dirs mismatch:\n got: %v\nwant: %v", gotWin, wantWin)
	}

	// 严格拒绝 ../ 越界、绝对路径、反斜杠、冒号、NUL、控制字符、未知根锚点与超限条数。
	badHints := []pluginapi.BinarySearchHint{
		{Root: pluginapi.SearchHintRootHome, Subpath: "../etc"},
		{Root: pluginapi.SearchHintRootHome, Subpath: "a/../../etc"},
		{Root: pluginapi.SearchHintRootHome, Subpath: "/etc/passwd"},
		{Root: pluginapi.SearchHintRootHome, Subpath: `sub\dir`},
		{Root: pluginapi.SearchHintRootHome, Subpath: "C:/Windows"},
		{Root: pluginapi.SearchHintRootHome, Subpath: "bin\x00evil"},
		{Root: pluginapi.SearchHintRootHome, Subpath: "bin\nline"},
		{Root: pluginapi.SearchHintRootHome, Subpath: "v*/bin"},
		{Root: pluginapi.SearchHintRootHome, Glob: "../v*/bin"},
		{Root: pluginapi.SearchHintRootHome, Glob: "v..*/bin"},
		{Root: pluginapi.SearchHintRootHome, Glob: "**/bin"},
		{Root: pluginapi.SearchHintRootHome, Glob: "a*/b*/c*"},
		{Root: pluginapi.SearchHintRootHome},
		{Root: pluginapi.SearchHintRoot("ETC"), Subpath: "bin"},
		{Root: pluginapi.SearchHintRootHome, Subpath: "bin", OS: "plan9"},
	}
	for i, bh := range badHints {
		if _, err := ExpandSearchHint(bh, "linux", map[string]string{"HOME": home}); err == nil {
			t.Fatalf("bad hint #%d (%+v) must be rejected", i, bh)
		}
	}
	overLimit := make([]pluginapi.BinarySearchHint, pluginapi.MaxSearchHintsPerCap+1)
	for i := range overLimit {
		overLimit[i] = pluginapi.BinarySearchHint{Root: pluginapi.SearchHintRootHome, Subpath: "bin"}
	}
	if _, err := ExpandSearchHints(overLimit, "linux", map[string]string{"HOME": home}); err == nil {
		t.Fatal("expected >16 searchHints rejected")
	}
}

func TestPOSIXVersionedToolchainsPickHighestNaturalVersion(t *testing.T) {
	home := t.TempDir()
	// nvm: v0.10.2 必须胜过 v0.9.9。
	nvmOld := filepath.Join(home, ".nvm", "versions", "node", "v0.9.9", "bin")
	nvmNew := filepath.Join(home, ".nvm", "versions", "node", "v0.10.2", "bin")
	createStubFile(t, filepath.Join(nvmOld, "demo-cli"))
	createStubFile(t, filepath.Join(nvmNew, "demo-cli"))

	// fnm / mise / volta / bun / cargo 目录均应纳入兜底扫描。
	fnmOld := filepath.Join(home, ".local", "share", "fnm", "node-versions", "v20.9.0", "installation", "bin")
	fnmNew := filepath.Join(home, ".local", "share", "fnm", "node-versions", "v20.11.0", "installation", "bin")
	miseOld := filepath.Join(home, ".local", "share", "mise", "installs", "demo-cli", "0.9.9", "bin")
	miseNew := filepath.Join(home, ".local", "share", "mise", "installs", "demo-cli", "0.10.2", "bin")
	voltaOld := filepath.Join(home, ".volta", "tools", "image", "node", "18.9.0", "bin")
	voltaNew := filepath.Join(home, ".volta", "tools", "image", "node", "18.12.0", "bin")
	for _, d := range []string{fnmOld, fnmNew, miseOld, miseNew, voltaOld, voltaNew} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	dirs := collectSearchDirs("demo-cli", "linux", false, map[string]string{"HOME": home, "PATH": ""})
	assertOrder := func(higher, lower string) {
		t.Helper()
		hi, lo := slices.Index(dirs, higher), slices.Index(dirs, lower)
		if hi < 0 || lo < 0 || hi >= lo {
			t.Fatalf("expected %q before %q in search dirs, got hi=%d lo=%d dirs=%v", higher, lower, hi, lo, dirs)
		}
	}
	assertOrder(nvmNew, nvmOld)
	assertOrder(fnmNew, fnmOld)
	assertOrder(miseNew, miseOld)
	assertOrder(voltaNew, voltaOld)

	for _, mustInclude := range []string{
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, ".cargo", "bin"),
		filepath.Join(home, ".volta", "bin"),
		filepath.Join(home, ".local", "share", "mise", "shims"),
	} {
		if !slices.Contains(dirs, mustInclude) {
			t.Fatalf("expected toolchain dir %q in %v", mustInclude, dirs)
		}
	}

	// 真实解析应选中自然版本更高的 v0.10.2 二进制。
	res, err := resolveWithEnv(ResolveRequest{Binary: "demo-cli"}, "linux", "amd64", false, map[string]string{"HOME": home, "PATH": ""}, nil)
	want := filepath.Join(nvmNew, "demo-cli")
	if err != nil || !res.Found || res.Path != want {
		t.Fatalf("expected highest natural version %q, got res=%+v err=%v", want, res, err)
	}
}

func TestResolveWindowsGenericFallbacksAndQuotedPATH(t *testing.T) {
	cases := []struct {
		name    string
		relPath func(root string) string
		env     func(root string) map[string]string
	}{
		{
			name: "WinGet Links",
			relPath: func(root string) string {
				return filepath.Join(root, "Local", "Microsoft", "WinGet", "Links", "demo-cli.exe")
			},
			env: func(root string) map[string]string {
				return map[string]string{"LOCALAPPDATA": filepath.Join(root, "Local")}
			},
		},
		{
			name:    "Scoop shims",
			relPath: func(root string) string { return filepath.Join(root, "Home", "scoop", "shims", "demo-cli.cmd") },
			env: func(root string) map[string]string {
				return map[string]string{"USERPROFILE": filepath.Join(root, "Home")}
			},
		},
		{
			name:    "pnpm global bin",
			relPath: func(root string) string { return filepath.Join(root, "Local", "pnpm", "demo-cli.cmd") },
			env: func(root string) map[string]string {
				return map[string]string{"LOCALAPPDATA": filepath.Join(root, "Local")}
			},
		},
		{
			name:    "bun global bin",
			relPath: func(root string) string { return filepath.Join(root, "Home", ".bun", "bin", "demo-cli.exe") },
			env: func(root string) map[string]string {
				return map[string]string{"USERPROFILE": filepath.Join(root, "Home")}
			},
		},
		{
			name:    "cargo bin",
			relPath: func(root string) string { return filepath.Join(root, "Home", ".cargo", "bin", "demo-cli.exe") },
			env: func(root string) map[string]string {
				return map[string]string{"USERPROFILE": filepath.Join(root, "Home")}
			},
		},
		{
			name: "WindowsApps alias fallback",
			relPath: func(root string) string {
				return filepath.Join(root, "Local", "Microsoft", "WindowsApps", "demo-cli.exe")
			},
			env: func(root string) map[string]string {
				return map[string]string{"LOCALAPPDATA": filepath.Join(root, "Local")}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			want := tc.relPath(root)
			createStubFile(t, want)
			res, err := resolveWithEnv(ResolveRequest{Binary: "demo-cli"}, "windows", "amd64", false, tc.env(root), nil)
			if err != nil || !res.Found || res.Path != want {
				t.Fatalf("case %s: expected %q, got res=%+v err=%v", tc.name, want, res, err)
			}
		})
	}

	t.Run("quoted PATH entry stripped and wins over fallback", func(t *testing.T) {
		root := t.TempDir()
		quotedDir := filepath.Join(root, "Custom Path With Spaces")
		want := filepath.Join(quotedDir, "demo-cli.exe")
		createStubFile(t, want)
		localApp := filepath.Join(root, "Local")
		createStubFile(t, filepath.Join(localApp, "Programs", "demo-cli", "bin", "demo-cli.exe"))

		res, err := resolveWithEnv(
			ResolveRequest{Binary: "demo-cli"},
			"windows", "amd64", false,
			map[string]string{"Path": `"` + quotedDir + `"`, "LOCALAPPDATA": localApp},
			nil,
		)
		if err != nil || !res.Found || res.Path != want {
			t.Fatalf("expected quoted PATH %q to win, got res=%+v err=%v", want, res, err)
		}
	})

	t.Run("unsafe hint skipped in collectSearchDirsWithHints", func(t *testing.T) {
		home := t.TempDir()
		dirs := collectSearchDirsWithHints("demo-cli", "linux", false, map[string]string{"HOME": home}, []pluginapi.BinarySearchHint{
			{Root: pluginapi.SearchHintRootHome, Subpath: "../etc"},
		})
		for _, d := range dirs {
			if strings.HasSuffix(d, "/etc") || strings.Contains(d, "..") {
				t.Fatalf("unsafe hint leaked into search dirs: %q", d)
			}
		}
	})
}

func TestManagerHandleCapabilityForwardsSearchHintsOnResolveAndSpawn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell stub test")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	const binName = "plume-hint-only-cli-9f4a"
	hintDir := filepath.Join(home, ".custom-hint-tools", "bin")
	binPath := filepath.Join(hintDir, binName)
	if err := os.MkdirAll(hintDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\necho hint-spawn-ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	mgr := New(Config{})
	t.Cleanup(mgr.CloseAll)

	callerWithoutHints := capgate.CallerIdentity{
		PluginID:    "com.example.hint",
		InstanceGen: 1,
		Capabilities: []pluginapi.CapabilityGrant{{
			Name:     pluginapi.CapProcessStdio,
			Binaries: []string{binName},
		}},
	}
	rawNoHint, err := mgr.HandleCapability(context.Background(), capgate.Request{
		Caller:  callerWithoutHints,
		Action:  "resolve",
		Payload: json.RawMessage(`{"binary":"` + binName + `"}`),
	})
	if err != nil {
		t.Fatalf("resolve without hints error: %v", err)
	}
	var noHintRes ResolveResult
	if err := json.Unmarshal(rawNoHint, &noHintRes); err != nil {
		t.Fatal(err)
	}
	if noHintRes.Found {
		t.Fatalf("expected binary hidden without SearchHints, got %+v", noHintRes)
	}

	callerWithHints := capgate.CallerIdentity{
		PluginID:    "com.example.hint",
		InstanceGen: 1,
		Capabilities: []pluginapi.CapabilityGrant{{
			Name:     pluginapi.CapProcessStdio,
			Binaries: []string{binName},
			SearchHints: []pluginapi.BinarySearchHint{{
				Root:    pluginapi.SearchHintRootHome,
				Subpath: ".custom-hint-tools/bin",
			}},
		}},
	}
	rawWithHint, err := mgr.HandleCapability(context.Background(), capgate.Request{
		Caller:  callerWithHints,
		Action:  "resolve",
		Payload: json.RawMessage(`{"binary":"` + binName + `"}`),
	})
	if err != nil {
		t.Fatalf("resolve with hints error: %v", err)
	}
	var withHintRes ResolveResult
	if err := json.Unmarshal(rawWithHint, &withHintRes); err != nil {
		t.Fatal(err)
	}
	if !withHintRes.Found || withHintRes.Path != binPath {
		t.Fatalf("expected resolve to find %q via SearchHints, got %+v", binPath, withHintRes)
	}

	// 验证 spawn 同样转发 SearchHints 并成功启动目标二进制。
	workDir := t.TempDir()
	rawSpawn, err := mgr.HandleCapability(context.Background(), capgate.Request{
		Caller:  callerWithHints,
		Action:  "spawn",
		Payload: json.RawMessage(`{"binary":"` + binName + `","cwd":` + mustJSONString(t, workDir) + `,"sandbox":"none"}`),
	})
	if err != nil {
		t.Fatalf("spawn with hints error: %v", err)
	}
	var spawnRes SpawnResult
	if err := json.Unmarshal(rawSpawn, &spawnRes); err != nil {
		t.Fatal(err)
	}
	if spawnRes.ProcID == "" {
		t.Fatalf("expected non-empty procId from hinted spawn, got %+v", spawnRes)
	}
}

func mustJSONString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
