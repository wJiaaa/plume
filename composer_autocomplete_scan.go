// composer_autocomplete_scan.go 异步扫描工作区文件、本地命令与技能元数据并计算模糊匹配分值。
package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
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
	a.ac.fileCacheKey = key
	a.ac.fileCacheLoading = true
	a.ac.fileCacheGen++
	gen := a.ac.fileCacheGen
	update := a.update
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
	cwd := a.currentSessionCWD()
	key := cwd + "\x00" + a.dataDir
	if a.ac.extCacheKey == key && time.Since(a.ac.extCacheAt) < acCacheTTL {
		return
	}
	if a.ac.extCacheLoading && a.ac.extCacheKey == key {
		return
	}
	a.ac.extCacheKey = key
	a.ac.extCacheLoading = true
	a.ac.extCacheGen++
	gen := a.ac.extCacheGen
	dataDir := a.dataDir
	update := a.update
	go func() {
		cmds := discoverLocalCommands(cwd, dataDir)
		skills := discoverLocalSkills(cwd, dataDir)
		update(func() {
			if a.ac.extCacheGen != gen {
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

// discoverLocalCommands 扫描项目与个人目录下的 Markdown 自定义命令（.plume/commands、.claude/commands）。
func discoverLocalCommands(cwd, dataDir string) []localCommand {
	home, _ := os.UserHomeDir()
	type dirSource struct {
		dir        string
		sourceKind string
	}
	var dirs []dirSource
	if cwd != "" {
		dirs = append(dirs,
			dirSource{filepath.Join(cwd, ".plume", "commands"), acSourceProject},
			dirSource{filepath.Join(cwd, ".claude", "commands"), acSourceProject},
		)
	}
	if dataDir != "" {
		dirs = append(dirs, dirSource{filepath.Join(dataDir, "commands"), acSourcePersonal})
	}
	if home != "" {
		dirs = append(dirs, dirSource{filepath.Join(home, ".claude", "commands"), acSourcePersonal})
	}

	seen := map[string]bool{}
	var out []localCommand
	for _, ds := range dirs {
		info, err := os.Stat(ds.dir)
		if err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(ds.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if !strings.EqualFold(filepath.Ext(d.Name()), ".md") {
				return nil
			}
			rel, err := filepath.Rel(ds.dir, p)
			if err != nil {
				return nil
			}
			name := strings.TrimSuffix(filepath.ToSlash(rel), filepath.Ext(rel))
			name = strings.ReplaceAll(name, "/", ":")
			key := strings.ToLower(name)
			if name == "" || key == "clear" || seen[key] {
				return nil
			}
			seen[key] = true
			desc := extractMarkdownDescription(p)
			out = append(out, localCommand{
				name:        name,
				description: desc,
				path:        p,
				sourceKind:  ds.sourceKind,
			})
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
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

func extractMarkdownDescription(path string) string {
	_, desc := parseSkillFrontmatter(path)
	return desc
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

func stripMarkdownFrontmatter(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return strings.TrimSpace(s)
	}
	rest := s[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return strings.TrimSpace(s)
	}
	body := rest[end+4:]
	return strings.TrimSpace(body)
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
