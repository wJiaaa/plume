// git.go 定义 Git 仓库状态模型并实现子进程调用、状态解析与变更行数统计。
package gitutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"plume/internal/locales"
)

const (
	gitTimeout       = 10 * time.Second
	maxStatFiles     = 500
	maxStatFileBytes = 1 << 20 // 单文件行数统计上限 1 MiB（对齐旧 Plume MAX_BLOB_BYTES）
)

// FileChange 表示 git status --porcelain 里的一条改动文件。
type FileChange struct {
	Path      string
	Index     byte // 暂存区状态（'M','A','D','R','?' 或 ' '）
	WorkTree  byte // 工作区状态
	Staged    bool
	Unstaged  bool
	Untracked bool
}

// Status 汇总一个目录的 Git 仓库状态。
type Status struct {
	IsRepo   bool
	Root     string
	Branch   string
	Changes  []FileChange
	Added    int    // 工作区未提交新增总行数（已暂存 + 未暂存 + 未跟踪文本文件）
	Removed  int    // 工作区未提交删除总行数
	Upstream string // 上游追踪分支（如 origin/mygo），无上游为空
	Ahead    int    // 领先上游提交数
	Behind   int    // 落后上游提交数
}

// BranchList 汇总本地和仅存在于远端的分支列表。
type BranchList struct {
	Current string
	Local   []string
	Remote  []string
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	return runGitLimited(ctx, dir, 0, args...)
}

// runGitLimited 执行 git 子命令；maxStdout > 0 时限制标准输出上限防止超大文件或异常 diff 撑爆内存。
func runGitLimited(ctx context.Context, dir string, maxStdout int64, args ...string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New(locales.GitErrEmptyDir())
	}
	runCtx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	fullArgs := append([]string{"-c", "core.quotepath=false", "-c", "gc.auto=0"}, args...)
	cmd := exec.CommandContext(runCtx, "git", fullArgs...)
	cmd.Dir = dir
	// 固定英文 locale，确保 status --branch 等头信息解析不受系统中文环境影响。
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "LANG=C")
	var out bytes.Buffer
	var stderr bytes.Buffer
	if maxStdout > 0 {
		cmd.Stdout = &limitedBuffer{buf: &out, limit: maxStdout}
	} else {
		cmd.Stdout = &out
	}
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s", msg)
	}
	if maxStdout > 0 && int64(out.Len()) > maxStdout {
		return "", fmt.Errorf("file diff exceeds %d MiB limit", maxStdout/(1<<20))
	}
	return out.String(), nil
}

type limitedBuffer struct {
	buf   *bytes.Buffer
	limit int64
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if remain := l.limit + 1 - int64(l.buf.Len()); remain > 0 {
		n := min(int64(len(p)), remain)
		l.buf.Write(p[:n])
	}
	return len(p), nil
}

// Inspect 读取 dir 所属 Git 仓库的根路径、当前分支、改动文件列表、未提交增删行数与上游距离。
func Inspect(ctx context.Context, dir string) (Status, error) {
	rootOut, err := runGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return Status{IsRepo: false}, nil
	}
	root := strings.TrimSpace(rootOut)
	porcelain, err := runGit(ctx, root, "status", "--porcelain=v1", "-uall", "-z", "--branch", "--ignore-submodules=dirty")
	if err != nil {
		branch := currentBranch(ctx, root)
		return Status{IsRepo: true, Root: root, Branch: branch}, err
	}

	header, changes := parseStatusZ(porcelain)
	branch, hasHead := parseStatusBranch(header)
	if branch == "" {
		branch = currentBranch(ctx, root)
	}

	st := Status{
		IsRepo:  true,
		Root:    root,
		Branch:  branch,
		Changes: changes,
	}

	if len(changes) > 0 {
		st.Added, st.Removed = workspaceDiffStats(ctx, root, changes, hasHead)
	}
	if hasHead {
		st.Upstream, st.Ahead, st.Behind = upstreamDistance(ctx, root)
	}
	return st, nil
}

func currentBranch(ctx context.Context, root string) string {
	branch, err := runGit(ctx, root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "HEAD"
	}
	branch = strings.TrimSpace(branch)
	if branch == "HEAD" {
		if sha, err := runGit(ctx, root, "rev-parse", "--short", "HEAD"); err == nil {
			branch = "@" + strings.TrimSpace(sha)
		}
	}
	return branch
}

