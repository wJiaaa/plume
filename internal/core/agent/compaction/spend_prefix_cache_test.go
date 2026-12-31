// spend_prefix_cache_test.go 覆盖 SpendPrefixTracker 前缀缓存复用、语义段指纹、首个分叉段归因、
// 隐私撤销检测、无缓存指标供应商 provider_unknown 诚实标注及无明文泄漏约束。
package compaction

import (
	"encoding/json"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestSpendPrefixTrackerDetectsInPlaceMutations(t *testing.T) {
	makeStep := func() *SpendStepContext {
		return &SpendStepContext{
			System:   "sys-prompt",
			Sections: []SectionInput{{ID: "core", Text: "sys-prompt"}},
			Tools: []llm.ToolDefinition{{
				Name:        "bash",
				Description: "run shell",
				InputSchema: map[string]any{
					"type":     "object",
					"required": []string{"command"},
				},
			}},
			Messages: []llm.Message{
				{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "initial user prompt"}}},
				{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "initial assistant reply"}}},
			},
		}
	}

	t.Run("in-place message mutation reports rewrite", func(t *testing.T) {
		tr := NewSpendPrefixTracker()
		step := makeStep()
		r1 := session.SpendRecord{SessionID: "s-msg", Provider: "p", Model: "m", Input: 4000, CacheRead: 1000, Output: 50}
		tr.PopulateSpendRecord(&r1, step, llm.Message{}, nil)

		// 原地修改同一 slice 内消息文本，验证缓存快照已隔离且准确归类为 rewrite 与 history_rewritten。
		step.Messages[0].Content[0].Text = "mutated in place"
		r2 := session.SpendRecord{SessionID: "s-msg", Provider: "p", Model: "m", Input: 4800, CacheRead: 200, Output: 50}
		tr.PopulateSpendRecord(&r2, step, llm.Message{}, nil)
		if r2.MissCause == nil || *r2.MissCause != session.MissCauseRewrite {
			t.Fatalf("原地修改历史消息应归类为 rewrite，got=%v", r2.MissCause)
		}
		attr, ok := tr.LastAttribution("s-msg")
		if !ok || attr.Cause != session.AttrCauseHistoryRewritten || attr.FirstDivergedID != "history[0]" {
			t.Fatalf("原地修改历史消息细粒度归因异常：ok=%v attr=%+v", ok, attr)
		}
	})

	t.Run("in-place tool schema mutation reports tools", func(t *testing.T) {
		tr := NewSpendPrefixTracker()
		step := makeStep()
		r1 := session.SpendRecord{SessionID: "s-tool", Provider: "p", Model: "m", Input: 4000, CacheRead: 1000, Output: 50}
		tr.PopulateSpendRecord(&r1, step, llm.Message{}, nil)

		// 原地修改工具 InputSchema 内部 slice，验证深拷贝隔离能检出 tool_catalog_changed。
		req := step.Tools[0].InputSchema["required"].([]string)
		req[0] = "cmd"
		r2 := session.SpendRecord{SessionID: "s-tool", Provider: "p", Model: "m", Input: 4800, CacheRead: 200, Output: 50}
		tr.PopulateSpendRecord(&r2, step, llm.Message{}, nil)
		if r2.MissCause == nil || *r2.MissCause != session.MissCauseTools {
			t.Fatalf("原地修改工具 Schema 应归类为 tools，got=%v", r2.MissCause)
		}
		attr, ok := tr.LastAttribution("s-tool")
		if !ok || attr.Cause != session.AttrCauseToolCatalogChanged || attr.FirstDivergedID != "tools_catalog" {
			t.Fatalf("原地修改工具 Schema 细粒度归因异常：ok=%v attr=%+v", ok, attr)
		}
	})
}

