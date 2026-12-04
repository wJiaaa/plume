// skills_search_magpie.go 提供 `@`/`$` 技能模糊搜索索引（生成 `$名` 插入文本）
// 与 Magpie 资源库技能及全局指令的只读加载器。
package skills

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	// MagpieInstructionByteLimit 为 Magpie 全局指令单文件字节上限（与项目指令 100KiB 上限一致）。
	MagpieInstructionByteLimit = 100 * 1024
)

// SearchHit 表示 `@` 或 `$` 触发补全时匹配到的一条技能候选项。
type SearchHit struct {
	Skill       Skill
	InsertText  string // 统一生成 `$<name>` 供输入框插入
	DisplayName string
	Score       int // 越小越靠前：0 精确 > 1 前缀 > 2 连字符段前缀 > 3 包含 > 4 模糊子序列 > 5 描述包含
}

// SearchIndex 对一组已启用技能提供 `@` / `$` 模糊检索与相关性排序。
type SearchIndex struct {
	skills []Skill
}

// NewSearchIndex 从当前启用技能列表构建搜索索引。
func NewSearchIndex(enabledSkills []Skill) *SearchIndex {
	list := make([]Skill, 0, len(enabledSkills))
	for _, s := range enabledSkills {
		if s.Builtin || s.Enabled {
			list = append(list, s)
		}
	}
	return &SearchIndex{skills: list}
}

// Search 按查询词模糊匹配技能，支持空查询返回全部已启用技能（按名称字典序）。
// 返回的每条命中都携带 InsertText = "$<name>"，便于 `@` 弹窗选中后直接插入 `$技能名`。
func (idx *SearchIndex) Search(query string, limit int) []SearchHit {
	if idx == nil || len(idx.skills) == 0 {
		return nil
	}
	needle := strings.ToLower(strings.TrimSpace(query))
	needle = strings.TrimLeft(needle, "@$")

	hits := make([]SearchHit, 0, len(idx.skills))
	for _, s := range idx.skills {
		if needle == "" {
			hits = append(hits, SearchHit{
				Skill:       s,
				InsertText:  "$" + s.Name,
				DisplayName: s.Name,
				Score:       0,
			})
			continue
		}
		score := rankSkillMatch(s, needle)
		if score >= 0 {
			hits = append(hits, SearchHit{
				Skill:       s,
				InsertText:  "$" + s.Name,
				DisplayName: s.Name,
				Score:       score,
			})
		}
	}

	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score < hits[j].Score
		}
		return hits[i].Skill.Name < hits[j].Skill.Name
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func rankSkillMatch(s Skill, needle string) int {
	name := strings.ToLower(s.Name)
	if name == needle {
		return 0
	}
	if strings.HasPrefix(name, needle) {
		return 1
	}
	for _, seg := range strings.Split(name, "-") {
		if strings.HasPrefix(seg, needle) {
			return 2
		}
	}
	if strings.Contains(name, needle) {
		return 3
	}
	if isSubsequence(needle, name) {
		return 4
	}
	if strings.Contains(strings.ToLower(s.Description), needle) {
		return 5
	}
	return -1
}

func isSubsequence(needle, haystack string) bool {
	nr := []rune(needle)
	hr := []rune(haystack)
	if len(nr) == 0 {
		return true
	}
	ni := 0
	for _, ch := range hr {
		if ch == nr[ni] {
			ni++
			if ni == len(nr) {
				return true
			}
		}
	}
	return false
}

// MagpieGlobalInstruction 表示从 Magpie 资源库只读加载的一份全局指令文档。
type MagpieGlobalInstruction struct {
	Path      string
	Content   string
	Truncated bool
	ReadOnly  bool
}

// MagpieResources 汇总从 Magpie 资源库只读加载的技能与全局指令。
type MagpieResources struct {
	SkillDir          string
	Skills            []Skill
	Diagnostics       []SkillDiagnostic
	GlobalInstruction *MagpieGlobalInstruction
}

