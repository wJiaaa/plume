// git.go 定义 Git 仓库状态模型并实现子进程调用、状态解析与变更行数统计。
package gitutil

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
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
	IsRepo    bool
	Root      string
	Branch    string
	Changes   []FileChange
	Added     int    // 工作区未提交新增总行数（已暂存 + 未暂存 + 未跟踪文本文件）
	Removed   int    // 工作区未提交删除总行数
	Upstream  string // 上游追踪分支（如 origin/mygo），无上游为空
	Ahead     int    // 领先上游提交数
	Behind    int    // 落后上游提交数
	ErrReason string // 存在 .git 但 git 不可读/受损时保留原因，便于向用户说明
}

// BranchList 汇总本地和仅存在于远端的分支列表。
type BranchList struct {
	Current string
	Local   []string
	Remote  []string
}

// Inspect 读取 dir 所属 Git 仓库的根路径、当前分支、改动文件列表、未提交增删行数与上游距离。
func Inspect(ctx context.Context, dir string) (Status, error) {
	rootOut, err := runGitSafe(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		if reason := unreadableRepoReason(dir, err); reason != "" {
			return Status{IsRepo: false, ErrReason: reason}, nil
		}
		return Status{IsRepo: false}, nil
	}
	root := strings.TrimSpace(rootOut)
	porcelain, err := runGitSafe(ctx, root, "status", "--porcelain=v1", "-uall", "-z", "--branch", "--ignore-submodules=dirty")
	if err != nil {
		branch := currentBranch(ctx, root)
		return Status{IsRepo: true, Root: root, Branch: branch, ErrReason: err.Error()}, err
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

func unreadableRepoReason(dir string, err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "not a git repository") {
		return ""
	}
	if strings.Contains(lower, "dubious ownership") || strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "bad config") || strings.Contains(lower, "not a git") ||
		len(findNearestGitConfigs(dir)) > 0 {
		return msg
	}
	return ""
}

// DiscoverSubRepos 在非 Git 根目录下探测最多 2 层深度的嵌套子仓库（上限 12 个），忽略依赖与构建目录。
func DiscoverSubRepos(dir string) []string {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	skip := map[string]bool{
		".git": true, "node_modules": true, "vendor": true, "dist": true,
		"build": true, ".next": true, "target": true, ".venv": true,
	}
	var repos []string
	var walk func(cur string, depth int)
	walk = func(cur string, depth int) {
		if depth > 2 || len(repos) >= 12 {
			return
		}
		entries, err := os.ReadDir(cur)
		if err != nil {
			return
		}
		for _, e := range entries {
			if len(repos) >= 12 {
				return
			}
			name := e.Name()
			if !e.IsDir() || skip[name] || (strings.HasPrefix(name, ".") && name != ".git") {
				continue
			}
			sub := filepath.Join(cur, name)
			if _, err := os.Lstat(filepath.Join(sub, ".git")); err == nil {
				repos = append(repos, sub)
				continue
			}
			walk(sub, depth+1)
		}
	}
	walk(dir, 1)
	return repos
}

func currentBranch(ctx context.Context, root string) string {
	branch, err := runGitSafe(ctx, root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "HEAD"
	}
	branch = strings.TrimSpace(branch)
	if branch == "HEAD" {
		if sha, err := runGitSafe(ctx, root, "rev-parse", "--short", "HEAD"); err == nil {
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
		if out, err := runGitSafe(ctx, root, "diff", "--no-ext-diff", "--no-textconv", "--numstat", "-z", "--ignore-submodules=dirty", "HEAD", "--"); err == nil {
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
	up, err := runGitSafe(ctx, root, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}")
	if err != nil {
		return "", 0, 0
	}
	up = strings.TrimSpace(up)
	if up == "" {
		return "", 0, 0
	}
	counts, err := runGitSafe(ctx, root, "rev-list", "--left-right", "--count", "HEAD...@{upstream}")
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

// ListTrackedFiles 使用安全只读 git 配置返回仓内全部受追踪文件（POSIX 斜杠相对路径，NUL 分隔零转义误差）。
func ListTrackedFiles(ctx context.Context, dir string) ([]string, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, nil
	}
	out, err := runGitSafe(ctx, dir, "ls-files", "-z")
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	parts := strings.Split(out, "\x00")
	files := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			files = append(files, p)
		}
	}
	return files, nil
}
