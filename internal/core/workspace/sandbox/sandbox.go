// Package sandbox 为 agent 执行 shell 命令提供跨平台受控执行与环境消毒约束：
// - macOS：Seatbelt（SBPL）profile + `sandbox-exec`（fail-closed）与独立进程组强杀；
// - Linux：bubblewrap 只读挂载 + 工作区放开（fail-closed），没装或系统不许时由上层改为逐条询问；
// - macOS 与 Linux 的沙箱都不让命令写工作区以外的地方，也不让它读本机密钥与登录凭据；读其他文件和联网不受限；
// - Windows：当前用户普通令牌启动、隐藏控制台窗口、Job Object 进程树回收、taskkill /T /F 强杀与 OEM/ACP 管道代码页转 UTF-8（无 OS 写沙箱，由上层 approval 审批护栏约束边界）；
// - 全平台：登录 Shell 环境采集消毒、安静环境变量注入、PLUME_SHELL 覆盖与跨平台 Shell 解析。
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

// Mode 控制受限命令能写多少文件系统。
type Mode string

// ModeReadOnly、ModeWorkspaceWrite 与 ModeFullAccess 定义命令沙箱允许的文件系统写入级别。
const (
	ModeReadOnly       Mode = "read-only"
	ModeWorkspaceWrite Mode = "workspace-write"
	ModeFullAccess     Mode = "danger-full-access"
)

// Policy 描述一次命令执行要套用的沙箱策略。
type Policy struct {
	Mode              Mode
	WorkspaceRoot     string
	ScratchDirs       []string // 同脉会话临时目录（workspace-write 下允许写入）
	DataDir           string   // Plume 数据目录（workspace-write 下强制只读，除 ScratchDirs 外禁写）
	AnnouncedShell    string   // 可选：会话声明的 Shell（提权时保持一致）
	ChatWorkspace     bool     // 当前工作区是否为散聊惰性临时工作区
	ChatWorkspaceRoot string   // 已校验的聊天工作区根目录
	ReadOnlyGuard     *ReadOnlyGuard
	ReadableSecrets   []string // 用户看过命令后批准读取的密钥路径；其余密钥在沙箱里一律读不到
	AllowSecretReads  bool     // 不藏密钥：外部编程命令行要读自己的登录凭据，启动它的插件本来也读得到
}

// ReadOnlyGuard 用于因只读而免审批的命令：程序只从系统和用户自己的 PATH 目录里找，并叠加 Env。
type ReadOnlyGuard struct {
	Env map[string]string
}

// PreparedCmd 封装已就绪的受控命令及其清理回调（释放临时 .ps1 脚本等资源）。
type PreparedCmd struct {
	Cmd     *exec.Cmd
	Shell   ShellSpec
	cleanup func()
}

// Cleanup 释放本次命令准备阶段创建的临时脚本或系统句柄，可重复调用。
func (p *PreparedCmd) Cleanup() {
	if p != nil && p.cleanup != nil {
		fn := p.cleanup
		p.cleanup = nil
		fn()
	}
}

// RunningProc 表示已启动的受控子进程（Unix 独立进程组 / Windows Job Object），支持长跑后台任务与强制终止。
type RunningProc struct {
	cmd      *exec.Cmd
	handle   *procHandle
	cleanup  func()
	waitOnce sync.Once
	waitErr  error
}

// PID 返回子进程 ID（未启动或句柄失效时返回 0）。
func (r *RunningProc) PID() int {
	if r == nil || r.cmd == nil || r.cmd.Process == nil {
		return 0
	}
	return r.cmd.Process.Pid
}

// Wait 等待子进程退出并自动释放沙箱句柄与临时脚本（幂等可重入）。
func (r *RunningProc) Wait() error {
	if r == nil {
		return nil
	}
	r.waitOnce.Do(func() {
		if r.cmd != nil {
			r.waitErr = r.cmd.Wait()
		}
		if r.handle != nil {
			r.handle.Close()
		}
		if r.cleanup != nil {
			r.cleanup()
		}
	})
	return r.waitErr
}

