// chat_markdown_index_scan.go 负责工作区索引扫描、路径段安全快照和有界 fallback 查询。
package filelink

import (
	"errors"
	"hash/fnv"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/pane"
	"plume/internal/core/workspace"
)

func shouldSkipWorkspaceIndexDir(name string) bool {
	if workspaceIndexSkipDirs[name] {
		return true
	}
	if strings.HasPrefix(name, ".") {
		switch name {
		case ".github", ".agents", ".claude", ".plume":
			return false
		default:
			return true
		}
	}
	return false
}

func BuildWorkspacePathIndex(root string) (*WorkspacePathSnapshot, error) {
	snapshot := &WorkspacePathSnapshot{
		ByBase:   map[string][]pane.WorkspacePathMatch{},
		SafeDirs: map[string]struct{}{"": {}},
		Blocked:  map[string]struct{}{},
		Complete: true,
	}
	// WalkDir 不跟随符号链接目录且下方跳过所有软链文件，预先规范化一次根目录即可对后代做纯词法敏感路径判定，
	// 避免大仓库每次全盘扫描触发数万次 EvalSymlinks/Lstat 系统调用。
	canonRoot := workspace.Canonical(root)
	digest := fnv.New64a()
	var tagBuf [2]byte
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
			snapshot.Blocked[rel] = struct{}{}
			_, _ = digest.Write([]byte("B\x00"))
			_, _ = digest.Write([]byte(rel))
			_, _ = digest.Write([]byte{'\n'})
			return nil
		}
		if entry.IsDir() && shouldSkipWorkspaceIndexDir(entry.Name()) {
			snapshot.Blocked[rel] = struct{}{}
			_, _ = digest.Write([]byte("B\x00"))
			_, _ = digest.Write([]byte(rel))
			_, _ = digest.Write([]byte{'\n'})
			return filepath.SkipDir
		}
		if !entry.IsDir() && (!entry.Type().IsRegular() || workspace.IsSecretPathLexical(filepath.Join(canonRoot, filepath.FromSlash(rel)))) {
			return nil
		}
		if count >= workspaceIndexFileLimit {
			snapshot.Complete = false
			return errors.New("workspace index limit reached")
		}
		kind := pane.WorkspacePathFile
		if entry.IsDir() {
			snapshot.SafeDirs[rel] = struct{}{}
			kind = pane.WorkspacePathDir
			rel += "/"
		}
		match := pane.WorkspacePathMatch{AbsPath: path, RelPath: rel, Kind: kind}
		base := strings.ToLower(filepath.Base(strings.TrimRight(path, string(filepath.Separator))))
		snapshot.ByBase[base] = append(snapshot.ByBase[base], match)
		tagBuf[0] = byte(kind)
		tagBuf[1] = 0
		_, _ = digest.Write(tagBuf[:])
		_, _ = digest.Write([]byte(rel))
		_, _ = digest.Write([]byte{'\n'})
		count++
		return nil
	})
	snapshot.Digest = digest.Sum64()
	for base := range snapshot.ByBase {
		sort.Slice(snapshot.ByBase[base], func(i, j int) bool {
			return snapshot.ByBase[base][i].RelPath < snapshot.ByBase[base][j].RelPath
		})
	}
	if err != nil && snapshot.Complete {
		return snapshot, err
	}
	return snapshot, nil
}

