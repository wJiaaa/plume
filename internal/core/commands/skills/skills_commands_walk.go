// skills_commands_walk.go 负责自定义 `/` 命令目录的深度受限递归扫描、先 Lstat 防软链校验、
// 单文件 frontmatter 解析、遮蔽来源追踪与唯一末段命令名解析。
package skills

import (
	"errors"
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
