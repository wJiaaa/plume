package store_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/infra/storage/vault"
)

func TestLooksSecretWordBoundaries(t *testing.T) {
	secrets := []string{
		"GITHUB_TOKEN", "API_KEY", "APIKEY", "PGPASSWORD", "Authorization",
		"DATABASE_URL", "POSTGRES_URI", "REDIS_CONNECTION_STRING", "MY_PAT", "COOKIE",
	}
	for _, name := range secrets {
		if !store.LooksSecret(name) {
			t.Fatalf("expected %q to look secret", name)
		}
	}
	nonSecrets := []string{"PATH", "API_BASE_URL", "LOG_LEVEL", "PORT", "HOME", "DATABASE_NAME"}
	for _, name := range nonSecrets {
		if store.LooksSecret(name) {
			t.Fatalf("expected %q NOT to look secret", name)
		}
	}
}

func TestPlaceholdersExpandAndOmitAllEmptyKeys(t *testing.T) {
	srv := store.ServerConfig{
		ID:        "s1",
		Name:      "demo",
		Transport: store.TransportStdio,
		Command:   "${BIN:-node}",
		Args:      []string{"server.js", "--mode=${MODE:-prod}", "--token=${REQ_TOKEN}"},
		Env: map[string]string{
			"REQ_TOKEN":     "${REQ_TOKEN}",
			"OPT_EMPTY":     "${OPT_MISSING:-}",
			"OPT_PREFIXED":  "Bearer ${OPT_MISSING:-}",
			"OPT_DEFAULTED": "${OPT_WITH_DEF:-fallback_val}",
			"MULTI_EMPTY":   "${A:-}-${B:-}",
			"PLAIN_KEY":     "plain-value",
		},
	}

	// 缺少 REQ_TOKEN 时应报缺失。
	missing := store.MissingFor(srv, map[string]string{})
	if len(missing) != 1 || missing[0] != "REQ_TOKEN" {
		t.Fatalf("expected missing [REQ_TOKEN], got %v", missing)
	}

	env := map[string]string{"REQ_TOKEN": "super-secret-value-1234"}
	if m := store.MissingFor(srv, env); len(m) != 0 {
		t.Fatalf("expected no missing vars, got %v", m)
	}

	resolved := store.ResolveServer(srv, env)
	if resolved.Command != "node" {
		t.Fatalf("command want node, got %q", resolved.Command)
	}
	if resolved.Args[1] != "--mode=prod" || resolved.Args[2] != "--token=super-secret-value-1234" {
		t.Fatalf("unexpected resolved args: %v", resolved.Args)
	}
	if resolved.Env["REQ_TOKEN"] != "super-secret-value-1234" {
		t.Fatalf("expected REQ_TOKEN expanded, got %q", resolved.Env["REQ_TOKEN"])
	}
	if resolved.Env["OPT_DEFAULTED"] != "fallback_val" {
		t.Fatalf("expected OPT_DEFAULTED fallback_val, got %q", resolved.Env["OPT_DEFAULTED"])
	}
	if resolved.Env["PLAIN_KEY"] != "plain-value" {
		t.Fatalf("expected PLAIN_KEY preserved, got %q", resolved.Env["PLAIN_KEY"])
	}
	// 所有占位符均展开为空的键必须省略（包括含固定前缀的 Bearer ${OPT_MISSING:-}）。
	for _, omitted := range []string{"OPT_EMPTY", "OPT_PREFIXED", "MULTI_EMPTY"} {
		if _, exists := resolved.Env[omitted]; exists {
			t.Fatalf("expected all-empty placeholder key %q to be omitted, got %q", omitted, resolved.Env[omitted])
		}
	}

	// 同样验证 HTTP 请求头全空省略并剥离 env。
	httpSrv := store.ServerConfig{
		ID:        "h1",
		Name:      "remote",
		Transport: store.TransportHTTP,
		URL:       "https://api.example.com/${VER:-v1}/mcp",
		Headers: map[string]string{
			"Authorization": "Bearer ${OPT_BEARER:-}",
			"X-Region":      "${REGION:-us}",
		},
		Env: map[string]string{"REGION": "eu"},
	}
	resHTTP := store.ResolveServer(httpSrv, nil)
	if resHTTP.URL != "https://api.example.com/v1/mcp" {
		t.Fatalf("unexpected resolved url: %q", resHTTP.URL)
	}
	if _, exists := resHTTP.Headers["Authorization"]; exists {
		t.Fatalf("expected empty optional Authorization header to be omitted")
	}
	if resHTTP.Headers["X-Region"] != "eu" {
		t.Fatalf("expected X-Region=eu, got %q", resHTTP.Headers["X-Region"])
	}
	if len(resHTTP.Env) != 0 {
		t.Fatalf("expected resolved http server env to be stripped, got %v", resHTTP.Env)
	}
}

