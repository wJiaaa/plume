// composer_autocomplete_scan.go 异步扫描工作区文件、本地命令与技能元数据并计算模糊匹配分值。
package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"plume/internal/commands"
)

func (a *app) ensureWorkspaceFilesLoaded() {
	scope := a.currentScope()
	roots := make([]string, 0, 1+len(scope.ExtraRoots))
	if scope.CWD != "" {
		roots = append(roots, scope.CWD)
	}
	for _, extra := range scope.ExtraRoots {
		if extra != "" && !slices.Contains(roots, extra) {
			roots = append(roots, extra)
		}
	}
	key := strings.Join(roots, "\x00")
	if key == "" {
		if a.ac.fileCacheKey != "" || a.ac.fileCacheLoading || len(a.ac.files) > 0 {
			a.ac.fileCacheKey = ""
			a.ac.fileCacheLoading = false
			a.ac.fileCacheGen++
			a.ac.files = nil
			a.ac.cachedItemsValid = false
		}
		return
	}
	if a.ac.fileCacheKey == key && time.Since(a.ac.fileCacheAt) < acCacheTTL {
		return
	}
	if a.ac.fileCacheLoading && a.ac.fileCacheKey == key {
		return
	}
	update := a.update
	if update == nil {
		return
	}
	a.ac.fileCacheKey = key
	a.ac.fileCacheLoading = true
	a.ac.fileCacheGen++
	gen := a.ac.fileCacheGen
	go func() {
		entries := scanWorkspaceEntries(roots, acMaxFiles)
		update(func() {
			if a.ac.fileCacheGen != gen {
				return
			}
			a.ac.fileCacheLoading = false
			a.ac.fileCacheAt = time.Now()
			a.ac.files = entries
			a.ac.fileCacheGen++
			a.ac.cachedItemsValid = false
		})
	}()
}

