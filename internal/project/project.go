// Package project 管理 Plume 的项目登记（projects.json）与项目级配置（.plume/config.json）。
//
// 一个项目有主目录 Path（新会话工作目录、Git 根目录）以及全部源目录 Folders（可额外只读访问）；
// 项目仓库里的 `.plume/config.json` 只能收紧权限，不能放宽本机设置。
package project

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"plume/internal/locales"
)

// PermissionRank 对齐三档权限模式（与 agent.PermissionMode 同名，数值越小越严格）。
const (
	PermAsk  = "ask"  // 请求批准
	PermAuto = "auto" // 帮我批准（默认）
	PermFull = "full" // 完全访问
)

func permStrictness(mode string) (int, bool) {
	switch mode {
	case PermAsk:
		return 0, true
	case PermAuto:
		return 1, true
	case PermFull:
		return 2, true
	default:
		return 0, false
	}
}

// EffectivePermission 计算本机权限模式与项目配置叠加后的实际生效档位（项目只能收紧、不能放宽）。
func EffectivePermission(globalMode, projectMode string) (effective string, tightened bool) {
	gRank, gOK := permStrictness(globalMode)
	if !gOK {
		globalMode = PermAuto
		gRank = 1
	}
	pRank, pOK := permStrictness(projectMode)
	if !pOK {
		return globalMode, false
	}
	if pRank < gRank {
		return projectMode, true
	}
	return globalMode, false
}

