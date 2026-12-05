// 插件清单、ObjectSpec 参数契约、插件 ID、Semver 与目标平台校验逻辑。
package pluginapi

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Validate 校验外部插件清单的全部结构与语义规则（禁止占用 plume.* 命名空间，且必须至少声明一个合法平台二进制）。
func (m Manifest) Validate() error {
	return m.validate(false)
}

// ValidateBuiltin 校验内置插件清单（允许使用保留的 plume.* 命名空间且允许 artifacts 为空，其余校验与外部清单完全一致）。
func (m Manifest) ValidateBuiltin() error {
	return m.validate(true)
}

func (m Manifest) validate(allowBuiltin bool) error {
	if m.ManifestVersion != ManifestVersion {
		return NewError(CodeInvalidManifest, "manifestVersion must be 1")
	}
	if !isValidPluginID(m.ID) {
		return NewError(CodeInvalidManifest, "invalid plugin id")
	}
	if !allowBuiltin && IsBuiltinNamespace(m.ID) {
		return NewError(CodeInvalidManifest, "external plugin must not claim reserved plume.* namespace")
	}
	if !isValidSemverRelease(m.Version) {
		return NewError(CodeInvalidManifest, "version must be three non-negative integers without leading zeros (<= 2^31-1)")
	}
	if !isValidDisplayText(m.DisplayName, 1, 80) {
		return NewError(CodeInvalidManifest, "displayName must be 1..80 valid UTF-8 runes without control characters")
	}
	if m.API.Major != 1 {
		return NewError(CodeInvalidManifest, "api.major must be 1")
	}
	if m.API.MinMinor > m.API.MaxMinor {
		return NewError(CodeInvalidManifest, "api.minMinor must not exceed api.maxMinor")
	}

	if !allowBuiltin {
		if len(m.Artifacts) < 1 || len(m.Artifacts) > 6 {
			return NewError(CodeInvalidManifest, "artifacts must declare 1..6 platform entries")
		}
	} else if len(m.Artifacts) > 6 {
		return NewError(CodeInvalidManifest, "artifacts must not exceed 6 platform entries")
	}
	for target, art := range m.Artifacts {
		if !isSupportedTarget(target) {
			return NewError(CodeInvalidManifest, fmt.Sprintf("unsupported artifact target %q", target))
		}
		expectedPath := expectedArtifactPath(target)
		if art.Path != expectedPath {
			return NewError(CodeInvalidManifest, fmt.Sprintf("artifact %q path must be %q", target, expectedPath))
		}
		if !isLowerHex(art.SHA256, 64) {
			return NewError(CodeInvalidManifest, fmt.Sprintf("artifact %q sha256 must be 64 lowercase hex chars", target))
		}
	}

	if len(m.Tools) > MaxToolsPerManifest {
		return NewError(CodeInvalidManifest, "tools exceeds 32 items")
	}
	seenTools := make(map[string]struct{}, len(m.Tools))
	for i, td := range m.Tools {
		if !IsValidLocalName(td.Name) {
			return NewError(CodeInvalidManifest, fmt.Sprintf("tools[%d] has invalid local name", i))
		}
		if _, dup := seenTools[td.Name]; dup {
			return NewError(CodeInvalidManifest, fmt.Sprintf("duplicate tool name %q", td.Name))
		}
		seenTools[td.Name] = struct{}{}
		if !isValidDisplayText(td.Title, 1, 80) {
			return NewError(CodeInvalidManifest, fmt.Sprintf("tool %q title must be 1..80 valid UTF-8 runes", td.Name))
		}
		if !isValidDisplayText(td.Description, 1, 512) {
			return NewError(CodeInvalidManifest, fmt.Sprintf("tool %q description must be 1..512 valid UTF-8 runes", td.Name))
		}
		if err := td.InputSchema.Validate(); err != nil {
			return NewError(CodeInvalidManifest, fmt.Sprintf("tool %q inputSchema: %s", td.Name, err.Error()))
		}
		if err := td.OutputSchema.Validate(); err != nil {
			return NewError(CodeInvalidManifest, fmt.Sprintf("tool %q outputSchema: %s", td.Name, err.Error()))
		}
		if td.TimeoutMs != 0 && (td.TimeoutMs < MinToolTimeoutMs || td.TimeoutMs > MaxTimeoutMs) {
			return NewError(CodeInvalidManifest, fmt.Sprintf("tool %q timeoutMs must be 50..30000", td.Name))
		}
	}

	if len(m.Hooks) > MaxHooksPerManifest {
		return NewError(CodeInvalidManifest, "hooks exceeds 3 items")
	}
	seenHooks := make(map[Hook]struct{}, len(m.Hooks))
	for _, h := range m.Hooks {
		if !ValidHook(h) {
			return NewError(CodeInvalidManifest, fmt.Sprintf("unsupported hook %q", h))
		}
		if _, dup := seenHooks[h]; dup {
			return NewError(CodeInvalidManifest, fmt.Sprintf("duplicate hook %q", h))
		}
		seenHooks[h] = struct{}{}
	}

	if len(m.Capabilities) > MaxCapabilitiesPerManifest {
		return NewError(CodeInvalidManifest, fmt.Sprintf("capabilities exceeds %d items", MaxCapabilitiesPerManifest))
	}
	seenCaps := make(map[Capability]struct{}, len(m.Capabilities))
	for _, cap := range m.Capabilities {
		if !ValidCapability(cap) {
			return NewError(CodeInvalidManifest, fmt.Sprintf("unsupported capability %q", cap))
		}
		if (cap == CapSessionObserveAll || cap == CapSessionManage) && m.API.MaxMinor < 1 {
			return NewError(CodeInvalidManifest, fmt.Sprintf("capability %q requires api.maxMinor >= 1", cap))
		}
		if _, dup := seenCaps[cap]; dup {
			return NewError(CodeInvalidManifest, fmt.Sprintf("duplicate capability %q", cap))
		}
		seenCaps[cap] = struct{}{}
	}
	return nil
}

