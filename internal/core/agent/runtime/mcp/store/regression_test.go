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
)

// TestConfigFidelityManagedByUnknownTransportAndExtra 回归测试 P1 #14：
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

// TestSecretsVocabularyHeaderSecretsAndURLValidation 回归测试 P1 #14：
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
