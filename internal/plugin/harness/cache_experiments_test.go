// cache_experiments_test.go 实现 Master Plan §4.3 离线与并发基准对照实验入口：
// 1) 两阶段事件 + 面板锚点 + 权限移出前缀 20 步缓存收益对照；
// 2) Anthropic 1 vs 2 缓存断点与 OpenAI prompt_cache_key 粒度对照；
// 3) 延迟工具池可调阈值（1500/3000/5000 token × 15/50/200 工具）对照；
// 4) 小记忆直联可调阈值（1/2/4 KiB）与薄索引 + memory:// 对照；
// 5) 多会话并发编译 P95 延迟与并发记忆删除/插件卸载/权限切档零旧世代泄露压测。
package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/commands/memory"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

type experimentStubTool struct {
	name     string
	pluginID string
	desc     string
	schema   map[string]any
	readOnly bool
}

func (t experimentStubTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: t.name, Description: t.desc, InputSchema: t.schema}
}
func (t experimentStubTool) ReadOnly() bool { return t.readOnly }
func (t experimentStubTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: t.name, Plugin: t.pluginID, Category: "plugin"}
}
func (t experimentStubTool) Execute(context.Context, *agent.ToolContext, json.RawMessage) agent.ToolOutput {
	return agent.ToolOutput{Content: "ok"}
}