// Validate 校验封闭平面对象 Schema 定义本身。
func (s ObjectSpec) Validate() error {
	if s.Type != "object" {
		return NewError(CodeInvalidManifest, "objectSpec type must be \"object\"")
	}
	if s.AdditionalProperties {
		return NewError(CodeInvalidManifest, "objectSpec additionalProperties must be false")
	}
	if len(s.Properties) > MaxObjectProperties {
		return NewError(CodeInvalidManifest, "objectSpec properties exceeds 32 items")
	}
	for name, spec := range s.Properties {
		if !IsValidLocalName(name) {
			return NewError(CodeInvalidManifest, fmt.Sprintf("invalid property name %q", name))
		}
		switch spec.Type {
		case "string", "boolean", "integer":
		default:
			return NewError(CodeInvalidManifest, fmt.Sprintf("property %q has unsupported scalar type %q", name, spec.Type))
		}
	}
	if len(s.Required) > MaxObjectProperties {
		return NewError(CodeInvalidManifest, "objectSpec required exceeds 32 items")
	}
	seenReq := make(map[string]struct{}, len(s.Required))
	for _, req := range s.Required {
		if !IsValidLocalName(req) {
			return NewError(CodeInvalidManifest, fmt.Sprintf("invalid required property name %q", req))
		}
		if _, dup := seenReq[req]; dup {
			return NewError(CodeInvalidManifest, fmt.Sprintf("duplicate required property %q", req))
		}
		seenReq[req] = struct{}{}
		if _, ok := s.Properties[req]; !ok {
			return NewError(CodeInvalidManifest, fmt.Sprintf("required property %q is not declared in properties", req))
		}
	}
	return nil
}

