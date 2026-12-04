// store.go 定义项目脚本数据模型、互斥不变量、全局/按项目覆写持久化存储，以及 .plume/scripts.json 只读解析与去重过滤。
package scripts

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// ScriptIcon 是项目脚本支持的 6 种图标枚举（与 Electron scripts/types.ts 对齐）。
type ScriptIcon string

const (
	IconPlay      ScriptIcon = "play"
	IconTest      ScriptIcon = "test"
	IconLint      ScriptIcon = "lint"
	IconConfigure ScriptIcon = "configure"
	IconBuild     ScriptIcon = "build"
	IconDebug     ScriptIcon = "debug"
)

// AllIcons 按 UI 展示顺序枚举全部 6 种脚本图标。
var AllIcons = []ScriptIcon{IconPlay, IconTest, IconLint, IconConfigure, IconBuild, IconDebug}

// IsValidIcon 判断脚本图标标识是否在合法 6 枚举中。
func IsValidIcon(ic ScriptIcon) bool {
	switch ic {
	case IconPlay, IconTest, IconLint, IconConfigure, IconBuild, IconDebug:
		return true
	default:
		return false
	}
}

// ProjectScript 表示单条用户可点击或工作树初始化自动运行的项目脚本。
type ProjectScript struct {
	ID                  string     `json:"id"`
	Name                string     `json:"name"`
	Command             string     `json:"command"`
	Icon                ScriptIcon `json:"icon"`
	RunOnWorktreeCreate bool       `json:"runOnWorktreeCreate,omitempty"`
	WaitForSetup        bool       `json:"waitForSetup,omitempty"`
	StopOnArchive       bool       `json:"stopOnArchive,omitempty"`
	PreviewURL          string     `json:"previewUrl,omitempty"`
	AutoOpenPreview     bool       `json:"autoOpenPreview,omitempty"`
}

// Settings 保存全局默认脚本、按项目覆写列表及各项目上次运行的主脚本 ID。
type Settings struct {
	GlobalScripts    []ProjectScript            `json:"globalScripts,omitempty"`
	ByProject        map[string][]ProjectScript `json:"byProject,omitempty"`
	LastRunByProject map[string]string          `json:"lastRunByProject,omitempty"`
}

// RepoScriptsStatus 表示读取 <projectRoot>/.plume/scripts.json 的结果状态。
type RepoScriptsStatus string

const (
	RepoScriptsMissing RepoScriptsStatus = "missing"
	RepoScriptsOK      RepoScriptsStatus = "ok"
	RepoScriptsInvalid RepoScriptsStatus = "invalid"
)

// RepoScriptsResult 封装仓库脚本文件只读解析结果（绝不自动执行）。
type RepoScriptsResult struct {
	Status  RepoScriptsStatus
	Scripts []ProjectScript
	Error   string
	Path    string
}

var nonSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

// SlugifyScriptID 为脚本名生成在 existing 中唯一的 kebab-case ID。
func SlugifyScriptID(name string, existing map[string]bool) string {
	base := strings.Trim(nonSlugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-"), "-")
	if base == "" {
		base = "script"
	}
	if !existing[base] {
		return base
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if !existing[cand] {
			return cand
		}
	}
}

// NormalizeList 固化项目脚本列表的互斥与依赖不变量：
// - 同列表至多 1 条 RunOnWorktreeCreate（以 preferWorktreeID 优先，否则保留第一条）；
// - WaitForSetup 仅在 RunOnWorktreeCreate==true 时生效；
// - AutoOpenPreview 仅在 PreviewURL 非空时生效；
// - 空/非法 Icon 回退 IconPlay，补齐唯一 ID。
func NormalizeList(list []ProjectScript, preferWorktreeID string) []ProjectScript {
	seenID := map[string]bool{}
	out := make([]ProjectScript, 0, len(list))
	worktreeIdx := -1
	for _, raw := range list {
		item := raw
		item.Name = strings.TrimSpace(item.Name)
		item.Command = strings.TrimSpace(item.Command)
		item.PreviewURL = strings.TrimSpace(item.PreviewURL)
		if !IsValidIcon(item.Icon) {
			item.Icon = IconPlay
		}
		if item.ID == "" || seenID[item.ID] {
			item.ID = SlugifyScriptID(item.Name, seenID)
		}
		seenID[item.ID] = true
		if item.PreviewURL == "" {
			item.AutoOpenPreview = false
		}
		if item.RunOnWorktreeCreate {
			if worktreeIdx < 0 || (preferWorktreeID != "" && item.ID == preferWorktreeID) {
				if worktreeIdx >= 0 {
					out[worktreeIdx].RunOnWorktreeCreate = false
					out[worktreeIdx].WaitForSetup = false
				}
				worktreeIdx = len(out)
			} else {
				item.RunOnWorktreeCreate = false
				item.WaitForSetup = false
			}
		} else {
			item.WaitForSetup = false
		}
		out = append(out, item)
	}
	return out
}

// FilterImportableScripts 从仓库脚本候选中过滤已存在于 existing 的项：
// 按命令原文（TrimSpace）相等或名称忽略大小写（EqualFold）相等双向去重。
func FilterImportableScripts(existing, candidates []ProjectScript) []ProjectScript {
	var out []ProjectScript
	for _, cand := range candidates {
		cCmd := strings.TrimSpace(cand.Command)
		cName := strings.TrimSpace(cand.Name)
		dup := false
		for _, ex := range existing {
			if strings.TrimSpace(ex.Command) == cCmd || strings.EqualFold(strings.TrimSpace(ex.Name), cName) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, cand)
		}
	}
	return out
}

