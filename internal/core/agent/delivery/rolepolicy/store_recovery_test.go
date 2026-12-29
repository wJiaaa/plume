// store_recovery_test.go 验证 schema v3 严格解码（拒绝旧 v2 与未知字段）、损坏文件 .corrupt-*.bak 备份恢复、
// 不可读路径退化纯内存不覆写，以及损坏/nil Store 下受限与归属会话 fail-closed 同时普通顶层用户会话存活语义。
package rolepolicy

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func assertDegradedStoreSessionIsolation(t *testing.T, st *Store) {
	t.Helper()
	readTool := ToolDescriptor{Name: "read", Builtin: true, ReadOnly: true}
	writeTool := ToolDescriptor{Name: "write", Builtin: true, ReadOnly: false}
	ownedTool := ToolDescriptor{Name: "com.acme.ops/remote_run", PluginID: "com.acme.ops", SessionScope: ToolScopePluginOwned}

	topLevel := SessionContext{SessionID: "sess-main", Owner: "", OwnerKnown: true, Restricted: false}
	restricted := SessionContext{SessionID: "sess-restricted", Owner: "", OwnerKnown: true, Restricted: true}
	owned := SessionContext{SessionID: "sess-owned", Owner: "com.acme.ops", OwnerKnown: true, Restricted: false}
	unknownOwner := SessionContext{SessionID: "sess-unknown", Owner: "", OwnerKnown: false, Restricted: false}
	zeroCtx := SessionContext{}

	// 普通顶层用户会话必须保持存活，同时 plugin_owned 专属工具仍严格隔离。
	if !st.AllowsTool(topLevel.SessionID, readTool, topLevel) || !st.AllowsTool(topLevel.SessionID, writeTool, topLevel) {
		t.Fatal("normal top-level user session must remain allowed on degraded/nil store")
	}
	if st.AllowsTool(topLevel.SessionID, ownedTool, topLevel) {
		t.Fatal("plugin_owned tool must remain isolated from normal top-level session")
	}
	if st.IsSessionReadOnly(topLevel.SessionID, topLevel) {
		t.Fatal("normal top-level user session must not be forced read-only on degraded/nil store")
	}

	// 受限会话、归属模块会话与未知归属会话一律 fail-closed。
	for _, tc := range []struct {
		name string
		sess SessionContext
		tool ToolDescriptor
	}{
		{"restricted", restricted, readTool},
		{"owned_builtin", owned, readTool},
		{"owned_plugin_tool", owned, ownedTool},
		{"unknown_owner", unknownOwner, readTool},
		{"zero_context", zeroCtx, readTool},
	} {
		if st.AllowsTool(tc.sess.SessionID, tc.tool, tc.sess) {
			t.Fatalf("%s session must fail-closed on AllowsTool", tc.name)
		}
		if !st.IsSessionReadOnly(tc.sess.SessionID, tc.sess) {
			t.Fatalf("%s session must fail-closed on IsSessionReadOnly", tc.name)
		}
	}
}

