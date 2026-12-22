// title_refresh_test.go 验证过期标题触发门槛、净对话采样、多语言重合度算法与标题试算清洗。
package workflow

import (
	"context"
	"strings"
	"testing"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestNextTitleRefreshOrdinalThresholds(t *testing.T) {
	base := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	// 初始前 2 轮不触发，满 3 轮触发第 1 次检查。
	if got := NextTitleRefreshOrdinal(nil, 2, base); got != 0 {
		t.Fatalf("expected 0 at 2 turns, got %d", got)
	}
	if got := NextTitleRefreshOrdinal(nil, 3, base); got != 1 {
		t.Fatalf("expected 1 at 3 turns, got %d", got)
	}

	// 静音后永不触发。
	if got := NextTitleRefreshOrdinal(&session.TitleRefreshState{SuggestionsOff: true}, 10, base); got != 0 {
		t.Fatalf("expected 0 when suppressed, got %d", got)
	}

	// 已做过第 1 次检查：需同时满足再过 5 轮且间隔 >= 10 分钟才触发第 2 次。
	afterFirst := &session.TitleRefreshState{
		CheckCount:    1,
		LastCheckTurn: 3,
		LastCheckAt:   base.UnixMilli(),
	}
	if got := NextTitleRefreshOrdinal(afterFirst, 7, base.Add(15*time.Minute)); got != 0 {
		t.Fatalf("expected 0 when delta turns < 5, got %d", got)
	}
	if got := NextTitleRefreshOrdinal(afterFirst, 8, base.Add(9*time.Minute)); got != 0 {
		t.Fatalf("expected 0 when cooldown < 10m, got %d", got)
	}
	if got := NextTitleRefreshOrdinal(afterFirst, 8, base.Add(10*time.Minute)); got != 2 {
		t.Fatalf("expected 2 when both delta turns and cooldown met, got %d", got)
	}

	// 接受第 1 次提议重置 TitleTurn=6 后，需距 TitleTurn 再满 3 轮（即 >=9）。
	afterAccept := &session.TitleRefreshState{
		CheckCount:    1,
		LastCheckTurn: 3,
		LastCheckAt:   base.UnixMilli(),
		TitleTurn:     6,
	}
	if got := NextTitleRefreshOrdinal(afterAccept, 8, base.Add(20*time.Minute)); got != 0 {
		t.Fatalf("expected 0 when completedTurns-TitleTurn < 3, got %d", got)
	}
	if got := NextTitleRefreshOrdinal(afterAccept, 9, base.Add(20*time.Minute)); got != 2 {
		t.Fatalf("expected 2 once turns since title >= 3, got %d", got)
	}

	// 满 2 次上限后永久停止。
	capped := &session.TitleRefreshState{CheckCount: 2, LastCheckTurn: 8, LastCheckAt: base.UnixMilli()}
	if got := NextTitleRefreshOrdinal(capped, 50, base.Add(time.Hour)); got != 0 {
		t.Fatalf("expected 0 after 2 checks, got %d", got)
	}
}

func TestEvaluateTitleStalenessMultilingual(t *testing.T) {
	// 子串包含视为未过期。
	if overlap, stale := EvaluateTitleStaleness("修复登录报错", "修复登录报错细节"); stale || overlap != 1.0 {
		t.Fatalf("expected substring non-stale overlap=1, got (%v, %v)", overlap, stale)
	}
	// 同义微调（高重合）不打扰。
	if overlap, stale := EvaluateTitleStaleness("修复用户登录报错", "排查用户登录报错"); stale || overlap < TitleRefreshOverlapThreshold {
		t.Fatalf("expected similar CJK titles non-stale, got (%v, %v)", overlap, stale)
	}
	// 主题明显偏移（低重合）判定过期。
	if overlap, stale := EvaluateTitleStaleness("排查登录报错", "重构缓存淘汰策略"); !stale || overlap >= TitleRefreshOverlapThreshold {
		t.Fatalf("expected shifted CJK titles stale, got (%v, %v)", overlap, stale)
	}
	// 英文停用词过滤后比对。
	if overlap, stale := EvaluateTitleStaleness("Fix the login timeout bug", "Refactor SQLite backup pipeline"); !stale || overlap >= TitleRefreshOverlapThreshold {
		t.Fatalf("expected shifted English titles stale, got (%v, %v)", overlap, stale)
	}
	if overlap, stale := EvaluateTitleStaleness("Fix the login timeout", "Resolve login timeout in auth"); stale || overlap < TitleRefreshOverlapThreshold {
		t.Fatalf("expected overlapping English titles non-stale, got (%v, %v)", overlap, stale)
	}
}

func TestBuildTitleRefreshSnippetStripsSystemNoiseAndCapsRunes(t *testing.T) {
	samples := []TitleTurnSample{
		{Mine: true, Text: "<system-reminder>内部提示</system-reminder>先看看登录接口为什么超时"},
		{Mine: false, Text: "<think>先推理一下</think>查到是连接池耗尽。"},
		{Mine: true, Text: "<env>cwd=/repo</env>那干脆把连接池监控和告警面板一起重构掉吧"},
	}
	got := BuildTitleRefreshSnippet(samples, 120)
	if strings.Contains(got, "内部提示") || strings.Contains(got, "先推理一下") || strings.Contains(got, "cwd=/repo") {
		t.Fatalf("snippet leaked system or think tags: %q", got)
	}
	if !strings.Contains(got, "User: 那干脆把连接池监控和告警面板一起重构掉吧") {
		t.Fatalf("snippet missing latest user turn: %q", got)
	}
	if len([]rune(got)) > 120 {
		t.Fatalf("snippet exceeded max runes: %d", len([]rune(got)))
	}
}

func TestProposeRefreshedTitleCleansAndRecordsSpend(t *testing.T) {
	spent := false
	got, err := ProposeRefreshedTitle(
		context.Background(),
		&stubTitleModel{parts: []string{"<think>思考</think>「重构连接池监控面板。」"}},
		"s-1",
		"User: 把连接池监控和告警面板一起重构掉\nAssistant: 好的，我先梳理指标采集和前端展示。",
		"openai",
		"gpt-mini",
		nil,
		func(_ context.Context, sid, prov, mid string, _ *llm.ModelPricing, _ llm.Message) {
			if sid == "s-1" && prov == "openai" && mid == "gpt-mini" {
				spent = true
			}
		},
	)
	if err != nil {
		t.Fatalf("ProposeRefreshedTitle failed: %v", err)
	}
	if got != "重构连接池监控面板" {
		t.Fatalf("unexpected cleaned title: %q", got)
	}
	if !spent {
		t.Fatal("expected spend recorder invoked")
	}
}