func TestTwoPhaseEventAndPermissionCacheGain(t *testing.T) {
	const totalSteps = 20
	compiler := prompt.NewContextCompiler()
	upgradedTracker := compaction.NewSpendPrefixTracker()
	legacyTracker := compaction.NewSpendPrefixTracker()
	pricing := &llm.ModelPricing{Input: 3.0, Output: 15.0, CacheRead: ptrFloat(0.3), CacheWrite: ptrFloat(3.75)}
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	cwd := t.TempDir()
	persona, _ := prompt.BuiltinPersona("general")

	var upgradedHits, legacyHits int
	var upgradedHistory, legacyHistory []llm.Message

	for step := 0; step < totalSteps; step++ {
		permMode := "ask"
		if step%3 == 1 {
			permMode = "auto"
		} else if step%3 == 2 {
			permMode = "full"
		}
		panelSnap := fmt.Sprintf("<workspace_panel_state>tab=%d</workspace_panel_state>", step)
		userMsg := llm.Message{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: fmt.Sprintf("step %d request", step)}},
			Timestamp: now.Add(time.Duration(step) * time.Second).UnixMilli(),
		}
		// 升级方案：两阶段提交把每轮面板锚点固定在本轮用户消息，权限切换仅追加到 H2 事件流，绝不改写历史或 S0-S3 前缀。
		upgradedHistory = appendPanelContextToLastUserMsg(append(upgradedHistory, userMsg), panelSnap)
		var events []prompt.EventInput
		if step > 0 {
			events = append(events, prompt.PolicyChangedEvent("prev", permMode, false, userMsg.Timestamp))
		}
		plan := compiler.Compile(prompt.CompileInput{
			SessionID: "sess-upgraded",
			TurnID:    "turn-1",
			StepIndex: step,
			CWD:       cwd,
			Persona:   persona,
			Tone:      prompt.ToneFriendly,
			History:   upgradedHistory,
			Events:    events,
			Now:       now,
		})
		upStep := &compaction.SpendStepContext{
			System:   llm.JoinSystemSegments(plan.RenderedSystem),
			Sections: planSegmentsToSectionInputs(plan.PrefixSegments),
			Messages: plan.History,
		}
		upUsage := simulateCacheUsage(upgradedTracker, "sess-upgraded", "anthropic", "claude-sonnet", upStep, step)
		upRec := session.SpendRecord{
			SessionID:  "sess-upgraded",
			Provider:   "anthropic",
			Model:      "claude-sonnet",
			Input:      upUsage.Input,
			Output:     upUsage.Output,
			CacheRead:  upUsage.CacheRead,
			CacheWrite: upUsage.CacheWrite,
		}
		upgradedTracker.PopulateSpendRecord(&upRec, upStep, llm.Message{Usage: &upUsage}, pricing)
		upAttr, _ := upgradedTracker.LastAttribution("sess-upgraded")
		if step > 0 && upAttr.Cause == "" {
			upgradedHits++
		}

		// 旧方案基线：把权限档位与面板状态直接拼接进静态 S1 系统提示词，导致每步前缀失效。
		legacyHistory = append(legacyHistory, userMsg)
		legacySections := append(planSegmentsToSectionInputs(plan.PrefixSegments), compaction.SectionInput{
			ID:       "legacy_runtime_state",
			Layer:    "S1_persona_role",
			Category: "system",
			Text:     fmt.Sprintf("Permission: %s | Panel: %s | Step: %d", permMode, panelSnap, step),
		})
		legStep := &compaction.SpendStepContext{
			System:   upStep.System + "\n" + legacySections[len(legacySections)-1].Text,
			Sections: legacySections,
			Messages: legacyHistory,
		}
		legUsage := simulateCacheUsage(legacyTracker, "sess-legacy", "anthropic", "claude-sonnet", legStep, step)
		legRec := session.SpendRecord{
			SessionID:  "sess-legacy",
			Provider:   "anthropic",
			Model:      "claude-sonnet",
			Input:      legUsage.Input,
			Output:     legUsage.Output,
			CacheRead:  legUsage.CacheRead,
			CacheWrite: legUsage.CacheWrite,
		}
		legacyTracker.PopulateSpendRecord(&legRec, legStep, llm.Message{Usage: &legUsage}, pricing)
		legAttr, _ := legacyTracker.LastAttribution("sess-legacy")
		if step > 0 && legAttr.Cause == "" {
			legacyHits++
		}

		replyMsg := llm.Message{
			Role:      llm.RoleAssistant,
			Content:   []llm.Content{{Type: "text", Text: fmt.Sprintf("step %d reply", step)}},
			Timestamp: now.Add(time.Duration(step)*time.Second + 500*time.Millisecond).UnixMilli(),
		}
		// 受理后把已落盘的持久化 H2 事件与助手回复一并保留在升级历史前缀中，确保跨步逐字节命中。
		for _, ev := range events {
			if ev.Persist {
				upgradedHistory = append(upgradedHistory, prompt.RenderEventMessage(ev, now))
			}
		}
		upgradedHistory = append(upgradedHistory, replyMsg)
		legacyHistory = append(legacyHistory, replyMsg)
	}

	if upgradedHits < totalSteps-1 {
		t.Fatalf("upgraded two-phase/out-of-prefix layout expected >=%d/%d hits, got %d", totalSteps-1, totalSteps-1, upgradedHits)
	}
	if legacyHits >= upgradedHits {
		t.Fatalf("upgraded layout (%d) must strictly outperform legacy dynamic-prefix baseline (%d)", upgradedHits, legacyHits)
	}
	t.Logf("two_phase_20step_cache upgraded_hits=%d/%d legacy_hits=%d/%d", upgradedHits, totalSteps-1, legacyHits, totalSteps-1)
}

