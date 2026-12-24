// tool_schema.go 实现跨三种协议通用的工具 Schema 本地 $ref 提升至根级 $defs（兼容 Kimi MFJS 等严格端点）。
package llm

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var reUnsafeRefKey = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// HoistLocalRefs 将指向 $defs 以外的本地 JSON Pointer $ref（如 #/definitions/X、#/properties/a）
// 提升复制到根级 $defs 并改写引用路径，原 definitions 条目顺带移除（空则删除）。
// 若 Schema 中不存在需搬迁的本地引用，原样返回入参且不产生额外拷贝。
func HoistLocalRefs(schema map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	refsMap := map[string]bool{}
	collectLocalRefs(schema, refsMap)
	var refs []string
	for ref := range refsMap {
		if _, ok := resolveJSONPointer(schema, ref); ok {
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 {
		return schema
	}
	sort.Strings(refs)

	taken := map[string]bool{}
	if existing, ok := schema["$defs"].(map[string]any); ok {
		for k := range existing {
			taken[k] = true
		}
	}
	keyByRef := make(map[string]string, len(refs))
	for _, ref := range refs {
		last := ref[strings.LastIndex(ref, "/")+1:]
		decoded, ok := decodePointerSegment(last)
		if !ok {
			decoded = ""
		}
		base := reUnsafeRefKey.ReplaceAllString(decoded, "_")
		if base == "" {
			base = "ref"
		}
		key := base
		for n := 2; taken[key]; n++ {
			key = fmt.Sprintf("%s_%d", base, n)
		}
		taken[key] = true
		keyByRef[ref] = key
	}

	root, _ := rewriteLocalRefs(schema, keyByRef).(map[string]any)
	defs := map[string]any{}
	if existing, ok := root["$defs"].(map[string]any); ok {
		for k, v := range existing {
			defs[k] = v
		}
	}
	for _, ref := range refs {
		target, ok := resolveJSONPointer(schema, ref)
		if !ok {
			continue
		}
		defs[keyByRef[ref]] = rewriteLocalRefs(target, keyByRef)
	}
	for _, ref := range refs {
		key := keyByRef[ref]
		rawParts := strings.Split(ref[2:], "/")
		decodedParts := make([]string, len(rawParts))
		valid := true
		for i, seg := range rawParts {
			d, ok := decodePointerSegment(seg)
			if !ok {
				valid = false
				break
			}
			decodedParts[i] = d
		}
		if !valid || len(decodedParts) == 0 {
			continue
		}
		name := decodedParts[len(decodedParts)-1]
		parentPath := decodedParts[:len(decodedParts)-1]
		parentRef := "#"
		if len(parentPath) > 0 {
			enc := make([]string, len(parentPath))
			for i, p := range parentPath {
				enc[i] = encodePointerSegment(p)
			}
			parentRef = "#/" + strings.Join(enc, "/")
		}
		parent, ok := resolveJSONPointer(root, parentRef)
		if !ok {
			continue
		}
		switch p := parent.(type) {
		case map[string]any:
			if len(parentPath) == 1 && parentPath[0] == "definitions" {
				delete(p, name)
			} else {
				p[name] = map[string]any{"$ref": "#/$defs/" + key}
			}
		case []any:
			if idx, err := strconv.Atoi(name); err == nil && idx >= 0 && idx < len(p) {
				p[idx] = map[string]any{"$ref": "#/$defs/" + key}
			}
		}
	}
	if defMap, ok := root["definitions"].(map[string]any); ok && len(defMap) == 0 {
		delete(root, "definitions")
	}
	root["$defs"] = defs
	return root
}

func collectLocalRefs(v any, refs map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		if ref, ok := x["$ref"].(string); ok && strings.HasPrefix(ref, "#/") && !strings.HasPrefix(ref, "#/$defs/") {
			refs[ref] = true
		}
		for _, child := range x {
			collectLocalRefs(child, refs)
		}
	case []any:
		for _, item := range x {
			collectLocalRefs(item, refs)
		}
	}
}

func decodePointerSegment(seg string) (string, bool) {
	unescaped, err := url.PathUnescape(seg)
	if err != nil {
		return "", false
	}
	unescaped = strings.ReplaceAll(unescaped, "~1", "/")
	unescaped = strings.ReplaceAll(unescaped, "~0", "~")
	return unescaped, true
}

func encodePointerSegment(seg string) string {
	seg = strings.ReplaceAll(seg, "~", "~0")
	return strings.ReplaceAll(seg, "/", "~1")
}

func resolveJSONPointer(root any, ref string) (any, bool) {
	if ref == "#" {
		return root, true
	}
	if !strings.HasPrefix(ref, "#/") {
		return nil, false
	}
	at := root
	for _, raw := range strings.Split(ref[2:], "/") {
		seg, ok := decodePointerSegment(raw)
		if !ok {
			return nil, false
		}
		switch node := at.(type) {
		case map[string]any:
			next, exists := node[seg]
			if !exists {
				return nil, false
			}
			at = next
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			at = node[idx]
		default:
			return nil, false
		}
	}
	return at, true
}

func rewriteLocalRefs(v any, keyByRef map[string]string) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, child := range x {
			if k == "$ref" {
				if ref, ok := child.(string); ok {
					if moved, found := keyByRef[ref]; found {
						out[k] = "#/$defs/" + moved
						continue
					}
				}
			}
			out[k] = rewriteLocalRefs(child, keyByRef)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = rewriteLocalRefs(item, keyByRef)
		}
		return out
	default:
		return v
	}
}
