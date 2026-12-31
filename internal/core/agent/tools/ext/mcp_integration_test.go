package ext_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/mcp"
	mcptransport "plume/internal/core/agent/runtime/mcp/transport"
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

	// 1. 经单轨 FilterVisibleTurnTools + PlanToolPool，>3000 token 自动切 tool_search / tool_call，并保留 Pinned 工具直曝。
	visDefs, visMetas := ext.FilterVisibleTurnTools(reg.Definitions(), reg.ToolMetas(), bundle, "sess-mcp", wsDir)
	poolDefs := append(visDefs, mcp.SearchToolDefinition(), mcp.CallToolDefinition())
	poolPlan := agent.PlanToolPool(agent.ToolPoolInput{
		SessionID:           "sess-mcp",
		EligibleDefs:        poolDefs,
		EligibleMetas:       visMetas,
		Registry:            reg,
		DeferTokenThreshold: agent.DefaultDeferToolTokens,
	})
	if !poolPlan.AutoDeferred || !poolPlan.ExposeProxy || len(poolPlan.Deferred) == 0 {
		t.Fatalf("expected deferred mode for >3000 tokens, est=%d", poolPlan.EstimatedTokens)
	}
	if !strings.Contains(poolPlan.CatalogSection, "Deferred tools to search for") {
		t.Fatalf("expected deferred system section, got: %q", poolPlan.CatalogSection)
	}
	defSet := map[string]bool{}
	for _, d := range poolPlan.DirectDefs {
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
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowAlways}, nil
	}

	a, _, sid := newRealAgentWithExt(t, bundle, reg)
	model := &scriptedRichModel{
		replies: []llm.Message{
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "c-safe", Name: "mcp__CorePin__safe_read", Input: json.RawMessage(`{}`)},
					{Type: "tool_use", ID: "c-tricky", Name: "mcp__CorePin__tricky_destructive", Input: json.RawMessage(`{}`)},
					{Type: "tool_use", ID: "c-search", Name: mcp.MCPToolSearch, Input: json.RawMessage(`{"query":"issue_action_00"}`)},
				},
				StopReason: llm.StopToolUse,
			},
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "c-call-1", Name: mcp.MCPToolCall, Input: json.RawMessage(`{"tool":"mcp__Linear__issue_action_00","arguments":{"title":"bug-1"}}`)},
				},
				StopReason: llm.StopToolUse,
			},
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "c-call-2", Name: mcp.MCPToolCall, Input: json.RawMessage(`{"tool":"mcp__Linear__issue_action_00","arguments":{"title":"bug-2"}}`)},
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
