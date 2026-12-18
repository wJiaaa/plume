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
	added, updated := st.TakeMergedHosts()
	again, _ := st.TakeMergedHosts()
	if added != 1 || updated != 0 || again != 0 {
		t.Fatalf("「已找回 N 台」只提示一次，got=%d/%d 第二次=%d", added, updated, again)
	}
	oldID := st.ListPublic("", "")[0].ID

	if out := vault.RecoverLegacyKeys(dir); out.Found != 1 || out.ReadErr != nil || out.SaveErr != nil {
		t.Fatalf("点「找回」应拿回旧主密钥，got=%+v", out)
	}
	added, updated, err = st.RetryRecovery()
	if err != nil || added != 1 || updated != 1 {
		t.Fatalf("v0.3.11 里新加的 new-k 应并回来、重建过的 old-a 改用较新的那份，added=%d updated=%d err=%v", added, updated, err)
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

	reopened, err := openStoreWithClock(dir, clock)
	if err != nil || !slices.Equal(hostNames(reopened), []string{"new-k", "old-a-again"}) || reopened.RecoveredNotice() != "" || keychain.calls != 1 {
		t.Fatalf("合并结果应已用 vault.key 重写、重启不再读钥匙串，err=%v got=%v calls=%d", err, hostNames(reopened), keychain.calls)
	}
	if err := reopened.Delete(oldID); err != nil {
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
	if out := vault.RecoverLegacyKeys(dir); out.Found != 0 || out.ReadErr == nil {
		t.Fatalf("拒绝授权应报错、什么也没找回，got=%+v", out)
	}
	if added, updated, err := st.RetryRecovery(); added != 0 || updated != 0 || err != nil || st.LockedBackups() != 1 || st.RecoveredNotice() == "" {
		t.Fatalf("没找回时 v0.3.11 的库应原样留着并继续提示，added=%d updated=%d err=%v", added, updated, err)
	}
	if got := hostNames(st); !slices.Equal(got, []string{"old-a"}) {
		t.Fatalf("v0.3.10 的主机照常可用，got=%v", got)
	}

	keychain.reply = allow
	if out := vault.RecoverLegacyKeys(dir); out.Found != 1 {
		t.Fatalf("再点「找回」允许后应拿回旧主密钥，got=%+v", out)
	}
	if added, _, err := st.RetryRecovery(); added != 1 || err != nil || st.LockedBackups() != 0 {
		t.Fatalf("允许后应并回 v0.3.11 的主机，added=%d err=%v", added, err)
	}
}

// 找回后改写主机库失败（数据目录只读）：报错并撤回内存里的合并，当前库与挪旁备份都原样留着；修好后再点一次就并好。
// 要是并入的主机先留在内存里，之后任何一次保存都会把它们写进库、备份却没改名，用户删掉的主机下次又被并回来。
func TestRetryRecoveryRollsBackWhenWriteFails(t *testing.T) {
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

	if added, updated, err := st.RetryRecovery(); added != 0 || updated != 0 || !errors.Is(err, errMergeNotSaved) {
		t.Fatalf("写不进去应报错且不算并回来，added=%d updated=%d err=%v", added, updated, err)
	}
	if got := hostNames(st); !slices.Equal(got, []string{"old-a"}) {
		t.Fatalf("没落盘的合并应撤回，got=%v", got)
	}
	after, err := os.ReadFile(library)
	if err != nil || string(after) != string(before) || st.LockedBackups() != 1 {
		t.Fatalf("写不进去时当前库与挪旁备份都应原样留着，err=%v locked=%d", err, st.LockedBackups())
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if added, updated, err := st.RetryRecovery(); err != nil || added != 1 || updated != 1 || st.LockedBackups() != 0 {
		t.Fatalf("修好后再点一次应并好，added=%d updated=%d err=%v locked=%d", added, updated, err, st.LockedBackups())
	}
	reopened, err := openStoreWithClock(dir, func() time.Time { return now })
	if err != nil || !slices.Equal(hostNames(reopened), []string{"new-k", "old-a-again"}) {
		t.Fatalf("重开应读出合并结果，err=%v got=%v", err, hostNames(reopened))
	}
}

// mergeFixture 是只在内存里的主机库，直接调用 mergeHostsLocked 验证配对规则，不碰磁盘。
func mergeFixture(hosts ...Host) (*Store, map[string]int) {
	st := &Store{hosts: hosts, knownHosts: map[string]KnownHost{}}
	ids := map[string]int{}
	for i, h := range hosts {
		ids[h.ID] = i
	}
	return st, ids
}

func hostAt(id, name, addr string, updated int64) Host {
	return Host{ID: id, Name: name, Address: addr, Port: 22, User: "ops", UpdatedAt: updated}
}

func namesOf(st *Store) []string {
	var names []string
	for _, h := range st.hosts {
		names = append(names, h.ID+"="+h.Name)
	}
	slices.Sort(names)
	return names
}

// 同一份备份里本来就有两台同端点的主机：一台与当前库那台配对（较新的为准），另一台照样加回来，结果不随备份里的排列顺序变。
func TestMergeKeepsEverySameEndpointHostInBackup(t *testing.T) {
	h1 := hostAt("b1", "older", "10.0.0.1", 100)
	h2 := hostAt("b2", "newer", "10.0.0.1", 300)
	for _, order := range [][]Host{{h1, h2}, {h2, h1}} {
		st, ids := mergeFixture(hostAt("c", "current", "10.0.0.1", 200))
		added, updated := st.mergeHostsLocked(order, ids)
		if got := namesOf(st); added != 1 || updated != 1 || !slices.Equal(got, []string{"b1=older", "c=newer"}) {
			t.Fatalf("两台都应保留、当前那台改用较新的版本并沿用原 ID，added=%d updated=%d got=%v", added, updated, got)
		}
	}
	st, ids := mergeFixture(hostAt("c", "current", "10.0.0.1", 200))
	if added, updated := st.mergeHostsLocked([]Host{hostAt("b1", "older", "10.0.0.1", 100), hostAt("b2", "old", "10.0.0.1", 150)}, ids); added != 1 || updated != 0 {
		t.Fatalf("都比当前旧时也只配一台，另一台照样加回来，added=%d updated=%d", added, updated)
	}
}

// 较新的备份把 x 按端点配给了当前库的 b；更旧的备份里 x 与 b 并存。不管备份里谁排在前面，
// b 都要配回当前库那台 b，x 作为另一台加回来，当前库里不能出现两台同 ID 的主机。
func TestMergeNeverDuplicatesHostIDs(t *testing.T) {
	x := hostAt("x", "x", "10.0.0.1", 100)
	b := hostAt("b", "b", "10.0.0.1", 150)
	for _, order := range [][]Host{{x, b}, {b, x}} {
		st, ids := mergeFixture(hostAt("b", "b", "10.0.0.1", 200))
		st.mergeHostsLocked([]Host{x}, ids)
		added, _ := st.mergeHostsLocked(order, ids)
		if got := namesOf(st); added != 1 || !slices.Equal(got, []string{"b=b", "x=x"}) {
			t.Fatalf("b 配回原来那台、x 另加一台，added=%d got=%v", added, got)
		}
	}
	st, ids := mergeFixture(hostAt("b", "b", "10.0.0.1", 200))
	if added, _ := st.mergeHostsLocked([]Host{hostAt("d", "d1", "10.0.0.2", 1), hostAt("d", "d2", "10.0.0.3", 2)}, ids); added != 2 {
		t.Fatalf("备份里重复的 ID 也要两台都留下，added=%d", added)
	}
	seen := map[string]bool{}
	for _, h := range st.hosts {
		if seen[h.ID] {
			t.Fatalf("当前库出现重复 ID %q：%v", h.ID, namesOf(st))
		}
		seen[h.ID] = true
	}
}

// 主机在较新的备份里改过地址：更旧的备份里指向原地址的另一台主机不会被当成它，两台都在。
func TestMergeDoesNotPairByStaleAddress(t *testing.T) {
	st, ids := mergeFixture(hostAt("id1", "moved", "10.0.0.1", 100))
	if _, updated := st.mergeHostsLocked([]Host{hostAt("id1", "moved", "10.0.0.2", 200)}, ids); updated != 1 {
		t.Fatal("同 ID 较新的那份应生效")
	}
	added, _ := st.mergeHostsLocked([]Host{hostAt("id2", "other", "10.0.0.1", 250)}, ids)
	if got := namesOf(st); added != 1 || !slices.Equal(got, []string{"id1=moved", "id2=other"}) || st.hosts[0].Address != "10.0.0.2" {
		t.Fatalf("指向原地址的另一台应作为新主机加回来，added=%d got=%v", added, got)
	}
}

// 不同跳板机后面的同一个内网地址是两台主机，不能配成一台。
func TestMergeTellsHostsApartByProxyJump(t *testing.T) {
	prod := hostAt("p", "prod", "10.0.0.1", 100)
	prod.ProxyJump = "bastion-prod"
	staging := hostAt("s", "staging", "10.0.0.1", 200)
	staging.ProxyJump = "Bastion-Staging"
	st, ids := mergeFixture(prod)
	if added, updated := st.mergeHostsLocked([]Host{staging}, ids); added != 1 || updated != 0 {
		t.Fatalf("跳板机不同应各自保留，added=%d updated=%d", added, updated)
	}
	again := hostAt("s2", "staging-again", "10.0.0.1", 300)
	again.ProxyJump = " bastion-staging "
	if added, updated := st.mergeHostsLocked([]Host{again}, ids); added != 0 || updated != 1 {
		t.Fatalf("跳板机写法只差大小写与空白时算同一台，added=%d updated=%d", added, updated)
	}
}

// 指纹键名与 TrustHostKey 一样转小写：备份里大写域名的指纹并回来后按小写查得到，较旧的不盖住较新的。
func TestMergeNormalizesKnownHostKeys(t *testing.T) {
	st, _ := mergeFixture()
	st.knownHosts["Legacy.Example:22"] = KnownHost{Fingerprint: "SHA256:newer", AddedAt: 300}
	st.mergeKnownHostsLocked(map[string]KnownHost{
		" Example.COM:22 ":  {Fingerprint: "SHA256:a", AddedAt: 100},
		"legacy.example:22": {Fingerprint: "SHA256:older", AddedAt: 200},
	})
	if kh, ok := st.knownHosts["example.com:22"]; !ok || kh.Fingerprint != "SHA256:a" {
		t.Fatalf("应以小写键并回来，got=%+v", st.knownHosts)
	}
	if _, ok := st.knownHosts["legacy.example:22"]; ok {
		t.Fatal("较旧的指纹不应盖住旧版本留下的较新指纹")
	}
}

// 并过的备份改名 .merged- 时同名文件已在：追加后缀，不覆盖已有的那份。
func TestMarkMergedNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, hostsVaultFilename+".bad-100")
	existing := filepath.Join(dir, hostsVaultFilename+".merged-100")
	if err := os.WriteFile(bad, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := markMerged(bad); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(existing); string(raw) != "old" {
		t.Fatal("已有的 .merged- 备份不能被覆盖")
	}
	if names := backupsWith(t, dir, ".merged-100-"); len(names) != 1 || fileExists(dir, hostsVaultFilename+".bad-100") {
		t.Fatalf("应改名为带后缀的 .merged-，got=%v", names)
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
