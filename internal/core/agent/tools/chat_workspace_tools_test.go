package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
)

func TestChatWorkspaceLazyProbeWriteUndoAndSandboxFlow(t *testing.T) {
	base := t.TempDir()
	chatRoot := filepath.Join(base, "workspaces")
	dataDir := filepath.Join(base, "plume-data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	chatDir, err := workspace.ChatWorkspaceDir(chatRoot, dataDir, "sess-fib-e2e")
	if err != nil {
		t.Fatalf("ChatWorkspaceDir: %v", err)
	}
	fcMgr := filechanges.NewManager(dataDir)

	asked := 0
	tc := &agent.ToolContext{
		SessionID:  "sess-fib-e2e",
		Permission: agent.PermissionAuto,
		Attendance: approval.AttendanceUnattended,
		Scope: workspace.Scope{
			CWD:               chatDir,
			DataDir:           dataDir,
			ChatWorkspace:     true,
			ChatWorkspaceRoot: chatRoot,
		},
		FileChanges: fcMgr,
	}
	tc.SetApprover(func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		asked++
		return agent.ApprovalDecision{Verdict: agent.VerdictDeny}, nil
	})

	// 1. 首次只读探测 ls / glob / grep：友好返回空结果，且绝不提前创建空目录。
	lsOut := (lsTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"./"}`))
	if lsOut.IsError || !strings.Contains(lsOut.Content, "empty") {
		t.Fatalf("未物化聊天工作区 ls ./ 应返回空目录，got=%+v", lsOut)
	}
	globOut := (globTool{}).Execute(context.Background(), tc, json.RawMessage(`{"pattern":"*.py"}`))
	if globOut.IsError {
		t.Fatalf("未物化聊天工作区 glob *.py 不应报错，got=%+v", globOut)
	}
	grepOut := (grepTool{}).Execute(context.Background(), tc, json.RawMessage(`{"pattern":"fib"}`))
	if grepOut.IsError {
		t.Fatalf("未物化聊天工作区 grep 不应报错，got=%+v", grepOut)
	}
	if _, statErr := os.Stat(chatDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("纯只读探测不应提前在磁盘创建空目录，statErr=%v", statErr)
	}

	// 2. 写入 fibonacci.py：免审批一次成功、自动物化目录并记录可撤销变更。
	writeArgs, _ := json.Marshal(map[string]any{
		"path":    "fibonacci.py",
		"content": "def fib(n):\n    return n if n < 2 else fib(n-1) + fib(n-2)\nprint(fib(10))\n",
	})
	wOut := (writeTool{}).Execute(context.Background(), tc, writeArgs)
	if wOut.IsError {
		t.Fatalf("默认帮我批准下向聊天工作区写相对路径应成功，got=%+v", wOut)
	}
	if asked != 0 {
		t.Fatalf("聊天工作区内写文件不应弹出审批，asked=%d", asked)
	}
	if wOut.Changes == nil || len(wOut.Changes.IDs) == 0 {
		t.Fatalf("聊天工作区独立于 DataDir，应原生记录可撤销文件变更，got=%+v", wOut.Changes)
	}
	if _, err := os.Stat(filepath.Join(chatDir, "fibonacci.py")); err != nil {
		t.Fatalf("文件应落盘在聊天工作区内：%v", err)
	}

	// 3. 在聊天工作区内执行 bash 命令：真实沙箱下免审批成功且可读写本工作区。
	bashOut := (bashTool{}).Execute(context.Background(), tc, json.RawMessage(`{"command":"cat fibonacci.py && printf 'ok' > verify.txt"}`))
	if bashOut.IsError {
		t.Fatalf("聊天工作区内 bash 读写应免审批成功，got=%+v", bashOut)
	}
	if raw, err := os.ReadFile(filepath.Join(chatDir, "verify.txt")); err != nil || string(raw) != "ok" {
		t.Fatalf("bash 应在聊天工作区生成 verify.txt，got=%q err=%v", string(raw), err)
	}

	// 4. 越界写 DataDir 在帮我批准下自动拦下：不出审批卡，工具卡写「已拦下：原因」。
	badArgs, _ := json.Marshal(map[string]any{
		"path":    filepath.Join(dataDir, "evil.txt"),
		"content": "hacked",
	})
	badOut := (writeTool{}).Execute(context.Background(), tc, badArgs)
	if !badOut.IsError || badOut.Status != "denied" || asked != 0 || badOut.Summary != approval.BlockedSummary(locales.WorkspaceWriteDataDir()) {
		t.Fatalf("越界写 DataDir 必须被自动拦下且不出审批卡，out=%+v asked=%d", badOut, asked)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("被拦下的写入不应落盘，stat err=%v", err)
	}
}

func TestWriteAndEditRejectEmptyCWDRelativePath(t *testing.T) {
	tc := &agent.ToolContext{
		SessionID:  "sess-empty-cwd",
		Permission: agent.PermissionBypass,
		Scope:      workspace.Scope{},
	}
	wOut := (writeTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"fibonacci.py","content":"x=1"}`))
	if !wOut.IsError || !strings.Contains(wOut.Content, "尚未绑定可写工作目录") {
		t.Fatalf("空 CWD 相对路径写文件必须直接拒收，got=%+v", wOut)
	}
	eOut := (editTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"fibonacci.py","old_string":"a","new_string":"b"}`))
	if !eOut.IsError || !strings.Contains(eOut.Content, "尚未绑定可写工作目录") {
		t.Fatalf("空 CWD 相对路径编辑文件必须直接拒收，got=%+v", eOut)
	}
}
