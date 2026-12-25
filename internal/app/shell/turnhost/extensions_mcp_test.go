// extensions_mcp_test.go 验证启用插件连接器加载、变量、冲突、停用回收及连接器 OAuth 登录主链路。
package turnhost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/infra/storage/atomicfile"
	"plume/internal/ui/tokens/theme"
)

func TestPluginMCPDiscoveryAndIndependentState(t *testing.T) {
	dataDir, pluginDir := t.TempDir(), t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	s := &state.App{RT: rt, DataDir: dataDir}
	InitExtensionsRuntime(s, nil, nil)
	t.Cleanup(func() { CloseExtensionsRuntime(s) })
	raw := []byte(`{"mcpServers":{"fixture":{"command":"/usr/bin/false","env":{"ACCESS":"${ACCESS}"}},"Manual":{"command":"/usr/bin/false"}}}`)
	if err := atomicfile.WritePrivate(filepath.Join(pluginDir, ".mcp.json"), raw); err != nil {
		t.Fatal(err)
	}
	enabled := true
	rt.Ext.PluginMCPDirs = func() []store.PluginDir {
		if !enabled {
			return nil
		}
		return []store.PluginDir{{Name: "com.example.fixture", Dir: pluginDir}}
	}
	cfg := store.ConfigFile{Servers: []store.ServerConfig{{ID: "manual", Name: "manual", Transport: store.TransportStdio, Command: "/usr/bin/false"}}}
	if err := writeUserMCPConfig(s, userMCPConfigPath(s), cfg); err != nil {
		t.Fatal(err)
	}
	_, _, servers := loadMCPConfigs(s)
	if len(servers) != 1 || servers[0].Name != "fixture" || servers[0].ManagedBy != mcp.ManagedByPlugin {
		t.Fatalf("自动加载及冲突规则错误 %+v", servers)
	}
	id := servers[0].ID
	if vars := buildServerVarViews(servers[0]); len(vars) != 1 || vars[0].Name != "ACCESS" {
		t.Fatalf("未暴露占位变量 %+v", vars)
	}
	if err := mutateMCPServerConfig(s, id, func(srv *mcp.ServerConfig) { srv.Enabled = false }); err != nil {
		t.Fatal(err)
	}
	val := "synthetic-value"
	if err := savePluginMCPVars(s, id, []mcp.VarDraft{{Name: "ACCESS", Value: &val}}); err != nil {
		t.Fatal(err)
	}
	_, _, servers = loadMCPConfigs(s)
	if len(servers) != 1 || servers[0].Enabled || servers[0].Env["ACCESS"] != val {
		t.Fatalf("独立状态未叠加 %+v", servers)
	}
	if got := store.ResolveServer(servers[0], nil).Env["ACCESS"]; got != val {
		t.Fatalf("变量未应用 %q", got)
	}
	if vars := buildServerVarViews(servers[0]); len(vars) != 1 || vars[0].Name != "ACCESS" {
		t.Fatalf("填参后变量入口消失 %+v", vars)
	}
	enabled = false
	SyncMCPServersForApp(s, false)
	user, _, servers := loadMCPConfigs(s)
	if len(servers) != 0 || len(user.Servers) != 1 || user.Servers[0].ID != "manual" {
		t.Fatalf("停用回收影响手动配置 %+v %+v", user.Servers, servers)
	}
	enabled = true
	_, _, servers = loadMCPConfigs(s)
	if len(servers) != 1 || servers[0].Enabled {
		t.Fatalf("重新启用丢失独立开关 %+v", servers)
	}
}