// Kill 终止子进程树；force=false 尝试温和终止（Unix SIGTERM），force=true 强杀整个进程树。
func (r *RunningProc) Kill(force bool) error {
	if r == nil || r.cmd == nil {
		return nil
	}
	if r.handle != nil {
		return r.handle.Kill(r.cmd, force)
	}
	if r.cmd.Process != nil {
		return r.cmd.Process.Kill()
	}
	return nil
}

// Start 非阻塞启动受管子进程，返回可随时查 PID、软/硬终止及 Wait 回收的 RunningProc。
func (p *PreparedCmd) Start() (*RunningProc, error) {
	if p == nil || p.Cmd == nil {
		return nil, nil
	}
	h, err := startWithProcessTree(p.Cmd)
	if err != nil {
		p.Cleanup()
		return nil, err
	}
	cleanup := p.cleanup
	p.cleanup = nil
	return &RunningProc{
		cmd:     p.Cmd,
		handle:  h,
		cleanup: cleanup,
	}, nil
}

// Run 执行受管子进程（在 Windows 上自动绑定 Job Object 确保子孙进程树完整回收），结束后自动清理资源。
func (p *PreparedCmd) Run() error {
	if p == nil || p.Cmd == nil {
		return nil
	}
	rp, err := p.Start()
	if err != nil {
		return err
	}
	return rp.Wait()
}

type unavailableError struct{}

// Error 实现 error 接口，按当前语言环境返回沙箱不可用提示文案。
func (unavailableError) Error() string { return locales.SandboxUnavailable() }

// ErrUnavailable 表示当前平台或环境无法兑现所请求的沙箱约束（fail-closed）。
var ErrUnavailable error = unavailableError{}

// handsOff 拒绝可能替子进程在沙箱外执行写入的系统守护进程（对齐旧版 policy.ts）。
const handsOff = `(deny mach-lookup` +
	` (global-name "com.apple.coreservices.launchservicesd")` +
	` (global-name "com.apple.coreservices.quarantine-resolver")` +
	` (global-name-prefix "com.apple.lsd.")` +
	` (global-name "com.apple.cfprefsd.daemon")` +
	` (global-name "com.apple.cfprefsd.agent"))`

// WritableRoots 返回 workspace-write 模式允许写入且规范化去重后的根目录列表（含工作区、同脉 ScratchDirs 与临时目录）。
func WritableRoots(policy Policy) []string {
	if policy.Mode != ModeWorkspaceWrite {
		return nil
	}
	candidates := make([]string, 0, 3+len(policy.ScratchDirs))
	candidates = append(candidates, policy.WorkspaceRoot, "/tmp", os.TempDir())
	candidates = append(candidates, policy.ScratchDirs...)
	seen := map[string]bool{}
	var canonical []string
	for _, raw := range candidates {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		c := workspace.Canonical(raw)
		if !seen[c] {
			seen[c] = true
			canonical = append(canonical, c)
		}
	}
	var roots []string
	for _, root := range canonical {
		nested := false
		for _, other := range canonical {
			if other != root && workspace.WithinOrIs(other, root) {
				nested = true
				break
			}
		}
		if !nested {
			roots = append(roots, root)
		}
	}
	return roots
}