var magpieInstructionCandidates = []string{
	"instructions.md",
	"GLOBAL.md",
	"AGENTS.md",
	"CLAUDE.md",
	"PLUME.md",
}

// LoadMagpieResources 只读加载 Magpie 资源库中的技能目录与全局指令文件。
// 遵循原版语义：Magpie 资源由外部管理，Plume 仅只读消费，先 Lstat 防软链逃逸，
// 全局指令超过 100 KiB 时在 UTF-8 字符边界安全截断。
func LoadMagpieResources(magpieRoot string, allowSymlinks bool) (MagpieResources, error) {
	root := strings.TrimSpace(magpieRoot)
	if root == "" {
		return MagpieResources{}, nil
	}
	cleanRoot := filepath.Clean(root)
	var out MagpieResources

	skillDir := filepath.Join(cleanRoot, "skills")
	if info, err := os.Lstat(skillDir); err == nil {
		if info.Mode()&os.ModeSymlink == 0 || allowSymlinks {
			if st, sErr := os.Stat(skillDir); sErr == nil && st.IsDir() {
				out.SkillDir = skillDir
				loaded := LoadSkills([]SkillSource{{
					Dir:      skillDir,
					Scope:    SkillScopeMagpie,
					Origin:   SkillOriginMagpie,
					ReadOnly: true,
				}}, LoadOptions{AllowSymlinks: allowSymlinks})
				out.Skills = loaded.Skills
				out.Diagnostics = loaded.Diagnostics
			}
		}
	}

	inst, err := LoadMagpieGlobalInstruction(cleanRoot, allowSymlinks)
	if err != nil {
		return out, err
	}
	out.GlobalInstruction = inst
	return out, nil
}

// LoadMagpieGlobalInstruction 从 Magpie 数据目录中按优先级只读加载第一份非空全局指令文件。
func LoadMagpieGlobalInstruction(magpieRoot string, allowSymlinks bool) (*MagpieGlobalInstruction, error) {
	root := strings.TrimSpace(magpieRoot)
	if root == "" {
		return nil, nil
	}
	cleanRoot := filepath.Clean(root)
	for _, name := range magpieInstructionCandidates {
		p := filepath.Join(cleanRoot, name)
		info, err := os.Lstat(p)
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 && !allowSymlinks {
			continue
		}
		if info.IsDir() {
			continue
		}
		raw, hitCap, rErr := readMagpieInstructionBounded(p, MagpieInstructionByteLimit+4096)
		if rErr != nil {
			return nil, fmt.Errorf("read magpie instruction %s: %w", p, rErr)
		}
		text := strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
		if text == "" {
			continue
		}
		budgeted, truncated := truncateUTF8Instruction(text, p, MagpieInstructionByteLimit)
		if hitCap && !truncated {
			truncated = true
			budgeted += fmt.Sprintf("\n\n[Magpie global instructions truncated at %d KiB. Read the complete file at %q before acting on rules outside this excerpt.]", MagpieInstructionByteLimit/1024, p)
		}
		return &MagpieGlobalInstruction{
			Path:      p,
			Content:   budgeted,
			Truncated: truncated,
			ReadOnly:  true,
		}, nil
	}
	return nil, nil
}

func readMagpieInstructionBounded(path string, maxRead int64) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	if !st.Mode().IsRegular() {
		return nil, false, fmt.Errorf("not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRead+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > maxRead {
		return data[:maxRead], true, nil
	}
	return data, false, nil
}

func truncateUTF8Instruction(content, path string, maxBytes int) (string, bool) {
	if len(content) <= maxBytes {
		return content, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(content[cut]) {
		cut--
	}
	prefix := content[:cut]
	notice := fmt.Sprintf("\n\n[Magpie global instructions truncated at %d KiB. Read the complete file at %q before acting on rules outside this excerpt.]", maxBytes/1024, path)
	return prefix + notice, true
}