func TestConfigPreservesPluginsAndUnknownFieldsWithVaultSeal(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "servers.json")
	rawInitial := `{
  "schemaVersion": 2,
  "customTopFlag": {"keep": true},
  "servers": [
    {
      "id": "u1",
      "name": "github",
      "transport": "stdio",
      "enabled": true,
      "command": "npx",
      "args": ["-y", "server-github"],
      "env": {
        "GITHUB_TOKEN": "ghp_plaintext_secret_token_999",
        "OPTIONAL_REF": "${OTHER_TOKEN}",
        "LOG_LEVEL": "info"
      },
      "futureServerFlag": "preserve-me"
    }
  ],
  "plugins": {
    "plugin__linear__linear": {
      "enabled": false,
      "env": {
        "LINEAR_API_KEY": "lin_secret_value_abc"
      },
      "futurePluginMeta": 42
    }
  }
}`
	if err := os.WriteFile(cfgPath, []byte(rawInitial), 0o600); err != nil {
		t.Fatal(err)
	}

	v := vault.New(dir)
	cfg, err := store.ReadConfigFile(cfgPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if len(cfg.Servers) != 1 || cfg.Servers[0].Name != "github" {
		t.Fatalf("unexpected servers: %+v", cfg.Servers)
	}
	if len(cfg.Plugins) != 1 || cfg.Plugins["plugin__linear__linear"].Enabled == nil || *cfg.Plugins["plugin__linear__linear"].Enabled {
		t.Fatalf("unexpected plugins section: %+v", cfg.Plugins)
	}

	sealedServers, err := store.SealServers(cfg.Servers, v)
	if err != nil {
		t.Fatalf("seal servers: %v", err)
	}
	sealedPlugins, err := store.SealPluginStates(cfg.Plugins, v)
	if err != nil {
		t.Fatalf("seal plugins: %v", err)
	}
	cfg.Servers = sealedServers
	cfg.Plugins = sealedPlugins

	if err := store.WriteConfigFile(cfgPath, cfg); err != nil {
		t.Fatalf("write config: %v", err)
	}

	diskRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	diskText := string(diskRaw)
	if strings.Contains(diskText, "ghp_plaintext_secret_token_999") || strings.Contains(diskText, "lin_secret_value_abc") {
		t.Fatalf("plaintext secret leaked to disk:\n%s", diskText)
	}
	if !strings.Contains(diskText, "plume-sealed:v1:") {
		t.Fatalf("expected sealed prefix in disk file:\n%s", diskText)
	}
	if !strings.Contains(diskText, "${OTHER_TOKEN}") {
		t.Fatalf("expected placeholder to stay unsealed in disk file")
	}

	// 验证顶层、服务级与 plugins 段的未知字段完整保留。
	var rawCheck map[string]any
	if err := json.Unmarshal(diskRaw, &rawCheck); err != nil {
		t.Fatal(err)
	}
	if rawCheck["schemaVersion"] != float64(2) || rawCheck["customTopFlag"] == nil {
		t.Fatalf("lost top-level unknown fields: %+v", rawCheck)
	}

	reloaded, err := store.ReadConfigFile(cfgPath)
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	openedServers, err := store.OpenServers(reloaded.Servers, v)
	if err != nil {
		t.Fatalf("open servers: %v", err)
	}
	openedPlugins, err := store.OpenPluginStates(reloaded.Plugins, v)
	if err != nil {
		t.Fatalf("open plugins: %v", err)
	}
	if openedServers[0].Env["GITHUB_TOKEN"] != "ghp_plaintext_secret_token_999" {
		t.Fatalf("decrypted GITHUB_TOKEN mismatch: %q", openedServers[0].Env["GITHUB_TOKEN"])
	}
	if openedServers[0].Env["LOG_LEVEL"] != "info" {
		t.Fatalf("LOG_LEVEL mismatch: %q", openedServers[0].Env["LOG_LEVEL"])
	}
	if string(openedServers[0].Extra["futureServerFlag"]) != `"preserve-me"` {
		t.Fatalf("lost server extra field: %+v", openedServers[0].Extra)
	}
	if openedPlugins["plugin__linear__linear"].Env["LINEAR_API_KEY"] != "lin_secret_value_abc" {
		t.Fatalf("decrypted plugin secret mismatch: %+v", openedPlugins)
	}
	if string(openedPlugins["plugin__linear__linear"].Extra["futurePluginMeta"]) != "42" {
		t.Fatalf("lost plugin extra field: %+v", openedPlugins["plugin__linear__linear"].Extra)
	}
}

