package diagnostics

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDiagnosticsStoreDedupRedactPruneAndExport(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "diagnostics.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("打开 diagnostics.db 失败：%v", err)
	}
	defer func() { _ = st.Close() }()

	if info, err := os.Stat(dbPath); err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("diagnostics.db 权限应为 0600，got=%v err=%v", info, err)
	}

	// 1. 写入含密钥命令与重复 systemPrompt/tools/messages 的两次 request，验证内容哈希去重与零密钥进库。
	sysPrompt := "System prompt with secret sk-proj-1234567890abcdef1234567890"
	tools := []any{map[string]any{"name": "bash"}}
	msg1 := map[string]any{"role": "user", "content": "Bearer ghp_secret1234567890abcdefghij"}
	msg2 := map[string]any{"role": "assistant", "type": "thinking", "thinking": "thought", "signature": "sig-hidden"}

	st.RecordObservation(Observation{
		SessionID: "s1", At: 1000, Source: SourceUser, Status: StatusDone,
		Summary: "user prompt", Input: "curl -H 'Authorization: Bearer mySecretToken12345' https://api.test",
	})
	st.RecordRequest(Observation{
		SessionID: "s1", At: 2000, RequestID: "req-1", Provider: "openai", Model: "gpt-5", Status: StatusDone, Summary: "request 1",
	}, sysPrompt, tools, []any{msg1})
	st.RecordRequest(Observation{
		SessionID: "s1", At: 3000, RequestID: "req-2", Provider: "openai", Model: "gpt-5", Status: StatusDone, Summary: "request 2",
	}, sysPrompt, tools, []any{msg1, msg2})
	st.RecordObservation(Observation{
		SessionID: "s1", At: 3500, Source: SourceToolCall, CallID: "call-1", ToolName: "bash", Status: StatusDone,
		Summary: "run bash", Input: "OPENAI_API_KEY=sk-ant-api03-secretvalue1234567890 echo hi",
	})
	st.RecordHookTrace("s1", "call-1", "", HookTraceEntry{
		Hook:   "tool.approve",
		Layers: []HookPass{{Plugin: "plume.approval", Order: 1, Outcome: "next"}},
		Inner:  "ran",
	})
	st.RecordHookTrace("s1", "call-1", "", HookTraceEntry{
		Hook:   "tool.execute",
		Layers: []HookPass{{Plugin: "plume.guard", Order: 1, Outcome: "next", ChangedInput: true}},
		Inner:  "ran",
	})

	// 校验 parts 表内容去重：两次请求共用 sysPrompt/tools/msg1，加上 msg2 恰为 4 行。
	if partCount := st.CountParts("s1"); partCount != 4 {
		t.Fatalf("内容哈希去重后 parts 应恰有 4 行，实际=%d", partCount)
	}

	// 校验按需回读已脱敏（无原始密钥、无 thinking.signature）。
	req2, err := st.ReadRequest("s1", "req-2")
	if err != nil || req2 == nil {
		t.Fatalf("按需回读 req-2 失败：%v", err)
	}
	if strings.Contains(string(req2.SystemPrompt), "sk-proj-1234567890abcdef1234567890") {
		t.Fatalf("parts 中 systemPrompt 未脱敏：%s", string(req2.SystemPrompt))
	}
	if len(req2.Messages) != 2 || strings.Contains(string(req2.Messages[0]), "ghp_secret1234567890abcdefghij") || strings.Contains(string(req2.Messages[1]), "sig-hidden") {
		t.Fatalf("parts 中 messages 未按规则脱敏/清签名：%s", string(req2.Messages[1]))
	}

	// 2. 校验轨迹聚合（tool.execute 排在 tool.approve 前）及 JSON/MD 导出不含原始请求体与密钥。
	obsList, err := st.List("s1")
	if err != nil {
		t.Fatal(err)
	}
	entries := BuildEntries(obsList)
	var toolEnt *Entry
	for i := range entries {
		if entries[i].CallID == "call-1" {
			toolEnt = &entries[i]
			break
		}
	}
	if toolEnt == nil || len(toolEnt.Hooks) != 2 || toolEnt.Hooks[0].Hook != "tool.execute" || toolEnt.Hooks[1].Hook != "tool.approve" {
		t.Fatalf("工具条目挂接钩子顺序异常：%+v", toolEnt)
	}

	jsonOut, err := ExportJSON(entries)
	if err != nil {
		t.Fatal(err)
	}
	mdOut := ExportMarkdown("诊断测试", entries)
	for _, secret := range []string{"mySecretToken12345", "sk-ant-api03-secretvalue1234567890", "sk-proj-1234567890abcdef1234567890", "System prompt with secret"} {
		if strings.Contains(string(jsonOut), secret) || strings.Contains(mdOut, secret) {
			t.Fatalf("导出产物泄漏敏感信息或原始请求体：%q", secret)
		}
	}

	// 3. 撤回截断后孤儿 parts（msg2）必须被清理。
	if err := st.TruncateAfter("s1", 2500); err != nil {
		t.Fatalf("TruncateAfter 失败：%v", err)
	}
	if partCount := st.CountParts("s1"); partCount != 3 {
		t.Fatalf("撤回截断 req-2 后应清理孤儿 part，期望 3 行，实际=%d", partCount)
	}

	// 4. 启动 KeepOnly 清理孤儿会话。
	st.RecordObservation(Observation{SessionID: "dead-sess", At: 5000, Source: SourceNotice, Summary: "stale"})
	if err := st.KeepOnly(map[string]bool{"s1": true}); err != nil {
		t.Fatal(err)
	}
	deadList, _ := st.List("dead-sess")
	if len(deadList) != 0 {
		t.Fatalf("KeepOnly 应清空孤儿会话数据，got=%d", len(deadList))
	}
}

