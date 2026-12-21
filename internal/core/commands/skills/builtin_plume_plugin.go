// builtin_plume_plugin.go 通过 //go:embed 嵌入内置 Go 原生 `$plume-plugin` 技能与参考文档，
// 在无磁盘技能的冷启动环境下向 SkillManager 提供默认兜底可见的只读技能条目与参考文件读取。
package skills

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const (
	// BuiltinPlumePluginName 是随应用内置的 Go 原生插件开发技能名（对应 `$plume-plugin`）。
	BuiltinPlumePluginName = "plume-plugin"

	builtinPlumePluginEmbedDir = "builtin/plume-plugin"
	builtinSkillsVirtualRoot   = "builtin/skills"
)

//go:embed builtin/plume-plugin/*
var builtinPlumePluginFS embed.FS

var (
	builtinPlumePluginOnce  sync.Once
	builtinPlumePluginCand  skillCandidate
	builtinPlumePluginReady bool
)

// BuiltinPlumePluginDir 返回内置 `$plume-plugin` 技能的只读虚拟目录标识。
func BuiltinPlumePluginDir() string {
	return filepath.Clean(filepath.FromSlash(builtinSkillsVirtualRoot + "/" + BuiltinPlumePluginName))
}

// BuiltinPlumePluginPath 返回内置 `$plume-plugin` 技能 `SKILL.md` 的只读虚拟路径标识。
func BuiltinPlumePluginPath() string {
	return filepath.Clean(filepath.FromSlash(builtinSkillsVirtualRoot + "/" + BuiltinPlumePluginName + "/SKILL.md"))
}

// IsBuiltinSkillPath 报告给定技能路径是否指向随二进制嵌入的内置技能条目。
func IsBuiltinSkillPath(skillPath string) bool {
	trimmed := strings.TrimSpace(skillPath)
	if trimmed == "" {
		return false
	}
	return filepath.Clean(trimmed) == BuiltinPlumePluginPath()
}

// BuiltinSkills 返回所有随应用二进制嵌入的默认兜底内置技能副本。
func BuiltinSkills() []Skill {
	cand, ok := loadBuiltinPlumePluginCandidate()
	if !ok {
		return nil
	}
	return []Skill{cand.skill}
}

// BuiltinSkill 按名称查找随应用嵌入的内置技能条目。
func BuiltinSkill(name string) (Skill, bool) {
	if strings.TrimSpace(name) != BuiltinPlumePluginName {
		return Skill{}, false
	}
	cand, ok := loadBuiltinPlumePluginCandidate()
	if !ok {
		return Skill{}, false
	}
	return cand.skill, true
}

// ListBuiltinSkillFiles 列出指定内置技能嵌入目录中的全部相对文件路径（按字典序）。
func ListBuiltinSkillFiles(skillName string) ([]string, error) {
	if strings.TrimSpace(skillName) != BuiltinPlumePluginName {
		return nil, fmt.Errorf("%w: %s", ErrSkillNotFound, skillName)
	}
	var rels []string
	err := fs.WalkDir(builtinPlumePluginFS, builtinPlumePluginEmbedDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(p, builtinPlumePluginEmbedDir+"/")
		if rel != "" && rel != p {
			rels = append(rels, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(rels)
	return rels, nil
}

// ReadBuiltinSkillFile 只读读取内置技能嵌入目录内的 SKILL.md 或参考文档，严格阻断路径穿越与非法段。
func ReadBuiltinSkillFile(skillName, relPath string) ([]byte, error) {
	if strings.TrimSpace(skillName) != BuiltinPlumePluginName {
		return nil, fmt.Errorf("%w: %s", ErrSkillNotFound, skillName)
	}
	cleaned, err := sanitizeBuiltinRelPath(relPath)
	if err != nil {
		return nil, err
	}
	raw, err := fs.ReadFile(builtinPlumePluginFS, path.Join(builtinPlumePluginEmbedDir, cleaned))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("builtin skill %q missing file %q: %w", skillName, cleaned, fs.ErrNotExist)
		}
		return nil, err
	}
	if int64(len(raw)) > maxSkillResourceBytes {
		return nil, fmt.Errorf("builtin skill file %q exceeds %d bytes", cleaned, maxSkillResourceBytes)
	}
	return raw, nil
}

func builtinFallbackCandidates() []skillCandidate {
	cand, ok := loadBuiltinPlumePluginCandidate()
	if !ok {
		return nil
	}
	return []skillCandidate{cand}
}

func loadBuiltinPlumePluginCandidate() (skillCandidate, bool) {
	builtinPlumePluginOnce.Do(func() {
		raw, err := fs.ReadFile(builtinPlumePluginFS, builtinPlumePluginEmbedDir+"/SKILL.md")
		if err != nil {
			return
		}
		rootDir := filepath.Clean(filepath.FromSlash(builtinSkillsVirtualRoot))
		skillDir := BuiltinPlumePluginDir()
		skillPath := BuiltinPlumePluginPath()
		// Builtin 保持 false，使 `$plume-plugin` 默认在可见列表与 `$` 补全中暴露，
		// 且在项目或个人目录存在同名技能时按正常优先级允许覆盖；ReadOnly=true 禁止删除。
		bundle := &PluginBundle{
			ID:          "plume-builtin",
			Label:       "Plume 内置技能",
			Description: "Plume 随应用内置的官方开发技能（只读，可被工作区或个人同名技能覆盖）。",
			Root:        rootDir,
			Builtin:     false,
		}
		src := SkillSource{
			Dir:      rootDir,
			Scope:    SkillScopePlugin,
			Origin:   SkillOriginPlume,
			Plugin:   bundle,
			ReadOnly: true,
		}
		cand, _, ok := parseSkillDocument(src, BuiltinPlumePluginName, skillDir, skillPath, string(raw))
		if !ok {
			return
		}
		builtinPlumePluginCand = cand
		builtinPlumePluginReady = true
	})
	if !builtinPlumePluginReady {
		return skillCandidate{}, false
	}
	return cloneSkillCandidate(builtinPlumePluginCand), true
}

func cloneSkillCandidate(c skillCandidate) skillCandidate {
	out := c
	if c.skill.Plugin != nil {
		cp := *c.skill.Plugin
		out.skill.Plugin = &cp
	}
	if len(c.notes) > 0 {
		out.notes = append([]SkillDiagnostic(nil), c.notes...)
	}
	return out
}

func sanitizeBuiltinRelPath(rel string) (string, error) {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.ContainsAny(rel, "\\\x00") {
		return "", fmt.Errorf("invalid builtin skill relative path %q", rel)
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("invalid builtin skill path segment in %q", rel)
		}
		for _, r := range seg {
			if r < 0x20 || r == 0x7f {
				return "", fmt.Errorf("control character in builtin skill path %q", rel)
			}
		}
	}
	cleaned := path.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("invalid builtin skill relative path %q", rel)
	}
	return cleaned, nil
}
