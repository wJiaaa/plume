// basic.go 提供 Plume v2 清单与契约复用的纯函数基础格式、路径、通配符、头部与资源上限校验（零外部依赖）。
package manifestcheck

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// 插件清单与线协议共享的版本、体积与条目上限常量。
const (
	// ProtocolVersion 为 v2 线协议主版本。
	ProtocolVersion = 2
	// ManifestVersion 为 v2 清单格式版本。
	ManifestVersion = 2

	MaxPayloadBytes                 = 256 * 1024
	MaxJSONDepth                    = 16
	MinTimeoutMs                    = 1
	MaxTimeoutMs                    = 1800000
	MinToolTimeoutMs                = 50
	MinToolConcurrency              = 1
	MaxToolConcurrency              = 8
	MaxMemoryMB                     = 512
	MaxUIAssetsTotalBytes           = 32 * 1024 * 1024
	MaxBinaryBytes                  = 256 * 1024 * 1024
	MaxToolsPerManifest             = 64
	MaxUIAssetsPerManifest          = 256
	MaxUISlotsPerManifest           = 32
	MaxCapabilitiesPerManifest      = 32
	MaxEventsPerManifest            = 16
	MaxCallbacksPerManifest         = 16
	MaxInterceptorsPerManifest      = 16
	MaxCommandsPerManifest          = 32
	MaxResourcesPerManifest         = 16
	MaxServicesPerManifest          = 16
	MaxInjectPerManifest            = 16
	MaxRolesPerManifest             = 32
	MaxRoleDutyBytes                = 8 * 1024
	MaxRoleTools                    = 64
	MaxRoleInteractions             = 16
	MaxContextContributionBytes     = 8 * 1024
	MaxContextContributionsPerPatch = 16
	MaxContextRemoveKeysPerPatch    = 32
	MaxEnginesPerManifest           = 8
	MaxEngineNativeTools            = 8
	MaxBinariesPerCap               = 16
	MaxSearchHintsPerCap            = 16
	MaxEnvPerManifest               = 16
)

// IsBuiltinNamespace 报告插件 ID 是否落在 Plume 保留的内置命名空间 plume.* 中。
func IsBuiltinNamespace(id string) bool {
	return id == "plume" || strings.HasPrefix(id, "plume.")
}

// IsValidPluginID 校验插件反向域名格式标识（3..96 字符，至少两段小写字母数字连字符）。
func IsValidPluginID(s string) bool {
	if len(s) < 3 || len(s) > 96 {
		return false
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return false
	}
	for _, seg := range parts {
		if len(seg) == 0 || seg[0] < 'a' || seg[0] > 'z' {
			return false
		}
		prevHyphen := false
		for i := 1; i < len(seg); i++ {
			c := seg[i]
			switch {
			case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
				prevHyphen = false
			case c == '-':
				if prevHyphen || i == len(seg)-1 {
					return false
				}
				prevHyphen = true
			default:
				return false
			}
		}
	}
	return true
}

// IsValidSemverRelease 校验正式三段语义化版本号（无前导零、每段 <= 2^31-1）。
func IsValidSemverRelease(s string) bool {
	if len(s) == 0 || len(s) > 35 {
		return false
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if len(p) == 0 || (len(p) > 1 && p[0] == '0') {
			return false
		}
		for i := 0; i < len(p); i++ {
			if p[i] < '0' || p[i] > '9' {
				return false
			}
		}
		if v, err := strconv.ParseUint(p, 10, 64); err != nil || v > math.MaxInt32 {
			return false
		}
	}
	return true
}

// IsLowerHex 报告 s 是否为恰好 wantLen 位的小写十六进制字符串。
func IsLowerHex(s string, wantLen int) bool {
	if len(s) != wantLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// IsValidDisplayText 校验无控制字符且码点长度落在 [minRunes, maxRunes] 内的有效 UTF-8 展示文本。
func IsValidDisplayText(s string, minRunes, maxRunes int) bool {
	if !utf8.ValidString(s) {
		return false
	}
	n := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
		n++
	}
	return n >= minRunes && n <= maxRunes
}