func TestBreakpointAndCacheKeyGranularityComparison(t *testing.T) {
	compiler := prompt.NewContextCompiler()
	persona, _ := prompt.BuiltinPersona("general")
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	cwd := t.TempDir()

	// 编译两步：S0 宪章保持不变，第 2 步轮换 S3 知识段（记忆/工具目录变化）。
	buildPlan := func(s3Text string, epoch uint64) prompt.ContextPlan {
		return compiler.Compile(prompt.CompileInput{
			SessionID: "sess-bp",
			TurnID:    "turn-bp",
			Version:   agent.ContextVersion{Epoch: epoch},
			CWD:       cwd,
			Persona:   persona,
			Tone:      prompt.ToneFriendly,
			ExtraSegments: []prompt.ExtraSegmentInput{{
				ID:       "memory",
				Layer:    prompt.LayerKnowledgeIndex,
				Category: "memory",
				Origin:   "memory",
				RawText:  s3Text,
				Priority: 2,
			}},
			Now: now,
		})
	}
	plan1 := buildPlan("memory snapshot v1", 1)
	plan2 := buildPlan("memory snapshot v2 updated", 2)

	// Anthropic 1 断点（仅整块单段）vs 2 断点（S0 独立断点 + S1..S3 尾部断点）：
	// 当 S3 变化时，1 断点整块失效（0% S0 复用）；2 断点下 RenderedSystem[0]（S0）逐字节完全一致可命中前缀缓存。
	if len(plan1.RenderedSystem) < 2 || len(plan2.RenderedSystem) < 2 {
		t.Fatalf("expected >=2 rendered system breakpoints, got %d / %d", len(plan1.RenderedSystem), len(plan2.RenderedSystem))
	}
	twoBPCharterHit := plan1.RenderedSystem[0].Text == plan2.RenderedSystem[0].Text
	oneBPFullHit := llm.JoinSystemSegments(plan1.RenderedSystem) == llm.JoinSystemSegments(plan2.RenderedSystem)
	if !twoBPCharterHit || oneBPFullHit {
		t.Fatalf("expected 2-breakpoint S0 hit (%v) while 1-breakpoint full string misses (%v)", twoBPCharterHit, oneBPFullHit)
	}

	// OpenAI prompt_cache_key 粒度对照：按 session vs 按 session+epoch。
	keySessionOnly := func(sid string, _ uint64) string { return "plume:" + sid }
	keySessionEpoch := func(sid string, epoch uint64) string { return fmt.Sprintf("plume:%s:e%d", sid, epoch) }
	if keySessionOnly("sess-bp", 1) != keySessionOnly("sess-bp", 2) {
		t.Fatal("session-only key unexpectedly changed")
	}
	if keySessionEpoch("sess-bp", 1) == keySessionEpoch("sess-bp", 2) {
		t.Fatal("session+epoch cache key must separate revoked epochs cleanly")
	}

	// SpendPrefixTracker 精准识别第 1 个分歧段为 S3 memory 而非 S0 charter。
	tr := compaction.NewSpendPrefixTracker()
	step1 := &compaction.SpendStepContext{System: llm.JoinSystemSegments(plan1.RenderedSystem), Sections: planSegmentsToSectionInputs(plan1.PrefixSegments)}
	step2 := &compaction.SpendStepContext{System: llm.JoinSystemSegments(plan2.RenderedSystem), Sections: planSegmentsToSectionInputs(plan2.PrefixSegments)}
	u1 := llm.Usage{Input: 4000, Output: 50, CacheWrite: 4000}
	tr.PopulateSpendRecord(&session.SpendRecord{
		SessionID: "sess-bp", Provider: "anthropic", Model: "claude-sonnet",
		Input: u1.Input, Output: u1.Output, CacheWrite: u1.CacheWrite,
	}, step1, llm.Message{Usage: &u1}, nil)
	u2 := llm.Usage{Input: 2500, Output: 50, CacheRead: 1500}
	tr.PopulateSpendRecord(&session.SpendRecord{
		SessionID: "sess-bp", Provider: "anthropic", Model: "claude-sonnet",
		Input: u2.Input, Output: u2.Output, CacheRead: u2.CacheRead,
	}, step2, llm.Message{Usage: &u2}, nil)
	attr, ok := tr.LastAttribution("sess-bp")
	if !ok || attr.FirstDivergedID != "memory" {
		t.Fatalf("expected first diverged segment to be memory, got ok=%v attr=%+v", ok, attr)
	}
	t.Logf("breakpoint_comparison s0_hit_2bp=%v full_hit_1bp=%v first_diverged=%s cause=%s", twoBPCharterHit, oneBPFullHit, attr.FirstDivergedID, attr.Cause)
}

