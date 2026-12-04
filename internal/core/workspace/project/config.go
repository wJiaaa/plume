// config.go 负责安全读取并校验项目级配置文件 <cwd>/.plume/config.json，防软链穿透且绝不回显原始文件内容。
package project

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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

// ProjectConfig 是读取 `<cwd>/.plume/config.json` 后的安全配置、全量覆写字段、结构化差异明细与兼容告警。
type ProjectConfig struct {
	Found          bool
	Path           string
	PermissionMode string
	Effective      EffectiveOverrides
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
	return LoadProjectConfigWithGlobal(cwd, GlobalSnapshot{PermissionMode: globalMode})
}

// LoadProjectConfigWithGlobal 按完整全局设置基线读取 `<cwd>/.plume/config.json`，解析全部 7 类允许覆写字段并生成差异明细。
func LoadProjectConfigWithGlobal(cwd string, global GlobalSnapshot) ProjectConfig {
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

	// 兼容 Windows 编辑器保存的 UTF-8 BOM。
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})

	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		detail := "invalid JSON"
		var synErr *json.SyntaxError
		if errors.As(err, &synErr) && synErr.Offset > 0 {
			detail = fmt.Sprintf("offset %d", synErr.Offset)
		}
		return projectConfigError(cfgPath, locales.ProjectCfgInvalidJSONAt(cfgPath, detail))
	}
	data, ok := decoded.(map[string]any)
	if !ok || data == nil {
		return projectConfigError(cfgPath, locales.ProjectCfgNotObject(cfgPath))
	}

	return applyProjectConfigMap(cfgPath, data, global)
}

// sanitizeConfigToken 截断未知权限值并过滤控制字符，避免把仓库内恶意原文大段回显到 UI 告警中。
func sanitizeConfigToken(raw string) string {
	r := []rune(strings.TrimSpace(raw))
	if len(r) > 24 {
		r = append(r[:24], '…')
	}
	return strconv.Quote(string(r))
}

// Signature 返回全局快照的零堆分配 FNV-1a 64 位指纹，用于渲染帧内 O(n) 快速判定工作区项目配置缓存失效。
func (g GlobalSnapshot) Signature() uint64 {
	const (
		offset64 = uint64(14695981039346656037)
		prime64  = uint64(1099511628211)
	)
	h := offset64
	mixU64 := func(v uint64) {
		h ^= v
		h *= prime64
	}
	mixStr := func(s string) {
		mixU64(uint64(len(s)))
		for i := 0; i < len(s); i++ {
			h ^= uint64(s[i])
			h *= prime64
		}
	}
	mixRule := func(r *RetryRuleConfig) {
		if r == nil {
			mixU64(0)
			return
		}
		mixU64(1)
		if r.HasRetries {
			mixU64(2)
		}
		if r.Retries != nil {
			mixU64(uint64(*r.Retries) + 10)
		}
		if r.Strategy != nil {
			mixStr(*r.Strategy)
		}
		if r.IntervalMs != nil {
			mixU64(uint64(*r.IntervalMs) + 100)
		}
		if r.MaxIntervalMs != nil {
			mixU64(uint64(*r.MaxIntervalMs) + 1000)
		}
	}
	mixStr(g.PermissionMode)
	mixStr(g.DefaultModel)
	mixU64(uint64(len(g.FavoriteModels)))
	for _, m := range g.FavoriteModels {
		mixStr(m)
	}
	mixStr(g.ImageModel)
	mixStr(g.Thinking)
	mixStr(g.CustomInstructions)
	mixStr(g.Tone)
	if g.RetryPolicy != nil {
		mixU64(1)
		mixRule(g.RetryPolicy.Network)
		mixRule(g.RetryPolicy.Upstream)
	} else {
		mixU64(0)
	}
	return h
}
