// nativeview_test.go 验证外部引擎原生子智能体视图的动态元数据解析、图标映射、无头渲染与并发安全。
package nativeview

import (
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state/kit/pane"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestDynamicMetaResolverAndGenericFallback(t *testing.T) {
	t.Cleanup(func() { SetMetaResolver(nil) })

	// 1. 无注入元数据时采用纯通用可读化回退，不硬编码特定引擎名称。
	SetMetaResolver(nil)
	if got := ProviderLabel("demo-runner"); got != "Demo Runner" {
		t.Fatalf("expected generic slug humanization 'Demo Runner', got %q", got)
	}
	if got := ProviderLabel("Acme CLI"); got != "Acme CLI" {
		t.Fatalf("expected mixed-case display name preserved, got %q", got)
	}
	if got := ProviderIcon("demo-runner"); got != icons.ListTodo {
		t.Fatalf("expected fallback icon icons.ListTodo when no metadata configured")
	}

	// 2. 注入动态元数据后按 AgentID > EngineID > PluginID 返回声明的 DisplayName 与 Icon。
	declMeta := MetaFromEngineDecl("vendor.acme", pluginapi.EngineDecl{
		ID:          "acme-runner",
		DisplayName: "Acme Runner Pro",
		Icon:        "terminal",
	})
	declMeta.ID = "eng-vendor-acme-acme-runner"

	SetMetaResolver(StaticMetaResolver([]EngineMeta{declMeta}))

	for _, key := range []string{"eng-vendor-acme-acme-runner", "acme-runner", "ACME-RUNNER", "vendor.acme"} {
		if got := ProviderLabel(key); got != "Acme Runner Pro" {
			t.Fatalf("ProviderLabel(%q) = %q, want 'Acme Runner Pro'", key, got)
		}
		if got := ProviderIcon(key); got != icons.Terminal {
			t.Fatalf("ProviderIcon(%q) expected icons.Terminal", key)
		}
	}

	if got := ComposerPlaceholder(false, "acme-runner"); got != "由 Acme Runner Pro 自主运行，请在主对话中沟通" {
		t.Fatalf("unexpected zh placeholder: %q", got)
	}
	if got := ComposerPlaceholder(true, "acme-runner"); got != "Managed by Acme Runner Pro — message the parent chat instead" {
		t.Fatalf("unexpected en placeholder: %q", got)
	}
	if got := ComposerPlaceholder(true, ""); got != "Managed by external engine — message the parent chat instead" {
		t.Fatalf("unexpected empty en placeholder: %q", got)
	}
}

func TestMetaFromComposerModelsAndBuildActivityCardRender(t *testing.T) {
	models := []pane.ComposerModel{
		{
			AgentID:    "eng-vendor-nova-cli",
			PluginID:   "vendor.nova",
			ProviderID: "eng-vendor-nova-cli",
			Provider:   "Nova Engine",
			EngineIcon: "sparkles",
		},
	}
	meta, ok := MetaFromComposerModels(models, "vendor.nova")
	if !ok || meta.DisplayName != "Nova Engine" || meta.Icon != "sparkles" {
		t.Fatalf("MetaFromComposerModels unexpected: meta=%+v ok=%v", meta, ok)
	}
	if IconForName(meta.Icon) != icons.Sparkles {
		t.Fatalf("expected IconForName(sparkles) == icons.Sparkles")
	}
	if IconForName("openai") != icons.Brain || IconForName("openai") == icons.ListTodo {
		t.Fatalf("expected IconForName(openai) mapped to crisp non-ListTodo icons.Brain")
	}
	if IconForName("gemini") != icons.Sparkles || IconForName("gemini") == icons.ListTodo {
		t.Fatalf("expected IconForName(gemini) mapped to crisp non-ListTodo icons.Sparkles")
	}

	pal := theme.Compute(false, theme.AccentBlue, 0.6)
	pal.Reduced = true
	rec := domain.TaskRecord{
		ID:              "ns-1",
		Origin:          domain.TaskOriginProviderNative,
		Provider:        "nova-cli",
		Model:           "nova-1",
		State:           domain.TaskRunning,
		ActivityLog:     []string{"→ inspect workspace", "→ run unit tests"},
		CurrentActivity: "→ run unit tests",
	}

	tt := ui.NewTester(func() {
		BuildActivityCardWithMeta(pal, "card-1", rec, false, meta)
	}, 420, 240)
	tt.Frame()
	if !tt.HasText("Nova Engine · nova-1 · 2 条记录") || !tt.HasText("→ inspect workspace") {
		t.Fatalf("expected BuildActivityCardWithMeta to render dynamic engine metadata, texts=%q", tt.Texts())
	}
}

func TestMetaResolverConcurrentRaceSafety(t *testing.T) {
	t.Cleanup(func() { SetMetaResolver(nil) })

	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for i := range 40 {
				if idx%2 == 0 {
					SetMetaResolver(StaticMetaResolver([]EngineMeta{{
						EngineID:    "runner",
						DisplayName: "Dynamic Runner",
						Icon:        "bot",
					}}))
				} else {
					_ = ProviderLabel("runner")
					_ = ProviderIcon("runner")
					_ = ComposerPlaceholder(i%2 == 0, "runner")
				}
			}
		}(g)
	}
	wg.Wait()
}
