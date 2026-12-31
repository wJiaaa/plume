// skills_store.go 实现技能管理器：持久化单条/合集整组启停偏好、「改用那个」同名覆写与经 TrashFunc 移至废纸篓。
package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"plume/internal/infra/storage/atomicfile"
)

const settingsFileName = "skills-settings.json"

// Settings 表示持久化到本地的技能偏好配置。
type Settings struct {
	Disabled            []string          `json:"disabled,omitempty"`
	DisabledCollections []string          `json:"disabledCollections,omitempty"`
	Preferred           map[string]string `json:"preferred,omitempty"`
}

// SkillManager 负责管理技能偏好文件持久化、实时加载、冲突覆写与安全删除。
type SkillManager struct {
	mu            sync.Mutex
	AppDataDir    string
	SettingsPath  string
	ClaudeHome    string
	HomeDir       string
	AllowSymlinks bool
	PluginsFn     func() []PluginBundle
	Trash         TrashFunc
}

// NewSkillManager 创建绑定到 appDataDir 的技能管理器实例。
func NewSkillManager(appDataDir string) *SkillManager {
	return &SkillManager{
		AppDataDir:   appDataDir,
		SettingsPath: filepath.Join(appDataDir, settingsFileName),
	}
}

// SettingsFile 返回偏好设置 JSON 路径。
func (m *SkillManager) SettingsFile() string {
	if strings.TrimSpace(m.SettingsPath) != "" {
		return m.SettingsPath
	}
	return filepath.Join(m.AppDataDir, settingsFileName)
}

// LoadSettings 从磁盘读取技能启停与覆写偏好；文件不存在时返回空配置。
func (m *SkillManager) LoadSettings() (Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readSettingsLocked()
}

// List 加载指定项目（可选）与个人/插件的全部技能、诊断、冲突与合集状态。
func (m *SkillManager) List(workspaceDir string) (SkillLoadResult, error) {
	settings, err := m.LoadSettings()
	if err != nil {
		return SkillLoadResult{}, err
	}
	var plugins []PluginBundle
	if m.PluginsFn != nil {
		plugins = m.PluginsFn()
	}
	sources := SkillSources(SourceOptions{
		AppDataDir:   m.AppDataDir,
		WorkspaceDir: workspaceDir,
		ClaudeHome:   m.ClaudeHome,
		HomeDir:      m.HomeDir,
		Plugins:      plugins,
	})
	return loadSkillsWithEmbedded(sources, LoadOptions{
		Preferred:           settings.Preferred,
		DisabledPaths:       sliceToPathSet(settings.Disabled),
		DisabledCollections: sliceToStringSet(settings.DisabledCollections),
		AllowSymlinks:       m.AllowSymlinks,
	}, builtinFallbackCandidates()), nil
}

// EnabledFor 返回当前工作区全部已启用（含内置常驻）的技能列表。
func (m *SkillManager) EnabledFor(workspaceDir string) ([]Skill, error) {
	res, err := m.List(workspaceDir)
	if err != nil {
		return nil, err
	}
	return EnabledSkills(res), nil
}

// SetEnabled 批量开启或停用已知加载的技能路径并原子落盘。
func (m *SkillManager) SetEnabled(workspaceDir string, skillPaths []string, enabled bool) error {
	if len(skillPaths) == 0 {
		return nil
	}
	loaded, err := m.List(workspaceDir)
	if err != nil {
		return err
	}
	known := knownSkillPaths(loaded)
	cleaned := make([]string, 0, len(skillPaths))
	for _, p := range skillPaths {
		cp := filepath.Clean(p)
		if !known[cp] {
			return fmt.Errorf("%w: %s", ErrNotLoadedSkill, p)
		}
		cleaned = append(cleaned, cp)
	}

	return m.editSettings(func(s *Settings) {
		set := sliceToPathSet(s.Disabled)
		for _, cp := range cleaned {
			if enabled {
				delete(set, cp)
			} else {
				set[cp] = true
			}
		}
		s.Disabled = mapKeysSorted(set)
	})
}

// SetCollectionEnabled 整组开启或停用指定合集（同步更新合集开关及组内单条路径状态）。
func (m *SkillManager) SetCollectionEnabled(workspaceDir, collectionID string, enabled bool) error {
	cid := strings.TrimSpace(collectionID)
	if cid == "" {
		return ErrNotLoadedSkill
	}
	loaded, err := m.List(workspaceDir)
	if err != nil {
		return err
	}
	var target *CollectionSummary
	for i := range loaded.Collections {
		if loaded.Collections[i].ID == cid {
			target = &loaded.Collections[i]
			break
		}
	}
	if target == nil {
		return fmt.Errorf("%w: collection %q", ErrNotLoadedSkill, cid)
	}
	return m.editSettings(func(s *Settings) {
		colSet := sliceToStringSet(s.DisabledCollections)
		pathSet := sliceToPathSet(s.Disabled)
		if enabled {
			delete(colSet, cid)
			for _, p := range target.SkillPaths {
				delete(pathSet, filepath.Clean(p))
			}
		} else {
			colSet[cid] = true
			for _, p := range target.SkillPaths {
				pathSet[filepath.Clean(p)] = true
			}
		}
		s.DisabledCollections = mapKeysSorted(colSet)
		s.Disabled = mapKeysSorted(pathSet)
	})
}