func TestDeferredToolPoolThresholdComparison(t *testing.T) {
	thresholds := []int{1500, 3000, 5000}
	toolCounts := []int{15, 50, 200}

	for _, count := range toolCounts {
		reg := agent.NewRegistry()
		reg.RegisterTool(experimentStubTool{name: agent.ProxyToolSearch, pluginID: "plume.mcp", readOnly: true})
		reg.RegisterTool(experimentStubTool{name: agent.ProxyToolCall, pluginID: "plume.mcp", readOnly: false})
		defs := []llm.ToolDefinition{
			{Name: agent.ProxyToolSearch, Description: "search deferred tools", InputSchema: map[string]any{"type": "object"}},
			{Name: agent.ProxyToolCall, Description: "call deferred tool", InputSchema: map[string]any{"type": "object"}},
		}
		metas := []prompt.ToolMeta{
			{Name: agent.ProxyToolSearch, Plugin: "plume.mcp", Category: "mcp", Builtin: true},
			{Name: agent.ProxyToolCall, Plugin: "plume.mcp", Category: "mcp", Builtin: true},
		}
		for i := 0; i < count; i++ {
			name := fmt.Sprintf("ext.pkg.tool_%03d", i)
			desc := fmt.Sprintf("External plugin tool #%d performing structured domain queries with extended schema documentation.", i)
			schema := map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":   map[string]any{"type": "string", "description": strings.Repeat("filter specification ", 8)},
					"limit":   map[string]any{"type": "integer", "description": "maximum returned items"},
					"options": map[string]any{"type": "object", "description": strings.Repeat("nested parameter spec ", 8)},
				},
			}
			tl := experimentStubTool{name: name, pluginID: "community.suite", desc: desc, schema: schema, readOnly: true}
			reg.RegisterPluginTool("community.suite", tl)
			defs = append(defs, tl.Definition())
			metas = append(metas, tl.Meta())
		}

		for _, thresh := range thresholds {
			pool := agent.PlanToolPool(agent.ToolPoolInput{
				SessionID:           fmt.Sprintf("sess-%d-%d", count, thresh),
				ContextEpoch:        1,
				EligibleDefs:        defs,
				EligibleMetas:       metas,
				Registry:            reg,
				DeferTokenThreshold: thresh,
			})
			directTokens := compaction.EstimateToolsTokens(pool.DirectDefs)
			fullTokens := compaction.EstimateToolsTokens(defs)
			if count == 200 && !pool.ExposeProxy {
				t.Fatalf("200 tools at threshold=%d must trigger deferred pool", thresh)
			}
			if pool.ExposeProxy && directTokens >= fullTokens {
				t.Fatalf("deferred pool must shrink direct tool tokens: direct=%d full=%d", directTokens, fullTokens)
			}
			// 重复规划同一配置必须产出完全一致的直曝列表与目录文本以守住缓存哈希。
			pool2 := agent.PlanToolPool(agent.ToolPoolInput{
				SessionID:           fmt.Sprintf("sess-%d-%d", count, thresh),
				ContextEpoch:        1,
				EligibleDefs:        defs,
				EligibleMetas:       metas,
				Registry:            reg,
				DeferTokenThreshold: thresh,
			})
			if pool.CatalogSection != pool2.CatalogSection || len(pool.DirectDefs) != len(pool2.DirectDefs) {
				t.Fatalf("PlanToolPool must be deterministic at count=%d thresh=%d", count, thresh)
			}
			t.Logf("deferred_pool tools=%d thresh=%d deferred=%d direct_tokens=%d full_tokens=%d", count, thresh, len(pool.Deferred), directTokens, fullTokens)
		}
	}
}

