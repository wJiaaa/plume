// exec_runner.go 封装沙箱子进程执行、工作目录边界校验、安全命令行拼装、环境变量过滤与有界输出缓冲。
package capimpl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/plugin/host/capgate"
)

const (
	defaultExecTimeout  = 30 * time.Second
	minExecTimeout      = 50 * time.Millisecond
	maxExecTimeout      = 10 * time.Minute
	maxExecCaptureBytes = 256 * 1024
)

var (
	// forbiddenPluginEnvPrefixes 拦截动态链接器、导出 Shell 函数与 Git 配置注入等高危前缀（大写）。
	forbiddenPluginEnvPrefixes = []string{
		"LD_",
		"DYLD_",
		"BASH_FUNC_",
		"GIT_CONFIG_KEY_",
		"GIT_CONFIG_VALUE_",
	}

	// forbiddenPluginEnvKeys 拦截可劫持自动放行只读命令（如 git/shell/解释器/分页器）的高危环境变量键（大写）。
	forbiddenPluginEnvKeys = map[string]bool{
		"PATH":                      true,
		"PATHEXT":                   true,
		"COMSPEC":                   true,
		"HOME":                      true,
		"USER":                      true,
		"LOGNAME":                   true,
		"SHELL":                     true,
		"BASH_ENV":                  true,
		"ENV":                       true,
		"ZDOTDIR":                   true,
		"IFS":                       true,
		"PROMPT_COMMAND":            true,
		"CDPATH":                    true,
		"SHELLOPTS":                 true,
		"BASHOPTS":                  true,
		"PS4":                       true,
		"FPATH":                     true,
		"NODE_OPTIONS":              true,
		"NODE_PATH":                 true,
		"PYTHONSTARTUP":             true,
		"PYTHONPATH":                true,
		"PYTHONHOME":                true,
		"PYTHONUSERBASE":            true,
		"RUBYOPT":                   true,
		"RUBYLIB":                   true,
		"PERL5OPT":                  true,
		"PERL5LIB":                  true,
		"PERLLIB":                   true,
		"GOFLAGS":                   true,
		"GOENV":                     true,
		"JAVA_TOOL_OPTIONS":         true,
		"_JAVA_OPTIONS":             true,
		"JDK_JAVA_OPTIONS":          true,
		"DOTNET_STARTUP_HOOKS":      true,
		"RUSTFLAGS":                 true,
		"CARGO_BUILD_RUSTC_WRAPPER": true,
		"GIT_SSH_COMMAND":           true,
		"GIT_SSH":                   true,
		"GIT_EXEC_PATH":             true,
		"GIT_EXTERNAL_DIFF":         true,
		"GIT_PAGER":                 true,
		"GIT_EDITOR":                true,
		"GIT_SEQUENCE_EDITOR":       true,
		"GIT_ASKPASS":               true,
		"GIT_PROXY_COMMAND":         true,
		"GIT_TEMPLATE_DIR":          true,
		"GIT_CONFIG":                true,
		"GIT_CONFIG_GLOBAL":         true,
		"GIT_CONFIG_SYSTEM":         true,
		"GIT_CONFIG_PARAMETERS":     true,
		"GIT_CONFIG_COUNT":          true,
		"SSH_ASKPASS":               true,
		"PAGER":                     true,
		"LESSOPEN":                  true,
		"LESSCLOSE":                 true,
		"EDITOR":                    true,
		"VISUAL":                    true,
		"BROWSER":                   true,
	}
)

func (r *Router) runSandboxedCommand(
	ctx context.Context,
	tc *agent.ToolContext,
	reqSessionID string,
	policy sandbox.Policy,
	fullCmd, cwd string,
	in execRequest,
) (json.RawMessage, error) {
	timeout := clampExecTimeout(in.TimeoutMs)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	prep, err := sandbox.PrepareCommand(runCtx, policy, fullCmd, cwd)
	if err != nil {
		if errors.Is(err, sandbox.ErrUnavailable) {
			return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, err.Error())
		}
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "prepare command failed: "+err.Error())
	}
	if len(in.Env) > 0 {
		prep.Cmd.Env = appendPluginEnv(prep.Cmd.Env, in.Env)
	}

	var cmdObs *filechanges.CommandObserver
	if in.RecordChanges && tc.FileChanges != nil {
		obs, obsErr := tc.FileChanges.BeginCommandObservation(ctx, firstNonEmpty(tc.SessionID, reqSessionID), cwd, policy.DataDir)
		if obsErr != nil {
			prep.Cleanup()
			return nil, pluginapi.NewError(pluginapi.CodeBusy, obsErr.Error())
		}
		cmdObs = obs
	}

	stdoutBuf := &boundedBuffer{limit: maxExecCaptureBytes}
	stderrBuf := &boundedBuffer{limit: maxExecCaptureBytes}
	prep.Cmd.Stdout = stdoutBuf
	prep.Cmd.Stderr = stderrBuf

	proc, err := prep.Start()
	if err != nil {
		if cmdObs != nil {
			_ = cmdObs.Finish(context.WithoutCancel(ctx))
		}
		if errors.Is(err, sandbox.ErrUnavailable) {
			return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, err.Error())
		}
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "start command failed: "+err.Error())
	}

	waitCh := make(chan error, 1)
	go func() { waitCh <- proc.Wait() }()

	var runErr error
	timedOut := false
	select {
	case runErr = <-waitCh:
	case <-runCtx.Done():
		_ = proc.Kill(true)
		runErr = <-waitCh
		if ctx.Err() != nil {
			if cmdObs != nil {
				_ = cmdObs.Finish(context.WithoutCancel(ctx))
			}
			return nil, capgate.ContextError(ctx)
		}
		timedOut = true
	}

	if cmdObs != nil {
		_ = cmdObs.Finish(context.WithoutCancel(ctx))
	}

	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}
	return MarshalJSON(execResult{
		ExitCode: exitCode,
		Stdout:   stdoutBuf.String(),
		Stderr:   stderrBuf.String(),
		TimedOut: timedOut,
	})
}

