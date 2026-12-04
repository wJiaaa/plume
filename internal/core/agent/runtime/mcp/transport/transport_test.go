package transport_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/mcp/transport"
)

// TestHelperProcess 在作为子进程（GO_WANT_MCP_HELPER=1）运行时充当真实 stdio MCP 服务器。
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_MCP_HELPER") != "1" {
		return
	}
	defer os.Exit(0)

	// 向 stderr 输出带各类密钥的诊断行，验证宿主的实时脱敏能力。
	fmt.Fprintln(os.Stderr, "booting server with api_key=sk-ant-1234567890abcdef123456 and Bearer secret_tok_987654321 and explicit=my-explicit-secret-xyz")

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(os.Stdout)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req transport.Message
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": transport.ProtocolVersionLatest,
					"capabilities":    map[string]any{"tools": map[string]any{"listChanged": true}},
					"serverInfo":      map[string]any{"name": "helper-stdio", "version": "1.0.0"},
				},
			})
		case "tools/list":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"tools": []map[string]any{
						{"name": "echo", "description": "echo input"},
						{"name": "slow_progress", "description": "sends progress before returning"},
						{"name": "hang", "description": "never replies"},
					},
				},
			})
		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
				Meta      map[string]any `json:"_meta"`
			}
			_ = json.Unmarshal(req.Params, &params)
			switch params.Name {
			case "echo":
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"content": []map[string]any{
							{"type": "text", "text": fmt.Sprintf("echo:%v", params.Arguments["msg"])},
						},
					},
				})
			case "slow_progress":
				tok := params.Meta["progressToken"]
				// 连续发 3 次进度通知（间隔 45ms，总计 135ms > 90ms 单次无动静超时），验证重置超时生效。
				ticker := time.NewTicker(45 * time.Millisecond)
				for i := 1; i <= 3; i++ {
					<-ticker.C
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"method":  "notifications/progress",
						"params": map[string]any{
							"progressToken": tok,
							"progress":      i,
							"total":         3,
							"message":       fmt.Sprintf("step %d", i),
						},
					})
				}
				ticker.Stop()
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"content": []map[string]any{{"type": "text", "text": "progress-done"}},
					},
				})
			case "hang":
				// 故意不返回，等待客户端超时并下发 notifications/cancelled。
			}
		}
	}
}

