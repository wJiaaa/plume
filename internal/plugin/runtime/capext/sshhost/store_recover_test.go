// store_recover_test.go 验证主机库挪旁备份的合并找回：v0.3.11 前后两把主密钥写下的主机都回来，并过的备份不再参与，读不出的备份不被跳过。
package sshhost

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"plume/internal/infra/storage/vault"
)

// sealLibraryWith 用指定主密钥加密一份主机库，模拟 v0.3.11 用钥匙串主密钥写下的 ssh-hosts.vault。
func sealLibraryWith(t *testing.T, master []byte, payload hostDBPayload) []byte {
	t.Helper()
	keyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(keyDir, "vault.key"), master, 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := vault.New(keyDir).PluginSecrets(PluginID).Seal(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	return []byte(sealed + "\n")
}

func hostNames(st *Store) []string {
	var names []string
	for _, h := range st.ListPublic("", "") {
		names = append(names, h.Name)
	}
	slices.Sort(names)
	return names
}

func fileExists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

// v0311Disk 摆出 v0.3.10 → v0.3.11 升级用户的盘面：v0.3.10 的库（old-a 及其指纹）被挪旁成 .bad-100；
// v0.3.11 里用户重建了 old-a（新 ID、同端点）并新加了 new-k，用钥匙串主密钥写进新库。返回钥匙串主密钥。
func v0311Disk(t *testing.T, dir string, clock func() time.Time) []byte {
	t.Helper()
	st, err := openStoreWithClock(dir, clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(HostInput{Name: "old-a", Address: "198.51.100.1", Port: 22, User: "ops", Password: "pw-old"}); err != nil {
		t.Fatal(err)
	}
	if err := st.TrustHostKey("198.51.100.1:22", "ssh-ed25519", "SHA256:old"); err != nil {
		t.Fatal(err)
	}
	library := filepath.Join(dir, hostsVaultFilename)
	if err := os.Rename(library, library+".bad-100"); err != nil {
		t.Fatal(err)
	}
	legacy := make([]byte, vault.KeyBytes)
	if _, err := rand.Read(legacy); err != nil {
		t.Fatal(err)
	}
	sealed := sealLibraryWith(t, legacy, hostDBPayload{
		Version: 1,
		Hosts: []Host{
			{ID: "host-readded", Name: "old-a-again", Address: "198.51.100.1", Port: 22, User: "ops"},
			{ID: "host-new", Name: "new-k", Address: "198.51.100.9", Port: 22, User: "ops"},
		},
		KnownHosts: map[string]KnownHost{"198.51.100.9:22": {Addr: "198.51.100.9:22", KeyType: "ssh-ed25519", Fingerprint: "SHA256:new"}},
	})
	if err := os.WriteFile(library, sealed, 0o600); err != nil {
		t.Fatal(err)
	}
	return legacy
}

// 升级用户允许读钥匙串：v0.3.11 的库用旧主密钥解开，v0.3.10 被挪旁的主机并回来（同端点不重复），合并结果改用 vault.key 落盘，
// 并过的备份改名 .merged-，用户之后删掉的主机不会被并回来。
func TestStoreRecoversHostsFromBothV0310AndV0311Keys(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	legacy := v0311Disk(t, dir, clock)
	calls := 0
	vault.SetLegacyKeySources(vault.LegacyKeySource{Name: "keychain", Read: func(account string) []byte {
		calls++
		if account != vault.LegacyAccount(dir) {
			return nil
		}
		return []byte(hex.EncodeToString(legacy))
	}})
	t.Cleanup(func() { vault.SetLegacyKeySources() })

	st, err := openStoreWithClock(dir, clock)
	if err != nil {
		t.Fatal(err)
	}
	if got := hostNames(st); !slices.Equal(got, []string{"new-k", "old-a-again"}) || st.RecoveredNotice() != "" {
		t.Fatalf("两把主密钥写下的主机都应回来且同端点不重复、不提示挪旁，got=%v notice=%q", got, st.RecoveredNotice())
	}
	for _, addr := range []string{"198.51.100.1:22", "198.51.100.9:22"} {
		if _, ok := st.KnownHost(addr); !ok {
			t.Fatalf("两边的指纹都应保留，缺 %s", addr)
		}
	}
	if fileExists(dir, hostsVaultFilename+".bad-100") || !fileExists(dir, hostsVaultFilename+".merged-100") {
		t.Fatal("并过的备份应改名 .merged-100")
	}
	if calls != 1 {
		t.Fatalf("钥匙串只应问一次，实际 %d 次", calls)
	}

	// 重启时不再有任何旧主密钥来源：合并结果已改用 vault.key 落盘，照常打开且不挪旁。
	vault.SetLegacyKeySources()
	again, err := openStoreWithClock(dir, clock)
	if err != nil || !slices.Equal(hostNames(again), []string{"new-k", "old-a-again"}) || again.RecoveredNotice() != "" {
		t.Fatalf("合并结果应已用 vault.key 重写，err=%v got=%v", err, hostNames(again))
	}
	for _, h := range again.ListPublic("", "") {
		if h.Name == "old-a-again" {
			if err := again.Delete(h.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	third, err := openStoreWithClock(dir, clock)
	if err != nil || !slices.Equal(hostNames(third), []string{"new-k"}) {
		t.Fatalf("用户删掉的主机不应从并过的备份里回来，err=%v got=%v", err, hostNames(third))
	}
}

// 用户拒绝读钥匙串：v0.3.11 的库解不开，照旧挪旁并提示；v0.3.10 被挪旁的主机仍然并回来。
func TestStoreKeepsNoticeWhenV0311LibraryStaysLocked(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	v0311Disk(t, dir, clock)
	vault.SetLegacyKeySources(vault.LegacyKeySource{Name: "keychain", Read: func(string) []byte { return nil }})
	t.Cleanup(func() { vault.SetLegacyKeySources() })

	st, err := openStoreWithClock(dir, clock)
	if err != nil {
		t.Fatal(err)
	}
	fresh := fmt.Sprintf("%s.bad-%d", hostsVaultFilename, now.Unix())
	if got := hostNames(st); !slices.Equal(got, []string{"old-a"}) || st.RecoveredNotice() != fresh {
		t.Fatalf("应并回 v0.3.10 的主机并提示解不开的库已挪旁，got=%v notice=%q", got, st.RecoveredNotice())
	}
	if !fileExists(dir, fresh) || !fileExists(dir, hostsVaultFilename+".merged-100") {
		t.Fatal("解不开的库应留作 .bad- 备份，并过的备份改名 .merged-")
	}
}

// 当前库损坏时挪旁并提示，再按挪旁时间从新到旧并回所有解得开的备份：同一台主机以较新的备份为准，解不开的备份原样保留。
func TestStoreMergesEveryDecryptableBackupNewestFirst(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	st, err := openStoreWithClock(dir, clock)
	if err != nil {
		t.Fatal(err)
	}
	library := filepath.Join(dir, hostsVaultFilename)
	snapshot := func(name string) {
		t.Helper()
		raw, err := os.ReadFile(library)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	alpha, err := st.Upsert(HostInput{Name: "alpha", Address: "198.51.100.1", Port: 22, User: "ops"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot(hostsVaultFilename + ".bad-100")
	if _, err := st.Upsert(HostInput{ID: alpha.ID, Name: "alpha-renamed", Address: "198.51.100.1", Port: 22, User: "ops"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(HostInput{Name: "beta", Address: "198.51.100.2", Port: 22, User: "ops"}); err != nil {
		t.Fatal(err)
	}
	snapshot(hostsVaultFilename + ".bad-200")
	for _, name := range []string{hostsVaultFilename + ".bad-300", hostsVaultFilename} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("corrupted-ciphertext\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	reopened, err := openStoreWithClock(dir, clock)
	if err != nil {
		t.Fatal(err)
	}
	fresh := fmt.Sprintf("%s.bad-%d", hostsVaultFilename, now.Unix())
	if got := hostNames(reopened); !slices.Equal(got, []string{"alpha-renamed", "beta"}) || reopened.RecoveredNotice() != fresh {
		t.Fatalf("应并回两份备份且以较新的为准、仍提示当前库已挪旁，got=%v notice=%q", got, reopened.RecoveredNotice())
	}
	for _, name := range []string{".merged-100", ".merged-200", ".bad-300"} {
		if !fileExists(dir, hostsVaultFilename+name) {
			t.Fatalf("并过的备份应改名 .merged-，解不开的原样保留，缺 %s", name)
		}
	}
	if !fileExists(dir, fresh) {
		t.Fatal("解不开的当前库应留作 .bad- 备份")
	}

	again, err := openStoreWithClock(dir, clock)
	if err != nil || !slices.Equal(hostNames(again), []string{"alpha-renamed", "beta"}) || again.RecoveredNotice() != "" {
		t.Fatalf("再次打开应直接读出合并结果，err=%v got=%v", err, hostNames(again))
	}
}

// 较新的备份一时读不出：停在那里，不跳过它去并更旧的，也不让主机库打不开；读得出后下次打开接着并。
func TestStoreMergeStopsAtUnreadableBackup(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod 0000 权限测试仅在非 root Unix 上执行")
	}
	dir := t.TempDir()
	st, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	library := filepath.Join(dir, hostsVaultFilename)
	if _, err := st.Upsert(HostInput{Name: "alpha", Address: "198.51.100.1", Port: 22, User: "ops"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(library)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(library+".bad-100", raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(HostInput{Name: "beta", Address: "198.51.100.2", Port: 22, User: "ops"}); err != nil {
		t.Fatal(err)
	}
	newer := library + ".bad-200"
	if err := os.Rename(library, newer); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(newer, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(newer, 0o600) })

	locked, err := OpenStore(dir)
	if err != nil || len(locked.ListPublic("", "")) != 0 {
		t.Fatalf("备份读不出时主机库照常打开、先不并，err=%v", err)
	}
	if !fileExists(dir, hostsVaultFilename+".bad-100") {
		t.Fatal("不应越过读不出的较新备份去并更旧的")
	}
	if err := os.Chmod(newer, 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := OpenStore(dir)
	if err != nil || !slices.Equal(hostNames(rec), []string{"alpha", "beta"}) {
		t.Fatalf("读得出后应并回全部主机，err=%v", err)
	}
}

func TestStoreRestoreWaitsWhileKeyUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod 0000 权限测试仅在非 root Unix 上执行")
	}
	dir := t.TempDir()
	st, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(HostInput{Name: "keep", Address: "198.51.100.7", Port: 22, User: "ops"}); err != nil {
		t.Fatal(err)
	}
	vaultPath := filepath.Join(dir, hostsVaultFilename)
	backup := vaultPath + ".bad-100"
	if err := os.Rename(vaultPath, backup); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "vault.key")
	if err := os.Chmod(keyPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(keyPath, 0o600) })

	if _, err := OpenStore(dir); !errors.Is(err, vault.ErrKeyUnreadable) {
		t.Fatalf("主密钥暂时读不出时应报 vault.ErrKeyUnreadable，got=%v", err)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("主密钥读不出时不得动挪旁备份: %v", err)
	}
	if err := os.Chmod(keyPath, 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := OpenStore(dir)
	if err != nil || len(rec.ListPublic("", "")) != 1 || !fileExists(dir, hostsVaultFilename+".merged-100") {
		t.Fatalf("主密钥恢复可读后应并回备份，err=%v", err)
	}
}
