package store_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"plume/internal/core/agent/runtime/mcp/store"
)

func assertStoreFilePrivateAndClean(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Fatalf("expected file mode 0600 for %s, got %04o", path, got)
		}
	}
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("unexpected temp file leftover %q in %s", entry.Name(), dir)
		}
	}
}

func TestAtomicStoreConsumersRoundTripModeAndCleanup(t *testing.T) {
	t.Run("WriteConfigFile", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "nested", "servers.json")
		enabled := false
		cfg := store.ConfigFile{
			Servers: []store.ServerConfig{
				{
					ID:        "srv-1",
					Name:      "docs",
					Transport: store.TransportHTTP,
					Enabled:   true,
					URL:       "https://docs.example.com/mcp",
					Extra:     map[string]json.RawMessage{"customSrvKey": json.RawMessage(`"keep-srv"`)},
				},
			},
			Plugins: map[string]store.PluginServerState{
				"plugin__demo__srv": {
					Enabled: &enabled,
					Env:     map[string]string{"REGION": "us"},
					Extra:   map[string]json.RawMessage{"pluginMeta": json.RawMessage(`7`)},
				},
			},
			Extra: map[string]json.RawMessage{
				"unknownTop": json.RawMessage(`{"flag":true}`),
			},
			PreservedServers: []json.RawMessage{
				json.RawMessage(`{"id":"future-1","name":"ws","transport":"websocket","url":"wss://example.com"}`),
			},
		}

		if err := store.WriteConfigFile(cfgPath, cfg); err != nil {
			t.Fatalf("WriteConfigFile failed: %v", err)
		}
		assertStoreFilePrivateAndClean(t, cfgPath)

		reloaded, err := store.ReadConfigFile(cfgPath)
		if err != nil {
			t.Fatalf("ReadConfigFile failed: %v", err)
		}
		if len(reloaded.Servers) != 1 || reloaded.Servers[0].Name != "docs" {
			t.Fatalf("unexpected reloaded servers: %+v", reloaded.Servers)
		}
		if string(reloaded.Servers[0].Extra["customSrvKey"]) != `"keep-srv"` {
			t.Fatalf("lost server unknown field: %+v", reloaded.Servers[0].Extra)
		}
		if reloaded.Plugins["plugin__demo__srv"].Enabled == nil || *reloaded.Plugins["plugin__demo__srv"].Enabled {
			t.Fatalf("lost plugin enabled state: %+v", reloaded.Plugins)
		}
		if string(reloaded.Plugins["plugin__demo__srv"].Extra["pluginMeta"]) != "7" {
			t.Fatalf("lost plugin unknown field: %+v", reloaded.Plugins["plugin__demo__srv"].Extra)
		}
		if string(reloaded.Extra["unknownTop"]) == "" || len(reloaded.PreservedServers) != 1 {
			t.Fatalf("lost top unknown field or preserved server: extra=%+v preserved=%d", reloaded.Extra, len(reloaded.PreservedServers))
		}
	})

	t.Run("WriteProjectServers", func(t *testing.T) {
		projectDir := t.TempDir()
		projFile := filepath.Join(projectDir, ".mcp.json")
		seed := `{
  "customTop": "preserve-project",
  "mcpServers": {
    "future-custom": {"type": "websocket", "url": "wss://future.example.com/mcp"}
  }
}`
		if err := os.WriteFile(projFile, []byte(seed), 0o600); err != nil {
			t.Fatal(err)
		}

		servers := []store.ServerConfig{
			{
				ID:        "project__local",
				Name:      "local",
				Transport: store.TransportStdio,
				Enabled:   true,
				Command:   "mcp-local",
				Args:      []string{"--stdio"},
			},
		}
		if err := store.WriteProjectServers(projectDir, servers); err != nil {
			t.Fatalf("WriteProjectServers failed: %v", err)
		}
		assertStoreFilePrivateAndClean(t, projFile)

		reloaded, extra, err := store.ReadProjectServers(projectDir)
		if err != nil {
			t.Fatalf("ReadProjectServers failed: %v", err)
		}
		if len(reloaded) != 1 || reloaded[0].Name != "local" {
			t.Fatalf("unexpected project servers: %+v", reloaded)
		}
		if string(extra["customTop"]) != `"preserve-project"` {
			t.Fatalf("lost project top unknown key: %+v", extra)
		}
		raw, err := os.ReadFile(projFile)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if _, ok := doc.MCPServers["future-custom"]; !ok {
			t.Fatalf("WriteProjectServers dropped unrecognized server entry: %s", string(raw))
		}
	})

	t.Run("DeferredSessions", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "state", "deferred.json")
		ds := store.NewDeferredSessions(file)
		if err := ds.Add("sess-a"); err != nil {
			t.Fatalf("Add sess-a: %v", err)
		}
		if err := ds.Add("sess-b"); err != nil {
			t.Fatalf("Add sess-b: %v", err)
		}
		if err := ds.Delete("sess-a"); err != nil {
			t.Fatalf("Delete sess-a: %v", err)
		}
		if err := ds.Add("sess-c"); err != nil {
			t.Fatalf("Add sess-c: %v", err)
		}
		assertStoreFilePrivateAndClean(t, file)

		reopened := store.NewDeferredSessions(file)
		if reopened.Has("sess-a") || !reopened.Has("sess-b") || !reopened.Has("sess-c") {
			t.Fatalf("unexpected reopened deferred set: a=%v b=%v c=%v",
				reopened.Has("sess-a"), reopened.Has("sess-b"), reopened.Has("sess-c"))
		}
	})
}
