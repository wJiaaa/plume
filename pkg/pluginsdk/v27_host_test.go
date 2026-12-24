package pluginsdk_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestHostV27DefaultModelAndExternalMCPSync(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.v27",
		Version: "1.0.0",
		API:     pluginapi.V2_12Range,
	})
	if err := srv.Tool("sync_v27", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		prev, err := run.Host.DefaultModel(ctx)
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if err := run.Host.SetDefaultModel(ctx, "gateway/claude-sonnet"); err != nil {
			return pluginapi.ToolResult{}, err
		}
		after, err := run.Host.DefaultModel(ctx)
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if err := run.Host.SyncExternalMCPServers(ctx, "External Hub", []pluginapi.MCPServerSpec{
			{Name: "docs", Transport: "stdio", Command: "npx", Args: []string{"-y", "docs-mcp"}, TrustReadOnly: true},
		}); err != nil {
			return pluginapi.ToolResult{}, err
		}
		if err := run.Host.SyncExternalMCPServers(ctx, "External Hub", nil); err != nil {
			return pluginapi.ToolResult{}, err
		}
		return pluginapi.ToolResult{Content: "prev=" + prev + ",after=" + after}, nil
	}); err != nil {
		t.Fatalf("register tool: %v", err)
	}

	var syncPayls []pluginapi.MCPSyncRequest
	var rawPayls []string
	h := plugintest.New(
		t,
		srv,
		plugintest.WithCapabilities(pluginapi.CapProviderDefaultModel, pluginapi.CapMCPExternalManage),
		plugintest.WithServiceHandler(pluginapi.MCPServiceName, func(_ context.Context, req pluginapi.ServiceCallRequest) (pluginapi.ServiceCallResponse, error) {
			if req.Method != pluginapi.MCPServiceMethodSync {
				return pluginapi.ServiceCallResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unexpected method")
			}
			var decoded pluginapi.MCPSyncRequest
			if err := json.Unmarshal(req.Payload, &decoded); err != nil {
				return pluginapi.ServiceCallResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
			}
			syncPayls = append(syncPayls, decoded)
			rawPayls = append(rawPayls, string(req.Payload))
			return pluginapi.ServiceCallResponse{Data: json.RawMessage(`{"ok":true}`)}, nil
		}),
	)

	res, err := h.CallTool("sync_v27", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	if res.Result.Content != "prev=,after=gateway/claude-sonnet" {
		t.Fatalf("unexpected tool result: %+v", res.Result)
	}
	if len(syncPayls) != 2 {
		t.Fatalf("expected 2 sync calls, got %d", len(syncPayls))
	}
	if syncPayls[0].SourceLabel != "External Hub" || len(syncPayls[0].Servers) != 1 || syncPayls[0].Servers[0].Name != "docs" || !syncPayls[0].Servers[0].TrustReadOnly {
		t.Fatalf("unexpected first sync payload: %+v", syncPayls[0])
	}
	if rawPayls[1] != `{"sourceLabel":"External Hub","servers":[]}` {
		t.Fatalf("expected empty array servers on second sync, got %s", rawPayls[1])
	}
}
