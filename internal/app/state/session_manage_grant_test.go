// session_manage_grant_test.go 验证 RuntimeConfig 与 App 对按插件独立持久化的 session.manage 授权快照读取。
package state

import (
	"testing"

	"plume/internal/app/state/prefs"
)

func TestPluginSessionManageGrantedSnapshot(t *testing.T) {
	store := prefs.NewStore(prefs.DefaultPreferences())
	store.SetPluginSessionManageGranted("com.example.chan-a", true)
	store.SetPluginSessionManageGranted("com.example.chan-b", true)

	cfg := BuildRuntimeConfig(store.Snapshot())
	if !cfg.IsPluginSessionManageGranted("com.example.chan-a") || !cfg.IsPluginSessionManageGranted("com.example.chan-b") {
		t.Fatal("RuntimeConfig 应同时保留多个插件独立的 session.manage 授权")
	}
	if cfg.IsPluginSessionManageGranted("com.example.ungranted") {
		t.Fatal("未授权插件应返回 false")
	}

	store.SetPluginSessionManageGranted("com.example.chan-a", false)
	cfgAfter := BuildRuntimeConfig(store.Snapshot())
	if cfgAfter.IsPluginSessionManageGranted("com.example.chan-a") || !cfgAfter.IsPluginSessionManageGranted("com.example.chan-b") {
		t.Fatal("撤回 chan-a 后不应影响 chan-b 的快照授权")
	}
}
