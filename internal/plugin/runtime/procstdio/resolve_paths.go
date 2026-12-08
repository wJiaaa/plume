// resolve_paths.go 实现跨平台通用可执行文件搜索目录收集与多工具链（nvm/fnm/bun/cargo/volta/mise）兜底目录发现。
package procstdio

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// collectSearchDirs 按 PATH 优先、平台常见安装与版本化工具链目录兜底的顺序汇总候选目录，并完成去重与 WSL 路径防污染。
func collectSearchDirs(binary, goos string, inWSL bool, env map[string]string) []string {
	return collectSearchDirsWithHints(binary, goos, inWSL, env, nil)
}

// collectSearchDirsWithHints 按 PATH -> SearchHints -> 平台通用与版本化工具链目录的顺序汇总并去重候选目录。
func collectSearchDirsWithHints(binary, goos string, inWSL bool, env map[string]string, hints []pluginapi.BinarySearchHint) []string {
	isWin := goos == "windows"
	rawPath := envGetCaseAware(env, "PATH", isWin)
	entries := splitPathListForOS(rawPath, goos)

	var hintDirs []string
	for i, h := range hints {
		if i >= pluginapi.MaxSearchHintsPerCap {
			break
		}
		expanded, err := ExpandSearchHint(h, goos, env)
		if err != nil {
			continue
		}
		hintDirs = append(hintDirs, expanded...)
	}

	var fallbacks []string
	if isWin {
		fallbacks = collectWindowsFallbackDirs(binary, goos, env)
	} else {
		fallbacks = collectPOSIXFallbackDirs(binary, goos, env)
	}

	seen := make(map[string]struct{}, len(entries)+len(hintDirs)+len(fallbacks))
	out := make([]string, 0, len(entries)+len(hintDirs)+len(fallbacks))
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
	for _, d := range hintDirs {
		appendDir(d)
	}
	for _, d := range fallbacks {
		appendDir(d)
	}
	return out
}

func collectPOSIXFallbackDirs(binary, goos string, env map[string]string) []string {
	home := resolveHomeDirForOS(goos, env)
	stem := strings.TrimSpace(binary)
	var dirs []string
	addIfSet := func(raw string, rel ...string) {
		if base := normalizePathDir(raw, false); base != "" {
			dirs = append(dirs, filepath.Join(append([]string{base}, rel...)...))
		}
	}
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".volta", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, ".cargo", "bin"),
			filepath.Join(home, ".local", "share", "mise", "shims"),
			filepath.Join(home, ".asdf", "shims"),
		)
	}
	addIfSet(env["VOLTA_HOME"], "bin")
	addIfSet(env["BUN_INSTALL"], "bin")
	addIfSet(env["CARGO_HOME"], "bin")
	addIfSet(env["MISE_DATA_DIR"], "shims")

	// 多工具链版本化目录扫描（nvm / fnm / mise / volta），按自然版本号降序优先选择最高版本。
	if nvmDir := normalizePathDir(env["NVM_DIR"], false); nvmDir != "" {
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(nvmDir, "versions", "node"), "bin")...)
	}
	if fnmDir := normalizePathDir(env["FNM_DIR"], false); fnmDir != "" {
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(fnmDir, "node-versions"), "installation", "bin")...)
	}
	if miseDir := normalizePathDir(env["MISE_DATA_DIR"], false); miseDir != "" {
		if stem != "" {
			dirs = append(dirs, scanVersionedSubdirs(filepath.Join(miseDir, "installs", stem), "bin")...)
		}
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(miseDir, "installs", "node"), "bin")...)
	}
	if voltaDir := normalizePathDir(env["VOLTA_HOME"], false); voltaDir != "" {
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(voltaDir, "tools", "image", "node"), "bin")...)
	}
	if home != "" {
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(home, ".nvm", "versions", "node"), "bin")...)
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(home, ".local", "share", "fnm", "node-versions"), "installation", "bin")...)
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(home, "Library", "Application Support", "fnm", "node-versions"), "installation", "bin")...)
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(home, ".fnm", "node-versions"), "installation", "bin")...)
		if stem != "" {
			dirs = append(dirs, scanVersionedSubdirs(filepath.Join(home, ".local", "share", "mise", "installs", stem), "bin")...)
		}
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(home, ".local", "share", "mise", "installs", "node"), "bin")...)
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(home, ".volta", "tools", "image", "node"), "bin")...)
	}
	return append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
}

// collectWindowsFallbackDirs 汇总 Windows GUI 进程常见缺失的用户级、包管理器与版本化工具链目录。
// 仅在 PATH 与 SearchHints 未命中时生效，优先返回真实二进制目录，最后再回退到 WindowsApps 别名目录。
func collectWindowsFallbackDirs(binary, goos string, env map[string]string) []string {
	stem, _ := splitAllowedExt(binary, windowsAllowedExts)
	if stem == "" {
		stem = binary
	}
	localApp := normalizePathDir(envGetCaseAware(env, "LOCALAPPDATA", true), true)
	appData := normalizePathDir(envGetCaseAware(env, "APPDATA", true), true)
	nvmSymlink := normalizePathDir(envGetCaseAware(env, "NVM_SYMLINK", true), true)
	home := resolveWindowsHomeDir(goos, env)

	var dirs []string
	if localApp != "" {
		dirs = append(dirs, filepath.Join(localApp, stem, "bin"), filepath.Join(localApp, "Programs", stem, "bin"))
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
			filepath.Join(localApp, "Volta", "bin"),
			filepath.Join(localApp, "mise", "shims"),
		)
	}
	for _, pair := range [][2]string{{"VOLTA_HOME", "bin"}, {"BUN_INSTALL", "bin"}, {"CARGO_HOME", "bin"}, {"MISE_DATA_DIR", "shims"}} {
		if base := normalizePathDir(envGetCaseAware(env, pair[0], true), true); base != "" {
			dirs = append(dirs, filepath.Join(base, pair[1]))
		}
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
	// Windows 版本化工具链目录（nvm / fnm / mise / volta），按自然版本号降序扫描。
	if nvmHome := normalizePathDir(envGetCaseAware(env, "NVM_HOME", true), true); nvmHome != "" {
		dirs = append(dirs, scanVersionedSubdirs(nvmHome)...)
	}
	if appData != "" {
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(appData, "nvm"))...)
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(appData, "fnm", "node-versions"), "installation")...)
	}
	if fnmDir := normalizePathDir(envGetCaseAware(env, "FNM_DIR", true), true); fnmDir != "" {
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(fnmDir, "node-versions"), "installation")...)
	}
	if localApp != "" {
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(localApp, "mise", "installs", stem), "bin")...)
		dirs = append(dirs, scanVersionedSubdirs(filepath.Join(localApp, "mise", "installs", "node"))...)
		// WindowsApps 放在真实安装目录之后，避免先撞到执行别名重解析点。
		dirs = append(dirs, filepath.Join(localApp, "Microsoft", "WindowsApps"))
	}
	return dirs
}

func resolveHomeDirForOS(goos string, env map[string]string) string {
	if goos == "windows" {
		return resolveWindowsHomeDir(goos, env)
	}
	if h := normalizePathDir(env["HOME"], false); h != "" {
		return h
	}
	if goos == runtime.GOOS {
		if home, err := os.UserHomeDir(); err == nil {
			return normalizePathDir(home, false)
		}
	}
	return ""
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
