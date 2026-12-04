package compaction

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/scratch"
)

func TestTokenEstimateAndCumulativeScaling(t *testing.T) {
	if n := EstimateTextTokens("abcdefg"); n != 2 {
		t.Fatalf("7 个 ASCII 字符期望 2 tokens，got=%d", n)
	}
	if n := EstimateTextTokens("中文测试"); n != 4 {
		t.Fatalf("4 个中文字符期望 4 tokens，got=%d", n)
	}
	if n := EstimateContentTokens(llm.Content{Type: "image", Data: "abc"}); n != ImageEquivalentTokens {
		t.Fatalf("单张图片应折算 %d tokens，got=%d", ImageEquivalentTokens, n)
	}

	est := EstimateContext(BreakdownInput{
		Sections: []SectionInput{
			{ID: "identity", Text: strings.Repeat("a", 350)},
			{ID: "project_instructions", Text: strings.Repeat("中", 100)},
			{ID: "skills", Text: strings.Repeat("s", 70)},
		},
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: strings.Repeat("hello ", 50)}}},
		},
		MeasuredTot: 1000,
	})
	sum := est.SystemPrompt + est.Conventions + est.Memory + est.Tools + est.MCPTools + est.Skills + est.Messages
	if sum != 1000 {
		t.Fatalf("累加取整缩放后总和必须严格等于 1000，got=%d (%+v)", sum, est)
	}
}

func TestBudgetSplitRespectsToolPairAndMinimumMessages(t *testing.T) {
	b := ComputeBudget(200_000)
	if !ShouldAutoCompact(b.TriggerThreshold, 10, b) {
		t.Fatal("达到 90% 阈值且消息 >6 条应触发自动压缩")
	}
	if ShouldAutoCompact(b.TriggerThreshold, 6, b) {
		t.Fatal("<=6 条消息不应触发自动压缩")
	}

	// 构造 8 条消息，切分边界若正好落在 tool_result 上必须前移至对应 tool_use。
	msgs := make([]llm.Message, 8)
	for i := 0; i < 8; i++ {
		msgs[i] = llm.Message{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: strings.Repeat("x", 6000)}},
			Timestamp: int64(1000 + i),
		}
	}
	msgs[3] = llm.Message{
		Role:      llm.RoleAssistant,
		Content:   []llm.Content{{Type: "tool_use", ID: "tu-1", Name: "read", Input: json.RawMessage(`{"path":"a.go"}`)}},
		Timestamp: 1003,
	}
	msgs[4] = llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "tool_result", ToolUseID: "tu-1", Name: "read", Result: strings.Repeat("r", 6000)}},
		Timestamp: 1004,
	}
	split := ChooseSplitIndex(msgs, 5000)
	if split > 0 && msgs[split].IsToolResultOnly() {
		t.Fatalf("切分点 split=%d 不得落在纯 tool_result 上", split)
	}
}

func TestFreshViewSpillsToArtifactAndPrunePreservesImages(t *testing.T) {
	mgr := scratch.NewManager(t.TempDir())
	artStore := mgr.Artifacts()
	big := strings.Repeat("line-of-output\n", 4000)
	view := FreshView(artStore, "sess-1", "bash", big)
	if !strings.Contains(view, "artifact://a") || len(view) >= len(big) {
		t.Fatalf("超过 32 KiB 应溢出落盘并返回 artifact:// 句柄，got len=%d", len(view))
	}

	// 验证 PruneOldResults 与 ApplyWithheld 完整保留 image 块。
	msgs := make([]llm.Message, 10)
	for i := range msgs {
		msgs[i] = llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "m"}}}
	}
	msgs[1] = llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{{
			Type:      "tool_result",
			ToolUseID: "tu-img",
			Name:      "read",
			Result:    strings.Repeat("long-text-", 1200),
			Images:    []llm.Content{{Type: "image", MediaType: "image/png", Data: "iVBORw0K"}},
		}},
	}
	pruned, views, changed := PruneOldResults(msgs, artStore, "sess-1", nil)
	if !changed || len(views["tu-img"]) == 0 {
		t.Fatal("老超长工具输出应触发剪枝并写入 views")
	}
	if len(pruned[1].Content[0].Images) != 1 {
		t.Fatal("PruneOldResults 必须完整保留 image 块")
	}
	withheld := ApplyWithheld(msgs, []string{"tu-img"})
	if len(withheld[1].Content[0].Images) != 1 || !strings.Contains(withheld[1].Content[0].Result, "withheld") {
		t.Fatal("ApplyWithheld 必须收起文本但保留 image 块")
	}
}

