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

	"plume/internal/infra/locales"
)

const (
	// maxGitConfigListBytes 限制 git config --list 最大输出体量，防止恶意超长配置 DoS；超限 fail-closed 阻断执行。
	maxGitConfigListBytes = 2 * 1024 * 1024
)

var (
	// safeReadConfigArgs 禁用所有固定名称的外部可执行配置键，防止宿主自动刷新时被沙箱改写的 .git/config 逃逸执行。
	safeReadConfigArgs = []string{
		"-c", "core.quotepath=false",
		"-c", "gc.auto=0",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "diff.external=",
		"-c", "core.pager=cat",
		"-c", "log.showSignature=false",
		"-c", "gpg.program=",
		"-c", "core.sshCommand=",
		"-c", "core.askPass=",
		"-c", "credential.helper=",
		"-c", "core.alternateRefsCommand=",
		"-c", "protocol.ext.allow=never",
		"-c", "credential.interactive=false",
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

// runGitWorktreeMutation 以 hook/fsmonitor/动态外部过滤器强隔离配置执行 worktree 与临时分支写操作，
// 防止不可信仓库内的 .git/hooks、filter.lfs 或自定义 [filter "*"] 在建/删/清理 worktree 期间逃逸执行任意代码。
func runGitWorktreeMutation(ctx context.Context, dir string, args ...string) (string, error) {
	prefix := []string{
		"-c", "core.quotepath=false",
		"-c", "gc.auto=0",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "filter.lfs.smudge=",
		"-c", "filter.lfs.process=",
	}
	dyn, err := dynamicDriverDisableArgs(ctx, dir)
	if err != nil {
		return "", err
	}
	prefix = append(prefix, dyn...)
	return runGitExec(ctx, dir, 0, true, prefix, args...)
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
		return "", fmt.Errorf("%s", msg)
	}
	if maxStdout > 0 && int64(out.Len()) > maxStdout {
		return "", fmt.Errorf("file diff exceeds %d MiB limit", maxStdout/(1<<20))
	}
	return out.String(), nil
}

// cleanGitEnv 清洗宿主环境里的仓库绑定 GIT_* 干扰变量并固定英文 locale 与非交互模式。
func cleanGitEnv(strictRead bool) []string {
	base := CleanEnv(os.Environ())
	env := make([]string, 0, len(base)+6)
	for _, kv := range base {
		upper := strings.ToUpper(kv)
		if strictRead && strings.HasPrefix(upper, "GIT_") {
			continue
		}
		if strings.HasPrefix(upper, "LC_ALL=") || strings.HasPrefix(upper, "LANG=") {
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
// 并将所有自定义 filter/diff/remote 驱动及非标准 filter.lfs 命令动态压空；读取失败或超限时 fail-closed 返回错误。
func dynamicDriverDisableArgs(ctx context.Context, dir string) ([]string, error) {
	prefix := append([]string{"--no-pager"}, safeReadConfigArgs...)
	raw, err := runGitExec(ctx, dir, maxGitConfigListBytes, true, prefix, "config", "--includes", "--null", "--list")
	if err != nil {
		return nil, err
	}
	return parseDriverDisableArgsFromNullConfig(raw)
}

// parseDriverDisableArgsFromNullConfig 解析 `git config --includes --null --list` 的 NUL 分隔输出并生成压空参数。
// 若需压空的 filter/diff/remote 子节名包含 '='（git -c 会按首个 '=' 截断导致覆盖失效），直接 fail-closed 返回错误阻断执行。
func parseDriverDisableArgsFromNullConfig(raw string) ([]string, error) {
	seen := map[string]bool{}
	lfsBadKeys := map[string]bool{}
	var extra []string

	for _, entry := range strings.Split(raw, "\x00") {
		if entry == "" {
			continue
		}
		key, val, hasVal := strings.Cut(entry, "\n")
		if !hasVal {
			// 无值布尔键仍需提取子节（如 filter.<name>.required），val 按空串处理。
			val = ""
		}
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
				if varName == "clean" || varName == "smudge" || varName == "process" {
					if !isSafeStandardGitLFSFilterCmd(varName, val) {
						lfsBadKeys[varName] = true
					}
				}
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
			if varName != "uploadpack" && varName != "receivepack" {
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
			)
		}
	}
	if len(lfsBadKeys) > 0 {
		for _, k := range []string{"clean", "smudge", "process"} {
			if lfsBadKeys[k] {
				extra = append(extra, "-c", "filter.lfs."+k+"=")
			}
		}
		extra = append(extra, "-c", "filter.lfs.required=false")
	}
	return extra, nil
}

// isSafeStandardGitLFSFilterCmd 严格白名单校验 filter.lfs 命令，阻断任何伪装成 LFS 的恶意命令注入。
func isSafeStandardGitLFSFilterCmd(key, rawVal string) bool {
	val := strings.TrimSpace(rawVal)
	if strings.ContainsAny(val, ";|&`$()<>\\\"'\r\n") {
		return false
	}
	switch key {
	case "clean":
		return val == "git-lfs clean -- %f"
	case "smudge":
		return val == "git-lfs smudge -- %f" || val == "git-lfs smudge --skip -- %f"
	case "process":
		return val == "git-lfs filter-process" || val == "git-lfs filter-process --skip"
	default:
		return false
	}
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
