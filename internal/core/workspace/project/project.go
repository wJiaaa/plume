// Package project 管理 Plume 的项目登记（projects.json）与项目级配置（.plume/config.json）。
//
// 一个项目有主目录 Path（新会话工作目录、Git 根目录）以及全部源目录 Folders（可额外只读访问）；
// 项目仓库里的 `.plume/config.json` 只能收紧权限，不能放宽本机设置。
package project

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"plume/internal/infra/locales"
	"plume/internal/infra/storage/jsonstore"
)

// PermAsk 与 PermAuto 定义项目级 `.plume/config.json` 唯一合法的两档收紧上限（禁止声明完全访问）。
const (
	PermAsk  = "ask"  // 请求批准
	PermAuto = "auto" // 帮我批准
)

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

type projectsFile struct {
	Projects []Project `json:"projects"`
}

func filePath(dataDir string) string {
	return filepath.Join(dataDir, "projects.json")
}

func newProjectsStore(dataDir string) *jsonstore.Store[projectsFile] {
	return jsonstore.New[projectsFile](jsonstore.Options[projectsFile]{
		Path:          filePath(dataDir),
		BackupCorrupt: true,
		Indent:        true,
	})
}

// Load 读取 dataDir/projects.json；文件不存在时返回空列表。
// 当文件内容为损坏 JSON 时，经 jsonstore 先原子隔离备份为 projects.json.corrupt-<ms>.bak 再返回错误，
// 避免后续保存用空列表覆盖原文件造成永久丢数。
func Load(dataDir string) ([]Project, error) {
	res, err := newProjectsStore(dataDir).LoadWithStatus()
	if err != nil {
		if errors.Is(err, jsonstore.ErrCorruptData) {
			return nil, locales.Wrap(locales.ProjectErrInvalidJSON(err.Error()), err)
		}
		return nil, locales.Wrap(locales.ProjectErrReadList(err.Error()), err)
	}
	if !res.Existed {
		return nil, nil
	}
	out := make([]Project, 0, len(res.Value.Projects))
	for _, p := range res.Value.Projects {
		norm := normalizeProject(p)
		if norm.ID != "" && norm.Path != "" {
			out = append(out, norm)
		}
	}
	return out, nil
}

// Save 通过统一泛型 jsonstore（0700 目录 + 0600 临时文件 fsync 原子替换）写入 dataDir/projects.json。
func Save(dataDir string, list []Project) error {
	clean := make([]Project, 0, len(list))
	for _, p := range list {
		clean = append(clean, normalizeProject(p))
	}
	return newProjectsStore(dataDir).Save(projectsFile{Projects: clean})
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
