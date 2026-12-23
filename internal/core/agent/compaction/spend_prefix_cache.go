// spend_prefix_cache.go 提供 SpendPrefixTracker 跨步复用的零分配结构等价比较、深拷贝隔离与流式 JSON 摘要计算。
package compaction

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"

	"plume/internal/core/llm"
)

func sectionsEqual(a, b []SectionInput) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func messagesEqual(a, b llm.Message) bool {
	if a.Role != b.Role ||
		a.DisplayText != b.DisplayText ||
		a.Synthetic != b.Synthetic ||
		a.MidTurn != b.MidTurn ||
		a.Steered != b.Steered ||
		a.Timestamp != b.Timestamp ||
		a.API != b.API ||
		a.Provider != b.Provider ||
		a.Model != b.Model ||
		a.StopReason != b.StopReason ||
		a.ErrorMessage != b.ErrorMessage ||
		a.StartedAt != b.StartedAt ||
		a.FirstWordAt != b.FirstWordAt ||
		a.FinishedAt != b.FinishedAt {
		return false
	}
	if !usageEqual(a.Usage, b.Usage) || !fileChangeRefEqual(a.FileChanges, b.FileChanges) {
		return false
	}
	if !slices.Equal(a.Attachments, b.Attachments) {
		return false
	}
	if len(a.Content) != len(b.Content) {
		return false
	}
	for i := range a.Content {
		if !contentEqual(a.Content[i], b.Content[i]) {
			return false
		}
	}
	return true
}

func contentEqual(a, b llm.Content) bool {
	if a.AnsweredBy != b.AnsweredBy ||
		a.Type != b.Type ||
		a.Text != b.Text ||
		a.Thinking != b.Thinking ||
		a.Signature != b.Signature ||
		a.EncryptedContent != b.EncryptedContent ||
		a.ReasoningField != b.ReasoningField ||
		a.MediaType != b.MediaType ||
		a.Data != b.Data ||
		a.Path != b.Path ||
		a.Name != b.Name ||
		a.Label != b.Label ||
		a.SourcePath != b.SourcePath ||
		a.ID != b.ID ||
		a.RawInput != b.RawInput ||
		a.InputMalformed != b.InputMalformed ||
		a.ToolUseID != b.ToolUseID ||
		a.Result != b.Result ||
		a.IsError != b.IsError ||
		a.Status != b.Status ||
		a.Summary != b.Summary ||
		a.DiffPath != b.DiffPath ||
		a.DiffOld != b.DiffOld ||
		a.DiffNew != b.DiffNew ||
		a.DurationMs != b.DurationMs {
		return false
	}
	if !bytes.Equal(a.Input, b.Input) || !bytes.Equal(a.Details, b.Details) {
		return false
	}
	if !fileChangeRefEqual(a.Changes, b.Changes) {
		return false
	}
	if len(a.Images) != len(b.Images) {
		return false
	}
	for i := range a.Images {
		if !contentEqual(a.Images[i], b.Images[i]) {
			return false
		}
	}
	return true
}

func usageEqual(a, b *llm.Usage) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func fileChangeRefEqual(a, b *llm.FileChangeRef) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Warning == b.Warning && slices.Equal(a.IDs, b.IDs) && slices.Equal(a.Paths, b.Paths)
}

func cloneMessageSnapshot(m llm.Message) llm.Message {
	cp := m
	if m.Usage != nil {
		u := *m.Usage
		cp.Usage = &u
	}
	cp.FileChanges = cloneFileChangeRef(m.FileChanges)
	if len(m.Attachments) > 0 {
		cp.Attachments = slices.Clone(m.Attachments)
	}
	if len(m.Content) > 0 {
		cp.Content = make([]llm.Content, len(m.Content))
		for i, c := range m.Content {
			cp.Content[i] = cloneContentSnapshot(c)
		}
	}
	return cp
}

func cloneContentSnapshot(c llm.Content) llm.Content {
	cp := c
	if len(c.Input) > 0 {
		cp.Input = bytes.Clone(c.Input)
	}
	if len(c.Details) > 0 {
		cp.Details = bytes.Clone(c.Details)
	}
	cp.Changes = cloneFileChangeRef(c.Changes)
	if len(c.Images) > 0 {
		cp.Images = make([]llm.Content, len(c.Images))
		for i, img := range c.Images {
			cp.Images[i] = cloneContentSnapshot(img)
		}
	}
	return cp
}

func cloneFileChangeRef(ref *llm.FileChangeRef) *llm.FileChangeRef {
	if ref == nil {
		return nil
	}
	return &llm.FileChangeRef{
		IDs:     slices.Clone(ref.IDs),
		Paths:   slices.Clone(ref.Paths),
		Warning: ref.Warning,
	}
}

func toolsEqual(a, b []llm.ToolDefinition) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Description != b[i].Description {
			return false
		}
		if !schemaMapEqual(a[i].InputSchema, b[i].InputSchema) {
			return false
		}
	}
	return true
}

func schemaMapEqual(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || !schemaValueEqual(av, bv) {
			return false
		}
	}
	return true
}

func schemaValueEqual(a, b any) bool {
	switch av := a.(type) {
	case nil:
		return b == nil
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case float64:
		bv, ok := b.(float64)
		return ok && av == bv
	case int:
		bv, ok := b.(int)
		return ok && av == bv
	case int64:
		bv, ok := b.(int64)
		return ok && av == bv
	case []string:
		bv, ok := b.([]string)
		return ok && slices.Equal(av, bv)
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !schemaValueEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		bv, ok := b.(map[string]any)
		return ok && schemaMapEqual(av, bv)
	default:
		return reflect.DeepEqual(a, b)
	}
}

func cloneToolsSnapshot(tools []llm.ToolDefinition) []llm.ToolDefinition {
	if len(tools) == 0 {
		return nil
	}
	out := make([]llm.ToolDefinition, len(tools))
	for i, td := range tools {
		out[i] = llm.ToolDefinition{
			Name:        td.Name,
			Description: td.Description,
			InputSchema: cloneSchemaMap(td.InputSchema),
		}
	}
	return out
}

func cloneSchemaMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneSchemaValue(v)
	}
	return out
}

func cloneSchemaValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return cloneSchemaMap(tv)
	case []string:
		return slices.Clone(tv)
	case []any:
		out := make([]any, len(tv))
		for i := range tv {
			out[i] = cloneSchemaValue(tv[i])
		}
		return out
	default:
		return v
	}
}

func hashJSONStream(v any) string {
	h := sha256.New()
	if err := json.NewEncoder(h).Encode(v); err != nil {
		return ""
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return hex.EncodeToString(sum[:12])
}

func hashBytes12(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}
