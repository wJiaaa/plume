// ignore_glob.go 实现 .gitignore 规则行解析、字符类规范化、"**" 段折叠与 O(|pat|·|tgt|) 迭代双指针匹配算法。
package workspace

import (
	"path"
	"strings"
)

type ignoreRule struct {
	baseDir   string // 相对 evalRoot 的 POSIX 目录前缀，根目录规则为 ""
	baseDepth int
	negate    bool
	dirOnly   bool
	anchored  bool
	hasSlash  bool
	pattern   string
	patSegs   []string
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

// normalizeCharClass 将 gitignore 否定字符集 [!...] 转换为 Go path.Match 语法 [^...]。
func normalizeCharClass(pat string) string {
	if !strings.Contains(pat, "[!") {
		return pat
	}
	var b strings.Builder
	b.Grow(len(pat))
	for i := 0; i < len(pat); i++ {
		if pat[i] == '\\' && i+1 < len(pat) {
			b.WriteByte(pat[i])
			b.WriteByte(pat[i+1])
			i++
			continue
		}
		if pat[i] == '[' && i+1 < len(pat) && pat[i+1] == '!' {
			b.WriteString("[^")
			i++
			continue
		}
		b.WriteByte(pat[i])
	}
	return b.String()
}

func parseIgnoreRule(line, baseDir string) (ignoreRule, bool) {
	s := strings.TrimSuffix(line, "\r")
	if strings.TrimSpace(s) == "" || strings.HasPrefix(s, "#") {
		return ignoreRule{}, false
	}
	s = trimUnescapedTrailingSpace(s)
	if s == "" {
		return ignoreRule{}, false
	}
	r := ignoreRule{baseDir: baseDir}
	if baseDir != "" {
		r.baseDepth = strings.Count(baseDir, "/") + 1
	}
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
	s = normalizeCharClass(s)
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

func isDefaultIgnoredSegment(seg string, isDir bool) bool {
	if isDir {
		return defaultIgnoredDirs[seg]
	}
	return defaultIgnoredFiles[seg]
}

func (r ignoreRule) matchesExact(evalPath string, evalSegs []string, isDir bool) bool {
	if r.baseDir != "" {
		if len(evalSegs) <= r.baseDepth || !strings.HasPrefix(evalPath, r.baseDir+"/") {
			return false
		}
		evalPath = evalPath[len(r.baseDir)+1:]
		evalSegs = evalSegs[r.baseDepth:]
	}
	if r.dirOnly && !isDir {
		return false
	}
	if r.anchored || r.hasSlash {
		return matchGlobSegments(r.patSegs, evalSegs)
	}
	return matchGlobSegment(r.pattern, path.Base(evalPath))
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
