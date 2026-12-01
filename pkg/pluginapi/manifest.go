package pluginapi

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Artifact 描述单个目标平台的原生插件可执行文件及其小写 SHA-256 摘要。
type Artifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// FieldSpec 描述封闭平面对象中单个标量属性的类型定义。
type FieldSpec struct {
	Type string `json:"type"`
}

// ObjectSpec 描述工具入参或出参的封闭平面对象契约。
type ObjectSpec struct {
	Type                 string               `json:"type"`
	Properties           map[string]FieldSpec `json:"properties"`
	Required             []string             `json:"required"`
	AdditionalProperties bool                 `json:"additionalProperties"`
}

// MarshalJSON 确保零值 Properties/Required 序列化为 {} 和 [] 而非 null。
func (s ObjectSpec) MarshalJSON() ([]byte, error) {
	props := s.Properties
	if props == nil {
		props = map[string]FieldSpec{}
	}
	req := s.Required
	if req == nil {
		req = []string{}
	}
	type wireObjectSpec struct {
		Type                 string               `json:"type"`
		Properties           map[string]FieldSpec `json:"properties"`
		Required             []string             `json:"required"`
		AdditionalProperties bool                 `json:"additionalProperties"`
	}
	return json.Marshal(wireObjectSpec{
		Type:                 s.Type,
		Properties:           props,
		Required:             req,
		AdditionalProperties: s.AdditionalProperties,
	})
}

// ToolDef 描述插件声明的单个工具契约。
type ToolDef struct {
	Name         string     `json:"name"`
	Title        string     `json:"title"`
	Description  string     `json:"description"`
	InputSchema  ObjectSpec `json:"inputSchema"`
	OutputSchema ObjectSpec `json:"outputSchema"`
	TimeoutMs    int        `json:"timeoutMs,omitempty"`
}

// Manifest 描述符合 manifest-v1.schema.json 的原生插件清单。
type Manifest struct {
	ManifestVersion int                 `json:"manifestVersion"`
	ID              string              `json:"id"`
	Version         string              `json:"version"`
	DisplayName     string              `json:"displayName"`
	API             VersionRange        `json:"api"`
	Artifacts       map[string]Artifact `json:"artifacts"`
	Tools           []ToolDef           `json:"tools"`
	Hooks           []Hook              `json:"hooks"`
	Capabilities    []Capability        `json:"capabilities"`
}

// MarshalJSON 确保空切片与空映射输出为 [] / {}，符合 v1 schema 非 null 要求。
func (m Manifest) MarshalJSON() ([]byte, error) {
	artifacts := m.Artifacts
	if artifacts == nil {
		artifacts = map[string]Artifact{}
	}
	tools := m.Tools
	if tools == nil {
		tools = []ToolDef{}
	}
	hooks := m.Hooks
	if hooks == nil {
		hooks = []Hook{}
	}
	caps := m.Capabilities
	if caps == nil {
		caps = []Capability{}
	}
	type wireManifest struct {
		ManifestVersion int                 `json:"manifestVersion"`
		ID              string              `json:"id"`
		Version         string              `json:"version"`
		DisplayName     string              `json:"displayName"`
		API             VersionRange        `json:"api"`
		Artifacts       map[string]Artifact `json:"artifacts"`
		Tools           []ToolDef           `json:"tools"`
		Hooks           []Hook              `json:"hooks"`
		Capabilities    []Capability        `json:"capabilities"`
	}
	return json.Marshal(wireManifest{
		ManifestVersion: m.ManifestVersion,
		ID:              m.ID,
		Version:         m.Version,
		DisplayName:     m.DisplayName,
		API:             m.API,
		Artifacts:       artifacts,
		Tools:           tools,
		Hooks:           hooks,
		Capabilities:    caps,
	})
}

