// safe_exec.go 实现 Git 只读自动刷新与写操作命令的安全隔离执行，阻断恶意仓库 .git/config 中的钩子与外部过滤器注入。
package gitutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform"
)

const (
	// maxGitConfigListBytes 限制 git config --list 最大输出体量，防止恶意超长配置 DoS；超限 fail-closed 阻断执行。
	maxGitConfigListBytes = 2 * 1024 * 1024
)

var errStdoutExceeded = errors.New("gitutil: output exceeds limit")

type safeReadBatchKey struct{}

type safeReadBatchCache struct {
	mu          sync.Mutex
	disableArgs map[string][]string
}

// WithSafeReadBatch 在单次只读巡检批次内按仓库路径缓存动态危险驱动禁用参数，避免同一快照周期重复启动 git config --list。
func WithSafeReadBatch(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Value(safeReadBatchKey{}).(*safeReadBatchCache); ok {
		return ctx
	}
	return WithFreshSafeReadBatch(ctx)
}

// WithFreshSafeReadBatch 强制开启全新只读巡检缓存批次（不继承父 ctx 旧缓存），用于可能改动 .git/config 的写命令结束后重新取证。
func WithFreshSafeReadBatch(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, safeReadBatchKey{}, &safeReadBatchCache{
		disableArgs: make(map[string][]string),
	})
}

func resolveBatchDriverDisableArgs(ctx context.Context, dir string) ([]string, error) {
	if ctx == nil {
		return dynamicDriverDisableArgs(ctx, dir)
	}
	cache, ok := ctx.Value(safeReadBatchKey{}).(*safeReadBatchCache)
	if !ok || cache == nil {
		return dynamicDriverDisableArgs(ctx, dir)
	}
	key := filepath.Clean(dir)
	cache.mu.Lock()
	cached, hit := cache.disableArgs[key]
	cache.mu.Unlock()
	if hit {
		return append([]string(nil), cached...), nil
	}
	dyn, err := dynamicDriverDisableArgs(ctx, dir)
	if err != nil {
		return nil, err
	}
	cache.mu.Lock()
	cache.disableArgs[key] = append([]string(nil), dyn...)
	cache.mu.Unlock()
	return dyn, nil
}

// runGitSafe 以强隔离配置运行只读 Git 命令（用于自动刷新、状态检查、分支查询与 Diff 读取）。
func runGitSafe(ctx context.Context, dir string, args ...string) (string, error) {
	return RunSafeReadLimited(ctx, dir, 0, args...)
}

// RunSafeReadLimited 以强隔离配置运行只读 Git 命令，并可选限制标准输出上限（供 filechanges 等同域包复用，防恶意仓库 config 注入）。
func RunSafeReadLimited(ctx context.Context, dir string, maxStdout int64, args ...string) (string, error) {
	prefix := append([]string{"--no-pager"}, safeReadConfigArgs...)
	dyn, err := resolveBatchDriverDisableArgs(ctx, dir)
	if err != nil {
		return "", err
	}
	prefix = append(prefix, dyn...)
	return runGitExec(ctx, dir, maxStdout, true, prefix, args...)
}

// runGitMutation 执行用户显式触发的写操作 Git 命令（暂存/提交/切分支等）。
func runGitMutation(ctx context.Context, dir string, args ...string) (string, error) {
	return runGitExec(ctx, dir, 0, false, safeMutationConfigArgs, args...)
}

// runGitMutationWithStdin 执行带标准输入的写操作 Git 命令（如 git apply --cached / -R），复用相同安全参数与进程组隔离。
func runGitMutationWithStdin(ctx context.Context, dir, stdin string, args ...string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New(locales.GitErrEmptyDir())
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	out, err := runGitExecKeepOutputWithStdin(runCtx, dir, 0, false, stdin, safeMutationConfigArgs, args...)
	if err != nil {
		return "", err
	}
	return out, nil
}

// runGitWorktreeMutation 以完整安全隔离配置执行 worktree 与临时分支写操作，
// 防止不可信仓库内的 .git/hooks、diff/gpg/ssh/lfs 外部程序或自定义驱动在建/删/清理 worktree 期间逃逸执行任意代码。
func runGitWorktreeMutation(ctx context.Context, dir string, args ...string) (string, error) {
	prefix := append([]string{"--no-pager"}, safeReadConfigArgs...)
	dyn, err := dynamicDriverDisableArgs(ctx, dir)
	if err != nil {
		return "", err
	}
	prefix = append(prefix, dyn...)
	return runGitExec(ctx, dir, 0, true, prefix, args...)
}

// runGitFetchSafe 以完整 0-click 防护配置与环境变量隔离执行远端 fetch（供 Fetch/SilentFetch 与 RunWorktreeFetchSafe 复用）。
func runGitFetchSafe(ctx context.Context, dir string, timeout time.Duration) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New(locales.GitErrEmptyDir())
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if len(remoteNames(ctx, dir)) == 0 {
		return nil
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	prefix := append([]string{"--no-pager"}, safeFetchConfigArgs...)
	dyn, err := dynamicDriverDisableArgsForFetch(runCtx, dir)
	if err != nil {
		return err
	}
	prefix = append(prefix, dyn...)
	_, err = runGitExecWithTimeout(runCtx, dir, 0, true, prefix, "fetch", "--prune")
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return context.Canceled
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
		return err
	}
	return nil
}

