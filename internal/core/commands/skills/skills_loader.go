// skills_loader.go 实现多级技能目录发现、Frontmatter 校验（description 40–1024 字符）、
// 遮蔽冲突收集与「改用那个」覆写解析、合集汇总及两份冲突 SKILL.md 文本对比。
package skills

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

var skillNameRe = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// ValidSkillName 校验技能名称是否仅由小写字母、数字和连字符构成。
func ValidSkillName(name string) bool {
	return skillNameRe.MatchString(name)
}

type skillCandidate struct {
	skill Skill
	notes []SkillDiagnostic
}

// LoadSkills 按给定扫描源顺序读取全部技能，支持偏好覆写、单条/合集禁用、
// 内置隐藏标记与同名遮蔽冲突列表输出。
func LoadSkills(sources []SkillSource, opts LoadOptions) SkillLoadResult {
	return loadSkillsWithEmbedded(sources, opts, nil)
}

func loadSkillsWithEmbedded(sources []SkillSource, opts LoadOptions, extra []skillCandidate) SkillLoadResult {
	var diagnostics []SkillDiagnostic
	byName := make(map[string][]skillCandidate)
	var nameOrder []string

	for _, src := range sources {
		cands, srcDiags := scanSkillSource(src, opts.AllowSymlinks)
		diagnostics = append(diagnostics, srcDiags...)
		for _, c := range cands {
			if _, exists := byName[c.skill.Name]; !exists {
				nameOrder = append(nameOrder, c.skill.Name)
			}
			byName[c.skill.Name] = append(byName[c.skill.Name], c)
		}
	}
	for _, c := range extra {
		if _, exists := byName[c.skill.Name]; !exists {
			nameOrder = append(nameOrder, c.skill.Name)
		}
		byName[c.skill.Name] = append(byName[c.skill.Name], c)
	}

	sort.Strings(nameOrder)
	var allSkills []Skill
	var visibleSkills []Skill
	var conflicts []ConflictGroup

	for _, name := range nameOrder {
		list := byName[name]
		if len(list) == 0 {
			continue
		}
		// Builtin 技能强制最高优先级胜出，且无视 Preferred 覆写配置。
		winnerIdx := -1
		for i, cand := range list {
			if cand.skill.Builtin {
				winnerIdx = i
				break
			}
		}
		if winnerIdx < 0 {
			winnerIdx = 0
			if pref := filepath.Clean(strings.TrimSpace(opts.Preferred[name])); pref != "" && pref != "." {
				for i, cand := range list {
					if filepath.Clean(cand.skill.Path) == pref {
						winnerIdx = i
						break
					}
				}
			}
		}

		winner := list[winnerIdx]
		winner.skill.Enabled = isSkillEnabled(winner.skill, opts)
		allSkills = append(allSkills, winner.skill)
		if !winner.skill.Builtin {
			visibleSkills = append(visibleSkills, winner.skill)
		}
		diagnostics = append(diagnostics, winner.notes...)

		if len(list) > 1 {
			group := ConflictGroup{Name: name, Winner: winner.skill}
			for i, loser := range list {
				if i == winnerIdx {
					continue
				}
				loserSkill := loser.skill
				loserSkill.Enabled = isSkillEnabled(loserSkill, opts)
				group.Shadowed = append(group.Shadowed, loserSkill)
				diagnostics = append(diagnostics, SkillDiagnostic{
					Path:    loserSkill.Path,
					Problem: SkillProblemShadowed,
					Name:    name,
					Detail:  winner.skill.Path,
				})
			}
			// Builtin 技能不进入面向 UI 的 Conflicts，避免暴露隐藏内置技能或被界面覆写。
			if !winner.skill.Builtin {
				conflicts = append(conflicts, group)
			}
		}
	}

	collections := buildCollections(visibleSkills)
	return SkillLoadResult{
		Skills:      allSkills,
		Visible:     visibleSkills,
		Diagnostics: diagnostics,
		Conflicts:   conflicts,
		Collections: collections,
	}
}

// EnabledSkills 返回在本次加载结果中实际生效（已启用或内置常驻）的技能列表。
func EnabledSkills(res SkillLoadResult) []Skill {
	out := make([]Skill, 0, len(res.Skills))
	for _, s := range res.Skills {
		if s.Builtin || s.Enabled {
			out = append(out, s)
		}
	}
	return out
}

func allowSkillDirSymlink(src SkillSource, allowAll bool) bool {
	if allowAll {
		return true
	}
	return src.Scope == SkillScopeUser || src.AllowDirSymlink
}

