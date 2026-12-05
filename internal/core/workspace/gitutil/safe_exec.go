// safe_exec.go 实现 Git 只读自动刷新与写操作命令的安全隔离执行，阻断恶意仓库 .git/config 中的钩子与外部过滤器注入。
package gitutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"plume/internal/infra/locales"
)

const (
	// maxGitConfigListBytes 限制 git config --list 最大输出体量，防止恶意超长配置 DoS；超限 fail-closed 阻断执行。
	maxGitConfigListBytes = 2 * 1024 * 1024
)

var (
	// safeReadConfigArgs 禁用所有固定名称的外部可执行配置键（含无条件置空 LFS 过滤器与独立传输代理），
	// 防止宿主自动刷新、静默 fetch 与 worktree 操作时被不可信仓库 .git/config 逃逸执行。
	safeReadConfigArgs = []string{
		"-c", "core.quotepath=false",
		"-c", "gc.auto=0",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "diff.external=",
		"-c", "core.pager=cat",
		"-c", "log.showSignature=false",
		"-c", "gpg.program=",
		"-c", "gpg.ssh.program=",
		"-c", "core.sshCommand=",
		"-c", "core.askPass=",
		"-c", "credential.helper=",
		"-c", "core.gitProxy=",
		"-c", "core.alternateRefsCommand=",
		"-c", "protocol.ext.allow=never",
		"-c", "credential.interactive=false",
		"-c", "filter.lfs.clean=",
		"-c", "filter.lfs.smudge=",
		"-c", "filter.lfs.process=",
		"-c", "filter.lfs.required=false",
		"-c", "lfs.standalonetransferagent=",
	}

	// dangerousExecEnvKeys 为高危可执行/配置注入环境变量，在所有受控 Git 远程与隔离命令中强制剥离（保留 SSH_AUTH_SOCK 等）。
	dangerousExecEnvKeys = map[string]struct{}{
		"GIT_SSH":               {},
		"GIT_SSH_COMMAND":       {},
		"GIT_ASKPASS":           {},
		"SSH_ASKPASS":           {},
		"GIT_EXTERNAL_DIFF":     {},
		"GIT_CONFIG_PARAMETERS": {},
		"GIT_CONFIG_COUNT":      {},
		"GIT_CONFIG_GLOBAL":     {},
		"GIT_CONFIG_SYSTEM":     {},
		"GIT_PROXY_COMMAND":     {},
		"GIT_EXEC_PATH":         {},
		"GIT_TEMPLATE_DIR":      {},
		"GIT_UPLOAD_PACK":       {},
		"GIT_RECEIVE_PACK":      {},
	}
)

// runGitSafe 以强隔离配置运行只读 Git 命令（用于自动刷新、状态检查、分支查询与 Diff 读取）。
func runGitSafe(ctx context.Context, dir string, args ...string) (string, error) {
	return runGitSafeLimited(ctx, dir, 0, args...)
}

// RunSafeReadLimited 以强隔离配置运行只读 Git 命令并限制输出大小（供 filechanges 等同域包复用，防恶意仓库 config 注入）。
func RunSafeReadLimited(ctx context.Context, dir string, maxStdout int64, args ...string) (string, error) {
	return runGitSafeLimited(ctx, dir, maxStdout, args...)
}

// runGitSafeLimited 以强隔离配置运行只读 Git 命令，并可选限制标准输出上限。
func runGitSafeLimited(ctx context.Context, dir string, maxStdout int64, args ...string) (string, error) {
	prefix := append([]string{"--no-pager"}, safeReadConfigArgs...)
	dyn, err := dynamicDriverDisableArgs(ctx, dir)
	if err != nil {
		return "", err
	}
	prefix = append(prefix, dyn...)
	return runGitExec(ctx, dir, maxStdout, true, prefix, args...)
}

// runGitMutation 执行用户显式触发的写操作 Git 命令（暂存/提交/切分支等）。
func runGitMutation(ctx context.Context, dir string, args ...string) (string, error) {
	prefix := []string{"-c", "core.quotepath=false", "-c", "gc.auto=0"}
	return runGitExec(ctx, dir, 0, false, prefix, args...)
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
	prefix := append([]string{"--no-pager"}, safeReadConfigArgs...)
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
	if strings.TrimSpace(dir) == "" {
		return "", errors.New(locales.GitErrEmptyDir())
	}
	fullArgs := append(prefix, args...)
	cmd := exec.CommandContext(runCtx, "git", fullArgs...)
	cmd.Dir = dir
	cmd.Env = cleanGitEnv(strictRead)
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
		return out.String(), fmt.Errorf("%s", msg)
	}
	if maxStdout > 0 && int64(out.Len()) > maxStdout {
		return "", fmt.Errorf("file diff exceeds %d MiB limit", maxStdout/(1<<20))
	}
	return out.String(), nil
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

// dynamicDriverDisableArgs 使用 Git 自身权威配置解析器（--includes --null --list）读取有效配置，
// 原生覆盖引号转义、点分节小写化、同行键值、行尾注释、续航、include/includeIf、任意深度与 worktree commondir，
// 并将所有自定义 filter/diff/remote/lfs.customtransfer 驱动动态压空；读取失败或超限时 fail-closed 返回错误。
func dynamicDriverDisableArgs(ctx context.Context, dir string) ([]string, error) {
	raw, err := listEffectiveNullConfig(ctx, dir)
	if err != nil {
		return nil, err
	}
	return parseDriverDisableArgsFromNullConfig(raw)
}

