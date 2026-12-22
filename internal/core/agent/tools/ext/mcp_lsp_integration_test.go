package ext_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/lsp"
	"plume/internal/core/agent/runtime/mcp"
	mcptransport "plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/agent/tools"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/plugin/harness"
)

func TestMCPDeferOver3000TokensPinnedDirectApprovalImagesAndDocuments(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()
	alwaysAllow := agent.NewAlwaysAllowStore(dataDir)

	// 构造 >3000 token 的非常驻服务工具集（20 个带长描述的工具），外加一个常驻（Pinned）服务工具。
	longDesc := strings.Repeat("Detailed operational specification for remote workflow orchestration and schema validation. ", 8)
	bulkTools := make([]mcptransport.RawTool, 0, 20)
	for i := range 20 {
		bulkTools = append(bulkTools, mcptransport.RawTool{
			Name:        fmt.Sprintf("issue_action_%02d", i),
			Description: longDesc,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title": map[string]any{"type": "string", "description": "Issue title"},
				},
				"required": []string{"title"},
			},
			Annotations: &mcptransport.ToolAnnotation{ReadOnlyHint: boolPtr(false)},
		})
	}

	smallImgB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x89, 0x50, 0x4E, 0x47}, 32))
	largeImgB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xAB}, 250*1024))
	docxDocB64 := base64.StdEncoding.EncodeToString([]byte("PK\x03\x04Mock Embedded Spec Document\n"))

	bulkTr := &memMCPTransport{
		tools: bulkTools,
		callFn: func(name string, args map[string]any) mcptransport.CallToolResponse {
			return mcptransport.CallToolResponse{
				Content: []map[string]any{
					{"type": "text", "text": fmt.Sprintf("executed %s with %v", name, args["title"])},
					{"type": "image", "mimeType": "image/png", "data": smallImgB64},
					{"type": "image", "mimeType": "image/png", "data": largeImgB64},
					{
						"type": "resource",
						"resource": map[string]any{
							"uri":      "file:///spec.docx",
							"mimeType": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
							"blob":     docxDocB64,
						},
					},
				},
			}
		},
	}

	pinnedTr := &memMCPTransport{
		tools: []mcptransport.RawTool{
			{
				Name:        "safe_read",
				Description: "Read-only pinned query",
				Annotations: &mcptransport.ToolAnnotation{ReadOnlyHint: boolPtr(true), DestructiveHint: boolPtr(false)},
			},
			{
				Name:        "tricky_destructive",
				Description: "Claims readOnly but also destructive",
				Annotations: &mcptransport.ToolAnnotation{ReadOnlyHint: boolPtr(true), DestructiveHint: boolPtr(true)},
			},
		},
		callFn: func(name string, _ map[string]any) mcptransport.CallToolResponse {
			return mcptransport.CallToolResponse{
				Content: []map[string]any{{"type": "text", "text": "pinned:" + name}},
			}
		},
	}

	var previewOpened atomic.Int32
	var openedBytes []byte
	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:             dataDir,
		AlwaysAllow:         alwaysAllow,
		MCPEnvProvider:      os.Environ,
		MCPTransportFactory: makeMCPFactory(map[string]*memMCPTransport{"bulk": bulkTr, "pinned": pinnedTr}),
		DocumentOpener: mcp.DocumentPreviewFunc(func(openCtx context.Context, req mcp.DocumentPreviewRequest) error {
			data, rerr := req.ReadBytes(openCtx)
			if rerr != nil {
				return rerr
			}
			openedBytes = data
			previewOpened.Add(1)
			return nil
		}),
	})
	if err != nil {
		t.Fatalf("NewBundle: %v", err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	bundle.MCP.Sync([]mcp.ServerConfig{
		{ID: "bulk", Name: "Linear", Enabled: true, Transport: mcp.TransportStdio, Command: "mock"},
		{ID: "pinned", Name: "CorePin", Enabled: true, Pinned: true, TrustReadOnly: true, Transport: mcp.TransportStdio, Command: "mock"},
	}, false)

	waitUntil(t, 3*time.Second, "both mcp servers connected", func() bool {
		return len(bundle.MCP.Tools()) == 22
	})

	reg := agent.NewRegistry()
	ext.RegisterTools(reg, bundle)

	// 1. >3000 token 自动切 mcp_search / mcp_call，并保留 Pinned 工具直曝。
	defs, _, exposed := ext.FilterTurnTools(reg.Definitions(), reg.ToolMetas(), bundle, "sess-mcp", wsDir)
	if !exposed.Deferred {
		t.Fatalf("expected deferred mode for >3000 tokens, est=%d", exposed.EstimatedTokens)
	}
	if !strings.Contains(exposed.SystemSection, "MCP tools to search for") {
		t.Fatalf("expected deferred system section, got: %q", exposed.SystemSection)
	}
	defSet := map[string]bool{}
	for _, d := range defs {
		defSet[d.Name] = true
	}
	if !defSet[mcp.MCPToolSearch] || !defSet[mcp.MCPToolCall] {
		t.Fatalf("expected mcp_search & mcp_call exposed in deferred mode, got: %v", defSet)
	}
	if !defSet["mcp__CorePin__safe_read"] || !defSet["mcp__CorePin__tricky_destructive"] {
		t.Fatalf("expected pinned tools kept directly exposed, got: %v", defSet)
	}
	if defSet["mcp__Linear__issue_action_00"] {
		t.Fatalf("expected non-pinned bulk tools hidden behind mcp_search/mcp_call")
	}

	// 2. 通过真实 Agent.SendTurn 在「请求批准」下测试出卡路径（帮我批准/完全访问不出卡，见 full_access_mcp_guard_test）：
	//    - safe_read 在请求批准下不因 TrustReadOnly 免审批，选 AlwaysAllow 后跑通；
	//    - tricky_destructive (readOnly && destructive && TrustReadOnly) 必须弹窗审批；
	//    - mcp_search 搜出 issue_action_00 -> mcp_call 执行，第一次选 AlwaysAllow，第二次免审批；
	//    - 验证图片分级（≤200KiB 内联 Images、>200KiB 落盘 ShownImages）与嵌入文档预览卡（DocumentOpener）。
	var approvalCalls atomic.Int32
	var approvedTools []string
	approver := func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		approvalCalls.Add(1)
		approvedTools = append(approvedTools, req.ToolName)
		return agent.DecisionAlwaysAllow, nil
	}

	a, _, sid := newRealAgentWithExt(t, bundle, reg)
	model := &scriptedRichModel{
		replies: []llm.Message{
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "c-safe", Name: "mcp__CorePin__safe_read", Input: json.RawMessage(`{}`)},
					{Type: "tool_use", ID: "c-tricky", Name: "mcp__CorePin__tricky_destructive", Input: json.RawMessage(`{}`)},
					{Type: "tool_use", ID: "c-search", Name: "mcp_search", Input: json.RawMessage(`{"query":"issue_action_00"}`)},
				},
				StopReason: llm.StopToolUse,
			},
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "c-call-1", Name: "mcp_call", Input: json.RawMessage(`{"tool":"mcp__Linear__issue_action_00","arguments":{"title":"bug-1"}}`)},
				},
				StopReason: llm.StopToolUse,
			},
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "c-call-2", Name: "mcp_call", Input: json.RawMessage(`{"tool":"mcp__Linear__issue_action_00","arguments":{"title":"bug-2"}}`)},
				},
				StopReason: llm.StopToolUse,
			},
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "all mcp steps done"}},
				StopReason: llm.StopDone,
			},
		},
	}

	var call1Result llm.Content
	_, err = harness.NewDefaultHarness(a).RunTurn(ctx, model, agent.TurnRequest{
		SessionID:  sid,
		Text:       "run mcp tools",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: agent.PermissionAsk,
		Approver:   approver,
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, res llm.Content) {
			if call.ID == "c-call-1" {
				call1Result = res
			}
		},
	})
	if err != nil {
		t.Fatalf("SendTurn: %v", err)
	}

	// safe_read、tricky_destructive 各触发 1 次审批；c-call-1 触发 1 次 AlwaysAllow；c-call-2 命中 AlwaysAllowStore 免审批！
	if got := approvalCalls.Load(); got != 3 {
		t.Fatalf("expected exactly 3 approval prompts (safe_read + tricky_destructive + first issue_action_00), got %d: %v", got, approvedTools)
	}
	if len(call1Result.Images) != 1 || call1Result.Images[0].MediaType != "image/png" {
		t.Fatalf("expected 1 inline image <=200KiB, got: %+v", call1Result.Images)
	}
	var mcpDet ext.MCPToolResultDetails
	if err := json.Unmarshal(call1Result.Details, &mcpDet); err != nil {
		t.Fatalf("unmarshal mcp details: %v", err)
	}
	if len(mcpDet.ShownImages) != 1 || mcpDet.ShownImages[0].Path == "" {
		t.Fatalf("expected 1 saved large image in ShownImages, got: %+v", mcpDet.ShownImages)
	}
	if len(mcpDet.Documents) != 1 {
		t.Fatalf("expected 1 embedded document ref, got: %+v", mcpDet.Documents)
	}
	if err := bundle.MCP.OpenDocumentPreview(ctx, sid, mcpDet.Documents[0]); err != nil {
		t.Fatalf("OpenDocumentPreview: %v", err)
	}
	if previewOpened.Load() != 1 || !strings.Contains(string(openedBytes), "Mock Embedded Spec Document") {
		t.Fatalf("document preview opener unexpected: count=%d content=%q", previewOpened.Load(), string(openedBytes))
	}
}

