// ignore.go 提供统一的工作区路径忽略匹配器（内置常见 VCS/构建产物目录 + 解析 .gitignore 与 .git/info/exclude），
// 供文件面板监听前置过滤与文件名搜索共用，避免各处散落不一致的硬编码排除列表。
package workspace

import (
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const maxGitignoreFileBytes = 512 * 1024

var defaultIgnoredDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
	"target":       true,
	"dist":         true,
	"build":        true,
	".next":        true,
	".nuxt":        true,
	".turbo":       true,
	".cache":       true,
	"vendor":       true,
}

var defaultIgnoredFiles = map[string]bool{
	".DS_Store": true,
	"Thumbs.db": true,
}

type ignoreRule struct {
	negate   bool
	dirOnly  bool
	anchored bool
	hasSlash bool
	pattern  string
	patSegs  []string
}

// IgnoreMatcher 封装单个工作区根目录的路径忽略规则（默认噪声目录 + 根目录 .gitignore 与 .git/info/exclude）。
// 实例构造后为只读不可变，可安全在文件监听与后台搜索协程中并发调用。
type IgnoreMatcher struct {
	rules []ignoreRule
}

// NewIgnoreMatcher 为 rootDir 加载默认忽略集合及根级 .gitignore / .git/info/exclude（兼容 Git worktree）规则。
func NewIgnoreMatcher(rootDir string) *IgnoreMatcher {
	m := &IgnoreMatcher{}
	cleanRoot := strings.TrimSpace(rootDir)
	if cleanRoot == "" {
		return m
	}
	for _, excludePath := range resolveGitExcludePaths(cleanRoot) {
		m.loadIgnoreFile(excludePath)
	}
	m.loadIgnoreFile(filepath.Join(cleanRoot, ".gitignore"))
	return m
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
	gitDirRef, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
	if !ok {
		return nil
	}
	gitDir := strings.TrimSpace(gitDirRef)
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

func (m *IgnoreMatcher) loadIgnoreFile(filePath string) {
	raw, err := readRegularFileBounded(filePath, maxGitignoreFileBytes)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if rule, ok := parseIgnoreRule(line); ok {
			m.rules = append(m.rules, rule)
		}
	}
}

func trimUnescapedTrailingSpace(s string) string {
	end := len(s)
	for end > 0 && (s[end-1] == ' ' || s[end-1] == '\t') {
		bs := 0
		for j := end - 2; j >= 0 && s[j] == '\\'; j-- {
			bs++
		}
		if bs%2 == 1 {
			// 保留被单个反斜杠转义的尾随空白，并剥除该转义反斜杠。
			return s[:end-2] + s[end-1:end]
		}
		end--
	}
	return s[:end]
}

func parseIgnoreRule(line string) (ignoreRule, bool) {
	s := strings.TrimSuffix(line, "\r")
	if strings.TrimSpace(s) == "" || strings.HasPrefix(s, "#") {
		return ignoreRule{}, false
	}
	s = trimUnescapedTrailingSpace(s)
	if s == "" {
		return ignoreRule{}, false
	}
	var r ignoreRule
	if strings.HasPrefix(s, "!") {
		r.negate = true
		s = s[1:]
	}
	if strings.HasPrefix(s, `\#`) || strings.HasPrefix(s, `\!`) {
		s = s[1:]
	}
	if strings.HasSuffix(s, "/") {
		r.dirOnly = true
		s = strings.TrimRight(s, "/")
	}
	if strings.HasPrefix(s, "/") {
		r.anchored = true
		s = strings.TrimLeft(s, "/")
	}
	if s == "" {
		return ignoreRule{}, false
	}
	r.hasSlash = strings.ContainsRune(s, '/')
	r.pattern = s
	if r.anchored || r.hasSlash {
		r.patSegs = normalizeGlobSegments(strings.Split(s, "/"))
	}
	return r, true
}

// normalizeGlobSegments 折叠连续 "**" 防止回溯爆炸，并将尾部 "a/**" 规范化为 ["a","**","*"]，
// 使 "a/**" 严格匹配 a 内部条目而不误匹配目录 a 本身（对齐 Git 规范）。
func normalizeGlobSegments(raw []string) []string {
	out := make([]string, 0, len(raw)+1)
	for _, seg := range raw {
		if seg == "**" && len(out) > 0 && out[len(out)-1] == "**" {
			continue
		}
		out = append(out, seg)
	}
	if len(out) > 0 && out[len(out)-1] == "**" {
		out = append(out, "*")
	}
	return out
}

// ShouldIgnore 按 Git 逐层祖先求值语义判断相对工作区根目录的路径（正斜杠分隔）是否应被跳过。
func (m *IgnoreMatcher) ShouldIgnore(relPath string, isDir bool) bool {
	rel := filepath.ToSlash(relPath)
	for strings.HasPrefix(rel, "./") {
		rel = rel[2:]
	}
	rel = strings.Trim(rel, "/")
	if rel == "" || rel == "." {
		return false
	}
	segs := strings.Split(rel, "/")
	var curPath string
	for i, seg := range segs {
		if seg == "" {
			continue
		}
		if curPath == "" {
			curPath = seg
		} else {
			curPath += "/" + seg
		}
		curIsDir := i < len(segs)-1 || isDir
		if seg == ".git" && curIsDir {
			return true
		}
		if m.evalPathIgnored(curPath, segs[:i+1], curIsDir) {
			return true
		}
	}
	return false
}

func (m *IgnoreMatcher) evalPathIgnored(curPath string, curSegs []string, isDir bool) bool {
	seg := curSegs[len(curSegs)-1]
	ignored := isDefaultIgnoredSegment(seg, isDir)
	if m == nil || len(m.rules) == 0 {
		return ignored
	}
	for _, r := range m.rules {
		if r.matchesExact(curPath, curSegs, isDir) {
			ignored = !r.negate
		}
	}
	return ignored
}

func isDefaultIgnoredSegment(seg string, isDir bool) bool {
	if isDir {
		return defaultIgnoredDirs[seg]
	}
	return defaultIgnoredFiles[seg]
}

func (r ignoreRule) matchesExact(rel string, relSegs []string, isDir bool) bool {
	if r.dirOnly && !isDir {
		return false
	}
	if r.anchored || r.hasSlash {
		return matchGlobSegments(r.patSegs, relSegs)
	}
	return matchGlobSegment(r.pattern, path.Base(rel))
}

func matchGlobSegment(pattern, name string) bool {
	ok, err := path.Match(pattern, name)
	return err == nil && ok
}

// matchGlobSegments 使用迭代双指针算法匹配含 "**" 的路径段序列，最坏时间复杂度 O(|pat|·|tgt|)，杜绝指数回溯。
func matchGlobSegments(pat, tgt []string) bool {
	pi, ti := 0, 0
	starP, starT := -1, -1
	for ti < len(tgt) {
		if pi < len(pat) && pat[pi] == "**" {
			starP = pi
			starT = ti
			pi++
			continue
		}
		if pi < len(pat) && matchGlobSegment(pat[pi], tgt[ti]) {
			pi++
			ti++
			continue
		}
		if starP >= 0 {
			starT++
			ti = starT
			pi = starP + 1
			continue
		}
		return false
	}
	for pi < len(pat) && pat[pi] == "**" {
		pi++
	}
	return pi == len(pat)
}
