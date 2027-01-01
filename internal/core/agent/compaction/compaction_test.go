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

func TestChooseSplitIndexSingleTurnToolLoopAndNoConsecutiveAssistant(t *testing.T) {
	now := time.Now()
	// 构造单轮长工具循环：[U0, A0(tu), TR0, A1(tu), TR1, ..., A5(text)]，中间无新的真实用户消息。
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "排查全仓构建问题"}}, Timestamp: now.UnixMilli()},
	}
	for i := 0; i < 6; i++ {
		tuID := "call-" + string(rune('a'+i))
		msgs = append(msgs,
			llm.Message{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "text", Text: strings.Repeat("分析步骤说明 ", 180)},
					{Type: "tool_use", ID: tuID, Name: "read", Input: []byte(`{"path":"main.go"}`)},
				},
				Timestamp: now.Add(time.Duration(i*2+1) * time.Second).UnixMilli(),
			},
			llm.Message{
				Role: llm.RoleUser,
				Content: []llm.Content{
					{Type: "tool_result", ToolUseID: tuID, Name: "read", Result: strings.Repeat("大段工具输出内容 ", 260)},
				},
				Timestamp: now.Add(time.Duration(i*2+2) * time.Second).UnixMilli(),
			},
		)
	}
	msgs = append(msgs, llm.Message{
		Role:      llm.RoleAssistant,
		Content:   []llm.Content{{Type: "text", Text: "最终整理结论"}},
		Timestamp: now.Add(30 * time.Second).UnixMilli(),
	})

	split := ChooseSplitIndex(msgs, 1500)
	if split <= 0 {
		t.Fatalf("单轮多步工具循环应回退切分至安全工具步起点，got split=%d", split)
	}
	if msgs[split].Role != llm.RoleAssistant {
		t.Fatalf("单轮工具循环回退边界应落在 RoleAssistant 步首，got role=%q", msgs[split].Role)
	}
	for _, part := range msgs[split-1].Content {
		if part.Type == "tool_use" {
			t.Fatalf("回退边界前一条不得存在未配对 tool_use，prev=%+v", msgs[split-1])
		}
	}

	// 压缩结果拼接后，RoleAssistant 之前只能跟单条 RoleUser 摘要头，绝不产生连续两条 RoleAssistant。
	res, err := Compact(context.Background(), CompactRequest{
		SessionID:    "s-tool-loop",
		Manual:       true,
		WindowTokens: 16_000,
		Now:          now.Add(1 * time.Minute),
		Messages:     msgs,
		Summarize: func(context.Context, string, []llm.Message, int) (string, error) {
			return "已完成 6 步排查摘要", nil
		},
	})
	if err != nil || !res.Compacted {
		t.Fatalf("单轮工具循环应成功压缩，got compacted=%v err=%v", res.Compacted, err)
	}
	if len(res.Entry.Head) != 1 || res.Entry.Head[0].Role != llm.RoleUser {
		t.Fatalf("下接 RoleAssistant 时摘要头应为单条 RoleUser 防双 Assistant，got=%+v", res.Entry.Head)
	}
	eff := EffectiveMessages(msgs, res.Record)
	for i := 1; i < len(eff); i++ {
		if eff[i-1].Role == llm.RoleAssistant && eff[i].Role == llm.RoleAssistant {
			t.Fatalf("压缩后有效窗口出现连续双 RoleAssistant（idx=%d）", i)
		}
	}
}