func TestEventHelpersRecordFiveSourcesWithRedaction(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "diag-events.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	RecordSystem(st, "s2", 1, 1000, "r1", "sys Bearer sk-ant-api03-syssecret1234567890", 5)
	RecordThinking(st, "s2", 1, 1000, 1100, "r1", "anthropic", "claude", "think Bearer sk-ant-api03-thinksecret12345")
	RecordAssistant(st, "s2", 1, 1000, 1200, "r1", "anthropic", "claude", "stop", "reply Bearer sk-ant-api03-replysecret12345", StatusDone, "")
	RecordRetry(st, "s2", 1, 1300, "r1", "upstream", 1, 3, false, 500, "429", "Bearer sk-ant-api03-retrysecret12345")
	RecordCompaction(st, "s2", 1400, "done", "independent", "auto", "", false, 12, 5)

	obsList, err := st.List("s2")
	if err != nil {
		t.Fatal(err)
	}
	if len(obsList) != 5 {
		t.Fatalf("期望 5 条轻量诊断事件，实际=%d", len(obsList))
	}
	wantOrder := []Source{SourceSystem, SourceThinking, SourceAssistant, SourceRetry, SourceCompaction}
	for i, want := range wantOrder {
		if obsList[i].Source != want {
			t.Fatalf("第 %d 条事件来源期望 %s，got=%s", i, want, obsList[i].Source)
		}
		joined := obsList[i].Summary + obsList[i].Detail + obsList[i].Input + obsList[i].Output
		if strings.Contains(joined, "sk-ant-api03-") {
			t.Fatalf("事件 %s 未脱敏：%s", want, joined)
		}
	}
}