func scanSkillSource(src SkillSource, allowSymlinks bool) ([]skillCandidate, []SkillDiagnostic) {
	if strings.TrimSpace(src.Dir) == "" {
		return nil, nil
	}
	allowDirSymlink := allowSkillDirSymlink(src, allowSymlinks)
	if !allowSymlinks {
		if baseDir := skillSourceAncestorBase(src); baseDir != "" {
			if err := rejectSymlinkParentSegments(baseDir, src.Dir); err != nil {
				if errors.Is(err, ErrSymlinkRejected) {
					return nil, []SkillDiagnostic{{Path: src.Dir, Problem: SkillProblemSymlink}}
				}
				return nil, nil
			}
		}
	}
	dirInfo, err := os.Lstat(src.Dir)
	if err != nil {
		return nil, nil
	}
	rootSymlink := false
	if dirInfo.Mode()&os.ModeSymlink != 0 {
		if !allowDirSymlink {
			return nil, []SkillDiagnostic{{Path: src.Dir, Problem: SkillProblemSymlink}}
		}
		if st, sErr := os.Stat(src.Dir); sErr != nil || !st.IsDir() {
			return nil, nil
		}
		rootSymlink = true
	} else if !dirInfo.IsDir() {
		return nil, nil
	}

	entries, err := os.ReadDir(src.Dir)
	if err != nil {
		return nil, nil
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	var cands []skillCandidate
	var diags []SkillDiagnostic
	for _, entry := range entries {
		entryName := entry.Name()
		if strings.HasPrefix(entryName, ".") {
			continue
		}
		dir := filepath.Join(src.Dir, entryName)
		linfo, lErr := os.Lstat(dir)
		if lErr != nil {
			continue
		}
		entrySymlink := false
		if linfo.Mode()&os.ModeSymlink != 0 {
			if !allowDirSymlink {
				diags = append(diags, SkillDiagnostic{Path: dir, Problem: SkillProblemSymlink})
				continue
			}
			st, sErr := os.Stat(dir)
			if sErr != nil || !st.IsDir() {
				continue
			}
			entrySymlink = true
		} else if !linfo.IsDir() {
			continue
		}

		skillFile := filepath.Join(dir, "SKILL.md")
		finfo, fErr := os.Lstat(skillFile)
		if fErr != nil {
			continue
		}
		if finfo.Mode()&os.ModeSymlink != 0 && !allowSymlinks {
			diags = append(diags, SkillDiagnostic{Path: skillFile, Problem: SkillProblemSymlink})
			continue
		}
		rawBytes, rErr := readRegularFileBounded(skillFile, !allowSymlinks, maxSkillResourceBytes)
		if rErr != nil {
			diags = append(diags, SkillDiagnostic{Path: skillFile, Problem: SkillProblemUnreadable, Detail: rErr.Error()})
			continue
		}

		cand, fileDiags, ok := parseSkillDocument(src, entryName, dir, skillFile, string(rawBytes))
		if ok {
			if rootSymlink || entrySymlink {
				cand.skill.ReadOnly = true
			}
			cands = append(cands, cand)
		} else {
			diags = append(diags, fileDiags...)
		}
	}
	return cands, diags
}

func parseSkillDocument(
	src SkillSource,
	dirBase, dir, skillFile, raw string,
) (skillCandidate, []SkillDiagnostic, bool) {
	parsed := ParseSkillFrontmatter(raw)
	if parsed.InvalidYAML != "" {
		return skillCandidate{}, []SkillDiagnostic{{
			Path:    skillFile,
			Problem: SkillProblemInvalidYAML,
			Detail:  parsed.InvalidYAML,
		}}, false
	}

	var notes []SkillDiagnostic
	if parsed.Unclosed {
		notes = append(notes, SkillDiagnostic{Path: skillFile, Problem: SkillProblemUnclosed})
	}

	name := strings.TrimSpace(frontmatterString(parsed.Values, "name"))
	if name == "" {
		name = dirBase
	}
	desc := strings.TrimSpace(frontmatterString(parsed.Values, "description"))
	if desc == "" {
		return skillCandidate{}, append(notes, SkillDiagnostic{
			Path:    skillFile,
			Problem: SkillProblemNoDescription,
		}), false
	}
	descRunes := utf8.RuneCountInString(desc)
	if descRunes > MaxSkillDescription {
		return skillCandidate{}, append(notes, SkillDiagnostic{
			Path:    skillFile,
			Problem: SkillProblemLongDescription,
			Detail:  strconv.Itoa(descRunes),
		}), false
	}
	if !ValidSkillName(name) {
		return skillCandidate{}, append(notes, SkillDiagnostic{
			Path:    skillFile,
			Problem: SkillProblemBadName,
			Detail:  name,
		}), false
	}
	if descRunes < MinSkillDescription {
		notes = append(notes, SkillDiagnostic{
			Path:    skillFile,
			Problem: SkillProblemShortDescription,
			Detail:  strconv.Itoa(descRunes),
			Warning: true,
		})
	}

	manualOnly := frontmatterBool(parsed.Values, "disable-model-invocation", "disableModelInvocation")
	isBuiltin := src.Plugin != nil && src.Plugin.Builtin
	collectionID := collectionIDForSource(src)

	skill := Skill{
		Name:        name,
		Description: desc,
		Content:     parsed.Body,
		Path:        filepath.Clean(skillFile),
		Dir:         filepath.Clean(dir),
		Scope:       src.Scope,
		Origin:      src.Origin,
		Root:        filepath.Clean(src.Dir),
		Plugin:      src.Plugin,
		Collection:  collectionID,
		ManualOnly:  manualOnly,
		Builtin:     isBuiltin,
		ReadOnly:    src.ReadOnly || isBuiltin || src.Scope == SkillScopePlugin,
		Enabled:     true,
	}
	return skillCandidate{skill: skill, notes: notes}, nil, true
}

func isSkillEnabled(s Skill, opts LoadOptions) bool {
	if s.Builtin {
		return true
	}
	if opts.DisabledCollections[s.Collection] {
		return false
	}
	if opts.DisabledPaths[filepath.Clean(s.Path)] || opts.DisabledPaths[s.Path] {
		return false
	}
	return true
}

func collectionIDForSource(src SkillSource) string {
	if src.Plugin != nil {
		return "plugin:" + src.Plugin.CollectionID()
	}
	return string(src.Scope) + ":" + string(src.Origin) + ":" + filepath.Clean(src.Dir)
}

func buildCollections(visible []Skill) []CollectionSummary {
	byID := make(map[string]*CollectionSummary)
	var order []string
	for _, s := range visible {
		col, ok := byID[s.Collection]
		if !ok {
			label := s.Root
			desc := ""
			if s.Plugin != nil {
				label = s.Plugin.Label
				desc = s.Plugin.Description
			}
			col = &CollectionSummary{
				ID:          s.Collection,
				Label:       label,
				Description: desc,
				Scope:       s.Scope,
				Root:        s.Root,
				Builtin:     s.Builtin,
				ReadOnly:    s.ReadOnly,
				AllEnabled:  true,
			}
			byID[s.Collection] = col
			order = append(order, s.Collection)
		}
		col.SkillPaths = append(col.SkillPaths, s.Path)
		col.Total++
		if !s.ReadOnly {
			col.ReadOnly = false
		}
		if s.Enabled {
			col.EnabledCnt++
		} else {
			col.AllEnabled = false
		}
	}
	out := make([]CollectionSummary, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out
}

func isPathSame(a, b string) bool {
	return isPathInside(a, b) && isPathInside(b, a)
}

// rejectSymlinkParentSegments 逐段 Lstat 校验 baseDir 与 targetDir 之间每一级已存在目录均非符号链接且为目录。
func rejectSymlinkParentSegments(baseDir, targetDir string) error {
	cleanBase := filepath.Clean(baseDir)
	cleanTarget := filepath.Clean(targetDir)
	rel, err := filepath.Rel(cleanBase, cleanTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("%w: %s", ErrSymlinkRejected, targetDir)
	}
	if rel == "." || rel == "" {
		return nil
	}
	cur := cleanBase
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		info, lErr := os.Lstat(cur)
		if errors.Is(lErr, os.ErrNotExist) {
			return nil
		}
		if lErr != nil {
			return lErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: parent directory is symlink: %s", ErrSymlinkRejected, cur)
		}
		if !info.IsDir() {
			return fmt.Errorf("skills: parent path is not a directory: %s", cur)
		}
	}
	return nil
}

// skillSourceAncestorBase 返回技能扫描源对应的祖先软链校验起点目录（优先显式 BaseDir，否则反推工作区根）。
func skillSourceAncestorBase(src SkillSource) string {
	if strings.TrimSpace(src.Dir) == "" {
		return ""
	}
	cleanSrc := filepath.Clean(src.Dir)
	if base := strings.TrimSpace(src.BaseDir); base != "" {
		cleanBase := filepath.Clean(base)
		if isPathInside(cleanBase, cleanSrc) && !isPathSame(cleanBase, cleanSrc) {
			return cleanBase
		}
	}
	if src.Scope == SkillScopeWorkspace {
		return inferWorkspaceBaseFromHiddenParent(cleanSrc)
	}
	return ""
}

func inferWorkspaceBaseFromHiddenParent(cleanSrc string) string {
	parent := filepath.Dir(cleanSrc)
	switch strings.ToLower(filepath.Base(parent)) {
	case ".plume", ".claude", ".agents":
		gp := filepath.Dir(parent)
		if gp != "" && gp != parent {
			return gp
		}
	}
	return ""
}

func readRegularFileBounded(path string, checkSymlink bool, maxBytes int64) ([]byte, error) {
	linfo, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 && checkSymlink {
		return nil, ErrSymlinkRejected
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("skills: path is not a regular file: %s", path)
	}
	if st.Size() > maxBytes {
		return nil, fmt.Errorf("skills: file size %d exceeds max %d bytes", st.Size(), maxBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("skills: file content exceeds max %d bytes", maxBytes)
	}
	return raw, nil
}