// dynamicDriverDisableArgsForFetch 在常规动态驱动压空之外，对 Git first-wins 无法被 -c 覆写的远端执行键（core.gitProxy、
// remote.<name>.uploadpack、remote.<name>.vcs）执行 fail-closed 校验，杜绝 0-click fetch RCE。
func dynamicDriverDisableArgsForFetch(ctx context.Context, dir string) ([]string, error) {
	raw, err := listEffectiveNullConfig(ctx, dir)
	if err != nil {
		return nil, err
	}
	if err := rejectUnsafeFetchConfig(raw); err != nil {
		return nil, err
	}
	return parseDriverDisableArgsFromNullConfig(raw)
}

func listEffectiveNullConfig(ctx context.Context, dir string) (string, error) {
	prefix := append([]string{"--no-pager"}, safeReadConfigArgs...)
	return runGitExec(ctx, dir, maxGitConfigListBytes, true, prefix, "config", "--includes", "--null", "--list")
}

// rejectUnsafeFetchConfig 拦截无法仅靠末尾 -c 清零的 Git first-wins 执行配置（core.gitProxy / remote.*.uploadpack / remote.*.vcs）。
func rejectUnsafeFetchConfig(raw string) error {
	for _, entry := range strings.Split(raw, "\x00") {
		if entry == "" {
			continue
		}
		key, val, _ := strings.Cut(entry, "\n")
		trimmedVal := strings.TrimSpace(val)
		if trimmedVal == "" {
			continue
		}
		lowerKey := strings.ToLower(key)
		if lowerKey == "core.gitproxy" && !strings.EqualFold(trimmedVal, "none") {
			return fmt.Errorf("unsafe git config core.gitProxy blocked during fetch")
		}
		firstDot := strings.IndexByte(key, '.')
		lastDot := strings.LastIndexByte(key, '.')
		if firstDot <= 0 || lastDot <= firstDot || lastDot+1 >= len(key) {
			continue
		}
		if strings.EqualFold(key[:firstDot], "remote") {
			varName := strings.ToLower(key[lastDot+1:])
			if varName == "uploadpack" && trimmedVal != "git-upload-pack" {
				return fmt.Errorf("unsafe git config %s blocked during fetch", key)
			}
			if varName == "vcs" {
				return fmt.Errorf("unsafe git config %s blocked during fetch", key)
			}
		}
	}
	return nil
}

// parseDriverDisableArgsFromNullConfig 解析 `git config --includes --null --list` 的 NUL 分隔输出并生成压空参数。
// 若需压空的 filter/diff/remote/lfs 子节名包含 '='（git -c 会按首个 '=' 截断导致覆盖失效），直接 fail-closed 返回错误阻断执行。
func parseDriverDisableArgsFromNullConfig(raw string) ([]string, error) {
	seen := map[string]bool{}
	var extra []string

	for _, entry := range strings.Split(raw, "\x00") {
		if entry == "" {
			continue
		}
		key, _, _ := strings.Cut(entry, "\n")
		firstDot := strings.IndexByte(key, '.')
		lastDot := strings.LastIndexByte(key, '.')
		if firstDot <= 0 || lastDot <= firstDot || lastDot+1 >= len(key) {
			continue
		}
		section := strings.ToLower(key[:firstDot])
		// 保留 Git 还原后的精确子节名（含大小写、引号字符、甚至空子节 ""），使 -c 精确覆盖目标键。
		subsec := key[firstDot+1 : lastDot]
		varName := strings.ToLower(key[lastDot+1:])

		switch section {
		case "filter":
			if subsec == "lfs" {
				// filter.lfs.{clean,smudge,process} 与 filter.lfs.required=false 已在 safeReadConfigArgs 中无条件静态压空。
				continue
			}
			if varName != "clean" && varName != "smudge" && varName != "process" && varName != "required" {
				continue
			}
			if strings.ContainsRune(subsec, '=') {
				return nil, fmt.Errorf("unsafe git filter subsection name %q", subsec)
			}
			dedup := "filter\x00" + subsec
			if seen[dedup] {
				continue
			}
			seen[dedup] = true
			extra = append(extra,
				"-c", "filter."+subsec+".clean=",
				"-c", "filter."+subsec+".smudge=",
				"-c", "filter."+subsec+".process=",
				"-c", "filter."+subsec+".required=false",
			)
		case "diff":
			if varName != "textconv" && varName != "command" {
				continue
			}
			if strings.ContainsRune(subsec, '=') {
				return nil, fmt.Errorf("unsafe git diff subsection name %q", subsec)
			}
			dedup := "diff\x00" + subsec
			if seen[dedup] {
				continue
			}
			seen[dedup] = true
			extra = append(extra,
				"-c", "diff."+subsec+".textconv=",
				"-c", "diff."+subsec+".command=",
			)
		case "remote":
			if varName != "uploadpack" && varName != "receivepack" && varName != "vcs" {
				continue
			}
			if strings.ContainsRune(subsec, '=') {
				return nil, fmt.Errorf("unsafe git remote subsection name %q", subsec)
			}
			dedup := "remote\x00" + subsec
			if seen[dedup] {
				continue
			}
			seen[dedup] = true
			extra = append(extra,
				"-c", "remote."+subsec+".uploadpack=",
				"-c", "remote."+subsec+".receivepack=",
				"-c", "remote."+subsec+".vcs=",
			)
		case "lfs":
			if !strings.HasPrefix(strings.ToLower(subsec), "customtransfer.") {
				continue
			}
			if varName != "path" && varName != "args" {
				continue
			}
			if strings.ContainsRune(subsec, '=') {
				return nil, fmt.Errorf("unsafe git lfs subsection name %q", subsec)
			}
			dedup := "lfs\x00" + subsec
			if seen[dedup] {
				continue
			}
			seen[dedup] = true
			extra = append(extra,
				"-c", "lfs."+subsec+".path=",
				"-c", "lfs."+subsec+".args=",
			)
		}
	}
	return extra, nil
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