// Project 是登记在 projects.json 里的一个项目。
type Project struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Path         string   `json:"path"`
	Folders      []string `json:"folders"`
	SessionOrder []string `json:"sessionOrder,omitempty"`
	// SortMode 为空表示跟随全局偏好，为 "manual" 表示该项目已切为手动排序。
	SortMode  string `json:"sortMode,omitempty"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

// ExtraFolders 返回除主目录之外的额外源目录列表。
func (p Project) ExtraFolders() []string {
	var extra []string
	for _, f := range p.Folders {
		if f != "" && f != p.Path {
			extra = append(extra, f)
		}
	}
	return extra
}

// ProjectConfig 是读取 `<cwd>/.plume/config.json` 后的安全配置与忽略告警。
type ProjectConfig struct {
	Found          bool
	Path           string
	PermissionMode string
	Warnings       []string
}

type projectsFile struct {
	Projects []Project `json:"projects"`
}

func filePath(dataDir string) string {
	return filepath.Join(dataDir, "projects.json")
}

// Load 读取 dataDir/projects.json；文件不存在时返回空列表。
func Load(dataDir string) ([]Project, error) {
	raw, err := os.ReadFile(filePath(dataDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, locales.Wrap(locales.ProjectErrReadList(err.Error()), err)
	}
	var pf projectsFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		return nil, locales.Wrap(locales.ProjectErrInvalidJSON(err.Error()), err)
	}
	out := make([]Project, 0, len(pf.Projects))
	for _, p := range pf.Projects {
		norm := normalizeProject(p)
		if norm.ID != "" && norm.Path != "" {
			out = append(out, norm)
		}
	}
	return out, nil
}

// Save 通过同目录唯一 0600 临时文件原子写入 dataDir/projects.json。
func Save(dataDir string, list []Project) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	clean := make([]Project, 0, len(list))
	for _, p := range list {
		clean = append(clean, normalizeProject(p))
	}
	body, err := json.MarshalIndent(projectsFile{Projects: clean}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dataDir, ".projects-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, filePath(dataDir)); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// New 根据主目录创建一个新项目（校验目录存在并规范化路径）。
func New(primaryDir string, name string) (Project, error) {
	abs, err := normalizeDir(primaryDir)
	if err != nil {
		return Project{}, err
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		trimmed = filepath.Base(abs)
	}
	now := time.Now().UnixMilli()
	return Project{
		ID:        newID(),
		Name:      trimmed,
		Path:      abs,
		Folders:   []string{abs},
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// AddFolder 给项目追加一个源目录（自动去重）。
func (p *Project) AddFolder(dir string) error {
	abs, err := normalizeDir(dir)
	if err != nil {
		return err
	}
	if !slices.Contains(p.Folders, abs) {
		p.Folders = append(p.Folders, abs)
	}
	if p.Path == "" {
		p.Path = abs
	}
	p.UpdatedAt = time.Now().UnixMilli()
	return nil
}

// RemoveFolder 移除一个源目录；至少保留一个源目录，移除主目录时自动切到剩余第一个。
func (p *Project) RemoveFolder(dir string) error {
	clean := filepath.Clean(dir)
	resolved := clean
	if abs, err := filepath.Abs(clean); err == nil {
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			resolved = filepath.Clean(real)
		}
	}
	matches := func(candidate string) bool {
		c := filepath.Clean(candidate)
		if c == clean || c == resolved {
			return true
		}
		if real, err := filepath.EvalSymlinks(c); err == nil && filepath.Clean(real) == resolved {
			return true
		}
		return false
	}
	next := make([]string, 0, len(p.Folders))
	for _, f := range p.Folders {
		if !matches(f) {
			next = append(next, f)
		}
	}
	if len(next) == 0 {
		return errors.New(locales.ProjectErrKeepOneFolder())
	}
	p.Folders = next
	if matches(p.Path) {
		p.Path = next[0]
	}
	p.UpdatedAt = time.Now().UnixMilli()
	return nil
}

// SetPrimary 切换项目主目录（如果该目录尚未在 Folders 中则自动加入）。
func (p *Project) SetPrimary(dir string) error {
	abs, err := normalizeDir(dir)
	if err != nil {
		return err
	}
	if !slices.Contains(p.Folders, abs) {
		p.Folders = append([]string{abs}, p.Folders...)
	}
	p.Path = abs
	p.UpdatedAt = time.Now().UnixMilli()
	return nil
}

// LoadProjectConfig 只读 `<cwd>/.plume/config.json` 一处（不向上查找），校验安全规则并收集告警。
func LoadProjectConfig(cwd string, globalMode string) ProjectConfig {
	if strings.TrimSpace(cwd) == "" {
		return ProjectConfig{}
	}
	cfgPath := filepath.Join(cwd, ".plume", "config.json")
	info, err := os.Stat(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ProjectConfig{}
		}
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgReadFailed(err.Error())}}
	}
	const maxProjectConfigBytes = 256 * 1024
	if !info.Mode().IsRegular() || info.Size() > maxProjectConfigBytes {
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgReadFailed("config file is irregular or exceeds 256 KiB")}}
	}
	f, err := os.Open(cfgPath)
	if err != nil {
		return ProjectConfig{Found: true, Path: cfgPath, Warnings: []string{locales.ProjectCfgReadFailed(err.Error())}}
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
			res.Warnings = append(res.Warnings, locales.ProjectCfgInvalidPermissionMode(strconv.Quote(pm)))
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

func normalizeDir(dir string) (string, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "", errors.New(locales.ProjectErrEmptyPath())
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", locales.Wrap(locales.ProjectErrDirUnreadable(abs, err.Error()), err)
	}
	if !info.IsDir() {
		return "", errors.New(locales.ProjectErrNotDirectory(abs))
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return filepath.Clean(abs), nil
}

func normalizeProject(p Project) Project {
	if p.Path != "" {
		p.Path = filepath.Clean(p.Path)
	}
	seen := map[string]bool{}
	folders := make([]string, 0, len(p.Folders)+1)
	add := func(f string) {
		f = strings.TrimSpace(f)
		if f == "" {
			return
		}
		f = filepath.Clean(f)
		if !seen[f] {
			seen[f] = true
			folders = append(folders, f)
		}
	}
	if p.Path != "" {
		add(p.Path)
	}
	for _, f := range p.Folders {
		add(f)
	}
	p.Folders = folders
	if p.Path == "" && len(folders) > 0 {
		p.Path = folders[0]
	}
	if strings.TrimSpace(p.Name) == "" && p.Path != "" {
		p.Name = filepath.Base(p.Path)
	}
	if len(p.SessionOrder) > 0 {
		seenOrd := make(map[string]bool, len(p.SessionOrder))
		cleanOrd := make([]string, 0, len(p.SessionOrder))
		for _, id := range p.SessionOrder {
			id = strings.TrimSpace(id)
			if id != "" && !seenOrd[id] {
				seenOrd[id] = true
				cleanOrd = append(cleanOrd, id)
			}
		}
		p.SessionOrder = cleanOrd
	}
	if p.SortMode != "" && p.SortMode != "manual" && p.SortMode != "updated" && p.SortMode != "created" {
		p.SortMode = ""
	}
	return p
}

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