// ValidateValue 严格校验原始 JSON 对象是否满足封闭平面对象 Schema 约束。
// 分配前校验长度（<=64 KiB），拒绝重复键、无效 UTF-8、尾随值、深度>16、未知属性、嵌套对象/数组与非精确整数。
func (s ObjectSpec) ValidateValue(raw json.RawMessage) error {
	if err := s.Validate(); err != nil {
		return NewError(CodeInvalidArgument, err.Error())
	}
	if len(raw) == 0 {
		return NewError(CodeInvalidArgument, "value is empty")
	}
	if len(raw) > MaxToolPayloadBytes {
		return NewError(CodeInvalidArgument, "value exceeds 64 KiB limit")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil {
		return NewError(CodeInvalidArgument, err.Error())
	}
	if root.kind != jObject {
		return NewError(CodeInvalidArgument, "value must be a JSON object")
	}
	seen := make(map[string]struct{}, len(root.fields))
	for _, f := range root.fields {
		spec, ok := s.Properties[f.key]
		if !ok {
			return NewError(CodeInvalidArgument, fmt.Sprintf("unexpected property %q", f.key))
		}
		seen[f.key] = struct{}{}
		switch spec.Type {
		case "string":
			sv, err := f.val.asString()
			if err != nil {
				return NewError(CodeInvalidArgument, fmt.Sprintf("property %q must be a string", f.key))
			}
			if utf8.RuneCountInString(sv) > MaxStringFieldRunes {
				return NewError(CodeInvalidArgument, fmt.Sprintf("property %q exceeds 4096 runes", f.key))
			}
		case "boolean":
			if f.val.kind != jBool {
				return NewError(CodeInvalidArgument, fmt.Sprintf("property %q must be a boolean", f.key))
			}
		case "integer":
			iv, err := f.val.asExactInt64()
			if err != nil {
				return NewError(CodeInvalidArgument, fmt.Sprintf("property %q must be an exact decimal integer", f.key))
			}
			if iv < MinSafeInt || iv > MaxSafeInt {
				return NewError(CodeInvalidArgument, fmt.Sprintf("property %q integer out of safe range", f.key))
			}
		default:
			return NewError(CodeInvalidArgument, fmt.Sprintf("unsupported schema type for %q", f.key))
		}
	}
	for _, req := range s.Required {
		if _, ok := seen[req]; !ok {
			return NewError(CodeInvalidArgument, fmt.Sprintf("missing required property %q", req))
		}
	}
	return nil
}

// IsValidLocalName 校验工具名与属性名是否符合 ^[a-z][a-z0-9_]{0,31}$。
func IsValidLocalName(s string) bool {
	if len(s) == 0 || len(s) > 32 {
		return false
	}
	if s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func isValidPluginID(s string) bool {
	if len(s) < 3 || len(s) > 96 {
		return false
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return false
	}
	for _, seg := range parts {
		if len(seg) == 0 {
			return false
		}
		if seg[0] < 'a' || seg[0] > 'z' {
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

func isValidSemverRelease(s string) bool {
	if len(s) == 0 || len(s) > 35 {
		return false
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if len(p) == 0 {
			return false
		}
		if len(p) > 1 && p[0] == '0' {
			return false
		}
		for i := 0; i < len(p); i++ {
			if p[i] < '0' || p[i] > '9' {
				return false
			}
		}
		v, err := strconv.ParseUint(p, 10, 64)
		if err != nil || v > math.MaxInt32 {
			return false
		}
	}
	return true
}

func isSupportedTarget(target string) bool {
	switch target {
	case "darwin-arm64", "darwin-amd64",
		"windows-amd64", "windows-arm64",
		"linux-amd64", "linux-arm64":
		return true
	default:
		return false
	}
}

func expectedArtifactPath(target string) string {
	if strings.HasPrefix(target, "windows-") {
		return "bin/" + target + "/plugin.exe"
	}
	return "bin/" + target + "/plugin"
}

func isLowerHex(s string, wantLen int) bool {
	if len(s) != wantLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isValidDisplayText(s string, minRunes, maxRunes int) bool {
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