func scanWorkspaceEntries(roots []string, limit int) []acFileEntry {
	var out []acFileEntry
	multi := len(roots) > 1
	for idx, root := range roots {
		root = filepath.Clean(root)
		rootLabel := ""
		if multi && idx > 0 {
			rootLabel = filepath.Base(root)
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if p == root {
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				switch name {
				case ".git", "node_modules", ".build", ".next", ".nuxt", "dist", "target", ".venv", "__pycache__", ".mygo":
					return filepath.SkipDir
				}
				if strings.HasPrefix(name, ".") && name != ".plume" && name != ".claude" && name != ".agents" && name != ".github" {
					return filepath.SkipDir
				}
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if rootLabel != "" {
				rel = rootLabel + "/" + rel
			}
			out = append(out, acFileEntry{
				rel:       rel,
				abs:       p,
				isDir:     d.IsDir(),
				rootLabel: rootLabel,
			})
			if len(out) >= limit {
				return fs.SkipAll
			}
			return nil
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (a *app) ensureLocalExtensionsLoaded() {
	a.refreshLocalExtensions(false)
}

func (a *app) refreshLocalExtensions(force bool) {
	cwd := a.currentSessionCWD()
	key := cwd + "\x00" + a.dataDir
	if !force {
		if a.ac.extCacheKey == key && time.Since(a.ac.extCacheAt) < acCacheTTL {
			return
		}
		if a.ac.extCacheLoading && a.ac.extCacheKey == key {
			return
		}
	}
	update := a.update
	if update == nil {
		return
	}
	a.ac.extCacheKey = key
	a.ac.extCacheLoading = true
	a.ac.extCacheGen++
	gen := a.ac.extCacheGen
	dataDir := a.dataDir
	go func() {
		cmds := discoverLocalCommands(cwd, dataDir)
		skills := discoverLocalSkills(cwd, dataDir)
		update(func() {
			if a.ac.extCacheGen != gen || a.currentSessionCWD()+"\x00"+a.dataDir != key {
				return
			}
			a.ac.extCacheLoading = false
			a.ac.extCacheAt = time.Now()
			a.ac.commands = cmds
			a.ac.skills = skills
			a.ac.extCacheGen++
			a.ac.cachedItemsValid = false
		})
	}()
}

// discoverLocalCommands 委托 internal/commands 按四层优先级加载工作区与个人 Markdown 命令。
func discoverLocalCommands(cwd, dataDir string) []commands.DiskCommand {
	return commands.LoadForWorkspace(dataDir, cwd).Commands
}

func diskCommandsToEntries(cmds []commands.DiskCommand) []commands.Entry {
	out := make([]commands.Entry, 0, len(cmds))
	for i := range cmds {
		cmd := cmds[i]
		diskCopy := cmd
		out = append(out, commands.Entry{
			Name:         cmd.Name,
			Description:  cmd.Description,
			ArgumentHint: cmd.ArgumentHint,
			Action:       commands.ActionNone,
			Disk:         &diskCopy,
		})
	}
	return out
}

func unreadableCommandMatch(dataDir, cwd string, diags []commands.Diagnostic, diskEntries []commands.Entry, invName string) bool {
	if len(diags) == 0 {
		return false
	}
	sources := commands.Sources(dataDir, cwd)
	var unreadable []commands.Entry
	for _, d := range diags {
		if d.Problem != commands.ProblemUnreadable {
			continue
		}
		name := ""
		for _, src := range sources {
			if src.Dir == "" {
				continue
			}
			rel, err := filepath.Rel(src.Dir, d.Path)
			if err != nil || strings.HasPrefix(rel, "..") {
				continue
			}
			if len(rel) >= 3 && strings.EqualFold(rel[len(rel)-3:], ".md") {
				rel = rel[:len(rel)-3]
			}
			name = strings.ToLower(strings.ReplaceAll(filepath.ToSlash(rel), "/", ":"))
			break
		}
		if name != "" && commands.ValidCommandName(name) {
			unreadable = append(unreadable, commands.Entry{Name: name, Source: d.Path})
		}
	}
	if len(unreadable) == 0 {
		return false
	}
	combined := commands.DedupeEntries(diskEntries, unreadable)
	resolved, found := commands.ResolveEntry(combined, invName)
	return found && resolved.Disk == nil && resolved.Source != ""
}

// discoverLocalSkills 扫描项目与个人技能目录中的 */SKILL.md。
func discoverLocalSkills(cwd, dataDir string) []localSkill {
	home, _ := os.UserHomeDir()
	type dirSource struct {
		dir        string
		sourceKind string
	}
	var dirs []dirSource
	if cwd != "" {
		dirs = append(dirs,
			dirSource{filepath.Join(cwd, ".plume", "skills"), acSourceProject},
			dirSource{filepath.Join(cwd, ".agents", "skills"), acSourceProject},
			dirSource{filepath.Join(cwd, ".claude", "skills"), acSourceProject},
		)
	}
	if dataDir != "" {
		dirs = append(dirs, dirSource{filepath.Join(dataDir, "skills"), acSourcePersonal})
	}
	if home != "" {
		dirs = append(dirs,
			dirSource{filepath.Join(home, ".agents", "skills"), acSourcePersonal},
			dirSource{filepath.Join(home, ".claude", "skills"), acSourcePersonal},
		)
	}

	seen := map[string]bool{}
	var out []localSkill
	for _, ds := range dirs {
		entries, err := os.ReadDir(ds.dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			skillFile := filepath.Join(ds.dir, ent.Name(), "SKILL.md")
			if _, err := os.Stat(skillFile); err != nil {
				continue
			}
			fmName, fmDesc := parseSkillFrontmatter(skillFile)
			name := strings.TrimSpace(fmName)
			if name == "" {
				name = ent.Name()
			}
			key := strings.ToLower(name)
			if seen[key] {
				continue
			}
			seen[key] = true
			desc := strings.TrimSpace(fmDesc)
			out = append(out, localSkill{
				name:        name,
				description: desc,
				path:        skillFile,
				sourceKind:  ds.sourceKind,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func parseSkillFrontmatter(path string) (name, desc string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return "", firstNonEmptyLine(s)
	}
	rest := s[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", firstNonEmptyLine(s)
	}
	header := rest[:end]
	for _, line := range strings.Split(header, "\n") {
		line = strings.TrimSpace(line)
		if k, v, ok := strings.Cut(line, ":"); ok {
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "name":
				name = v
			case "description":
				desc = v
			}
		}
	}
	return name, desc
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "#"))
		if line != "" {
			if r := []rune(line); len(r) > 80 {
				return string(r[:80]) + "…"
			}
			return line
		}
	}
	return ""
}

func acMatchScore(query, target string) (int, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 1, true
	}
	t := strings.ToLower(target)
	base := strings.ToLower(filepath.Base(target))
	switch {
	case base == q || t == q:
		return 100, true
	case strings.HasPrefix(base, q):
		return 80, true
	case strings.HasPrefix(t, q):
		return 70, true
	case strings.Contains(base, q):
		return 50, true
	case strings.Contains(t, q):
		return 30, true
	default:
		// 简单子序列匹配（如 "cs" 匹配 "composer_state.go"）。
		qi := 0
		qRunes := []rune(q)
		for _, r := range t {
			if r == qRunes[qi] {
				qi++
				if qi == len(qRunes) {
					return 15, true
				}
			}
		}
		return 0, false
	}
}