func resolveExecCWD(scope workspace.Scope, rawCWD string, allowOutside bool) (string, error) {
	trimmed := strings.TrimSpace(rawCWD)
	if trimmed == "" {
		return scope.CWD, nil
	}
	if _, escaped := workspace.CheckSymlinkWriteEscape(scope, trimmed); escaped && !allowOutside {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "exec cwd symlink escapes workspace")
	}
	abs := workspace.ExpandAndAbs(scope.CWD, trimmed)
	if !allowOutside && scope.CWD != "" && !workspace.WithinOrIs(scope.CWD, abs) && !workspace.IsScratchPath(scope.ScratchDirs, abs) {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "exec cwd is outside workspace boundary")
	}
	return abs, nil
}

func buildShellCommand(command string, args []string) string {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return ""
	}
	if len(args) == 0 {
		return cmd
	}
	parts := make([]string, 0, 1+len(args))
	parts = append(parts, quoteShellToken(cmd))
	for _, a := range args {
		parts = append(parts, quoteShellToken(a))
	}
	return strings.Join(parts, " ")
}

func quoteShellToken(tok string) string {
	if tok == "" {
		return "''"
	}
	safe := true
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '-' || c == '.' || c == '/' || c == ':' || c == '@') {
			safe = false
			break
		}
	}
	if safe {
		return tok
	}
	if runtime.GOOS == "windows" {
		return "'" + strings.ReplaceAll(tok, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(tok, "'", `'\''`) + "'"
}

func clampExecTimeout(ms int) time.Duration {
	if ms <= 0 {
		return defaultExecTimeout
	}
	d := time.Duration(ms) * time.Millisecond
	if d < minExecTimeout {
		return minExecTimeout
	}
	if d > maxExecTimeout {
		return maxExecTimeout
	}
	return d
}

func isForbiddenPluginEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	if upper == "" {
		return true
	}
	for _, prefix := range forbiddenPluginEnvPrefixes {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return forbiddenPluginEnvKeys[upper]
}

func hasEnvControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func appendPluginEnv(base []string, extra map[string]string) []string {
	out := append([]string(nil), base...)
	if len(extra) == 0 {
		return out
	}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	caseInsensitive := runtime.GOOS == "windows"
	for _, k := range keys {
		v := extra[k]
		key := strings.TrimSpace(k)
		if key == "" || key != k || hasEnvControlChar(key) || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(v, '\x00') {
			continue
		}
		if isForbiddenPluginEnvKey(key) {
			continue
		}
		out = upsertEnvEntry(out, key, v, caseInsensitive)
	}
	return out
}

func upsertEnvEntry(env []string, key, val string, caseInsensitive bool) []string {
	entry := key + "=" + val
	for i, kv := range env {
		existingKey, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if (caseInsensitive && strings.EqualFold(existingKey, key)) || (!caseInsensitive && existingKey == key) {
			env[i] = entry
			return env
		}
	}
	return append(env, entry)
}

func mapApproveError(ctx context.Context, err error) error {
	if ctx != nil && ctx.Err() != nil {
		return capgate.ContextError(ctx)
	}
	// 审批卡内置 5 分钟超时通过包装 context.DeadlineExceeded 回传；必须映射为 CodeDeadlineExceeded，
	// 避免退化成 CodeHandlerError 后被 ACP 插件误转成 reject_once。
	if errors.Is(err, context.DeadlineExceeded) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "approval timed out: "+err.Error())
	}
	if errors.Is(err, context.Canceled) {
		return pluginapi.NewError(pluginapi.CodeCancelled, "approval cancelled: "+err.Error())
	}
	return pluginapi.NewError(pluginapi.CodeHandlerError, "approval failed: "+err.Error())
}

type boundedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	if rem := b.limit - b.buf.Len(); rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	b.mu.Unlock()
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
