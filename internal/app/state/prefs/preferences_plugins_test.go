// preferences_plugins_test.go 验证内置插件启停/授权持久化读写回环、插件键清理与双会话分屏比例边界钳制。
package prefs

import (
	"encoding/json"
	"math"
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
	p.ChatSplitRatio = 0.65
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
	if loaded.ResolvedChatSplitRatio() != 0.65 {
		t.Fatalf("round-trip ChatSplitRatio = %v, want 0.65", loaded.ResolvedChatSplitRatio())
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

func TestResolvedChatSplitRatioClamping(t *testing.T) {
	cases := []struct {
		name string
		in   float32
		want float32
	}{
		{"zero", 0, 0.5},
		{"negative", -0.3, 0.5},
		{"nan", float32(math.NaN()), 0.5},
		{"pos_inf", float32(math.Inf(1)), 0.5},
		{"neg_inf", float32(math.Inf(-1)), 0.5},
		{"below_min", 0.05, 0.2},
		{"exact_min", 0.2, 0.2},
		{"middle", 0.42, 0.42},
		{"exact_max", 0.8, 0.8},
		{"above_max", 0.95, 0.8},
	}
	for _, tc := range cases {
		p := Preferences{ChatSplitRatio: tc.in}
		if got := p.ResolvedChatSplitRatio(); got != tc.want {
			t.Errorf("%s: ResolvedChatSplitRatio(%v) = %v, want %v", tc.name, tc.in, got, tc.want)
		}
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
