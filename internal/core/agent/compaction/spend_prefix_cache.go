// spend_prefix_cache.go 提供 SpendPrefixTracker 跨步复用的零分配结构等价比较、深拷贝隔离、
// 语义段指纹计算、首个分叉段检测与标准化细粒度缓存失效归因。
package compaction

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"plume/internal/core/llm"
	"plume/internal/core/session"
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

func newSegmentFingerprint(id, text string, layer session.SegmentLayer, cat session.SegmentCategory) session.SegmentFingerprint {
	return session.SegmentFingerprint{
		ID:          id,
		Layer:       layer,
		Category:    cat,
		ContentHash: hashString(text),
		Runes:       utf8.RuneCountInString(text),
	}
}

func buildSegmentFingerprints(sections []SectionInput, system, sysHash string) []session.SegmentFingerprint {
	if len(sections) > 0 {
		out := make([]session.SegmentFingerprint, 0, len(sections))
		for i, sec := range sections {
			if strings.TrimSpace(sec.Text) == "" {
				continue
			}
			id := strings.TrimSpace(sec.ID)
			if id == "" {
				id = fmt.Sprintf("section_%d", i)
			}
			layer, cat := classifySegmentMeta(id, sec.Category)
			if explicit := parseExplicitSegmentLayer(sec.Layer); explicit != "" {
				layer = explicit
			}
			out = append(out, newSegmentFingerprint(id, sec.Text, layer, cat))
		}
		if len(out) > 0 {
			return out
		}
	}
	if strings.TrimSpace(system) != "" {
		h := sysHash
		if h == "" {
			h = hashString(system)
		}
		return []session.SegmentFingerprint{{
			ID:          "system",
			Layer:       session.SegmentLayerCharter,
			Category:    session.SegmentCategoryPrompt,
			ContentHash: h,
			Runes:       utf8.RuneCountInString(system),
		}}
	}
	return nil
}

func parseExplicitSegmentLayer(raw string) session.SegmentLayer {
	switch strings.TrimSpace(raw) {
	case string(session.SegmentLayerCharter):
		return session.SegmentLayerCharter
	case string(session.SegmentLayerPersona):
		return session.SegmentLayerPersona
	case string(session.SegmentLayerWorkspace):
		return session.SegmentLayerWorkspace
	case string(session.SegmentLayerKnowledge):
		return session.SegmentLayerKnowledge
	default:
		return ""
	}
}

func hasAnyPrefix(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func classifySegmentMeta(id, category string) (session.SegmentLayer, session.SegmentCategory) {
	lowCat := strings.ToLower(strings.TrimSpace(category))
	lowID := strings.ToLower(strings.TrimSpace(id))
	switch {
	case lowCat == "privacy" || lowID == "privacy" || hasAnyPrefix(lowID, "privacy:", "privacy_"):
		return session.SegmentLayerKnowledge, session.SegmentCategoryPrivacy
	case lowCat == "memory" || lowID == "memory" || hasAnyPrefix(lowID, "memory:", "memory_"):
		return session.SegmentLayerKnowledge, session.SegmentCategoryMemory
	case lowCat == "persona" || lowCat == "identity" || lowCat == "guidelines" || lowCat == "tone" || lowCat == "instructions" || isPersonaSegmentID(lowID):
		return session.SegmentLayerPersona, session.SegmentCategoryPersona
	case lowCat == "role" || lowCat == "assignment" || lowCat == "subagents" || lowCat == "workflow" || isRoleSegmentID(lowID):
		return session.SegmentLayerPersona, session.SegmentCategoryRole
	case lowCat == "workspace" || lowCat == "conventions" || lowCat == "project" || lowCat == "environment" || isWorkspaceSegmentID(lowID):
		return session.SegmentLayerWorkspace, session.SegmentCategoryWorkspace
	case lowCat == "skills" || lowID == "skills" || strings.HasPrefix(lowID, "skills:"):
		return session.SegmentLayerKnowledge, session.SegmentCategorySkills
	case lowCat == "mcp" || lowCat == "tools" || isToolCatalogSegmentID(lowID):
		return session.SegmentLayerKnowledge, session.SegmentCategoryTools
	case lowCat == "plugin" || hasAnyPrefix(lowID, "plugin:", "plugin/", "hook:"):
		return session.SegmentLayerKnowledge, session.SegmentCategoryPlugin
	case lowCat == "charter" || lowCat == "boundaries" || lowCat == "kernel" || isCharterSegmentID(lowID):
		return session.SegmentLayerCharter, session.SegmentCategoryCharter
	default:
		return session.SegmentLayerCharter, session.SegmentCategoryPrompt
	}
}

func isToolCatalogSegmentID(lowID string) bool {
	switch lowID {
	case "mcp", "mcp_deferred", "tools", "tool_catalog":
		return true
	}
	return hasAnyPrefix(lowID, "mcp:", "mcp_", "tools:")
}

func isCharterSegmentID(lowID string) bool {
	switch lowID {
	case "boundaries", "charter", "kernel", "core":
		return true
	}
	return strings.HasPrefix(lowID, "s0_")
}

func isPersonaSegmentID(lowID string) bool {
	switch lowID {
	case "persona", "identity", "guidelines", "tone", "userinstructions", "user_instructions", "custominstructions", "custom_instructions":
		return true
	}
	return hasAnyPrefix(lowID, "persona:", "s1_persona")
}

func isUserInstructionsSegmentID(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "userinstructions", "user_instructions", "custominstructions", "custom_instructions":
		return true
	default:
		return false
	}
}

