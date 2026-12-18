// store_recover_test.go 验证主机库挪旁备份的合并找回：打开时不碰钥匙串，用户点「找回」后 v0.3.11 写的主机才回来；同一台主机以最近改过的为准，并过的备份不再参与，读不出的备份不被跳过。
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
	"strings"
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
// v0.3.11 里用户重建了 old-a（新 ID、同端点、较晚改过）并新加了 new-k，用钥匙串主密钥写进新库。返回钥匙串主密钥。
func v0311Disk(t *testing.T, dir string, now time.Time) []byte {
	t.Helper()
	st, err := openStoreWithClock(dir, func() time.Time { return now.Add(-48 * time.Hour) })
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
	later := now.Add(-24 * time.Hour).UnixMilli()
	sealed := sealLibraryWith(t, legacy, hostDBPayload{
		Version: 1,
		Hosts: []Host{
			{ID: "host-readded", Name: "old-a-again", Address: "198.51.100.1", Port: 22, User: "ops", CreatedAt: later, UpdatedAt: later},
			{ID: "host-new", Name: "new-k", Address: "198.51.100.9", Port: 22, User: "ops", CreatedAt: later, UpdatedAt: later},
		},
		KnownHosts: map[string]KnownHost{
			"198.51.100.1:22": {Addr: "198.51.100.1:22", KeyType: "ssh-ed25519", Fingerprint: "SHA256:rotated", AddedAt: later},
			"198.51.100.9:22": {Addr: "198.51.100.9:22", KeyType: "ssh-ed25519", Fingerprint: "SHA256:new", AddedAt: later},
		},
	})
	if err := os.WriteFile(library, sealed, 0o600); err != nil {
		t.Fatal(err)
	}
	return legacy
}

// keychainFake 登记一个假的系统凭据库来源（测试从不碰真钥匙串）：reply 决定这次读到什么，calls 记读了几次。
type keychainFake struct {
	calls int
	reply func() ([]byte, error)
}

func installKeychainFake(t *testing.T, dir string, legacy []byte) *keychainFake {
	t.Helper()
	f := &keychainFake{reply: func() ([]byte, error) { return []byte(hex.EncodeToString(legacy)), nil }}
	vault.SetLegacyKeySources(vault.LegacyKeySource{Name: "ai.plume.app", Read: func(account string) ([]byte, error) {
		f.calls++
		if account != vault.LegacyAccount(dir) {
			return nil, vault.ErrLegacyKeyAbsent
		}
		return f.reply()
	}})
	t.Cleanup(func() { vault.SetLegacyKeySources() })
	return f
}

func backupsWith(t *testing.T, dir, marker string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), hostsVaultFilename+marker) {
			names = append(names, e.Name())
		}
	}
	return names
}

// 升级用户：打开主机库时不碰钥匙串，v0.3.10 被挪旁的主机先并回来并提示一次；v0.3.11 的库解不开，挪旁留着。
// 用户点「找回」拿回旧主密钥后再并一次：v0.3.11 里新加的主机回来，重建过的同端点主机以较晚改过的那份为准、沿用原 ID，
// 指纹也以较晚信任的为准；改写前另存当前库，并过的备份改名 .merged-；重启不再读钥匙串，用户之后删掉的主机不会被并回来。
func TestStoreRecoversV0311LibraryOnlyAfterUserAsks(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	keychain := installKeychainFake(t, dir, v0311Disk(t, dir, now))

	st, err := openStoreWithClock(dir, clock)
	if err != nil {
		t.Fatal(err)
	}
	fresh := fmt.Sprintf("%s.bad-%d", hostsVaultFilename, now.Unix())
	if keychain.calls != 0 {
		t.Fatalf("打开主机库不应读钥匙串，实际 %d 次", keychain.calls)
	}
	if got := hostNames(st); !slices.Equal(got, []string{"old-a"}) || st.RecoveredNotice() != fresh || st.LockedBackups() != 1 {
		t.Fatalf("应先并回 v0.3.10 的主机、v0.3.11 的库挪旁待找回，got=%v notice=%q locked=%d", got, st.RecoveredNotice(), st.LockedBackups())
	}
	if first, second := st.TakeMergedHosts(), st.TakeMergedHosts(); first != 1 || second != 0 {
		t.Fatalf("「已找回 N 台」只提示一次，got=%d,%d", first, second)
	}
	oldID := st.ListPublic("", "")[0].ID

	if out := vault.RecoverLegacyKeys(dir); out.Found != 1 || out.Err != nil {
		t.Fatalf("点「找回」应拿回旧主密钥，got=%+v", out)
	}
	added, err := st.RetryRecovery()
	if err != nil || added != 1 {
		t.Fatalf("v0.3.11 里新加的 new-k 应并回来，added=%d err=%v", added, err)
	}
	if got := hostNames(st); !slices.Equal(got, []string{"new-k", "old-a-again"}) || st.RecoveredNotice() != "" || st.LockedBackups() != 0 {
		t.Fatalf("重建过的主机应以较晚改过的为准且不再提示挪旁，got=%v notice=%q", got, st.RecoveredNotice())
	}
	for _, h := range st.ListPublic("", "") {
		if h.Name == "old-a-again" && h.ID != oldID {
			t.Fatalf("同一台主机应沿用原 ID，打开中的会话才不受影响，got=%s want=%s", h.ID, oldID)
		}
	}
	if kh, _ := st.KnownHost("198.51.100.1:22"); kh.Fingerprint != "SHA256:rotated" {
		t.Fatalf("指纹应以较晚信任的为准，got=%q", kh.Fingerprint)
	}
	if _, ok := st.KnownHost("198.51.100.9:22"); !ok {
		t.Fatal("v0.3.11 的指纹应并回来")
	}
	if bad := backupsWith(t, dir, ".bad-"); len(bad) != 0 || len(backupsWith(t, dir, ".merged-")) != 2 {
		t.Fatalf("并过的备份都应改名 .merged-，剩 %v", bad)
	}
	if len(backupsWith(t, dir, ".pre-recovery-")) != 1 {
		t.Fatal("改写当前库前应另存一份 .pre-recovery-")
	}

	again, err := openStoreWithClock(dir, clock)
	if err != nil || !slices.Equal(hostNames(again), []string{"new-k", "old-a-again"}) || again.RecoveredNotice() != "" || keychain.calls != 1 {
		t.Fatalf("合并结果应已用 vault.key 重写、重启不再读钥匙串，err=%v got=%v calls=%d", err, hostNames(again), keychain.calls)
	}
	if err := again.Delete(oldID); err != nil {
		t.Fatal(err)
	}
	third, err := openStoreWithClock(dir, clock)
	if err != nil || !slices.Equal(hostNames(third), []string{"new-k"}) {
		t.Fatalf("用户删掉的主机不应从并过的备份里回来，err=%v got=%v", err, hostNames(third))
	}
}