func (s *WorkspaceIndexStore) LocateWritten(cwd, written string, ctx *ui.Context) ([]pane.WorkspacePathMatch, string, bool) {
	if query, ok := workspaceRelativePath(cwd, written); ok {
		matches, ready := s.Locate(cwd, query, ctx)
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
	matches, ready := s.locatePath(key, ctx, func() []pane.WorkspacePathMatch {
		query, ok := resolveAbsoluteWorkspaceQuery(root, path)
		if !ok {
			return nil
		}
		s.Mu.Lock()
		entry := s.Roots[root]
		if entry != nil && entry.Snapshot != nil {
			found, exact := entry.Snapshot.find(query)
			if exact || entry.Snapshot.Complete {
				s.Mu.Unlock()
				return found
			}
		}
		s.Mu.Unlock()
		return LocateWorkspaceQuery(root, query)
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
	if err != nil || WorkspacePathHasSymlink(rawRoot, filepath.ToSlash(rawRel)) {
		return "", false
	}
	return query, true
}

func (snapshot *WorkspacePathSnapshot) PathSafe(query string) bool {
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
		if _, blocked := snapshot.Blocked[prefix]; blocked {
			return false
		}
		if i < len(parts)-1 {
			if _, safe := snapshot.SafeDirs[prefix]; !safe {
				return false
			}
		}
	}
	return true
}

func (s *WorkspaceIndexStore) PathSafe(cwd, query string) (bool, bool) {
	root, err := filepath.Abs(cwd)
	if err != nil {
		return false, true
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	entry := s.Roots[filepath.Clean(root)]
	if entry == nil || entry.Snapshot == nil {
		return false, false
	}
	return entry.Snapshot.PathSafe(query), true
}

func (snapshot *WorkspacePathSnapshot) find(query string) (matches []pane.WorkspacePathMatch, exact bool) {
	base := strings.ToLower(filepath.Base(query))
	for _, match := range snapshot.ByBase[base] {
		rel := strings.TrimRight(filepath.ToSlash(match.RelPath), "/")
		if rel == query {
			return []pane.WorkspacePathMatch{match}, true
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

// LocateWorkspaceQuery 在总索引截断时执行有界目录遍历以按后缀定位工作区路径，防止超大仓库失控全盘扫描。
func LocateWorkspaceQuery(root, query string) []pane.WorkspacePathMatch {
	return locateWorkspaceQueryWithLimit(root, query, workspaceFallbackWalkLimit)
}

func locateWorkspaceQueryWithLimit(root, query string, maxVisited int) []pane.WorkspacePathMatch {
	if !WorkspacePathHasSymlink(root, query) {
		if exact := statWorkspacePath(filepath.Join(root, filepath.FromSlash(query)), query); len(exact) > 0 {
			return exact
		}
	}
	matches := make([]pane.WorkspacePathMatch, 0, 2)
	visited := 0
	canonRoot := workspace.Canonical(root)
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
		if entry.IsDir() && shouldSkipWorkspaceIndexDir(entry.Name()) {
			return filepath.SkipDir
		}
		if maxVisited > 0 {
			visited++
			if visited > maxVisited {
				return workspaceFallbackWalkLimitError
			}
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if !entry.IsDir() && (!entry.Type().IsRegular() || workspace.IsSecretPathLexical(filepath.Join(canonRoot, filepath.FromSlash(rel)))) {
			return nil
		}
		if !strings.HasSuffix(strings.TrimRight(rel, "/"), "/"+query) {
			return nil
		}
		kind := pane.WorkspacePathFile
		if entry.IsDir() {
			kind = pane.WorkspacePathDir
			rel += "/"
		}
		matches = append(matches, pane.WorkspacePathMatch{AbsPath: path, RelPath: rel, Kind: kind})
		if len(matches) == workspaceLocateLimit {
			return workspaceLocateLimitError
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, workspaceLocateLimitError) && !errors.Is(walkErr, workspaceFallbackWalkLimitError) {
		return matches
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].RelPath < matches[j].RelPath })
	return matches
}

func statWorkspacePath(path, rel string) []pane.WorkspacePathMatch {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || workspace.IsSecretPath(path) {
		return nil
	}
	kind := pane.WorkspacePathFile
	if info.IsDir() {
		kind = pane.WorkspacePathDir
		if rel != "" {
			rel = strings.TrimRight(filepath.ToSlash(rel), "/") + "/"
		}
	} else if !info.Mode().IsRegular() {
		return nil
	}
	return []pane.WorkspacePathMatch{{AbsPath: filepath.Clean(path), RelPath: rel, Kind: kind}}
}

func addContextWaiter(waiters *map[*ui.Context]struct{}, ctx *ui.Context) {
	if ctx == nil {
		return
	}
	if *waiters == nil {
		*waiters = map[*ui.Context]struct{}{}
	}
	(*waiters)[ctx] = struct{}{}
}

// PeekRevision 无锁读取当前工作区索引修订号原子快照，供非订阅路径复用。
func (s *WorkspaceIndexStore) PeekRevision() uint64 {
	return s.Revision.Load()
}

// RevisionSignalFor 返回绑定到窗口上下文 ctx 的响应式索引修订号信号，并在当前 UI 所有者销毁时自动回收引用；
// 视图挂载期应调用一次并复用返回的信号句柄，避免高频渲染帧重复加锁与注册 OnCleanup。
func (s *WorkspaceIndexStore) RevisionSignalFor(ctx *ui.Context) *ui.Signal[uint64] {
	if ctx == nil {
		return nil
	}
	s.Mu.Lock()
	if s.revSigs == nil {
		s.revSigs = map[*ui.Context]*revSigEntry{}
	}
	entry := s.revSigs[ctx]
	if entry == nil {
		if len(s.revSigs) >= 64 {
			for k, v := range s.revSigs {
				if v.refs <= 0 {
					delete(s.revSigs, k)
				}
			}
		}
		entry = &revSigEntry{sig: ui.NewSignal(s.Revision.Load())}
		s.revSigs[ctx] = entry
	}
	entry.refs++
	sig := entry.sig
	s.Mu.Unlock()
	ui.OnCleanup(func() {
		s.Mu.Lock()
		if entry.refs > 0 {
			entry.refs--
		}
		if entry.refs <= 0 && s.revSigs[ctx] == entry {
			delete(s.revSigs, ctx)
			s.removeContextWaitersLocked(ctx)
		}
		s.Mu.Unlock()
	})
	return sig
}

// RevisionFor 返回指定窗口上下文的响应式索引修订号；无上下文时退回原子快照。
// 采用活跃引用计数回收冷条目，严禁清表误杀仍在监听的主窗信号。
func (s *WorkspaceIndexStore) RevisionFor(ctx *ui.Context) uint64 {
	if sig := s.RevisionSignalFor(ctx); sig != nil {
		return sig.Get()
	}
	return s.PeekRevision()
}

func (s *WorkspaceIndexStore) removeContextWaitersLocked(ctx *ui.Context) {
	for _, entry := range s.Roots {
		if entry != nil && entry.Waiters != nil {
			delete(entry.Waiters, ctx)
		}
	}
	for _, q := range s.Queries {
		if q != nil && q.waiters != nil {
			delete(q.waiters, ctx)
		}
	}
}

func (s *WorkspaceIndexStore) notifyWorkspaceWaiters(waiters map[*ui.Context]struct{}, rev uint64) {
	type target struct {
		ctx *ui.Context
		sig *ui.Signal[uint64]
	}
	s.Mu.Lock()
	var targets []target
	seen := make(map[*ui.Context]struct{}, len(waiters)+len(s.revSigs))
	for ctx := range waiters {
		if ctx == nil {
			continue
		}
		seen[ctx] = struct{}{}
		entry := s.revSigs[ctx]
		if entry == nil || entry.refs <= 0 {
			continue
		}
		targets = append(targets, target{ctx: ctx, sig: entry.sig})
	}
	for ctx, entry := range s.revSigs {
		if ctx == nil || entry == nil || entry.refs <= 0 {
			continue
		}
		if _, ok := seen[ctx]; !ok {
			targets = append(targets, target{ctx: ctx, sig: entry.sig})
		}
	}
	s.Mu.Unlock()
	for _, t := range targets {
		sig := t.sig
		t.ctx.Post(func() {
			if sig != nil {
				sig.Set(rev)
			}
		})
	}
}