// IsValidMultilineText 校验允许换行与制表符、非空白且字节数不超过 maxBytes 的合法 UTF-8 多行文本。
func IsValidMultilineText(s string, maxBytes int) bool {
	if len(s) == 0 || len(s) > maxBytes || !utf8.ValidString(s) || strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f {
			return false
		}
	}
	return true
}

// IsValidToolRef 校验角色白黑名单或上下文裁剪中的工具引用名（支持内置名、plugin/tool 与 MCP 工具名，拒绝空白与 ".."）。
func IsValidToolRef(s string) bool {
	if len(s) == 0 || len(s) > 128 || strings.Contains(s, "..") || !isASCIIAlphaNum(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !isASCIIAlphaNum(c) && c != '.' && c != '_' && c != ':' && c != '/' && c != '-' {
			return false
		}
	}
	return true
}

// IsValidOpaqueRef 校验长度不超过 128 字节且不含控制字符的不透明引用标识。
func IsValidOpaqueRef(s string) bool {
	return len(s) <= 128 && IsValidDisplayText(s, 1, 128)
}

// IsValidLocalName 校验工具名与本地标识符是否符合 ^[a-z][a-z0-9_]{0,31}$。
func IsValidLocalName(s string) bool {
	if len(s) == 0 || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

// IsValidTagName 校验标签/槽位/引擎标识符是否符合 ^[a-z][a-z0-9_-]{0,31}$。
func IsValidTagName(s string) bool {
	if len(s) == 0 || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// IsValidServiceName 校验跨插件命名服务标识或工具引用名。
//
// 长度须为 1..64 字节，首字节须为小写 ASCII 字母（a-z），其余字节仅允许 [a-z0-9_.-]，
// 禁止以 '.' 或 '-' 结尾，且禁止包含连续双点 ".."。
func IsValidServiceName(s string) bool {
	if len(s) == 0 || len(s) > 64 || s[0] < 'a' || s[0] > 'z' || s[len(s)-1] == '.' || s[len(s)-1] == '-' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.') || (c == '.' && s[i-1] == '.') {
			return false
		}
	}
	return true
}

// IsValidCustomScheme 校验非保留自定义资源协议 scheme 名称。
//
// 长度须为 2..32 字节，首字节须为小写 ASCII 字母（a-z），其余字节仅允许 [a-z0-9+.-]（拒绝大写字符），
// 并拒绝 13 个内置/保留协议：http、https、file、data、blob、javascript、ws、wss、plume、plume-plugin-ui、media、artifact、scratch。
func IsValidCustomScheme(s string) bool {
	if len(s) < 2 || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.') {
			return false
		}
	}
	switch s {
	case "http", "https", "file", "data", "blob", "javascript", "ws", "wss",
		"plume", "plume-plugin-ui", "media", "artifact", "scratch":
		return false
	default:
		return true
	}
}

