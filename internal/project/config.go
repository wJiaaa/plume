// config.go 负责安全读取并校验项目级配置文件 <cwd>/.plume/config.json，防软链穿透且绝不回显原始文件内容。
package project

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"plume/internal/locales"
)

// ProjectConfig 是读取 `<cwd>/.plume/config.json` 后的安全配置与忽略告警。
type ProjectConfig struct {
	Found          bool
	Path           string
	PermissionMode string
	Warnings       []string
}

const maxProjectConfigBytes = 256 * 1024

// LoadProjectConfig 只读 `<cwd>/.plume/config.json` 一处（不向上查找），用 Lstat 防符号链接穿透并收集告警。
func LoadProjectConfig(cwd string, globalMode string) ProjectConfig {
	if strings.TrimSpace(cwd) == "" {
		return ProjectConfig{}
	}
	plumeDir := filepath.Join(cwd, ".plume")
	cfgPath := filepath.Join(plumeDir, "config.json")

	dirInfo, err := os.Lstat(plumeDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ProjectConfig{}
		}
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgReadFailed("directory unreadable")}}
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 {
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgSymlinkIgnored()}}
	}
	if !dirInfo.IsDir() {
		return ProjectConfig{}
	}

	info, err := os.Lstat(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ProjectConfig{}
		}
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgReadFailed("file unreadable")}}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgSymlinkIgnored()}}
	}
	if !info.Mode().IsRegular() || info.Size() > maxProjectConfigBytes {
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgReadFailed("config file is irregular or exceeds 256 KiB")}}
	}

	// 二次核验真实路径仍在 cwd 目录内，防止上层目录竞态替换。
	cwdCanon, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		cwdCanon = filepath.Clean(cwd)
	}
	cfgCanon, err := filepath.EvalSymlinks(cfgPath)
	if err != nil {
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgReadFailed("cannot resolve path")}}
	}
	cwdCmp, cfgCmp := cwdCanon, cfgCanon
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		cwdCmp = strings.ToLower(cwdCmp)
		cfgCmp = strings.ToLower(cfgCmp)
	}
	rel, err := filepath.Rel(cwdCmp, cfgCmp)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgSymlinkIgnored()}}
	}

	f, err := os.Open(cfgPath)
	if err != nil {
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgReadFailed("open failed")}}
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxProjectConfigBytes+1))
	_ = f.Close()
	if err != nil || len(raw) > maxProjectConfigBytes {
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgReadFailed("config file read failed or too large")}}
	}

	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgInvalidJSON()}}
	}
	res := ProjectConfig{Found: true, Path: cfgPath}
	forbidden := []string{"providers", "apiKey", "credentials", "githubToken", "mcpServers", "sessionManager", "hooks", "alwaysAllow"}
	for _, key := range forbidden {
		if _, exists := data[key]; exists {
			res.Warnings = append(res.Warnings, locales.ProjectCfgSensitiveIgnored(key))
		}
	}
	if pm, ok := data["permissionMode"].(string); ok && pm != "" {
		if _, valid := permStrictness(pm); !valid {
			res.Warnings = append(res.Warnings, locales.ProjectCfgInvalidPermissionMode(sanitizeConfigToken(pm)))
		} else {
			eff, tightened := EffectivePermission(globalMode, pm)
			if tightened {
				res.PermissionMode = eff
			} else if pm != eff {
				res.Warnings = append(res.Warnings, locales.ProjectCfgLoosenPermissionIgnored(strconv.Quote(pm)))
			}
		}
	}
	return res
}

// sanitizeConfigToken 截断未知权限值并过滤控制字符，避免把仓库内恶意原文大段回显到 UI 告警中。
func sanitizeConfigToken(raw string) string {
	r := []rune(strings.TrimSpace(raw))
	if len(r) > 24 {
		r = append(r[:24], '…')
	}
	return strconv.Quote(string(r))
}