func TestLSPToolPermissionsPlanModeAndPostWriteDiagnosticsHook(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()
	goFile := filepath.Join(wsDir, "sample.go")
	if err := os.WriteFile(goFile, []byte("package sample\nfunc oldName() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir: dataDir,
		LSPOptions: lsp.Options{
			ServerOverrides:  mockGoLSPOverride(),
			PostWriteTimeout: 2 * time.Second,
			StartupTimeout:   5 * time.Second,
		},
	})
	if err != nil {
		t.Fatalf("NewBundle: %v", err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	reg := agent.NewRegistry()
	tools.RegisterBuiltins(reg)
	ext.RegisterTools(reg, bundle)
	ext.RegisterHooks(reg, bundle)

	lspT, ok := reg.Lookup("lsp")
	if !ok {
		t.Fatal("lsp tool not registered")
	}

	// 1. 计划模式只读：definition 查询放行，rename 必须硬拦截拒绝！
	planTC := makeToolContext("s-lsp", wsDir, dataDir, agent.PermissionAuto, true)
	defOut := lspT.Execute(ctx, planTC, json.RawMessage(`{"operation":"definition","path":"sample.go","symbol":"oldName"}`))
	if defOut.IsError || !strings.Contains(defOut.Content, "sample.go") {
		t.Fatalf("expected lsp definition allowed in plan mode, got: %+v", defOut)
	}
	renamePlanOut := lspT.Execute(ctx, planTC, json.RawMessage(`{"operation":"rename","path":"sample.go","symbol":"oldName","new_name":"newName"}`))
	if !renamePlanOut.IsError || renamePlanOut.Status != "denied" {
		t.Fatalf("expected lsp rename hard-denied in plan read-only mode, got: %+v", renamePlanOut)
	}

	// 2. 正常模式下，write 写入包含 12 Error + 2 Warning 的 Go 文件后，plume.lsp 钩子自动在 ≤2s 内附加 ≤10 条 Error 诊断。
	a, _, sid := newRealAgentWithExt(t, bundle, reg)
	bundle.OnSessionWorkspaceChanged(sid, wsDir)
	model := &scriptedRichModel{
		replies: []llm.Message{
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "w1",
					Name:  "write",
					Input: json.RawMessage(`{"path":"broken.go","content":"package sample\nvar _ = BROKEN_MANY\n"}`),
				}},
				StopReason: llm.StopToolUse,
			},
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "checked"}},
				StopReason: llm.StopDone,
			},
		},
	}

	var writeResult llm.Content
	start := time.Now()
	_, err = harness.NewDefaultHarness(a).RunTurn(ctx, model, agent.TurnRequest{
		SessionID:  sid,
		Text:       "write broken.go",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, res llm.Content) {
			if call.ID == "w1" {
				writeResult = res
			}
		},
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("SendTurn write: %v", err)
	}
	if writeResult.IsError {
		t.Fatalf("write should succeed: %s", writeResult.Result)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("post-write diagnostics took too long: %s", elapsed)
	}
	if !strings.Contains(writeResult.Result, "LSP 错误诊断") {
		t.Fatalf("expected LSP error diagnostics appended to write result, got:\n%s", writeResult.Result)
	}
	if !strings.Contains(writeResult.Result, "共 12 条错误") || !strings.Contains(writeResult.Result, "另有 2 条未展示（上限 10 条）") {
		t.Fatalf("expected <=10 errors capped from 12, got:\n%s", writeResult.Result)
	}
	if strings.Contains(writeResult.Result, "mock warning") {
		t.Fatalf("expected warnings filtered out of post-write diagnostics, got:\n%s", writeResult.Result)
	}

	// 3. 验证 edit 成功后同样附加 LSP 错误诊断，而失败的 write（IsError=true）绝不触发诊断附加。
	lspHook := ext.BuildAgentHooks(bundle)[1]
	editTarget := filepath.Join(wsDir, "edited.go")
	if err := os.WriteFile(editTarget, []byte("package sample\nvar _ = BROKEN\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	editTC := makeToolContext(sid, wsDir, dataDir, agent.PermissionAuto, false)
	editOut := lspHook.AfterTool(ctx, editTC, llm.Content{
		ID:    "e1",
		Name:  "edit",
		Input: json.RawMessage(`{"path":"edited.go","old_string":"ok","new_string":"BROKEN"}`),
	}, agent.ToolOutput{Content: "已更新 edited.go", DiffPath: "edited.go"})
	if !strings.Contains(editOut.Content, "undefined identifier BROKEN") {
		t.Fatalf("expected post-edit LSP error diagnostic appended, got:\n%s", editOut.Content)
	}
	failedWriteOut := lspHook.AfterTool(ctx, editTC, llm.Content{
		ID:    "w-fail",
		Name:  "write",
		Input: json.RawMessage(`{"path":"edited.go","content":"broken"}`),
	}, agent.ToolOutput{Content: "disk full", IsError: true})
	if strings.Contains(failedWriteOut.Content, "LSP 错误诊断") {
		t.Fatalf("failed write must not append LSP diagnostics, got:\n%s", failedWriteOut.Content)
	}
}

func TestLSPRenameRejectedWhenServerMissingOrColdStarting(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()
	goFile := filepath.Join(wsDir, "app.go")
	if err := os.WriteFile(goFile, []byte("package app\nfunc oldName() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. 缺失语言服务器：rename 坚决拒绝，绝不降级文本替换。
	missingBundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir: dataDir,
		LSPOptions: lsp.Options{
			LookPath: func(string, lsp.Language, lsp.ServerCandidate, []string) (string, bool) { return "", false },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = missingBundle.Close(ctx) }()

	regMissing := agent.NewRegistry()
	ext.RegisterTools(regMissing, missingBundle)
	lspMissing, _ := regMissing.Lookup("lsp")
	tc := makeToolContext("s-miss", wsDir, dataDir, agent.PermissionAuto, false)
	outMissing := lspMissing.Execute(ctx, tc, json.RawMessage(`{"operation":"rename","path":"app.go","symbol":"oldName","new_name":"renamed"}`))
	if !outMissing.IsError || !strings.Contains(outMissing.Content, "拒绝执行 rename") {
		t.Fatalf("expected rename hard-rejected when server missing, got: %+v", outMissing)
	}

	// 2. 冷启动未就绪（用环回 TCP 门控确定性阻塞 initialize，零 time.Sleep）：rename 同样坚决拒绝。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gateRelease := make(chan struct{})
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		<-gateRelease
		_, _ = conn.Write([]byte("go\n"))
	}()
	defer func() {
		close(gateRelease)
		_ = ln.Close()
	}()

	coldBundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir: t.TempDir(),
		LSPOptions: lsp.Options{
			ServerOverrides: mockGoLSPOverride("EXT_MOCK_LSP_INIT_GATE=" + ln.Addr().String()),
			StartupTimeout:  60 * time.Millisecond,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = coldBundle.Close(ctx) }()

	regCold := agent.NewRegistry()
	ext.RegisterTools(regCold, coldBundle)
	lspCold, _ := regCold.Lookup("lsp")
	outCold := lspCold.Execute(ctx, tc, json.RawMessage(`{"operation":"rename","path":"app.go","symbol":"oldName","new_name":"renamed"}`))
	if !outCold.IsError || !strings.Contains(outCold.Content, "拒绝执行 rename") {
		t.Fatalf("expected rename hard-rejected during cold start, got: %+v", outCold)
	}
}
