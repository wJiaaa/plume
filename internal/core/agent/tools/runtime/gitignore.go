// gitignore.go 实现纯 Go 的 Git 仓库探测、.gitignore / .git/info/exclude 规则解析与剪枝遍历，
// 替代 grep/glob 每次调用派生 git check-ignore / git ls-files 外部进程，避免 Windows 4 核子进程风暴。
package runtime

import (
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

type gitIgnoreRule struct {
	baseDir  string // 相对 repoRoot 的 POSIX 目录前缀，根目录规则为 ""
	negated  bool
	dirOnly  bool
	anchored bool
	re       *regexp.Regexp
}

type dirRuleScope struct {
	dirRel string
	count  int
}

// MatchGitIgnorePath 纯 Go 判定 target（文件或目录）是否命中所在 Git 仓库的 .gitignore / .git/info/exclude 规则。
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
	repoRoot, gitDir, ok := findGitRepoRoot(absTarget, info.IsDir())
	if !ok {
		return false, false
	}
	rel, err := filepath.Rel(repoRoot, absTarget)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false, true
	}
	relSlash := filepath.ToSlash(rel)
	rules := loadAncestorIgnoreRules(repoRoot, gitDir, filepath.Dir(absTarget))
	return isPathOrAncestorIgnored(rules, relSlash, info.IsDir()), true
}

// WalkGitSearchFiles 在 Git 仓库目录内以纯 Go filepath.WalkDir 遍历并遵循 .gitignore / .git/info/exclude；
// 若 root 不在 Git 仓库内返回 (nil, false)；若 root 自身已被祖先 .gitignore 忽略则返回 (nil, true)（与 git ls-files 语义一致）。
func WalkGitSearchFiles(ctx context.Context, root string) ([]string, bool) {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		return nil, false
	}
	absRoot, err := filepath.Abs(trimmed)
	if err != nil {
		return nil, false
	}
	info, err := os.Stat(absRoot)
	if err != nil || !info.IsDir() {
		return nil, false
	}
	repoRoot, gitDir, ok := findGitRepoRoot(absRoot, true)
	if !ok {
		return nil, false
	}

	rootRel, err := filepath.Rel(repoRoot, absRoot)
	if err != nil || strings.HasPrefix(rootRel, "..") {
		return nil, false
	}
	rootRelSlash := normalizeRepoRel(rootRel)

	// 先检查 root 自身是否被父级 .gitignore 忽略（不加载 root 内部的 .gitignore）。
	if rootRelSlash != "" {
		parentRules := loadAncestorIgnoreRules(repoRoot, gitDir, filepath.Dir(absRoot))
		if isPathOrAncestorIgnored(parentRules, rootRelSlash, true) {
			return nil, true
		}
	}

	rules := loadAncestorIgnoreRules(repoRoot, gitDir, absRoot)
	var scopes []dirRuleScope
	var files []string

	_ = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if ctx != nil && ctx.Err() != nil {
			return fs.SkipAll
		}
		if walkErr != nil {
			return nil
		}
		if p == absRoot {
			return nil
		}
		rel, rerr := filepath.Rel(repoRoot, p)
		if rerr != nil {
			return nil
		}
		relSlash := normalizeRepoRel(rel)
		for len(scopes) > 0 {
			top := scopes[len(scopes)-1]
			if relSlash == top.dirRel || strings.HasPrefix(relSlash, top.dirRel+"/") {
				break
			}
			rules = rules[:len(rules)-top.count]
			scopes = scopes[:len(scopes)-1]
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			if matchIgnoreRules(rules, relSlash, true) {
				return filepath.SkipDir
			}
			if nested := loadIgnoreFile(filepath.Join(p, ".gitignore"), relSlash); len(nested) > 0 {
				rules = append(rules, nested...)
				scopes = append(scopes, dirRuleScope{dirRel: relSlash, count: len(nested)})
			}
			return nil
		}
		if matchIgnoreRules(rules, relSlash, false) {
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

func normalizeRepoRel(rel string) string {
	s := filepath.ToSlash(rel)
	if s == "." {
		return ""
	}
	return strings.TrimPrefix(s, "./")
}

func findGitRepoRoot(absPath string, isDir bool) (repoRoot string, gitDir string, ok bool) {
	dir := absPath
	if !isDir {
		dir = filepath.Dir(absPath)
	}
	for {
		dotGit := filepath.Join(dir, ".git")
		st, err := os.Stat(dotGit)
		if err == nil {
			if st.IsDir() {
				return dir, dotGit, true
			}
			if resolved := parseGitDirFile(dir, dotGit); resolved != "" {
				return dir, resolved, true
			}
			return dir, "", true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", "", false
		}
		dir = parent
	}
}

func parseGitDirFile(repoRoot, dotGitFile string) string {
	raw, err := os.ReadFile(dotGitFile)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(raw))
	const prefix = "gitdir:"
	if !strings.HasPrefix(strings.ToLower(line), prefix) {
		return ""
	}
	target := strings.TrimSpace(line[len(prefix):])
	if target == "" {
		return ""
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(repoRoot, target)
	}
	return filepath.Clean(target)
}