func sbplString(path string) string {
	escaped := strings.ReplaceAll(path, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

func sbplRegex(pattern string) string {
	// SBPL 正则字面量 #"..." 直接将单反斜杠传给正则引擎，仅需转义双引号，不可套用普通字符串的 \\ 双重转义。
	return `#"` + strings.ReplaceAll(pattern, `"`, `\"`) + `"`
}

func seatbeltGitDirAdminRules(gitRoot string) []string {
	return []string{
		fmt.Sprintf("(literal %s)", sbplString(filepath.Join(gitRoot, "config"))),
		fmt.Sprintf("(literal %s)", sbplString(filepath.Join(gitRoot, "config.worktree"))),
		fmt.Sprintf("(literal %s)", sbplString(filepath.Join(gitRoot, "commondir"))),
		fmt.Sprintf("(literal %s)", sbplString(filepath.Join(gitRoot, "objects", "info", "alternates"))),
		fmt.Sprintf("(literal %s)", sbplString(filepath.Join(gitRoot, "objects", "info", "http-alternates"))),
		fmt.Sprintf("(subpath %s)", sbplString(filepath.Join(gitRoot, "hooks"))),
		fmt.Sprintf(
			"(regex %s)",
			sbplRegex("^"+regexp.QuoteMeta(filepath.ToSlash(gitRoot))+"/(modules|worktrees)/.+/(config|config\\.worktree|commondir|hooks(/.*)?|objects/info/(alternates|http-alternates))$"),
		),
	}
}

func seatbeltGitAdminDenyParts(wsCanon string) []string {
	gitRoot := filepath.Join(wsCanon, ".git")
	parts := seatbeltGitDirAdminRules(gitRoot)
	info, err := os.Lstat(gitRoot)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			// Lstat 出现非缺失类系统错误时记录诊断并封锁 .git 路径本身（fail-closed）。
			log.Printf("plume: sandbox lstat %q failed: %v", gitRoot, err)
			parts = append(parts, fmt.Sprintf("(literal %s)", sbplString(gitRoot)))
		}
		return parts
	}
	// linked worktree 与 submodule 根目录下的 .git 为指针文件（或软链）而非目录时，禁止篡改其 gitdir 指向。
	if !info.IsDir() {
		parts = append(parts, fmt.Sprintf("(literal %s)", sbplString(gitRoot)))
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return parts
	}
	// Seatbelt 按内核解软链后的真实路径匹配；软链目标除同构控制文件外一并封锁 HEAD/packed-refs/refs/info，
	// 避免把 .git 软链到普通目录或工作区外目标后绕过保护（常规 .git 目录仍保留 git commit 所需的 refs/HEAD 写权限）。
	realGit := resolveSeatbeltGitSymlinkTarget(gitRoot)
	if realGit == "" || realGit == gitRoot {
		return parts
	}
	parts = append(parts, seatbeltGitDirAdminRules(realGit)...)
	parts = append(parts,
		fmt.Sprintf("(literal %s)", sbplString(filepath.Join(realGit, "HEAD"))),
		fmt.Sprintf("(literal %s)", sbplString(filepath.Join(realGit, "packed-refs"))),
		fmt.Sprintf("(subpath %s)", sbplString(filepath.Join(realGit, "refs"))),
		fmt.Sprintf("(subpath %s)", sbplString(filepath.Join(realGit, "info"))),
	)
	if targetInfo, tErr := os.Lstat(realGit); tErr == nil && !targetInfo.IsDir() {
		parts = append(parts, fmt.Sprintf("(literal %s)", sbplString(realGit)))
	} else if tErr != nil && !errors.Is(tErr, os.ErrNotExist) {
		log.Printf("plume: sandbox lstat symlink target %q failed: %v", realGit, tErr)
		parts = append(parts, fmt.Sprintf("(literal %s)", sbplString(realGit)))
	}
	return parts
}

func resolveSeatbeltGitSymlinkTarget(gitRoot string) string {
	resolved, err := filepath.EvalSymlinks(gitRoot)
	if err == nil {
		return filepath.Clean(resolved)
	}
	if errors.Is(err, os.ErrNotExist) {
		// 悬空软链目标尚未创建时仍用 Canonical 解析相对或绝对指向，防止命令内 mkdir 后直接写入。
		return workspace.Canonical(gitRoot)
	}
	log.Printf("plume: sandbox eval symlink %q failed: %v", gitRoot, err)
	return workspace.Canonical(gitRoot)
}

