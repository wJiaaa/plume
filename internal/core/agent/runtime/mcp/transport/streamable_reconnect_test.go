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
			if n == 2 {
				_, _ = w.Write([]byte("id: get-ev-2\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/second\"}\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
				return
			}
			_, _ = w.Write([]byte("id: get-ev-3\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/third\"}\n\n"))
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
	for len(seen) < 3 {
		select {
		case m := <-pushedCh:
			seen[m] = true
		case <-deadline:
			t.Fatalf("GET SSE did not deliver all notifications across EOF reconnects, seen=%v", seen)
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
	if len(getLastIDs) < 3 || getLastIDs[0] != "" || getLastIDs[1] != "get-ev-1" || getLastIDs[2] != "get-ev-2" {
		t.Fatalf("GET SSE Last-Event-ID sequence mismatch: got %v, want [\"\", \"get-ev-1\", \"get-ev-2\"]", getLastIDs)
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

func TestStreamableHTTPGetSSERetryableStatusReconnectsAndInitialStops(t *testing.T) {
	retryStatuses := []int{
		http.StatusTooManyRequests,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
	}
	for _, status := range retryStatuses {
		status := status
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			var (
				getAttempts     atomic.Int32
				unexpectedClose atomic.Int32
				mu              sync.Mutex
				recoveredLastID string
			)
			pushedCh := make(chan string, 4)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPost:
					w.Header().Set(transport.HeaderSessionID, "sess-retry")
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`))
				case http.MethodGet:
					n := getAttempts.Add(1)
					if n == 1 {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = w.Write([]byte("id: ev-1\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/before\"}\n\n"))
						if flusher, ok := w.(http.Flusher); ok {
							flusher.Flush()
						}
						return
					}
					if n == 2 {
						w.Header().Set("Content-Type", "text/plain")
						w.WriteHeader(status)
						_, _ = w.Write([]byte("temporary outage"))
						return
					}
					mu.Lock()
					recoveredLastID = r.Header.Get(transport.HeaderLastEventID)
					mu.Unlock()
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte("id: ev-2\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/after\"}\n\n"))
					if flusher, ok := w.(http.Flusher); ok {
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
				t.Fatal(err)
			}
			tr.StartEventStream()

			seen := map[string]bool{}
			deadline := time.After(5 * time.Second)
			for len(seen) < 2 {
				select {
				case m := <-pushedCh:
					seen[m] = true
				case <-deadline:
					t.Fatalf("status %d did not reconnect and deliver second notification; attempts=%d seen=%v", status, getAttempts.Load(), seen)
				}
			}
			if getAttempts.Load() < 3 {
				t.Fatalf("expected >= 3 GET attempts across %d recovery, got %d", status, getAttempts.Load())
			}
			if unexpectedClose.Load() != 0 {
				t.Fatalf("transient %d on established SSE must not trigger onClose", status)
			}
			mu.Lock()
			gotLastID := recoveredLastID
			mu.Unlock()
			if gotLastID != "ev-1" {
				t.Fatalf("recovered GET SSE should carry Last-Event-ID=ev-1, got %q", gotLastID)
			}
		})
	}

	// 尚未建流（!established）即遇 503 时保持静默停止，不进入无限重连也不影响 POST。
	t.Run("initial_503_stops", func(t *testing.T) {
		var getAttempts atomic.Int32
		var unexpectedClose atomic.Int32
		firstGetSeen := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPost:
				w.Header().Set(transport.HeaderSessionID, "sess-init-503")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`))
			case http.MethodGet:
				if getAttempts.Add(1) == 1 {
					firstGetSeen <- struct{}{}
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			case http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer srv.Close()

		tr := transport.NewStreamableHTTPTransport(transport.StreamableHTTPOptions{
			URL:        srv.URL,
			HTTPClient: srv.Client(),
		})
		if err := tr.Start(context.Background(), func(transport.Message) {}, func(err error) {
			if err != nil {
				unexpectedClose.Add(1)
			}
		}); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tr.Close() }()

		if err := tr.Send(context.Background(), transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "initialize"}); err != nil {
			t.Fatal(err)
		}
		tr.StartEventStream()

		select {
		case <-firstGetSeen:
		case <-time.After(2 * time.Second):
			t.Fatal("initial GET SSE was not attempted")
		}
		time.Sleep(700 * time.Millisecond)
		if got := getAttempts.Load(); got != 1 {
			t.Fatalf("unestablished 503 must stop without retrying, got %d attempts", got)
		}
		if unexpectedClose.Load() != 0 {
			t.Fatalf("unestablished 503 must not close transport, got %d", unexpectedClose.Load())
		}
		if err := tr.Send(context.Background(), transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`2`), Method: "ping"}); err != nil {
			t.Fatalf("POST after initial GET 503 should stay healthy: %v", err)
		}
	})
}

func TestStreamableHTTPGetSSEClampsMinRetryBackoff(t *testing.T) {
	var (
		mu            sync.Mutex
		firstClosedAt time.Time
		secondArrived time.Time
		getAttempts   atomic.Int32
	)
	pushedCh := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			w.Header().Set(transport.HeaderSessionID, "sess-clamp")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`))
		case http.MethodGet:
			n := getAttempts.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			if n == 1 {
				_, _ = w.Write([]byte("retry: 1\nid: clamp-1\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/first\"}\n\n"))
				if flusher, ok := w.(http.Flusher); ok {
					flusher.Flush()
				}
				mu.Lock()
				firstClosedAt = time.Now()
				mu.Unlock()
				return
			}
			mu.Lock()
			if secondArrived.IsZero() {
				secondArrived = time.Now()
			}
			mu.Unlock()
			_, _ = w.Write([]byte("id: clamp-2\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/second\"}\n\n"))
			if flusher, ok := w.(http.Flusher); ok {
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
	}, nil); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()

	if err := tr.Send(context.Background(), transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "initialize"}); err != nil {
		t.Fatal(err)
	}
	tr.StartEventStream()

	seen := map[string]bool{}
	deadline := time.After(3 * time.Second)
	for len(seen) < 2 {
		select {
		case m := <-pushedCh:
			seen[m] = true
		case <-deadline:
			t.Fatalf("expected both notifications after clamped retry: 1 reconnect, seen=%v", seen)
		}
	}

	mu.Lock()
	gap := secondArrived.Sub(firstClosedAt)
	mu.Unlock()
	if gap < 450*time.Millisecond {
		t.Fatalf("retry: 1 must be clamped to eventStreamMinBackoff (500ms), got reconnect gap %v", gap)
	}
}