func loadAncestorIgnoreRules(repoRoot, gitDir, targetDir string) []gitIgnoreRule {
	var rules []gitIgnoreRule
	if gitDir != "" {
		rules = append(rules, loadIgnoreFile(filepath.Join(gitDir, "info", "exclude"), "")...)
	}
	rel, err := filepath.Rel(repoRoot, targetDir)
	if err != nil || strings.HasPrefix(rel, "..") {
		rules = append(rules, loadIgnoreFile(filepath.Join(repoRoot, ".gitignore"), "")...)
		return rules
	}
	relSlash := normalizeRepoRel(rel)
	rules = append(rules, loadIgnoreFile(filepath.Join(repoRoot, ".gitignore"), "")...)
	if relSlash == "" {
		return rules
	}
	cur := repoRoot
	prefix := ""
	for _, seg := range strings.Split(relSlash, "/") {
		if seg == "" {
			continue
		}
		cur = filepath.Join(cur, seg)
		if prefix == "" {
			prefix = seg
		} else {
			prefix += "/" + seg
		}
		rules = append(rules, loadIgnoreFile(filepath.Join(cur, ".gitignore"), prefix)...)
	}
	return rules
}

func loadIgnoreFile(filePath, baseDir string) []gitIgnoreRule {
	raw, err := os.ReadFile(filePath)
	if err != nil || len(raw) == 0 {
		return nil
	}
	lines := strings.Split(string(raw), "\n")
	rules := make([]gitIgnoreRule, 0, len(lines))
	for _, line := range lines {
		if r, ok := parseGitIgnoreLine(line, baseDir); ok {
			rules = append(rules, r)
		}
	}
	return rules
}

func parseGitIgnoreLine(raw, baseDir string) (gitIgnoreRule, bool) {
	line := strings.TrimSuffix(raw, "\r")
	line = trimUnescapedTrailingSpaces(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return gitIgnoreRule{}, false
	}
	rule := gitIgnoreRule{baseDir: baseDir}
	if strings.HasPrefix(line, "!") {
		rule.negated = true
		line = line[1:]
	}
	if strings.HasPrefix(line, `\#`) || strings.HasPrefix(line, `\!`) {
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		rule.dirOnly = true
		line = strings.TrimRight(line, "/")
	}
	if line == "" {
		return gitIgnoreRule{}, false
	}
	if strings.HasPrefix(line, "/") {
		rule.anchored = true
		line = strings.TrimLeft(line, "/")
	} else if strings.Contains(line, "/") {
		rule.anchored = true
	}
	if line == "" {
		return gitIgnoreRule{}, false
	}
	re, err := compileGitIgnorePattern(line)
	if err != nil {
		return gitIgnoreRule{}, false
	}
	rule.re = re
	return rule, true
}

func trimUnescapedTrailingSpaces(s string) string {
	end := len(s)
	for end > 0 && s[end-1] == ' ' {
		// 统计紧邻该空格之前的反斜杠数：奇数个表示该空格被转义，须保留。
		bs := 0
		for i := end - 2; i >= 0 && s[i] == '\\'; i-- {
			bs++
		}
		if bs%2 == 1 {
			break
		}
		end--
	}
	return s[:end]
}

func compileGitIgnorePattern(pat string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pat); i++ {
		switch pat[i] {
		case '\\':
			if i+1 < len(pat) {
				i++
				b.WriteString(regexp.QuoteMeta(pat[i : i+1]))
			}
		case '*':
			if i+1 < len(pat) && pat[i+1] == '*' {
				if i+2 < len(pat) && pat[i+2] == '/' {
					b.WriteString("(?:.*/)?")
					i += 2
				} else {
					b.WriteString(".*")
					i++
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '[':
			end := strings.IndexByte(pat[i+1:], ']')
			if end > 0 {
				cls := pat[i+1 : i+1+end]
				if strings.HasPrefix(cls, "!") {
					cls = "^" + cls[1:]
				}
				b.WriteString("[" + cls + "]")
				i += end + 1
			} else {
				b.WriteString(regexp.QuoteMeta("["))
			}
		default:
			b.WriteString(regexp.QuoteMeta(pat[i : i+1]))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

func isPathOrAncestorIgnored(rules []gitIgnoreRule, relSlash string, isDir bool) bool {
	parts := strings.Split(relSlash, "/")
	prefix := ""
	for i := 0; i < len(parts)-1; i++ {
		if prefix == "" {
			prefix = parts[i]
		} else {
			prefix += "/" + parts[i]
		}
		if matchIgnoreRules(rules, prefix, true) {
			return true
		}
	}
	return matchIgnoreRules(rules, relSlash, isDir)
}

func matchIgnoreRules(rules []gitIgnoreRule, relToRepo string, isDir bool) bool {
	ignored := false
	for _, r := range rules {
		subRel := relToRepo
		if r.baseDir != "" {
			prefix := r.baseDir + "/"
			if !strings.HasPrefix(relToRepo, prefix) {
				continue
			}
			subRel = relToRepo[len(prefix):]
		}
		if r.dirOnly && !isDir {
			continue
		}
		target := subRel
		if !r.anchored {
			target = path.Base(subRel)
		}
		if r.re.MatchString(target) {
			ignored = !r.negated
		}
	}
	return ignored
}
