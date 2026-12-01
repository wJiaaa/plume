// 基于严格 JSON AST 的版本范围、构建产物、工具定义与 ObjectSpec 节点解码器。
package pluginapi

import (
	"fmt"
)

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
