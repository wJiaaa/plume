// result_mapper.go 负责将外部插件返回的 pluginapi.ToolResult、MediaRef、结构化错误与 JSON Schema
// 安全转换为 core/agent.ToolOutput 与 core/llm 数据结构。
package agentbridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

const maxInlineDataImageBytes = 5 * 1024 * 1024

func mapInvokeError(qualifiedName string, err error) agent.ToolOutput {
	var perr *pluginapi.Error
	if errors.As(err, &perr) && perr != nil {
		msg := perr.Error()
		switch perr.Code {
		case pluginapi.CodeCancelled:
			return agent.ToolOutput{
				Content: msg,
				IsError: true,
				Status:  "stopped",
				Summary: fmt.Sprintf("%s: stopped", qualifiedName),
			}
		case pluginapi.CodePermissionDenied:
			return agent.ToolOutput{
				Content: msg,
				IsError: true,
				Status:  "denied",
				Summary: fmt.Sprintf("%s: permission denied", qualifiedName),
			}
		default:
			if perr.Retryable && perr.RetryAfterMs > 0 {
				msg = fmt.Sprintf("%s (retryable after %dms)", msg, perr.RetryAfterMs)
			}
			return agent.ToolOutput{
				Content: msg,
				IsError: true,
				Summary: fmt.Sprintf("%s: %s", qualifiedName, perr.Code),
			}
		}
	}
	if errors.Is(err, context.Canceled) {
		return agent.ToolOutput{
			Content: err.Error(),
			IsError: true,
			Status:  "stopped",
			Summary: fmt.Sprintf("%s: stopped", qualifiedName),
		}
	}
	return agent.ToolOutput{
		Content: err.Error(),
		IsError: true,
		Summary: fmt.Sprintf("%s: failed", qualifiedName),
	}
}

func mapToolResult(res pluginapi.ToolResult) agent.ToolOutput {
	content := res.Content
	if strings.TrimSpace(content) == "" {
		if rawOut := compactRawJSON(res.Output); rawOut != "" && rawOut != "null" {
			content = rawOut
		}
	}

	var images []llm.Content
	var notes []string
	for _, ref := range res.Images {
		if img, note, ok := mapMediaRef(ref); ok {
			images = append(images, img)
		} else if note != "" {
			notes = append(notes, note)
		}
	}
	for _, ref := range res.ShownImages {
		if note := formatImageNote("shown image", ref); note != "" {
			notes = append(notes, note)
		}
	}
	if len(notes) > 0 {
		joinedNotes := strings.Join(notes, "\n")
		if content != "" {
			content += "\n" + joinedNotes
		} else {
			content = joinedNotes
		}
	}

	if inst := strings.TrimSpace(res.Instructions); inst != "" {
		if content != "" {
			content += "\n\n" + inst
		} else {
			content = inst
		}
	}

	out := agent.ToolOutput{
		Content: content,
		Images:  images,
		IsError: res.IsError,
		Summary: res.Summary,
	}
	out.SkipRepetition = out.SkipRepetition || res.Uneventful
	if trimmedDetails := bytes.TrimSpace(res.Details); len(trimmedDetails) > 0 {
		out.Details = append(json.RawMessage(nil), trimmedDetails...)
	}
	switch strings.ToLower(strings.TrimSpace(res.Terminate)) {
	case "done", "stop", "true":
		out.Terminate = "done"
	}
	return out
}

func mapMediaRef(ref pluginapi.MediaRef) (llm.Content, string, bool) {
	uri := strings.TrimSpace(ref.URI)
	if uri == "" {
		return llm.Content{}, "", false
	}
	alt := strings.TrimSpace(ref.Alt)
	if strings.HasPrefix(uri, "data:") {
		if img, ok := parseDataImageURI(uri, ref.MimeType, alt); ok {
			return img, "", true
		}
		return llm.Content{}, formatImageNote("image", ref), false
	}
	if strings.HasPrefix(uri, "media://") {
		mediaID := strings.TrimSpace(strings.TrimPrefix(uri, "media://"))
		if isSafeMediaID(mediaID) {
			if mt := normalizeImageMIME(ref.MimeType, mediaID); mt != "" {
				name := alt
				if name == "" {
					name = mediaID
				}
				return llm.Content{
					Type:      "image",
					MediaType: mt,
					Path:      mediaID,
					Name:      name,
				}, "", true
			}
		}
	}
	return llm.Content{}, formatImageNote("image", ref), false
}