func TestProjectConfigAndMagpieLibraryTakeover(t *testing.T) {
	projectDir := t.TempDir()
	projFile := filepath.Join(projectDir, ".mcp.json")
	if err := os.WriteFile(projFile, []byte(`{
  "unknownProjectKey": "keep",
  "mcpServers": {
    "proj-db": {
      "type": "stdio",
      "command": "db-mcp",
      "args": ["--ro"],
      "pinned": true
    }
  }
}`), 0o600); err != nil {
		t.Fatal(err)
	}

	projServers, extra, err := store.ReadProjectServers(projectDir)
	if err != nil {
		t.Fatalf("read project servers: %v", err)
	}
	if len(projServers) != 1 || projServers[0].Name != "proj-db" || !projServers[0].Pinned || projServers[0].Scope != store.ScopeProject {
		t.Fatalf("unexpected project servers: %+v", projServers)
	}
	if string(extra["unknownProjectKey"]) != `"keep"` {
		t.Fatalf("expected unknownProjectKey preserved, got %+v", extra)
	}

	// 写回项目配置不丢失未知字段。
	if err := store.WriteProjectServers(projectDir, projServers); err != nil {
		t.Fatalf("write project servers: %v", err)
	}
	reRaw, err := os.ReadFile(projFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reRaw), `"unknownProjectKey"`) {
		t.Fatalf("WriteProjectServers dropped unknown key:\n%s", string(reRaw))
	}

	// 强类型外部托管同步 + 重名让位项目配置 + 托管权限锁 + 撤回清空。
	reg := store.NewExternalRegistry()
	if err := reg.Sync("com.plumeai.external", "External Hub", []store.ServerConfig{
		{Name: "proj-db", Transport: store.TransportHTTP, URL: "https://conflict.invalid/mcp", Enabled: true},
		{Name: "ext-search", Transport: store.TransportHTTP, URL: "https://search.example.local/mcp", Enabled: true, TrustReadOnly: true},
	}); err != nil {
		t.Fatalf("sync external servers: %v", err)
	}
	var warns []string
	offered := store.OfferedServers(reg.Offers(), projServers, func(s string) { warns = append(warns, s) })
	if len(offered) != 1 || offered[0].Name != "ext-search" || !offered[0].TrustReadOnly {
		t.Fatalf("expected only non-conflicting ext-search, got %+v", offered)
	}
	if offered[0].ManagedBy != store.ManagedByExternal || offered[0].Plugin != "External Hub" {
		t.Fatalf("unexpected external managed metadata: %+v", offered[0])
	}
	if store.CanEditConfig(offered[0]) || store.CanToggleEnabled(offered[0]) || store.CanFillVars(offered[0]) {
		t.Fatalf("external managed server should lock edit/toggle/fill")
	}
	if len(warns) == 0 {
		t.Fatalf("expected conflict warning for duplicate name")
	}

	// 外部源损坏时插件跳过调用 Sync，既有快照完整保留；显式撤回或同步空列表则立即清空。
	preserved := store.OfferedServers(reg.Offers(), projServers, nil)
	if len(preserved) != 1 || preserved[0].Name != "ext-search" {
		t.Fatalf("expected previous external offer preserved, got %+v", preserved)
	}
	reg.Revoke("com.plumeai.external")
	if got := store.OfferedServers(reg.Offers(), projServers, nil); len(got) != 0 {
		t.Fatalf("expected empty external servers after Revoke, got %+v", got)
	}
}

