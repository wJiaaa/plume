// engine_cap.go 实现 Plume v2.2 外部引擎声明、能力白名单与 process.stdio SearchHints 的纯函数校验。
package manifestcheck

import (
	"fmt"
	"strings"
)

// IsValidEngineModelMode 报告 m 是否为合法的外部引擎模型来源模式枚举。
func IsValidEngineModelMode(m string) bool {
	return m == "own_models" || m == "host_models"
}

// IsValidEngineApprovalGranularity 报告 g 是否为合法的引擎审批粒度枚举。
func IsValidEngineApprovalGranularity(g string) bool {
	return g == "step" || g == "turn_only" || g == "readonly_only"
}

// IsValidEngineNativeToolGroup 报告 g 是否属于 8 组原生工具白名单之一。
func IsValidEngineNativeToolGroup(g string) bool {
	switch g {
	case "fs", "shell", "search", "monitor", "subagents", "web", "interaction", "schedule":
		return true
	default:
		return false
	}
}

// CheckEngine 校验单条 v2.2 外部引擎声明（身份、图标、模型模式、审批粒度与原生工具组白名单）。
func CheckEngine(id, displayName, description, icon, modelMode, approvalGranularity string, nativeTools []string, seen map[string]struct{}) error {
	if !IsValidTagName(id) {
		return fmt.Errorf("invalid engine id %q", id)
	}
	// 因为宿主路由 AgentID 会把非字母数字字符折叠为单连字符并裁去首尾连字符，所以按规范化 slug 判重，
	// 防止同插件内 foo_bar 与 foo-bar 或 foo_ 与 foo 映射为同一 AgentID。
	slug := canonicalEngineSlug(id)
	if _, dup := seen[slug]; dup {
		return fmt.Errorf("duplicate or colliding engine id %q (normalized %q)", id, slug)
	}
	seen[slug] = struct{}{}
	if !IsValidDisplayText(displayName, 1, 80) || (description != "" && !IsValidDisplayText(description, 1, 256)) {
		return fmt.Errorf("engine %q displayName or description invalid", id)
	}
	if icon != "" && !IsValidDisplayText(icon, 1, 64) {
		return fmt.Errorf("engine %q icon invalid", id)
	}
	if modelMode != "" && !IsValidEngineModelMode(modelMode) {
		return fmt.Errorf("engine %q has invalid modelMode %q", id, modelMode)
	}
	if approvalGranularity != "" && !IsValidEngineApprovalGranularity(approvalGranularity) {
		return fmt.Errorf("engine %q has invalid capabilities.approvalGranularity %q", id, approvalGranularity)
	}
	if len(nativeTools) > MaxEngineNativeTools {
		return fmt.Errorf("engine %q nativeTools exceeds %d items", id, MaxEngineNativeTools)
	}
	seenTools := make(map[string]struct{}, len(nativeTools))
	for _, grp := range nativeTools {
		if !IsValidEngineNativeToolGroup(grp) {
			return fmt.Errorf("engine %q has unsupported nativeTools group %q", id, grp)
		}
		if _, dup := seenTools[grp]; dup {
			return fmt.Errorf("engine %q has duplicate nativeTools group %q", id, grp)
		}
		seenTools[grp] = struct{}{}
	}
	return nil
}

func canonicalEngineSlug(raw string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if b.Len() > 0 && !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// IsValidSearchHintRoot 报告 root 是否属于 process.stdio 搜索提示的 7 大根锚点白名单。
func IsValidSearchHintRoot(root string) bool {
	switch root {
	case "HOME", "PATH", "APPLICATIONS", "LOCALAPPDATA", "PROGRAMFILES", "OPT", "USR_LOCAL":
		return true
	default:
		return false
	}
}

// ValidateSearchHint 校验单条可执行文件搜索提示的根锚点、相对子路径、受控通配与目标 OS 过滤。
func ValidateSearchHint(root, subpath, glob, targetOS string) error {
	if !IsValidSearchHintRoot(root) {
		return fmt.Errorf("unsupported searchHint root %q", root)
	}
	if targetOS != "" && targetOS != "darwin" && targetOS != "linux" && targetOS != "windows" {
		return fmt.Errorf("unsupported searchHint os %q", targetOS)
	}
	if root != "PATH" && subpath == "" && glob == "" {
		return fmt.Errorf("searchHint with root %q requires subpath or glob", root)
	}
	if subpath != "" {
		if !IsSafeRelativePath(subpath) || strings.ContainsAny(subpath, "*?[]") {
			return fmt.Errorf("invalid searchHint subpath %q", subpath)
		}
	}
	if glob != "" && !IsSafeRelativeGlob(glob) {
		return fmt.Errorf("invalid searchHint glob %q", glob)
	}
	return nil
}

// CheckCapabilityGrant 校验单条能力声明的作用域、域名白名单与 process.stdio 可执行文件白名单。
func CheckCapabilityGrant(name string, validCap bool, scope, reason string, domains, binaries []string, hasSearchHints bool, hintCount int, seen map[string]struct{}) error {
	if !validCap {
		return fmt.Errorf("unsupported capability %q", name)
	}
	if _, dup := seen[name]; dup {
		return fmt.Errorf("duplicate capability %q", name)
	}
	seen[name] = struct{}{}
	if (scope != "" && !IsValidDisplayText(scope, 1, 128)) || (reason != "" && !IsValidDisplayText(reason, 1, 256)) {
		return fmt.Errorf("capability %q scope or reason invalid", name)
	}
	if name == "net.fetch" {
		if len(domains) == 0 || len(domains) > 64 {
			return fmt.Errorf("net.fetch capability requires 1..64 domains")
		}
		for _, d := range domains {
			if !IsValidDomainPattern(d) {
				return fmt.Errorf("invalid net.fetch domain %q", d)
			}
		}
	} else if len(domains) > 0 {
		return fmt.Errorf("capability %q must not declare domains", name)
	}
	if name != "process.stdio" {
		if binaries != nil {
			return fmt.Errorf("capability %q must not declare binaries", name)
		}
		if hasSearchHints {
			return fmt.Errorf("capability %q must not declare searchHints", name)
		}
		return nil
	}
	if len(binaries) == 0 || len(binaries) > MaxBinariesPerCap {
		return fmt.Errorf("process.stdio capability requires 1..%d binaries", MaxBinariesPerCap)
	}
	seenBins := make(map[string]struct{}, len(binaries))
	for _, bin := range binaries {
		if !IsValidAllowedBinaryName(bin) {
			return fmt.Errorf("invalid process.stdio binary %q", bin)
		}
		key := strings.ToLower(bin)
		if _, dup := seenBins[key]; dup {
			return fmt.Errorf("duplicate process.stdio binary %q", bin)
		}
		seenBins[key] = struct{}{}
	}
	if hintCount > MaxSearchHintsPerCap {
		return fmt.Errorf("process.stdio capability searchHints exceeds %d items", MaxSearchHintsPerCap)
	}
	return nil
}