func isRoleSegmentID(lowID string) bool {
	switch lowID {
	case "role", "assignment", "planmode", "plan_mode", "choices", "sidechat", "steward", "subagents", "agents":
		return true
	}
	return hasAnyPrefix(lowID, "role:", "subagent", "agents:", "sidechat:", "partner", "bot")
}

func isWorkspaceSegmentID(lowID string) bool {
	switch lowID {
	case "workspace", "environment", "resources", "projectinstructions", "project_instructions", "projectcontext", "project_context":
		return true
	}
	return hasAnyPrefix(lowID, "workspace:", "conventions", "project:", "s2_")
}

func hashSegmentFingerprints(segs []session.SegmentFingerprint) string {
	if len(segs) == 0 {
		return ""
	}
	h := sha256.New()
	for _, seg := range segs {
		_, _ = h.Write([]byte(seg.ID))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(seg.ContentHash))
		_, _ = h.Write([]byte{'\n'})
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return hex.EncodeToString(sum[:12])
}

func cloneSegmentFingerprints(segs []session.SegmentFingerprint) []session.SegmentFingerprint {
	if len(segs) == 0 {
		return nil
	}
	return slices.Clone(segs)
}

type segmentDivergence struct {
	Found    bool
	Removed  bool
	Shrunk   bool
	ID       string
	Layer    session.SegmentLayer
	Category session.SegmentCategory
}

type prefixDivergence struct {
	Diverged bool
	Cause    session.CacheAttributionCause
	ID       string
	Layer    session.SegmentLayer
	Category session.SegmentCategory
}

func makeSegmentDiv(seg session.SegmentFingerprint, removed, shrunk bool) segmentDivergence {
	return segmentDivergence{Found: true, Removed: removed, Shrunk: shrunk, ID: seg.ID, Layer: seg.Layer, Category: seg.Category}
}

func makePrefixDiv(cause session.CacheAttributionCause, id string, layer session.SegmentLayer, cat session.SegmentCategory) prefixDivergence {
	return prefixDivergence{Diverged: true, Cause: cause, ID: id, Layer: layer, Category: cat}
}

func findFirstDivergedSegment(prevSegs, curSegs []session.SegmentFingerprint) segmentDivergence {
	common := min(len(prevSegs), len(curSegs))
	for i := 0; i < common; i++ {
		p, c := prevSegs[i], curSegs[i]
		if p.ID != c.ID {
			if !hasSegmentIDFrom(curSegs, i, p.ID) {
				return makeSegmentDiv(p, true, false)
			}
			return makeSegmentDiv(c, false, false)
		}
		if p.ContentHash != c.ContentHash {
			layer, cat := preferSegmentMeta(c, p)
			return segmentDivergence{Found: true, Shrunk: c.Runes < p.Runes, ID: c.ID, Layer: layer, Category: cat}
		}
	}
	if len(prevSegs) > common {
		return makeSegmentDiv(prevSegs[common], true, false)
	}
	if len(curSegs) > common {
		return makeSegmentDiv(curSegs[common], false, false)
	}
	return segmentDivergence{}
}

func hasSegmentIDFrom(segs []session.SegmentFingerprint, start int, id string) bool {
	for i := start; i < len(segs); i++ {
		if segs[i].ID == id {
			return true
		}
	}
	return false
}

