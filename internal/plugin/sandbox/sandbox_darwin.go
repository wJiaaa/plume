//go:build darwin

// sandbox_darwin.go 实现 macOS Seatbelt (sandbox-exec) 最小权限外部插件隔离启动器。
package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

const (
	defaultDarwinSeatbeltPath = "/usr/bin/sandbox-exec"
	defaultDarwinMaxOpenFiles = 256
	minDarwinMaxOpenFiles     = 32
	defaultDarwinMaxMemBytes  = 512 * 1024 * 1024
	defaultNodeMaxOldSpaceMB  = 256
	minNodeMaxOldSpaceMB      = 64
	maxNodeMaxOldSpaceMB      = 512
)

type darwinSandboxPaths struct {
	stagedReal string
	tempReal   string
	nodeReal   string
	dataReal   string
}

type darwinSeatbeltLauncher struct {
	seatbeltPath string
	extraEnv     []string
}

func newPlatformLauncher(opts Options) pluginhost.SandboxLauncher {
	sb := strings.TrimSpace(opts.SeatbeltPath)
	if sb == "" {
		sb = defaultDarwinSeatbeltPath
	}
	info, err := os.Stat(sb)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return unavailableLauncher{reason: fmt.Sprintf("macOS sandbox-exec unavailable at %s", sb)}
	}
	return &darwinSeatbeltLauncher{
		seatbeltPath: sb,
		extraEnv:     append([]string(nil), opts.ExtraEnv...),
	}
}

func (l *darwinSeatbeltLauncher) Available() bool {
	if l == nil || l.seatbeltPath == "" {
		return false
	}
	info, err := os.Stat(l.seatbeltPath)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

func (l *darwinSeatbeltLauncher) Launch(ctx context.Context, img pluginhost.VerifiedImage, policy pluginhost.LaunchPolicy) (pluginhost.Child, error) {
	if !l.Available() {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "macOS sandbox-exec is unavailable")
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	stagedReal, tempReal, err := validateImageAndPolicy(img, policy)
	if err != nil {
		return nil, err
	}
	nodeReal, dataReal, err := resolveNodeAndDataPaths(img, policy)
	if err != nil {
		return nil, err
	}
	rt := resolveDarwinRuntime(img, policy)
	paths := darwinSandboxPaths{
		stagedReal: stagedReal,
		tempReal:   tempReal,
		nodeReal:   nodeReal,
		dataReal:   dataReal,
	}
	profile, err := buildDarwinSBPLProfileFor(paths, rt, policy)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, err.Error())
	}

	targetArgs := buildDarwinTargetArgs(paths, rt, policy)
	cmd := buildDarwinSandboxedCmdFor(l.seatbeltPath, profile, targetArgs, policy)
	cmd.Dir = tempReal
	cmd.Env = appendPolicyLocaleEnv(appendDarwinResourceEnv(buildMinimalEnv(img, tempReal, l.extraEnv), policy), policy)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	killPG := func(pid int) error {
		if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			if cmd.Process != nil {
				return cmd.Process.Kill()
			}
			return err
		}
		return nil
	}

	child, err := startWithPipes(cmd, killPG, func(_ int) error {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		return nil
	}, nil)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, fmt.Sprintf("launch macOS Seatbelt sandbox: %v", err))
	}
	return child, nil
}

func resolveDarwinRuntime(img pluginhost.VerifiedImage, policy pluginhost.LaunchPolicy) pluginapi.RuntimeKind {
	if policy.Runtime != "" {
		return policy.Runtime
	}
	if img.Runtime != "" {
		return img.Runtime
	}
	return pluginapi.RuntimeNativeBin
}

func resolveDarwinNodeMaxOldSpaceMB(maxMemoryBytes int64) int {
	if maxMemoryBytes <= 0 {
		return defaultNodeMaxOldSpaceMB
	}
	mb := int(maxMemoryBytes / (1024 * 1024))
	if mb < minNodeMaxOldSpaceMB {
		return minNodeMaxOldSpaceMB
	}
	if mb > maxNodeMaxOldSpaceMB {
		return maxNodeMaxOldSpaceMB
	}
	return mb
}

// buildDarwinSBPLProfile 为 native-bin 单二进制场景构造严格默认拒绝的 Seatbelt SBPL 策略。
func buildDarwinSBPLProfile(stagedReal, tempReal string, policy pluginhost.LaunchPolicy) (string, error) {
	return buildDarwinSBPLProfileFor(darwinSandboxPaths{
		stagedReal: stagedReal,
		tempReal:   tempReal,
	}, pluginapi.RuntimeNativeBin, policy)
}