func parseDataImageURI(uri, fallbackMIME, alt string) (llm.Content, bool) {
	comma := strings.IndexByte(uri, ',')
	if comma <= 5 {
		return llm.Content{}, false
	}
	meta := uri[5:comma]
	payload := strings.TrimSpace(uri[comma+1:])
	if payload == "" || !strings.HasSuffix(strings.ToLower(meta), ";base64") {
		return llm.Content{}, false
	}
	mimePart := strings.TrimSpace(meta[:len(meta)-len(";base64")])
	if semi := strings.IndexByte(mimePart, ';'); semi >= 0 {
		mimePart = strings.TrimSpace(mimePart[:semi])
	}
	if mimePart == "" {
		mimePart = fallbackMIME
	}
	mt := normalizeImageMIME(mimePart, "")
	if mt == "" {
		return llm.Content{}, false
	}
	if (len(payload)*3)/4 > maxInlineDataImageBytes {
		return llm.Content{}, false
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(decoded) == 0 || len(decoded) > maxInlineDataImageBytes {
		return llm.Content{}, false
	}
	return llm.Content{
		Type:      "image",
		MediaType: mt,
		Data:      payload,
		Name:      alt,
	}, true
}

func isSafeMediaID(id string) bool {
	if id == "" || len(id) > 256 || strings.Contains(id, "..") || strings.ContainsAny(id, `\:`) {
		return false
	}
	if strings.HasPrefix(id, "/") || strings.HasSuffix(id, "/") || strings.Contains(id, "//") {
		return false
	}
	segs := strings.Split(id, "/")
	if len(segs) != 1 && len(segs) != 2 {
		return false
	}
	for _, seg := range segs {
		if !isSafeMediaSegment(seg) {
			return false
		}
	}
	return true
}

func isSafeMediaSegment(seg string) bool {
	if seg == "" || len(seg) > 128 || seg == "." || seg == ".." || seg[0] == '.' || seg[len(seg)-1] == '.' {
		return false
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '.' && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func normalizeImageMIME(mimeType, name string) string {
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if mt == "" && name != "" {
		switch strings.ToLower(path.Ext(name)) {
		case ".png":
			mt = "image/png"
		case ".jpg", ".jpeg":
			mt = "image/jpeg"
		case ".gif":
			mt = "image/gif"
		case ".webp":
			mt = "image/webp"
		default:
			mt = "image/png"
		}
	}
	if mt == "image/jpg" {
		mt = "image/jpeg"
	}
	switch mt {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return mt
	default:
		return ""
	}
}

func formatImageNote(label string, ref pluginapi.MediaRef) string {
	uri := strings.TrimSpace(ref.URI)
	if uri == "" {
		return ""
	}
	alt := strings.TrimSpace(ref.Alt)
	if alt != "" {
		return fmt.Sprintf("[%s: %s (%s)]", label, alt, uri)
	}
	return fmt.Sprintf("[%s: %s]", label, uri)
}

func compactRawJSON(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, trimmed); err == nil {
		return buf.String()
	}
	return string(trimmed)
}

func parseInputSchema(raw json.RawMessage) map[string]any {
	fallback := map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return fallback
	}
	var parsed map[string]any
	if err := json.Unmarshal(trimmed, &parsed); err != nil || len(parsed) == 0 {
		return fallback
	}
	return parsed
}

func cloneJSONMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneJSONValue(v)
	}
	return out
}

func cloneJSONValue(v any) any {
	switch cur := v.(type) {
	case map[string]any:
		return cloneJSONMap(cur)
	case []any:
		cp := make([]any, len(cur))
		for i, item := range cur {
			cp[i] = cloneJSONValue(item)
		}
		return cp
	default:
		return cur
	}
}
