// ignore.go 提供统一的工作区嵌套 .gitignore 匹配器（支持默认产物目录过滤、逐层子目录 .gitignore 作用域栈、
// .git/info/exclude 与 worktree commondir），供文件树监听/置灰/搜索与 Agent tools 共用。
package workspace

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const (
	maxGitignoreFileBytes = 512 * 1024
	maxNestedIgnoreCache  = 4096
)

var commonIgnoredDirNames = [...]string{
	".git",
	"node_modules",
	"__pycache__",
	".venv",
	"venv",
	"target",
	"dist",
	"build",
	".next",
	".cache",
}

// NewIgnoredDirSet 基于工作区与工具遍历共用的基础忽略目录集构造独立查找表，并附加调用方专属目录名。
func NewIgnoredDirSet(extra ...string) map[string]bool {
	out := make(map[string]bool, len(commonIgnoredDirNames)+len(extra))
	for _, dir := range commonIgnoredDirNames {
		out[dir] = true
	}
	for _, dir := range extra {
		if dir != "" {
			out[dir] = true
		}
	}
	return out
}

var defaultIgnoredDirs = NewIgnoredDirSet("vendor", ".nuxt", ".turbo")

var defaultIgnoredFiles = map[string]bool{
	".DS_Store": true,
	"Thumbs.db": true,
}

// IgnoreMatcher 封装工作区目录树的分层忽略规则（含 .git/info/exclude、祖先与嵌套子目录 .gitignore，及可选默认噪声过滤）。
// 方法并发安全，可在文件监听、目录树加载与搜索协程中并发调用。
type IgnoreMatcher struct {
	rootDir         string
	evalRoot        string
	rootPrefix      string
	rootPrefixSegs  []string
	includeDefaults bool
	baseRules       []ignoreRule

	mu          sync.RWMutex
	nestedRules map[string][]ignoreRule
}

// NewIgnoreMatcher 为 rootDir 构造工作区忽略匹配器（启用默认构建/依赖产物忽略，并支持嵌套子目录 .gitignore）。
func NewIgnoreMatcher(rootDir string) *IgnoreMatcher {
	return newIgnoreMatcher(rootDir, true)
}

// NewGitIgnoreMatcher 为 rootDir 构造纯 Git 忽略匹配器（不启用默认产物硬编码忽略，仅遵循 .git、exclude 与嵌套 .gitignore）。
func NewGitIgnoreMatcher(rootDir string) *IgnoreMatcher {
	return newIgnoreMatcher(rootDir, false)
}

func newIgnoreMatcher(rootDir string, includeDefaults bool) *IgnoreMatcher {
	m := &IgnoreMatcher{
		includeDefaults: includeDefaults,
		nestedRules:     map[string][]ignoreRule{},
	}
	cleanRoot := strings.TrimSpace(rootDir)
	if cleanRoot == "" {
		return m
	}
	cleanRoot = filepath.Clean(cleanRoot)
	m.rootDir = cleanRoot
	m.evalRoot = cleanRoot

	if repoRoot, ok := findGitRepoRoot(cleanRoot, true); ok {
		if rel, err := filepath.Rel(repoRoot, cleanRoot); err == nil && !strings.HasPrefix(rel, "..") {
			m.evalRoot = repoRoot
			m.rootPrefix = normalizeRepoRel(rel)
			if m.rootPrefix != "" {
				m.rootPrefixSegs = strings.Split(m.rootPrefix, "/")
			}
		}
	}

	for _, excludePath := range resolveGitExcludePaths(m.evalRoot) {
		m.baseRules = append(m.baseRules, loadIgnoreRulesFile(excludePath, "")...)
	}
	m.baseRules = append(m.baseRules, loadIgnoreRulesFile(filepath.Join(m.evalRoot, ".gitignore"), "")...)

	if m.rootPrefix != "" {
		curAbs := m.evalRoot
		curRel := ""
		for _, seg := range m.rootPrefixSegs {
			curAbs = filepath.Join(curAbs, seg)
			if curRel == "" {
				curRel = seg
			} else {
				curRel += "/" + seg
			}
			m.baseRules = append(m.baseRules, loadIgnoreRulesFile(filepath.Join(curAbs, ".gitignore"), curRel)...)
		}
	}
	return m
}

