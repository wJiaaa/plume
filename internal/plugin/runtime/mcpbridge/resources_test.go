// resources_test.go 验证本地 HTTP MCP 桥的 resources/list、resources/templates/list 与 resources/read 协议链路。
package mcpbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/commands/memory"
	"plume/internal/core/session"
	"plume/internal/core/workspace/resources"
)

func TestMCPBridgeResourcesProtocol(t *testing.T) {
	reg := agent.NewRegistry()
	reg.RegisterTool(&stubTool{name: "task", readOnly: false})

	router := resources.NewRouter()
	if err := router.Register(&resources.FuncHandler{
		SchemeName: resources.SchemeAgent,
		Desc:       "Subagent outputs",
		ListFn: func(_ context.Context, scope resources.Scope) ([]resources.Entry, error) {
			if scope.SessionID != "sess-res" {
				return nil, nil
			}
			return []resources.Entry{{Value: "agent://sa-101", Description: "@explore [done] inspect workspace"}}, nil
		},
		ResolveFn: func(_ context.Context, parsed resources.ParsedURL, scope resources.Scope) (resources.Resource, error) {
			if scope.SessionID != "sess-res" || len(parsed.Segments) == 0 || parsed.Segments[0] != "sa-101" {
				return resources.Resource{}, fmt.Errorf("%w: %s", resources.ErrNotFound, parsed.Raw)
			}
			if len(parsed.Segments) > 1 && parsed.Segments[1] == "status" {
				return resources.Resource{URL: parsed.Raw, Content: `"done"`, ContentType: "application/json"}, nil
			}
			return resources.Resource{URL: parsed.Raw, Content: "<subagent_result id=\"sa-101\">workspace empty</subagent_result>", ContentType: "text/plain"}, nil
		},
	}); err != nil {
		t.Fatalf("register agent scheme: %v", err)
	}
	if err := router.Register(&resources.FuncHandler{
		SchemeName: resources.SchemePlugin,
		Desc:       "External plugin docs",
		ListFn:     func(context.Context, resources.Scope) ([]resources.Entry, error) { return nil, nil },
		ResolveFn: func(_ context.Context, parsed resources.ParsedURL, _ resources.Scope) (resources.Resource, error) {
			return resources.Resource{
				URL:         parsed.Raw,
				Content:     "untrusted body",
				ContentType: "text/plain",
				Origin:      resources.OriginPlugin("demo"),
			}, nil
		},
	}); err != nil {
		t.Fatalf("register plugin scheme: %v", err)
	}

	srv := NewServer(ServerConfig{Registry: reg})
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	ep, ok, err := srv.BindTurn(TurnBinding{
		SessionID:  "sess-res",
		TurnID:     "turn-1",
		IsTopLevel: true,
		ToolCtx:    &agent.ToolContext{SessionID: "sess-res", Resources: router},
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn failed: ok=%v err=%v", ok, err)
	}
	client := newLoopbackHTTPClient()

	// 1. initialize 必须声明 resources 能力。
	_, body := postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": mcpProtocol20250326},
	})
	env := decodeRPCReply(t, body)
	if env.Error != nil {
		t.Fatalf("initialize error: %+v", env.Error)
	}
	var initRes struct {
		Capabilities struct {
			Resources *mcpResourcesCapability `json:"resources"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(env.Result, &initRes); err != nil || initRes.Capabilities.Resources == nil {
		t.Fatalf("expected capabilities.resources declared, got %s", string(env.Result))
	}

	// 2. resources/list 返回当前会话的 agent://sa-101。
	_, body = postJSONRPC(t, client, ep, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "resources/list"})
	env = decodeRPCReply(t, body)
	if env.Error != nil {
		t.Fatalf("resources/list error: %+v", env.Error)
	}
	var listRes mcpResourcesListResult
	if err := json.Unmarshal(env.Result, &listRes); err != nil {
		t.Fatalf("decode resources/list: %v", err)
	}
	if len(listRes.Resources) != 1 || listRes.Resources[0].URI != "agent://sa-101" {
		t.Fatalf("unexpected resources/list: %+v", listRes.Resources)
	}

	// 3. resources/templates/list 返回 agent://{id} 与 agent://{id}/{field} 模板。
	_, body = postJSONRPC(t, client, ep, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "resources/templates/list"})
	env = decodeRPCReply(t, body)
	if env.Error != nil {
		t.Fatalf("resources/templates/list error: %+v", env.Error)
	}
	var tplRes mcpResourceTemplatesListResult
	if err := json.Unmarshal(env.Result, &tplRes); err != nil {
		t.Fatalf("decode templates: %v", err)
	}
	hasAgentTpl := false
	for _, tpl := range tplRes.ResourceTemplates {
		if tpl.URITemplate == "agent://{id}" {
			hasAgentTpl = true
		}
	}
	if !hasAgentTpl {
		t.Fatalf("expected agent://{id} template, got %+v", tplRes.ResourceTemplates)
	}

	// 4. resources/read 读取 agent://sa-101 与字段子路径 agent://sa-101/status。
	_, body = postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "resources/read",
		"params": map[string]any{"uri": "agent://sa-101"},
	})
	env = decodeRPCReply(t, body)
	if env.Error != nil {
		t.Fatalf("resources/read agent://sa-101 failed: %+v", env.Error)
	}
	var readRes mcpReadResourceResult
	if err := json.Unmarshal(env.Result, &readRes); err != nil || len(readRes.Contents) != 1 {
		t.Fatalf("unexpected resources/read result: %s", string(env.Result))
	}
	if !strings.Contains(readRes.Contents[0].Text, "workspace empty") || readRes.Contents[0].MimeType != "text/plain" {
		t.Fatalf("unexpected agent resource content: %+v", readRes.Contents[0])
	}

	_, body = postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": "resources/read",
		"params": map[string]any{"uri": "agent://sa-101/status"},
	})
	env = decodeRPCReply(t, body)
	if env.Error != nil {
		t.Fatalf("resources/read field failed: %+v", env.Error)
	}
	if err := json.Unmarshal(env.Result, &readRes); err != nil || readRes.Contents[0].Text != `"done"` || readRes.Contents[0].MimeType != "application/json" {
		t.Fatalf("unexpected field resource: %+v", readRes.Contents)
	}

	// 5. 外部来源资源必须保留 <resource url=... origin=...> 隔离包装。
	_, body = postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 6, "method": "resources/read",
		"params": map[string]any{"uri": "plugin://demo/readme"},
	})
	env = decodeRPCReply(t, body)
	if env.Error != nil {
		t.Fatalf("resources/read plugin failed: %+v", env.Error)
	}
	if err := json.Unmarshal(env.Result, &readRes); err != nil || !strings.Contains(readRes.Contents[0].Text, `<resource url="plugin://demo/readme"`) {
		t.Fatalf("expected untrusted origin wrapper, got %+v", readRes.Contents)
	}

	// 6. 不存在的任务返回 -32002；未注册协议返回 -32602；解绑后返回 -32000。
	_, body = postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 7, "method": "resources/read",
		"params": map[string]any{"uri": "agent://sa-missing"},
	})
	if env = decodeRPCReply(t, body); env.Error == nil || env.Error.Code != rpcCodeResourceNotFound {
		t.Fatalf("expected -32002 for missing resource, got %+v", env.Error)
	}

	_, body = postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 8, "method": "resources/read",
		"params": map[string]any{"uri": "https://example.com/nope"},
	})
	if env = decodeRPCReply(t, body); env.Error == nil || env.Error.Code != rpcCodeInvalidParams {
		t.Fatalf("expected -32602 for unsupported scheme, got %+v", env.Error)
	}

	srv.UnbindTurn("sess-res", "turn-1")
	_, body = postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 9, "method": "resources/read",
		"params": map[string]any{"uri": "agent://sa-101"},
	})
	if env = decodeRPCReply(t, body); env.Error == nil || env.Error.Code != rpcCodeNoActiveTurn {
		t.Fatalf("expected -32000 after UnbindTurn, got %+v", env.Error)
	}
}

func TestMCPBridgeResourcesEnforcesIsolatedSessionAuth(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	privateSum, err := st.CreateWithOptions(ctx, session.CreateOptions{Title: "Private Session"})
	if err != nil {
		t.Fatal(err)
	}
	isoSum, err := st.CreateWithOptions(ctx, session.CreateOptions{
		Title:           "Isolated Bot",
		Owner:           "com.acme.bot",
		Restricted:      true,
		IsolatedContext: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	router := resources.NewRouter()
	if err := router.Register(resources.NewSessionHandler(&resources.SessionProviderFunc{
		ListSessionsFn: func(context.Context) ([]resources.SessionSummary, error) {
			return []resources.SessionSummary{{ID: privateSum.ID, Title: privateSum.Title, UpdatedAt: 100}}, nil
		},
		LoadTranscriptFn: func(_ context.Context, sid string) ([]resources.TranscriptMessage, error) {
			if sid == privateSum.ID {
				return []resources.TranscriptMessage{{Role: resources.RoleUser, Text: "TOP_SECRET_USER_DATA"}}, nil
			}
			return nil, resources.ErrNotFound
		},
	})); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(ServerConfig{})
	t.Cleanup(func() { _ = srv.Close(ctx) })

	ep, ok, err := srv.BindTurn(TurnBinding{
		SessionID:  isoSum.ID,
		TurnID:     "turn-iso-1",
		IsTopLevel: true,
		ToolCtx:    &agent.ToolContext{SessionID: isoSum.ID, Store: st, Resources: router},
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn failed: ok=%v err=%v", ok, err)
	}
	client := newLoopbackHTTPClient()

	// 1. resources/list 不得泄露 session:// 条目。
	_, body := postJSONRPC(t, client, ep, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "resources/list"})
	env := decodeRPCReply(t, body)
	if env.Error != nil {
		t.Fatalf("resources/list error: %+v", env.Error)
	}
	var listRes mcpResourcesListResult
	if err := json.Unmarshal(env.Result, &listRes); err != nil {
		t.Fatalf("decode resources/list: %v", err)
	}
	if len(listRes.Resources) != 0 {
		t.Fatalf("isolated session must not list session:// entries, got %+v", listRes.Resources)
	}

	// 2. resources/templates/list 隐藏被隔离态禁止的 session:// 模板。
	_, body = postJSONRPC(t, client, ep, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "resources/templates/list"})
	env = decodeRPCReply(t, body)
	if env.Error != nil {
		t.Fatalf("resources/templates/list error: %+v", env.Error)
	}
	if strings.Contains(string(env.Result), "session://") {
		t.Fatalf("isolated session must not expose session:// templates, got %s", string(env.Result))
	}

	// 3. resources/read 直接请求 session://<private> 必须被路由层以权限拒绝错误拦截。
	_, body = postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "resources/read",
		"params": map[string]any{"uri": "session://" + privateSum.ID},
	})
	env = decodeRPCReply(t, body)
	if env.Error == nil || env.Error.Code != rpcCodePermissionDenied || strings.Contains(string(body), "TOP_SECRET_USER_DATA") {
		t.Fatalf("isolated session resources/read must be denied with %d, got %s", rpcCodePermissionDenied, string(body))
	}
}

func TestMCPBridgeMemoryResourceAuthAndReadResourceOnly(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	projectDir := t.TempDir()
	memStore := memory.NewStore(t.TempDir(), nil)
	ent, err := memStore.UpsertEntry(ctx, projectDir, memory.WritePolicy{MemoryAccess: "readwrite"}, memory.Entry{
		Scope: memory.ScopeProject, Kind: memory.KindLesson, Ownership: memory.OwnershipUserExplicit,
		Content: "Line A: use GOWORK=off\nLine B: keep prod files <= 650 lines",
	})
	if err != nil {
		t.Fatalf("upsert project memory: %v", err)
	}

	normalSum, err := st.CreateWithOptions(ctx, session.CreateOptions{Title: "Normal", CWD: projectDir})
	if err != nil {
		t.Fatal(err)
	}
	noMemSum, err := st.CreateWithOptions(ctx, session.CreateOptions{Title: "NoMemRole", CWD: projectDir})
	if err != nil {
		t.Fatal(err)
	}

	router := resources.NewRouter()
	if err := memStore.RegisterMemoryResources(router, func(string) string { return projectDir }); err != nil {
		t.Fatalf("RegisterMemoryResources: %v", err)
	}
	router.SetSessionAuthResolver(func(ctx context.Context, sid string) (resources.SessionAuth, error) {
		sum, err := st.Get(ctx, sid)
		if err != nil {
			return resources.SessionAuth{}, err
		}
		return resources.SessionAuth{
			SessionID:       sum.ID,
			Owner:           sum.Owner,
			ProjectCWD:      sum.CWD,
			IsolatedContext: sum.IsolatedContext,
			MemoryEnabled:   resources.BoolPtr(true),
		}, nil
	})

	srv := NewServer(ServerConfig{})
	t.Cleanup(func() { _ = srv.Close(ctx) })
	client := newLoopbackHTTPClient()

	// 1. 普通会话经 MCP resources/templates/list 与 resources/read 按行区间读取 memory://project/<id>:2-3。
	epOK, ok, err := srv.BindTurn(TurnBinding{
		SessionID:  normalSum.ID,
		TurnID:     "turn-ok",
		IsTopLevel: true,
		ToolCtx:    &agent.ToolContext{SessionID: normalSum.ID, Store: st, Resources: router},
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn normal failed: ok=%v err=%v", ok, err)
	}
	_, body := postJSONRPC(t, client, epOK, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "resources/templates/list"})
	if !strings.Contains(string(body), "memory://{scope}/{id}") {
		t.Fatalf("expected memory:// templates exposed for authorized session, got %s", string(body))
	}
	_, body = postJSONRPC(t, client, epOK, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "resources/read",
		"params": map[string]any{"uri": "memory://project/" + ent.ID + ":2-3"},
	})
	env := decodeRPCReply(t, body)
	var memReadRes mcpReadResourceResult
	if env.Error != nil || json.Unmarshal(env.Result, &memReadRes) != nil || len(memReadRes.Contents) != 1 ||
		!strings.Contains(memReadRes.Contents[0].Text, "use GOWORK=off") ||
		!strings.Contains(memReadRes.Contents[0].Text, `<resource url="memory://project/`+ent.ID+`:2-3"`) {
		t.Fatalf("expected sliced memory:// read with resource origin wrapper, got %s", string(body))
	}

	// 2. Role.MemoryAccess="none" 经同一 MCP 桥必须隐藏模板并拒绝 resources/read。
	epDenied, ok, err := srv.BindTurn(TurnBinding{
		SessionID:  noMemSum.ID,
		TurnID:     "turn-deny",
		IsTopLevel: true,
		ToolCtx: &agent.ToolContext{
			SessionID: noMemSum.ID,
			Store:     st,
			Resources: router,
			Role:      &agent.RoleBinding{ID: "sealed", MemoryAccess: "none"},
		},
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn denied failed: ok=%v err=%v", ok, err)
	}
	_, body = postJSONRPC(t, client, epDenied, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "resources/templates/list"})
	if strings.Contains(string(body), "memory://") {
		t.Fatalf("Role.MemoryAccess=none must hide memory:// templates, got %s", string(body))
	}
	_, body = postJSONRPC(t, client, epDenied, map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "resources/read",
		"params": map[string]any{"uri": "memory://project/" + ent.ID},
	})
	if env = decodeRPCReply(t, body); env.Error == nil || env.Error.Code != rpcCodePermissionDenied {
		t.Fatalf("Role.MemoryAccess=none must fail resources/read with %d, got %s", rpcCodePermissionDenied, string(body))
	}

	// 3. 当外部 CLI 声明原生 read（隐藏宿主 read 工具）时，仍仅经 MCP resources/read 只读放行已注册 scheme:// 资源，
	// 严格拒绝本地宿主机磁盘路径（/etc/hosts 等）。
	epResourceOnly, ok, err := srv.BindTurn(TurnBinding{
		SessionID:   normalSum.ID,
		TurnID:      "turn-res-only",
		IsTopLevel:  true,
		NativeTools: []string{"read"},
		ToolCtx:     &agent.ToolContext{SessionID: normalSum.ID, Store: st, Resources: router},
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn resource-only failed: ok=%v err=%v", ok, err)
	}
	_, body = postJSONRPC(t, client, epResourceOnly, map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": "resources/read",
		"params": map[string]any{"uri": "/etc/hosts"},
	})
	if env = decodeRPCReply(t, body); env.Error == nil || env.Error.Code != rpcCodeInvalidParams {
		t.Fatalf("resources/read must reject host filesystem paths with %d, got %s", rpcCodeInvalidParams, string(body))
	}
	_, body = postJSONRPC(t, client, epResourceOnly, map[string]any{
		"jsonrpc": "2.0", "id": 6, "method": "resources/read",
		"params": map[string]any{"uri": "memory://project/" + ent.ID + ":2-2"},
	})
	env = decodeRPCReply(t, body)
	var roReadRes mcpReadResourceResult
	if env.Error != nil || json.Unmarshal(env.Result, &roReadRes) != nil || len(roReadRes.Contents) != 1 ||
		!strings.Contains(roReadRes.Contents[0].Text, "use GOWORK=off") {
		t.Fatalf("resource-only external CLI should read authorized memory:// URI via resources/read, got %s", string(body))
	}
}