// TestExtensionsHubConnectorOAuthLoginTriggersAuthURL 验证扩展中心点击连接器 OAuth 按钮的完整闭环：
// 点击后必须由宿主 triggerMCPOAuthLogin 经 BeginOAuth 启动登录流、拉起外部授权页并在回调后完成令牌落盘与状态收尾，
// 防止 UI 层提前置位 OAuthInFlight 导致宿主防重入误判跳过。
func TestExtensionsHubConnectorOAuthLoginTriggersAuthURL(t *testing.T) {
	var baseURL string
	writeMCPJSONRPC := func(w http.ResponseWriter, r *http.Request, name string) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": "2025-06-18",
					"capabilities":    map[string]any{},
					"serverInfo":      map[string]any{"name": name, "version": "1.0.0"},
				},
			})
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"tools": []any{}},
			})
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-oauth-access-token" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource/mcp", scope="mcp:read"`, baseURL))
			http.Error(w, `{"error":"invalid_token"}`, http.StatusUnauthorized)
			return
		}
		writeMCPJSONRPC(w, r, "demo-oauth")
	})
	mux.HandleFunc("/plain-mcp", func(w http.ResponseWriter, r *http.Request) {
		writeMCPJSONRPC(w, r, "plain-local")
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"resource":              baseURL + "/mcp",
			"authorization_servers": []string{baseURL},
			"scopes_supported":      []string{"mcp:read"},
		})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                           baseURL,
			"authorization_endpoint":           baseURL + "/oauth/authorize",
			"token_endpoint":                   baseURL + "/oauth/token",
			"registration_endpoint":            baseURL + "/oauth/register",
			"code_challenge_methods_supported": []string{"S256"},
		})
	})
	mux.HandleFunc("/oauth/register", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			RedirectURIs []string `json:"redirect_uris"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id":     "test-client-1",
			"redirect_uris": body.RedirectURIs,
			"issuer":        baseURL,
		})
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if r.FormValue("grant_type") != "authorization_code" ||
			r.FormValue("code") != "test-auth-code" ||
			r.FormValue("client_id") != "test-client-1" ||
			r.FormValue("code_verifier") == "" {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "test-oauth-access-token",
			"token_type":   "Bearer",
			"expires_in":   3600,
			"scope":        "mcp:read",
		})
	})

	oauthSrv := httptest.NewServer(mux)
	defer oauthSrv.Close()
	baseURL = oauthSrv.URL

	dataDir := t.TempDir()
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir})
	rt.LifeCtx = lifeCtx
	uiTasks := make(chan func(), 64)
	rt.BindDispatch(func(fn func()) {
		uiTasks <- fn
	})

	s := &state.App{RT: rt, DataDir: dataDir}
	s.AgentRuntime.ExtensionsHub.ActiveTab = stateext.TabConnectors
	s.AgentRuntime.ExtensionsHub.EnsureInit()

	authURLCh := make(chan string, 2)
	th := &Host{
		WorkspaceOps: WorkspaceOps{
			OpenURL: func(rawURL, _ string, forceExternal bool) error {
				if !forceExternal {
					t.Errorf("OAuth 授权页必须以 forceExternal=true 打开系统浏览器，实际=%v", forceExternal)
				}
				authURLCh <- rawURL
				return nil
			},
		},
	}
	InitExtensionsRuntime(s, th, nil)
	t.Cleanup(func() {
		lifeCancel()
		done := make(chan struct{})
		go func() {
			rt.WaitTurns()
			close(done)
		}()
		for {
			select {
			case fn := <-uiTasks:
				fn()
			case <-done:
				CloseExtensionsRuntime(s)
				rt.Close(time.Second, nil, nil)
				return
			}
		}
	})

	srvCfg := store.ServerConfig{
		ID:        "srv-oauth-ui",
		Name:      "Demo OAuth MCP",
		Transport: mcp.TransportHTTP,
		URL:       baseURL + "/mcp",
		Enabled:   true,
	}
	plainCfg := store.ServerConfig{
		ID:        "srv-plain-http",
		Name:      "Plain Local MCP",
		Transport: mcp.TransportHTTP,
		URL:       baseURL + "/plain-mcp",
		Enabled:   true,
	}
	if err := writeUserMCPConfig(s, userMCPConfigPath(s), store.ConfigFile{Servers: []store.ServerConfig{srvCfg, plainCfg}}); err != nil {
		t.Fatalf("写入远程测试连接器失败: %v", err)
	}
	SyncMCPServersForApp(s, false)
	syncTicker := time.NewTicker(10 * time.Millisecond)
	syncDeadline := time.NewTimer(3 * time.Second)
	for {
		oauthSt := s.RT.Ext.ExtBundle.MCP.Status(srvCfg)
		plainSt := s.RT.Ext.ExtBundle.MCP.Status(plainCfg)
		if oauthSt.State == mcp.StateNeedsLogin && plainSt.State == mcp.StateConnected {
			break
		}
		select {
		case fn := <-uiTasks:
			fn()
		case <-syncTicker.C:
		case <-syncDeadline.C:
			syncTicker.Stop()
			t.Fatalf("等待初始 MCP 状态收敛超时：oauth=%+v plain=%+v", oauthSt, plainSt)
		}
	}
	syncTicker.Stop()
	syncDeadline.Stop()
	InvalidateExtensionsHubCache(s)

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		BuildExtensionsHubPage(s, th)
	}, 1024, 820)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	if err := tester.Click("OAuth 登录"); err != nil {
		t.Fatalf("点击连接器 OAuth 登录按钮失败: %v", err)
	}
	tester.Frame()

	if !s.AgentRuntime.ExtensionsHub.IsOAuthInFlight(srvCfg.ID) {
		t.Fatal("点击 OAuth 登录按钮后应进入 OAuthInFlight 状态")
	}
	if s.AgentRuntime.ExtensionsHub.OAuthCancels[srvCfg.ID] == nil {
		t.Fatal("点击 OAuth 登录按钮后必须经宿主 BeginOAuth 登记取消句柄，而非仅 UI 置位导致宿主跳过")
	}

	var openedAuthURL string
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for openedAuthURL == "" {
		select {
		case fn := <-uiTasks:
			fn()
			tester.Frame()
		case u := <-authURLCh:
			openedAuthURL = u
		case <-deadline.C:
			t.Fatalf("等待打开 OAuth 授权页超时：inflight=%v actionErr=%q",
				s.AgentRuntime.ExtensionsHub.IsOAuthInFlight(srvCfg.ID), s.AgentRuntime.ExtensionsHub.ActionError)
		}
	}

	parsedAuth, err := url.Parse(openedAuthURL)
	if err != nil {
		t.Fatalf("解析打开的授权页 URL 失败: %v (%q)", err, openedAuthURL)
	}
	q := parsedAuth.Query()
	if !strings.HasPrefix(openedAuthURL, baseURL+"/oauth/authorize?") ||
		q.Get("client_id") != "test-client-1" ||
		q.Get("code_challenge_method") != "S256" ||
		q.Get("state") == "" ||
		q.Get("redirect_uri") == "" {
		t.Fatalf("打开的 OAuth 授权页参数不完整: %q", openedAuthURL)
	}

	// 授权进行中重复点击宿主登录回调应静默防重入，不会二次打开浏览器。
	if err := triggerMCPOAuthLogin(s, th, s.RT.Ext.ExtBundle, srvCfg.ID, func() {}); err != nil {
		t.Fatalf("授权进行中重入不应报错: %v", err)
	}

	// 模拟系统浏览器完成授权并重定向回本地环回回调端口。
	cbURL, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		t.Fatalf("解析 redirect_uri 失败: %v", err)
	}
	cbQ := cbURL.Query()
	cbQ.Set("code", "test-auth-code")
	cbQ.Set("state", q.Get("state"))
	cbURL.RawQuery = cbQ.Encode()
	cbResp, err := http.Get(cbURL.String())
	if err != nil {
		t.Fatalf("模拟浏览器 OAuth 回调失败: %v", err)
	}
	_ = cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusOK {
		t.Fatalf("环回回调应返回 200，实际=%d", cbResp.StatusCode)
	}

	finishDeadline := time.NewTimer(3 * time.Second)
	defer finishDeadline.Stop()
	for s.AgentRuntime.ExtensionsHub.IsOAuthInFlight(srvCfg.ID) {
		select {
		case fn := <-uiTasks:
			fn()
			tester.Frame()
		case <-finishDeadline.C:
			t.Fatalf("等待 OAuth 登录收尾超时：actionErr=%q", s.AgentRuntime.ExtensionsHub.ActionError)
		}
	}

	if s.AgentRuntime.ExtensionsHub.ActionError != "" {
		t.Fatalf("OAuth 登录后不应产生错误横幅: %q", s.AgentRuntime.ExtensionsHub.ActionError)
	}
	foundToast := false
	for _, toast := range s.PendingToasts {
		if toast.Type == "success" && strings.Contains(toast.Title, "已完成 OAuth 授权") {
			foundToast = true
			break
		}
	}
	if !foundToast {
		t.Fatalf("OAuth 登录后应通过全局成功 Toast 提示，实际 PendingToasts=%+v", s.PendingToasts)
	}
	signedIn, err := s.RT.Ext.ExtBundle.MCP.SignedIn(srvCfg)
	if err != nil || !signedIn {
		t.Fatalf("OAuth 登录后凭据应已落盘并处于已登录状态：signedIn=%v err=%v", signedIn, err)
	}
	select {
	case extra := <-authURLCh:
		t.Fatalf("防重入失败，不应重复打开第二个授权页: %q", extra)
	default:
	}

	tester.Frame()
	if tester.HasText("已完成 OAuth 授权并重新连接：" + srvCfg.Name) {
		t.Fatalf("OAuth 成功提示应走全局浮层 Toast，不得作为常驻内联横幅残留在页面上，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("OAuth 登录"); ok {
		t.Fatalf("OAuth 服务已完成登录、免 OAuth 服务直连后，页面不得再残余「OAuth 登录」按钮，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("重新授权"); !ok {
		t.Fatalf("已完成 OAuth 登录后应显示「重新授权」按钮，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("退出登录"); !ok {
		t.Fatalf("已完成 OAuth 登录后应显示「退出登录」按钮，texts=%v", tester.Texts())
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取 Untracked=%v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("存在在反应体内写信号 OwnedWrites=%v", w)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在静态 Effect StaticEffects=%v", se)
	}
}
