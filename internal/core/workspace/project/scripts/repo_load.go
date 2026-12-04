// repo_load.go 实现 <projectRoot>/.plume/scripts.json 的双重软链拦截、根路径归属校验与只读解析（绝不自动执行）。
package scripts

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const maxRepoScriptsBytes = 512 * 1024

// LoadRepoScripts 只读解析 <projectRoot>/.plume/scripts.json（对 .plume 与 scripts.json 双重 Lstat 拒软链并核验根路径边界，绝不自动执行）。
func LoadRepoScripts(projectRoot string) RepoScriptsResult {
	trimmed := strings.TrimSpace(projectRoot)
	if trimmed == "" {
		return RepoScriptsResult{Status: RepoScriptsMissing}
	}
	root := filepath.Clean(trimmed)
	plumeDir := filepath.Join(root, ".plume")
	p := filepath.Join(plumeDir, "scripts.json")

	dirInfo, err := os.Lstat(plumeDir)
	if err != nil {
		if os.IsNotExist(err) {
			return RepoScriptsResult{Status: RepoScriptsMissing, Path: p}
		}
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: err.Error()}
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: ".plume must be a real non-symlink directory"}
	}

	info, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return RepoScriptsResult{Status: RepoScriptsMissing, Path: p}
		}
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: err.Error()}
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: "scripts.json must be a regular non-symlink file"}
	}
	if info.Size() > maxRepoScriptsBytes {
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: "scripts.json exceeds 512 KiB limit"}
	}

	resolvedRoot, rerr := filepath.EvalSymlinks(root)
	if rerr != nil {
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: rerr.Error()}
	}
	resolvedFile, ferr := filepath.EvalSymlinks(p)
	if ferr != nil {
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: ferr.Error()}
	}
	if !withinOrIs(resolvedRoot, resolvedFile) {
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: "scripts.json escapes project root"}
	}

	f, err := os.Open(resolvedFile)
	if err != nil {
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: err.Error()}
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxRepoScriptsBytes+1))
	if err != nil {
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: err.Error()}
	}
	if len(raw) > maxRepoScriptsBytes {
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: "scripts.json exceeds 512 KiB limit"}
	}

	var doc struct {
		Scripts []ProjectScript `json:"scripts"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: "invalid JSON syntax"}
	}
	for i, s := range doc.Scripts {
		if strings.TrimSpace(s.Name) == "" {
			return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: fmt.Sprintf("scripts[%d]: name is required", i)}
		}
		if strings.TrimSpace(s.Command) == "" {
			return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: fmt.Sprintf("scripts[%d]: command is required", i)}
		}
		if s.Icon != "" && !IsValidIcon(s.Icon) {
			return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: fmt.Sprintf("scripts[%d]: unsupported icon %q", i, s.Icon)}
		}
	}
	return RepoScriptsResult{
		Status:  RepoScriptsOK,
		Path:    p,
		Scripts: NormalizeList(doc.Scripts, ""),
	}
}

// withinOrIs 判断 target 是否等于 root 或位于 root 目录内（按整段路径边界比较，macOS/Windows 下大小写不敏感）。
func withinOrIs(root, target string) bool {
	if root == "" || target == "" {
		return false
	}
	r := filepath.Clean(root)
	t := filepath.Clean(target)
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		r = strings.ToLower(r)
		t = strings.ToLower(t)
	}
	if r == t {
		return true
	}
	rel, err := filepath.Rel(r, t)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