func TestCompactL2IndependentChunkedPreservesPriorSummaryAndTools(t *testing.T) {
	now := time.Now()
	// 超过 1400 runes 的旧 <task-context>（含 <standing-request> 与正文内嵌标签字样），且 Synthetic=true。
	tailMarker := "LONG_PRIOR_TAIL_MARKER_MUST_SURVIVE"
	priorSummary := "<task-context>\n早期已确认架构选型：必须保持零 cgo 纯 Go 标准库。\n" +
		strings.Repeat("关键决策上下文详述段落。", 130) + "\n" + tailMarker + "\n</task-context>\n" +
		"<standing-request>\n始终保留回归验证结果\n</standing-request>"
	msgs := []llm.Message{
		{Role: llm.RoleUser, Synthetic: true, Content: []llm.Content{{Type: "text", Text: priorSummary}}, Timestamp: now.UnixMilli()},
		{Role: llm.RoleAssistant, Synthetic: true, Content: []llm.Content{{Type: "text", Text: "Understood."}}, Timestamp: now.Add(time.Second).UnixMilli()},
	}
	for i := 0; i < 10; i++ {
		tuID := "l2-tu-" + string(rune('a'+i))
		msgs = append(msgs,
			llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: strings.Repeat("历史讨论背景段落 ", 600)}}, Timestamp: now.Add(time.Duration(i*3+2) * time.Second).UnixMilli()},
			llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: tuID, Name: "grep", Input: []byte(`{"pattern":"KeepMe"}`)}}, Timestamp: now.Add(time.Duration(i*3+3) * time.Second).UnixMilli()},
			llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: tuID, Name: "grep", Result: "hit KeepMe in pkg/a.go"}}, Timestamp: now.Add(time.Duration(i*3+4) * time.Second).UnixMilli()},
		)
	}

	var prompts []string
	res, err := Compact(context.Background(), CompactRequest{
		SessionID:     "s-l2",
		Manual:        true,
		WindowTokens:  24_000,
		LastRequestAt: now.Add(-15 * time.Minute), // 超过热缓存窗口，直接走 L2 独立分段
		Now:           now,
		Messages:      msgs,
		Summarize: func(_ context.Context, _ string, in []llm.Message, _ int) (string, error) {
			if len(in) > 0 {
				prompts = append(prompts, in[0].Text())
			}
			return "阶段摘要#" + string(rune('0'+len(prompts))), nil
		},
	})
	if err != nil || !res.Compacted || res.Entry.Via != "independent" {
		t.Fatalf("应走 L2 independent 总结，got via=%q compacted=%v err=%v", res.Entry.Via, res.Compacted, err)
	}
	if len(prompts) == 0 {
		t.Fatal("L2 Summarize 应至少被调用一次")
	}
	if !strings.Contains(prompts[0], "Existing rolling summary so far:") {
		t.Fatalf("首段 L2 提示词必须通过 extractPriorTaskContext 注入滚存摘要，got=%q", prompts[0][:min(len(prompts[0]), 260)])
	}
	joined := strings.Join(prompts, "\n---\n")
	if !strings.Contains(joined, tailMarker) || !strings.Contains(joined, "始终保留回归验证结果") {
		t.Fatalf("L2 应完整保留超 1200 字旧 <task-context> 尾句与 <standing-request>")
	}
	if !strings.Contains(joined, "grep") || !strings.Contains(joined, "KeepMe") {
		t.Fatalf("L2 转录应序列化精简 tool_use/tool_result 内容")
	}
}

