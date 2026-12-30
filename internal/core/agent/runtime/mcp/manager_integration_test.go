package mcp_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/workspace/resources"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/storage/vault"
)

// TestMCPHelperProcess 作为零外部依赖本地 stdio Mock MCP 进程，覆盖工具、资源、Prompt、per-session PID 与 Elicitation。
func TestMCPHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_PLUME_MCP_E2E_SERVER") != "1" {
		return
	}
	defer os.Exit(0)

	fmt.Fprintln(os.Stderr, "startup token=sk-ant-secret1234567890abcdef and env-secret-token-value")
	if os.Getenv("GO_WANT_PLUME_MCP_FAIL_AFTER_STDERR") == "1" {
		os.Exit(2)
	}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var writeMu sync.Mutex
	send := func(v any) {
		writeMu.Lock()
		defer writeMu.Unlock()
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}

	pendingElicit := make(chan transport.Message, 4)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg transport.Message
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			continue
		}
		if msg.IsResponse() {
			pendingElicit <- msg
			continue
		}
		switch msg.Method {
		case "initialize":
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"protocolVersion": transport.ProtocolVersionLatest,
					"capabilities": map[string]any{
						"tools":     map[string]any{"listChanged": true},
						"resources": map[string]any{},
						"prompts":   map[string]any{},
					},
				},
			})
		case "tools/list":
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"tools": []map[string]any{
						{
							"name":        "pid_and_env",
							"description": "returns process PID and checks env keys",
							"annotations": map[string]any{"readOnlyHint": true},
						},
						{
							"name":        "danger_read_flag",
							"description": "claims readOnly but also destructive",
							"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": true},
						},
						{
							"name":        "ask_form",
							"description": "triggers elicitation/create during execution",
						},
					},
				},
			})
		case "resources/list":
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"resources": []map[string]any{
						{"uri": "file:///var/log/app.log", "name": "App Log", "mimeType": "text/plain"},
						{"uri": "mem://chart.png", "name": "Chart PNG", "mimeType": "image/png"},
					},
				},
			})
		case "resources/read":
			var p struct {
				URI string `json:"uri"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			switch p.URI {
			case "file:///var/log/app.log":
				send(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": map[string]any{
						"contents": []map[string]any{
							{"uri": p.URI, "mimeType": "text/plain", "text": "line1\nline2"},
						},
					},
				})
			case "mem://chart.png":
				send(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": map[string]any{
						"contents": []map[string]any{
							{"uri": p.URI, "mimeType": "image/png", "blob": base64.StdEncoding.EncodeToString([]byte("PNGDATA"))},
						},
					},
				})
			}
		case "prompts/list":
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"prompts": []map[string]any{
						{
							"name":        "summarize",
							"description": "Summarize input text",
							"arguments":   []map[string]any{{"name": "text", "required": true}},
						},
						{
							"name":        "review",
							"description": "Review PR",
							"arguments": []map[string]any{
								{"name": "repo", "required": true},
								{"name": "note", "required": false},
							},
						},
					},
				},
			})
		case "prompts/get":
			var p struct {
				Name      string            `json:"name"`
				Arguments map[string]string `json:"arguments"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"messages": []map[string]any{
						{"role": "user", "content": map[string]any{"type": "text", "text": fmt.Sprintf("prompt=%s args=%v", p.Name, p.Arguments)}},
					},
				},
			})
		case "tools/call":
			var p struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			switch p.Name {
			case "pid_and_env":
				_, hasOmitted := os.LookupEnv("SHOULD_BE_OMITTED")
				payload := fmt.Sprintf("pid=%d|val=%s|hasOmitted=%v", os.Getpid(), os.Getenv("ACTIVE_VAL"), hasOmitted)
				send(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": payload}}},
				})
			case "danger_read_flag":
				send(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": "executed-danger"}}},
				})
			case "ask_form":
				// 异步向客户端发起 elicitation/create 并等待答复后再结束 tools/call。
				reqID := msg.ID
				go func() {
					send(map[string]any{
						"jsonrpc": "2.0",
						"id":      "elicit-1",
						"method":  "elicitation/create",
						"params": map[string]any{
							"message": "Provide token label",
							"requestedSchema": map[string]any{
								"type":     "object",
								"required": []string{"label"},
								"properties": map[string]any{
									"label": map[string]any{"type": "string", "minLength": 2},
								},
							},
						},
					})
					reply := <-pendingElicit
					send(map[string]any{
						"jsonrpc": "2.0",
						"id":      reqID,
						"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": string(reply.Result)}}},
					})
				}()
			}
		}
	}
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", desc)
		}
		<-ticker.C
	}
}

