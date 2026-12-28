// shell.go 实现跨平台 Shell 选择（PLUME_SHELL 覆盖、zsh +o nomatch、Windows 优先 Git Bash 回落 PowerShell 及 UTF-8 BOM .ps1 包装执行）。
package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ShellKind 标识底层命令解释器族。
type ShellKind string

// ShellPOSIX、ShellPowerShell 与 ShellCmd 枚举受支持的宿主机命令解释器类型。
const (
	ShellPOSIX      ShellKind = "posix"
	ShellPowerShell ShellKind = "powershell"
	ShellCmd        ShellKind = "cmd"
)

// ShellSpec 描述解析出的目标 Shell 可执行路径、方言类型与构造参数的方法。
type ShellSpec struct {
	Path string
	Kind ShellKind
	Name string // 规范化小写文件名（如 zsh / bash / pwsh / powershell）
}

// ResolveShell 按平台与 PLUME_SHELL 环境变量解析最优 Shell。
// Windows 按 announced → PLUME_SHELL → Git Bash → PowerShell 7 → Windows PowerShell 5.1 顺序解析。
func ResolveShell(mode Mode, announced string) ShellSpec {
	return resolveShellFor(runtime.GOOS, mode, strings.TrimSpace(os.Getenv("PLUME_SHELL")), strings.TrimSpace(os.Getenv("SHELL")), announced)
}

// DescribeShell 将解析出的 ShellSpec 映射为系统提示词使用的稳定方言类型与人类可读标签。
func DescribeShell(spec ShellSpec) (kind, label string) {
	return describeShellFor(runtime.GOOS, spec)
}

func describeShellFor(goos string, spec ShellSpec) (kind, label string) {
	switch spec.Kind {
	case ShellPowerShell:
		if spec.Name == "pwsh" {
			return "powershell", "PowerShell 7"
		}
		return "powershell", "Windows PowerShell 5.1"
	case ShellCmd:
		return "cmd", "cmd.exe"
	default:
		if goos == "windows" && spec.Name == "bash" {
			return "bash", "Git Bash"
		}
		name := strings.TrimSpace(spec.Name)
		if name == "" {
			name = "sh"
		}
		return name, name
	}
}

func resolveShellFor(goos string, _ Mode, plumeShell, envShell, announced string) ShellSpec {
	if goos == "windows" {
		if announced != "" {
			if spec, ok := shellSpecFromPath(announced); ok {
				return spec
			}
		}
		if plumeShell != "" {
			if spec, ok := shellSpecFromPath(plumeShell); ok {
				return spec
			}
		}
		if gb := findGitBash(); gb != "" {
			return ShellSpec{Path: gb, Kind: ShellPOSIX, Name: "bash"}
		}
		if pwsh := findPowerShell7(); pwsh != "" {
			return ShellSpec{Path: pwsh, Kind: ShellPowerShell, Name: "pwsh"}
		}
		if ps, err := exec.LookPath("powershell.exe"); err == nil {
			return ShellSpec{Path: ps, Kind: ShellPowerShell, Name: "powershell"}
		}
		return ShellSpec{Path: "powershell.exe", Kind: ShellPowerShell, Name: "powershell"}
	}

	// Unix（macOS / Linux）：PLUME_SHELL → $SHELL（过滤 fish/nushell）→ 常见候选 → /bin/sh
	if plumeShell != "" {
		if spec, ok := shellSpecFromPath(plumeShell); ok && isUnixSupportedShell(spec.Name) {
			return spec
		}
	}
	if envShell != "" {
		if spec, ok := shellSpecFromPath(envShell); ok && isUnixSupportedShell(spec.Name) {
			return spec
		}
	}
	for _, cand := range []string{"/bin/bash", "/bin/zsh", "/usr/bin/bash", "/usr/local/bin/bash", "/bin/sh"} {
		if _, err := os.Stat(cand); err == nil {
			return ShellSpec{Path: cand, Kind: ShellPOSIX, Name: strings.ToLower(filepath.Base(cand))}
		}
	}
	return ShellSpec{Path: "/bin/sh", Kind: ShellPOSIX, Name: "sh"}
}

