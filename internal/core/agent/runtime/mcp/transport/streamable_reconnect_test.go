// streamable_reconnect_test.go 验证 MCP Streamable HTTP 遇 404 会话过期触发重建、独立 GET SSE 断流续连、协议隔离与错误链保真。
package transport_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/mcp/transport"
)

func TestStreamableHTTP404ExpiredSessionTriggersOnClose(t *testing.T) {
	var postCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		n := postCount.Add(1)
		if n == 1 {
			w.Header().Set(transport.HeaderSessionID, "sess-1")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("session expired"))
	}))
	defer srv.Close()

	tr := transport.NewStreamableHTTPTransport(transport.StreamableHTTPOptions{
		URL:        srv.URL,
		HTTPClient: srv.Client(),
	})
	closedCh := make(chan error, 2)
	if err := tr.Start(context.Background(), func(transport.Message) {}, func(err error) {
		closedCh <- err
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()

	if err := tr.Send(context.Background(), transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "ping"}); err != nil {
		t.Fatalf("first send failed: %v", err)
	}
	err := tr.Send(context.Background(), transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`2`), Method: "ping"})
	var statusErr *transport.HTTPStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusNotFound {
		t.Fatalf("want 404 HTTPStatusError, got %v", err)
	}
	select {
	case cerr := <-closedCh:
		if cerr == nil {
			t.Fatal("expected non-nil close error on 404 session expiry")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("404 on active session did not trigger onClose")
	}
	if got := tr.SessionID(); got != "" {
		t.Fatalf("expired sessionID should be cleared, got %q", got)
	}
}

func TestStreamableHTTPGetSSEReconnectsOnEOFWithoutKillingSession(t *testing.T) {
	var (
		mu              sync.Mutex
		getLastIDs      []string
		postSawLastID   bool
		getAttempts     atomic.Int32
		unexpectedClose atomic.Int32
	)
	pushedCh := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			if r.Header.Get(transport.HeaderLastEventID) != "" {
				mu.Lock()
				postSawLastID = true
				mu.Unlock()
			}
			w.Header().Set(transport.HeaderSessionID, "sess-sse")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("id: post-ev-99\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}\n\n"))
		case http.MethodGet:
			mu.Lock()
			getLastIDs = append(getLastIDs, r.Header.Get(transport.HeaderLastEventID))
			mu.Unlock()
			n := getAttempts.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			if n == 1 {
				// 首次 GET 发送保活非 JSON 帧与正常事件后由服务端正常 EOF 关流（模拟代理空闲超时）。
				_, _ = w.Write([]byte("retry: 20\nevent: ping\ndata: keepalive\n\nid: get-ev-1\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/first\"}\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
				return
			}
			_, _ = w.Write([]byte("id: get-ev-2\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/second\"}\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	tr := transport.NewStreamableHTTPTransport(transport.StreamableHTTPOptions{
		URL:        srv.URL,
		HTTPClient: srv.Client(),
	})
	if err := tr.Start(context.Background(), func(msg transport.Message) {
		if msg.Method != "" {
			pushedCh <- msg.Method
		}
	}, func(err error) {
		if err != nil {
			unexpectedClose.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()

	if err := tr.Send(context.Background(), transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "initialize"}); err != nil {
		t.Fatalf("init send failed: %v", err)
	}
	tr.StartEventStream()

	seen := map[string]bool{}
	deadline := time.After(3 * time.Second)
	for len(seen) < 2 {
		select {
		case m := <-pushedCh:
			seen[m] = true
		case <-deadline:
			t.Fatalf("GET SSE did not deliver both notifications across EOF reconnect, seen=%v", seen)
		}
	}

	// GET EOF 续连后 POST 会话必须仍存活，且 POST 绝不能附带 Last-Event-ID。
	if err := tr.Send(context.Background(), transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`2`), Method: "ping"}); err != nil {
		t.Fatalf("POST after GET SSE EOF should stay healthy, got: %v", err)
	}
	if unexpectedClose.Load() != 0 {
		t.Fatalf("GET SSE normal EOF must not trigger unexpected onClose, got %d", unexpectedClose.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if postSawLastID {
		t.Fatal("POST requests must never send Last-Event-ID header")
	}
	if len(getLastIDs) < 2 || getLastIDs[0] != "" || getLastIDs[1] != "get-ev-1" {
		t.Fatalf("GET SSE Last-Event-ID sequence mismatch: got %v, want [\"\", \"get-ev-1\"]", getLastIDs)
	}
	if got := tr.LastEventID(); got != "get-ev-2" {
		t.Fatalf("LastEventID should advance to get-ev-2, got %q", got)
	}
}

func TestStreamableHTTPGetSSE404TriggersOnCloseAndPreservesErrorChain(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			w.Header().Set(transport.HeaderSessionID, "sess-404")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","capabilities":{},"serverInfo":{"name":"t","version":"1"}}}`))
		case http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("session gone"))
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	tr := transport.NewStreamableHTTPTransport(transport.StreamableHTTPOptions{
		URL:        srv.URL,
		HTTPClient: srv.Client(),
	})
	closedCh := make(chan error, 1)
	if err := tr.Start(context.Background(), func(transport.Message) {}, func(err error) {
		closedCh <- err
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()

	if err := tr.Send(context.Background(), transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "ping"}); err != nil {
		t.Fatal(err)
	}
	tr.StartEventStream()

	select {
	case cerr := <-closedCh:
		var httpErr *transport.HTTPStatusError
		if !errors.As(cerr, &httpErr) || httpErr.StatusCode != http.StatusNotFound {
			t.Fatalf("GET 404 should pass *HTTPStatusError to onClose, got %v", cerr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("GET 404 on active session did not trigger onClose")
	}
}