// DefaultIgnoredDirs 返回在当前匹配器下仍处于忽略状态的内置产物目录名列表（不含 .git），供 rg 提前剪枝。
func (m *IgnoreMatcher) DefaultIgnoredDirs() []string {
	if m == nil || !m.includeDefaults {
		return nil
	}
	out := make([]string, 0, len(defaultIgnoredDirs))
	for dir := range defaultIgnoredDirs {
		if dir == ".git" {
			continue
		}
		if m.ShouldIgnore(dir, true) {
			out = append(out, dir)
		}
	}
	sort.Strings(out)
	return out
}

// ShouldIgnore 按 Git 逐层祖先求值语义判断相对工作区根目录的路径（正斜杠分隔）是否应被跳过，支持任意层级嵌套 .gitignore。
func (m *IgnoreMatcher) ShouldIgnore(relPath string, isDir bool) bool {
	rel := cleanRelSlash(relPath)
	if rel == "" {
		return false
	}
	segs := strings.Split(rel, "/")
	if m == nil {
		return evalDefaultOnly(segs, isDir)
	}

	var curRel string
	curSegs := make([]string, 0, len(m.rootPrefixSegs)+len(segs))
	curSegs = append(curSegs, m.rootPrefixSegs...)
	curEvalPath := m.rootPrefix

	var extraRules []ignoreRule
	for i, seg := range segs {
		if seg == "" {
			continue
		}
		if i > 0 && m.rootDir != "" {
			parentEvalDir := curEvalPath
			parentAbsDir := filepath.Join(m.rootDir, filepath.FromSlash(curRel))
			if nested := m.loadNestedRules(parentEvalDir, parentAbsDir); len(nested) > 0 {
				extraRules = append(extraRules, nested...)
			}
		}
		if curRel == "" {
			curRel = seg
		} else {
			curRel += "/" + seg
		}
		if curEvalPath == "" {
			curEvalPath = seg
		} else {
			curEvalPath += "/" + seg
		}
		curSegs = append(curSegs, seg)
		curIsDir := i < len(segs)-1 || isDir
		if seg == ".git" && curIsDir {
			return true
		}
		if m.evalPathIgnored(curEvalPath, curSegs, curIsDir, extraRules) {
			return true
		}
	}
	return false
}

// ShouldIgnoreAbs 判断绝对路径是否命中当前匹配器规则；位于根目录之外时返回 false。
func (m *IgnoreMatcher) ShouldIgnoreAbs(absPath string, isDir bool) bool {
	if m == nil || m.rootDir == "" || strings.TrimSpace(absPath) == "" {
		return false
	}
	rel, err := filepath.Rel(m.rootDir, filepath.Clean(absPath))
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	return m.ShouldIgnore(filepath.ToSlash(rel), isDir)
}

func (m *IgnoreMatcher) loadNestedRules(evalDir, absDir string) []ignoreRule {
	m.mu.RLock()
	rules, ok := m.nestedRules[evalDir]
	m.mu.RUnlock()
	if ok {
		return rules
	}
	parsed := loadIgnoreRulesFile(filepath.Join(absDir, ".gitignore"), evalDir)
	m.mu.Lock()
	if len(m.nestedRules) >= maxNestedIgnoreCache {
		m.nestedRules = map[string][]ignoreRule{}
	}
	m.nestedRules[evalDir] = parsed
	m.mu.Unlock()
	return parsed
}

