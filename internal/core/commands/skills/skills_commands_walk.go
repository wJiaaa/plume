// skills_commands_walk.go 负责自定义 `/` 命令目录的深度受限递归扫描、先 Lstat 防软链校验、
// 单文件 frontmatter 解析、遮蔽来源追踪与唯一末段命令名解析。
package skills

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"plume/internal/core/commands"
)

func resolveDiskCommand(list []commands.DiskCommand, wanted string) (commands.DiskCommand, bool) {
	for _, c := range list {
		if strings.ToLower(c.Name) == wanted {
			return c, true
		}
	}
	if strings.Contains(wanted, ":") {
		return commands.DiskCommand{}, false
	}
	var matched commands.DiskCommand
	hits := 0
	for _, c := range list {
		segs := strings.Split(strings.ToLower(c.Name), ":")
		if len(segs) > 1 && segs[len(segs)-1] == wanted {
			matched = c
			hits++
			if hits > 1 {
				return commands.DiskCommand{}, false
			}
		}
	}
	return matched, hits == 1
}

func parseCommandFile(
	src commands.Source,
	file string,
	seen map[string]string,
	builtins map[string]BuiltinCommand,
	allowSymlinks bool,
) (commands.DiskCommand, []commands.Diagnostic, *CommandShadow, bool) {
	rawBytes, err := readRegularFileNoSymlink(file, !allowSymlinks)
	if err != nil {
		if errors.Is(err, ErrSymlinkRejected) {
			return commands.DiskCommand{}, []commands.Diagnostic{{Path: file, Problem: ProblemSymlink}}, nil, false
		}
		return commands.DiskCommand{}, []commands.Diagnostic{{Path: file, Problem: commands.ProblemUnreadable, Detail: err.Error()}}, nil, false
	}

	var diags []commands.Diagnostic
	parsed := commands.ParseFrontmatter(string(rawBytes))
	if parsed.Unclosed {
		diags = append(diags, commands.Diagnostic{Path: file, Problem: commands.ProblemUnclosed})
	}
	fm := parsed.Frontmatter
	name := strings.TrimSpace(fm["name"])
	if name == "" {
		name = commandNameFromPath(src.Dir, file)
	}
	if !commands.ValidCommandName(name) {
		diags = append(diags, commands.Diagnostic{Path: file, Problem: commands.ProblemBadName, Detail: name})
		return commands.DiskCommand{}, diags, nil, false
	}
	if b, shadowedByBuiltin := builtins[name]; shadowedByBuiltin {
		diags = append(diags, commands.Diagnostic{Path: file, Problem: commands.ProblemShadowed, Detail: "builtin:" + b.Name})
		return commands.DiskCommand{}, diags, &CommandShadow{
			Name:         name,
			ShadowedPath: file,
			WinnerSource: "builtin:" + b.Name,
			Scope:        src.Scope,
			Origin:       src.Origin,
		}, false
	}
	if winner, exists := seen[name]; exists {
		diags = append(diags, commands.Diagnostic{Path: file, Problem: commands.ProblemShadowed, Detail: winner})
		return commands.DiskCommand{}, diags, &CommandShadow{
			Name:         name,
			ShadowedPath: file,
			WinnerPath:   winner,
			WinnerSource: winner,
			Scope:        src.Scope,
			Origin:       src.Origin,
		}, false
	}
	seen[name] = file

	desc := strings.TrimSpace(fm["description"])
	if desc == "" {
		desc = firstNonEmptyBodyLine(parsed.Body)
	}
	desc = truncateByRunes(desc, cmdMaxDescription)

	hint := strings.TrimSpace(firstPresent(fm, "argument-hint", "argumentHint"))
	rawDeliver := strings.TrimSpace(firstPresent(fm, "deliver", "delivery"))
	deliver, badDeliver := parseCommandDelivery(rawDeliver)
	if badDeliver {
		diags = append(diags, commands.Diagnostic{Path: file, Problem: commands.ProblemBadDeliver, Detail: rawDeliver})
	}
	return commands.DiskCommand{
		Name:         name,
		Description:  desc,
		Content:      strings.TrimSpace(parsed.Body),
		Path:         file,
		Scope:        src.Scope,
		Origin:       src.Origin,
		ArgumentHint: hint,
		Deliver:      deliver,
	}, diags, nil, true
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

// commandSourceWorkspaceBase 返回工作区命令源（.plume/.claude）对应的祖先软链校验起点目录。
func commandSourceWorkspaceBase(workspaceDir string, src commands.Source) string {
	if src.Scope != commands.ScopeWorkspace || strings.TrimSpace(src.Dir) == "" {
		return ""
	}
	cleanSrc := filepath.Clean(src.Dir)
	if ws := strings.TrimSpace(workspaceDir); ws != "" {
		cleanWS := filepath.Clean(ws)
		if isPathInside(cleanWS, cleanSrc) && !isPathSame(cleanWS, cleanSrc) {
			return cleanWS
		}
	}
	return inferWorkspaceBaseFromHiddenParent(cleanSrc)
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

func walkCommandSource(workspaceDir string, src commands.Source, depth int, allowSymlinks bool) ([]string, []commands.Diagnostic) {
	if !allowSymlinks {
		if baseDir := commandSourceWorkspaceBase(workspaceDir, src); baseDir != "" {
			if err := rejectSymlinkParentSegments(baseDir, src.Dir); err != nil {
				if errors.Is(err, ErrSymlinkRejected) {
					return nil, []commands.Diagnostic{{Path: src.Dir, Problem: ProblemSymlink}}
				}
				return nil, nil
			}
		}
	}
	return walkCommandMarkdown(src.Dir, depth, allowSymlinks)
}

func walkCommandMarkdown(dir string, depth int, allowSymlinks bool) ([]string, []commands.Diagnostic) {
	if depth <= 0 || dir == "" {
		return nil, nil
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, nil
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if !allowSymlinks {
			return nil, []commands.Diagnostic{{Path: dir, Problem: ProblemSymlink}}
		}
		if st, sErr := os.Stat(dir); sErr != nil || !st.IsDir() {
			return nil, nil
		}
	} else if !info.IsDir() {
		return nil, nil
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	var files []string
	var diags []commands.Diagnostic
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(dir, name)
		linfo, lErr := os.Lstat(full)
		if lErr != nil {
			diags = append(diags, commands.Diagnostic{Path: full, Problem: commands.ProblemUnreadable, Detail: lErr.Error()})
			continue
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			if !allowSymlinks {
				diags = append(diags, commands.Diagnostic{Path: full, Problem: ProblemSymlink})
				continue
			}
			tinfo, sErr := os.Stat(full)
			if sErr != nil {
				diags = append(diags, commands.Diagnostic{Path: full, Problem: commands.ProblemUnreadable, Detail: sErr.Error()})
				continue
			}
			linfo = tinfo
		}
		if linfo.IsDir() {
			subFiles, subDiags := walkCommandMarkdown(full, depth-1, allowSymlinks)
			files = append(files, subFiles...)
			diags = append(diags, subDiags...)
		} else if linfo.Mode().IsRegular() && strings.HasSuffix(strings.ToLower(name), ".md") {
			files = append(files, full)
		}
	}
	sort.Strings(files)
	return files, diags
}

func firstPresent(m map[string]string, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v
		}
	}
	return ""
}

func parseCommandDelivery(raw string) (commands.Delivery, bool) {
	switch raw {
	case "", "prompt":
		return commands.DeliveryDefault, false
	case "steer":
		return commands.DeliverySteer, false
	case "followUp":
		return commands.DeliveryFollowUp, false
	default:
		return commands.DeliveryDefault, true
	}
}

func commandNameFromPath(dir, file string) string {
	rel, err := filepath.Rel(dir, file)
	if err != nil {
		rel = filepath.Base(file)
	}
	if len(rel) >= 3 && strings.EqualFold(rel[len(rel)-3:], ".md") {
		rel = rel[:len(rel)-3]
	}
	return strings.ToLower(strings.Join(strings.Split(rel, string(filepath.Separator)), ":"))
}

func firstNonEmptyBodyLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func truncateByRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit || limit <= 1 {
		return s
	}
	return string(runes[:limit-1]) + "…"
}
