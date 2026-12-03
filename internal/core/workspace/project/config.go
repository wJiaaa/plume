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

	"plume/internal/infra/locales"
)

// ConfigOverride 描述一条被项目级配置文件实际覆盖的设置项（用于常规设置页明示项目值与全局值差异）。
type ConfigOverride struct {
	Key          string
	Kind         string // "scalar" | "array"
	ProjectValue string
	GlobalValue  string
}

// ProjectConfig 是读取 `<cwd>/.plume/config.json` 后的安全配置、结构化覆写明细与兼容告警。
type ProjectConfig struct {
	Found          bool
	Path           string
	PermissionMode string
	Error          string
	Overrides      []ConfigOverride
	Loosened       []string
	Refused        []string
	Warnings       []string
}

const maxProjectConfigBytes = 256 * 1024

func projectConfigError(cfgPath, msg string) ProjectConfig {
	return ProjectConfig{
		Found:    true,
		Path:     cfgPath,
		Error:    msg,
		Warnings: []string{msg},
	}
}

// LoadProjectConfig 只读 `<cwd>/.plume/config.json` 一处（不向上查找），用 Lstat 防符号链接穿透并收集结构化覆写与告警。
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
		return projectConfigError(cfgPath, locales.ProjectCfgReadFailed("directory unreadable"))
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 {
		return projectConfigError(cfgPath, locales.ProjectCfgSymlinkIgnored())
	}
	if !dirInfo.IsDir() {
		return ProjectConfig{}
	}

	info, err := os.Lstat(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ProjectConfig{}
		}
		return projectConfigError(cfgPath, locales.ProjectCfgReadFailed("file unreadable"))
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return projectConfigError(cfgPath, locales.ProjectCfgSymlinkIgnored())
	}
	if !info.Mode().IsRegular() || info.Size() > maxProjectConfigBytes {
		return projectConfigError(cfgPath, locales.ProjectCfgReadFailed("config file is irregular or exceeds 256 KiB"))
	}

	// 二次核验真实路径仍在 cwd 目录内，防止上层目录竞态替换。
	cwdCanon, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		cwdCanon = filepath.Clean(cwd)
	}
	cfgCanon, err := filepath.EvalSymlinks(cfgPath)
	if err != nil {
		return projectConfigError(cfgPath, locales.ProjectCfgReadFailed("cannot resolve path"))
	}
	cwdCmp, cfgCmp := cwdCanon, cfgCanon
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		cwdCmp = strings.ToLower(cwdCmp)
		cfgCmp = strings.ToLower(cfgCmp)
	}
	rel, err := filepath.Rel(cwdCmp, cfgCmp)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return projectConfigError(cfgPath, locales.ProjectCfgSymlinkIgnored())
	}

	f, err := os.Open(cfgPath)
	if err != nil {
		return projectConfigError(cfgPath, locales.ProjectCfgReadFailed("open failed"))
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxProjectConfigBytes+1))
	_ = f.Close()
	if err != nil || len(raw) > maxProjectConfigBytes {
		return projectConfigError(cfgPath, locales.ProjectCfgReadFailed("config file read failed or too large"))
	}

	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return projectConfigError(cfgPath, locales.ProjectCfgInvalidJSON())
	}
	res := ProjectConfig{Found: true, Path: cfgPath}
	forbidden := []string{"providers", "apiKey", "credentials", "githubToken", "mcpServers", "sessionManager", "hooks", "alwaysAllow"}
	for _, key := range forbidden {
		if _, exists := data[key]; exists {
			res.Refused = append(res.Refused, key)
			res.Warnings = append(res.Warnings, locales.ProjectCfgSensitiveIgnored(key))
		}
	}
	if pm, ok := data["permissionMode"].(string); ok && pm != "" {
		if _, valid := permStrictness(pm); !valid {
			res.Loosened = append(res.Loosened, "permissionMode")
			res.Warnings = append(res.Warnings, locales.ProjectCfgInvalidPermissionMode(sanitizeConfigToken(pm)))
		} else {
			effGlobal := strings.TrimSpace(globalMode)
			if effGlobal == "" {
				effGlobal = PermAuto
			}
			eff, tightened := EffectivePermission(globalMode, pm)
			if tightened {
				res.PermissionMode = eff
				res.Overrides = append(res.Overrides, ConfigOverride{
					Key:          "permissionMode",
					Kind:         "scalar",
					ProjectValue: strconv.Quote(eff),
					GlobalValue:  strconv.Quote(effGlobal),
				})
			} else if pm != eff {
				res.Loosened = append(res.Loosened, "permissionMode")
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
