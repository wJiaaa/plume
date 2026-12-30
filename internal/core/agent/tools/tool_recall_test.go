package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
	"plume/internal/core/workspace/scratch"
)

func TestRecallToolFiltersSelfEchoAndWindowsSnippet(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	longBody := strings.Repeat("前缀背景文字", 300) + "关键令牌=TOKEN_XYZ_9981" + strings.Repeat("后续补充说明", 300)
	_ = st.Append(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: longBody}}})
	// 插入一条 recall 自身的调用和结果，必须被排除防回声。
	_ = st.Append(ctx, s.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "tool_use", ID: "r1", Name: "recall", Input: json.RawMessage(`{"query":"TOKEN_XYZ_9981"}`)}},
	})
	_ = st.Append(ctx, s.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "tool_result", ToolUseID: "r1", Name: "recall", Result: "echo TOKEN_XYZ_9981"}},
	})

	tc := &agent.ToolContext{SessionID: s.ID, Store: st}
	out := (recallTool{}).Execute(ctx, tc, json.RawMessage(`{"query":"TOKEN_XYZ_9981"}`))
	if out.IsError {
		t.Fatalf("recall 不应报错：%s", out.Content)
	}
	if !strings.Contains(out.Content, "找到 1 条匹配") || !strings.Contains(out.Content, "TOKEN_XYZ_9981") {
		t.Fatalf("应仅命中 1 条原始记录并包含关键词，排除自身回声：%s", out.Content)
	}
	if strings.Contains(out.Content, "echo TOKEN_XYZ_9981") {
		t.Fatalf("recall 结果不应回声自身：%s", out.Content)
	}
	if len([]rune(out.Content)) > 1500 {
		t.Fatalf("命中引文应居中开窗至 ~1200 字，got runes=%d", len([]rune(out.Content)))
	}

	// 插入一条包含当前 CallID 的在途助手记录（带伴随正文含同一关键词），必须被跳过防自回声。
	_ = st.Append(ctx, s.ID, llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{
			{Type: "text", Text: "我来查一下 TOKEN_XYZ_9981 的原始记录"},
			{Type: "tool_use", ID: "current-call-9", Name: "recall", Input: json.RawMessage(`{"query":"TOKEN_XYZ_9981"}`)},
		},
	})
	tcInFlight := &agent.ToolContext{SessionID: s.ID, Store: st, CallID: "current-call-9"}
	out2 := (recallTool{}).Execute(ctx, tcInFlight, json.RawMessage(`{"query":"TOKEN_XYZ_9981"}`))
	if out2.IsError || strings.Contains(out2.Content, "我来查一下") || !strings.Contains(out2.Content, "找到 1 条匹配") {
		t.Fatalf("含当前 CallID 的在途助手记录必须被排除防回声，got err=%v content=%s", out2.IsError, out2.Content)
	}

	// 插入大量旧格式无名 recall tool_result，必须被排除且分页续扫仍能找回早期原始记录。
	for i := 0; i < 15; i++ {
		callID := "legacy-recall-call-" + string(rune('a'+i))
		_ = st.Append(ctx, s.ID, llm.Message{
			Role:    llm.RoleAssistant,
			Content: []llm.Content{{Type: "tool_use", ID: callID, Name: "recall", Input: json.RawMessage(`{"query":"TOKEN_XYZ_9981"}`)}},
		})
		_ = st.Append(ctx, s.ID, llm.Message{
			Role:    llm.RoleUser,
			Content: []llm.Content{{Type: "tool_result", ToolUseID: callID, Name: "", Result: "legacy unnamed echo TOKEN_XYZ_9981"}},
		})
	}
	out3 := (recallTool{}).Execute(ctx, tcInFlight, json.RawMessage(`{"query":"TOKEN_XYZ_9981","limit":2}`))
	if out3.IsError || strings.Contains(out3.Content, "legacy unnamed echo") || !strings.Contains(out3.Content, "找到 1 条匹配") {
		t.Fatalf("旧格式无名 recall 回声应被过滤且分页续扫找回原始记录，got err=%v content=%s", out3.IsError, out3.Content)
	}
}