// SetPreferred 将同名冲突技能 name 的胜出方设置为指定 SKILL.md 路径（「改用那个」）。
func (m *SkillManager) SetPreferred(workspaceDir, skillName, chosenPath string) error {
	name := strings.TrimSpace(skillName)
	chosen := filepath.Clean(strings.TrimSpace(chosenPath))
	if name == "" || chosen == "" || chosen == "." {
		return ErrInvalidPreference
	}
	loaded, err := m.List(workspaceDir)
	if err != nil {
		return err
	}
	for _, s := range loaded.Skills {
		if s.Name == name && s.Builtin {
			return fmt.Errorf("%w: builtin skill %s cannot be overridden", ErrInvalidPreference, name)
		}
	}
	matched := false
	for _, grp := range loaded.Conflicts {
		if grp.Name != name {
			continue
		}
		if filepath.Clean(grp.Winner.Path) == chosen {
			matched = true
			break
		}
		for _, sh := range grp.Shadowed {
			if filepath.Clean(sh.Path) == chosen {
				matched = true
				break
			}
		}
	}
	if !matched {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidPreference, name, chosenPath)
	}

	return m.editSettings(func(s *Settings) {
		if s.Preferred == nil {
			s.Preferred = make(map[string]string)
		}
		s.Preferred[name] = chosen
	})
}

// DeleteSkill 将指定技能的整个目录移至废纸篓；严格拒绝删除未加载路径及插件/内置/符号链接只读技能。
func (m *SkillManager) DeleteSkill(workspaceDir, skillMDPath string) error {
	if m.Trash == nil {
		return ErrTrashFuncMissing
	}
	clean := filepath.Clean(strings.TrimSpace(skillMDPath))
	loaded, err := m.List(workspaceDir)
	if err != nil {
		return err
	}
	target, found := findSkillByPath(loaded, clean)
	if !found {
		return fmt.Errorf("%w: %s", ErrNotLoadedSkill, skillMDPath)
	}
	if target.ReadOnly || target.Builtin || target.Scope == SkillScopePlugin {
		return fmt.Errorf("%w: %s", ErrSkillReadOnly, target.Name)
	}
	skillDir := filepath.Dir(clean)
	if !m.AllowSymlinks {
		if baseDir := skillSourceAncestorBase(SkillSource{Dir: target.Root, BaseDir: workspaceDir, Scope: target.Scope, Origin: target.Origin}); baseDir != "" {
			if err := rejectSymlinkParentSegments(baseDir, skillDir); err != nil {
				return err
			}
		}
	}
	info, err := os.Lstat(skillDir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 && !m.AllowSymlinks {
		return fmt.Errorf("%w: %s", ErrSymlinkRejected, skillDir)
	}
	return m.Trash(skillDir)
}

func (m *SkillManager) editSettings(mutate func(*Settings)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, err := m.readSettingsLocked()
	if err != nil {
		return err
	}
	mutate(&cur)
	raw, err := json.MarshalIndent(cur, "", "\t")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(m.SettingsFile()), 0o755); err != nil {
		return err
	}
	return atomicfile.WritePrivate(m.SettingsFile(), raw)
}

func (m *SkillManager) readSettingsLocked() (Settings, error) {
	path := m.SettingsFile()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Settings{Preferred: map[string]string{}}, nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("read skill settings: %w", err)
	}
	var out Settings
	if strings.TrimSpace(string(raw)) != "" {
		if err := json.Unmarshal(raw, &out); err != nil {
			return Settings{}, fmt.Errorf("parse skill settings %s: %w", path, err)
		}
	}
	if out.Preferred == nil {
		out.Preferred = map[string]string{}
	}
	return out, nil
}

func knownSkillPaths(res SkillLoadResult) map[string]bool {
	known := make(map[string]bool, len(res.Skills)+len(res.Conflicts)*2)
	for _, s := range res.Skills {
		known[filepath.Clean(s.Path)] = true
	}
	for _, g := range res.Conflicts {
		known[filepath.Clean(g.Winner.Path)] = true
		for _, sh := range g.Shadowed {
			known[filepath.Clean(sh.Path)] = true
		}
	}
	return known
}

func findSkillByPath(res SkillLoadResult, cleanPath string) (Skill, bool) {
	for _, s := range res.Skills {
		if filepath.Clean(s.Path) == cleanPath {
			return s, true
		}
	}
	for _, g := range res.Conflicts {
		for _, sh := range g.Shadowed {
			if filepath.Clean(sh.Path) == cleanPath {
				return sh, true
			}
		}
	}
	return Skill{}, false
}

func sliceToPathSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		if t := strings.TrimSpace(item); t != "" {
			out[filepath.Clean(t)] = true
		}
	}
	return out
}

func sliceToStringSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		if t := strings.TrimSpace(item); t != "" {
			out[t] = true
		}
	}
	return out
}

func mapKeysSorted(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