func TestStoreRejectsLegacySchemaAndUnknownFields(t *testing.T) {
	legacyV2Payload := `{
  "version": 2,
  "policies": {
    "sess-sub": {
      "role": "reviewer",
      "pluginId": "plume.subagents",
      "readOnly": true,
      "toolAllowlist": ["read", "grep"],
      "toolDenylist": ["bash"],
      "systemPromptAppend": "Audit only."
    }
  }
}`
	v3WithLegacyFields := `{
  "version": 3,
  "policies": {
    "sess-sub": {
      "role": "reviewer",
      "pluginId": "plume.subagents",
      "toolAllowlist": ["read"],
      "toolDenylist": ["bash"],
      "systemPromptAppend": "Audit only."
    }
  }
}`

	cases := []struct {
		name string
		body string
	}{
		{"legacy_v2_full", legacyV2Payload},
		{"legacy_v2_empty", `{"version":2,"policies":{}}`},
		{"v3_legacy_fields", v3WithLegacyFields},
		{"v3_unknown_top_field", `{"version":3,"policies":{},"unexpected":true}`},
		{"v3_missing_policies", `{"version":3}`},
		{"v3_null_policy_entry", `{"version":3,"policies":{"sess-1":null}}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "role-policies.json")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}

			st, err := OpenStore(path)
			if !errors.Is(err, ErrCorruptStore) {
				t.Fatalf("OpenStore(%s) err = %v, want ErrCorruptStore", tc.name, err)
			}
			if st == nil || !st.IsCorrupt() || st.IsDiskDisabled() {
				t.Fatalf("OpenStore(%s) returned unexpected state: store=%v corrupt=%v diskDisabled=%v", tc.name, st != nil, st.IsCorrupt(), st.IsDiskDisabled())
			}
			if st.Has("sess-sub") {
				t.Fatalf("OpenStore(%s) must not load incompatible legacy policy into memory", tc.name)
			}

			backups, gErr := filepath.Glob(path + ".corrupt-*.bak")
			if gErr != nil || len(backups) != 1 {
				t.Fatalf("expected 1 corrupt backup file, got %v (err=%v)", backups, gErr)
			}
			backupRaw, rErr := os.ReadFile(backups[0])
			if rErr != nil || string(backupRaw) != tc.body {
				t.Fatalf("backup payload mismatch: got=%q err=%v", string(backupRaw), rErr)
			}
			if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("original corrupt file should be moved to backup, stat err = %v", statErr)
			}

			assertDegradedStoreSessionIsolation(t, st)
		})
	}
}

func TestCorruptStoreBackupFailClosedAndRecovery(t *testing.T) {
	corruptPayloads := []struct {
		name string
		body string
	}{
		{"malformed_json", "{not valid json"},
		{"empty_file", "   \n"},
		{"array_root", "[]"},
		{"wrong_version", `{"version":99,"policies":{}}`},
		{"missing_version", `{"policies":{}}`},
		{"trailing_garbage", `{"version":3,"policies":{}} trailing`},
		{"trailing_object", `{"version":3,"policies":{}} {}`},
	}

	for _, tc := range corruptPayloads {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "role-policies.json")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			st, err := OpenStore(path)
			if !errors.Is(err, ErrCorruptStore) {
				t.Fatalf("OpenStore(%s) err = %v, want ErrCorruptStore", tc.name, err)
			}
			if st == nil || !st.IsCorrupt() || st.IsDiskDisabled() {
				t.Fatalf("unexpected degraded store state for %s", tc.name)
			}
			backups, _ := filepath.Glob(path + ".corrupt-*.bak")
			if len(backups) != 1 {
				t.Fatalf("expected 1 .corrupt-*.bak backup for %s, got %v", tc.name, backups)
			}
			rawBak, rErr := os.ReadFile(backups[0])
			if rErr != nil || string(rawBak) != tc.body {
				t.Fatalf("backup content mismatch for %s: got=%q err=%v", tc.name, string(rawBak), rErr)
			}
			assertDegradedStoreSessionIsolation(t, st)
		})
	}

	// 完整备份与写盘恢复链路：损坏原文件另存 .corrupt-*.bak，未恢复的受限/归属会话 fail-closed，
	// 随后新 Apply 正常落盘恢复并在重启 OpenStore 后完整可读。
	path := filepath.Join(t.TempDir(), "collab", "role-policies.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	s1, err := OpenStore(path)
	if !errors.Is(err, ErrCorruptStore) || s1 == nil {
		t.Fatalf("OpenStore corrupt: st=%v err=%v", s1 != nil, err)
	}
	if backups, _ := filepath.Glob(path + ".corrupt-*.bak"); len(backups) != 1 {
		t.Fatalf("expected 1 corrupt backup, got %v", backups)
	}
	assertDegradedStoreSessionIsolation(t, s1)

	restrictedSess := SessionContext{SessionID: "sess-restricted", OwnerKnown: true, Restricted: true}
	otherOwnedSess := SessionContext{SessionID: "sess-old-owned", Owner: "com.acme.ops", OwnerKnown: true}
	readTool := ToolDescriptor{Name: "read", Builtin: true, ReadOnly: true}
	writeTool := ToolDescriptor{Name: "write", Builtin: true, ReadOnly: false}

	if err := s1.Apply(restrictedSess.SessionID, RoleSpec{ID: "auditor", ReadOnly: true}); err != nil {
		t.Fatalf("Apply after corrupt backup should recover disk writes: %v", err)
	}
	if !s1.AllowsTool(restrictedSess.SessionID, readTool, restrictedSess) ||
		s1.AllowsTool(restrictedSess.SessionID, writeTool, restrictedSess) ||
		!s1.IsSessionReadOnly(restrictedSess.SessionID, restrictedSess) {
		t.Fatal("freshly applied read-only policy must take effect after corrupt recovery")
	}
	// 其他尚未重新写入策略的历史归属会话仍必须维持 fail-closed。
	if s1.AllowsTool(otherOwnedSess.SessionID, readTool, otherOwnedSess) ||
		!s1.IsSessionReadOnly(otherOwnedSess.SessionID, otherOwnedSess) {
		t.Fatal("unrecovered historical owned session must stay fail-closed")
	}

	s2, err := OpenStore(path)
	if err != nil {
		t.Fatalf("reopen recovered store: %v", err)
	}
	if s2.IsCorrupt() || s2.IsDiskDisabled() {
		t.Fatal("reopened recovered store must be healthy and writable")
	}
	pol, ok := s2.Lookup(restrictedSess.SessionID)
	if !ok || !pol.ReadOnly || pol.ID != "auditor" {
		t.Fatalf("recovered policy mismatch: ok=%v pol=%+v", ok, pol)
	}

	// 运行期磁盘文件被外部破坏后 Reload：清空内存、备份现场、受限会话 fail-closed 且可继续 Apply 恢复。
	corruptRaw := `{"version":3,"policies":{"sess-restricted": BROKEN`
	if err := os.WriteFile(path, []byte(corruptRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s2.Reload(); !errors.Is(err, ErrCorruptStore) {
		t.Fatalf("Reload on corrupt file err = %v, want ErrCorruptStore", err)
	}
	if !s2.IsCorrupt() || s2.Has(restrictedSess.SessionID) || s2.Binding(restrictedSess.SessionID) != nil {
		t.Fatal("Reload on corrupt file must clear memory and enter history-lost state")
	}
	if backups, _ := filepath.Glob(path + ".corrupt-*.bak"); len(backups) != 2 {
		t.Fatalf("expected second corrupt backup after live Reload, got %v", backups)
	}
	assertDegradedStoreSessionIsolation(t, s2)
	if err := s2.Apply("sess-new", RoleSpec{ID: "worker"}); err != nil {
		t.Fatalf("Apply after live Reload backup: %v", err)
	}
	if !s2.Has("sess-new") {
		t.Fatal("fresh policy after live Reload backup must be stored")
	}
}

func TestUnreadableStoreDegradesToMemoryWithoutOverwrite(t *testing.T) {
	dirPath := filepath.Join(t.TempDir(), "as-dir")
	if err := os.MkdirAll(dirPath, 0o700); err != nil {
		t.Fatal(err)
	}

	st, err := OpenStore(dirPath)
	if err == nil || errors.Is(err, ErrCorruptStore) {
		t.Fatalf("directory path should fail with IO error (not ErrCorruptStore), got %v", err)
	}
	if st == nil || !st.IsCorrupt() || !st.IsDiskDisabled() {
		t.Fatalf("unreadable directory must return memory-degraded store: st=%v corrupt=%v diskDisabled=%v", st != nil, st.IsCorrupt(), st.IsDiskDisabled())
	}
	if backups, _ := filepath.Glob(dirPath + ".corrupt-*.bak"); len(backups) != 0 {
		t.Fatalf("directory IO error must not create corrupt backup, got %v", backups)
	}
	assertDegradedStoreSessionIsolation(t, st)

	// 退化为纯内存后仍可写入与删除新策略，且绝不改动不可读目录。
	if err := st.Apply("sess-a", RoleSpec{ID: "worker", ReadOnly: true}); err != nil {
		t.Fatalf("memory-degraded Apply: %v", err)
	}
	if !st.Has("sess-a") {
		t.Fatal("memory-degraded Apply must remain effective in memory")
	}
	if err := st.Delete("sess-a"); err != nil {
		t.Fatalf("memory-degraded Delete: %v", err)
	}
	if st.Has("sess-a") {
		t.Fatal("memory-degraded Delete must remove in-memory entry")
	}
	if info, statErr := os.Stat(dirPath); statErr != nil || !info.IsDir() {
		t.Fatalf("unreadable directory must remain untouched: err=%v isDir=%v", statErr, info != nil && info.IsDir())
	}

	// 符号链接指向损坏文件时不得改名或覆写原符号链接，退化纯内存并保持 fail-closed。
	symDir := t.TempDir()
	target := filepath.Join(symDir, "target.json")
	if err := os.WriteFile(target, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(symDir, "role-policies.json")
	if err := os.Symlink(target, linkPath); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	symStore, symErr := OpenStore(linkPath)
	if !errors.Is(symErr, ErrCorruptStore) || symStore == nil || !symStore.IsDiskDisabled() {
		t.Fatalf("corrupt symlink should degrade to memory-only with ErrCorruptStore: st=%v err=%v", symStore != nil, symErr)
	}
	if err := symStore.Apply("sess-sym", RoleSpec{ID: "worker"}); err != nil {
		t.Fatalf("memory-degraded Apply on symlink store: %v", err)
	}
	if info, lErr := os.Lstat(linkPath); lErr != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink path must never be replaced: err=%v mode=%v", lErr, info)
	}
}

func TestNilStoreProtectsRestrictedAndPreservesTopLevel(t *testing.T) {
	var nilStore *Store
	if !nilStore.IsCorrupt() || !nilStore.IsDiskDisabled() {
		t.Fatal("nil Store must report corrupt and disk-disabled")
	}
	assertDegradedStoreSessionIsolation(t, nilStore)
	if err := nilStore.Apply("sess-1", RoleSpec{ID: "worker"}); !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("nil Store Apply err = %v, want ErrStoreUnavailable", err)
	}
	if _, err := nilStore.ApplyTightened("sess-1", "com.acme", RoleSpec{ID: "worker"}); !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("nil Store ApplyTightened err = %v, want ErrStoreUnavailable", err)
	}
	if err := nilStore.Delete("sess-1"); !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("nil Store Delete err = %v, want ErrStoreUnavailable", err)
	}
	if _, err := nilStore.Prune(func(string) bool { return false }); !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("nil Store Prune err = %v, want ErrStoreUnavailable", err)
	}
	if err := nilStore.Reload(); !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("nil Store Reload err = %v, want ErrStoreUnavailable", err)
	}
}
