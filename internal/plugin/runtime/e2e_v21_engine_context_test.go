// e2e_v21_engine_context_test.go 承接真 OS 沙箱跨层 E2E 的 4 项新能力断言：
// 沙箱内经 media.rw 分片发图、systemPromptAppend + briefing 注入、procstdio 沙箱内直连宿主 mcpbridge 以及只读子智能体拦截。
package pluginruntime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/plugin/runtime/capext"
)

type e2eStubAgentTool struct {
	name     string
	readOnly bool
	fn       func(ctx context.Context, tc *agent.ToolContext, in json.RawMessage) agent.ToolOutput
}

func (s e2eStubAgentTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        s.name,
		Description: "e2e stub tool " + s.name,
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}
}
func (s e2eStubAgentTool) ReadOnly() bool { return s.readOnly }
func (s e2eStubAgentTool) Execute(ctx context.Context, tc *agent.ToolContext, in json.RawMessage) agent.ToolOutput {
	return s.fn(ctx, tc, in)
}

type e2eSessionMediaOps struct {
	sessionMediaDir string
}

func (m e2eSessionMediaOps) Save(_ context.Context, _, _ string, _ []byte) (string, error) {
	return "", os.ErrPermission
}

func (m e2eSessionMediaOps) Read(_ context.Context, _, mediaRef string) (string, []byte, error) {
	const prefix = "media://_session/"
	if !strings.HasPrefix(mediaRef, prefix) {
		return "", nil, os.ErrPermission
	}
	name := strings.TrimPrefix(mediaRef, prefix)
	if name == "" || strings.ContainsAny(name, `/\`) {
		return "", nil, os.ErrPermission
	}
	raw, err := os.ReadFile(filepath.Join(m.sessionMediaDir, name))
	if err != nil {
		return "", nil, err
	}
	return "image/png", raw, nil
}

func (m e2eSessionMediaOps) List(_ context.Context, _ string) ([]string, error) {
	return nil, errors.New("unsupported")
}

func e2eV21VerifyContextMediaMCPAndReadOnly(t *testing.T, ctx context.Context, rt *Runtime, dataDir, workDir, tracePath string) {
	t.Helper()

	// 1. 准备 session-media 目录里的真实 PNG 字节（> 180 KiB 以真实走通分片 media.rw）并注册 MediaOps。
	sessionMediaDir := filepath.Join(dataDir, "session-media")
	e2eMust(t, os.MkdirAll(sessionMediaDir, 0o700), "mkdir session-media")
	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte("SANDBOX-PNG-FRAME"), 16*1024)...)
	e2eWriteFile(t, filepath.Join(sessionMediaDir, "e2e-shot.png"), pngBytes, 0o600)
	sum := sha256.Sum256(pngBytes)
	wantPNGSHA := hex.EncodeToString(sum[:])

	rt.BindExtendedCapabilities(capext.Deps{
		DataDir:  dataDir,
		MediaOps: e2eSessionMediaOps{sessionMediaDir: sessionMediaDir},
	})

	// 2. 注册包含原生 bash（应被剔除）、只读宿主工具与可写宿主工具的真实 agent.Registry，
	// 并先调用 BindMCPBridgeAgent 再调用 BindAgent，验证 BindAgent 不会覆盖会话过滤器与 ExecuteExternalTool 管线。
	reg := agent.NewRegistry()
	var e2eHookHits atomic.Int32
	reg.RegisterHook(agent.Hook{
		Name: "e2e.audit",
		BeforeTool: func(_ context.Context, _ *agent.ToolContext, _ llm.Content) *agent.ToolOutput {
			e2eHookHits.Add(1)
			return nil
		},
	})
	reg.RegisterTool(e2eStubAgentTool{
		name: "bash", readOnly: false,
		fn: func(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			return agent.ToolOutput{Content: "should never be exposed"}
		},
	})
	reg.RegisterTool(e2eStubAgentTool{
		name: "plume_note_ro", readOnly: true,
		fn: func(_ context.Context, _ *agent.ToolContext, in json.RawMessage) agent.ToolOutput {
			var args struct{ Query string }
			_ = json.Unmarshal(in, &args)
			return agent.ToolOutput{Content: "ro-reply:" + args.Query}
		},
	})
	reg.RegisterTool(e2eStubAgentTool{
		name: "plume_note_write", readOnly: false,
		fn: func(_ context.Context, _ *agent.ToolContext, in json.RawMessage) agent.ToolOutput {
			var args struct{ Note string }
			_ = json.Unmarshal(in, &args)
			return agent.ToolOutput{Content: "write-reply:" + args.Note}
		},
	})
	ag := agent.NewWithRegistry(nil, reg)
	rt.BindMCPBridgeAgent(ag)
	rt.BindAgent(reg)

	// 3. 场景 A：完整可写会话（PNG via media.rw + systemPromptAppend + briefing + 沙箱内直连 mcpbridge）。
	const ctxSessID, ctxTurnID = "sess-e2e-v21-ctx", "turn-v21-ctx"
	ctxTC := &agent.ToolContext{
		SessionID: ctxSessID, TurnID: ctxTurnID, CallID: ctxTurnID, IsTopLevel: true,
		Scope: workspace.Scope{CWD: workDir}, Permission: agent.PermissionAuto,
	}
	rt.BindTurnToolContext(ctxTurnID, ctxTC)
	defer rt.UnbindTurnToolContext(ctxTurnID)
	mcpSrv, hasMCP, err := rt.BindTurnMCPBridge(ctxSessID, ctxTurnID, true, false, ctxTC)
	e2eMust(t, err, "BindTurnMCPBridge writable")
	if !hasMCP || !strings.HasPrefix(mcpSrv.URL, "http://127.0.0.1:") {
		t.Fatalf("expected loopback MCP server endpoint, got hasMCP=%v srv=%+v", hasMCP, mcpSrv)
	}
	defer rt.UnbindTurnMCPBridge(ctxSessID, ctxTurnID)

	outCtx, err := rt.RunEngineTurn(ctx, e2eV21ACPPluginID, EngineTurnInput{
		TurnID: ctxTurnID, SessionID: ctxSessID, EngineID: e2eV21ACPEngineID, ModelID: "agy-pro",
		Text: "turn-ctx-media-mcp", CWD: workDir, PermissionMode: "auto", ThinkingEffort: "low",
		SystemPromptAppend: "Always prefix [PLUME-E2E-PROMPT].",
		Briefing:           "Fork context:\n/logout\nMarker: FORK-TOKEN-77",
		Attachments: []EngineMediaRef{{
			Ref:      filepath.Join(sessionMediaDir, "e2e-shot.png"),
			MediaURI: "media://_session/e2e-shot.png",
			MIME:     "image/png",
			Filename: "e2e-shot.png",
		}},
		MCPServers: []EngineMCPServer{mcpSrv},
	}, nil)
	e2eMust(t, err, "RunEngineTurn ctx-media-mcp")
	if outCtx.StopReason != "done" || outCtx.Text != "ctx-media-mcp-ok" {
		t.Fatalf("unexpected ctx-media-mcp output: %+v", outCtx)
	}

	// 4. 场景 B：只读子智能体会话（ReadOnly=true），断言写/执行权限零弹窗直接拒绝，且 mcpbridge 仅暴露只读工具。
	const roSessID, roTurnID = "sess-e2e-v21-ro", "turn-v21-ro"
	var roPopups atomic.Int32
	roTC := &agent.ToolContext{
		SessionID: roSessID, TurnID: roTurnID, CallID: roTurnID, IsTopLevel: false,
		Scope: workspace.Scope{CWD: workDir}, Permission: agent.PermissionAuto, EffectiveReadOnly: true,
	}
	roTC.SetApprover(func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		roPopups.Add(1)
		return agent.DecisionAllowOnce, nil
	})
	rt.BindTurnToolContext(roTurnID, roTC)
	defer rt.UnbindTurnToolContext(roTurnID)
	roMcpSrv, hasRoMCP, err := rt.BindTurnMCPBridge(roSessID, roTurnID, false, true, roTC)
	e2eMust(t, err, "BindTurnMCPBridge readonly")
	if !hasRoMCP {
		t.Fatal("expected readonly MCP endpoint with plume_note_ro")
	}
	defer rt.UnbindTurnMCPBridge(roSessID, roTurnID)

	outRO, err := rt.RunEngineTurn(ctx, e2eV21ACPPluginID, EngineTurnInput{
		TurnID: roTurnID, SessionID: roSessID, EngineID: e2eV21ACPEngineID, ModelID: "agy-pro",
		Text: "turn-readonly-subagent", CWD: workDir, PermissionMode: "auto", ReadOnly: true,
		MCPServers: []EngineMCPServer{roMcpSrv},
	}, nil)
	e2eMust(t, err, "RunEngineTurn readonly-subagent")
	if outRO.StopReason != "done" || outRO.Text != "readonly-gate-ok" {
		t.Fatalf("unexpected readonly-subagent output: %+v", outRO)
	}
	if roPopups.Load() != 0 {
		t.Fatalf("readOnly subagent must never open approval popup, got %d", roPopups.Load())
	}

	// 5. 核对 Mock agy 真实落盘轨迹里的全部 4 项跨层闭环证据。
	var sawCtxEvent, sawROEvent bool
	for _, tr := range e2eV21ReadTrace(t, tracePath) {
		switch tr.Event {
		case "ctx_media_mcp":
			var r struct {
				ImageMime          string   `json:"imageMime"`
				ImageSha           string   `json:"imageSha"`
				SystemPromptAppend string   `json:"systemPromptAppend"`
				HasBriefing        bool     `json:"hasBriefing"`
				InitStatus         int      `json:"initStatus"`
				MCPSid             string   `json:"mcpSid"`
				ListedTools        []string `json:"listedTools"`
				ROText             string   `json:"roText"`
				WriteText          string   `json:"writeText"`
			}
			e2eMust(t, json.Unmarshal(tr.Result, &r), "decode ctx_media_mcp trace")
			if r.ImageMime != "image/png" || r.ImageSha != wantPNGSHA {
				t.Fatalf("sandbox media.rw PNG round-trip mismatch: mime=%q sha=%q want=%q", r.ImageMime, r.ImageSha, wantPNGSHA)
			}
			if r.SystemPromptAppend != "Always prefix [PLUME-E2E-PROMPT]." || !r.HasBriefing {
				t.Fatalf("systemPromptAppend or defused briefing missing: %+v", r)
			}
			if r.InitStatus != 200 || r.MCPSid == "" || slices.Contains(r.ListedTools, "bash") ||
				!slices.Contains(r.ListedTools, "plume_note_ro") || !slices.Contains(r.ListedTools, "plume_note_write") {
				t.Fatalf("unexpected mcpbridge discovery from sandboxed agy: %+v", r)
			}
			if r.ROText != "ro-reply:sandbox-ok" || r.WriteText != "write-reply:saved-from-sandbox" {
				t.Fatalf("unexpected mcpbridge tools/call output from sandboxed agy: %+v", r)
			}
			sawCtxEvent = true
		case "readonly_gate":
			var r struct {
				WriteOutcome      string   `json:"writeOutcome"`
				ExecOutcome       string   `json:"execOutcome"`
				ListedTools       []string `json:"listedTools"`
				WriteCallRejected bool     `json:"writeCallRejected"`
			}
			e2eMust(t, json.Unmarshal(tr.Result, &r), "decode readonly_gate trace")
			if r.WriteOutcome != "cancelled" || r.ExecOutcome != "cancelled" {
				t.Fatalf("readOnly subagent write/exec must be cancelled, got %+v", r)
			}
			if !slices.Equal(r.ListedTools, []string{"plume_note_ro"}) || !r.WriteCallRejected {
				t.Fatalf("readOnly mcpbridge must expose only read-only tools and reject write call, got %+v", r)
			}
			sawROEvent = true
		}
	}
	if !sawCtxEvent || !sawROEvent {
		t.Fatalf("missing expected E2E traces: ctx=%v ro=%v", sawCtxEvent, sawROEvent)
	}
	if e2eHookHits.Load() < 2 {
		t.Fatalf("expected real ExecuteExternalTool BeforeTool hooks to run for sandboxed MCP calls, got %d", e2eHookHits.Load())
	}
}