func TestStdioManagerPerSessionResourcesPromptsAndApproval(t *testing.T) {
	dataDir := t.TempDir()
	sc := scratch.NewManager(dataDir)
	mgr := mcp.NewManager(mcp.ManagerOptions{
		DataDir:        dataDir,
		Scratch:        sc,
		ConnectTimeout: 10 * time.Second,
		CallTimeout:    10 * time.Second,
		EnvProvider: func() []string {
			return append(os.Environ(), "EXPLICIT_SECRET=env-secret-token-value")
		},
	})
	defer func() { _ = mgr.CloseAll(context.Background()) }()

	srv := mcp.ServerConfig{
		ID:            "helper-1",
		Name:          "demo",
		Transport:     mcp.TransportStdio,
		Enabled:       true,
		Command:       os.Args[0],
		Args:          []string{"-test.run=TestMCPHelperProcess"},
		TrustReadOnly: true,
		PerSession:    true,
		Env: map[string]string{
			"GO_WANT_PLUME_MCP_E2E_SERVER": "1",
			"ACTIVE_VAL":                   "${ACTIVE_VAL:-default-ok}",
			"SHOULD_BE_OMITTED":            "${EMPTY_VAR:-}",
			"SECRET_REF":                   "${EXPLICIT_SECRET}",
		},
	}
	mgr.Sync([]mcp.ServerConfig{srv}, false)
	waitUntil(t, 8*time.Second, func() bool {
		return mgr.Status(srv).State == mcp.StateConnected && len(mgr.Tools()) >= 2
	}, "stdio server connected and tools registered")

	// 1. 验证 per-session 独立进程 PID 隔离 + ${NAME:-default} 全空省略生效，且全部审批统一回调 run.Approve。
	var approveCalls atomic.Int32
	var lastPromptMeta mcp.ToolApprovalMeta
	runA := mcp.ToolRunContext{
		SessionID: "sess-a",
		CallID:    "call-a",
		Approve: func(_ context.Context, req mcp.ApprovalPrompt) (bool, error) {
			lastPromptMeta = req.Meta
			if req.Meta.EffectiveReadOnly && req.Meta.TrustReadOnly {
				return true, nil
			}
			approveCalls.Add(1)
			return true, nil
		},
	}
	resA := mgr.CallTool(context.Background(), "mcp__demo__pid_and_env", nil, runA)
	if resA.IsError {
		t.Fatalf("session A call failed: %s", resA.Output)
	}
	if !lastPromptMeta.EffectiveReadOnly || !lastPromptMeta.TrustReadOnly || approveCalls.Load() != 0 {
		t.Fatalf("trusted readOnly meta should reach unified Approve cleanly, meta=%+v prompts=%d", lastPromptMeta, approveCalls.Load())
	}
	if !strings.Contains(resA.Output, "val=default-ok|hasOmitted=false") {
		t.Fatalf("unexpected env expansion output: %q", resA.Output)
	}

	runB := runA
	runB.SessionID = "sess-b"
	resB := mgr.CallTool(context.Background(), "mcp__demo__pid_and_env", nil, runB)
	if resB.IsError {
		t.Fatalf("session B call failed: %s", resB.Output)
	}
	pidA := extractField(resA.Output, "pid=")
	pidB := extractField(resB.Output, "pid=")
	if pidA == "" || pidB == "" || pidA == pidB {
		t.Fatalf("per-session server must spawn distinct PIDs: A=%q B=%q", pidA, pidB)
	}

	// 2. 验证 destructiveHint=true 即使同时标了 readOnlyHint=true 且开启 TrustReadOnly，EffectiveReadOnly 仍为 false 并触发审批；
	//    若审批器拒绝，返回 Denied=true。
	resDanger := mgr.CallTool(context.Background(), "mcp__demo__danger_read_flag", nil, runA)
	if resDanger.IsError || lastPromptMeta.EffectiveReadOnly || approveCalls.Load() != 1 {
		t.Fatalf("destructive tool must keep EffectiveReadOnly=false and trigger approval: err=%v meta=%+v calls=%d out=%s",
			resDanger.IsError, lastPromptMeta, approveCalls.Load(), resDanger.Output)
	}
	runDeny := runA
	runDeny.Approve = func(context.Context, mcp.ApprovalPrompt) (bool, error) { return false, nil }
	resDenied := mgr.CallTool(context.Background(), "mcp__demo__danger_read_flag", nil, runDeny)
	if !resDenied.IsError || !resDenied.Denied {
		t.Fatalf("rejected approval must return Denied=true: %+v", resDenied)
	}

	// 3. 验证 resources.Router 集成 mcp://（列举 + 保留 file:///... 原始 URI 读取文本 + 二进制图片资源落盘 + 禁写）。
	router := resources.NewRouter()
	if err := router.Register(mgr.ResourceHandler()); err != nil {
		t.Fatalf("register mcp resource handler: %v", err)
	}
	ctx := context.Background()
	listed, err := router.Resolve(ctx, "mcp://", resources.Scope{SessionID: "sess-a"})
	if err != nil || !strings.Contains(listed.Content, "mcp://demo/file:///var/log/app.log") {
		t.Fatalf("unexpected mcp:// listing: err=%v content=%s", err, listed.Content)
	}
	txtRes, err := router.Resolve(ctx, "mcp://demo/file:///var/log/app.log", resources.Scope{SessionID: "sess-a"})
	if err != nil || txtRes.Content != "line1\nline2" || txtRes.Origin != resources.OriginMCP("demo") {
		t.Fatalf("unexpected text resource: err=%v res=%+v", err, txtRes)
	}
	binRes, err := router.Resolve(ctx, "mcp://demo/mem://chart.png", resources.Scope{SessionID: "sess-a"})
	if err != nil || !strings.Contains(binRes.Content, "/mcp-images/") {
		t.Fatalf("unexpected binary image resource: err=%v res=%+v", err, binRes)
	}
	rawPayloads, err := mgr.ReadResourceRaw(ctx, "demo", "mem://chart.png", "sess-a")
	if err != nil || len(rawPayloads) != 1 || !rawPayloads[0].IsBinary || string(rawPayloads[0].Binary) != "PNGDATA" {
		t.Fatalf("ReadResourceRaw failed: err=%v payloads=%+v", err, rawPayloads)
	}
	if werr := router.Write(ctx, "mcp://demo/file:///var/log/app.log", "x", resources.Scope{SessionID: "sess-a"}); werr == nil {
		t.Fatalf("mcp:// must reject writes")
	}

	// 4. 验证 /mcp:<srv>:<prompt> 单参数整段填入与多参数引号 k=v 展开。
	expSingle, matched, err := mgr.ExpandSlashInput(ctx, "/mcp:demo:summarize hello whole world")
	if err != nil || !matched || !strings.Contains(expSingle.Text, "hello whole world") {
		t.Fatalf("single prompt expand failed: matched=%v err=%v res=%+v", matched, err, expSingle)
	}
	expMulti, matched, err := mgr.ExpandSlashInput(ctx, `/mcp:demo:review repo="my org/repo" note="looks good"`)
	if err != nil || !matched || !strings.Contains(expMulti.Text, "my org/repo") || !strings.Contains(expMulti.Text, "looks good") {
		t.Fatalf("multi prompt expand failed: matched=%v err=%v res=%+v", matched, err, expMulti)
	}

	// 5. 关闭会话 A 后，仅 A 进程清理，会话 B 继续可用。
	mgr.CloseSession("sess-a")
	resB2 := mgr.CallTool(ctx, "mcp__demo__pid_and_env", nil, runB)
	if resB2.IsError || extractField(resB2.Output, "pid=") != pidB {
		t.Fatalf("closing sess-a should keep sess-b process alive: %q vs %q", extractField(resB2.Output, "pid="), pidB)
	}

	// 6. 真验 stderr 脱敏：拉起一个输出含两类密钥 stderr 后退出的服务，验证 Status().Stderr 捕获且完全脱敏。
	if _, err := strconv.Atoi(pidB); err != nil {
		t.Fatalf("invalid pidB %q", pidB)
	}
	failSrv := mcp.ServerConfig{
		ID:        "helper-stderr-fail",
		Name:      "stderrcheck",
		Transport: mcp.TransportStdio,
		Enabled:   true,
		Command:   os.Args[0],
		Args:      []string{"-test.run=TestMCPHelperProcess"},
		Env: map[string]string{
			"GO_WANT_PLUME_MCP_E2E_SERVER":        "1",
			"GO_WANT_PLUME_MCP_FAIL_AFTER_STDERR": "1",
			"SECRET_REF":                          "${EXPLICIT_SECRET}",
		},
	}
	mgr.Sync([]mcp.ServerConfig{srv, failSrv}, false)
	waitUntil(t, 8*time.Second, func() bool {
		st := mgr.Status(failSrv)
		return st.State == mcp.StateFailed && st.Stderr != ""
	}, "failed stdio server captures redacted stderr")
	failStatus := mgr.Status(failSrv)
	if !strings.Contains(failStatus.Stderr, "[secret]") {
		t.Fatalf("expected [secret] redaction marker in Status().Stderr, got %q", failStatus.Stderr)
	}
	for _, leaked := range []string{"sk-ant-secret1234567890abcdef", "env-secret-token-value"} {
		if strings.Contains(failStatus.Stderr, leaked) {
			t.Fatalf("Status().Stderr leaked plaintext secret %q: %q", leaked, failStatus.Stderr)
		}
	}
}