// IsValidDomainPattern 校验 net.fetch 域名或单层通配域名白名单模式。
func IsValidDomainPattern(d string) bool {
	if len(d) == 0 || len(d) > 253 {
		return false
	}
	host := strings.TrimPrefix(d, "*.")
	if host == "" || strings.Contains(host, "*") || !strings.Contains(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			if c := label[i]; !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}

// IsSafeRelativePath 校验相对路径安全（拒绝绝对路径、反斜杠、空段、"."、".."、冒号与控制字符）。
func IsSafeRelativePath(p string) bool {
	if len(p) == 0 || len(p) > 256 || !utf8.ValidString(p) {
		return false
	}
	if p[0] == '/' || p[len(p)-1] == '/' || strings.ContainsAny(p, `\:`) {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// IsSafeRelativeGlob 校验受控相对路径通配模式（拒绝越界段、反斜杠、冒号、控制字符、双星递归及超过 2 层通配段）。
func IsSafeRelativeGlob(pattern string) bool {
	if !IsSafeRelativePath(pattern) || strings.Contains(pattern, "**") {
		return false
	}
	wildSegs := 0
	for _, seg := range strings.Split(pattern, "/") {
		if strings.Contains(seg, "..") {
			return false
		}
		if strings.ContainsAny(seg, "*?[") {
			wildSegs++
			if wildSegs > 2 {
				return false
			}
		}
	}
	return true
}

// IsValidAllowedBinaryName 校验 process.stdio 清单允许的可执行文件名是否合法且非通用 Shell/脚本解释器。
func IsValidAllowedBinaryName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	if !isASCIIAlphaNum(name[0]) || name[len(name)-1] == '.' || strings.Contains(name, "..") {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if !isASCIIAlphaNum(c) && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return !isBannedShellBinary(strings.ToLower(name))
}

func isASCIIAlphaNum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isBannedShellBinary(lower string) bool {
	switch lower {
	case "sh", "bash", "zsh", "fish", "dash", "ksh", "csh", "tcsh",
		"cmd", "cmd.exe", "powershell", "powershell.exe", "pwsh", "pwsh.exe",
		"osascript", "wscript", "wscript.exe", "cscript", "cscript.exe":
		return true
	default:
		return false
	}
}

// IsSupportedTarget 报告 target 是否为 Plume 原生二进制支持的目标平台标识。
func IsSupportedTarget(target string) bool {
	switch target {
	case "darwin-arm64", "darwin-amd64", "windows-amd64", "windows-arm64", "linux-amd64", "linux-arm64":
		return true
	default:
		return false
	}
}

// ExpectedArtifactPath 返回 native-bin 对应目标平台的规范相对产物路径。
func ExpectedArtifactPath(target string) string {
	if strings.HasPrefix(target, "windows-") {
		return "bin/" + target + "/plugin.exe"
	}
	return "bin/" + target + "/plugin"
}

// ValidateHeader 校验外部插件清单头部身份、展示文本与 v2 协议版本区间。
func ValidateHeader(manifestVersion int, id, version, displayName, description string, apiMajor, apiMinMinor, apiMaxMinor uint16) error {
	if manifestVersion != ManifestVersion {
		return fmt.Errorf("manifestVersion must be 2")
	}
	if !IsValidPluginID(id) {
		return fmt.Errorf("invalid plugin id")
	}
	if IsBuiltinNamespace(id) {
		return fmt.Errorf("external plugin must not claim reserved plume.* namespace")
	}
	if !IsValidSemverRelease(version) {
		return fmt.Errorf("version must be three non-negative integers without leading zeros (<= 2^31-1)")
	}
	if !IsValidDisplayText(displayName, 1, 80) {
		return fmt.Errorf("displayName must be 1..80 valid UTF-8 runes without control characters")
	}
	if description != "" && !IsValidDisplayText(description, 1, 512) {
		return fmt.Errorf("description must be 1..512 valid UTF-8 runes without control characters")
	}
	if apiMajor != ProtocolVersion || apiMinMinor > apiMaxMinor {
		return fmt.Errorf("api must target major 2 with minMinor <= maxMinor")
	}
	return nil
}

// ValidateLimits 校验插件并发度（1..8）与内存上限（1..512 MiB）。
func ValidateLimits(maxToolConcurrency, maxMemoryMB int) error {
	if maxToolConcurrency != 0 && (maxToolConcurrency < MinToolConcurrency || maxToolConcurrency > MaxToolConcurrency) {
		return fmt.Errorf("limits.maxToolConcurrency must be in %d..%d", MinToolConcurrency, MaxToolConcurrency)
	}
	if maxMemoryMB != 0 && (maxMemoryMB < 1 || maxMemoryMB > MaxMemoryMB) {
		return fmt.Errorf("limits.maxMemoryMB must be in 1..%d", MaxMemoryMB)
	}
	return nil
}
