package diagnostics

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func buildRealisticSubagentFixtures() (string, []any, func(agentIdx, round int) []any) {
	// 16KB 仿真系统提示词（含典型英文关键词：key, pass, basic, thought_process, utf-8）
	sysPrompt := strings.Repeat(
		"You are an autonomous coding subagent. Follow basic_rules, check mapKey and pass_rate, handle utf-8 and thought_process safely.\n",
		128,
	)
	tools := make([]any, 0, 16)
	for i := range 16 {
		tools = append(tools, map[string]any{
			"name":        fmt.Sprintf("tool_%02d", i),
			"description": "Execute workspace analysis with basic options, key filters, and utf-8 pass-through output.",
			"schema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":    map[string]any{"type": "string"},
					"pattern": map[string]any{"type": "string"},
					"limit":   map[string]any{"type": "integer"},
				},
			},
		})
	}
	// 12KB 仿真代码/工具输出块（混排代码与普通词，少量带待脱敏凭据）
	codeBlock := strings.Repeat(
		"func inspectKey(basicCfg map[string]any, passCount int) string { // thought_process utf-8 height_px\n\treturn fmt.Sprintf(\"max_tokens=%d key=%v\", passCount, basicCfg[\"primary_key\"])\n}\n",
		64,
	)
	makePair := func(agentIdx, round int) []any {
		callMsg := map[string]any{
			"role": "assistant",
			"content": []any{
				map[string]any{"type": "thinking", "thinking": fmt.Sprintf("agent %d round %d planning", agentIdx, round), "signature": "sig-drop-me"},
				map[string]any{"type": "tool_use", "id": fmt.Sprintf("call-%d-%d", agentIdx, round), "name": "read", "input": map[string]any{"path": fmt.Sprintf("pkg/mod_%d/file_%d.go", agentIdx, round)}},
			},
		}
		extra := ""
		if round == 1 {
			extra = "\nAuthorization: Bearer sk-proj-secret1234567890abcdefghij\n"
		}
		resMsg := map[string]any{
			"role": "user",
			"content": []any{
				map[string]any{
					"type":        "tool_result",
					"tool_use_id": fmt.Sprintf("call-%d-%d", agentIdx, round),
					"content":     fmt.Sprintf("// agent=%d round=%d\n%s%s", agentIdx, round, codeBlock, extra),
				},
			},
		}
		return []any{callMsg, resMsg}
	}
	return sysPrompt, tools, makePair
}

func TestDiagnostics8ConcurrentSubagentsMemoryBounded(t *testing.T) {
	const (
		numAgents = 8
		numRounds = 25
	)
	st, err := Open(filepath.Join(t.TempDir(), "diag-stress.db"))
	if err != nil {
		t.Fatalf("Open diagnostics.db: %v", err)
	}
	defer func() { _ = st.Close() }()

	sysPrompt, tools, makePair := buildRealisticSubagentFixtures()

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()

	var wg sync.WaitGroup
	for a := range numAgents {
		wg.Add(1)
		go func(agentIdx int) {
			defer wg.Done()
			sid := fmt.Sprintf("subagent-%02d", agentIdx)
			msgs := make([]any, 0, numRounds*2+1)
			msgs = append(msgs, map[string]any{
				"role":    "user",
				"content": fmt.Sprintf("Task for agent %d: inspect workspace and report findings.", agentIdx),
			})
			for r := 1; r <= numRounds; r++ {
				msgs = append(msgs, makePair(agentIdx, r)...)
				reqID := fmt.Sprintf("req-%02d-%02d", agentIdx, r)
				st.RecordRequest(Observation{
					SessionID: sid,
					At:        time.Now().UnixMilli(),
					RequestID: reqID,
					Provider:  "openai",
					Model:     "gpt-5",
					Status:    StatusDone,
					Turn:      r,
					Summary:   fmt.Sprintf("step %d (%d msgs)", r, len(msgs)),
				}, sysPrompt, tools, msgs)
			}
		}(a)
	}
	wg.Wait()
	st.Flush()

	elapsed := time.Since(start)
	var afterRun runtime.MemStats
	runtime.ReadMemStats(&afterRun)
	runtime.GC()
	var afterGC runtime.MemStats
	runtime.ReadMemStats(&afterGC)

	stats := st.CacheStats()
	totalHits := stats.SessionHits + stats.CleanHits
	// 实际唯一 part 数 = 1(sysPrompt) + 1(tools) + 8*(1+25*2) = 410，其余均为重复历史/共享模板
	uniqueParts := uint64(2 + numAgents*(1+numRounds*2))
	repeatable := stats.Lookups - uniqueParts
	repeatHitRate := float64(totalHits) / float64(repeatable) * 100
	overallHitRate := float64(totalHits) / float64(stats.Lookups) * 100

	totalAllocDelta := afterRun.TotalAlloc - before.TotalAlloc
	heapAfterGCDelta := int64(afterGC.HeapAlloc) - int64(before.HeapAlloc)
	t.Logf("8并发×25轮压测统计(含Flush): elapsed=%v TotalAlloc=%.2fMB HeapAlloc(afterGC)=%.2fMB (delta=%.2fMB) Mallocs=%d | Cache: lookups=%d sessionHits=%d cleanHits=%d misses=%d repeatHit=%.1f%% overallHit=%.1f%% dropped=%d",
		elapsed,
		float64(totalAllocDelta)/(1024*1024),
		float64(afterGC.HeapAlloc)/(1024*1024),
		float64(heapAfterGCDelta)/(1024*1024),
		afterRun.Mallocs-before.Mallocs,
		stats.Lookups, stats.SessionHits, stats.CleanHits, stats.Misses, repeatHitRate, overallHitRate, stats.DroppedWrites,
	)

	// 断言 1：重复历史消息 95%+ 命中两级缓存，跳过脱敏与正则扫描。
	if repeatHitRate < 95.0 {
		t.Fatalf("重复历史消息缓存命中率过低：got=%.2f%% < 95%% (stats=%+v)", repeatHitRate, stats)
	}
	if stats.DroppedWrites != 0 {
		t.Fatalf("正常 8 并发负载不应发生背压丢弃，dropped=%d", stats.DroppedWrites)
	}

	// 断言 2：验证最后一轮完整可回读且无密钥/签名泄漏。
	reqLast, err := st.ReadRequest("subagent-00", fmt.Sprintf("req-00-%02d", numRounds))
	if err != nil || reqLast == nil {
		t.Fatalf("ReadRequest last failed: req=%v err=%v", reqLast, err)
	}
	if len(reqLast.Messages) != numRounds*2+1 {
		t.Fatalf("期望回读 %d 条消息，实际=%d", numRounds*2+1, len(reqLast.Messages))
	}
	for _, rawMsg := range reqLast.Messages {
		s := string(rawMsg)
		if strings.Contains(s, "sk-proj-secret1234567890abcdefghij") || strings.Contains(s, "sig-drop-me") {
			t.Fatalf("回读消息存在敏感泄漏：%s", s[:min(len(s), 200)])
		}
	}

	// 断言 3：总堆累计分配与净堆增量必须严格低位有界（常规模式实测 ~27MB、-race 模式 ~110MB，均远低于优化前 597MB）。
	const maxTotalAllocMB = 160.0
	if gotMB := float64(totalAllocDelta) / (1024 * 1024); gotMB > maxTotalAllocMB {
		t.Fatalf("8并发×25轮 TotalAlloc 爆炸：got=%.2fMB > limit=%.1fMB (elapsed=%v)", gotMB, maxTotalAllocMB, elapsed)
	}
	const maxHeapDeltaMB = 32.0
	if gotHeapMB := float64(heapAfterGCDelta) / (1024 * 1024); gotHeapMB > maxHeapDeltaMB {
		t.Fatalf("GC 后净 HeapAlloc 增量过高：got=%.2fMB > limit=%.1fMB", gotHeapMB, maxHeapDeltaMB)
	}
}

