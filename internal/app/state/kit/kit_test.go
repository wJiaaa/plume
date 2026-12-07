package kit

import (
	"testing"

	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func TestBrandRecognitionAndThinkingOptions(t *testing.T) {
	if got := BrandOfModel("claude-sonnet-4-5", ""); got != BrandClaude {
		t.Fatalf("BrandOfModel(claude) = %q, want %q", got, BrandClaude)
	}
	if got := BrandOfModel("gpt-5.4", ""); got != BrandOpenAI {
		t.Fatalf("BrandOfModel(gpt) = %q, want %q", got, BrandOpenAI)
	}
	opts := ThinkingOptionsForModel(false, nil)
	if len(opts) != 1 || opts[0].Value != llm.ThinkingOff {
		t.Fatalf("不支持思考的模型应仅返回 Off 档：%+v", opts)
	}
	if idx := ThinkingEffortIndex(llm.ThinkingHigh); idx != 3 {
		t.Fatalf("ThinkingEffortIndex(high) = %d, want 3", idx)
	}
}

func TestSettingsModelsLayoutWidths(t *testing.T) {
	cases := []struct {
		winW    float32
		modelsW float32
		detailW float32
		narrow  bool
	}{
		{0, 800, 580, false},
		{480, 376, 376, true},
		{640, 528, 528, true},
		{760, 536, 536, true},
		{959, 735, 515, false},
		{960, 592, 592, true},
		{1047, 679, 679, true},
		{1048, 680, 460, false},
		{1240, 872, 652, false},
	}
	for _, tc := range cases {
		mw, dw, narrow := SettingsModelsLayoutWidths(tc.winW)
		if mw != tc.modelsW || dw != tc.detailW || narrow != tc.narrow {
			t.Fatalf("SettingsModelsLayoutWidths(%.0f) = (%.0f, %.0f, %v), want (%.0f, %.0f, %v)",
				tc.winW, mw, dw, narrow, tc.modelsW, tc.detailW, tc.narrow)
		}
	}
}

func TestMergeEngineSlashCommands(t *testing.T) {
	m := locales.In("")
	base := SlashCommandEntries(m, []commands.DiskCommand{
		{Name: "custom-deploy", Description: "本地部署脚本"},
	})
	origLen := len(base)

	// 无外部命令时原样返回（对应切换到普通 API 模型）。
	if unchanged := MergeEngineSlashCommands(base, "Coder CLI", nil); len(unchanged) != origLen {
		t.Fatalf("空外部命令不应追加任何条目，got=%d want=%d", len(unchanged), origLen)
	}

	merged := MergeEngineSlashCommands(base, "Coder CLI", []EngineSlashCommandSpec{
		{Name: "", Description: "empty"},
		{Name: "   /", Description: "slash only"},
		{Name: "compact", Description: "engine compact"},
		{Name: "/PLAN", Description: "engine plan"},
		{Name: "Clear", Description: "engine clear"},
		{Name: "commands", Description: "engine commands"},
		{Name: "CUSTOM-DEPLOY", Description: "conflicts with disk"},
		{Name: "/review", Description: "  审查当前变更  ", ArgumentHint: " [files] "},
		{Name: "Review", Description: "duplicate case"},
		{Name: "explain", Description: "解释选中代码"},
	})
	if len(base) != origLen {
		t.Fatalf("MergeEngineSlashCommands 不得原地修改入参切片")
	}
	if len(merged) != origLen+2 {
		t.Fatalf("期望仅追加 review/explain 两条，got len=%d want=%d entries=%+v", len(merged), origLen+2, merged)
	}
	e1, e2 := merged[origLen], merged[origLen+1]
	if e1.Name != "review" || e1.Description != "审查当前变更" || e1.ArgumentHint != "[files]" || e1.Source != "Coder CLI" || e1.Action != commands.ActionNone {
		t.Fatalf("首条合并外部命令异常：%+v", e1)
	}
	if e2.Name != "explain" || e2.Source != "Coder CLI" || e2.Action != commands.ActionNone {
		t.Fatalf("次条合并外部命令异常：%+v", e2)
	}

	// 即使 base 为空也始终跳过内置保留命令，且空 engineLabel 回退为 "engine"。
	fallback := MergeEngineSlashCommands(nil, "   ", []EngineSlashCommandSpec{
		{Name: "compact"},
		{Name: "plan"},
		{Name: "clear"},
		{Name: "commands"},
		{Name: "audit", Description: "安全检查"},
	})
	if len(fallback) != 1 || fallback[0].Name != "audit" || fallback[0].Source != "engine" || fallback[0].Action != commands.ActionNone {
		t.Fatalf("空 base 与空标签回退行为异常：%+v", fallback)
	}
}