func TestMemoryInlineThresholdComparison(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cwd := t.TempDir()
	store := memory.NewStore(dataDir, nil)

	// 写入约 ~2.6 KiB 用户记忆，恰好跨越 1 KiB / 2 KiB / 4 KiB 三档对照阈值。
	for i := 0; i < 16; i++ {
		line := fmt.Sprintf("Architecture convention #%02d: %s", i, strings.Repeat("keep boundaries strict and deterministic; ", 3))
		if _, err := store.AddUserEntry(line); err != nil {
			t.Fatalf("AddUserEntry %d: %v", i, err)
		}
	}

	thresholds := []int{1024, 2048, 4096}
	results := make(map[int]memory.ThinIndexResult, len(thresholds))
	for _, thresh := range thresholds {
		res, err := store.BuildThinIndex(ctx, memory.ThinIndexOptions{
			SessionID:            "sess-mem-exp",
			ProjectCWD:           cwd,
			MemoryAccess:         "readwrite",
			InlineThresholdBytes: thresh,
		})
		if err != nil {
			t.Fatalf("BuildThinIndex thresh=%d: %v", thresh, err)
		}
		if strings.TrimSpace(res.Text) == "" {
			t.Fatalf("BuildThinIndex thresh=%d returned empty text", thresh)
		}
		results[thresh] = res
		t.Logf("memory_inline_threshold thresh=%d inlined=%v total_bytes=%d rendered_bytes=%d entries=%d",
			thresh, res.Inlined, res.TotalBytes, len(res.Text), len(res.EntryIDs))
	}

	// 1 KiB 应切入薄索引（含 memory:// 读取指引），4 KiB 应全量直联；且全程纯只读绝不推进 LastPromptedAt。
	if results[1024].Inlined {
		t.Fatalf("expected 1 KiB threshold to switch to thin index, totalBytes=%d", results[1024].TotalBytes)
	}
	if !strings.Contains(results[1024].Text, "memory://") {
		t.Fatalf("thin index must guide model to memory:// on-demand read:\n%s", results[1024].Text)
	}
	if !results[4096].Inlined {
		t.Fatalf("expected 4 KiB threshold to inline small corpus, totalBytes=%d", results[4096].TotalBytes)
	}
	entries, err := store.ListEntries(ctx, cwd, memory.EntryFilter{Scope: memory.ScopeUser})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.LastPromptedAt != 0 {
			t.Fatalf("BuildThinIndex experiment must remain pure read-only, got LastPromptedAt=%d on %s", e.LastPromptedAt, e.ID)
		}
	}
}