func TestReadToolResolvesArtifactResourceURI(t *testing.T) {
	mgr := scratch.NewManager(t.TempDir())
	meta, err := mgr.Artifacts().Keep("s1", "bash", "line1\nline2\nline3\n")
	if err != nil {
		t.Fatal(err)
	}
	router := resources.NewRouter()
	_ = router.Register(resources.NewArtifactHandler(mgr.Artifacts()))
	_ = router.Register(resources.NewScratchHandler(mgr))

	tc := &agent.ToolContext{SessionID: "s1", Resources: router, Artifacts: mgr.Artifacts()}
	rawArgs, _ := json.Marshal(map[string]any{"path": "artifact://" + meta.ID, "offset": 2, "limit": 2})
	out := (readTool{}).Execute(context.Background(), tc, rawArgs)
	if out.IsError || !strings.Contains(out.Content, "2: line2") || !strings.Contains(out.Content, "3: line3") {
		t.Fatalf("read 应支持 artifact:// 按行号切片读取，got err=%v content=%q", out.IsError, out.Content)
	}
}

func TestBashAndGrepExceed32KiBSpillToArtifactWhenInjected(t *testing.T) {
	ctx := context.Background()
	cwd := t.TempDir()
	mgr := scratch.NewManager(t.TempDir())
	router := resources.NewRouter()
	_ = router.Register(resources.NewArtifactHandler(mgr.Artifacts()))
	_ = router.Register(resources.NewScratchHandler(mgr))

	tc := &agent.ToolContext{
		SessionID:  "s-big",
		Scope:      workspace.Scope{CWD: cwd},
		Permission: agent.PermissionBypass,
		Artifacts:  mgr.Artifacts(),
		Resources:  router,
	}

	// 1. grep 命中超过 32 KiB（100 命中 × ~365 字节）：注入 Artifacts 后跳过 24 KiB 硬截断，放行给 FreshView 落盘 artifact://。
	relLong := filepath.Join("deep", "nested", "module", "long_source_filename_for_grep_spill_artifact_test.txt")
	fullLong := filepath.Join(cwd, relLong)
	if err := os.MkdirAll(filepath.Dir(fullLong), 0o755); err != nil {
		t.Fatal(err)
	}
	var bigFile strings.Builder
	for i := 0; i < 120; i++ {
		bigFile.WriteString("MATCH_LINE_" + strings.Repeat("Z", 300) + "\n")
	}
	if err := os.WriteFile(fullLong, []byte(bigFile.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	grepArgs, _ := json.Marshal(map[string]any{"pattern": "MATCH_LINE_", "path": filepath.ToSlash(relLong)})
	grepOut := (grepTool{}).Execute(ctx, tc, grepArgs)
	if grepOut.IsError {
		t.Fatalf("grep 执行失败: %s", grepOut.Content)
	}
	if len(grepOut.Content) <= 32*1024 {
		t.Fatalf("注入 Artifacts 时 grep 输出应突破 24/32 KiB 以触发落盘，got len=%d", len(grepOut.Content))
	}
	fv := compaction.FreshView(mgr.Artifacts(), "s-big", "grep", grepOut.Content)
	if !strings.Contains(fv, "artifact://") {
		t.Fatalf("超 32 KiB 的 grep 输出经 FreshView 应落盘 artifact://，got=%q", fv[:min(len(fv), 200)])
	}

	// 2. bash 输出超过 32 KiB：同理放行给 FreshView 落盘，且可通过 read 解析 artifact://。
	bashArgs, _ := json.Marshal(map[string]any{"command": "cat " + filepath.ToSlash(relLong)})
	bashOut := (bashTool{}).Execute(ctx, tc, bashArgs)
	if bashOut.IsError {
		t.Fatalf("bash 执行失败: %s", bashOut.Content)
	}
	if len(bashOut.Content) <= 32*1024 {
		t.Fatalf("注入 Artifacts 时 bash 输出应保留 >32 KiB，got len=%d", len(bashOut.Content))
	}
	bfv := compaction.FreshView(mgr.Artifacts(), "s-big", "bash", bashOut.Content)
	idx := strings.Index(bfv, "artifact://")
	if idx < 0 {
		t.Fatalf("超 32 KiB 的 bash 输出经 FreshView 应生成 artifact://，got=%q", bfv[:min(len(bfv), 200)])
	}
	rest := bfv[idx:]
	uri := strings.FieldsFunc(rest, func(r rune) bool {
		return r == ' ' || r == '\n' || r == '\r' || r == ')' || r == ']' || r == '\'' || r == '"' || r == '`' || r == ',' || r == '，' || r == '。'
	})[0]
	readArgs, _ := json.Marshal(map[string]any{"path": uri, "offset": 1, "limit": 2})
	readOut := (readTool{}).Execute(ctx, tc, readArgs)
	if readOut.IsError || !strings.Contains(readOut.Content, "MATCH_LINE_") {
		t.Fatalf("read 应能按行读取 bash 落盘的 %s，got err=%v content=%q", uri, readOut.IsError, readOut.Content)
	}
}
