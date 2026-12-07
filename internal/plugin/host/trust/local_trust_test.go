package trust

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestLocalTrustStoreOpenMissingAndApprovePersistAtomic(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "nested", "trusted-local.json")

	store, err := OpenLocalTrustStore(storePath)
	if err != nil {
		t.Fatalf("OpenLocalTrustStore on missing file failed: %v", err)
	}
	if len(store.List()) != 0 {
		t.Fatalf("expected empty store, got %d records", len(store.List()))
	}
	if _, err := os.Stat(storePath); !os.IsNotExist(err) {
		t.Fatalf("expected store file not created until write, stat err=%v", err)
	}

	pluginDirB := filepath.Join(dir, "plugins", "vendor.beta")
	pluginDirA := filepath.Join(dir, "plugins", "vendor.alpha")
	recB := LocalTrustRecord{
		PluginID:       "vendor.beta",
		OriginDir:      pluginDirB + string(filepath.Separator),
		ManifestSHA256: strings.Repeat("b", 64),
		ArtifactSHA256: strings.Repeat("2", 64),
		UIAssetsDigest: strings.Repeat("d", 64),
		DevMode:        false,
		GrantedCaps:    []string{"workspace.read", "net.fetch"},
	}
	recA := LocalTrustRecord{
		PluginID:       "vendor.alpha",
		OriginDir:      pluginDirA,
		ManifestSHA256: strings.Repeat("a", 64),
		ArtifactSHA256: strings.Repeat("1", 64),
		DevMode:        true,
		GrantedCaps:    []string{"settings.read"},
		ApprovedAt:     "2026-01-01T00:00:00Z",
	}

	if err := store.Approve(recB); err != nil {
		t.Fatalf("Approve recB failed: %v", err)
	}
	if err := store.Approve(recA); err != nil {
		t.Fatalf("Approve recA failed: %v", err)
	}

	// 验证落盘权限（非 Windows 严格 0600）及无残留临时文件。
	info, err := os.Stat(storePath)
	if err != nil {
		t.Fatalf("stat persisted trust file failed: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected file mode 0600, got %#o", info.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Dir(storePath))
	if err != nil {
		t.Fatalf("readdir failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "trusted-local.json" {
		t.Fatalf("unexpected residual temp files in store dir: %+v", entries)
	}

	// 验证重新打开可完整还原且按 PluginID 排序。
	reopened, err := OpenLocalTrustStore(storePath)
	if err != nil {
		t.Fatalf("reopen store failed: %v", err)
	}
	list := reopened.List()
	if len(list) != 2 || list[0].PluginID != "vendor.alpha" || list[1].PluginID != "vendor.beta" {
		t.Fatalf("unexpected reopened list order/content: %+v", list)
	}
	if list[1].OriginDir != filepath.Clean(pluginDirB) {
		t.Fatalf("expected cleaned originDir %q, got %q", filepath.Clean(pluginDirB), list[1].OriginDir)
	}
	if list[1].ApprovedAt == "" {
		t.Fatal("expected ApprovedAt auto-populated when omitted")
	}

	// 验证 Lookup 与 List 返回深拷贝，外部改切片不影响内部状态。
	list[1].GrantedCaps[0] = "tampered"
	gotB, ok := reopened.Lookup("vendor.beta")
	if !ok || !slices.Equal(gotB.GrantedCaps, []string{"workspace.read", "net.fetch"}) {
		t.Fatalf("store internal state mutated through returned slice: %+v", gotB)
	}

	// 验证 Revoke 持久化删除与幂等性。
	if err := reopened.Revoke("vendor.beta"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if err := reopened.Revoke("vendor.beta"); err != nil {
		t.Fatalf("idempotent Revoke failed: %v", err)
	}
	reopened2, err := OpenLocalTrustStore(storePath)
	if err != nil {
		t.Fatalf("reopen after revoke failed: %v", err)
	}
	if _, ok := reopened2.Lookup("vendor.beta"); ok {
		t.Fatal("expected vendor.beta removed after revoke")
	}
	if len(reopened2.List()) != 1 {
		t.Fatalf("expected 1 record remaining, got %d", len(reopened2.List()))
	}
}

func TestLocalTrustStoreVerifyDigestChangedAndDevMode(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "trusted-local.json")
	store, err := OpenLocalTrustStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	pluginDir := filepath.Join(t.TempDir(), "vendor.local")
	otherDir := filepath.Join(t.TempDir(), "vendor.other")
	mSHA := strings.Repeat("1", 64)
	aSHA := strings.Repeat("2", 64)
	uSHA := strings.Repeat("3", 64)

	// 未记录应返 CodeUntrusted + local_approval_required。
	_, err = store.Verify("vendor.local", pluginDir, mSHA, aSHA, uSHA)
	assertPluginErr(t, err, pluginapi.CodeUntrusted, LocalTrustReasonRequired)

	// nil store 应安全返回 local_approval_required。
	var nilStore *LocalTrustStore
	_, err = nilStore.Verify("vendor.local", pluginDir, mSHA, aSHA, uSHA)
	assertPluginErr(t, err, pluginapi.CodeUntrusted, LocalTrustReasonRequired)

	// 批准非 DevMode 记录。
	if err := store.Approve(LocalTrustRecord{
		PluginID:       "vendor.local",
		OriginDir:      pluginDir,
		ManifestSHA256: mSHA,
		ArtifactSHA256: aSHA,
		UIAssetsDigest: uSHA,
		DevMode:        false,
	}); err != nil {
		t.Fatal(err)
	}

	// 完全匹配通过。
	got, err := store.Verify("vendor.local", pluginDir, mSHA, aSHA, uSHA)
	if err != nil || got.DevMode {
		t.Fatalf("expected verify pass (non-dev), got rec=%+v err=%v", got, err)
	}

	// ManifestSHA256 / ArtifactSHA256 / UIAssetsDigest 任一变更均返 local_digest_changed。
	_, err = store.Verify("vendor.local", pluginDir, strings.Repeat("9", 64), aSHA, uSHA)
	assertPluginErr(t, err, pluginapi.CodeUntrusted, LocalTrustReasonDigestChanged)
	_, err = store.Verify("vendor.local", pluginDir, mSHA, strings.Repeat("9", 64), uSHA)
	assertPluginErr(t, err, pluginapi.CodeUntrusted, LocalTrustReasonDigestChanged)
	_, err = store.Verify("vendor.local", pluginDir, mSHA, aSHA, strings.Repeat("9", 64))
	assertPluginErr(t, err, pluginapi.CodeUntrusted, LocalTrustReasonDigestChanged)

	// 目录变更即便 DevMode 也必须拒绝（防跨目录冒用授权）。
	if err := store.Approve(LocalTrustRecord{
		PluginID:       "vendor.local",
		OriginDir:      pluginDir,
		ManifestSHA256: mSHA,
		ArtifactSHA256: aSHA,
		UIAssetsDigest: uSHA,
		DevMode:        true,
	}); err != nil {
		t.Fatal(err)
	}
	_, err = store.Verify("vendor.local", otherDir, mSHA, aSHA, uSHA)
	assertPluginErr(t, err, pluginapi.CodeUntrusted, LocalTrustReasonRequired)

	// 同目录下 DevMode 允许摘要热重载变更。
	gotDev, err := store.Verify("vendor.local", pluginDir, strings.Repeat("f", 64), strings.Repeat("e", 64), "")
	if err != nil || !gotDev.DevMode {
		t.Fatalf("expected DevMode verify pass on digest change, got rec=%+v err=%v", gotDev, err)
	}
}

func TestLocalTrustStoreRejectsSymlinkAndCorruptFile(t *testing.T) {
	base := t.TempDir()
	corruptPath := filepath.Join(base, "corrupt.json")
	if err := os.WriteFile(corruptPath, []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenLocalTrustStore(corruptPath); err == nil {
		t.Fatal("expected error for corrupt trust file")
	}

	realFile := filepath.Join(base, "real.json")
	if err := os.WriteFile(realFile, []byte(`{"version":1,"records":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	linkFile := filepath.Join(base, "link.json")
	if err := os.Symlink(realFile, linkFile); err != nil {
		if runtime.GOOS == "windows" {
			return
		}
		t.Fatal(err)
	}
	_, err := OpenLocalTrustStore(linkFile)
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeUntrusted {
		t.Fatalf("expected CodeUntrusted for symlink trust file, got %v", err)
	}
}

func TestLocalTrustStoreConcurrentAccess(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "trusted-local.json")
	store, err := OpenLocalTrustStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := fmt.Sprintf("vendor.p%d", idx)
			dir := filepath.Join("/tmp", id)
			sha := strings.Repeat("a", 64)
			if err := store.Approve(LocalTrustRecord{
				PluginID:       id,
				OriginDir:      dir,
				ManifestSHA256: sha,
				ArtifactSHA256: sha,
			}); err != nil {
				t.Errorf("Approve(%s) failed: %v", id, err)
				return
			}
			if _, err := store.Verify(id, dir, sha, sha, ""); err != nil {
				t.Errorf("Verify(%s) failed: %v", id, err)
			}
			_ = store.List()
			_, _ = store.Lookup(id)
			if idx%2 == 0 {
				if err := store.Revoke(id); err != nil {
					t.Errorf("Revoke(%s) failed: %v", id, err)
				}
			}
		}(i)
	}
	wg.Wait()
}

func assertPluginErr(t *testing.T, err error, wantCode pluginapi.Code, wantMsg string) {
	t.Helper()
	var perr *pluginapi.Error
	if !errors.As(err, &perr) {
		t.Fatalf("expected *pluginapi.Error(%s, %q), got %v", wantCode, wantMsg, err)
	}
	if perr.Code != wantCode {
		t.Fatalf("expected error code %s, got %s (msg=%q)", wantCode, perr.Code, perr.Message)
	}
	if wantMsg != "" && perr.Message != wantMsg {
		t.Fatalf("expected error message %q, got %q", wantMsg, perr.Message)
	}
}