func TestCompactAfterPriorCompactionWithLongToolLoopAdvancesAndPreservesHistory(t *testing.T) {
	now := time.Now()
	// 场景：短首轮 [U0, A0] + 第二轮普通问题 U2 发起 8 步工具循环。
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "短首轮提问"}}, Timestamp: now.UnixMilli()},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "init-r", Name: "read", Input: []byte(`{"path":"docs/spec.md"}`)},
				{Type: "text", Text: "短首轮答复"},
			},
			Timestamp: now.Add(time.Second).UnixMilli(),
		},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "开始排查全仓大循环问题"}}, Timestamp: now.Add(2 * time.Second).UnixMilli()},
	}
	for i := 0; i < 8; i++ {
		tuID := "loop-tu-" + string(rune('a'+i))
		msgs = append(msgs,
			llm.Message{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "text", Text: strings.Repeat("排查中间步骤分析 ", 200)},
					{Type: "tool_use", ID: tuID, Name: "edit", Input: []byte(`{"path":"pkg/mod.go"}`)},
				},
				Timestamp: now.Add(time.Duration(3+i*2) * time.Second).UnixMilli(),
			},
			llm.Message{
				Role: llm.RoleUser,
				Content: []llm.Content{
					{Type: "tool_result", ToolUseID: tuID, Name: "edit", Result: strings.Repeat("大段工具执行输出 ", 240)},
				},
				Timestamp: now.Add(time.Duration(4+i*2) * time.Second).UnixMilli(),
			},
		)
	}
	msgs = append(msgs, llm.Message{
		Role:      llm.RoleAssistant,
		Content:   []llm.Content{{Type: "text", Text: "循环结束总结"}},
		Timestamp: now.Add(40 * time.Second).UnixMilli(),
	})

	// 第一次压缩落在 U2（生成 2 条 Head，prevHeadLen=2）。
	res1, err := Compact(context.Background(), CompactRequest{
		SessionID:    "s-recompact",
		Manual:       true,
		WindowTokens: 16_000,
		Now:          now.Add(1 * time.Minute),
		Messages:     msgs,
		Summarize: func(context.Context, string, []llm.Message, int) (string, error) {
			return "第一轮核心目标与架构约束 FIRST_COMPACT_MARKER", nil
		},
	})
	if err != nil || !res1.Compacted || len(res1.Entry.Head) != 2 {
		t.Fatalf("第一次普通压缩应成功且生成 2 条 Head，got compacted=%v headLen=%d err=%v", res1.Compacted, len(res1.Entry.Head), err)
	}

	// 第二次压缩（紧接长工具循环，无新普通用户消息）：绝不能死锁卡在 splitEff==prevHeadLen==2，必须切入工具步且降级 L3 时仍保留首次摘要与历史已读文件！
	res2, err := Compact(context.Background(), CompactRequest{
		SessionID:    "s-recompact",
		Manual:       true,
		WindowTokens: 16_000,
		Now:          now.Add(2 * time.Minute),
		Messages:     msgs,
		Record:       res1.Record,
		Summarize:    nil, // 同时验证二次压缩降级 L3 本地整理仍保留首次摘要与历史文件清单
	})
	if err != nil || !res2.Compacted {
		t.Fatalf("普通压缩后接长工具循环二次压缩不得死锁，got compacted=%v err=%v", res2.Compacted, err)
	}
	if res2.Entry.KeptFrom <= res1.Entry.KeptFrom {
		t.Fatalf("二次压缩必须严格推进 KeptFrom：first=%d second=%d", res1.Entry.KeptFrom, res2.Entry.KeptFrom)
	}
	if !strings.Contains(res2.Entry.Summary, "FIRST_COMPACT_MARKER") {
		t.Fatalf("二次压缩 L3 降级必须保留前次 <task-context> 核心摘要，got=%q", res2.Entry.Summary)
	}
	foundPriorRead := false
	for _, f := range res2.Entry.ReadFiles {
		if f == "docs/spec.md" {
			foundPriorRead = true
		}
	}
	if !foundPriorRead {
		t.Fatalf("二次压缩应继承首次压缩记录的 ReadFiles(docs/spec.md)，got=%v", res2.Entry.ReadFiles)
	}
	eff := EffectiveMessages(msgs, res2.Record)
	for i := 1; i < len(eff); i++ {
		if eff[i-1].Role == llm.RoleAssistant && eff[i].Role == llm.RoleAssistant {
			t.Fatalf("二次压缩工具循环后不得出现连续双 RoleAssistant（idx=%d）", i)
		}
	}
}

func TestComputeContextUsageAfterIgnoresPreCompactionUsage(t *testing.T) {
	now := time.Now()
	oldTs := now.Add(-2 * time.Minute).UnixMilli()
	compactedAt := now.Add(-1 * time.Minute).UnixMilli()
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "压缩后摘要"}}, Timestamp: compactedAt},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "很短的旧回复"}},
			Timestamp:  oldTs,
			FinishedAt: oldTs,
			Usage:      &llm.Usage{Input: 190_000, Output: 5_000, Total: 195_000},
		},
	}
	// 旧实测 Usage 早于 compactedAt，必须被忽略并回退到当前压缩后实际长度估算，不再误触发 ≥90% 二次自动压缩。
	used := ComputeContextUsageAfter(500, 0, msgs, compactedAt)
	if used.UsedTokens >= 20_000 {
		t.Fatalf("应忽略早于压缩时间的旧实测 Usage(195000)，got used=%+v", used)
	}
	// 若不传 compactedAt（为 0），则仍沿用实测 Usage。
	legacy := ComputeContextUsageAfter(500, 0, msgs, 0)
	if legacy.UsedTokens < 195_000 {
		t.Fatalf("未压缩时应优先使用实测 Usage，got=%+v", legacy)
	}
}

