// resolve_paths.go 实现跨平台可执行文件搜索目录收集，补齐 Windows 常见安装器、包管理器及 Microsoft Store 路径。
package procstdio

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const (
	codexBinaryStem        = "codex"
	codexStorePkgDirPrefix = "openai.codex_"
)

// collectSearchDirs 按 PATH 优先、平台常见安装目录兜底的顺序汇总候选目录，并完成去重与 WSL 路径防污染。
func collectSearchDirs(binary, goos string, inWSL bool, env map[string]string) []string {
	isWin := goos == "windows"
	rawPath := envGetCaseAware(env, "PATH", isWin)
	entries := splitPathListForOS(rawPath, goos)

	var fallbacks []string
	if isWin {
		fallbacks = collectWindowsFallbackDirs(binary, goos, env)
	} else {
		fallbacks = collectPOSIXFallbackDirs()
	}

	seen := make(map[string]struct{}, len(entries)+len(fallbacks))
	out := make([]string, 0, len(entries)+len(fallbacks))
	appendDir := func(raw string) {
		dir := normalizePathDir(raw, isWin)
		if dir == "" {
			return
		}
		if inWSL && isWSLWindowsMountPath(dir) {
			return
		}
		key := dir
		if isWin {
			key = strings.ToLower(dir)
		}
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, dir)
	}
	for _, d := range entries {
		appendDir(d)
	}
	for _, d := range fallbacks {
		appendDir(d)
	}
	return out
}

func collectPOSIXFallbackDirs() []string {
	var dirs []string
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"))
	}
	return append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
}

// collectWindowsFallbackDirs 汇总 Windows GUI 进程常见缺失的用户级与包管理器安装目录。
// 仅在 PATH 未命中时生效，优先返回真实二进制目录，最后再回退到 WindowsApps 别名目录。
func collectWindowsFallbackDirs(binary, goos string, env map[string]string) []string {
	stem, _ := splitAllowedExt(binary, windowsAllowedExts)
	if stem == "" {
		stem = binary
	}

	localApp := normalizePathDir(envGetCaseAware(env, "LOCALAPPDATA", true), true)
	appData := normalizePathDir(envGetCaseAware(env, "APPDATA", true), true)
	programFiles := normalizePathDir(envGetCaseAware(env, "ProgramFiles", true), true)
	nvmSymlink := normalizePathDir(envGetCaseAware(env, "NVM_SYMLINK", true), true)
	home := resolveWindowsHomeDir(goos, env)

	var dirs []string
	if localApp != "" {
		dirs = append(dirs,
			filepath.Join(localApp, stem, "bin"),
			filepath.Join(localApp, "Programs", stem, "bin"),
		)
	}
	if strings.EqualFold(stem, codexBinaryStem) {
		dirs = append(dirs, collectWindowsCodexDirs(localApp, programFiles)...)
	}
	if appData != "" {
		dirs = append(dirs, filepath.Join(appData, "npm"))
	}
	if nvmSymlink != "" {
		dirs = append(dirs, nvmSymlink)
	}
	if localApp != "" {
		dirs = append(dirs,
			filepath.Join(localApp, "pnpm"),
			filepath.Join(localApp, "Yarn", "bin"),
			filepath.Join(localApp, "Microsoft", "WinGet", "Links"),
		)
	}
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".volta", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, "scoop", "shims"),
			filepath.Join(home, ".cargo", "bin"),
			filepath.Join(home, ".local", "share", "mise", "shims"),
		)
	}
	if localApp != "" {
		// WindowsApps 放在真实安装目录之后，避免先撞到执行别名重解析点。
		dirs = append(dirs, filepath.Join(localApp, "Microsoft", "WindowsApps"))
	}
	return dirs
}

// collectWindowsCodexDirs 探测 OpenAI Codex 在 Windows 上的官方独立安装器与 Microsoft Store (MSIX) 目录。
func collectWindowsCodexDirs(localApp, programFiles string) []string {
	var dirs []string
	if localApp != "" {
		dirs = append(dirs, filepath.Join(localApp, "Programs", "OpenAI", "Codex", "bin"))
		dirs = append(dirs, scanCodexStoreBinDirs(filepath.Join(localApp, "Packages"))...)
	}
	if programFiles != "" {
		dirs = append(dirs, filepath.Join(programFiles, "OpenAI", "Codex", "bin"))
	}
	return dirs
}

func scanCodexStoreBinDirs(packagesRoot string) []string {
	entries, err := os.ReadDir(packagesRoot)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if strings.HasPrefix(strings.ToLower(entry.Name()), codexStorePkgDirPrefix) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	dirs := make([]string, 0, len(names))
	for _, name := range names {
		dirs = append(dirs, filepath.Join(packagesRoot, name, "LocalCache", "Local", "OpenAI", "Codex", "bin"))
	}
	return dirs
}

func resolveWindowsHomeDir(goos string, env map[string]string) string {
	if profile := normalizePathDir(envGetCaseAware(env, "USERPROFILE", true), true); profile != "" {
		return profile
	}
	drive := strings.TrimSpace(envGetCaseAware(env, "HOMEDRIVE", true))
	homePath := strings.TrimSpace(envGetCaseAware(env, "HOMEPATH", true))
	if drive != "" && homePath != "" {
		return normalizePathDir(drive+homePath, true)
	}
	if goos == runtime.GOOS {
		if home, err := os.UserHomeDir(); err == nil {
			return normalizePathDir(home, true)
		}
	}
	return ""
}

// normalizePathDir 清理路径首尾空白；Windows 安装器常在 PATH 条目外包裹双引号，按 cmd.exe 规则成对剥离。
func normalizePathDir(raw string, isWin bool) string {
	dir := strings.TrimSpace(raw)
	if isWin && len(dir) >= 2 && dir[0] == '"' && dir[len(dir)-1] == '"' {
		dir = strings.TrimSpace(dir[1 : len(dir)-1])
	}
	return dir
}

func isWindowsAppsPath(p string) bool {
	norm := strings.ToLower(strings.ReplaceAll(p, `\`, `/`))
	return strings.Contains(norm, "/microsoft/windowsapps/")
}