// LoadRepoScripts 只读解析 <projectRoot>/.plume/scripts.json（防符号链接穿透，绝不自动执行）。
func LoadRepoScripts(projectRoot string) RepoScriptsResult {
	if strings.TrimSpace(projectRoot) == "" {
		return RepoScriptsResult{Status: RepoScriptsMissing}
	}
	p := filepath.Join(filepath.Clean(projectRoot), ".plume", "scripts.json")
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
	if info.Size() > 512*1024 {
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: "scripts.json exceeds 512 KiB limit"}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return RepoScriptsResult{Status: RepoScriptsInvalid, Path: p, Error: err.Error()}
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

// Store 持久化管理 <dataDir>/scripts.json（原子写 0o600，线程安全）。
type Store struct {
	mu   sync.RWMutex
	path string
	data Settings
}

// NewStore 加载或创建脚本设置存储。
func NewStore(dataDir string) *Store {
	p := filepath.Join(filepath.Clean(dataDir), "scripts.json")
	s := &Store{
		path: p,
		data: Settings{
			ByProject:        map[string][]ProjectScript{},
			LastRunByProject: map[string]string{},
		},
	}
	if raw, err := os.ReadFile(p); err == nil {
		var loaded Settings
		if json.Unmarshal(raw, &loaded) == nil {
			if loaded.ByProject == nil {
				loaded.ByProject = map[string][]ProjectScript{}
			}
			if loaded.LastRunByProject == nil {
				loaded.LastRunByProject = map[string]string{}
			}
			loaded.GlobalScripts = NormalizeList(loaded.GlobalScripts, "")
			for k, v := range loaded.ByProject {
				loaded.ByProject[k] = NormalizeList(v, "")
			}
			s.data = loaded
		}
	}
	return s
}

// EffectiveForProject 返回项目生效的脚本列表及是否属于独立覆写（false 表示继承全局默认）。
func (s *Store) EffectiveForProject(projectID string) ([]ProjectScript, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if projectID != "" {
		if list, ok := s.data.ByProject[projectID]; ok {
			return append([]ProjectScript(nil), list...), true
		}
	}
	return append([]ProjectScript(nil), s.data.GlobalScripts...), false
}

// Global 返回全局默认脚本列表副本。
func (s *Store) Global() []ProjectScript {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]ProjectScript(nil), s.data.GlobalScripts...)
}

// SetGlobal 更新并落盘全局默认脚本列表。
func (s *Store) SetGlobal(list []ProjectScript, preferWorktreeID string) error {
	s.mu.Lock()
	s.data.GlobalScripts = NormalizeList(list, preferWorktreeID)
	err := s.saveLocked()
	s.mu.Unlock()
	return err
}

// SetForProject 固化并落盘单项目独立脚本列表。
func (s *Store) SetForProject(projectID string, list []ProjectScript, preferWorktreeID string) error {
	if projectID == "" {
		return s.SetGlobal(list, preferWorktreeID)
	}
	s.mu.Lock()
	if s.data.ByProject == nil {
		s.data.ByProject = map[string][]ProjectScript{}
	}
	s.data.ByProject[projectID] = NormalizeList(list, preferWorktreeID)
	err := s.saveLocked()
	s.mu.Unlock()
	return err
}

// ResetProject 移除项目覆写使其重新继承全局默认。
func (s *Store) ResetProject(projectID string) error {
	if projectID == "" {
		return nil
	}
	s.mu.Lock()
	delete(s.data.ByProject, projectID)
	err := s.saveLocked()
	s.mu.Unlock()
	return err
}

// PrimaryForProject 选择项目环境卡片分体按钮的主脚本（上次运行 → 首个非工作树初始化脚本 → 首脚本）。
func (s *Store) PrimaryForProject(projectID string) (ProjectScript, bool) {
	list, _ := s.EffectiveForProject(projectID)
	if len(list) == 0 {
		return ProjectScript{}, false
	}
	s.mu.RLock()
	lastID := s.data.LastRunByProject[projectID]
	s.mu.RUnlock()
	if lastID != "" {
		for _, item := range list {
			if item.ID == lastID {
				return item, true
			}
		}
	}
	for _, item := range list {
		if !item.RunOnWorktreeCreate {
			return item, true
		}
	}
	return list[0], true
}

// RecordLastRun 记录某项目最近运行的主脚本 ID。
func (s *Store) RecordLastRun(projectID, scriptID string) error {
	if projectID == "" || scriptID == "" {
		return nil
	}
	s.mu.Lock()
	if s.data.LastRunByProject == nil {
		s.data.LastRunByProject = map[string]string{}
	}
	s.data.LastRunByProject[projectID] = scriptID
	err := s.saveLocked()
	s.mu.Unlock()
	return err
}

// WorktreeInitScript 返回该项目声明了 RunOnWorktreeCreate 的唯一脚本（若无返回 false）。
func (s *Store) WorktreeInitScript(projectID string) (ProjectScript, bool) {
	list, _ := s.EffectiveForProject(projectID)
	for _, item := range list {
		if item.RunOnWorktreeCreate {
			return item, true
		}
	}
	return ProjectScript{}, false
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
