// safe_exec.go 实现 Git 只读自动刷新与写操作命令的安全隔离执行，阻断恶意仓库 .git/config 中的钩子与外部过滤器注入。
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
	"regexp"
	"strings"

	"plume/internal/locales"
)

const (
	maxGitConfigScanBytes = 256 * 1024
	maxGitConfigIncludes  = 8
)

var (
	// safeReadConfigArgs 禁用所有固定名称的外部可执行配置键，防止宿主自动刷新时被沙箱改写的 .git/config 逃逸执行。
	safeReadConfigArgs = []string{
		"-c", "core.quotepath=false",
		"-c", "gc.auto=0",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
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

	gitConfigSectionRe = regexp.MustCompile(`(?i)^\s*\[\s*(filter|diff|remote)\s+"([^"\r\n]+)"\s*\]`)
	gitConfigIncludeRe = regexp.MustCompile(`(?i)^\s*path\s*=\s*(.+)$`)
)

// runGitSafe 以强隔离配置运行只读 Git 命令（用于自动刷新、状态检查、分支查询与 Diff 读取）。
func runGitSafe(ctx context.Context, dir string, args ...string) (string, error) {
	return runGitSafeLimited(ctx, dir, 0, args...)
}

// runGitSafeLimited 以强隔离配置运行只读 Git 命令，并可选限制标准输出上限。
func runGitSafeLimited(ctx context.Context, dir string, maxStdout int64, args ...string) (string, error) {
	prefix := append([]string(nil), safeReadConfigArgs...)
	prefix = append(prefix, dynamicDriverDisableArgs(dir)...)
	return runGitExec(ctx, dir, maxStdout, true, prefix, args...)
}

// runGitMutation 执行用户显式触发的写操作 Git 命令（暂存/提交/切分支等）。
func runGitMutation(ctx context.Context, dir string, args ...string) (string, error) {
	prefix := []string{"-c", "core.quotepath=false", "-c", "gc.auto=0"}
	return runGitExec(ctx, dir, 0, false, prefix, args...)
}

func runGitExec(ctx context.Context, dir string, maxStdout int64, strictRead bool, prefix []string, args ...string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New(locales.GitErrEmptyDir())
	}
	runCtx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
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
		if strictRead && strings.HasPrefix(kv, "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "LANG=C")
	if strictRead {
		env = append(env, "GIT_NO_LAZY_FETCH=1", "GIT_CONFIG_NOSYSTEM=1")
	}
	return env
}

// dynamicDriverDisableArgs 扫描本地 .git/config（含 worktree commondir 与 [include]/[includeIf]）中声明的
// 自定义 filter/diff/remote 驱动名并动态压空，防止绕过固定 -c 列表。
func dynamicDriverDisableArgs(dir string) []string {
	cfgPaths := findNearestGitConfigs(dir)
	if len(cfgPaths) == 0 {
		return nil
	}
	seen := map[string]bool{}
	visitedFiles := map[string]bool{}
	var extra []string
	var scanFile func(path string, depth int)
	scanFile = func(path string, depth int) {
		if depth > 4 || len(visitedFiles) >= maxGitConfigIncludes {
			return
		}
		clean := filepath.Clean(path)
		if visitedFiles[clean] {
			return
		}
		visitedFiles[clean] = true
		info, err := os.Stat(clean)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
			return
		}
		f, err := os.Open(clean)
		if err != nil {
			return
		}
		raw, err := io.ReadAll(io.LimitReader(f, maxGitConfigScanBytes))
		_ = f.Close()
		if err != nil {
			return
		}
		inInclude := false
		for _, line := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "[") {
				lower := strings.ToLower(trimmed)
				inInclude = strings.HasPrefix(lower, "[include")
			}
			if inInclude {
				if im := gitConfigIncludeRe.FindStringSubmatch(line); len(im) == 2 {
					inc := strings.Trim(strings.TrimSpace(im[1]), `"'`)
					if strings.HasPrefix(inc, "~/") {
						if home, herr := os.UserHomeDir(); herr == nil && home != "" {
							inc = filepath.Join(home, inc[2:])
						}
					} else if !filepath.IsAbs(inc) {
						inc = filepath.Join(filepath.Dir(clean), inc)
					}
					scanFile(inc, depth+1)
				}
			}
			m := gitConfigSectionRe.FindStringSubmatch(line)
			if len(m) != 3 {
				continue
			}
			kind := strings.ToLower(m[1])
			name := m[2]
			key := kind + ":" + name
			if seen[key] {
				continue
			}
			seen[key] = true
			switch kind {
			case "filter":
				extra = append(extra,
					"-c", "filter."+name+".clean=",
					"-c", "filter."+name+".smudge=",
					"-c", "filter."+name+".process=",
					"-c", "filter."+name+".required=false",
				)
			case "diff":
				extra = append(extra,
					"-c", "diff."+name+".textconv=",
					"-c", "diff."+name+".command=",
				)
			case "remote":
				extra = append(extra,
					"-c", "remote."+name+".uploadpack=",
				)
			}
		}
	}
	for _, p := range cfgPaths {
		scanFile(p, 0)
	}
	return extra
}

func findNearestGitConfigs(dir string) []string {
	cur, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	for range 12 {
		dotGit := filepath.Join(cur, ".git")
		info, err := os.Lstat(dotGit)
		if err == nil {
			if info.IsDir() {
				return []string{filepath.Join(dotGit, "config")}
			}
			// worktree/submodule 的 .git 为记录 gitdir: 的普通文件；同时检查 commondir/config。
			if info.Mode().IsRegular() && info.Size() <= 4096 {
				if raw, rerr := os.ReadFile(dotGit); rerr == nil {
					line := strings.TrimSpace(string(raw))
					if strings.HasPrefix(strings.ToLower(line), "gitdir:") {
						gd := strings.TrimSpace(line[len("gitdir:"):])
						if !filepath.IsAbs(gd) {
							gd = filepath.Join(cur, gd)
						}
						out := []string{filepath.Join(gd, "config")}
						if cdRaw, cerr := os.ReadFile(filepath.Join(gd, "commondir")); cerr == nil {
							cd := strings.TrimSpace(string(cdRaw))
							if cd != "" {
								if !filepath.IsAbs(cd) {
									cd = filepath.Join(gd, cd)
								}
								out = append(out, filepath.Join(cd, "config"))
							}
						}
						return out
					}
				}
			}
			return nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil
		}
		cur = parent
	}
	return nil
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