func TestEstimateContextSplitsToolsHookSectionsAndScalesMemoryFiles(t *testing.T) {
	est := EstimateContext(BreakdownInput{
		Sections: []SectionInput{
			{ID: "identity", Layer: "S1_persona_role", Category: "identity", Text: strings.Repeat("sys ", 100)},
			{ID: "projectInstructions:0", Layer: "S2_workspace_project", Category: "conventions", Origin: "project_authorized", Text: strings.Repeat("rule ", 400)},
			{ID: "skills", Layer: "S3_knowledge_index", Category: "skills", Origin: "plugin", Text: strings.Repeat("skill ", 80)},
			{ID: "memory", Layer: "S3_knowledge_index", Category: "memory", Origin: "memory", Text: strings.Repeat("mem ", 60)},
			{ID: "plugin:demo", Layer: "S3_knowledge_index", Category: "plugin", Origin: "plugin", Text: strings.Repeat("plug ", 40)},
		},
		MemoryFiles: []session.MemoryFileToken{
			{Path: "/repo/AGENTS.md", Kind: "conventions", Chars: 2000, Tokens: 4600},
			{Path: "/repo/mem.md", Kind: "memory", Chars: 400, Tokens: 600},
		},
		BuiltinTools:  []llm.ToolDefinition{{Name: "read", Description: strings.Repeat("builtin ", 40)}},
		MCPTools:      []llm.ToolDefinition{{Name: "mcp__gh__list", Description: strings.Repeat("mcp ", 30)}},
		SubagentTools: []llm.ToolDefinition{{Name: "task", Description: strings.Repeat("subagent ", 30)}},
		PluginTools:   []llm.ToolDefinition{{Name: "ext_tool", Description: strings.Repeat("plugin ", 30)}},
		Messages:      []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: strings.Repeat("msg ", 150)}}}},
		MeasuredTot:   1200,
	})
	sum := est.SystemPrompt + est.Conventions + est.Memory + est.Tools + est.MCPTools + est.Subagents + est.Plugins + est.Skills + est.Messages
	if sum != 1200 {
		t.Fatalf("缩放后各段之和应严格等于 1200，got=%d (%+v)", sum, est)
	}
	if est.Subagents <= 0 || est.Plugins <= 0 || est.MCPTools <= 0 || est.Skills <= 0 || est.Memory <= 0 {
		t.Fatalf("子智能体/插件/MCP/技能/记忆均应有非零占比，got=%+v", est)
	}
	if len(est.MemoryFiles) != 2 {
		t.Fatalf("应保留 2 份记忆文件记录，got=%+v", est.MemoryFiles)
	}
	if est.MemoryFiles[0].Tokens > est.Conventions || est.MemoryFiles[0].Tokens <= 0 {
		t.Fatalf("AGENTS.md 缩放后 token 不得超过父段 Conventions(%d)，got=%d", est.Conventions, est.MemoryFiles[0].Tokens)
	}
	if est.MemoryFiles[1].Tokens > est.Memory || est.MemoryFiles[1].Tokens <= 0 {
		t.Fatalf("mem.md 缩放后 token 不得超过父段 Memory(%d)，got=%d", est.Memory, est.MemoryFiles[1].Tokens)
	}
}

func TestCompactRespectsVendorHotCacheWindowOverride(t *testing.T) {
	now := time.Now()
	msgs := make([]llm.Message, 8)
	for i := range msgs {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		msgs[i] = llm.Message{
			Role:      role,
			Content:   []llm.Content{{Type: "text", Text: strings.Repeat("历史内容片段", 250)}},
			Timestamp: now.Add(time.Duration(i) * time.Second).UnixMilli(),
		}
	}

	// 默认 4.5 分钟热缓存窗下，30 分钟前的会话在 IdleOnly 下必须直接撤回。
	if _, err := Compact(context.Background(), CompactRequest{
		SessionID:     "s-hot-default",
		IdleOnly:      true,
		WindowTokens:  32_000,
		LastRequestAt: now.Add(-30 * time.Minute),
		Now:           now,
		Messages:      msgs,
		ForkSummarize: func(context.Context, string, int) (string, error) { return "## Goal\nforked", nil },
	}); err == nil {
		t.Fatal("default 270s hot window must reject 30m-old idle fork")
	}

	// 覆盖为 1 小时热缓存窗（如 DeepSeek）时，30 分钟前的会话仍可走 L1 热缓存分叉。
	res, err := Compact(context.Background(), CompactRequest{
		SessionID:      "s-hot-deepseek",
		IdleOnly:       true,
		WindowTokens:   32_000,
		HotCacheWindow: time.Hour,
		LastRequestAt:  now.Add(-30 * time.Minute),
		Now:            now,
		Messages:       msgs,
		ForkSummarize:  func(context.Context, string, int) (string, error) { return "## Goal\nforked", nil },
	})
	if err != nil || !res.Compacted || res.Entry.Via != "fork" {
		t.Fatalf("1h vendor hot cache window should permit L1 fork at 30m, got compacted=%v via=%q err=%v", res.Compacted, res.Entry.Via, err)
	}
}

