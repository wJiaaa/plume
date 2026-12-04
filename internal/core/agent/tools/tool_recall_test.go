package tools

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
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