// DeleteWorktreeBranch 使用强隔离配置强制删除指定本地分支（用于 worktree 建仓回滚回收临时分支）。
func DeleteWorktreeBranch(ctx context.Context, repoCWD, branchName string) error {
	branch := strings.TrimSpace(branchName)
	if branch == "" || !IsValidBranchName(branch) {
		return fmt.Errorf("%w: %q", ErrInvalidWorktreeBranch, branchName)
	}
	repoRoot, err := resolveRepoRoot(ctx, repoCWD)
	if err != nil {
		return err
	}
	_, err = runGitWorktreeMutation(ctx, repoRoot, "branch", "-D", "--", branch)
	return err
}

func runGitExec(ctx context.Context, dir string, maxStdout int64, strictRead bool, prefix []string, args ...string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New(locales.GitErrEmptyDir())
	}
	runCtx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	return runGitExecWithTimeout(runCtx, dir, maxStdout, strictRead, prefix, args...)
}

func runGitExecWithTimeout(runCtx context.Context, dir string, maxStdout int64, strictRead bool, prefix []string, args ...string) (string, error) {
	out, err := runGitExecKeepOutput(runCtx, dir, maxStdout, strictRead, prefix, args...)
	if err != nil {
		return "", err
	}
	return out, nil
}

// runGitExecKeepOutput 执行 git 并在进程非零退出时保留已收集的 stdout（供 merge-tree --write-tree 冲突解析使用）。
func runGitExecKeepOutput(runCtx context.Context, dir string, maxStdout int64, strictRead bool, prefix []string, args ...string) (string, error) {
	return runGitExecKeepOutputWithStdin(runCtx, dir, maxStdout, strictRead, "", prefix, args...)
}

func runGitExecKeepOutputWithStdin(runCtx context.Context, dir string, maxStdout int64, strictRead bool, stdin string, prefix []string, args ...string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New(locales.GitErrEmptyDir())
	}
	execCtx := runCtx
	var execCancel context.CancelFunc
	var lb *limitedBuffer
	var out bytes.Buffer
	if maxStdout > 0 {
		// 输出超限时立即取消子进程上下文，经 ConfigureProcessGroup 终止 git 子进程树，避免大 blob 白占并发槽。
		execCtx, execCancel = context.WithCancel(runCtx)
		defer execCancel()
		lb = &limitedBuffer{buf: &out, limit: maxStdout, onExceed: execCancel}
	}
	fullArgs := append(prefix, args...)
	cmd := exec.CommandContext(execCtx, "git", fullArgs...)
	platform.ConfigureProcessGroup(cmd)
	cmd.Dir = dir
	cmd.Env = cleanGitEnv(strictRead)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stderr bytes.Buffer
	if lb != nil {
		cmd.Stdout = lb
	} else {
		cmd.Stdout = &out
	}
	cmd.Stderr = &stderr
	err := cmd.Run()
	if lb != nil && lb.exceeded.Load() {
		return "", formatStdoutExceededErr(maxStdout)
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("%s", msg)
	}
	if maxStdout > 0 && int64(out.Len()) > maxStdout {
		return "", formatStdoutExceededErr(maxStdout)
	}
	return out.String(), nil
}

func formatStdoutExceededErr(maxStdout int64) error {
	if maxStdout >= 1<<20 {
		return fmt.Errorf("%w: file diff exceeds %d MiB limit", errStdoutExceeded, maxStdout/(1<<20))
	}
	return fmt.Errorf("%w: output exceeds %d bytes limit", errStdoutExceeded, maxStdout)
}

// cleanGitEnv 清洗宿主环境里的仓库绑定与高危执行 GIT_* 变量，保留 SSH_AUTH_SOCK 等认证环境，并固定英文 locale 与非交互模式。
func cleanGitEnv(strictRead bool) []string {
	base := CleanEnv(os.Environ())
	env := make([]string, 0, len(base)+6)
	for _, kv := range base {
		key, _, _ := strings.Cut(kv, "=")
		upperKey := strings.ToUpper(key)
		if _, blocked := dangerousExecEnvKeys[upperKey]; blocked {
			continue
		}
		if strictRead && strings.HasPrefix(upperKey, "GIT_") {
			continue
		}
		if upperKey == "LC_ALL" || upperKey == "LANG" {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "LANG=C")
	if strictRead {
		env = append(env, "GIT_NO_LAZY_FETCH=1")
	}
	return env
}

type limitedBuffer struct {
	buf      *bytes.Buffer
	limit    int64
	exceeded atomic.Bool
	onExceed func()
}

// Write 实现 io.Writer，超过 limit 字节时立即触发 onExceed 终止子进程并停止继续缓冲。
func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.exceeded.Load() {
		return len(p), nil
	}
	cur := int64(l.buf.Len())
	if cur+int64(len(p)) > l.limit {
		if remain := l.limit + 1 - cur; remain > 0 {
			n := min(int64(len(p)), remain)
			l.buf.Write(p[:n])
		}
		if l.exceeded.CompareAndSwap(false, true) && l.onExceed != nil {
			l.onExceed()
		}
		return len(p), nil
	}
	return l.buf.Write(p)
}