func TestSessionVersionIsolation(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "diag-ver.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	vA0 := st.SessionVersion("sess-a")
	vB0 := st.SessionVersion("sess-b")
	st.RecordObservation(Observation{SessionID: "sess-a", At: 1000, Source: SourceUser, Status: StatusDone, Summary: "a1"})
	if st.SessionVersion("sess-a") == vA0 {
		t.Fatal("sess-a 写入后 SessionVersion 应递增")
	}
	if st.SessionVersion("sess-b") != vB0 {
		t.Fatalf("sess-a 写入不应改变 sess-b 的 SessionVersion：before=%q after=%q", vB0, st.SessionVersion("sess-b"))
	}
	vA1 := st.SessionVersion("sess-a")
	st.RecordRequest(Observation{SessionID: "sess-b", At: 2000, RequestID: "r-b", Status: StatusDone, Summary: "b1"}, "sys", nil, nil)
	if st.SessionVersion("sess-a") != vA1 {
		t.Fatalf("sess-b 写入不应改变 sess-a 的 SessionVersion：before=%q after=%q", vA1, st.SessionVersion("sess-a"))
	}
	if st.SessionVersion("sess-b") == vB0 {
		t.Fatal("sess-b 写入后 SessionVersion 应递增")
	}
}

func TestDiagnosticsStoreCacheReinsertAfterTruncateAndConcurrentWALReads(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "diag-wal.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	if st.rdb == nil || st.rdb == st.db {
		t.Fatal("文件型 diagnostics.db 应启用独立只读 WAL 连接")
	}

	sysPrompt := "System prompt sk-proj-999999999999999999999999999"
	tools := []any{map[string]any{"name": "grep"}}
	var msgs []any
	for i := 0; i < 30; i++ {
		msgs = append(msgs, map[string]any{"role": "user", "content": fmt.Sprintf("turn %d msg Bearer ghp_tok%024d", i, i)})
		st.RecordRequest(Observation{
			SessionID: "s-cache", At: int64(1000 + i*100), RequestID: fmt.Sprintf("req-%d", i),
			Provider: "openai", Model: "gpt-5", Status: StatusDone, Summary: fmt.Sprintf("req %d", i),
		}, sysPrompt, tools, msgs)
	}
	// 30 条消息 + sysPrompt + tools = 32 个去重 parts。
	if got := st.CountParts("s-cache"); got != 32 {
		t.Fatalf("去重 parts 应为 32，实际=%d", got)
	}

	// 截断最后 10 轮后，再次写入相同消息体：sessionParts 已失效，不能跳过重写，必须重新落库可回读。
	if err := st.TruncateAfter("s-cache", 3000); err != nil {
		t.Fatalf("TruncateAfter 失败：%v", err)
	}
	st.RecordRequest(Observation{
		SessionID: "s-cache", At: 9000, RequestID: "req-reinsert",
		Provider: "openai", Model: "gpt-5", Status: StatusDone, Summary: "reinsert",
	}, sysPrompt, tools, msgs)
	reRead, err := st.ReadRequest("s-cache", "req-reinsert")
	if err != nil || reRead == nil || len(reRead.Messages) != 30 {
		t.Fatalf("截断后重新写入相同 part 应完整回读 30 条消息：err=%v req=%+v", err, reRead)
	}
	if strings.Contains(string(reRead.SystemPrompt), "sk-proj-") || strings.Contains(string(reRead.Messages[0]), "ghp_tok") {
		t.Fatalf("缓存回写结果仍须完整脱敏：%s", string(reRead.SystemPrompt))
	}

	// 多会话并发写 + 并发 List/ReadRequest（-race 验证 WAL 读写并发零竞态）。
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			sid := fmt.Sprintf("s-conc-%d", id)
			for step := 0; step < 15; step++ {
				st.RecordRequest(Observation{
					SessionID: sid, At: int64(10000 + step), RequestID: fmt.Sprintf("r-%d-%d", id, step),
					Status: StatusDone, Summary: "conc",
				}, sysPrompt, tools, msgs[:step+1])
				if obs, lerr := st.List(sid); lerr != nil || len(obs) == 0 {
					t.Errorf("并发 List 失败：sid=%s err=%v len=%d", sid, lerr, len(obs))
					return
				}
			}
		}(w)
	}
	wg.Wait()
}