func (m *IgnoreMatcher) evalPathIgnored(evalPath string, evalSegs []string, isDir bool, nestedRules []ignoreRule) bool {
	seg := evalSegs[len(evalSegs)-1]
	ignored := m.includeDefaults && isDefaultIgnoredSegment(seg, isDir)
	for _, r := range m.baseRules {
		if r.matchesExact(evalPath, evalSegs, isDir) {
			ignored = !r.negate
		}
	}
	for _, r := range nestedRules {
		if r.matchesExact(evalPath, evalSegs, isDir) {
			ignored = !r.negate
		}
	}
	return ignored
}

func evalDefaultOnly(segs []string, isDir bool) bool {
	for i, seg := range segs {
		if seg == "" {
			continue
		}
		curIsDir := i < len(segs)-1 || isDir
		if seg == ".git" && curIsDir {
			return true
		}
		if isDefaultIgnoredSegment(seg, curIsDir) {
			return true
		}
	}
	return false
}

// MatchGitIgnorePath 纯 Go 判定 target（文件或目录）是否命中所在 Git 仓库的 .gitignore / .git/info/exclude（含嵌套 .gitignore）。
// 返回 (ignored, inRepo)；若 target 不在任何 Git 仓库内则返回 (false, false)。
func MatchGitIgnorePath(target string) (ignored bool, inRepo bool) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return false, false
	}
	absTarget, err := filepath.Abs(trimmed)
	if err != nil {
		return false, false
	}
	info, err := os.Stat(absTarget)
	if err != nil {
		return false, false
	}
	repoRoot, ok := findGitRepoRoot(absTarget, info.IsDir())
	if !ok {
		return false, false
	}
	rel, err := filepath.Rel(repoRoot, absTarget)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false, true
	}
	m := NewGitIgnoreMatcher(repoRoot)
	return m.ShouldIgnore(filepath.ToSlash(rel), info.IsDir()), true
}

type dirRuleScope struct {
	dirRel string
	count  int
}

// WalkGitSearchFiles 在 Git 仓库目录内以纯 Go filepath.WalkDir 遍历并遵循嵌套 .gitignore / .git/info/exclude；
// 若 root 不在 Git 仓库内返回 (nil, false)；若 root 自身已被祖先 .gitignore 忽略则返回 (nil, true)（与 git ls-files 语义一致）。
func WalkGitSearchFiles(ctx context.Context, root string) ([]string, bool) {
	absRoot, repoRoot, ok := resolveWalkGitRoot(root)
	if !ok {
		return nil, false
	}
	rootRel, err := filepath.Rel(repoRoot, absRoot)
	if err != nil || strings.HasPrefix(rootRel, "..") {
		return nil, false
	}
	rootRelSlash := normalizeRepoRel(rootRel)
	if rootRelSlash != "" {
		repoMatcher := NewGitIgnoreMatcher(repoRoot)
		if repoMatcher.ShouldIgnore(rootRelSlash, true) {
			return nil, true
		}
	}

	rules := append([]ignoreRule(nil), NewGitIgnoreMatcher(absRoot).baseRules...)
	var scopes []dirRuleScope
	var files []string

	_ = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if ctx != nil && ctx.Err() != nil {
			return fs.SkipAll
		}
		if walkErr != nil || p == absRoot {
			return nil
		}
		rel, rerr := filepath.Rel(repoRoot, p)
		if rerr != nil {
			return nil
		}
		relSlash := normalizeRepoRel(rel)
		rules, scopes = popExpiredRuleScopes(rules, scopes, relSlash)
		relSegs := strings.Split(relSlash, "/")
		if d.IsDir() {
			if d.Name() == ".git" || evalRulesSlice(rules, relSlash, relSegs, true) {
				return filepath.SkipDir
			}
			if nested := loadIgnoreRulesFile(filepath.Join(p, ".gitignore"), relSlash); len(nested) > 0 {
				rules = append(rules, nested...)
				scopes = append(scopes, dirRuleScope{dirRel: relSlash, count: len(nested)})
			}
			return nil
		}
		if evalRulesSlice(rules, relSlash, relSegs, false) {
			return nil
		}
		files = append(files, p)
		return nil
	})
	if ctx != nil && ctx.Err() != nil {
		return nil, false
	}
	return files, true
}