// ParseManifest 严格解析外部插件的 manifest.json 原始字节，并执行全部结构与语义校验。
func ParseManifest(raw []byte) (Manifest, error) {
	if len(raw) == 0 {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest is empty")
	}
	if len(raw) > MaxManifestBytes {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest exceeds 64 KiB limit")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil {
		return Manifest{}, NewError(CodeInvalidManifest, err.Error())
	}
	if root.kind != jObject {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest root must be a JSON object")
	}

	requiredTop := map[string]bool{
		"manifestVersion": false,
		"id":              false,
		"version":         false,
		"displayName":     false,
		"api":             false,
		"artifacts":       false,
		"tools":           false,
		"hooks":           false,
		"capabilities":    false,
	}
	for _, f := range root.fields {
		if _, ok := requiredTop[f.key]; !ok {
			return Manifest{}, NewError(CodeInvalidManifest, fmt.Sprintf("unknown manifest field %q", f.key))
		}
		if f.val.kind == jNull {
			return Manifest{}, NewError(CodeInvalidManifest, fmt.Sprintf("manifest field %q must not be null", f.key))
		}
		requiredTop[f.key] = true
	}
	for k, seen := range requiredTop {
		if !seen {
			return Manifest{}, NewError(CodeInvalidManifest, fmt.Sprintf("missing required manifest field %q", k))
		}
	}

	var m Manifest
	mv, err := root.get("manifestVersion").asExactInt64()
	if err != nil || mv != ManifestVersion {
		return Manifest{}, NewError(CodeInvalidManifest, "manifestVersion must be integer 1")
	}
	m.ManifestVersion = int(mv)

	id, err := root.get("id").asString()
	if err != nil {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest id must be a string")
	}
	m.ID = id

	ver, err := root.get("version").asString()
	if err != nil {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest version must be a string")
	}
	m.Version = ver

	dn, err := root.get("displayName").asString()
	if err != nil {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest displayName must be a string")
	}
	m.DisplayName = dn

	apiRange, err := decodeVersionRangeNode(root.get("api"))
	if err != nil {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest api: "+err.Error())
	}
	m.API = apiRange

	artNode := root.get("artifacts")
	if artNode.kind != jObject {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest artifacts must be an object")
	}
	m.Artifacts = make(map[string]Artifact, len(artNode.fields))
	for _, af := range artNode.fields {
		art, err := decodeArtifactNode(af.val)
		if err != nil {
			return Manifest{}, NewError(CodeInvalidManifest, fmt.Sprintf("manifest artifact %q: %s", af.key, err.Error()))
		}
		m.Artifacts[af.key] = art
	}

	toolsNode := root.get("tools")
	if toolsNode.kind != jArray {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest tools must be an array")
	}
	m.Tools = make([]ToolDef, len(toolsNode.elems))
	for i, elem := range toolsNode.elems {
		td, err := decodeToolDefNode(elem)
		if err != nil {
			return Manifest{}, NewError(CodeInvalidManifest, fmt.Sprintf("manifest tools[%d]: %s", i, err.Error()))
		}
		m.Tools[i] = td
	}

	hooksNode := root.get("hooks")
	if hooksNode.kind != jArray {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest hooks must be an array")
	}
	m.Hooks = make([]Hook, len(hooksNode.elems))
	for i, elem := range hooksNode.elems {
		s, err := elem.asString()
		if err != nil {
			return Manifest{}, NewError(CodeInvalidManifest, fmt.Sprintf("manifest hooks[%d] must be a string", i))
		}
		m.Hooks[i] = Hook(s)
	}

	capsNode := root.get("capabilities")
	if capsNode.kind != jArray {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest capabilities must be an array")
	}
	m.Capabilities = make([]Capability, len(capsNode.elems))
	for i, elem := range capsNode.elems {
		s, err := elem.asString()
		if err != nil {
			return Manifest{}, NewError(CodeInvalidManifest, fmt.Sprintf("manifest capabilities[%d] must be a string", i))
		}
		m.Capabilities[i] = Capability(s)
	}

	if err := m.Validate(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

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
		return NewError(CodeInvalidManifest, "capabilities exceeds 5 items")
	}
	seenCaps := make(map[Capability]struct{}, len(m.Capabilities))
	for _, cap := range m.Capabilities {
		if !ValidCapability(cap) {
			return NewError(CodeInvalidManifest, fmt.Sprintf("unsupported capability %q", cap))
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

func decodeVersionRangeNode(n *jsonNode) (VersionRange, error) {
	if n.kind != jObject {
		return VersionRange{}, fmt.Errorf("must be an object")
	}
	req := map[string]bool{"major": false, "minMinor": false, "maxMinor": false}
	for _, f := range n.fields {
		if _, ok := req[f.key]; !ok {
			return VersionRange{}, fmt.Errorf("unknown field %q", f.key)
		}
		if f.val.kind == jNull {
			return VersionRange{}, fmt.Errorf("field %q must not be null", f.key)
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return VersionRange{}, fmt.Errorf("missing required field %q", k)
		}
	}
	maj, err := n.get("major").asExactUint16()
	if err != nil {
		return VersionRange{}, fmt.Errorf("major: %w", err)
	}
	minM, err := n.get("minMinor").asExactUint16()
	if err != nil {
		return VersionRange{}, fmt.Errorf("minMinor: %w", err)
	}
	maxM, err := n.get("maxMinor").asExactUint16()
	if err != nil {
		return VersionRange{}, fmt.Errorf("maxMinor: %w", err)
	}
	return VersionRange{Major: maj, MinMinor: minM, MaxMinor: maxM}, nil
}

func decodeVersionNode(n *jsonNode) (Version, error) {
	if n.kind != jObject {
		return Version{}, fmt.Errorf("must be an object")
	}
	req := map[string]bool{"major": false, "minor": false}
	for _, f := range n.fields {
		if _, ok := req[f.key]; !ok {
			return Version{}, fmt.Errorf("unknown field %q", f.key)
		}
		if f.val.kind == jNull {
			return Version{}, fmt.Errorf("field %q must not be null", f.key)
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return Version{}, fmt.Errorf("missing required field %q", k)
		}
	}
	maj, err := n.get("major").asExactUint16()
	if err != nil {
		return Version{}, fmt.Errorf("major: %w", err)
	}
	minV, err := n.get("minor").asExactUint16()
	if err != nil {
		return Version{}, fmt.Errorf("minor: %w", err)
	}
	return Version{Major: maj, Minor: minV}, nil
}

func decodeArtifactNode(n *jsonNode) (Artifact, error) {
	if n.kind != jObject {
		return Artifact{}, fmt.Errorf("must be an object")
	}
	req := map[string]bool{"path": false, "sha256": false}
	for _, f := range n.fields {
		if _, ok := req[f.key]; !ok {
			return Artifact{}, fmt.Errorf("unknown field %q", f.key)
		}
		if f.val.kind == jNull {
			return Artifact{}, fmt.Errorf("field %q must not be null", f.key)
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return Artifact{}, fmt.Errorf("missing required field %q", k)
		}
	}
	p, err := n.get("path").asString()
	if err != nil {
		return Artifact{}, fmt.Errorf("path must be a string")
	}
	sum, err := n.get("sha256").asString()
	if err != nil {
		return Artifact{}, fmt.Errorf("sha256 must be a string")
	}
	return Artifact{Path: p, SHA256: sum}, nil
}

func decodeToolDefNode(n *jsonNode) (ToolDef, error) {
	if n.kind != jObject {
		return ToolDef{}, fmt.Errorf("must be an object")
	}
	allowed := map[string]bool{
		"name":         false,
		"title":        false,
		"description":  false,
		"inputSchema":  false,
		"outputSchema": false,
		"timeoutMs":    false,
	}
	for _, f := range n.fields {
		if _, ok := allowed[f.key]; !ok {
			return ToolDef{}, fmt.Errorf("unknown field %q", f.key)
		}
		if f.val.kind == jNull {
			return ToolDef{}, fmt.Errorf("field %q must not be null", f.key)
		}
		allowed[f.key] = true
	}
	for _, k := range []string{"name", "title", "description", "inputSchema", "outputSchema"} {
		if !allowed[k] {
			return ToolDef{}, fmt.Errorf("missing required field %q", k)
		}
	}
	var td ToolDef
	var err error
	if td.Name, err = n.get("name").asString(); err != nil {
		return ToolDef{}, fmt.Errorf("name must be a string")
	}
	if td.Title, err = n.get("title").asString(); err != nil {
		return ToolDef{}, fmt.Errorf("title must be a string")
	}
	if td.Description, err = n.get("description").asString(); err != nil {
		return ToolDef{}, fmt.Errorf("description must be a string")
	}
	if td.InputSchema, err = decodeObjectSpecNode(n.get("inputSchema")); err != nil {
		return ToolDef{}, fmt.Errorf("inputSchema: %w", err)
	}
	if td.OutputSchema, err = decodeObjectSpecNode(n.get("outputSchema")); err != nil {
		return ToolDef{}, fmt.Errorf("outputSchema: %w", err)
	}
	if tn := n.get("timeoutMs"); tn != nil {
		v, err := tn.asExactInt64()
		if err != nil || v < MinToolTimeoutMs || v > MaxTimeoutMs {
			return ToolDef{}, fmt.Errorf("timeoutMs must be integer in 50..30000")
		}
		td.TimeoutMs = int(v)
	}
	return td, nil
}

func decodeObjectSpecNode(n *jsonNode) (ObjectSpec, error) {
	if n.kind != jObject {
		return ObjectSpec{}, fmt.Errorf("must be an object")
	}
	req := map[string]bool{
		"type":                 false,
		"properties":           false,
		"required":             false,
		"additionalProperties": false,
	}
	for _, f := range n.fields {
		if _, ok := req[f.key]; !ok {
			return ObjectSpec{}, fmt.Errorf("unknown field %q", f.key)
		}
		if f.val.kind == jNull {
			return ObjectSpec{}, fmt.Errorf("field %q must not be null", f.key)
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return ObjectSpec{}, fmt.Errorf("missing required field %q", k)
		}
	}
	tp, err := n.get("type").asString()
	if err != nil || tp != "object" {
		return ObjectSpec{}, fmt.Errorf("type must be \"object\"")
	}
	ap, err := n.get("additionalProperties").asBool()
	if err != nil || ap {
		return ObjectSpec{}, fmt.Errorf("additionalProperties must be false")
	}
	propsNode := n.get("properties")
	if propsNode.kind != jObject {
		return ObjectSpec{}, fmt.Errorf("properties must be an object")
	}
	props := make(map[string]FieldSpec, len(propsNode.fields))
	for _, pf := range propsNode.fields {
		if pf.val.kind != jObject {
			return ObjectSpec{}, fmt.Errorf("property %q spec must be an object", pf.key)
		}
		if len(pf.val.fields) != 1 || pf.val.fields[0].key != "type" {
			return ObjectSpec{}, fmt.Errorf("property %q spec must only contain \"type\"", pf.key)
		}
		ft, err := pf.val.fields[0].val.asString()
		if err != nil {
			return ObjectSpec{}, fmt.Errorf("property %q type must be a string", pf.key)
		}
		props[pf.key] = FieldSpec{Type: ft}
	}
	reqNode := n.get("required")
	if reqNode.kind != jArray {
		return ObjectSpec{}, fmt.Errorf("required must be an array")
	}
	required := make([]string, len(reqNode.elems))
	for i, elem := range reqNode.elems {
		rs, err := elem.asString()
		if err != nil {
			return ObjectSpec{}, fmt.Errorf("required[%d] must be a string", i)
		}
		required[i] = rs
	}
	return ObjectSpec{
		Type:                 tp,
		Properties:           props,
		Required:             required,
		AdditionalProperties: ap,
	}, nil
}

// --- 严格 RFC 8259 JSON 解析器（拒绝无效 UTF-8、重复键、尾随值、孤立代理、深度 > maxDepth、非精确整数） ---

type jKind uint8

const (
	jNull jKind = iota
	jBool
	jNumber
	jString
	jArray
	jObject
)

type jsonField struct {
	key string
	val *jsonNode
}

type jsonNode struct {
	kind   jKind
	boolV  bool
	strV   string
	numRaw string
	isInt  bool
	elems  []*jsonNode
	fields []jsonField
	index  map[string]int
	raw    []byte
}

func (n *jsonNode) get(key string) *jsonNode {
	if n == nil || n.kind != jObject {
		return nil
	}
	i, ok := n.index[key]
	if !ok {
		return nil
	}
	return n.fields[i].val
}

func (n *jsonNode) asString() (string, error) {
	if n == nil || n.kind != jString {
		return "", fmt.Errorf("expected string")
	}
	return n.strV, nil
}

func (n *jsonNode) asBool() (bool, error) {
	if n == nil || n.kind != jBool {
		return false, fmt.Errorf("expected boolean")
	}
	return n.boolV, nil
}

func (n *jsonNode) asExactInt64() (int64, error) {
	if n == nil || n.kind != jNumber || !n.isInt {
		return 0, fmt.Errorf("expected exact decimal integer")
	}
	v, err := strconv.ParseInt(n.numRaw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("integer out of range")
	}
	return v, nil
}

func (n *jsonNode) asExactUint16() (uint16, error) {
	v, err := n.asExactInt64()
	if err != nil || v < 0 || v > math.MaxUint16 {
		return 0, fmt.Errorf("expected uint16 integer")
	}
	return uint16(v), nil
}

func (n *jsonNode) asExactUint64() (uint64, error) {
	if n == nil || n.kind != jNumber || !n.isInt || strings.HasPrefix(n.numRaw, "-") {
		return 0, fmt.Errorf("expected non-negative exact integer")
	}
	v, err := strconv.ParseUint(n.numRaw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("uint64 out of range")
	}
	return v, nil
}

type strictJSONParser struct {
	src      []byte
	pos      int
	maxDepth int
}

func parseStrictJSON(src []byte, maxDepth int) (*jsonNode, error) {
	if !utf8.Valid(src) {
		return nil, fmt.Errorf("input is not valid UTF-8")
	}
	p := &strictJSONParser{src: src, maxDepth: maxDepth}
	p.skipWS()
	if p.pos >= len(p.src) {
		return nil, fmt.Errorf("empty JSON input")
	}
	node, err := p.parseValue(0)
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if p.pos != len(p.src) {
		return nil, fmt.Errorf("unexpected trailing data after JSON value")
	}
	return node, nil
}

func (p *strictJSONParser) skipWS() {
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *strictJSONParser) parseValue(depth int) (*jsonNode, error) {
	p.skipWS()
	if p.pos >= len(p.src) {
		return nil, fmt.Errorf("unexpected end of JSON input")
	}
	switch p.src[p.pos] {
	case '{':
		return p.parseObject(depth + 1)
	case '[':
		return p.parseArray(depth + 1)
	case '"':
		return p.parseStringNode()
	case 't':
		return p.parseLiteral("true", &jsonNode{kind: jBool, boolV: true})
	case 'f':
		return p.parseLiteral("false", &jsonNode{kind: jBool, boolV: false})
	case 'n':
		return p.parseLiteral("null", &jsonNode{kind: jNull})
	default:
		if p.src[p.pos] == '-' || (p.src[p.pos] >= '0' && p.src[p.pos] <= '9') {
			return p.parseNumber()
		}
		return nil, fmt.Errorf("invalid JSON token at offset %d", p.pos)
	}
}

func (p *strictJSONParser) parseLiteral(lit string, node *jsonNode) (*jsonNode, error) {
	start := p.pos
	if p.pos+len(lit) > len(p.src) || string(p.src[p.pos:p.pos+len(lit)]) != lit {
		return nil, fmt.Errorf("invalid literal at offset %d", p.pos)
	}
	p.pos += len(lit)
	node.raw = p.src[start:p.pos]
	return node, nil
}

func (p *strictJSONParser) parseObject(depth int) (*jsonNode, error) {
	if depth > p.maxDepth {
		return nil, fmt.Errorf("JSON nesting depth exceeds %d", p.maxDepth)
	}
	start := p.pos
	p.pos++ // '{'
	p.skipWS()
	node := &jsonNode{
		kind:  jObject,
		index: make(map[string]int),
	}
	if p.pos < len(p.src) && p.src[p.pos] == '}' {
		p.pos++
		node.raw = p.src[start:p.pos]
		return node, nil
	}
	for {
		p.skipWS()
		if p.pos >= len(p.src) || p.src[p.pos] != '"' {
			return nil, fmt.Errorf("expected object key string at offset %d", p.pos)
		}
		key, err := p.parseString()
		if err != nil {
			return nil, err
		}
		if _, dup := node.index[key]; dup {
			return nil, fmt.Errorf("duplicate JSON object key %q", key)
		}
		p.skipWS()
		if p.pos >= len(p.src) || p.src[p.pos] != ':' {
			return nil, fmt.Errorf("expected ':' after key at offset %d", p.pos)
		}
		p.pos++
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		node.index[key] = len(node.fields)
		node.fields = append(node.fields, jsonField{key: key, val: val})
		p.skipWS()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated JSON object")
		}
		if p.src[p.pos] == '}' {
			p.pos++
			node.raw = p.src[start:p.pos]
			return node, nil
		}
		if p.src[p.pos] != ',' {
			return nil, fmt.Errorf("expected ',' or '}' in object at offset %d", p.pos)
		}
		p.pos++
	}
}

func (p *strictJSONParser) parseArray(depth int) (*jsonNode, error) {
	if depth > p.maxDepth {
		return nil, fmt.Errorf("JSON nesting depth exceeds %d", p.maxDepth)
	}
	start := p.pos
	p.pos++ // '['
	p.skipWS()
	node := &jsonNode{kind: jArray}
	if p.pos < len(p.src) && p.src[p.pos] == ']' {
		p.pos++
		node.raw = p.src[start:p.pos]
		return node, nil
	}
	for {
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		node.elems = append(node.elems, val)
		p.skipWS()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated JSON array")
		}
		if p.src[p.pos] == ']' {
			p.pos++
			node.raw = p.src[start:p.pos]
			return node, nil
		}
		if p.src[p.pos] != ',' {
			return nil, fmt.Errorf("expected ',' or ']' in array at offset %d", p.pos)
		}
		p.pos++
	}
}

func (p *strictJSONParser) parseStringNode() (*jsonNode, error) {
	start := p.pos
	s, err := p.parseString()
	if err != nil {
		return nil, err
	}
	return &jsonNode{kind: jString, strV: s, raw: p.src[start:p.pos]}, nil
}

func (p *strictJSONParser) parseString() (string, error) {
	if p.pos >= len(p.src) || p.src[p.pos] != '"' {
		return "", fmt.Errorf("expected '\"' at offset %d", p.pos)
	}
	p.pos++
	var b strings.Builder
	segStart := p.pos
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '"' {
			if b.Len() == 0 {
				s := string(p.src[segStart:p.pos])
				p.pos++
				return s, nil
			}
			b.Write(p.src[segStart:p.pos])
			p.pos++
			return b.String(), nil
		}
		if c < 0x20 {
			return "", fmt.Errorf("unescaped control character in JSON string at offset %d", p.pos)
		}
		if c == '\\' {
			b.Write(p.src[segStart:p.pos])
			p.pos++
			if p.pos >= len(p.src) {
				return "", fmt.Errorf("unterminated escape sequence in JSON string")
			}
			esc := p.src[p.pos]
			p.pos++
			switch esc {
			case '"', '\\', '/':
				b.WriteByte(esc)
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'u':
				u1, err := p.parseHex4()
				if err != nil {
					return "", err
				}
				if utf16.IsSurrogate(rune(u1)) {
					if u1 < 0xD800 || u1 > 0xDBFF {
						return "", fmt.Errorf("unexpected lone low UTF-16 surrogate")
					}
					if p.pos+2 > len(p.src) || p.src[p.pos] != '\\' || p.src[p.pos+1] != 'u' {
						return "", fmt.Errorf("unpaired high UTF-16 surrogate")
					}
					p.pos += 2
					u2, err := p.parseHex4()
					if err != nil {
						return "", err
					}
					if u2 < 0xDC00 || u2 > 0xDFFF {
						return "", fmt.Errorf("invalid low UTF-16 surrogate")
					}
					b.WriteRune(utf16.DecodeRune(rune(u1), rune(u2)))
				} else {
					b.WriteRune(rune(u1))
				}
			default:
				return "", fmt.Errorf("invalid escape sequence \\%c", esc)
			}
			segStart = p.pos
			continue
		}
		p.pos++
	}
	return "", fmt.Errorf("unterminated JSON string")
}

