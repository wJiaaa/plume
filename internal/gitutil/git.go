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
	Path            string
	OldPath         string // 重命名/复制时的源路径
	Index           byte   // 暂存区状态（'M','A','D','R','?' 或 ' '）
	WorkTree        byte   // 工作区状态
	Staged          bool
	Unstaged        bool
	Untracked       bool
	StagedAdded     int
	StagedRemoved   int
	UnstagedAdded   int
	UnstagedRemoved int
}

// Status 汇总一个目录的 Git 仓库状态。
type Status struct {
	IsRepo          bool
	Root            string
	Branch          string
	Changes         []FileChange
	Added           int         // 工作区未提交新增总行数（已暂存 + 未暂存 + 未跟踪文本文件）
	Removed         int         // 工作区未提交删除总行数
	Upstream        string      // 上游追踪分支（如 origin/mygo），无上游为空
	Ahead           int         // 领先上游提交数
	Behind          int         // 落后上游提交数
	RemoteState     RemoteState // 与远端跟踪分支的关系分类
	Remote          string      // 默认推送远端名
	Operation       string      // 进行中的变基/合并/拣选/回滚/二分操作
	Head            string      // 游离 HEAD 时的短哈希
	Unpushed        *int        // 未推送提交数；无远端基准时为 nil
	HasHead         bool        // 是否已有首次提交
	IsDefaultBranch bool        // 当前分支是否为默认分支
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
	// 固定英文 locale 并剥离外部 GIT_DIR 等仓库绑定变量，确保 status 解析与目标目录隔离。
	cmd.Env = append(CleanEnv(os.Environ()), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "LANG=C")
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

// Inspect 读取 dir 所属 Git 仓库的根路径、当前分支、改动文件列表、单文件与总增删行数及远端同步状态。
func Inspect(ctx context.Context, dir string) (Status, error) {
	rootOut, err := runGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "not a git repository") {
			return Status{IsRepo: false}, nil
		}
		if errors.Is(err, exec.ErrNotFound) || strings.Contains(lower, "dubious ownership") || strings.Contains(lower, "executable file not found") {
			return Status{IsRepo: false}, err
		}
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
	symBranch := symbolicBranch(ctx, root)
	if branch == "" {
		branch = currentBranch(ctx, root)
	}

	st := Status{
		IsRepo:  true,
		Root:    root,
		Branch:  branch,
		Changes: changes,
		HasHead: hasHead,
	}

	if len(changes) > 0 {
		st.Added, st.Removed = populateFileDiffStats(ctx, root, st.Changes, hasHead)
	}
	if hasHead {
		st.Upstream, st.Ahead, st.Behind = upstreamDistance(ctx, root)
	}
	op := operationInProgress(ctx, root)
	remotes := remoteNames(ctx, root)
	st.Operation = op
	st.RemoteState, st.Remote = classifyRemote(header, symBranch, st.Upstream, op, remotes)
	if st.RemoteState == RemoteTracking {
		ahead := st.Ahead
		st.Unpushed = &ahead
	} else if st.RemoteState == RemoteNoUpstream && st.Remote != "" && symBranch != "" {
		st.Unpushed = unpushedWithoutUpstream(ctx, root, st.Remote, symBranch)
	}
	if st.RemoteState == RemoteDetached {
		st.Head = shortHeadSHA(ctx, root)
	}
	if symBranch != "" {
		def := originDefaultBranch(ctx, root, st.Remote)
		if def != "" {
			st.IsDefaultBranch = symBranch == def
		} else {
			st.IsDefaultBranch = symBranch == "main" || symBranch == "master"
		}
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
		oldPath := ""
		// 重命名/复制在 -z 格式里紧跟一个旧路径字段，需记录源路径并跳过以免误记为独立文件。
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			if i+1 < len(fields) {
				oldPath = fields[i+1]
			}
			i++
		}
		if path == "" {
			continue
		}
		changes = append(changes, FileChange{
			Path:      path,
			OldPath:   oldPath,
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
	binary  bool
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
		if addedRaw == "-" && removedRaw == "-" {
			entry.binary = true
		} else {
			if addedRaw != "-" {
				entry.added, _ = strconv.Atoi(addedRaw)
			}
			if removedRaw != "-" {
				entry.removed, _ = strconv.Atoi(removedRaw)
			}
		}
		res[path] = entry
	}
	return res
}

func populateFileDiffStats(ctx context.Context, root string, changes []FileChange, hasHead bool) (added, removed int) {
	var stagedStats, unstagedStats, headStats map[string]numstatEntry
	if hasHead {
		if out, err := runGit(ctx, root, "diff", "--numstat", "-z", "--cached", "--"); err == nil {
			stagedStats = parseNumstatZ(out)
		}
		if out, err := runGit(ctx, root, "diff", "--numstat", "-z", "--ignore-submodules=dirty", "HEAD", "--"); err == nil {
			headStats = parseNumstatZ(out)
		}
	} else {
		if out, err := runGit(ctx, root, "diff", "--numstat", "-z", "--cached", EmptyTreeSHA, "--"); err == nil {
			stagedStats = parseNumstatZ(out)
		}
	}
	if out, err := runGit(ctx, root, "diff", "--numstat", "-z", "--ignore-submodules=dirty", "--"); err == nil {
		unstagedStats = parseNumstatZ(out)
	}

	limit := min(len(changes), maxStatFiles)
	for i := range limit {
		ch := &changes[i]
		if ch.Staged {
			if st, ok := stagedStats[ch.Path]; ok {
				ch.StagedAdded = st.added
				ch.StagedRemoved = st.removed
			}
		}
		if ch.Unstaged {
			if ch.Untracked {
				ch.UnstagedAdded = countNewFileLines(filepath.Join(root, filepath.FromSlash(ch.Path)))
			} else if st, ok := unstagedStats[ch.Path]; ok {
				ch.UnstagedAdded = st.added
				ch.UnstagedRemoved = st.removed
			}
		}
		if known, ok := headStats[ch.Path]; ok {
			added += known.added
			removed += known.removed
		} else if ch.Untracked {
			added += ch.UnstagedAdded
		} else if !hasHead {
			if ch.Staged {
				added += ch.StagedAdded
				removed += ch.StagedRemoved
			} else {
				added += countNewFileLines(filepath.Join(root, filepath.FromSlash(ch.Path)))
			}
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