func TestSpendPrefixTrackerSegmentFingerprintingAndFirstDiverged(t *testing.T) {
	baseStep := func() *SpendStepContext {
		return &SpendStepContext{
			Sections: []SectionInput{
				{ID: "boundaries", Text: "safety charter boundaries"},
				{ID: "identity", Category: "identity", Text: "persona identity v1"},
				{ID: "role", Category: "role", Text: "reviewer role v1"},
				{ID: "workspace", Text: "cwd=/repo/alpha"},
				{ID: "userInstructions", Category: "instructions", Text: "always speak concisely"},
				{ID: "memory", Category: "memory", Text: "user prefers vim and dark mode"},
				{ID: "skills", Category: "skills", Text: "skill: go-test"},
			},
			Tools: []llm.ToolDefinition{
				{Name: "read", Description: "read file"},
				{Name: "grep", Description: "search files"},
			},
			Messages: []llm.Message{
				{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "inspect repository"}}},
				{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "checking files"}}},
			},
		}
	}

	cases := []struct {
		name         string
		mutate       func(step *SpendStepContext, rec *session.SpendRecord)
		wantCause    session.CacheAttributionCause
		wantSpend    session.CacheMissCause
		wantDivID    string
		wantDivLayer session.SegmentLayer
		wantDivCat   session.SegmentCategory
	}{
		{
			name: "persona identity changed",
			mutate: func(step *SpendStepContext, _ *session.SpendRecord) {
				step.Sections[1].Text = "persona identity v2"
			},
			wantCause:    session.AttrCausePersonaChanged,
			wantSpend:    session.MissCausePrompt,
			wantDivID:    "identity",
			wantDivLayer: session.SegmentLayerPersona,
			wantDivCat:   session.SegmentCategoryPersona,
		},
		{
			name: "role changed",
			mutate: func(step *SpendStepContext, _ *session.SpendRecord) {
				step.Sections[2].Text = "architect role v2"
			},
			wantCause:    session.AttrCauseRoleChanged,
			wantSpend:    session.MissCausePrompt,
			wantDivID:    "role",
			wantDivLayer: session.SegmentLayerPersona,
			wantDivCat:   session.SegmentCategoryRole,
		},
		{
			name: "workspace changed",
			mutate: func(step *SpendStepContext, _ *session.SpendRecord) {
				step.Sections[3].Text = "cwd=/repo/beta"
			},
			wantCause:    session.AttrCauseWorkspaceChanged,
			wantSpend:    session.MissCausePrompt,
			wantDivID:    "workspace",
			wantDivLayer: session.SegmentLayerWorkspace,
			wantDivCat:   session.SegmentCategoryWorkspace,
		},
		{
			name: "memory segment removed reports privacy revoked",
			mutate: func(step *SpendStepContext, _ *session.SpendRecord) {
				step.Sections = append(step.Sections[:5], step.Sections[6:]...)
			},
			wantCause:    session.AttrCausePrivacyRevoked,
			wantSpend:    session.MissCausePrompt,
			wantDivID:    "memory",
			wantDivLayer: session.SegmentLayerKnowledge,
			wantDivCat:   session.SegmentCategoryMemory,
		},
		{
			name: "memory segment shrunk reports privacy revoked",
			mutate: func(step *SpendStepContext, _ *session.SpendRecord) {
				step.Sections[5].Text = "user prefers vim"
			},
			wantCause:    session.AttrCausePrivacyRevoked,
			wantSpend:    session.MissCausePrompt,
			wantDivID:    "memory",
			wantDivLayer: session.SegmentLayerKnowledge,
			wantDivCat:   session.SegmentCategoryMemory,
		},
		{
			name: "user instructions removed reports privacy revoked",
			mutate: func(step *SpendStepContext, _ *session.SpendRecord) {
				step.Sections = append(step.Sections[:4], step.Sections[5:]...)
			},
			wantCause:    session.AttrCausePrivacyRevoked,
			wantSpend:    session.MissCausePrompt,
			wantDivID:    "userInstructions",
			wantDivLayer: session.SegmentLayerPersona,
			wantDivCat:   session.SegmentCategoryPersona,
		},
		{
			name: "explicit revocation gen bump reports privacy revoked",
			mutate: func(step *SpendStepContext, _ *session.SpendRecord) {
				step.RevocationGen = 2
				step.Sections[5].Text = "user prefers vim and light mode with extra notes"
			},
			wantCause:    session.AttrCausePrivacyRevoked,
			wantSpend:    session.MissCausePrompt,
			wantDivID:    "memory",
			wantDivLayer: session.SegmentLayerKnowledge,
			wantDivCat:   session.SegmentCategoryMemory,
		},
		{
			name: "earliest segment wins when multiple segments and history diverge",
			mutate: func(step *SpendStepContext, _ *session.SpendRecord) {
				step.Sections[1].Text = "persona identity v2"
				step.Sections[3].Text = "cwd=/repo/gamma"
				step.Messages[0].Content[0].Text = "rewritten history"
			},
			wantCause:    session.AttrCausePersonaChanged,
			wantSpend:    session.MissCausePrompt,
			wantDivID:    "identity",
			wantDivLayer: session.SegmentLayerPersona,
			wantDivCat:   session.SegmentCategoryPersona,
		},
		{
			name: "tools catalog takes precedence before system segments",
			mutate: func(step *SpendStepContext, _ *session.SpendRecord) {
				step.Tools = append(step.Tools, llm.ToolDefinition{Name: "edit", Description: "edit file"})
				step.Sections[1].Text = "persona identity v2"
			},
			wantCause:    session.AttrCauseToolCatalogChanged,
			wantSpend:    session.MissCauseTools,
			wantDivID:    "tools_catalog",
			wantDivLayer: session.SegmentLayerTools,
			wantDivCat:   session.SegmentCategoryTools,
		},
		{
			name: "history message index attributed on rewrite",
			mutate: func(step *SpendStepContext, _ *session.SpendRecord) {
				step.Messages[1].Content[0].Text = "mutated assistant message"
			},
			wantCause:    session.AttrCauseHistoryRewritten,
			wantSpend:    session.MissCauseRewrite,
			wantDivID:    "history[1]",
			wantDivLayer: session.SegmentLayerHistory,
			wantDivCat:   session.SegmentCategoryHistory,
		},
		{
			name: "unchanged prefix miss attributes provider eviction",
			mutate: func(step *SpendStepContext, _ *session.SpendRecord) {
				step.Messages = append(step.Messages, llm.Message{
					Role:    llm.RoleUser,
					Content: []llm.Content{{Type: "text", Text: "follow up"}},
				})
			},
			wantCause: session.AttrCauseProviderEviction,
			wantSpend: session.MissCauseProvider,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := NewSpendPrefixTracker()
			step1 := baseStep()
			r1 := session.SpendRecord{SessionID: "sess-seg", Provider: "anthropic", Model: "claude-sonnet", Input: 2000, CacheWrite: 1500, Output: 80}
			tr.PopulateSpendRecord(&r1, step1, llm.Message{}, nil)

			firstAttr, ok := tr.LastAttribution("sess-seg")
			if !ok || firstAttr.SystemHash == "" || firstAttr.ToolsHash == "" || len(firstAttr.Segments) != 7 {
				t.Fatalf("step1 应记录完整有序段指纹与哈希：ok=%v attr=%+v", ok, firstAttr)
			}
			if firstAttr.Cause != "" || !firstAttr.CacheMetricsAvailable {
				t.Fatalf("首步带缓存指标时不应误报失效原因：%#v", firstAttr)
			}

			step2 := baseStep()
			r2 := session.SpendRecord{SessionID: "sess-seg", Provider: "anthropic", Model: "claude-sonnet", Input: 3100, CacheRead: 100, CacheWrite: 500, Output: 80}
			tc.mutate(step2, &r2)

			// 先验证 InspectStep 无副作用返回一致归因，再验证 PopulateSpendRecord 落库口径一致。
			inspected := tr.InspectStep("sess-seg", r2.Provider, r2.Model, step2, &llm.Usage{
				Input: r2.Input, CacheRead: r2.CacheRead, CacheWrite: r2.CacheWrite, Output: r2.Output,
			})
			tr.PopulateSpendRecord(&r2, step2, llm.Message{}, nil)
			recorded, _ := tr.LastAttribution("sess-seg")

			for label, got := range map[string]session.TraceCacheAttribution{"inspect": inspected, "recorded": recorded} {
				if got.Cause != tc.wantCause {
					t.Fatalf("%s: Cause=%q, want %q (attr=%+v)", label, got.Cause, tc.wantCause, got)
				}
				if got.FirstDivergedID != tc.wantDivID || got.FirstDivergedLayer != tc.wantDivLayer || got.FirstDivergedCategory != tc.wantDivCat {
					t.Fatalf("%s: diverged=(%q,%q,%q), want (%q,%q,%q)",
						label, got.FirstDivergedID, got.FirstDivergedLayer, got.FirstDivergedCategory,
						tc.wantDivID, tc.wantDivLayer, tc.wantDivCat)
				}
				if got.MissTokens != 3400 {
					t.Fatalf("%s: MissTokens=%d, want 3400", label, got.MissTokens)
				}
			}
			if r2.MissCause == nil || *r2.MissCause != tc.wantSpend {
				t.Fatalf("spend MissCause=%v, want %q", r2.MissCause, tc.wantSpend)
			}
		})
	}
}