func (p *strictJSONParser) parseHex4() (uint16, error) {
	if p.pos+4 > len(p.src) {
		return 0, fmt.Errorf("truncated \\uXXXX escape")
	}
	var val uint16
	for i := 0; i < 4; i++ {
		c := p.src[p.pos+i]
		var d uint16
		switch {
		case c >= '0' && c <= '9':
			d = uint16(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint16(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			d = uint16(c - 'A' + 10)
		default:
			return 0, fmt.Errorf("invalid hex digit in \\uXXXX escape")
		}
		val = (val << 4) | d
	}
	p.pos += 4
	return val, nil
}

func (p *strictJSONParser) parseNumber() (*jsonNode, error) {
	start := p.pos
	if p.src[p.pos] == '-' {
		p.pos++
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("invalid number at offset %d", start)
		}
	}
	if p.src[p.pos] == '0' {
		p.pos++
		if p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			return nil, fmt.Errorf("leading zero in JSON number at offset %d", start)
		}
	} else if p.src[p.pos] >= '1' && p.src[p.pos] <= '9' {
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
		}
	} else {
		return nil, fmt.Errorf("invalid number at offset %d", start)
	}
	isInt := true
	if p.pos < len(p.src) && p.src[p.pos] == '.' {
		isInt = false
		p.pos++
		if p.pos >= len(p.src) || p.src[p.pos] < '0' || p.src[p.pos] > '9' {
			return nil, fmt.Errorf("invalid fraction in JSON number at offset %d", start)
		}
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
		}
	}
	if p.pos < len(p.src) && (p.src[p.pos] == 'e' || p.src[p.pos] == 'E') {
		isInt = false
		p.pos++
		if p.pos < len(p.src) && (p.src[p.pos] == '+' || p.src[p.pos] == '-') {
			p.pos++
		}
		if p.pos >= len(p.src) || p.src[p.pos] < '0' || p.src[p.pos] > '9' {
			return nil, fmt.Errorf("invalid exponent in JSON number at offset %d", start)
		}
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
		}
	}
	raw := p.src[start:p.pos]
	return &jsonNode{
		kind:   jNumber,
		numRaw: string(raw),
		isInt:  isInt,
		raw:    raw,
	}, nil
}