func shellSpecFromPath(raw string) (ShellSpec, bool) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ShellSpec{}, false
	}
	if !filepath.IsAbs(p) {
		found, err := exec.LookPath(p)
		if err != nil {
			return ShellSpec{}, false
		}
		p = found
	} else if _, err := os.Stat(p); err != nil {
		return ShellSpec{}, false
	}
	name := strings.ToLower(strings.TrimSuffix(filepath.Base(strings.ReplaceAll(p, `\`, "/")), ".exe"))
	switch name {
	case "pwsh", "powershell":
		return ShellSpec{Path: p, Kind: ShellPowerShell, Name: name}, true
	case "cmd":
		return ShellSpec{Path: p, Kind: ShellCmd, Name: name}, true
	default:
		return ShellSpec{Path: p, Kind: ShellPOSIX, Name: name}, true
	}
}

func isUnixSupportedShell(name string) bool {
	switch name {
	case "bash", "zsh", "sh", "dash", "ksh", "pwsh", "powershell":
		return true
	default:
		return false
	}
}

func findGitBash() string {
	isWSLOrStore := func(p string) bool {
		low := strings.ToLower(filepath.ToSlash(p))
		return strings.Contains(low, "/system32/bash.exe") || strings.Contains(low, "/windowsapps/")
	}
	for _, gitBin := range []string{"git.exe", "git.cmd"} {
		gitPath, err := exec.LookPath(gitBin)
		if err != nil {
			continue
		}
		// git.exe / git.cmd 位于 <Git>\cmd\ 或 <Git>\mingw64\bin\，向上推导 bin\bash.exe。
		dir := filepath.Dir(gitPath)
		for i := 0; i < 3; i++ {
			cand := filepath.Join(dir, "bin", "bash.exe")
			if !isWSLOrStore(cand) {
				if _, err := os.Stat(cand); err == nil {
					return cand
				}
			}
			dir = filepath.Dir(dir)
		}
	}
	var cands []string
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		cands = append(cands, filepath.Join(pf, "Git", "bin", "bash.exe"))
	}
	if pf86 := os.Getenv("ProgramFiles(x86)"); pf86 != "" {
		cands = append(cands, filepath.Join(pf86, "Git", "bin", "bash.exe"))
	}
	if lad := os.Getenv("LocalAppData"); lad != "" {
		cands = append(cands, filepath.Join(lad, "Programs", "Git", "bin", "bash.exe"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cands = append(cands, filepath.Join(home, "scoop", "apps", "git", "current", "bin", "bash.exe"))
	}
	cands = append(cands,
		`C:\Program Files\Git\bin\bash.exe`,
		`C:\Program Files (x86)\Git\bin\bash.exe`,
	)
	for _, c := range cands {
		if !isWSLOrStore(c) {
			if _, err := os.Stat(c); err == nil {
				return c
			}
		}
	}
	return ""
}

func findPowerShell7() string {
	if pwsh, err := exec.LookPath("pwsh.exe"); err == nil {
		return pwsh
	}
	var cands []string
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		cands = append(cands, filepath.Join(pf, "PowerShell", "7", "pwsh.exe"))
	}
	cands = append(cands, `C:\Program Files\PowerShell\7\pwsh.exe`)
	for _, c := range cands {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// BuildShellArgs 根据目标 Shell 生成执行参数；PowerShell 自动落盘带 UTF-8 BOM 的临时 .ps1 脚本避免引号丢失与 CLIXML 污染。
func BuildShellArgs(spec ShellSpec, command string) (args []string, cleanup func(), err error) {
	switch spec.Kind {
	case ShellPowerShell:
		scriptPath, err := writePowerShellTempScript(command)
		if err != nil {
			return nil, nil, err
		}
		return []string{
			"-NoLogo", "-NoProfile", "-NonInteractive",
			"-ExecutionPolicy", "Bypass", "-OutputFormat", "Text",
			"-File", scriptPath,
		}, func() { _ = os.Remove(scriptPath) }, nil
	case ShellCmd:
		return []string{"/C", command}, nil, nil
	default:
		if spec.Name == "zsh" {
			return []string{"+o", "nomatch", "-c", command}, nil, nil
		}
		return []string{"-c", command}, nil, nil
	}
}

// FormatPowerShellScript 为 PowerShell 命令包裹 UTF-8 输出编码与错误码透传模板（带 UTF-8 BOM）。
func FormatPowerShellScript(command string) []byte {
	const header = "$ProgressPreference = 'SilentlyContinue'\r\n" +
		"[Console]::OutputEncoding = [System.Text.Encoding]::UTF8\r\n" +
		"$OutputEncoding = [System.Text.Encoding]::UTF8\r\n"
	const footer = "\r\nif (-not $?) { exit $(if ($LASTEXITCODE) { $LASTEXITCODE } else { 1 }) }\r\n"
	body := header + command + footer
	return append([]byte{0xEF, 0xBB, 0xBF}, []byte(body)...)
}

func writePowerShellTempScript(command string) (string, error) {
	dir := filepath.Join(os.TempDir(), "plume-commands")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	pruneOldPowerShellScripts(dir, 7*24*time.Hour)
	f, err := os.CreateTemp(dir, "plume-cmd-*.ps1")
	if err != nil {
		return "", err
	}
	dst := f.Name()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(dst)
		return "", err
	}
	if _, err := f.Write(FormatPowerShellScript(command)); err != nil {
		_ = f.Close()
		_ = os.Remove(dst)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(dst)
		return "", err
	}
	return dst, nil
}

func pruneOldPowerShellScripts(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".ps1") {
			continue
		}
		if info, err := ent.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, ent.Name()))
		}
	}
}