func TestSpendPrefixTrackerStructuredMemoryRevocationAndNoPlaintext(t *testing.T) {
	tr := NewSpendPrefixTracker()
	secretMem := "PRIVATE_DIARY_SECRET_TOKEN_7744"
	secretPersona := "PRIVATE_PERSONA_SECRET_TOKEN_8855"
	step1 := &SpendStepContext{
		Sections: []SectionInput{
			{ID: "identity", Layer: "S1_persona_role", Category: "identity", Text: "persona " + secretPersona},
			{ID: "skills", Layer: "S3_knowledge_index", Category: "skills", Text: "skill-a"},
			{ID: "memory", Layer: "S3_knowledge_index", Category: "memory", Origin: "memory", Text: secretMem},
		},
		Messages: []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hello"}}}},
	}
	r1 := session.SpendRecord{SessionID: "s-hook", Provider: "anthropic", Model: "claude", Input: 2000, CacheWrite: 1000, Output: 40}
	tr.PopulateSpendRecord(&r1, step1, llm.Message{}, nil)

	step2 := &SpendStepContext{
		Sections: []SectionInput{
			{ID: "identity", Layer: "S1_persona_role", Category: "identity", Text: "persona " + secretPersona},
			{ID: "skills", Layer: "S3_knowledge_index", Category: "skills", Text: "skill-a"},
		},
		Messages: []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hello"}}}},
	}
	r2 := session.SpendRecord{SessionID: "s-hook", Provider: "anthropic", Model: "claude", Input: 2800, CacheRead: 100, CacheWrite: 300, Output: 40}
	tr.PopulateSpendRecord(&r2, step2, llm.Message{}, nil)

	attr, ok := tr.LastAttribution("s-hook")
	if !ok || attr.Cause != session.AttrCausePrivacyRevoked || attr.FirstDivergedID != "memory" || attr.FirstDivergedCategory != session.SegmentCategoryMemory {
		t.Fatalf("移除结构化记忆段应精确归因为 privacy_revoked：ok=%v attr=%+v", ok, attr)
	}
	rawJSON, err := json.Marshal(attr)
	if err != nil {
		t.Fatalf("marshal attribution: %v", err)
	}
	for _, leak := range []string{secretMem, secretPersona} {
		if strings.Contains(string(rawJSON), leak) {
			t.Fatalf("归因指纹结构泄漏原始明文 %q：%s", leak, string(rawJSON))
		}
	}
}

