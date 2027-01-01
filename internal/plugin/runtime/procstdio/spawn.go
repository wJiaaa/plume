// spawn.go 实现受控子进程启动准备：环境消毒、危险键封禁、NO_PROXY 硬化、目录隔离、allowWriteDirs 护栏与三档沙箱装配。
package procstdio

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/sandbox"
	pluginlauncher "plume/internal/plugin/launcher"
)

const (
	// CWDModeWorkspace 使用调用方提供的项目目录（空时退回安全空临时目录）。
	CWDModeWorkspace = "workspace"
	// CWDModeIsolatedEmpty 由宿主创建 0700 私有空目录并在退出后回收。
	CWDModeIsolatedEmpty = "isolated-empty"

	// SandboxModeWorkspaceWrite 默认沙箱：允许写入工作区、校验通过的 allowWriteDirs 与宿主临时目录。
	SandboxModeWorkspaceWrite = "workspace-write"
	// SandboxModeReadOnly 只读沙箱：除 /dev/null 外禁止文件写入。
	SandboxModeReadOnly = "read-only"
	// SandboxModeNone 不套外层 OS 沙箱（供自带隔离的外部 CLI 使用），保留白名单/环境消毒/进程树收割。
	SandboxModeNone = "none"
)

// SpawnRequest 描述拉起受控长生命周期子进程的请求（与 v2.1 process.stdio/spawn 契约 1:1 对齐）。
type SpawnRequest struct {
	RequireIsolation bool                         `json:"-"`
	Binary           string                       `json:"binary"`
	OverridePath     string                       `json:"overridePath,omitempty"`
	Args             []string                     `json:"args,omitempty"`
	CWD              string                       `json:"cwd,omitempty"`
	CWDMode          string                       `json:"cwdMode,omitempty"`
	Env              map[string]string            `json:"env,omitempty"`
	StripEnv         []string                     `json:"stripEnv,omitempty"`
	SandboxMode      string                       `json:"sandboxMode,omitempty"`
	AllowWriteDirs   []string                     `json:"allowWriteDirs,omitempty"`
	TempDir          bool                         `json:"tempDir,omitempty"`
	TempDirEnvKey    string                       `json:"tempDirEnvKey,omitempty"`
	TempDirSeedFiles []TempDirSeedFile            `json:"tempDirSeedFiles,omitempty"`
	SearchHints      []pluginapi.BinarySearchHint `json:"-"`
	// withholdEnv 判断基础环境里的哪些变量不传给子进程，由 Manager 按插件填写；插件自己在 Env 里写明的不受影响。
	withholdEnv func(name string) bool
}

// SpawnResult 描述受控子进程拉起后的标识、PID、规范工作目录与可选私有临时目录。
type SpawnResult struct {
	ProcID      string `json:"procId"`
	PID         int    `json:"pid"`
	ResolvedCwd string `json:"resolvedCwd"`
	TempDir     string `json:"tempDir,omitempty"`
}

type preparedSpawn struct {
	cmd         *exec.Cmd
	resolvedCwd string
	tempDir     string
	cleanupDirs []string
}

func (p *preparedSpawn) cleanup() {
	if p != nil {
		removeDirs(p.cleanupDirs)
		p.cleanupDirs = nil
	}
}

var (
	tempDirEnvKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

	protectedHomeSubdirs = []string{
		".ssh", ".aws", ".gnupg",
		filepath.Join(".config", "git"),
		filepath.Join(".config", "fish"),
		filepath.Join("Library", "LaunchAgents"),
	}

	protectedHomeRCFiles = []string{
		".gitconfig", ".zshrc", ".bashrc", ".bash_profile",
		".zprofile", ".zshenv", ".profile", ".cshrc", ".tcshrc", ".kshrc",
	}

	loopbackNoProxyEntries = []string{"127.0.0.1", "localhost", "::1"}

	probeDarwinSeatbelt = sandbox.ProbeSeatbelt
)

func isolationBackendAvailable() bool {
	switch runtime.GOOS {
	case "darwin":
		_, ok := probeDarwinSeatbelt()
		return ok
	case "linux":
		_, ok := probeLinuxBwrap()
		return ok
	default:
		return false
	}
}