func TestCompactFourLevelsAndIdleL1Only(t *testing.T) {
	now := time.Now()
	msgs := make([]llm.Message, 10)
	for i := range msgs {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		msgs[i] = llm.Message{
			Role:      role,
			Content:   []llm.Content{{Type: "text", Text: strings.Repeat("对话内容 ", 400)}},
			Timestamp: now.Add(time.Duration(i) * time.Second).UnixMilli(),
		}
	}

	// 1. L1 热缓存分叉成功。
	res1, err := Compact(context.Background(), CompactRequest{
		SessionID:     "s1",
		WindowTokens:  32_000,
		LastRequestAt: now.Add(-1 * time.Minute),
		Now:           now,
		Messages:      msgs,
		Summarize: func(context.Context, string, []llm.Message, int) (string, error) {
			return "## Goal\nDone", nil
		},
	})
	if err != nil || !res1.Compacted || res1.Entry.Via != "fork" {
		t.Fatalf("热缓存期内应走 L1 fork，got via=%q compacted=%v err=%v", res1.Entry.Via, res1.Compacted, err)
	}
	if eff := EffectiveMessages(msgs, res1.Record); len(eff) >= len(msgs) {
		t.Fatalf("压缩后有效窗口条数应显著减少：before=%d after=%d", len(msgs), len(eff))
	}

	// 2. 空闲压缩仅跑 L1：失败必须直接返回错误且不降级。
	_, errIdle := Compact(context.Background(), CompactRequest{
		SessionID:     "s1",
		IdleOnly:      true,
		WindowTokens:  32_000,
		LastRequestAt: now.Add(-1 * time.Minute),
		Now:           now,
		Messages:      msgs,
		Summarize: func(context.Context, string, []llm.Message, int) (string, error) {
			return "", errors.New("upstream busy")
		},
	})
	if errIdle == nil {
		t.Fatal("IdleOnly L1 失败时应撤回报错而非静默降级")
	}

	// 3. 模型全挂时自动降级 L3 本地机械整理。
	res3, err := Compact(context.Background(), CompactRequest{
		SessionID:    "s1",
		Manual:       true,
		Note:         "保留认证细节",
		WindowTokens: 32_000,
		Now:          now,
		Messages:     msgs,
		Summarize: func(context.Context, string, []llm.Message, int) (string, error) {
			return "", errors.New("offline")
		},
	})
	if err != nil || !res3.Compacted || res3.Entry.Via != "fallback" {
		t.Fatalf("离线应降级 L3 fallback，got via=%q err=%v", res3.Entry.Via, err)
	}
	if !strings.Contains(res3.Entry.Head[0].Text(), "保留认证细节") || !strings.Contains(res3.Entry.Head[0].Text(), "recall") {
		t.Fatalf("压缩头应包含 <standing-request> 与 recall 提示：%s", res3.Entry.Head[0].Text())
	}
}

func TestBreakdownProjectInstructionsAndCompactionEdgeCases(t *testing.T) {
	// 1. projectInstructions 驼峰 ID 必须准确归入 Conventions 分段。
	est := EstimateContext(BreakdownInput{
		Sections: []SectionInput{
			{ID: "identity", Text: "You are Plume."},
			{ID: "projectInstructions", Text: strings.Repeat("项目规则约定", 80)},
		},
	})
	if est.Conventions <= 0 {
		t.Fatalf("projectInstructions 应归入 Conventions 分段，got=%+v", est)
	}

	// 2. ChooseSplitIndex 必须向前对齐到非纯 tool_result 的 RoleUser，避免压缩头后直连 RoleAssistant。
	now := time.Now()
	altMsgs := make([]llm.Message, 8)
	for i := range altMsgs {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		altMsgs[i] = llm.Message{
			Role:      role,
			Content:   []llm.Content{{Type: "text", Text: strings.Repeat("长段内容", 300)}},
			Timestamp: now.Add(time.Duration(i) * time.Second).UnixMilli(),
		}
	}
	split := ChooseSplitIndex(altMsgs, 1200)
	if split > 0 && (altMsgs[split].Role != llm.RoleUser || altMsgs[split].IsToolResultOnly()) {
		t.Fatalf("ChooseSplitIndex 必须落在非 tool_result 的 RoleUser 边界，got split=%d role=%s", split, altMsgs[split].Role)
	}

	// 3. IdleOnly 缺少 Summarize 或不在热缓存期内时必须立刻拒绝且不执行本地降级。
	if _, err := Compact(context.Background(), CompactRequest{
		SessionID:     "s-idle",
		IdleOnly:      true,
		WindowTokens:  32_000,
		LastRequestAt: now.Add(-1 * time.Minute),
		Now:           now,
		Messages:      altMsgs,
		Summarize:     nil,
	}); err == nil {
		t.Fatal("IdleOnly 无 Summarize 时应拒绝执行")
	}
	if _, err := Compact(context.Background(), CompactRequest{
		SessionID:     "s-idle",
		IdleOnly:      true,
		WindowTokens:  32_000,
		LastRequestAt: now.Add(-10 * time.Minute),
		Now:           now,
		Messages:      altMsgs,
		Summarize: func(context.Context, string, []llm.Message, int) (string, error) {
			return "ok", nil
		},
	}); err == nil {
		t.Fatal("IdleOnly 超过 5 分钟热缓存窗应拒绝执行")
	}

	// 4. 已有超出长度的失效边界记录时，压缩应安全忽略失效边界而非错位崩坏。
	staleRec := session.ContextRecord{
		Compactions: []session.CompactionEntry{{
			At:       now.Add(-time.Hour).UnixMilli(),
			KeptFrom: 999,
			Head:     []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "old"}}}},
		}},
	}
	resStale, err := Compact(context.Background(), CompactRequest{
		SessionID:    "s-stale",
		Manual:       true,
		WindowTokens: 32_000,
		Now:          now,
		Messages:     altMsgs,
		Record:       staleRec,
	})
	if err != nil || !resStale.Compacted {
		t.Fatalf("失效边界不应阻塞正常压缩：compacted=%v err=%v", resStale.Compacted, err)
	}
	if resStale.Entry.KeptFrom <= 0 || resStale.Entry.KeptFrom >= len(altMsgs) {
		t.Fatalf("新边界下标应在合法范围内，got=%d", resStale.Entry.KeptFrom)
	}
}
