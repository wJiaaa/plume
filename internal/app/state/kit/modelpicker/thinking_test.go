// thinking_test.go 验证统一模型思考档位解析、继承链回退、外部引擎过滤与 EffortOption 转换契约。
package modelpicker

import (
	"testing"

	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
)

func sampleThinkingModels() []kit.ModelPickerOption {
	return []kit.ModelPickerOption{
		{
			ID:               "anthropic/claude-opus",
			ModelID:          "claude-opus-4-7",
			Name:             "Claude Opus 4.7",
			Provider:         "Anthropic",
			SupportsThinking: true,
			ThinkingOptions: []llm.ThinkingOption{
				{ID: llm.ThinkingLow},
				{ID: llm.ThinkingMedium, IsDefault: true},
				{ID: llm.ThinkingHigh},
				{ID: llm.ThinkingMax},
			},
		},
		{
			ID:               "openai/gpt-4o",
			ModelID:          "gpt-4o",
			Name:             "GPT-4o",
			Provider:         "OpenAI",
			SupportsThinking: false,
		},
		{
			ID:               "openai/o3",
			ModelID:          "o3",
			Name:             "o3",
			Provider:         "OpenAI",
			SupportsThinking: true,
		},
		{
			ID:               "codex/cli",
			ModelID:          "codex-cli",
			Name:             "Codex CLI",
			Provider:         "Codex",
			SupportsThinking: true,
			IsExternalEngine: true,
		},
	}
}

func TestResolveModelThinkingExplicitAndFallbackChain(t *testing.T) {
	models := sampleThinkingModels()

	// 1. 显式指定模型（通过原始 ModelID 匹配），项目思考覆写优先于全局默认。
	info := ResolveModelThinking(ThinkingResolveRequest{
		Models:          models,
		ModelID:         "claude-opus-4-7",
		FallbackEfforts: []string{"default", "high", "low"},
		Locale:          "zh-Hans",
	})
	if !info.ModelFound || !info.SupportsThinking {
		t.Fatalf("期望命中思考模型，got=%+v", info)
	}
	if info.DefaultModelID != "anthropic/claude-opus" || info.DefaultModelName != "Claude Opus 4.7" {
		t.Fatalf("模型标识或名称解析错误：id=%q name=%q", info.DefaultModelID, info.DefaultModelName)
	}
	if info.DefaultEffort != "high" {
		t.Fatalf("应跳过 default 并取首个有效思考覆写 high，got=%q", info.DefaultEffort)
	}
	if len(info.Options) != 4 {
		t.Fatalf("应返回 4 档自定义思考选项，got=%d (%+v)", len(info.Options), info.Options)
	}
	if !info.Options[1].IsDefault || info.Options[1].ID != "medium" {
		t.Fatalf("medium 应标记为模型默认档位，got=%+v", info.Options[1])
	}
	if info.Options[0].Label == "" || info.Options[0].Detail == "" {
		t.Fatalf("本地化标签与详情不应为空，got=%+v", info.Options[0])
	}

	// 2. ModelID 为空时按 FallbackModelIDs 顺序回退，跳过未命中项。
	fallbackInfo := ResolveModelThinking(ThinkingResolveRequest{
		Models:           models,
		FallbackModelIDs: []string{"", "missing/model", "openai/o3", "openai/gpt-4o"},
		FallbackEfforts:  []string{"medium"},
		Locale:           "en",
	})
	if !fallbackInfo.ModelFound || fallbackInfo.DefaultModelID != "openai/o3" {
		t.Fatalf("回退链应命中 openai/o3，got=%+v", fallbackInfo)
	}
	if len(fallbackInfo.Options) == 0 || !fallbackInfo.Options[0].IsOff {
		t.Fatalf("未声明自定义档位的思考模型应回退标准档位且首项为 off，got=%+v", fallbackInfo.Options)
	}
}

func TestResolveModelThinkingMissingPinnedModelRefusesFallback(t *testing.T) {
	info := ResolveModelThinking(ThinkingResolveRequest{
		Models:           sampleThinkingModels(),
		ModelID:          "removed/custom-model",
		FallbackModelIDs: []string{"openai/gpt-4o"},
		FallbackEfforts:  []string{"high"},
	})
	if info.ModelFound {
		t.Fatalf("显式指定缺失模型时不得静默回退到其他模型，got=%+v", info)
	}
	if !info.SupportsThinking || info.DefaultEffort != "high" || len(info.Options) != 0 {
		t.Fatalf("未命中时应保持 SupportsThinking=true 并保留默认思考覆写，got=%+v", info)
	}
}

