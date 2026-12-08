// engines_binary_digest.go 对清单声明的 binaries 与 SearchHints 用纯本地 os.Stat 计算 cliBinaryStatDigest（零子进程）。
package extproviders

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/runtime/procstdio"
)

var windowsDigestAllowedExts = []string{".exe", ".cmd", ".bat", ".com"}

// computeCLIBinaryStatDigest 对声明的 binaries + SearchHints 用纯本地 os.Stat 计算 (resolvedPath, size, mtime) 摘要。
// 全程不拉起任何 CLI 子进程，确保缓存指纹校验达到微秒级且可精确感知二进制升级或路径切换。
func computeCLIBinaryStatDigest(binaries []string, hints []pluginapi.BinarySearchHint, goos string, env map[string]string) string {
	cleanBins := normalizeDigestBinaries(binaries)
	if len(cleanBins) == 0 {
		return "none"
	}
	if goos == "" {
		goos = runtime.GOOS
	}
	dirs := collectDigestSearchDirs(goos, env, hints)
	pathExt := envLookupCaseAware(env, "PATHEXT", goos == "windows")

	h := sha256.New()
	for _, bin := range cleanBins {
		resolvedPath, size, mtimeNano, found := statBinaryInDirs(bin, dirs, goos, pathExt)
		if found {
			fmt.Fprintf(h, "%s\x00%s\x00%d\x00%d\n", bin, resolvedPath, size, mtimeNano)
		} else {
			fmt.Fprintf(h, "%s\x00missing\x000\x000\n", bin)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func normalizeDigestBinaries(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, b := range raw {
		clean := strings.TrimSpace(b)
		if clean == "" {
			continue
		}
		key := strings.ToLower(clean)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, clean)
	}
	slices.Sort(out)
	return out
}

func collectDigestSearchDirs(goos string, env map[string]string, hints []pluginapi.BinarySearchHint) []string {
	isWin := goos == "windows"
	pathEntries := splitOSPathList(envLookupCaseAware(env, "PATH", isWin), goos)
	var hintDirs []string
	for i, hint := range hints {
		if i >= pluginapi.MaxSearchHintsPerCap {
			break
		}
		expanded, err := procstdio.ExpandSearchHint(hint, goos, env)
		if err != nil {
			continue
		}
		hintDirs = append(hintDirs, expanded...)
	}
	fallbacks := defaultDigestFallbackDirs(goos, env)
	seen := make(map[string]struct{}, len(pathEntries)+len(hintDirs)+len(fallbacks))
	out := make([]string, 0, len(pathEntries)+len(hintDirs)+len(fallbacks))
	add := func(raw string) {
		dir := trimQuotedPathDir(raw, isWin)
		if dir == "" {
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
	for _, d := range pathEntries {
		add(d)
	}
	for _, d := range hintDirs {
		add(d)
	}
	for _, d := range fallbacks {
		add(d)
	}
	return out
}

func defaultDigestFallbackDirs(goos string, env map[string]string) []string {
	if goos == "windows" {
		localApp := trimQuotedPathDir(envLookupCaseAware(env, "LOCALAPPDATA", true), true)
		appData := trimQuotedPathDir(envLookupCaseAware(env, "APPDATA", true), true)
		var out []string
		if appData != "" {
			out = append(out, filepath.Join(appData, "npm"))
		}
		if localApp != "" {
			out = append(out,
				filepath.Join(localApp, "pnpm"),
				filepath.Join(localApp, "Volta", "bin"),
				filepath.Join(localApp, "mise", "shims"),
			)
		}
		return out
	}
	home := trimQuotedPathDir(env["HOME"], false)
	if home == "" && goos == runtime.GOOS {
		if h, err := os.UserHomeDir(); err == nil {
			home = h
		}
	}
	var out []string
	if home != "" {
		out = append(out,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".volta", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, ".cargo", "bin"),
			filepath.Join(home, ".local", "share", "mise", "shims"),
			filepath.Join(home, ".asdf", "shims"),
		)
	}
	return append(out, "/opt/homebrew/bin", "/usr/local/bin")
}

func statBinaryInDirs(binary string, dirs []string, goos, pathExt string) (resolvedPath string, size, mtimeNano int64, found bool) {
	candidates := digestCandidateNames(binary, goos, pathExt)
	for _, dir := range dirs {
		for _, name := range candidates {
			full := filepath.Join(dir, name)
			info, err := os.Stat(full)
			if err != nil || info.IsDir() {
				continue
			}
			if goos != "windows" && info.Mode()&0o111 == 0 {
				continue
			}
			return full, info.Size(), info.ModTime().UTC().UnixNano(), true
		}
	}
	return "", 0, 0, false
}

func digestCandidateNames(binary, goos, pathExt string) []string {
	if goos != "windows" {
		return []string{binary}
	}
	seen := make(map[string]struct{}, len(windowsDigestAllowedExts)+1)
	var out []string
	add := func(name string) {
		key := strings.ToLower(name)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, name)
	}
	low := strings.ToLower(binary)
	for _, ext := range windowsDigestAllowedExts {
		if strings.HasSuffix(low, ext) {
			add(binary)
			break
		}
	}
	for _, part := range strings.Split(pathExt, ";") {
		ext := strings.ToLower(strings.TrimSpace(part))
		if slices.Contains(windowsDigestAllowedExts, ext) {
			add(binary + ext)
		}
	}
	for _, ext := range windowsDigestAllowedExts {
		add(binary + ext)
	}
	return out
}

func envLookupCaseAware(env map[string]string, key string, caseInsensitive bool) string {
	if !caseInsensitive {
		return env[key]
	}
	if v, ok := env[key]; ok {
		return v
	}
	for k, v := range env {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}