func TestConcurrentSessionCompileAndRevocationIsolation(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	reg := agent.NewRegistry()
	reg.RegisterPluginTool("plugin.alpha", experimentStubTool{name: "alpha_read", pluginID: "plugin.alpha", readOnly: true})
	k := agent.NewKernel(st, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	cwd := t.TempDir()

	const numSessions = 6
	const itersPerSession = 20
	sessionIDs := make([]string, numSessions)
	for i := 0; i < numSessions; i++ {
		sum, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: cwd})
		if err != nil {
			t.Fatal(err)
		}
		sessionIDs[i] = sum.ID
	}

	var (
		wg            sync.WaitGroup
		latMu         sync.Mutex
		latencies     []time.Duration
		staleAdmitted atomic.Int64
		staleBlocked  atomic.Int64
	)

	// 并发写者：持续在多会话上交错触发隐私撤销、插件启停与权限切换。
	stopMut := make(chan struct{})
	var mutWG sync.WaitGroup
	mutWG.Add(1)
	go func() {
		defer mutWG.Done()
		toggle := false
		for i := 0; ; i++ {
			select {
			case <-stopMut:
				return
			default:
			}
			sid := sessionIDs[i%numSessions]
			_ = k.RevokeSessionPrivacy(ctx, sid, nil, "")
			toggle = !toggle
			reg.SetPluginEnabled("plugin.alpha", toggle)
			time.Sleep(time.Millisecond)
		}
	}()

	for _, sid := range sessionIDs {
		sid := sid
		wg.Add(1)
		go func() {
			defer wg.Done()
			compiler := prompt.NewContextCompiler()
			for step := 0; step < itersPerSession; step++ {
				perm := agent.PermissionAsk
				if step%2 == 1 {
					perm = agent.PermissionAuto
				}
				start := time.Now()
				state, err := k.ContextResolver().Resolve(ctx, agent.ResolveInput{
					SessionID:  sid,
					TurnID:     fmt.Sprintf("turn-%s-%d", sid, step),
					StepIndex:  step,
					Purpose:    agent.PurposeConversation,
					Request:    agent.TurnRequest{SessionID: sid, Scope: workspace.Scope{CWD: cwd}},
					Permission: perm,
				})
				if err != nil {
					t.Errorf("resolve %s: %v", sid, err)
					return
				}
				plan := compiler.Compile(prompt.CompileInput{
					SessionID: sid,
					TurnID:    state.TurnID,
					StepIndex: step,
					Version:   state.Version,
					CWD:       cwd,
					Persona:   state.Persona.Persona,
					Tone:      state.Persona.Tone,
					Now:       time.Now(),
				})
				elapsed := time.Since(start)
				latMu.Lock()
				latencies = append(latencies, elapsed)
				latMu.Unlock()

				// 严格核验：凡是超过当前最新世代的陈旧计划必须被 RequestGate 拦截；准入时绝不允许旧世代通过。
				release, admitErr := k.RequestGate().Admit(ctx, sid, plan.Version)
				if admitErr != nil {
					if errorsIsStale(admitErr) {
						staleBlocked.Add(1)
					}
					continue
				}
				// 持读锁期间确认持久库世代与准入计划严格一致（零旧世代泄露）。
				curRec, recErr := st.Context(ctx, sid)
				if recErr == nil && (curRec.State.Epoch != plan.Version.Epoch || curRec.State.RevocationGen != plan.Version.RevocationGen) {
					staleAdmitted.Add(1)
				}
				release()
			}
		}()
	}

	wg.Wait()
	close(stopMut)
	mutWG.Wait()

	if staleAdmitted.Load() != 0 {
		t.Fatalf("RequestGate leaked %d stale-epoch requests under concurrent revocation", staleAdmitted.Load())
	}
	slices.Sort(latencies)
	p95 := latencies[int(float64(len(latencies)-1)*0.95)]
	t.Logf("concurrent_compile_isolation samples=%d p95=%s stale_blocked=%d stale_admitted=%d",
		len(latencies), p95, staleBlocked.Load(), staleAdmitted.Load())
}

func BenchmarkTwoPhaseEventPrefixStability(b *testing.B) {
	compiler := prompt.NewContextCompiler()
	persona, _ := prompt.BuiltinPersona("general")
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	cwd := b.TempDir()
	hist := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hello"}}, Timestamp: now.UnixMilli()}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = compiler.Compile(prompt.CompileInput{
			SessionID: "bench-sess",
			TurnID:    "bench-turn",
			StepIndex: i,
			CWD:       cwd,
			Persona:   persona,
			Tone:      prompt.ToneFriendly,
			History:   hist,
			Events:    []prompt.EventInput{prompt.PolicyChangedEvent("ask", "auto", false, now.UnixMilli())},
			Now:       now,
		})
	}
}

func BenchmarkDeferredToolPoolThresholds(b *testing.B) {
	reg := agent.NewRegistry()
	defs := []llm.ToolDefinition{
		{Name: agent.ProxyToolSearch, Description: "search", InputSchema: map[string]any{"type": "object"}},
		{Name: agent.ProxyToolCall, Description: "call", InputSchema: map[string]any{"type": "object"}},
	}
	metas := []prompt.ToolMeta{
		{Name: agent.ProxyToolSearch, Plugin: "plume.mcp", Builtin: true},
		{Name: agent.ProxyToolCall, Plugin: "plume.mcp", Builtin: true},
	}
	for i := 0; i < 50; i++ {
		name := fmt.Sprintf("bench.tool_%02d", i)
		tl := experimentStubTool{name: name, pluginID: "community.bench", desc: strings.Repeat("tool description ", 8), readOnly: true}
		reg.RegisterPluginTool("community.bench", tl)
		defs = append(defs, tl.Definition())
		metas = append(metas, tl.Meta())
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = agent.PlanToolPool(agent.ToolPoolInput{
			SessionID:           "bench-pool",
			ContextEpoch:        1,
			EligibleDefs:        defs,
			EligibleMetas:       metas,
			Registry:            reg,
			DeferTokenThreshold: 3000,
		})
	}
}

