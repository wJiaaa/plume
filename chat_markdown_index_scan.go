// chat_markdown_index_scan.go 负责工作区索引扫描、路径段安全快照和有界 fallback 查询。
package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/workspace"
)

func buildWorkspacePathIndex(root string) (*workspacePathSnapshot, error) {
	snapshot := &workspacePathSnapshot{
		byBase:   map[string][]workspacePathMatch{},
		safeDirs: map[string]struct{}{"": {}},
		blocked:  map[string]struct{}{},
		complete: true,
	}
	count := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if path == root {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if entry.Type()&os.ModeSymlink != 0 {
			snapshot.blocked[rel] = struct{}{}
			return nil
		}
		if entry.IsDir() && (workspaceIndexSkipDirs[entry.Name()] || strings.HasPrefix(entry.Name(), ".")) {
			snapshot.blocked[rel] = struct{}{}
			return filepath.SkipDir
		}
		if !entry.IsDir() && (!entry.Type().IsRegular() || workspace.IsSecretPath(path)) {
			return nil
		}
		if count >= workspaceIndexFileLimit {
			snapshot.complete = false
			return errors.New("workspace index limit reached")
		}
		kind := workspacePathFile
		if entry.IsDir() {
			snapshot.safeDirs[rel] = struct{}{}
			kind = workspacePathDir
			rel += "/"
		}
		match := workspacePathMatch{absPath: path, relPath: rel, kind: kind}
		base := strings.ToLower(filepath.Base(strings.TrimRight(path, string(filepath.Separator))))
		snapshot.byBase[base] = append(snapshot.byBase[base], match)
		count++
		return nil
	})
	for base := range snapshot.byBase {
		sort.Slice(snapshot.byBase[base], func(i, j int) bool {
			return snapshot.byBase[base][i].relPath < snapshot.byBase[base][j].relPath
		})
	}
	if err != nil && snapshot.complete {
		return snapshot, err
	}
	return snapshot, nil
}

func (s *workspaceIndexStore) locateWritten(cwd, written string, services ui.Services) ([]workspacePathMatch, string, bool) {
	if query, ok := workspaceRelativePath(cwd, written); ok {
		matches, ready := s.locate(cwd, query, services)
		return matches, query, ready
	}
	path := filepath.FromSlash(written)
	if !filepath.IsAbs(path) {
		return nil, "", true
	}
	root, err := filepath.Abs(cwd)
	if err != nil {
		return nil, "", true
	}
	root = filepath.Clean(root)
	key := root + "\x00absolute:" + filepath.Clean(path)
	matches, ready := s.locatePath(key, services, func() []workspacePathMatch {
		query, ok := resolveAbsoluteWorkspaceQuery(root, path)
		if !ok {
			return nil
		}
		s.mu.Lock()
		entry := s.roots[root]
		if entry != nil && entry.snapshot != nil {
			found, exact := entry.snapshot.find(query)
			if exact || entry.snapshot.complete {
				s.mu.Unlock()
				return found
			}
		}
		s.mu.Unlock()
		return locateWorkspaceQuery(root, query)
	})
	return matches, "", ready
}

func resolveAbsoluteWorkspaceQuery(root, path string) (string, bool) {
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	canonicalPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	query, ok := workspaceRelativePath(canonicalRoot, canonicalPath)
	if !ok {
		return "", false
	}
	rawRoot := filepath.Clean(path)
	for range strings.SplitSeq(query, "/") {
		rawRoot = filepath.Dir(rawRoot)
	}
	resolvedRawRoot, err := filepath.EvalSymlinks(rawRoot)
	if err != nil || filepath.Clean(resolvedRawRoot) != filepath.Clean(canonicalRoot) {
		return "", false
	}
	rawRel, err := filepath.Rel(rawRoot, path)
	if err != nil || workspacePathHasSymlink(rawRoot, filepath.ToSlash(rawRel)) {
		return "", false
	}
	return query, true
}

func (snapshot *workspacePathSnapshot) pathSafe(query string) bool {
	clean, ok := cleanWorkspaceQuery(query)
	if !ok {
		return false
	}
	parts := strings.Split(clean, "/")
	prefix := ""
	for i, part := range parts {
		if prefix != "" {
			prefix += "/"
		}
		prefix += part
		if _, blocked := snapshot.blocked[prefix]; blocked {
			return false
		}
		if i < len(parts)-1 {
			if _, safe := snapshot.safeDirs[prefix]; !safe {
				return false
			}
		}
	}
	return true
}

func (s *workspaceIndexStore) pathSafe(cwd, query string) (bool, bool) {
	root, err := filepath.Abs(cwd)
	if err != nil {
		return false, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.roots[filepath.Clean(root)]
	if entry == nil || entry.snapshot == nil {
		return false, false
	}
	return entry.snapshot.pathSafe(query), true
}

func (snapshot *workspacePathSnapshot) find(query string) (matches []workspacePathMatch, exact bool) {
	base := strings.ToLower(filepath.Base(query))
	for _, match := range snapshot.byBase[base] {
		rel := strings.TrimRight(filepath.ToSlash(match.relPath), "/")
		if rel == query {
			return []workspacePathMatch{match}, true
		}
		if strings.HasSuffix(rel, "/"+query) {
			matches = append(matches, match)
			if len(matches) == workspaceLocateLimit {
				break
			}
		}
	}
	return matches, false
}

func locateWorkspaceQuery(root, query string) []workspacePathMatch {
	if !workspacePathHasSymlink(root, query) {
		if exact := statWorkspacePath(filepath.Join(root, filepath.FromSlash(query)), query); len(exact) > 0 {
			return exact
		}
	}
	matches := make([]workspacePathMatch, 0, 2)
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if path == root {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() && (workspaceIndexSkipDirs[entry.Name()] || strings.HasPrefix(entry.Name(), ".")) {
			return filepath.SkipDir
		}
		if !entry.IsDir() && (!entry.Type().IsRegular() || workspace.IsSecretPath(path)) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if !strings.HasSuffix(strings.TrimRight(rel, "/"), "/"+query) {
			return nil
		}
		kind := workspacePathFile
		if entry.IsDir() {
			kind = workspacePathDir
			rel += "/"
		}
		matches = append(matches, workspacePathMatch{absPath: path, relPath: rel, kind: kind})
		if len(matches) == workspaceLocateLimit {
			return workspaceLocateLimitError
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, workspaceLocateLimitError) {
		return matches
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].relPath < matches[j].relPath })
	return matches
}

func statWorkspacePath(path, rel string) []workspacePathMatch {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || workspace.IsSecretPath(path) {
		return nil
	}
	kind := workspacePathFile
	if info.IsDir() {
		kind = workspacePathDir
		if rel != "" {
			rel = strings.TrimRight(filepath.ToSlash(rel), "/") + "/"
		}
	} else if !info.Mode().IsRegular() {
		return nil
	}
	return []workspacePathMatch{{absPath: filepath.Clean(path), relPath: rel, kind: kind}}
}
