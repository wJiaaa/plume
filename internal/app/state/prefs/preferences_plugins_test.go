// preferences_plugins_test.go 验证内置插件启停/授权持久化读写回环与插件键清理。
package prefs

import (
	"encoding/json"
	"testing"
)

func TestPluginPrefsDefaultsAndRoundTrip(t *testing.T) {
	p := DefaultPreferences()

	if !p.PluginEnabled("plume.side-chat", true) {
		t.Fatal("unset plugin should inherit defaultEnabled=true")
	}
	if p.PluginEnabled("plume.worktree", false) {
		t.Fatal("unset plugin should inherit defaultEnabled=false")
	}

	p.SetPluginEnabled("plume.subagents", false)
	if p.PluginEnabled("plume.subagents", true) {
		t.Fatal("expected disabled after SetPluginEnabled(false)")
	}
	p.SetPluginEnabled("plume.subagents", true)
	if !p.PluginEnabled("plume.subagents", false) {
		t.Fatal("expected enabled after SetPluginEnabled(true)")
	}
	p.SetPluginEnabled("", false)
	if _, exists := p.Plugins[""]; exists {
		t.Fatal("SetPluginEnabled must ignore empty plugin id")
	}

	// JSON 落盘读写回环。
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal preferences failed: %v", err)
	}
	dir := t.TempDir()
	if err := WritePreferences(dir, raw); err != nil {
		t.Fatalf("WritePreferences failed: %v", err)
	}
	loaded, err := LoadPreferences(dir)
	if err != nil {
		t.Fatalf("LoadPreferences failed: %v", err)
	}
	if !loaded.PluginEnabled("plume.subagents", false) {
		t.Fatal("round-trip lost plugin enabled flag")
	}
}

func TestPluginExternalMCPGrantedRoundTrip(t *testing.T) {
	p := DefaultPreferences()
	if p.PluginExternalMCPGranted("com.plumeai.magpie") {
		t.Fatal("unset plugin must default ExternalMCPGranted to false")
	}
	p.SetPluginExternalMCPGranted("com.plumeai.magpie", true)
	if !p.PluginExternalMCPGranted("com.plumeai.magpie") {
		t.Fatal("expected ExternalMCPGranted=true after grant")
	}

	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal preferences failed: %v", err)
	}
	dir := t.TempDir()
	if err := WritePreferences(dir, raw); err != nil {
		t.Fatalf("WritePreferences failed: %v", err)
	}
	loaded, err := LoadPreferences(dir)
	if err != nil {
		t.Fatalf("LoadPreferences failed: %v", err)
	}
	if !loaded.PluginExternalMCPGranted("com.plumeai.magpie") {
		t.Fatal("round-trip lost ExternalMCPGranted=true")
	}

	loaded.SetPluginExternalMCPGranted("com.plumeai.magpie", false)
	if loaded.PluginExternalMCPGranted("com.plumeai.magpie") {
		t.Fatal("expected ExternalMCPGranted=false after revoke")
	}
}

func TestPluginSessionManageGrantedRoundTrip(t *testing.T) {
	p := DefaultPreferences()
	if p.PluginSessionManageGranted("com.example.chan-a") {
		t.Fatal("unset plugin must default SessionManageGranted to false")
	}
	p.SetPluginSessionManageGranted("com.example.chan-a", true)
	p.SetPluginSessionManageGranted("com.example.chan-b", true)
	if !p.PluginSessionManageGranted("com.example.chan-a") || !p.PluginSessionManageGranted("com.example.chan-b") {
		t.Fatal("expected both channel plugins granted independently")
	}

	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal preferences failed: %v", err)
	}
	dir := t.TempDir()
	if err := WritePreferences(dir, raw); err != nil {
		t.Fatalf("WritePreferences failed: %v", err)
	}
	loaded, err := LoadPreferences(dir)
	if err != nil {
		t.Fatalf("LoadPreferences failed: %v", err)
	}
	if !loaded.PluginSessionManageGranted("com.example.chan-a") || !loaded.PluginSessionManageGranted("com.example.chan-b") {
		t.Fatal("round-trip lost SessionManageGranted=true")
	}

	loaded.SetPluginSessionManageGranted("com.example.chan-a", false)
	if loaded.PluginSessionManageGranted("com.example.chan-a") || !loaded.PluginSessionManageGranted("com.example.chan-b") {
		t.Fatal("revoking chan-a must leave chan-b granted")
	}
}

func TestSessionGroupsPrefDefaultAndToggle(t *testing.T) {
	p := DefaultPreferences()
	if !p.IsSessionGroupsEnabled() {
		t.Fatal("SessionGroupsEnabled should default to true")
	}

	p.SetSessionGroupsEnabled(false)
	if p.IsSessionGroupsEnabled() {
		t.Fatal("SetSessionGroupsEnabled(false) should persist false")
	}

	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal preferences failed: %v", err)
	}
	dir := t.TempDir()
	if err := WritePreferences(dir, raw); err != nil {
		t.Fatalf("WritePreferences failed: %v", err)
	}
	loaded, err := LoadPreferences(dir)
	if err != nil {
		t.Fatalf("LoadPreferences failed: %v", err)
	}
	if loaded.IsSessionGroupsEnabled() {
		t.Fatal("round-trip lost SessionGroupsEnabled=false")
	}

	loaded.SetSessionGroupsEnabled(true)
	if !loaded.IsSessionGroupsEnabled() {
		t.Fatal("SetSessionGroupsEnabled(true) should persist true")
	}
}

