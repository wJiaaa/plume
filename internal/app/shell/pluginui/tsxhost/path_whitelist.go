// path_whitelist.go 实施外部 TSX 模块纵深安全守卫：维护插件级 pickPaths/fileDrop 常规文件路径白名单（无锁写时复制）、
// 重导出禁用原语哨兵错误，并收口 console 日志净化与外链协议白名单校验。
package tsxhost

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	pluginruntime "plume/internal/plugin/runtime"
)

const (
	maxAuthorizedPathsPerPlugin = 512
	maxSelectedPathsPerResult   = 64
	maxSelectedPathBytes        = 4096
	maxConsoleMessageBytes      = 1024
)

// ErrForbiddenTSXAPI 表示外部 TSX 模块试图导入、渲染或访问绕过 Plume 能力网关的宿主机原语。
var ErrForbiddenTSXAPI = pluginruntime.ErrForbiddenTSXAPI

// ValidateSelectedPaths 校验由系统文件框或 OS 拖放传入的路径集合：
// 拒绝相对路径、过长/超量路径与符号链接，文件模式仅放行常规文件，目录模式仅放行目录。
func ValidateSelectedPaths(rawPaths []string, expectDir bool) ([]string, error) {
	if len(rawPaths) == 0 {
		return nil, errors.New("no paths selected")
	}
	if len(rawPaths) > maxSelectedPathsPerResult {
		return nil, errors.New("too many paths selected")
	}
	out := make([]string, 0, len(rawPaths))
	seen := make(map[string]struct{}, len(rawPaths))
	for _, raw := range rawPaths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if len(p) > maxSelectedPathBytes {
			return nil, errors.New("path exceeds maximum length")
		}
		if strings.ContainsRune(p, 0) || !filepath.IsAbs(p) {
			return nil, errors.New("path must be a valid absolute path")
		}
		clean := filepath.Clean(p)
		info, err := os.Lstat(clean)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("symlink paths are not allowed")
		}
		if expectDir {
			if !info.IsDir() {
				return nil, errors.New("selected path is not a directory")
			}
		} else if !info.Mode().IsRegular() {
			return nil, errors.New("only regular files are allowed")
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	if len(out) == 0 {
		return nil, errors.New("no valid paths selected")
	}
	return out, nil
}

// authorizePluginPaths 将经宿主 pickPaths（非目录）或 OS fileDrop 核验后的常规文件路径纳入目标插件白名单。
func (c *Controller) authorizePluginPaths(pluginID string, paths []string) {
	if c == nil || len(paths) == 0 {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	cleaned := make([]string, 0, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" || strings.ContainsRune(p, 0) || !filepath.IsAbs(p) {
			continue
		}
		cleaned = append(cleaned, filepath.Clean(p))
	}
	if len(cleaned) == 0 {
		return
	}
	for {
		oldPtr := c.authorizedPaths.Load()
		var oldMap map[string]map[string]struct{}
		if oldPtr != nil {
			oldMap = *oldPtr
		}
		existing := oldMap[pid]
		nextSet := make(map[string]struct{}, len(existing)+len(cleaned))
		maps.Copy(nextSet, existing)
		changed := false
		for _, p := range cleaned {
			if _, ok := nextSet[p]; ok {
				continue
			}
			if len(nextSet) >= maxAuthorizedPathsPerPlugin {
				break
			}
			nextSet[p] = struct{}{}
			changed = true
		}
		if !changed {
			return
		}
		nextMap := make(map[string]map[string]struct{}, len(oldMap)+1)
		maps.Copy(nextMap, oldMap)
		nextMap[pid] = nextSet
		if c.authorizedPaths.CompareAndSwap(oldPtr, &nextMap) {
			return
		}
	}
}

// filterAuthorizedPluginPaths 仅放行已存在于目标插件白名单且仍为常规非软链文件的绝对路径（fail-closed）。
func (c *Controller) filterAuthorizedPluginPaths(pluginID string, raw []string) []string {
	if c == nil || len(raw) == 0 {
		return nil
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return nil
	}
	snap := c.authorizedPaths.Load()
	if snap == nil {
		return nil
	}
	allowed := (*snap)[pid]
	if len(allowed) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		p := strings.TrimSpace(item)
		if p == "" || strings.ContainsRune(p, 0) || !filepath.IsAbs(p) {
			continue
		}
		clean := filepath.Clean(p)
		if _, ok := allowed[clean]; !ok {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		// 二次核验 Lstat 常规非软链文件，防止授权后文件被替换为软链逃逸。
		info, err := os.Lstat(clean)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func (c *Controller) clearAuthorizedPluginPaths(pluginID string) {
	if c == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	for {
		oldPtr := c.authorizedPaths.Load()
		if oldPtr == nil {
			return
		}
		oldMap := *oldPtr
		if _, exists := oldMap[pid]; !exists {
			return
		}
		nextMap := make(map[string]map[string]struct{}, max(0, len(oldMap)-1))
		for k, v := range oldMap {
			if k != pid {
				nextMap[k] = v
			}
		}
		if c.authorizedPaths.CompareAndSwap(oldPtr, &nextMap) {
			return
		}
	}
}

// makeSafeConsoleHandler 拦截插件 console.* 输出，避免未受控日志直接写入宿主全局标准日志。
func makeSafeConsoleHandler(pluginID string, onConsole func(pluginID, level, message string)) func(level, message string) {
	pid := strings.TrimSpace(pluginID)
	return func(level, message string) {
		if onConsole == nil {
			return
		}
		clean := strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == '\t' {
				return ' '
			}
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, strings.TrimSpace(message))
		if len(clean) > maxConsoleMessageBytes {
			clean = clean[:maxConsoleMessageBytes]
		}
		onConsole(pid, strings.TrimSpace(level), clean)
	}
}

// validateSafeExternalURL 严格校验外链协议，仅放行带有效 Host 的 http:// 与 https://，
// 拦截 file://、mailto:、smb://、UNC 与脚本协议。
func validateSafeExternalURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("empty external url")
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
			return "", errors.New("external url contains control character")
		}
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return "", fmt.Errorf("blocked unsafe external url: %q", trimmed)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid external url: %w", err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("blocked unsafe url scheme %q: only http/https allowed", u.Scheme)
	}
	if strings.TrimSpace(u.Host) == "" {
		return "", fmt.Errorf("invalid external url without host: %q", trimmed)
	}
	return trimmed, nil
}