func TestDiagnosticsTruncatesHugePartAndInvalidatesCacheOnTruncate(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "diag-huge.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	// 1. 构造 256KB 超大工具输出（头部含密钥），验证截断后再脱敏且落盘体积严格受控。
	hugeOut := "Authorization: Bearer sk-proj-hugetoolsecret1234567890ab\n" + strings.Repeat("ordinary output line 0123456789\n", 8192)
	msgHuge := map[string]any{"role": "user", "content": hugeOut}
	st.RecordRequest(Observation{
		SessionID: "s-huge", At: 1000, RequestID: "req-huge-1", Status: StatusDone, Summary: "huge",
	}, "sys", nil, []any{msgHuge})

	req, err := st.ReadRequest("s-huge", "req-huge-1")
	if err != nil || req == nil || len(req.Messages) != 1 {
		t.Fatalf("ReadRequest huge failed: req=%v err=%v", req, err)
	}
	rawStr := string(req.Messages[0])
	if strings.Contains(rawStr, "sk-proj-hugetoolsecret1234567890ab") {
		t.Fatal("超大输出中的密钥未脱敏")
	}
	if len(rawStr) > maxPartBodyBytes {
		t.Fatalf("超大消息未按上限截断：got=%d > max=%d", len(rawStr), maxPartBodyBytes)
	}
	if !strings.Contains(rawStr, "[truncated]") {
		t.Fatalf("期望包含截断标记，got tail=%q", rawStr[max(0, len(rawStr)-80):])
	}

	// 2. 验证 TruncateAfter 清除孤儿 part 后，再次写入相同消息必须穿透缓存重新入库而非漏写。
	msgKeep := map[string]any{"role": "user", "content": "keep-msg"}
	msgDrop := map[string]any{"role": "user", "content": "drop-and-rewrite-msg"}
	st.RecordRequest(Observation{SessionID: "s-tr", At: 1000, RequestID: "r1", Status: StatusDone, Summary: "r1"}, "sys", nil, []any{msgKeep})
	st.RecordRequest(Observation{SessionID: "s-tr", At: 2000, RequestID: "r2", Status: StatusDone, Summary: "r2"}, "sys", nil, []any{msgKeep, msgDrop})
	if err := st.TruncateAfter("s-tr", 1500); err != nil {
		t.Fatalf("TruncateAfter: %v", err)
	}
	st.RecordRequest(Observation{SessionID: "s-tr", At: 3000, RequestID: "r3", Status: StatusDone, Summary: "r3"}, "sys", nil, []any{msgKeep, msgDrop})
	r3, err := st.ReadRequest("s-tr", "r3")
	if err != nil || r3 == nil || len(r3.Messages) != 2 {
		t.Fatalf("截断后重写相同消息应完整回读 2 条，got=%+v err=%v", r3, err)
	}

	// 3. 验证队列满载背压时非阻塞丢弃且不阻塞调用方。
	st.pendingBytes.Store(maxPendingWriteBytes)
	st.RecordObservation(Observation{SessionID: "s-bp", At: 4000, Source: SourceNotice, Summary: "dropped under backpressure"})
	st.pendingBytes.Store(0)
	if st.CacheStats().DroppedWrites == 0 {
		t.Fatal("队列字节预算满时应触发背压丢弃并记录 DroppedWrites")
	}
}