func prepareSpawn(req SpawnRequest, dataDir string) (*preparedSpawn, error) {
	if err := validateSpawnArgsAndModes(req); err != nil {
		return nil, err
	}
	if req.RequireIsolation {
		if strings.EqualFold(strings.TrimSpace(req.SandboxMode), SandboxModeNone) {
			return nil, pluginapi.NewError(
				pluginapi.CodePermissionDenied,
				`sandboxMode "none" is forbidden when process.stdio isolation is required`,
			)
		}
		if !isolationBackendAvailable() {
			return nil, pluginapi.NewError(
				pluginapi.CodeIsolationUnavailable,
				"isolated process.stdio backend is unavailable",
			)
		}
	}
	resolved, err := Resolve(ResolveRequest{Binary: req.Binary, OverridePath: req.OverridePath, SearchHints: req.SearchHints})
	if err != nil {
		return nil, err
	}
	if !resolved.Found {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("binary %q not found", req.Binary))
	}
	allowWriteDirs, err := validateAllowWriteDirs(req.AllowWriteDirs, dataDir)
	if err != nil {
		return nil, err
	}

	prep := &preparedSpawn{}
	succeeded := false
	defer func() {
		if !succeeded {
			prep.cleanup()
		}
	}()

	resolvedCwd, createdCwd, err := resolveSpawnCWD(req.CWD, req.CWDMode)
	if err != nil {
		return nil, err
	}
	prep.resolvedCwd = resolvedCwd
	if createdCwd != "" {
		prep.cleanupDirs = append(prep.cleanupDirs, createdCwd)
	}
	if req.TempDir {
		tmp, mkErr := createPrivateDir("plume-procstdio-tmp-*")
		if mkErr != nil {
			return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "create private tempDir failed: "+mkErr.Error())
		}
		prep.tempDir = tmp
		prep.cleanupDirs = append(prep.cleanupDirs, tmp)
		if seedErr := seedTempDirFiles(prep.tempDir, req.TempDirSeedFiles, dataDir); seedErr != nil {
			return nil, seedErr
		}
	}
	effectiveArgs, err := expandTempDirInArgs(req.Args, prep.tempDir)
	if err != nil {
		return nil, err
	}

	spawnBase := baseEnvMap
	if strings.TrimSpace(req.OverridePath) != "" {
		spawnBase = fastProcessEnvMap
	}
	base := spawnBase()
	if req.withholdEnv != nil {
		maps.DeleteFunc(base, func(name, _ string) bool { return req.withholdEnv(name) })
	}
	envSlice, err := buildSpawnEnv(base, req.StripEnv, req.Env, prep.tempDir, req.TempDirEnvKey, runtime.GOOS == "windows")
	if err != nil {
		return nil, err
	}

	mode := req.SandboxMode
	if mode == "" {
		mode = SandboxModeWorkspaceWrite
	}
	scratchDirs := append([]string(nil), allowWriteDirs...)
	if prep.tempDir != "" {
		scratchDirs = append(scratchDirs, prep.tempDir)
	}
	cmd, err := buildPlatformExecCmd(resolved.Path, effectiveArgs, mode, resolvedCwd, dataDir, scratchDirs)
	if err != nil {
		return nil, err
	}
	cmd.Dir = resolvedCwd
	cmd.Env = envSlice
	configureProcAttr(cmd)

	prep.cmd = cmd
	succeeded = true
	return prep, nil
}

func validateSpawnArgsAndModes(req SpawnRequest) error {
	for _, arg := range req.Args {
		if strings.ContainsRune(arg, '\x00') {
			return pluginapi.NewError(pluginapi.CodeInvalidArgument, "spawn arg contains NUL byte")
		}
	}
	switch req.CWDMode {
	case "", CWDModeWorkspace, CWDModeIsolatedEmpty:
	default:
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unsupported cwdMode %q", req.CWDMode))
	}
	switch req.SandboxMode {
	case "", SandboxModeWorkspaceWrite, SandboxModeReadOnly, SandboxModeNone:
	default:
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unsupported sandboxMode %q", req.SandboxMode))
	}
	if req.TempDirEnvKey != "" && (!tempDirEnvKeyRe.MatchString(req.TempDirEnvKey) || pluginlauncher.IsForbiddenOverrideEnvKey(req.TempDirEnvKey)) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid or forbidden tempDirEnvKey %q", req.TempDirEnvKey))
	}
	if len(req.TempDirSeedFiles) > 0 && !req.TempDir {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "tempDirSeedFiles requires tempDir=true")
	}
	if len(req.TempDirSeedFiles) > maxTempDirSeedFiles {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("tempDirSeedFiles exceeds limit %d", maxTempDirSeedFiles))
	}
	if !req.TempDir {
		for _, arg := range req.Args {
			if strings.Contains(arg, TempDirArgPlaceholder) {
				return pluginapi.NewError(pluginapi.CodeInvalidArgument, "args reference ${PLUME_TEMP_DIR} without tempDir=true")
			}
		}
	}
	return nil
}

func resolveSpawnCWD(rawCWD, mode string) (resolved, createdDir string, err error) {
	if mode == CWDModeIsolatedEmpty || strings.TrimSpace(rawCWD) == "" {
		dir, mkErr := createPrivateDir("plume-procstdio-cwd-*")
		if mkErr != nil {
			return "", "", pluginapi.NewError(pluginapi.CodeHandlerError, "create isolated cwd failed: "+mkErr.Error())
		}
		return dir, dir, nil
	}
	if strings.ContainsRune(rawCWD, '\x00') {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "cwd contains NUL byte")
	}
	if info, statErr := os.Stat(rawCWD); statErr != nil || !info.IsDir() {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "cwd must be an existing directory")
	}
	return workspace.Canonical(rawCWD), "", nil
}

func createPrivateDir(pattern string) (string, error) {
	dir, err := os.MkdirTemp(os.TempDir(), pattern)
	if err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o700); err != nil {
			// 回滚权限设置失败的临时目录。
			_ = os.RemoveAll(dir)
			return "", err
		}
	}
	return workspace.Canonical(dir), nil
}

