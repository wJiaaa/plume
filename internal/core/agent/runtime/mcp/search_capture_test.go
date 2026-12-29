// search_capture_test.go 提供纯内存零进程的 MCP 按需延迟目录与检索捕获夹具自检。
package mcp_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/transport"
)

type captureMCPTransport struct {
	mu        sync.Mutex
	onMessage func(transport.Message)
	onClose   func(error)
	closed    bool
	tools     []transport.RawTool
}

func (c *captureMCPTransport) Start(_ context.Context, onMessage func(transport.Message), onClose func(error)) error {
	c.mu.Lock()
	c.onMessage = onMessage
	c.onClose = onClose
	c.mu.Unlock()
	return nil
}

func (c *captureMCPTransport) Send(_ context.Context, msg transport.Message) error {
	c.mu.Lock()
	closed := c.closed
	onMsg := c.onMessage
	c.mu.Unlock()
	if closed {
		return transport.ErrClosed
	}
	if !msg.IsRequest() {
		return nil
	}
	reply := func(v any) {
		raw, _ := json.Marshal(v)
		if onMsg != nil {
			onMsg(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: raw})
		}
	}
	switch msg.Method {
	case "initialize":
		reply(map[string]any{
			"protocolVersion": transport.ProtocolVersionLatest,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		})
	case "tools/list":
		reply(map[string]any{"tools": c.tools})
	default:
		reply(map[string]any{})
	}
	return nil
}

func (c *captureMCPTransport) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	cb := c.onClose
	c.mu.Unlock()
	if cb != nil {
		cb(nil)
	}
	return nil
}

func TestDeferredMCPSearchCapture(t *testing.T) {
	readOnly := true
	destructive := true
	tools := []transport.RawTool{
		{
			Name:        "list_records",
			Description: "Read-only listing tool",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{"filter": map[string]any{"type": "string"}}},
			Annotations: &transport.ToolAnnotation{ReadOnlyHint: &readOnly},
		},
		{
			Name:        "purge_records",
			Description: "Destructive administrative purge",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{"confirm": map[string]any{"type": "boolean"}}},
			Annotations: &transport.ToolAnnotation{DestructiveHint: &destructive},
		},
	}

	readyCh := make(chan struct{}, 1)
	mgr := mcp.NewManager(mcp.ManagerOptions{
		DataDir:     t.TempDir(),
		DeferTokens: 1,
		OnToolsChanged: func(entries []mcp.ToolEntry) {
			if len(entries) >= 2 {
				select {
				case readyCh <- struct{}{}:
				default:
				}
			}
		},
		TransportFactory: func(_ mcp.ServerConfig, _ []string, _ []string, _ func(string), _ *oauth.Authorizer) (transport.Transport, error) {
			return &captureMCPTransport{tools: tools}, nil
		},
	})
	defer func() { _ = mgr.CloseAll(context.Background()) }()

	mgr.Sync([]mcp.ServerConfig{{
		ID:        "srv-demo",
		Name:      "DemoMCP",
		Enabled:   true,
		Transport: mcp.TransportStdio,
		Command:   "mock",
	}}, false)

	select {
	case <-readyCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for MCP tools registration, got %d", len(mgr.Tools()))
	}

	exposed := mgr.ResolveExposedTools("sess-capture")
	if !exposed.Deferred || !strings.Contains(exposed.SystemSection, "DemoMCP") {
		t.Fatalf("expected deferred MCP catalogue for DemoMCP, got deferred=%v section=%q", exposed.Deferred, exposed.SystemSection)
	}
	res := mgr.ExecuteSearchTool(map[string]any{"query": "records"})
	if res.IsError || !strings.Contains(res.Output, "list_records") || !strings.Contains(res.Output, "purge_records") {
		t.Fatalf("expected deterministic search output containing both tools, got err=%v out=%q", res.IsError, res.Output)
	}
}
