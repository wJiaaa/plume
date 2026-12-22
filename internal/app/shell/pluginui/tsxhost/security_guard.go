// security_guard.go 实施 Plume 侧对外部 TSX 模块的纵深安全过滤：
// 复用 trust/pluginruntime 统一静态扫描器拦截禁用导入/小写高危 JSX 标签/动态 import 绕过，并收口 console 日志与外链协议白名单。
package tsxhost

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	pluginruntime "plume/internal/plugin/runtime"
)

const maxConsoleMessageBytes = 1024

// ErrForbiddenTSXAPI 表示外部 TSX 模块试图导入、渲染或访问绕过 Plume 能力网关的宿主机原语。
var ErrForbiddenTSXAPI = pluginruntime.ErrForbiddenTSXAPI

// isTSXModuleAsset 报告相对路径是否属于 TSX/JS 模块或 JSON 资产；
// 过滤图片、字体、CSS/HTML 等非脚本文件，避免大型静态资源挤占 4 MiB 模块内存预算。
func isTSXModuleAsset(relPath string) bool {
	return pluginruntime.IsTSXModuleAsset(relPath)
}

// validateTSXModuleSource 在加载进内存只读 FS 前复用统一静态安全扫描器，
// 与 plume-plugin check 保持完全一致的拦截规则。
func validateTSXModuleSource(relPath string, raw []byte) error {
	return pluginruntime.ValidateTSXModuleSource(relPath, raw)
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
