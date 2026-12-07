// resolve_paths_test.go 跨平台验证 Windows 下 Codex 与通用 CLI 的自动路径发现及优先级行为。
package procstdio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func createStubFile(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(p), err)
	}
	if err := os.WriteFile(p, []byte("stub"), 0o644); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func TestResolveWindowsCodexAutoDiscovery(t *testing.T) {
	t.Run("microsoft store package without PATH", func(t *testing.T) {
		localApp := t.TempDir()
		// 混入无关目录、同名文件与两个 Store 包目录（前一个为空，后一个含 codex.exe），验证确定性回落。
		if err := os.MkdirAll(filepath.Join(localApp, "Packages", "Other.App_123"), 0o755); err != nil {
			t.Fatal(err)
		}
		createStubFile(t, filepath.Join(localApp, "Packages", "OpenAI.Codex_not_a_dir"))
		if err := os.MkdirAll(filepath.Join(localApp, "Packages", "OpenAI.Codex_aaa"), 0o755); err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(localApp, "Packages", "OpenAI.Codex_8wekyb3d8bbwe", "LocalCache", "Local", "OpenAI", "Codex", "bin", "codex.exe")
		createStubFile(t, want)
		// 同时存在 WindowsApps 别名时，必须优先命中真实 Store 二进制目录。
		createStubFile(t, filepath.Join(localApp, "Microsoft", "WindowsApps", "codex.exe"))

		res, err := resolveWithEnv(
			ResolveRequest{Binary: "codex"},
			"windows", "amd64", false,
			map[string]string{
				"Path":         "",
				"LOCALAPPDATA": localApp,
				"PATHEXT":      ".COM;.EXE;.BAT;.CMD",
			},
			nil,
		)
		if err != nil || !res.Found || res.Path != want {
			t.Fatalf("expected Store codex.exe %q, got res=%+v err=%v", want, res, err)
		}
	})

	t.Run("official standalone installer wins over store and npm", func(t *testing.T) {
		root := t.TempDir()
		localApp := filepath.Join(root, "Local")
		appData := filepath.Join(root, "Roaming")
		want := filepath.Join(localApp, "Programs", "OpenAI", "Codex", "bin", "codex.exe")
		createStubFile(t, want)
		createStubFile(t, filepath.Join(localApp, "Packages", "OpenAI.Codex_abc", "LocalCache", "Local", "OpenAI", "Codex", "bin", "codex.exe"))
		createStubFile(t, filepath.Join(appData, "npm", "codex.cmd"))

		res, err := resolveWithEnv(
			ResolveRequest{Binary: "codex"},
			"windows", "amd64", false,
			map[string]string{
				"LOCALAPPDATA": localApp,
				"APPDATA":      appData,
			},
			nil,
		)
		if err != nil || !res.Found || res.Path != want {
			t.Fatalf("expected standalone codex.exe %q, got res=%+v err=%v", want, res, err)
		}
	})

	t.Run("program files and package manager fallbacks", func(t *testing.T) {
		cases := []struct {
			name    string
			relPath func(root string) string
			env     func(root string) map[string]string
		}{
			{
				name: "ProgramFiles OpenAI Codex",
				relPath: func(root string) string {
					return filepath.Join(root, "ProgramFiles", "OpenAI", "Codex", "bin", "codex.exe")
				},
				env: func(root string) map[string]string {
					return map[string]string{"ProgramFiles": filepath.Join(root, "ProgramFiles")}
				},
			},
			{
				name: "WinGet Links",
				relPath: func(root string) string {
					return filepath.Join(root, "Local", "Microsoft", "WinGet", "Links", "codex.exe")
				},
				env: func(root string) map[string]string {
					return map[string]string{"LOCALAPPDATA": filepath.Join(root, "Local")}
				},
			},
			{
				name:    "Scoop shims",
				relPath: func(root string) string { return filepath.Join(root, "Home", "scoop", "shims", "codex.cmd") },
				env: func(root string) map[string]string {
					return map[string]string{"USERPROFILE": filepath.Join(root, "Home")}
				},
			},
			{
				name:    "pnpm global bin",
				relPath: func(root string) string { return filepath.Join(root, "Local", "pnpm", "codex.cmd") },
				env: func(root string) map[string]string {
					return map[string]string{"LOCALAPPDATA": filepath.Join(root, "Local")}
				},
			},
			{
				name:    "bun global bin",
				relPath: func(root string) string { return filepath.Join(root, "Home", ".bun", "bin", "codex.exe") },
				env: func(root string) map[string]string {
					return map[string]string{"USERPROFILE": filepath.Join(root, "Home")}
				},
			},
			{
				name:    "WindowsApps alias fallback",
				relPath: func(root string) string { return filepath.Join(root, "Local", "Microsoft", "WindowsApps", "codex.exe") },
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
				res, err := resolveWithEnv(ResolveRequest{Binary: "codex"}, "windows", "amd64", false, tc.env(root), nil)
				if err != nil || !res.Found || res.Path != want {
					t.Fatalf("case %s: expected %q, got res=%+v err=%v", tc.name, want, res, err)
				}
			})
		}
	})

	t.Run("quoted PATH entry stripped and wins over fallback", func(t *testing.T) {
		root := t.TempDir()
		quotedDir := filepath.Join(root, "Custom Path With Spaces")
		want := filepath.Join(quotedDir, "codex.exe")
		createStubFile(t, want)
		localApp := filepath.Join(root, "Local")
		createStubFile(t, filepath.Join(localApp, "Programs", "OpenAI", "Codex", "bin", "codex.exe"))

		res, err := resolveWithEnv(
			ResolveRequest{Binary: "codex"},
			"windows", "amd64", false,
			map[string]string{
				"Path":         `"` + quotedDir + `"`,
				"LOCALAPPDATA": localApp,
			},
			nil,
		)
		if err != nil || !res.Found || res.Path != want {
			t.Fatalf("expected quoted PATH %q to win, got res=%+v err=%v", want, res, err)
		}
	})

	t.Run("non-codex binary does not scan OpenAI Codex dirs", func(t *testing.T) {
		localApp := t.TempDir()
		createStubFile(t, filepath.Join(localApp, "Packages", "OpenAI.Codex_123", "LocalCache", "Local", "OpenAI", "Codex", "bin", "other-cli.exe"))
		dirs := collectSearchDirs("other-cli", "windows", false, map[string]string{"LOCALAPPDATA": localApp})
		for _, d := range dirs {
			if strings.Contains(strings.ToLower(d), "openai") {
				t.Fatalf("non-codex binary unexpectedly scanned OpenAI dir: %q", d)
			}
		}
	})
}