func TestFinalizeEstimatePreservesAllStaticFieldsAndRefreshesMessages(t *testing.T) {
	oldAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newAt := oldAt.Add(10 * time.Minute)
	origFiles := []session.MemoryFileToken{{Path: "/repo/AGENTS.md", Kind: "conventions", Chars: 100, Tokens: 30}}
	rec := session.ContextRecord{
		Estimate: &session.ContextEstimate{
			SystemPrompt: 500,
			Conventions:  120,
			Memory:       80,
			Tools:        300,
			MCPTools:     210,
			Subagents:    95,
			Plugins:      140,
			Skills:       60,
			Messages:     9999,
			Overhead:     45,
			WindowTokens: 200_000,
			MemoryFiles:  origFiles,
			At:           oldAt.UnixMilli(),
			Compacted:    false,
		},
	}
	history := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "short compacted context"}}},
	}

	got := FinalizeEstimate(history, rec, newAt)
	if !got.Compacted {
		t.Fatal("FinalizeEstimate 必须置 Compacted=true")
	}
	if got.Subagents != 95 || got.Plugins != 140 || got.Overhead != 45 || got.WindowTokens != 200_000 {
		t.Fatalf("FinalizeEstimate 丢失静态/容量字段：%+v", got)
	}
	if got.SystemPrompt != 500 || got.Conventions != 120 || got.Memory != 80 || got.Tools != 300 || got.MCPTools != 210 || got.Skills != 60 {
		t.Fatalf("FinalizeEstimate 静态分段未继承：%+v", got)
	}
	if got.At != newAt.UnixMilli() {
		t.Fatalf("FinalizeEstimate 未刷新 At：got=%d want=%d", got.At, newAt.UnixMilli())
	}
	if got.Messages == 9999 || got.Messages <= 0 {
		t.Fatalf("FinalizeEstimate 未用压缩后消息重算 Messages：got=%d", got.Messages)
	}
	got.MemoryFiles[0].Tokens = 777
	if rec.Estimate.MemoryFiles[0].Tokens != 30 {
		t.Fatalf("FinalizeEstimate 未深拷贝 MemoryFiles，原值被串写为 %d", rec.Estimate.MemoryFiles[0].Tokens)
	}
}

func TestCompactAbortStopsFallbackChain(t *testing.T) {
	if Abort(nil) != nil {
		t.Fatal("Abort(nil) 应返回 nil")
	}
	if IsAbort(errors.New("plain")) {
		t.Fatal("普通错误不应识别为 Abort")
	}

	now := time.Now()
	msgs := make([]llm.Message, 10)
	for i := range msgs {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		msgs[i] = llm.Message{
			Role:      role,
			Content:   []llm.Content{{Type: "text", Text: strings.Repeat("需要压缩的历史片段 ", 320)}},
			Timestamp: now.Add(time.Duration(i) * time.Second).UnixMilli(),
		}
	}

	gateErr := errors.New("stale context version")

	// 1. L1 热缓存分叉返回 Abort：必须立即中止，既不调用 L2 Summarize 也不降级至 L3/L4。
	l2Calls := 0
	resL1, errL1 := Compact(context.Background(), CompactRequest{
		SessionID:     "s-abort-l1",
		Manual:        true,
		WindowTokens:  32_000,
		LastRequestAt: now.Add(-30 * time.Second),
		Now:           now,
		Messages:      msgs,
		ForkSummarize: func(context.Context, string, int) (string, error) {
			return "", Abort(gateErr)
		},
		Summarize: func(context.Context, string, []llm.Message, int) (string, error) {
			l2Calls++
			return "## Goal\nshould not run", nil
		},
	})
	if !errors.Is(errL1, gateErr) || !IsAbort(errL1) {
		t.Fatalf("L1 Abort 必须透传原错误并保留 IsAbort 标记，got err=%v", errL1)
	}
	if resL1.Compacted || l2Calls != 0 {
		t.Fatalf("L1 Abort 不得降级至 L2/L3/L4：compacted=%v l2Calls=%d", resL1.Compacted, l2Calls)
	}

	// 2. 冷缓存路径 L2 独立分段返回 Abort：必须立即中止，绝不降级至 L3 本地整理或 L4 丢弃。
	resL2, errL2 := Compact(context.Background(), CompactRequest{
		SessionID:    "s-abort-l2",
		Manual:       true,
		WindowTokens: 32_000,
		Now:          now,
		Messages:     msgs,
		Summarize: func(context.Context, string, []llm.Message, int) (string, error) {
			return "", Abort(gateErr)
		},
	})
	if !errors.Is(errL2, gateErr) || !IsAbort(errL2) {
		t.Fatalf("L2 Abort 必须透传原错误并保留 IsAbort 标记，got err=%v", errL2)
	}
	if resL2.Compacted {
		t.Fatalf("L2 Abort 不得降级至 L3/L4：got via=%q", resL2.Entry.Via)
	}
}
