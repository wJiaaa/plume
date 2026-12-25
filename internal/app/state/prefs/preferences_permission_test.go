// preferences_permission_test.go 验证全局偏好权限档位三档归一化、历史 full 降落 auto 与移除 AlwaysAllow 死镜像。
package prefs

import (
	"encoding/json"
	"testing"

	"plume/internal/core/workspace/approval"
)

func TestPreferencesPermissionModeNormalizationAndSingleTrackJSON(t *testing.T) {
	cases := []struct {
		raw  string
		want approval.PermissionMode
	}{
		{"", approval.PermissionAuto},
		{"ask", approval.PermissionAsk},
		{"auto", approval.PermissionAuto},
		{"bypass", approval.PermissionBypass},
		{"full", approval.PermissionAuto},
		{"unknown", approval.PermissionAuto},
	}
	for _, tc := range cases {
		p := Preferences{PermissionMode: tc.raw}
		if got := p.ResolvedPermissionMode(); got != tc.want {
			t.Fatalf("ResolvedPermissionMode(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	// 磁盘存在历史 permissionMode="full" 与 alwaysAllow 时：加载归一化为 auto，且重新序列化不输出 alwaysAllow 镜像键。
	dir := t.TempDir()
	legacy := []byte(`{"permissionMode":"full","alwaysAllow":[{"subject":"write:/tmp"}]}`)
	if err := WritePreferences(dir, legacy); err != nil {
		t.Fatalf("WritePreferences failed: %v", err)
	}
	loaded, err := LoadPreferences(dir)
	if err != nil {
		t.Fatalf("LoadPreferences failed: %v", err)
	}
	if loaded.PermissionMode != string(approval.PermissionAuto) || loaded.ResolvedPermissionMode() != approval.PermissionAuto {
		t.Fatalf("历史 full 应在加载边界归一化为 auto：raw=%q resolved=%q", loaded.PermissionMode, loaded.ResolvedPermissionMode())
	}
	reencoded, err := json.Marshal(loaded)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(reencoded, &obj); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if _, exists := obj["alwaysAllow"]; exists {
		t.Fatalf("序列化偏好不得再包含已移除的 alwaysAllow 死镜像：%s", string(reencoded))
	}
}