const darwinSBPLBaseHeader = `(version 1)
(deny default)
(import "system.sb")
(deny mach-lookup (xpc-service-name-prefix ""))
(deny mach-lookup
  (global-name-prefix "com.apple.cfprefsd")
  (local-name-prefix "com.apple.cfprefsd")
  (global-name-prefix "com.apple.system.opendirectoryd")
  (global-name-prefix "com.apple.opendirectoryd")
  (global-name-prefix "com.apple.system.DirectoryService")
  (global-name-prefix "com.apple.DirectoryService")
  (global-name-prefix "com.apple.trustd")
  (global-name-prefix "com.apple.runningboard"))
(deny ipc-posix-shm-read* (ipc-posix-name-prefix "apple.cfprefs."))
(deny file-read* (literal "/private/etc/passwd") (literal "/etc/passwd") (literal "/private/etc/master.passwd"))
(deny file-read*
  (subpath "/Users")
  (subpath "/private/var/folders")
  (subpath "/private/tmp")
  (subpath "/tmp")
  (subpath "/private/var/tmp")
  (subpath "/var/tmp")
  (subpath "/Volumes"))
(deny file-read-metadata
  (subpath "/Users")
  (subpath "/private/var/folders")
  (subpath "/private/tmp")
  (subpath "/tmp")
  (subpath "/private/var/tmp")
  (subpath "/var/tmp")
  (subpath "/Volumes"))
(deny file-write*)
(deny network*)
(deny process-fork)
(allow signal (target self))
(allow process-info-pidinfo (target self))
`

// buildDarwinSBPLProfileFor 构造支持 native-bin 与托管 Node 双轨的严格默认拒绝 Seatbelt SBPL 策略：
// 显式阻断敏感 XPC/Mach 服务、禁止读取 /private/etc/passwd、禁止对 /Users 与外部临时目录做 subpath 读/枚举、
// 默认拒绝网络与派生子进程；对所需祖先目录仅放行精确 literal file-read-metadata 支撑 realpath/lstat，
// 只读放行受控运行产物，读写放行专属 TempDir 与可选 PluginDataDir。
func buildDarwinSBPLProfileFor(paths darwinSandboxPaths, rt pluginapi.RuntimeKind, policy pluginhost.LaunchPolicy) (string, error) {
	escStaged, err := escapeSBPLString(paths.stagedReal)
	if err != nil {
		return "", err
	}
	escTemp, err := escapeSBPLString(paths.tempReal)
	if err != nil {
		return "", err
	}

	var escNode, escStagedDir string
	if rt == pluginapi.RuntimeNode {
		escNode, err = escapeSBPLString(paths.nodeReal)
		if err != nil {
			return "", fmt.Errorf("invalid managed node path: %w", err)
		}
		if stagedDir := filepath.Dir(paths.stagedReal); stagedDir != "/" && stagedDir != "" {
			escStagedDir, err = escapeSBPLString(stagedDir)
			if err != nil {
				return "", err
			}
		}
	}

	var escData string
	if paths.dataReal != "" {
		escData, err = escapeSBPLString(paths.dataReal)
		if err != nil {
			return "", err
		}
	}

	var b strings.Builder
	b.WriteString(darwinSBPLBaseHeader)

	// 无论 PluginDataDir 是否为空，始终仅对必要祖先目录放行精确 literal file-read-metadata
	// （供 realpath/lstat 逐级解析），绝不放行任何 subpath 列举。
	var ancestors []string
	if rt == pluginapi.RuntimeNode {
		ancestors = collectAncestorDirs(paths.nodeReal, paths.stagedReal, paths.tempReal, paths.dataReal)
	} else {
		ancestors = collectAncestorDirs(paths.stagedReal, paths.tempReal, paths.dataReal)
	}
	for _, anc := range ancestors {
		escAnc, aerr := escapeSBPLString(anc)
		if aerr != nil {
			return "", aerr
		}
		writeSBPLAllow(&b, "file-read-metadata", "literal", escAnc)
	}

	if rt == pluginapi.RuntimeNode {
		writeSBPLExecLiteral(&b, escNode)
		if escStagedDir != "" {
			writeSBPLAllow(&b, "file-read-metadata", "subpath", escStagedDir)
			writeSBPLAllow(&b, "file-read*", "subpath", escStagedDir)
		} else {
			writeSBPLAllow(&b, "file-read-metadata", "literal", escStaged)
			writeSBPLAllow(&b, "file-read*", "literal", escStaged)
		}
	} else {
		writeSBPLExecLiteral(&b, escStaged)
	}

	b.WriteString("(allow file-write-data (literal \"/dev/null\"))\n")
	writeSBPLReadWriteSubpath(&b, escTemp)
	if escData != "" {
		writeSBPLReadWriteSubpath(&b, escData)
	}
	if policy.AllowSubprocs {
		b.WriteString("(allow process-fork)\n(allow process-exec)\n")
	}
	if policy.AllowNetwork {
		b.WriteString("(allow network*)\n(allow file-read* (literal \"/private/etc/resolv.conf\") (literal \"/private/etc/hosts\"))\n")
	}
	return b.String(), nil
}

