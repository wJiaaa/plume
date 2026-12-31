package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
	"plume/internal/plugin/harness"
)

// multiStepModel 第一步发两个只读工具调用（read + ls），第二步发一次 edit，第三步给最终总结。
type multiStepModel struct {
	step atomic.Int32
}

func (m *multiStepModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *multiStepModel) StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	n := m.step.Add(1)
	switch n {
	case 1:
		return llm.Message{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "c1", Name: "ls", Input: json.RawMessage(`{}`)},
				{Type: "tool_use", ID: "c2", Name: "read", Input: json.RawMessage(`{"path":"hello.txt"}`)},
			},
			StopReason: llm.StopToolUse,
		}, nil
	case 2:
		return llm.Message{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "c3", Name: "edit", Input: json.RawMessage(`{"path":"hello.txt","old_string":"world","new_string":"mygo"}`)},
			},
			StopReason: llm.StopToolUse,
		}, nil
	default:
		if cb.OnText != nil {
			cb.OnText("已把 hello.txt 更新为 mygo。")
		}
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "已把 hello.txt 更新为 mygo。"}},
			StopReason: llm.StopDone,
		}, nil
	}
}

func TestBuiltinsAndMultiStepLoop(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "hello.txt"), []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sess, err := store.CreateInProject(ctx, "p1", ws)
	if err != nil {
		t.Fatal(err)
	}

	reg := agent.NewRegistry()
	RegisterBuiltins(reg)
	ag := agent.NewKernel(store, reg)

	var approved []agent.ApprovalRequest
	var doneTools []llm.Content
	res, err := harness.NewDefaultHarness(ag).RunTurn(ctx, &multiStepModel{}, agent.TurnRequest{
		SessionID:  sess.ID,
		Text:       "请把 hello.txt 里的 world 改成 mygo",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAsk, // 请求批准模式 -> edit 应触发审批卡
		Approver: func(ctx context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			approved = append(approved, req)
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
		},
	}, agent.TurnCallbacks{
		OnToolDone: func(_ llm.Content, tr llm.Content) {
			doneTools = append(doneTools, tr)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Steps != 3 || !strings.Contains(res.Reply.Text(), "mygo") {
		t.Fatalf("多步循环异常：%+v", res)
	}
	if len(approved) != 1 || approved[0].ToolName != "edit" || approved[0].DiffNew != "hello mygo\n" {
		t.Fatalf("请求批准模式下 edit 应触发带 Diff 的审批：%+v", approved)
	}
	if len(doneTools) != 3 {
		t.Fatalf("应执行 3 个工具，实际 %d", len(doneTools))
	}
	got, err := os.ReadFile(filepath.Join(ws, "hello.txt"))
	if err != nil || string(got) != "hello mygo\n" {
		t.Fatalf("文件内容应已更新，实际 %q err=%v", got, err)
	}
}

func TestGlobGrepWriteAndRiskApproval(t *testing.T) {
	ws := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), ".plume-mygo")
	sub := filepath.Join(ws, "pkg")
	_ = os.MkdirAll(sub, 0o755)
	_ = os.WriteFile(filepath.Join(sub, "demo.go"), []byte("package pkg\nfunc Hello() {}\n"), 0o644)

	reg := agent.NewRegistry()
	RegisterBuiltins(reg)
	tc := &agent.ToolContext{
		SessionID:  "s1",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAuto,
		Attendance: approval.AttendanceUnattended,
	}

	gTool, _ := reg.Lookup("glob")
	gOut := gTool.Execute(context.Background(), tc, json.RawMessage(`{"pattern":"**/*.go"}`))
	if gOut.IsError || !strings.Contains(gOut.Content, "pkg/demo.go") {
		t.Fatalf("glob 异常：%+v", gOut)
	}

	grepT, _ := reg.Lookup("grep")
	grepOut := grepT.Execute(context.Background(), tc, json.RawMessage(`{"pattern":"func Hello"}`))
	if grepOut.IsError || !strings.Contains(grepOut.Content, "pkg/demo.go:2:") {
		t.Fatalf("grep 异常：%+v", grepOut)
	}

	// 危险命令在 auto 模式下即使不传 escalate 也自动拦下（不出审批卡，工具卡写「已拦下：原因」）；
	// 越界递归删除 ../pkg 必须被拦，而工作区内相对路径 rm -rf ./tmp 在 auto 档安全豁免。
	bashT, _ := reg.Lookup("bash")
	riskOut := bashT.Execute(context.Background(), tc, json.RawMessage(`{"command":"rm -rf ../outside"}`))
	if !riskOut.IsError || riskOut.Status != "denied" || !strings.HasPrefix(riskOut.Summary, locales.ToolSummaryBlocked("")) {
		t.Fatalf("越界危险删除命令应被自动拦下：%+v", riskOut)
	}
	if err := os.MkdirAll(filepath.Join(ws, "tmp-clean"), 0o755); err != nil {
		t.Fatal(err)
	}
	if okOut := bashT.Execute(context.Background(), tc, json.RawMessage(`{"command":"rm -rf ./tmp-clean"}`)); okOut.IsError {
		t.Fatalf("工作区内相对路径 rm -rf 应豁免放行：%+v", okOut)
	}
	if r := agent.AssessCommand("git push --force origin main", tc.Scope); !r.Risky {
		t.Fatal("git push --force 应判为高风险")
	}
	if !approval.IsReadOnlyCommand("git status") || approval.IsReadOnlyCommand("git push") {
		t.Fatal("IsReadOnlyCommand 判定异常")
	}
}

func TestDefaultSkipDirsSemanticDiff(t *testing.T) {
	if len(defaultSkipDirs) != 16 {
		t.Fatalf("tools defaultSkipDirs 应精确保持 16 项，got=%d", len(defaultSkipDirs))
	}
	for _, want := range []string{".git", "node_modules", ".build", "out", ".tox", ".mypy_cache", ".pytest_cache", "coverage"} {
		if !defaultSkipDirs[want] {
			t.Fatalf("tools defaultSkipDirs 缺少 %q", want)
		}
	}
	for _, wsOnly := range []string{"vendor", ".nuxt", ".turbo"} {
		if defaultSkipDirs[wsOnly] {
			t.Fatalf("tools defaultSkipDirs 不应包含 workspace 专属项 %q", wsOnly)
		}
	}
}
