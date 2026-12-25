// assistant_policy_test.go 验证 ToolDef.SessionScope 与 Manifest.AssistantPolicy 的严格解析、往返与非法值拦截。
package pluginapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseManifestToolSessionScopeAndAssistantPolicy(t *testing.T) {
	m := baseManifestForSlotTest(nil)
	m.Tools = []ToolDef{
		{
			Name:         "remote_run",
			Description:  "run remote command",
			Defer:        true,
			SessionScope: ToolSessionScopePluginOwned,
			InputSchema:  json.RawMessage(`{"type":"object"}`),
		},
	}
	m.AssistantPolicy = &AssistantPolicy{
		DenyBuiltinTools: []string{"bash", "powershell", "monitor", "bash_output"},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest valid assistantPolicy failed: %v", err)
	}
	if len(parsed.Tools) != 1 || parsed.Tools[0].SessionScope != ToolSessionScopePluginOwned || !parsed.Tools[0].Defer {
		t.Fatalf("unexpected tool sessionScope/defer: %+v", parsed.Tools)
	}
	if parsed.AssistantPolicy == nil || len(parsed.AssistantPolicy.DenyBuiltinTools) != 4 {
		t.Fatalf("unexpected assistantPolicy: %+v", parsed.AssistantPolicy)
	}

	for _, tc := range []struct {
		name string
		mut  func(*Manifest)
	}{
		{
			name: "invalid sessionScope",
			mut: func(m *Manifest) {
				m.Tools[0].SessionScope = "global_only"
			},
		},
		{
			name: "duplicate denyBuiltinTools",
			mut: func(m *Manifest) {
				m.AssistantPolicy = &AssistantPolicy{DenyBuiltinTools: []string{"bash", "bash"}}
			},
		},
		{
			name: "invalid tool name in denyBuiltinTools",
			mut: func(m *Manifest) {
				m.AssistantPolicy = &AssistantPolicy{DenyBuiltinTools: []string{"../bash"}}
			},
		},
		{
			name: "too many denyBuiltinTools",
			mut: func(m *Manifest) {
				items := make([]string, 33)
				for i := range items {
					items[i] = "tool_" + strings.Repeat("a", 1) + string(rune('a'+(i%26))) + string(rune('a'+(i/26)))
				}
				m.AssistantPolicy = &AssistantPolicy{DenyBuiltinTools: items}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cp := m
			cp.Tools = append([]ToolDef(nil), m.Tools...)
			tc.mut(&cp)
			b, err := json.Marshal(cp)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if _, err := ParseManifest(b); err == nil {
				t.Fatalf("expected ParseManifest error for %s", tc.name)
			}
		})
	}
}
