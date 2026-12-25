// exec.go 封装 Worktree 领域引擎的安全 git 命令执行、Git 版本探测（2.38+）与分支/目录命名工具。
package worktree

import (
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/platform"
)

const (
	defaultCmdTimeout   = 20 * time.Second
	defaultFetchTimeout = 20 * time.Second
)

var (
	gitVersionRe = regexp.MustCompile(`(\d+)\.(\d+)(?:\.(\d+))?`)
	safeSlugRe   = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
)

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	return gitutil.RunWorktreeSafe(ctx, dir, defaultCmdTimeout, args...)
}

func runGitWithOutput(ctx context.Context, dir string, args ...string) (string, error) {
	return gitutil.RunWorktreeSafeWithOutput(ctx, dir, defaultCmdTimeout, args...)
}

func runGitTimeout(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	return gitutil.RunWorktreeSafe(ctx, dir, timeout, args...)
}

func runGitFetch(ctx context.Context, dir string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = defaultFetchTimeout
	}
	return gitutil.RunWorktreeFetchSafe(ctx, dir, timeout)
}

// ParseGitVersion 解析 `git --version` 输出中的主/次/修订版本号。
func ParseGitVersion(raw string) (major, minor, patch int, ok bool) {
	m := gitVersionRe.FindStringSubmatch(strings.TrimSpace(raw))
	if len(m) < 3 {
		return 0, 0, 0, false
	}
	maj, err1 := strconv.Atoi(m[1])
	minV, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return 0, 0, 0, false
	}
	var pat int
	if len(m) >= 4 && m[3] != "" {
		pat, _ = strconv.Atoi(m[3])
	}
	return maj, minV, pat, true
}

// SupportsMergeTreeVersion 判断给定主次版本是否满足 Git 2.38+（支持 `merge-tree --write-tree`）。
func SupportsMergeTreeVersion(major, minor int) bool {
	return major > 2 || (major == 2 && minor >= 38)
}

func buildGitVersionCommand(runCtx context.Context) *exec.Cmd {
	cmd := exec.CommandContext(runCtx, "git", "--version")
	platform.ConfigureProcessGroup(cmd)
	return cmd
}

func detectGitVersion(ctx context.Context, override string) (major, minor, patch int, raw string, ok bool) {
	if strings.TrimSpace(override) != "" {
		maj, minV, pat, parsed := ParseGitVersion(override)
		return maj, minV, pat, strings.TrimSpace(override), parsed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := buildGitVersionCommand(runCtx).CombinedOutput()
	raw = strings.TrimSpace(string(out))
	if err != nil {
		return 0, 0, 0, raw, false
	}
	maj, minV, pat, parsed := ParseGitVersion(raw)
	return maj, minV, pat, raw, parsed
}

// ShortSessionID 提取会话 ID 的安全 8 字符短标识，用于分支名与目录后缀。
func ShortSessionID(sessionID string) string {
	cleaned := safeSlugRe.ReplaceAllString(strings.TrimSpace(sessionID), "")
	cleaned = strings.Trim(cleaned, ".-_")
	if cleaned == "" {
		return "session"
	}
	if len(cleaned) > 8 {
		return cleaned[:8]
	}
	return cleaned
}

// SessionBranchName 返回会话专属分支名 `plume/session-<sessionID[:8]>`。
func SessionBranchName(sessionID string) string {
	return BranchPrefix + ShortSessionID(sessionID)
}

// IsManagedBranch 判断分支名是否属于 Plume 自动管理的会话工作树分支。
func IsManagedBranch(branch string) bool {
	return strings.HasPrefix(strings.TrimSpace(branch), BranchPrefix)
}

// WorktreeDirName 生成规范工作树目录名 `<repoBase>-<sessionID[:8]>`。
func WorktreeDirName(repoRoot, sessionID string) string {
	base := filepath.Base(filepath.Clean(strings.TrimSpace(repoRoot)))
	base = safeSlugRe.ReplaceAllString(base, "-")
	base = strings.Trim(base, ".-_")
	if base == "" {
		base = "repo"
	}
	return base + "-" + ShortSessionID(sessionID)
}

func canonicalPath(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != "" {
		return filepath.Clean(resolved)
	}
	if abs, err := filepath.Abs(clean); err == nil {
		return filepath.Clean(abs)
	}
	return clean
}

func samePath(a, b string) bool {
	ca, cb := canonicalPath(a), canonicalPath(b)
	if ca == "" || cb == "" {
		return false
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
