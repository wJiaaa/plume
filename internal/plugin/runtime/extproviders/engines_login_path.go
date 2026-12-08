// engines_login_path.go 实现进程级单飞登录 Shell PATH 缓存，确保宿主生命周期内最多探测一次登录 PATH。
package extproviders

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/platform"
)

const (
	loginPathProbeMarker  = "__PLUME_LOGIN_PATH__"
	loginPathProbeTimeout = 3 * time.Second
)

var defaultLoginPathCache = newLoginPathResolver(
	shouldProbeCurrentLoginPath,
	probeLoginShellPATH,
	func() string { return os.Getenv("PATH") },
	runtime.GOOS,
)

// loginPathResolver 在宿主生命周期内通过 sync.Once 最多探测一次登录 Shell PATH，避免并发冷启动阻塞。
type loginPathResolver struct {
	once        sync.Once
	cached      string
	goos        string
	shouldProbe func() bool
	probe       func() string
	basePath    func() string
}

func newLoginPathResolver(shouldProbe func() bool, probe func() string, basePath func() string, goos string) *loginPathResolver {
	return &loginPathResolver{
		goos:        goos,
		shouldProbe: shouldProbe,
		probe:       probe,
		basePath:    basePath,
	}
}

// Resolve 返回合并去重后的宿主 PATH；底层登录 Shell 探测在整个解析器生命周期内最多执行一次。
func (r *loginPathResolver) Resolve() string {
	if r == nil {
		return os.Getenv("PATH")
	}
	r.once.Do(func() {
		base := ""
		if r.basePath != nil {
			base = r.basePath()
		}
		if r.goos == "windows" {
			r.cached = mergePathLists(extractPlatformWindowsPath(), base, "windows")
			return
		}
		probed := ""
		if r.probe != nil && (r.shouldProbe == nil || r.shouldProbe()) {
			probed = r.probe()
		}
		r.cached = mergePathLists(probed, base, r.goos)
	})
	return r.cached
}

// LoginShellPATH 返回进程级单飞缓存后的登录 Shell PATH（宿主生命周期内最多探测一次）。
func LoginShellPATH() string {
	return defaultLoginPathCache.Resolve()
}

func shouldProbeCurrentLoginPath() bool {
	if runtime.GOOS == "windows" {
		return false
	}
	term := strings.TrimSpace(os.Getenv("TERM"))
	if (term == "" || term == "dumb") && strings.TrimSpace(os.Getenv("TERM_PROGRAM")) == "" {
		return true
	}
	pathVal := os.Getenv("PATH")
	if strings.TrimSpace(pathVal) == "" {
		return true
	}
	systemOnly := map[string]bool{"/usr/bin": true, "/bin": true, "/usr/sbin": true, "/sbin": true}
	for _, entry := range filepath.SplitList(pathVal) {
		if e := strings.TrimSpace(entry); e != "" && !systemOnly[e] {
			return false
		}
	}
	return true
}

func extractPlatformWindowsPath() string {
	for _, item := range platform.FreshTerminalEnv() {
		if k, v, ok := strings.Cut(item, "="); ok && strings.EqualFold(k, "PATH") {
			return v
		}
	}
	return ""
}

func probeLoginShellPATH() string {
	shell := detectAllowedLoginShell()
	if shell == "" {
		return ""
	}
	script := `printf '` + loginPathProbeMarker + `%s` + loginPathProbeMarker + `' "$PATH"`
	if strings.EqualFold(filepath.Base(shell), "fish") {
		script = `printf '` + loginPathProbeMarker + `%s` + loginPathProbeMarker + `' (string join : $PATH)`
	}
	baseEnv := append(os.Environ(),
		"DISABLE_AUTO_UPDATE=true",
		"ZSH_TMUX_AUTOSTARTED=true",
		"ZSH_TMUX_AUTOSTART=false",
	)
	for _, args := range [][]string{{"-l", "-c", script}, {"-l", "-i", "-c", script}} {
		ctx, cancel := context.WithTimeout(context.Background(), loginPathProbeTimeout)
		cmd := exec.CommandContext(ctx, shell, args...)
		cmd.Env = baseEnv
		out, err := cmd.Output()
		cancel()
		if err != nil && len(out) == 0 {
			continue
		}
		if extracted := extractMarkedLoginPath(string(out)); extracted != "" {
			return extracted
		}
	}
	return ""
}

func detectAllowedLoginShell() string {
	allowed := map[string]bool{"zsh": true, "bash": true, "sh": true, "dash": true, "ksh": true, "fish": true}
	if sh := strings.TrimSpace(os.Getenv("SHELL")); sh != "" {
		if allowed[strings.ToLower(filepath.Base(sh))] {
			if info, err := os.Stat(sh); err == nil && !info.IsDir() {
				return sh
			}
		}
	}
	for _, cand := range []string{"/bin/zsh", "/bin/bash", "/bin/sh"} {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

func extractMarkedLoginPath(raw string) string {
	start := strings.Index(raw, loginPathProbeMarker)
	if start < 0 {
		return ""
	}
	rest := raw[start+len(loginPathProbeMarker):]
	end := strings.Index(rest, loginPathProbeMarker)
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

func mergePathLists(primary, fallback, goos string) string {
	isWin := goos == "windows"
	sep := ":"
	if isWin {
		sep = ";"
	}
	seen := make(map[string]struct{})
	var out []string
	add := func(raw string) {
		for _, part := range splitOSPathList(raw, goos) {
			clean := trimQuotedPathDir(part, isWin)
			if clean == "" {
				continue
			}
			key := clean
			if isWin {
				key = strings.ToLower(clean)
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, clean)
		}
	}
	add(primary)
	add(fallback)
	return strings.Join(out, sep)
}

func splitOSPathList(raw, goos string) []string {
	if raw == "" {
		return nil
	}
	if goos == runtime.GOOS {
		return filepath.SplitList(raw)
	}
	if goos == "windows" {
		return strings.Split(raw, ";")
	}
	return strings.Split(raw, ":")
}

func trimQuotedPathDir(raw string, isWin bool) string {
	dir := strings.TrimSpace(raw)
	if isWin && len(dir) >= 2 && dir[0] == '"' && dir[len(dir)-1] == '"' {
		dir = strings.TrimSpace(dir[1 : len(dir)-1])
	}
	return dir
}

func buildProcessEnvWithPath(resolvedPath, goos string) map[string]string {
	isWin := goos == "windows"
	raw := os.Environ()
	env := make(map[string]string, len(raw)+1)
	for _, item := range raw {
		if k, v, ok := strings.Cut(item, "="); ok && k != "" {
			if isWin && strings.EqualFold(k, "PATH") {
				continue
			}
			env[k] = v
		}
	}
	if resolvedPath != "" {
		env["PATH"] = resolvedPath
	}
	return env
}