// SeatbeltProfile 生成对应的 macOS SBPL profile 字符串。
func SeatbeltProfile(policy Policy) string {
	forms := []string{"(version 1)", "(allow default)"}
	if policy.Mode != ModeFullAccess {
		forms = append(forms,
			"(deny file-write*)",
			fmt.Sprintf("(allow file-write* (literal %s))", sbplString("/dev/null")),
		)
		if roots := WritableRoots(policy); len(roots) > 0 {
			parts := make([]string, len(roots))
			for i, root := range roots {
				parts[i] = fmt.Sprintf("(subpath %s)", sbplString(root))
			}
			forms = append(forms, fmt.Sprintf("(allow file-write* %s)", strings.Join(parts, " ")))
			// 后置保护规则（SBPL 最后匹配原则）：即使工作区设为 $HOME 或包含数据目录，仍禁止覆写 DataDir 与主目录敏感凭据区。
			var denyParts []string
			if strings.TrimSpace(policy.DataDir) != "" {
				denyParts = append(denyParts, fmt.Sprintf("(subpath %s)", sbplString(workspace.Canonical(policy.DataDir))))
			}
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				hc := workspace.Canonical(home)
				protected := workspace.HostProtectedPaths()
				for _, sub := range protected.SandboxDenyHomeDirs() {
					denyParts = append(denyParts, fmt.Sprintf("(subpath %s)", sbplString(filepath.Join(hc, sub))))
				}
				for _, file := range protected.SandboxDenyHomeFiles() {
					denyParts = append(denyParts, fmt.Sprintf("(literal %s)", sbplString(filepath.Join(hc, file))))
				}
			}
			if len(denyParts) > 0 {
				forms = append(forms, fmt.Sprintf("(deny file-write* %s)", strings.Join(denyParts, " ")))
			}
			// DataDir 内的当前会话 ScratchDirs 以及落在默认工作树子目录中的当前 WorkspaceRoot 在 DataDir 保护后重新放行。
			if strings.TrimSpace(policy.DataDir) != "" {
				var reopenParts []string
				if policy.Mode == ModeWorkspaceWrite && workspace.IsDefaultWorktreeSubpath(policy.DataDir, policy.WorkspaceRoot) {
					reopenParts = append(reopenParts, fmt.Sprintf("(subpath %s)", sbplString(workspace.Canonical(policy.WorkspaceRoot))))
				}
				for _, sd := range policy.ScratchDirs {
					if strings.TrimSpace(sd) != "" && workspace.WithinOrIs(policy.DataDir, sd) {
						reopenParts = append(reopenParts, fmt.Sprintf("(subpath %s)", sbplString(workspace.Canonical(sd))))
					}
				}
				if len(reopenParts) > 0 {
					forms = append(forms, fmt.Sprintf("(allow file-write* %s)", strings.Join(reopenParts, " ")))
				}
			}
			// 工作区 .git 控制文件拦截置于放行规则之后，确保默认工作树子目录重新放行时不会覆盖 .git 指针/hooks/config 保护。
			if strings.TrimSpace(policy.WorkspaceRoot) != "" {
				wsCanon := workspace.Canonical(policy.WorkspaceRoot)
				forms = append(forms, seatbeltNestedGitForms(wsCanon)...)
				if gitDeny := seatbeltGitAdminDenyParts(wsCanon); len(gitDeny) > 0 {
					forms = append(forms, fmt.Sprintf("(deny file-write* %s)", strings.Join(gitDeny, " ")))
				}
				// 整个移走 .git、改完再移回来，会绕过上面按路径的拦截。
				forms = append(forms, fmt.Sprintf("(deny file-write-unlink (literal %s))", sbplString(filepath.Join(wsCanon, ".git"))))
			}
		}
		forms = append(forms, seatbeltSecretForms(policy)...)
		forms = append(forms, handsOff)
	}
	return strings.Join(forms, " ")
}

// SeatbeltArgs 返回传给 `sandbox-exec` 的参数前缀（["-p", profile]）。
func SeatbeltArgs(policy Policy) []string {
	return []string{"-p", SeatbeltProfile(policy)}
}

var (
	probeOnce      sync.Once
	seatbeltUsable bool
	seatbeltPath   string
)