func TestDeferredSessionsPersistenceAndCorruptFallback(t *testing.T) {
	file := filepath.Join(t.TempDir(), "deferred-sessions.json")
	d := store.NewDeferredSessions(file)
	if d.Has("s1") {
		t.Fatal("expected s1 not deferred initially")
	}
	if err := d.Add("s1"); err != nil {
		t.Fatal(err)
	}
	if err := d.Add("s2"); err != nil {
		t.Fatal(err)
	}
	if err := d.Delete("s2"); err != nil {
		t.Fatal(err)
	}
	reopened := store.NewDeferredSessions(file)
	if !reopened.Has("s1") || reopened.Has("s2") {
		t.Fatalf("unexpected reopened deferred state: s1=%v s2=%v", reopened.Has("s1"), reopened.Has("s2"))
	}

	badFile := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(badFile, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if store.NewDeferredSessions(badFile).Has("s1") {
		t.Fatal("corrupt deferred file should fall back to empty")
	}
}

// TestConfigFidelityManagedByUnknownTransportAndExtra 验证：
// 1. managedBy 与 plugin 经 servers.json 读写无损保真；
// 2. 无法识别的 transport 与未知结构在 servers/plugins/.mcp.json 中原样保留不丢弃；
// 3. parseDeclaredServer 提取并保留 Extra 未知字段；
// 4. ReadProjectServers 对 map 键排序确保确定性。
func TestConfigFidelityManagedByUnknownTransportAndExtra(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "servers.json")
	raw := `{
  "servers": [
    {
      "id": "ext-1",
      "name": "managed-srv",
      "transport": "http",
      "enabled": true,
      "url": "https://api.example.com/mcp",
      "managedBy": "external",
      "plugin": "Magpie"
    },
    {
      "id": "future-ws",
      "name": "ws-server",
      "transport": "websocket",
      "enabled": true,
      "wsUrl": "wss://future.example.com/mcp"
    },
    {"unknownShape": [1, 2, 3]}
  ],
  "plugins": {
    "plugin__a__b": {"enabled": true},
    "plugin__future": "opaque-v2-state"
  }
}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := store.ReadConfigFile(cfgPath)
	if err != nil {
		t.Fatalf("ReadConfigFile failed: %v", err)
	}
	if len(cfg.Servers) != 1 {
		t.Fatalf("expected 1 known server, got %d", len(cfg.Servers))
	}
	if cfg.Servers[0].ManagedBy != store.ManagedByExternal || cfg.Servers[0].Plugin != "Magpie" {
		t.Fatalf("managedBy/plugin lost on read: %+v", cfg.Servers[0])
	}

	if err := store.WriteConfigFile(cfgPath, cfg); err != nil {
		t.Fatalf("WriteConfigFile failed: %v", err)
	}
	written, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(written)
	for _, want := range []string{
		`"managedBy": "external"`,
		`"plugin": "Magpie"`,
		`"transport": "websocket"`,
		`"wsUrl": "wss://future.example.com/mcp"`,
		`"unknownShape"`,
		`"opaque-v2-state"`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("WriteConfigFile dropped %s:\n%s", want, text)
		}
	}

	// 验证 .mcp.json：排序确定性 + parseDeclaredServer 提取 Extra + 写回保留未知 type。
	projDir := t.TempDir()
	projFile := filepath.Join(projDir, ".mcp.json")
	if err := os.WriteFile(projFile, []byte(`{
  "mcpServers": {
    "zeta": {"type": "http", "url": "https://z.example.com/mcp", "customHint": "keep-z"},
    "alpha": {"type": "stdio", "command": "alpha-bin", "customMeta": {"v": 9}},
    "beta": {"type": "sse", "url": "https://b.example.com/sse"},
    "future-ws": {"type": "websocket", "url": "wss://ws.example.com/mcp"}
  }
}`), 0o600); err != nil {
		t.Fatal(err)
	}

	wantNames := []string{"alpha", "beta", "zeta"}
	for i := 0; i < 15; i++ {
		srvs, _, err := store.ReadProjectServers(projDir)
		if err != nil {
			t.Fatal(err)
		}
		gotNames := make([]string, len(srvs))
		for j, s := range srvs {
			gotNames[j] = s.Name
		}
		if !reflect.DeepEqual(gotNames, wantNames) {
			t.Fatalf("iter %d: ReadProjectServers order not deterministic: want %v got %v", i, wantNames, gotNames)
		}
		if string(srvs[0].Extra["customMeta"]) != `{"v":9}` {
			t.Fatalf("parseDeclaredServer lost Extra on alpha: %+v", srvs[0].Extra)
		}
		if string(srvs[2].Extra["customHint"]) != `"keep-z"` {
			t.Fatalf("parseDeclaredServer lost Extra on zeta: %+v", srvs[2].Extra)
		}
		if i == 0 {
			if err := store.WriteProjectServers(projDir, srvs); err != nil {
				t.Fatal(err)
			}
			diskRaw, err := os.ReadFile(projFile)
			if err != nil {
				t.Fatal(err)
			}
			var check map[string]map[string]json.RawMessage
			if err := json.Unmarshal(diskRaw, &check); err != nil {
				t.Fatal(err)
			}
			if _, ok := check["mcpServers"]["future-ws"]; !ok {
				t.Fatalf("WriteProjectServers dropped unknown transport entry future-ws:\n%s", string(diskRaw))
			}
			if !strings.Contains(string(diskRaw), `"keep-z"`) || !strings.Contains(string(diskRaw), `"customMeta"`) {
				t.Fatalf("WriteProjectServers dropped server Extra fields:\n%s", string(diskRaw))
			}
		}
	}
}

// TestSecretsVocabularyHeaderSecretsAndURLValidation 验证：
// 1. LooksSecret 识别 BEARER/PASSPHRASE/JWT/SIGNING/PRIVATE；
// 2. SecretValues 覆盖 HTTP/SSE Headers；
// 3. ValidateDraft 支持大小写不敏感 HTTP(S) URL 并拒绝 user:pass@。
func TestSecretsVocabularyHeaderSecretsAndURLValidation(t *testing.T) {
	for _, name := range []string{
		"BEARER_CRED", "SSH_PASSPHRASE", "MY_JWT", "WEBHOOK_SIGNING", "RSA_PRIVATE",
		"X-Signing-Value", "APP_BEARER", "USERJWT",
	} {
		if !store.LooksSecret(name) {
			t.Fatalf("expected LooksSecret(%q) == true", name)
		}
	}

	httpSrv := store.ServerConfig{
		ID:        "h-sec",
		Name:      "remote",
		Transport: store.TransportHTTP,
		URL:       "https://api.example.com/mcp",
		Headers: map[string]string{
			"Authorization": "Bearer hdr-secret-token-12345",
			"X-API-Key":     "hdr-api-key-67890",
			"X-Region":      "us-east-1",
		},
	}
	secs := store.SecretValues(httpSrv, nil)
	for _, want := range []string{"Bearer hdr-secret-token-12345", "hdr-secret-token-12345", "hdr-api-key-67890"} {
		if !slices.Contains(secs, want) {
			t.Fatalf("SecretValues missed HTTP header secret %q; got %v", want, secs)
		}
	}
	if slices.Contains(secs, "us-east-1") {
		t.Fatalf("SecretValues should not include non-secret header value")
	}

	// ValidateDraft: 接受大写 HTTPS://，拒绝 user:pass@ 与 user@。
	okDraft := store.ServerDraft{Name: "upper", Transport: store.TransportHTTP, URL: "HTTPS://api.example.com/mcp"}
	if code := store.ValidateDraft(okDraft); code != "" {
		t.Fatalf("expected uppercase HTTPS URL to pass ValidateDraft, got %q", code)
	}
	for _, badURL := range []string{
		"https://user:pass@api.example.com/mcp",
		"HTTP://admin@api.example.com/mcp",
		"https://${U}:${P}@api.example.com/mcp",
		"https://",
	} {
		badDraft := store.ServerDraft{Name: "bad", Transport: store.TransportHTTP, URL: badURL}
		if code := store.ValidateDraft(badDraft); code != "badUrl" {
			t.Fatalf("expected ValidateDraft to reject %q with badUrl, got %q", badURL, code)
		}
	}
}

func TestApplyDraftPreservesPluginAndManagedBy(t *testing.T) {
	prev := &store.ServerConfig{
		ID:        "conn-1",
		Name:      "GitHub",
		Transport: store.TransportHTTP,
		Enabled:   true,
		URL:       "https://api.example.com/mcp",
		ManagedBy: store.ManagedByExternal,
		Plugin:    "github-connector",
	}
	val := "secret-token"
	draft := store.ServerDraft{
		Name:      "GitHub",
		Transport: store.TransportHTTP,
		URL:       "https://api.example.com/mcp",
		Vars:      []store.VarDraft{{Name: "Authorization", Value: &val}},
	}
	out := store.ApplyDraft(draft, prev.ID, prev)
	if out.Plugin != "github-connector" || out.ManagedBy != store.ManagedByExternal {
		t.Fatalf("ApplyDraft 不得丢弃原有 Plugin/ManagedBy 字段：got plugin=%q managedBy=%q", out.Plugin, out.ManagedBy)
	}
}