func TestStdioTransportEndToEndRedactionAndProgressTimeout(t *testing.T) {
	stderrCh := make(chan string, 8)
	tr := transport.NewStdioTransport(transport.StdioOptions{
		Command: os.Args[0],
		Args:    []string{"-test.run=TestHelperProcess"},
		BaseEnv: os.Environ(),
		Env:     map[string]string{"GO_WANT_MCP_HELPER": "1"},
		Secrets: []string{"my-explicit-secret-xyz"},
		OnStderrLine: func(line string) {
			select {
			case stderrCh <- line:
			default:
			}
		},
	})
	client := transport.NewClient(tr)
	defer func() { _ = client.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Connect(ctx, transport.ClientInfo{Name: "test", Version: "1"}, 5*time.Second); err != nil {
		t.Fatalf("stdio connect failed: %v", err)
	}

	// 验证 stderr 每行经过脱敏（包括显式秘密与 redact.Text 规则）。
	select {
	case line := <-stderrCh:
		for _, leaked := range []string{"sk-ant-1234567890abcdef123456", "secret_tok_987654321", "my-explicit-secret-xyz"} {
			if strings.Contains(line, leaked) {
				t.Fatalf("stderr leaked secret %q in %q", leaked, line)
			}
		}
		if !strings.Contains(line, "[secret]") {
			t.Fatalf("expected [secret] placeholder in stderr line: %q", line)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for stderr line")
	}

	// 验证普通工具调用。
	resp, err := client.CallTool(ctx, "echo", map[string]any{"msg": "hello"}, transport.CallOptions{Timeout: 3 * time.Second})
	if err != nil || len(resp.Content) != 1 || resp.Content[0]["text"] != "echo:hello" {
		t.Fatalf("unexpected echo result: resp=%+v err=%v", resp, err)
	}

	// 验证进度通知重置无动静超时：单次无动静超时 120ms，但总耗时 ~135ms 期间每 45ms 发进度，必须成功！
	var progCount atomic.Int32
	progResp, err := client.CallTool(ctx, "slow_progress", nil, transport.CallOptions{
		Timeout: 120 * time.Millisecond,
		OnProgress: func(transport.Progress) {
			progCount.Add(1)
		},
	})
	if err != nil || len(progResp.Content) == 0 || progResp.Content[0]["text"] != "progress-done" {
		t.Fatalf("progress call should reset idle timeout and succeed: resp=%+v err=%v", progResp, err)
	}
	if progCount.Load() < 3 {
		t.Fatalf("expected >=3 progress notifications, got %d", progCount.Load())
	}

	// 验证无进度无响应时精准超时返回 ErrRequestTimeout。
	_, err = client.CallTool(ctx, "hang", nil, transport.CallOptions{Timeout: 80 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error for hang tool, got %v", err)
	}
}

func TestStreamableHTTPAndLegacySSETransports(t *testing.T) {
	// 1. Streamable HTTP（兼容 2025-03-26/2025-06-18：Mcp-Session-Id + JSON/SSE 双模式 + DELETE 关闭）。
	var (
		gotDeleteSession atomic.Bool
		seenSessionID    atomic.Value
	)
	streamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			if r.Header.Get(transport.HeaderSessionID) == "sid-http-42" {
				gotDeleteSession.Store(true)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var msg transport.Message
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if sid := r.Header.Get(transport.HeaderSessionID); sid != "" {
			seenSessionID.Store(sid)
		}
		switch msg.Method {
		case "initialize":
			w.Header().Set(transport.HeaderSessionID, "sid-http-42")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"protocolVersion": transport.ProtocolVersion20250326,
					"capabilities":    map[string]any{"tools": map[string]any{}},
				},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			// 使用 text/event-stream SSE 流返回响应，验证双模式解析。
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			payload, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"tools": []map[string]any{{"name": "stream_ping", "description": "via sse stream"}},
				},
			})
			_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(payload))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer streamSrv.Close()

	shTr := transport.NewStreamableHTTPTransport(transport.StreamableHTTPOptions{
		URL:        streamSrv.URL,
		HTTPClient: streamSrv.Client(),
	})
	shClient := transport.NewClient(shTr)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := shClient.Connect(ctx, transport.ClientInfo{Name: "test", Version: "1"}, 3*time.Second); err != nil {
		t.Fatalf("streamable http connect failed: %v", err)
	}
	tools, err := shClient.ListTools(ctx, 3*time.Second)
	if err != nil || len(tools) != 1 || tools[0].Name != "stream_ping" {
		t.Fatalf("streamable http list tools failed: tools=%+v err=%v", tools, err)
	}
	if seenSessionID.Load() != "sid-http-42" || shTr.SessionID() != "sid-http-42" {
		t.Fatalf("expected Mcp-Session-Id=sid-http-42 propagated, got seen=%v tr=%q", seenSessionID.Load(), shTr.SessionID())
	}
	_ = shClient.Close()
	if !gotDeleteSession.Load() {
		t.Fatalf("expected DELETE request carrying Mcp-Session-Id on Close")
	}

	// 2. Legacy SSE（兼容 2024-11-05：GET 下发 endpoint + POST 发消息 + SSE 推送响应）。
	var sseMu sync.Mutex
	sseOut := make(chan string, 16)
	sseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sse":
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set(transport.HeaderSessionID, "sid-sse-99")
			flusher, _ := w.(http.Flusher)
			_, _ = fmt.Fprintf(w, "event: endpoint\ndata: /messages?session=99\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			for {
				select {
				case line := <-sseOut:
					_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", line)
					if flusher != nil {
						flusher.Flush()
					}
				case <-r.Context().Done():
					return
				}
			}
		case "/messages":
			var msg transport.Message
			if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			sseMu.Lock()
			switch msg.Method {
			case "initialize":
				b, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": map[string]any{
						"protocolVersion": transport.ProtocolVersion20241105,
						"capabilities":    map[string]any{"tools": map[string]any{}},
					},
				})
				sseOut <- string(b)
			case "tools/list":
				b, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": map[string]any{
						"tools": []map[string]any{{"name": "legacy_sse_tool"}},
					},
				})
				sseOut <- string(b)
			}
			sseMu.Unlock()
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	defer sseSrv.Close()

	sseTr := transport.NewSSETransport(transport.SSEOptions{
		URL:        sseSrv.URL + "/sse",
		HTTPClient: sseSrv.Client(),
	})
	sseClient := transport.NewClient(sseTr)
	defer func() { _ = sseClient.Close() }()
	if err := sseClient.Connect(ctx, transport.ClientInfo{Name: "test", Version: "1"}, 3*time.Second); err != nil {
		t.Fatalf("legacy sse connect failed: %v", err)
	}
	sseTools, err := sseClient.ListTools(ctx, 3*time.Second)
	if err != nil || len(sseTools) != 1 || sseTools[0].Name != "legacy_sse_tool" {
		t.Fatalf("legacy sse list tools failed: tools=%+v err=%v", sseTools, err)
	}
}