func writeSBPLAllow(b *strings.Builder, op, kind, escaped string) {
	b.WriteString("(allow ")
	b.WriteString(op)
	b.WriteString(" (")
	b.WriteString(kind)
	b.WriteString(" \"")
	b.WriteString(escaped)
	b.WriteString("\"))\n")
}

func writeSBPLExecLiteral(b *strings.Builder, escaped string) {
	writeSBPLAllow(b, "file-read-metadata", "literal", escaped)
	writeSBPLAllow(b, "file-read*", "literal", escaped)
	writeSBPLAllow(b, "file-map-executable", "literal", escaped)
	writeSBPLAllow(b, "process-exec", "literal", escaped)
}

func writeSBPLReadWriteSubpath(b *strings.Builder, escaped string) {
	writeSBPLAllow(b, "file-read-metadata", "subpath", escaped)
	writeSBPLAllow(b, "file-read*", "subpath", escaped)
	writeSBPLAllow(b, "file-write*", "subpath", escaped)
}

func collectAncestorDirs(paths ...string) []string {
	seen := make(map[string]struct{}, 16)
	for _, raw := range paths {
		if raw == "" {
			continue
		}
		cur := filepath.Dir(filepath.Clean(raw))
		for {
			seen[cur] = struct{}{}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}
	ancestors := make([]string, 0, len(seen))
	for dir := range seen {
		ancestors = append(ancestors, dir)
	}
	sort.Strings(ancestors)
	return ancestors
}

func buildDarwinTargetArgs(paths darwinSandboxPaths, rt pluginapi.RuntimeKind, policy pluginhost.LaunchPolicy) []string {
	if rt == pluginapi.RuntimeNode {
		memMB := resolveDarwinNodeMaxOldSpaceMB(policy.MaxMemoryBytes)
		return []string{
			paths.nodeReal,
			"--jitless",
			fmt.Sprintf("--max-old-space-size=%d", memMB),
			"--no-addons",
			"--disallow-code-generation-from-strings",
			paths.stagedReal,
		}
	}
	return []string{paths.stagedReal}
}

// buildDarwinSandboxedCmd 在进入 sandbox-exec 前通过 /bin/sh 原地 exec 施加 RLIMIT_NOFILE 硬上限（全参数经 "$@" 透传，零 shell 拼接）。
func buildDarwinSandboxedCmd(seatbeltPath, profile, stagedReal string, policy pluginhost.LaunchPolicy) *exec.Cmd {
	return buildDarwinSandboxedCmdFor(seatbeltPath, profile, []string{stagedReal}, policy)
}

func buildDarwinSandboxedCmdFor(seatbeltPath, profile string, targetArgs []string, policy pluginhost.LaunchPolicy) *exec.Cmd {
	sbArgs := make([]string, 0, 4+len(targetArgs))
	sbArgs = append(sbArgs, seatbeltPath, "-p", profile, "--")
	sbArgs = append(sbArgs, targetArgs...)

	limit := resolveDarwinMaxOpenFiles(policy.MaxOpenFiles)
	if limit > 0 {
		if info, err := os.Stat("/bin/sh"); err == nil && !info.IsDir() {
			script := fmt.Sprintf("ulimit -n %d && exec \"$@\"", limit)
			shArgs := make([]string, 0, 3+len(sbArgs))
			shArgs = append(shArgs, "-c", script, "--")
			shArgs = append(shArgs, sbArgs...)
			return exec.Command("/bin/sh", shArgs...)
		}
	}
	return exec.Command(seatbeltPath, sbArgs[1:]...)
}

func resolveDarwinMaxOpenFiles(requested int) uint64 {
	target := uint64(defaultDarwinMaxOpenFiles)
	if requested > 0 {
		target = uint64(requested)
		if target < minDarwinMaxOpenFiles {
			target = minDarwinMaxOpenFiles
		}
	}
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err == nil && rl.Max > 0 && target > rl.Max {
		target = rl.Max
	}
	return target
}

func appendDarwinResourceEnv(env []string, policy pluginhost.LaunchPolicy) []string {
	memLimit := policy.MaxMemoryBytes
	if memLimit <= 0 {
		memLimit = defaultDarwinMaxMemBytes
	}
	return append(env, fmt.Sprintf("GOMEMLIMIT=%dB", memLimit))
}

func escapeSBPLString(raw string) (string, error) {
	if raw == "" || hasControlChar(raw) {
		return "", fmt.Errorf("invalid SBPL path")
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch == '\\' || ch == '"' {
			b.WriteByte('\\')
		}
		b.WriteByte(ch)
	}
	return b.String(), nil
}