func BenchmarkMemoryInlineThresholds(b *testing.B) {
	ctx := context.Background()
	dataDir := b.TempDir()
	cwd := b.TempDir()
	store := memory.NewStore(dataDir, nil)
	for i := 0; i < 12; i++ {
		_, _ = store.AddUserEntry(fmt.Sprintf("Benchmark convention %d: %s", i, strings.Repeat("rule ", 12)))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = store.BuildThinIndex(ctx, memory.ThinIndexOptions{
			SessionID:            "bench-mem",
			ProjectCWD:           cwd,
			MemoryAccess:         "readwrite",
			InlineThresholdBytes: 2048,
		})
	}
}

func BenchmarkPromptBreakpointLayout(b *testing.B) {
	compiler := prompt.NewContextCompiler()
	persona, _ := prompt.BuiltinPersona("general")
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	cwd := b.TempDir()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = compiler.Compile(prompt.CompileInput{
			SessionID: "bench-bp",
			TurnID:    "bench-turn",
			CWD:       cwd,
			Persona:   persona,
			Tone:      prompt.ToneFriendly,
			ExtraSegments: []prompt.ExtraSegmentInput{{
				ID:       "memory",
				Layer:    prompt.LayerKnowledgeIndex,
				Category: "memory",
				Origin:   "memory",
				RawText:  "memory index snapshot",
				Priority: 2,
			}},
			Now: now,
		})
	}
}

func BenchmarkMultiSessionCompileLatency(b *testing.B) {
	compiler := prompt.NewContextCompiler()
	persona, _ := prompt.BuiltinPersona("general")
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	cwd := b.TempDir()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		idx := 0
		for pb.Next() {
			idx++
			_ = compiler.Compile(prompt.CompileInput{
				SessionID: fmt.Sprintf("bench-par-%d", idx%8),
				TurnID:    "bench-turn",
				StepIndex: idx,
				CWD:       cwd,
				Persona:   persona,
				Tone:      prompt.ToneFriendly,
				Now:       now,
			})
		}
	})
}

func planSegmentsToSectionInputs(segs []prompt.Segment) []compaction.SectionInput {
	out := make([]compaction.SectionInput, 0, len(segs))
	for _, s := range segs {
		text := s.RawText
		if text == "" {
			text = s.RenderedText
		}
		out = append(out, compaction.SectionInput{
			ID:       s.ID,
			Layer:    string(s.Layer),
			Category: s.Category,
			Origin:   s.Prov.Origin,
			Text:     text,
		})
	}
	return out
}

func simulateCacheUsage(tr *compaction.SpendPrefixTracker, sid, prov, mdl string, step *compaction.SpendStepContext, stepIdx int) llm.Usage {
	promptTokens := 3200 + stepIdx*120
	if stepIdx == 0 {
		return llm.Usage{Input: promptTokens, Output: 40, CacheWrite: promptTokens}
	}
	attr := tr.InspectStep(sid, prov, mdl, step, &llm.Usage{Input: 200, Output: 40, CacheRead: promptTokens - 200})
	if attr.Cause == "" && attr.FirstDivergedID == "" {
		return llm.Usage{Input: 150, Output: 40, CacheRead: promptTokens - 150}
	}
	return llm.Usage{Input: promptTokens, Output: 40, CacheWrite: promptTokens}
}

func ptrFloat(v float64) *float64 { return &v }

func errorsIsStale(err error) bool {
	return err != nil && strings.Contains(err.Error(), agent.ErrStaleContextVersion.Error())
}