// 用户拒绝授权或钥匙串里没有：v0.3.11 的库原样挪旁留着、继续提示，v0.3.10 的主机照常并回来；之后再点「找回」允许了就并回来。
func TestStoreStaysLockedUntilRecoverySucceeds(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	keychain := installKeychainFake(t, dir, v0311Disk(t, dir, now))
	allow := keychain.reply
	keychain.reply = func() ([]byte, error) { return nil, errors.New("keychain: read: user canceled (OSStatus -128)") }

	st, err := openStoreWithClock(dir, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if out := vault.RecoverLegacyKeys(dir); out.Found != 0 || out.Err == nil {
		t.Fatalf("拒绝授权应报错、什么也没找回，got=%+v", out)
	}
	if added, err := st.RetryRecovery(); added != 0 || err != nil || st.LockedBackups() != 1 || st.RecoveredNotice() == "" {
		t.Fatalf("没找回时 v0.3.11 的库应原样留着并继续提示，added=%d err=%v", added, err)
	}
	if got := hostNames(st); !slices.Equal(got, []string{"old-a"}) {
		t.Fatalf("v0.3.10 的主机照常可用，got=%v", got)
	}

	keychain.reply = allow
	if out := vault.RecoverLegacyKeys(dir); out.Found != 1 {
		t.Fatalf("再点「找回」允许后应拿回旧主密钥，got=%+v", out)
	}
	if added, err := st.RetryRecovery(); added != 1 || err != nil || st.LockedBackups() != 0 {
		t.Fatalf("允许后应并回 v0.3.11 的主机，added=%d err=%v", added, err)
	}
}

// 找回后改写主机库失败（数据目录只读）：并入的主机这次照常可用，但当前库与挪旁备份都原样留着，修好后再点一次就并好。
func TestRetryRecoveryKeepsBothCopiesWhenWriteFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("只读目录权限测试仅在非 root Unix 上执行")
	}
	dir := t.TempDir()
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	installKeychainFake(t, dir, v0311Disk(t, dir, now))
	st, err := openStoreWithClock(dir, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	library := filepath.Join(dir, hostsVaultFilename)
	before, err := os.ReadFile(library)
	if err != nil {
		t.Fatal(err)
	}
	if out := vault.RecoverLegacyKeys(dir); out.Found != 1 {
		t.Fatalf("应拿回旧主密钥，got=%+v", out)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	if added, err := st.RetryRecovery(); added != 1 || err != nil {
		t.Fatalf("并入的主机这次照常可用，added=%d err=%v", added, err)
	}
	after, err := os.ReadFile(library)
	if err != nil || string(after) != string(before) || st.LockedBackups() != 1 {
		t.Fatalf("写不进去时当前库与挪旁备份都应原样留着，err=%v locked=%d", err, st.LockedBackups())
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RetryRecovery(); err != nil || st.LockedBackups() != 0 {
		t.Fatalf("修好后再点一次应并好，err=%v locked=%d", err, st.LockedBackups())
	}
	reopened, err := openStoreWithClock(dir, func() time.Time { return now })
	if err != nil || !slices.Equal(hostNames(reopened), []string{"new-k", "old-a-again"}) {
		t.Fatalf("重开应读出合并结果，err=%v got=%v", err, hostNames(reopened))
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