func TestResolveModelThinkingUnsupportedAndCustomOptions(t *testing.T) {
	info := ResolveModelThinking(ThinkingResolveRequest{
		Models:          sampleThinkingModels(),
		ModelID:         "openai/gpt-4o",
		FallbackEfforts: []string{"high"},
	})
	if !info.ModelFound || info.SupportsThinking {
		t.Fatalf("GPT-4o 不支持思考，got=%+v", info)
	}
	if len(info.Options) != 0 {
		t.Fatalf("不支持思考的模型不应返回档位列表，got=%+v", info.Options)
	}

	customModels := []kit.ModelPickerOption{
		{
			ID:               "custom/deep",
			Name:             "Custom Deep",
			SupportsThinking: true,
			ThinkingOptions: []llm.ThinkingOption{
				{ID: "turbo", Label: "Turbo", Detail: "Fast reasoning", IsDefault: true},
				{ID: "deep", Label: "Deep", Detail: "Deep reasoning"},
			},
		},
	}
	customInfo := ResolveModelThinking(ThinkingResolveRequest{
		Models:  customModels,
		ModelID: "custom/deep",
	})
	if len(customInfo.Options) != 2 || customInfo.Options[0].Label != "Turbo" || !customInfo.Options[0].IsDefault {
		t.Fatalf("自定义思考档位应保留原始标签与默认标记，got=%+v", customInfo.Options)
	}
}

func TestEffectiveAndClampThinkingEffort(t *testing.T) {
	opusInfo := ResolveModelThinking(ThinkingResolveRequest{
		Models:          sampleThinkingModels(),
		ModelID:         "anthropic/claude-opus",
		FallbackEfforts: []string{"high"},
	})
	if got := EffectiveThinkingSelection("max", opusInfo); got != "max" {
		t.Fatalf("显式覆盖 max 应优先，got=%q", got)
	}
	if got := EffectiveThinkingSelection("default", opusInfo); got != "high" {
		t.Fatalf("default 覆盖应回退到 DefaultEffort=high，got=%q", got)
	}

	noDefInfo := ResolveModelThinking(ThinkingResolveRequest{
		Models:  sampleThinkingModels(),
		ModelID: "anthropic/claude-opus",
	})
	if got := EffectiveThinkingSelection("", noDefInfo); got != "medium" {
		t.Fatalf("无默认覆写时应选中模型 IsDefault=true 的 medium，got=%q", got)
	}

	if clamped, changed := ClampThinkingEffort("high", opusInfo); clamped != "high" || changed {
		t.Fatalf("兼容档位 high 不应被清空：got=%q changed=%v", clamped, changed)
	}
	if clamped, changed := ClampThinkingEffort("off", opusInfo); clamped != "" || !changed {
		t.Fatalf("Opus 不含 off 档位时应清空不兼容覆盖：got=%q changed=%v", clamped, changed)
	}

	gptInfo := ResolveModelThinking(ThinkingResolveRequest{
		Models:  sampleThinkingModels(),
		ModelID: "openai/gpt-4o",
	})
	if got := EffectiveThinkingSelection("high", gptInfo); got != "off" {
		t.Fatalf("不支持思考的模型有效档位应固定为 off，got=%q", got)
	}
	if clamped, changed := ClampThinkingEffort("high", gptInfo); clamped != "" || !changed {
		t.Fatalf("切到不支持思考模型时应清空显式思考覆盖：got=%q changed=%v", clamped, changed)
	}
}

func TestFilterOptionsExcludesExternalEngines(t *testing.T) {
	src := append([]kit.ModelPickerOption{{ID: "  ", Name: "Blank"}}, sampleThinkingModels()...)

	all := FilterOptions(src, false)
	if len(all) != 4 {
		t.Fatalf("noEngines=false 应仅过滤空 ID 项，期望 4 项，got=%d", len(all))
	}

	textOnly := FilterOptions(src, true)
	if len(textOnly) != 3 {
		t.Fatalf("noEngines=true 应排除外部引擎模型，期望 3 项，got=%d", len(textOnly))
	}
	for _, opt := range textOnly {
		if opt.IsExternalEngine {
			t.Fatalf("过滤后不应保留外部引擎模型：%+v", opt)
		}
	}
}

func TestToEffortOptionsExplicitAndOffFlags(t *testing.T) {
	if got := ToEffortOptions(nil); got != nil {
		t.Fatalf("空输入应返回 nil，got=%+v", got)
	}
	converted := ToEffortOptions([]ThinkingOption{
		{ID: "off", Label: "关闭"},
		{ID: "custom", Label: ""},
		{ID: "high", Label: "高"},
	})
	if len(converted) != 3 {
		t.Fatalf("期望转换 3 项，got=%d", len(converted))
	}
	if !converted[0].IsOff || converted[0].Label() != "关闭" {
		t.Fatalf("off 项应自动标记 IsOff 且保留标签，got=%+v", converted[0])
	}
	if converted[1].Label() != "custom" || converted[1].IsOff {
		t.Fatalf("未知 ID 且空标签应回退到 ID，got=%+v", converted[1])
	}
	if converted[2].Label() != "高" || converted[2].IsOff {
		t.Fatalf("high 项应保留显式标签且 IsOff=false，got=%+v", converted[2])
	}
}
