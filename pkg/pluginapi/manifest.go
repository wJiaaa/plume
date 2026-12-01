// 插件清单 Manifest 及工具/参数 Schema 模型定义、JSON 序列化与严格解析入口 ParseManifest。
package pluginapi

import (
	"encoding/json"
	"fmt"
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