func TestSpendPrefixTrackerProviderWithoutCacheMetricsReportsProviderUnknown(t *testing.T) {
	tr := NewSpendPrefixTracker()
	step1 := &SpendStepContext{
		Sections: []SectionInput{{ID: "identity", Text: "persona-1"}},
		Tools:    []llm.ToolDefinition{{Name: "read"}},
		Messages: []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}}},
	}
	r1 := session.SpendRecord{SessionID: "s-ollama", Provider: "ollama", Model: "qwen2.5", Input: 4000, Output: 100}
	tr.PopulateSpendRecord(&r1, step1, llm.Message{}, nil)

	step2 := &SpendStepContext{
		Sections: []SectionInput{{ID: "identity", Text: "persona-2"}},
		Tools:    []llm.ToolDefinition{{Name: "read"}},
		Messages: []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}}},
	}
	inspected := tr.InspectStep("s-ollama", "ollama", "qwen2.5", step2, &llm.Usage{Input: 4200, Output: 100})
	if inspected.Cause != session.AttrCauseProviderUnknown || inspected.CacheMetricsAvailable || inspected.MissTokens != 0 {
		t.Fatalf("无缓存指标供应商 InspectStep 应诚实返回 provider_unknown：%+v", inspected)
	}
	if inspected.FirstDivergedID != "identity" || inspected.FirstDivergedCategory != session.SegmentCategoryPersona {
		t.Fatalf("无缓存指标时仍应保留本地首个分叉段诊断：%+v", inspected)
	}

	r2 := session.SpendRecord{SessionID: "s-ollama", Provider: "ollama", Model: "qwen2.5", Input: 4200, Output: 100}
	tr.PopulateSpendRecord(&r2, step2, llm.Message{}, nil)
	if r2.MissCause != nil || r2.MissTokens != nil {
		t.Fatalf("无缓存指标供应商不应在 spend 账本伪报 MissCause/MissTokens：%+v", r2)
	}
	recorded, ok := tr.LastAttribution("s-ollama")
	if !ok || recorded.Cause != session.AttrCauseProviderUnknown || recorded.CacheMetricsAvailable {
		t.Fatalf("无缓存指标供应商 LastAttribution 应诚实返回 provider_unknown：ok=%v attr=%+v", ok, recorded)
	}
}