func preferSegmentMeta(cur, prev session.SegmentFingerprint) (session.SegmentLayer, session.SegmentCategory) {
	if cur.Category != session.SegmentCategoryPrompt && cur.Category != "" {
		return cur.Layer, cur.Category
	}
	if prev.Category != "" {
		return prev.Layer, prev.Category
	}
	return cur.Layer, cur.Category
}

func causeFromSegmentDivergence(div segmentDivergence) session.CacheAttributionCause {
	switch div.Category {
	case session.SegmentCategoryPrivacy:
		return session.AttrCausePrivacyRevoked
	case session.SegmentCategoryMemory:
		if div.Removed || div.Shrunk {
			return session.AttrCausePrivacyRevoked
		}
		return session.AttrCausePromptChanged
	case session.SegmentCategoryPersona:
		if div.Removed && isUserInstructionsSegmentID(div.ID) {
			return session.AttrCausePrivacyRevoked
		}
		return session.AttrCausePersonaChanged
	case session.SegmentCategoryRole:
		return session.AttrCauseRoleChanged
	case session.SegmentCategoryWorkspace:
		return session.AttrCauseWorkspaceChanged
	case session.SegmentCategoryTools:
		return session.AttrCauseToolCatalogChanged
	default:
		return session.AttrCausePromptChanged
	}
}

func detectPrefixDivergence(prev, cur *SpendPrefixSnapshot) prefixDivergence {
	if prev == nil || cur == nil {
		return prefixDivergence{Cause: session.AttrCauseProviderUnknown}
	}
	if prev.Model != cur.Model || (prev.Provider != "" && cur.Provider != "" && prev.Provider != cur.Provider) {
		return prefixDivergence{Diverged: true, Cause: session.AttrCauseModelChanged}
	}
	if cur.CompactionsCount > prev.CompactionsCount {
		return makePrefixDiv(session.AttrCauseCompaction, "history", session.SegmentLayerHistory, session.SegmentCategoryHistory)
	}
	if len(prev.MsgHashes) == 0 && prev.SystemHash == "" && prev.ToolsHash == "" && len(prev.Segments) == 0 {
		return prefixDivergence{Cause: session.AttrCauseProviderUnknown}
	}
	if len(cur.MsgHashes) < len(prev.MsgHashes) {
		return makePrefixDiv(session.AttrCauseRewind, "history", session.SegmentLayerHistory, session.SegmentCategoryHistory)
	}
	segDiv := findFirstDivergedSegment(prev.Segments, cur.Segments)
	if cur.RevocationGen > prev.RevocationGen {
		if segDiv.Found {
			return makePrefixDiv(session.AttrCausePrivacyRevoked, segDiv.ID, segDiv.Layer, segDiv.Category)
		}
		return makePrefixDiv(session.AttrCausePrivacyRevoked, "privacy", session.SegmentLayerKnowledge, session.SegmentCategoryPrivacy)
	}
	if prev.ToolsHash != cur.ToolsHash {
		return makePrefixDiv(session.AttrCauseToolCatalogChanged, "tools_catalog", session.SegmentLayerTools, session.SegmentCategoryTools)
	}
	if segDiv.Found {
		return makePrefixDiv(causeFromSegmentDivergence(segDiv), segDiv.ID, segDiv.Layer, segDiv.Category)
	}
	if prev.SystemHash != cur.SystemHash {
		return makePrefixDiv(session.AttrCausePromptChanged, "system", session.SegmentLayerCharter, session.SegmentCategoryPrompt)
	}
	if idx := firstDivergedMessageIndex(prev.MsgHashes, cur.MsgHashes); idx >= 0 {
		return makePrefixDiv(session.AttrCauseHistoryRewritten, fmt.Sprintf("history[%d]", idx), session.SegmentLayerHistory, session.SegmentCategoryHistory)
	}
	if cur.WithheldCount != prev.WithheldCount {
		return makePrefixDiv(session.AttrCauseHistoryRewritten, "history:withheld", session.SegmentLayerHistory, session.SegmentCategoryHistory)
	}
	if cur.ViewsAt != prev.ViewsAt {
		return makePrefixDiv(session.AttrCauseHistoryRewritten, "history:views", session.SegmentLayerHistory, session.SegmentCategoryHistory)
	}
	return prefixDivergence{Cause: session.AttrCauseProviderEviction}
}

func firstDivergedMessageIndex(prev, cur []string) int {
	for i := 0; i < min(len(prev), len(cur)); i++ {
		if prev[i] != cur[i] {
			return i
		}
	}
	return -1
}