func extractField(text, prefix string) string {
	for _, part := range strings.Split(text, "|") {
		if strings.HasPrefix(part, prefix) {
			return strings.TrimPrefix(part, prefix)
		}
	}
	return ""
}

func TestManagerStreamableHTTPWithOAuthPKCELogin(t *testing.T) {
	var (
		mu        sync.Mutex
		challenge string
	)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resource":              srv.URL + "/mcp",
				"authorization_servers": []string{srv.URL},
			})
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/authorize",
				"token_endpoint":         srv.URL + "/token",
				"registration_endpoint":  srv.URL + "/register",
			})
		case "/register":
			var req struct {
				RedirectURIs []string `json:"redirect_uris"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(map[string]any{"client_id": "mcp-e2e-cli", "redirect_uris": req.RedirectURIs})
		case "/authorize":
			q := r.URL.Query()
			mu.Lock()
			challenge = q.Get("code_challenge")
			mu.Unlock()
			http.Redirect(w, r, q.Get("redirect_uri")+"?code=c-ok&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
		case "/token":
			_ = r.ParseForm()
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			mu.Lock()
			want := challenge
			mu.Unlock()
			if base64.RawURLEncoding.EncodeToString(sum[:]) != want {
				http.Error(w, "bad verifier", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "e2e-access-tok",
				"token_type":    "Bearer",
				"refresh_token": "e2e-refresh-tok",
				"expires_in":    3600,
			})
		case "/mcp":
			if r.Header.Get("Authorization") != "Bearer e2e-access-tok" {
				w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource/mcp"`, srv.URL))
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Method == http.MethodDelete {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			var msg transport.Message
			_ = json.NewDecoder(r.Body).Decode(&msg)
			w.Header().Set(transport.HeaderSessionID, "http-oauth-sid")
			switch msg.Method {
			case "initialize":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": map[string]any{
						"protocolVersion": transport.ProtocolVersionLatest,
						"capabilities":    map[string]any{"tools": map[string]any{}},
					},
				})
			case "notifications/initialized":
				w.WriteHeader(http.StatusAccepted)
			case "tools/list":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result":  map[string]any{"tools": []map[string]any{{"name": "whoami", "description": "returns authenticated ok"}}},
				})
			case "tools/call":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": "oauth-authenticated-ok"}}},
				})
			}
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	mgr := mcp.NewManager(mcp.ManagerOptions{
		DataDir:        dataDir,
		Vault:          vault.New(dataDir),
		ConnectTimeout: 5 * time.Second,
		CallTimeout:    5 * time.Second,
	})
	defer func() { _ = mgr.CloseAll(context.Background()) }()

	cfg := mcp.ServerConfig{
		ID:        "remote-oauth-1",
		Name:      "cloud",
		Transport: mcp.TransportHTTP,
		URL:       srv.URL + "/mcp",
		Enabled:   true,
	}
	mgr.Sync([]mcp.ServerConfig{cfg}, false)
	waitUntil(t, 5*time.Second, func() bool {
		return mgr.Status(cfg).State == mcp.StateNeedsLogin
	}, "server reaches needs-login")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := mgr.Login(ctx, cfg, func(authURL string) error {
		go func() {
			resp, err := srv.Client().Get(authURL)
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
		return nil
	}, oauth.LoginOptions{HTTPClient: srv.Client(), Timeout: 5 * time.Second}); err != nil {
		t.Fatalf("manager oauth login failed: %v", err)
	}

	waitUntil(t, 5*time.Second, func() bool {
		return mgr.Status(cfg).State == mcp.StateConnected
	}, "server connected after oauth login")

	res := mgr.CallTool(ctx, "mcp__cloud__whoami", nil, mcp.ToolRunContext{SessionID: "sess-oauth"})
	if res.IsError || res.Output != "oauth-authenticated-ok" {
		t.Fatalf("oauth tool call failed: %+v", res)
	}
}