func TestSpendPrefixTrackerDetectsExtendedContentFieldChanges(t *testing.T) {
	baseContent := func() llm.Content {
		return llm.Content{
			Type:          "tool_result",
			Phase:         "commentary",
			Redacted:      false,
			StartedAt:     1000,
			ResolvedName:  "bash",
			ResolvedInput: json.RawMessage(`{"cmd":"ls"}`),
		}
	}
	cases := []struct {
		name   string
		mutate func(*llm.Content)
	}{
		{"phase", func(c *llm.Content) { c.Phase = "final_answer" }},
		{"redacted", func(c *llm.Content) { c.Redacted = true }},
		{"startedAt", func(c *llm.Content) { c.StartedAt = 2000 }},
		{"resolvedName", func(c *llm.Content) { c.ResolvedName = "read" }},
		{"resolvedInput", func(c *llm.Content) { c.ResolvedInput[8] = 'p' }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := NewSpendPrefixTracker()
			step := &SpendStepContext{
				System:   "sys",
				Messages: []llm.Message{{Role: llm.RoleAssistant, Content: []llm.Content{baseContent()}}},
			}
			r1 := session.SpendRecord{SessionID: "s-" + tc.name, Provider: "p", Model: "m", Input: 4000, CacheRead: 1000, Output: 50}
			tr.PopulateSpendRecord(&r1, step, llm.Message{}, nil)

			tc.mutate(&step.Messages[0].Content[0])
			r2 := session.SpendRecord{SessionID: "s-" + tc.name, Provider: "p", Model: "m", Input: 4800, CacheRead: 200, Output: 50}
			tr.PopulateSpendRecord(&r2, step, llm.Message{}, nil)
			if r2.MissCause == nil || *r2.MissCause != session.MissCauseRewrite {
				t.Fatalf("修改 %s 字段必须检出缓存失效 rewrite，got=%v", tc.name, r2.MissCause)
			}
		})
	}
}