func TestSplitViewPrefDefaultAndToggle(t *testing.T) {
	p := DefaultPreferences()
	if !p.IsSplitViewEnabled() {
		t.Fatal("SplitViewEnabled should default to true")
	}

	p.SetSplitViewEnabled(false)
	if p.IsSplitViewEnabled() {
		t.Fatal("SetSplitViewEnabled(false) should persist false")
	}
	p.SetSplitViewEnabled(true)
	if !p.IsSplitViewEnabled() {
		t.Fatal("SetSplitViewEnabled(true) should persist true")
	}
}

func TestNativeUIPrefDefaultAndToggle(t *testing.T) {
	p := DefaultPreferences()
	if !p.IsNativeUIEnabled() {
		t.Fatal("NativeUIEnabled should default to true")
	}

	p.SetNativeUIEnabled(false)
	if p.IsNativeUIEnabled() {
		t.Fatal("SetNativeUIEnabled(false) should persist false")
	}
	p.SetNativeUIEnabled(true)
	if !p.IsNativeUIEnabled() {
		t.Fatal("SetNativeUIEnabled(true) should persist true")
	}
}

func TestLoadPreferencesNormalizesPluginKeysAndEmptyEntries(t *testing.T) {
	t.Run("trims_padded_keys_and_drops_empty_entries", func(t *testing.T) {
		dir := t.TempDir()
		raw := `{
  "plugins": {
    "  plume.side-chat  ": {"enabled": false},
    "plume.keep": {"enabled": true},
    "  plume.keep  ": {"enabled": false},
    "plume.mcp-only": {"externalMcpGranted": true},
    "plume.empty": {},
    "   ": {"enabled": true}
  }
}`
		if err := WritePreferences(dir, []byte(raw)); err != nil {
			t.Fatal(err)
		}
		got, err := LoadPreferences(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got.PluginEnabled("plume.side-chat", true) {
			t.Fatalf("应归整带空白键名的 plume.side-chat: %+v", got.Plugins)
		}
		if !got.PluginEnabled("plume.keep", false) {
			t.Fatalf("规范键 plume.keep 应优先于带空白键: %+v", got.Plugins)
		}
		if !got.PluginExternalMCPGranted("plume.mcp-only") {
			t.Fatalf("应保留仅含 ExternalMCPGranted 的插件条目: %+v", got.Plugins)
		}
		for _, gone := range []string{"  plume.side-chat  ", "  plume.keep  ", "plume.empty", "   ", ""} {
			if _, exists := got.Plugins[gone]; exists {
				t.Fatalf("不应保留空白键或空条目 %q: %+v", gone, got.Plugins)
			}
		}
	})

	t.Run("sets_plugins_nil_when_all_entries_empty", func(t *testing.T) {
		dir := t.TempDir()
		raw := `{
  "plugins": {
    "plume.empty-a": {},
    "   ": {"enabled": false}
  }
}`
		if err := WritePreferences(dir, []byte(raw)); err != nil {
			t.Fatal(err)
		}
		got, err := LoadPreferences(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got.Plugins != nil {
			t.Fatalf("全部空条目清理后 Plugins 应置 nil: %+v", got.Plugins)
		}
	})
}

func TestPluginToolsPinnedRoundTripAndStoreSync(t *testing.T) {
	p := DefaultPreferences()
	if p.PluginToolsPinned("com.example.draw") {
		t.Fatal("unset plugin must default ToolsPinned to false")
	}
	p.SetPluginToolsPinned("com.example.draw", true)
	if !p.PluginToolsPinned("com.example.draw") {
		t.Fatal("expected ToolsPinned=true after pin")
	}
	p.SetPluginToolsPinned("", true)
	if _, exists := p.Plugins[""]; exists {
		t.Fatal("SetPluginToolsPinned must ignore empty plugin id")
	}

	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal preferences failed: %v", err)
	}
	dir := t.TempDir()
	if err := WritePreferences(dir, raw); err != nil {
		t.Fatalf("WritePreferences failed: %v", err)
	}
	loaded, err := LoadPreferences(dir)
	if err != nil {
		t.Fatalf("LoadPreferences failed: %v", err)
	}
	if !loaded.PluginToolsPinned("com.example.draw") {
		t.Fatal("round-trip lost ToolsPinned=true")
	}

	// 取消常驻后应清理空条目。
	loaded.SetPluginToolsPinned("com.example.draw", false)
	if loaded.PluginToolsPinned("com.example.draw") {
		t.Fatal("expected ToolsPinned=false after unpin")
	}
	if loaded.Plugins != nil {
		t.Fatalf("unpinning sole field should drop empty Plugins map, got=%+v", loaded.Plugins)
	}

	// Store 响应式包装：读写与取消应触发等值判定变更。
	st := NewStore(DefaultPreferences())
	st.SetPluginToolsPinned("com.example.draw", true)
	if !st.PluginToolsPinned("com.example.draw") || !st.Snapshot().PluginToolsPinned("com.example.draw") {
		t.Fatal("Store.SetPluginToolsPinned(true) did not persist to snapshot")
	}
	st.SetPluginToolsPinned("com.example.draw", false)
	if st.PluginToolsPinned("com.example.draw") || st.Snapshot().PluginToolsPinned("com.example.draw") {
		t.Fatal("Store.SetPluginToolsPinned(false) did not clear snapshot")
	}
}