func parseStatusZ(out string) (header string, changes []FileChange) {
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		field := fields[i]
		if field == "" {
			continue
		}
		if i == 0 && strings.HasPrefix(field, "## ") {
			header = field[3:]
			continue
		}
		if len(field) < 4 {
			continue
		}
		x, y := field[0], field[1]
		path := field[3:]
		// 重命名/复制在 -z 格式里紧跟一个旧路径字段，需跳过以免误记为独立文件。
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			i++
		}
		if path == "" {
			continue
		}
		changes = append(changes, FileChange{
			Path:      path,
			Index:     x,
			WorkTree:  y,
			Untracked: x == '?' && y == '?',
			Staged:    x != ' ' && x != '?',
			Unstaged:  (y != ' ' && y != '?') || (x == '?' && y == '?'),
		})
	}
	return header, changes
}

func parseStatusBranch(header string) (branch string, born bool) {
	for _, prefix := range []string{"No commits yet on ", "Initial commit on "} {
		if strings.HasPrefix(header, prefix) {
			return strings.TrimSpace(header[len(prefix):]), false
		}
	}
	if header == "" || strings.HasPrefix(header, "HEAD (no branch)") {
		return "", true
	}
	if idx := strings.Index(header, "..."); idx >= 0 {
		header = header[:idx]
	} else if idx := strings.IndexByte(header, ' '); idx >= 0 {
		header = header[:idx]
	}
	return strings.TrimSpace(header), true
}

type numstatEntry struct {
	added   int
	removed int
}

func parseNumstatZ(out string) map[string]numstatEntry {
	res := map[string]numstatEntry{}
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		field := fields[i]
		if field == "" {
			continue
		}
		tab1 := strings.IndexByte(field, '\t')
		if tab1 < 0 {
			continue
		}
		tab2 := strings.IndexByte(field[tab1+1:], '\t')
		if tab2 < 0 {
			continue
		}
		tab2 += tab1 + 1
		addedRaw := field[:tab1]
		removedRaw := field[tab1+1 : tab2]
		path := field[tab2+1:]
		if path == "" {
			if i+2 < len(fields) {
				path = fields[i+2]
				i += 2
			} else {
				break
			}
		}
		if path == "" {
			continue
		}
		var entry numstatEntry
		if addedRaw != "-" {
			entry.added, _ = strconv.Atoi(addedRaw)
		}
		if removedRaw != "-" {
			entry.removed, _ = strconv.Atoi(removedRaw)
		}
		res[path] = entry
	}
	return res
}

func workspaceDiffStats(ctx context.Context, root string, changes []FileChange, hasHead bool) (added, removed int) {
	var tracked map[string]numstatEntry
	if hasHead {
		if out, err := runGit(ctx, root, "diff", "--numstat", "-z", "--ignore-submodules=dirty", "HEAD", "--"); err == nil {
			tracked = parseNumstatZ(out)
		}
	}
	limit := min(len(changes), maxStatFiles)
	for i := range limit {
		ch := changes[i]
		if known, ok := tracked[ch.Path]; ok {
			added += known.added
			removed += known.removed
			continue
		}
		if ch.Untracked || !hasHead {
			added += countNewFileLines(filepath.Join(root, filepath.FromSlash(ch.Path)))
		}
	}
	return added, removed
}

func countNewFileLines(path string) int {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 || fi.Size() > maxStatFileBytes {
		return 0
	}
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxStatFileBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxStatFileBytes {
		return 0
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return 0
	}
	if raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	if len(raw) == 0 {
		return 1
	}
	return bytes.Count(raw, []byte{'\n'}) + 1
}

func upstreamDistance(ctx context.Context, root string) (upstream string, ahead, behind int) {
	up, err := runGit(ctx, root, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}")
	if err != nil {
		return "", 0, 0
	}
	up = strings.TrimSpace(up)
	if up == "" {
		return "", 0, 0
	}
	counts, err := runGit(ctx, root, "rev-list", "--left-right", "--count", "HEAD...@{upstream}")
	if err != nil {
		return "", 0, 0
	}
	parts := strings.Fields(counts)
	if len(parts) != 2 {
		return "", 0, 0
	}
	a, err1 := strconv.Atoi(parts[0])
	b, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return "", 0, 0
	}
	return up, a, b
}