func buildPlatformExecCmd(binaryPath string, args []string, mode, resolvedCwd, dataDir string, scratchDirs []string) (*exec.Cmd, error) {
	return buildPlatformExecCmdForOS(runtime.GOOS, os.Getenv("SystemRoot"), binaryPath, args, mode, resolvedCwd, dataDir, scratchDirs)
}

func buildPlatformExecCmdForOS(goos, systemRoot, binaryPath string, args []string, mode, resolvedCwd, dataDir string, scratchDirs []string) (*exec.Cmd, error) {
	if goos == "windows" && isWindowsBatchPath(binaryPath) {
		cmdExe, cmdLine, err := buildWindowsCmdLine(systemRoot, binaryPath, args)
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(cmdExe)
		setWindowsRawCmdLine(cmd, cmdLine)
		return cmd, nil
	}
	if mode == SandboxModeNone {
		return exec.Command(binaryPath, args...), nil
	}
	if goos == "linux" {
		return buildLinuxBwrapExecCmd(binaryPath, args, mode, resolvedCwd, dataDir, scratchDirs)
	}
	if goos != "darwin" {
		return exec.Command(binaryPath, args...), nil
	}
	sbPath, ok := probeDarwinSeatbelt()
	if !ok {
		return exec.Command(binaryPath, args...), nil
	}
	sbMode := sandbox.ModeWorkspaceWrite
	if mode == SandboxModeReadOnly {
		sbMode = sandbox.ModeReadOnly
	}
	policy := sandbox.Policy{Mode: sbMode, WorkspaceRoot: resolvedCwd, DataDir: dataDir, ScratchDirs: scratchDirs, AllowSecretReads: true}
	return exec.Command(sbPath, append(append(sandbox.SeatbeltArgs(policy), binaryPath), args...)...), nil
}

// buildSpawnEnv 在消毒后的基础环境上依次执行 stripEnv 剥离、安全 env 注入、tempDirEnvKey 写入与 NO_PROXY 硬化。
func buildSpawnEnv(base map[string]string, stripPatterns []string, extra map[string]string, tempDir, tempDirEnvKey string, caseInsensitive bool) ([]string, error) {
	env := make(map[string]string, len(base)+len(extra)+2)
	for k, v := range base {
		env[k] = v
	}
	if err := applyStripEnv(env, stripPatterns, caseInsensitive); err != nil {
		return nil, err
	}
	for k, v := range extra {
		if k == "" || strings.TrimSpace(k) != k || pluginlauncher.HasEnvControlChar(k) || strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, '\x00') {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid environment variable %q", k))
		}
		if pluginlauncher.IsForbiddenOverrideEnvKey(k) {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("forbidden environment variable %q", k))
		}
		pluginlauncher.SetEnvCaseAware(env, k, v, caseInsensitive)
	}
	if tempDir != "" && tempDirEnvKey != "" {
		pluginlauncher.SetEnvCaseAware(env, tempDirEnvKey, tempDir, caseInsensitive)
	}
	hardenNoProxy(env)

	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+env[k])
	}
	return out, nil
}

func applyStripEnv(env map[string]string, patterns []string, caseInsensitive bool) error {
	for _, pat := range patterns {
		if pat == "" || strings.ContainsAny(pat, "=\x00") {
			return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid stripEnv pattern %q", pat))
		}
		isWildcard := strings.HasSuffix(pat, "*")
		prefix := strings.TrimSuffix(pat, "*")
		if (isWildcard && prefix == "") || strings.Contains(prefix, "*") {
			return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid stripEnv pattern %q", pat))
		}
		for k := range env {
			matched := (!isWildcard && ((caseInsensitive && strings.EqualFold(k, pat)) || (!caseInsensitive && k == pat))) ||
				(isWildcard && ((caseInsensitive && len(k) >= len(prefix) && strings.EqualFold(k[:len(prefix)], prefix)) ||
					(!caseInsensitive && strings.HasPrefix(k, prefix))))
			if matched {
				delete(env, k)
			}
		}
	}
	return nil
}

// hardenNoProxy 合并所有大小写形态的 NO_PROXY/no_proxy，补齐 127.0.0.1/localhost/::1 并彻底删除小写 no_proxy。
func hardenNoProxy(env map[string]string) {
	var rawKeys []string
	for k := range env {
		if strings.EqualFold(k, "NO_PROXY") {
			rawKeys = append(rawKeys, k)
		}
	}
	sort.Strings(rawKeys)
	seen := make(map[string]struct{}, 8)
	items := make([]string, 0, 8)
	add := func(entry string) {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			return
		}
		norm := strings.ToLower(trimmed)
		if _, dup := seen[norm]; !dup {
			seen[norm] = struct{}{}
			items = append(items, trimmed)
		}
	}
	for _, k := range rawKeys {
		for _, part := range strings.Split(env[k], ",") {
			add(part)
		}
		delete(env, k)
	}
	for _, host := range loopbackNoProxyEntries {
		add(host)
	}
	env["NO_PROXY"] = strings.Join(items, ",")
}