// ProbeSeatbelt 探测本机 `sandbox-exec` 是否真正可用（结果按进程缓存）。
func ProbeSeatbelt() (execPath string, ok bool) {
	probeOnce.Do(func() {
		if runtime.GOOS != "darwin" {
			return
		}
		bin := "/usr/bin/sandbox-exec"
		if _, err := os.Stat(bin); err != nil {
			if found, err := exec.LookPath("sandbox-exec"); err == nil {
				bin = found
			} else {
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		args := append(SeatbeltArgs(Policy{Mode: ModeReadOnly}), "/usr/bin/true")
		if err := exec.CommandContext(ctx, bin, args...).Run(); err == nil {
			seatbeltUsable = true
			seatbeltPath = bin
		}
	})
	return seatbeltPath, seatbeltUsable
}

// PrepareCommand 按沙箱策略、消毒环境与跨平台 Shell 解析构造可执行对象，推荐调用方使用其 Run() 或 defer Cleanup()。
func PrepareCommand(ctx context.Context, policy Policy, command, cwd string) (*PreparedCmd, error) {
	effectiveCWD := strings.TrimSpace(cwd)
	if policy.ChatWorkspace && effectiveCWD != "" {
		if policy.Mode != ModeReadOnly {
			if err := workspace.EnsureChatWorkspacePath(effectiveCWD, policy.ChatWorkspaceRoot, policy.DataDir); err != nil {
				return nil, err
			}
		} else if info, statErr := os.Stat(effectiveCWD); statErr != nil || !info.IsDir() {
			effectiveCWD = os.TempDir()
		}
	} else if effectiveCWD != "" {
		if info, statErr := os.Stat(effectiveCWD); statErr != nil || !info.IsDir() {
			effectiveCWD = os.TempDir()
		}
	}
	spec := ResolveShell(policy.Mode, policy.AnnouncedShell)
	shellArgs, shellCleanup, err := BuildShellArgs(spec, command)
	if err != nil {
		return nil, err
	}
	cmd, extraEnv, platCleanup, err := buildPlatformCommand(ctx, policy, spec, shellArgs)
	if err != nil {
		if shellCleanup != nil {
			shellCleanup()
		}
		return nil, err
	}
	if effectiveCWD != "" {
		cmd.Dir = filepath.Clean(effectiveCWD)
	} else if wd, werr := os.Getwd(); werr == nil && workspace.IsFilesystemRoot(wd) {
		cmd.Dir = os.TempDir()
	}
	cmd.Stdin = nil // 强制不继承父进程标准输入（os/exec 自动绑定 DevNull）
	cmd.Env = CommandEnv(extraEnv)
	if runtime.GOOS == "darwin" {
		cmd.Env = withPublicNpmrc(cmd.Env, publicNpmrcFile(policy))
	}
	if policy.ReadOnlyGuard != nil {
		cmd.Env = policy.ReadOnlyGuard.apply(cmd.Env, policy.WorkspaceRoot)
	}
	configureProcessGroup(cmd)
	return &PreparedCmd{
		Cmd:   cmd,
		Shell: spec,
		cleanup: func() {
			if platCleanup != nil {
				platCleanup()
			}
			if shellCleanup != nil {
				shellCleanup()
			}
		},
	}, nil
}

// EnforcesOSSandbox 返回当前是否启用内核级文件系统写沙箱（macOS Seatbelt、可用的 Linux bubblewrap；Windows 走应用层审批护栏）。
func EnforcesOSSandbox() bool {
	return workspace.OSWriteSandboxAvailable()
}

// DenialHint 返回命令失败后写给模型的一句提示，说明是沙箱拦的、该怎么申请；看不出和沙箱有关时返回空。
func DenialHint(policy Policy, output string) string {
	switch {
	case !EnforcesOSSandbox() || policy.Mode == ModeFullAccess:
		return ""
	case !policy.AllowSecretReads && LooksSecretDenied(output):
		return "[提示] 沙箱里的命令读不到本机的密钥和登录凭据（SSH 私钥、云服务和包管理器的令牌等），失败多半与此有关。确实需要用到时（例如走 SSH 的 git push），先向用户说明要用哪份凭据，再带 escalate=true 和 reason 重新申请。"
	case LooksDenied(output):
		return "[提示] 命令可能被沙箱拦截；如确需访问工作区外或受限系统服务，可向用户说明原因后带 escalate=true 重新申请。"
	default:
		return ""
	}
}

// LooksDenied 精准判断命令报错输出是否像是被沙箱拦截（排除 SSH 公钥认证失败等误报）。
func LooksDenied(output string) bool {
	lower := strings.ToLower(output)
	if strings.Contains(lower, "permission denied (publickey") ||
		strings.Contains(lower, "permission denied (password") {
		return false
	}
	for _, needle := range []string{
		"operation not permitted",
		"read-only file system",
		"lsopenurlswithrole",
		"_lsopenstuffcalllocal",
		"klsexecutableincorrectformat",
		"could not connect to cfprefsd",
		"could not write domain",
		"unauthorizedaccessexception",
		"access is denied",
		"access to the path",
		"拒绝访问",
		"win32 error 5",
		"couldn't create signal pipe",
		"erofs",
		"eperm",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}