func resolveWalkGitRoot(root string) (absRoot, repoRoot string, ok bool) {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		return "", "", false
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", "", false
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", "", false
	}
	repo, found := findGitRepoRoot(abs, true)
	if !found {
		return "", "", false
	}
	return abs, repo, true
}

func popExpiredRuleScopes(rules []ignoreRule, scopes []dirRuleScope, relSlash string) ([]ignoreRule, []dirRuleScope) {
	for len(scopes) > 0 {
		top := scopes[len(scopes)-1]
		if relSlash == top.dirRel || strings.HasPrefix(relSlash, top.dirRel+"/") {
			break
		}
		rules = rules[:len(rules)-top.count]
		scopes = scopes[:len(scopes)-1]
	}
	return rules, scopes
}

func evalRulesSlice(rules []ignoreRule, evalPath string, evalSegs []string, isDir bool) bool {
	ignored := false
	for _, r := range rules {
		if r.matchesExact(evalPath, evalSegs, isDir) {
			ignored = !r.negate
		}
	}
	return ignored
}

func findGitRepoRoot(absPath string, isDir bool) (repoRoot string, ok bool) {
	dir := absPath
	if !isDir {
		dir = filepath.Dir(absPath)
	}
	for {
		dotGit := filepath.Join(dir, ".git")
		if _, err := os.Stat(dotGit); err == nil {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func resolveGitExcludePaths(rootDir string) []string {
	dotGit := filepath.Join(rootDir, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return nil
	}
	if info.IsDir() {
		return []string{filepath.Join(dotGit, "info", "exclude")}
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 16*1024 {
		return nil
	}
	raw, err := readRegularFileBounded(dotGit, 16*1024)
	if err != nil {
		return nil
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	trimmed := strings.TrimSpace(line)
	if len(trimmed) < len("gitdir:") || !strings.EqualFold(trimmed[:len("gitdir:")], "gitdir:") {
		return nil
	}
	gitDir := strings.TrimSpace(trimmed[len("gitdir:"):])
	if gitDir == "" {
		return nil
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(rootDir, gitDir)
	}
	gitDir = filepath.Clean(gitDir)
	out := []string{filepath.Join(gitDir, "info", "exclude")}
	if commonRaw, cerr := readRegularFileBounded(filepath.Join(gitDir, "commondir"), 4*1024); cerr == nil {
		commonRef := strings.TrimSpace(string(commonRaw))
		if commonRef != "" {
			commonDir := commonRef
			if !filepath.IsAbs(commonDir) {
				commonDir = filepath.Join(gitDir, commonRef)
			}
			commonExclude := filepath.Join(filepath.Clean(commonDir), "info", "exclude")
			if commonExclude != out[0] {
				out = append([]string{commonExclude}, out...)
			}
		}
	}
	return out
}

func readRegularFileBounded(filePath string, limit int64) ([]byte, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, os.ErrInvalid
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // 只读规则文件关闭错误无影响
	return io.ReadAll(io.LimitReader(f, limit))
}

func loadIgnoreRulesFile(filePath, baseDir string) []ignoreRule {
	raw, err := readRegularFileBounded(filePath, maxGitignoreFileBytes)
	if err != nil {
		return nil
	}
	lines := strings.Split(string(raw), "\n")
	rules := make([]ignoreRule, 0, len(lines))
	for _, line := range lines {
		if rule, ok := parseIgnoreRule(line, baseDir); ok {
			rules = append(rules, rule)
		}
	}
	return rules
}

func cleanRelSlash(relPath string) string {
	rel := filepath.ToSlash(relPath)
	for strings.HasPrefix(rel, "./") {
		rel = rel[2:]
	}
	rel = strings.Trim(rel, "/")
	if rel == "." {
		return ""
	}
	return rel
}

func normalizeRepoRel(rel string) string {
	s := filepath.ToSlash(rel)
	if s == "." {
		return ""
	}
	return strings.Trim(strings.TrimPrefix(s, "./"), "/")
}
