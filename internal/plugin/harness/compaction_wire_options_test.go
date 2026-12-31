// compaction_wire_options_test.go 验证 L1 热缓存分叉压缩与 L2 摘要均透传 MediaDir 与主对话已受理线编码选项。
package harness

import (
	"context"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

type captureCompactionWireModel struct {
	seen []llm.StreamOptions
}

func (m *captureCompactionWireModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *captureCompactionWireModel) StreamWithOptions(_ context.Context, _ []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.seen = append(m.seen, opts)
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "## Goal\nkeep media\n## Key Findings\nimg preserved"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestL1ForkCompactionPreservesAcceptedWireOptionsAndMediaDir(t *testing.T) {
	store := openGuardTestStore(t)
	reg := agent.NewRegistry()
	k := agent.NewKernel(store, reg)
	ctx := context.Background()
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := range 8 {
		if err := store.Append(ctx, sum.ID, llm.Message{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{Type: "text", Text: strings.Repeat("检查图片上下文 ", 240)},
				{Type: "image", Path: "blob-1", MediaType: "image/png"},
			},
			Timestamp: now.Add(time.Duration(i*2) * time.Second).UnixMilli(),
		}); err != nil {
			t.Fatal(err)
		}
		if err := store.Append(ctx, sum.ID, llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: strings.Repeat("历史回复正文 ", 240)}},
			StopReason: llm.StopDone,
			Timestamp:  now.Add(time.Duration(i*2+1) * time.Second).UnixMilli(),
		}); err != nil {
			t.Fatal(err)
		}
	}

	rec, err := store.Context(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	supportsImg := true
	k.RecordAcceptedPrefix(agent.AcceptedPrefixSnapshot{
		SessionID:  sum.ID,
		ProviderID: "prov-a",
		ModelID:    "model-a",
		Version: agent.ContextVersion{
			Epoch:           rec.State.Epoch,
			HistoryRevision: rec.State.HistoryRevision,
			PolicyRevision:  rec.State.PolicyRevision,
			RevocationGen:   rec.State.RevocationGen,
		},
		PrefixWireOptions: llm.PrefixWireOptions{
			System:             []llm.SystemSegment{{ID: "s0", Text: "sys"}},
			MediaDir:           "/tmp/plume-media-test",
			Thinking:           llm.ThinkingMedium,
			SupportsImages:     &supportsImg,
			ResponsesImageMode: "lifted",
			Route:              llm.ProviderRouteChatGPTPlan,
		},
	})

	mdl := &captureCompactionWireModel{}
	h := NewDefaultHarness(k)
	res, err := h.Compact(ctx, mdl, CompactOptions{
		SessionID:       sum.ID,
		ProviderID:      "prov-a",
		ModelID:         "model-a",
		WindowTokens:    16_000,
		MaxOutputTokens: 32_000,
		Manual:          true,
		LastReqAt:       time.Now().Add(-5 * time.Second),
	})
	if err != nil || !res.Compacted {
		t.Fatalf("expected L1 fork compaction success, res=%+v err=%v", res, err)
	}
	if len(mdl.seen) == 0 {
		t.Fatal("expected compaction model to be invoked")
	}
	got := mdl.seen[0]
	if got.MediaDir != "/tmp/plume-media-test" {
		t.Fatalf("L1 compaction lost MediaDir: got %q", got.MediaDir)
	}
	if got.Thinking != llm.ThinkingMedium {
		t.Fatalf("L1 compaction should inherit main-turn Thinking=%q for prefix cache hit, got %q", llm.ThinkingMedium, got.Thinking)
	}
	// 开启思考档位时 MaxTokens 必须大于思考预算（8192 + 2048 = 10240），绝不可压死在 2048 导致 Anthropic 钳至 2047。
	if got.MaxTokens <= llm.ThinkingBudget(llm.ThinkingMedium) {
		t.Fatalf("L1 compaction with Thinking=%q must reserve budget+summary tokens, got MaxTokens=%d", got.Thinking, got.MaxTokens)
	}
	if got.SupportsImages == nil || !*got.SupportsImages || got.ResponsesImageMode != "lifted" || got.Route != llm.ProviderRouteChatGPTPlan {
		t.Fatalf("L1 compaction lost wire options: %+v", got)
	}

	// 切换不同模型后压缩绝不可跨模型复用旧快照的 Route/Thinking/SupportsImages。
	sumB, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 8 {
		if err := store.Append(ctx, sumB.ID, llm.Message{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{Type: "text", Text: strings.Repeat("切换模型前图片对话 ", 240)},
				{Type: "image", Path: "blob-2", MediaType: "image/png"},
			},
			Timestamp: now.Add(time.Duration(i*2) * time.Second).UnixMilli(),
		}); err != nil {
			t.Fatal(err)
		}
		if err := store.Append(ctx, sumB.ID, llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: strings.Repeat("历史回复正文 ", 240)}},
			StopReason: llm.StopDone,
			Timestamp:  now.Add(time.Duration(i*2+1) * time.Second).UnixMilli(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	recB, err := store.Context(ctx, sumB.ID)
	if err != nil {
		t.Fatal(err)
	}
	k.RecordAcceptedPrefix(agent.AcceptedPrefixSnapshot{
		SessionID:  sumB.ID,
		ProviderID: "prov-a",
		ModelID:    "model-a",
		Version: agent.ContextVersion{
			Epoch:           recB.State.Epoch,
			HistoryRevision: recB.State.HistoryRevision,
			PolicyRevision:  recB.State.PolicyRevision,
			RevocationGen:   recB.State.RevocationGen,
		},
		PrefixWireOptions: llm.PrefixWireOptions{
			System:         []llm.SystemSegment{{ID: "s0", Text: "sys"}},
			MediaDir:       "/tmp/plume-media-a",
			Thinking:       llm.ThinkingHigh,
			SupportsImages: &supportsImg,
			Route:          llm.ProviderRouteChatGPTPlan,
		},
	})
	supportsImgB := false
	mdlB := &captureCompactionWireModel{}
	resB, err := h.Compact(ctx, mdlB, CompactOptions{
		SessionID:       sumB.ID,
		ProviderID:      "prov-b",
		ModelID:         "text-only-model-b",
		MediaDir:        "/tmp/plume-media-b",
		SupportsImages:  &supportsImgB,
		WindowTokens:    16_000,
		MaxOutputTokens: 8192,
		Manual:          true,
		LastReqAt:       time.Now().Add(-5 * time.Second),
	})
	if err != nil || !resB.Compacted || len(mdlB.seen) == 0 {
		t.Fatalf("model switch compaction failed: res=%+v err=%v", resB, err)
	}
	gotB := mdlB.seen[0]
	if gotB.Route != "" || gotB.Thinking != llm.ThinkingOff {
		t.Fatalf("switching models must not leak previous model Route/Thinking: %+v", gotB)
	}
	if gotB.SupportsImages == nil || *gotB.SupportsImages {
		t.Fatalf("fallback/L2 compaction must preserve SupportsImages=false for text-only model: %+v", gotB.SupportsImages)
	}
	if gotB.MaxTokens != 2048 {
		t.Fatalf("ThinkingOff compaction should keep compact MaxTokens=2048, got %d", gotB.MaxTokens)
	}
}
