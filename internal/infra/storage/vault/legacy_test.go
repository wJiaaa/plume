package vault

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// 找回 v0.3.11 旧主密钥的测试矩阵：只用假的凭据库来源和临时数据目录，绝不碰本机真实钥匙串与 Plume 数据目录。
// 每个来源都记下被读了几次，用来证明启动和日常读写从不碰凭据库、找回成功后再也不读。

// legacyFixture 模拟 v0.3.11：旧主密钥只在系统凭据库里，来源按账户名返回十六进制原文。
type legacyFixture struct {
	dir   string
	key   []byte
	calls int
	// reply 决定来源这次怎么答：nil 表示照常给出旧主密钥。
	reply func() ([]byte, error)
}

func newLegacyFixture(t *testing.T) *legacyFixture {
	t.Helper()
	f := &legacyFixture{dir: t.TempDir(), key: randomKey(t)}
	t.Cleanup(func() { SetLegacyKeySources() })
	return f
}

func randomKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, KeyBytes)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return key
}

// install 模拟一次进程启动：注册凭据库来源，进程内缓存随之清空。
func (f *legacyFixture) install() {
	SetLegacyKeySources(f.source("ai.plume.app"))
}

func (f *legacyFixture) source(name string) LegacyKeySource {
	return LegacyKeySource{Name: name, Read: func(account string) ([]byte, error) {
		f.calls++
		if account != LegacyAccount(f.dir) {
			return nil, ErrLegacyKeyAbsent
		}
		if f.reply != nil {
			return f.reply()
		}
		return []byte(hex.EncodeToString(f.key) + "\n"), nil
	}}
}

var errUserDenied = errors.New("keychain: read: User canceled the operation. (OSStatus -128)")

func sealProviderWith(t *testing.T, key []byte, plain string) string {
	t.Helper()
	raw, err := sealBytes(key, []byte(plain))
	if err != nil {
		t.Fatal(err)
	}
	return ProviderPrefix + base64.StdEncoding.EncodeToString(raw)
}

func sealPluginWith(t *testing.T, master []byte, plugin, plain string) string {
	t.Helper()
	sub, err := DerivePluginKey(master, plugin)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := sealBytes(sub, []byte(plain))
	if err != nil {
		t.Fatal(err)
	}
	return PluginPrefix + base64.StdEncoding.EncodeToString(raw)
}

func writeCredentials(t *testing.T, dir string, secrets map[string]string) {
	t.Helper()
	raw, err := json.Marshal(credentialsFile{Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readCredentials(t *testing.T, dir string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc credentialsFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Secrets
}

func readLegacyState(t *testing.T, dir string) legacyFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, legacyStateFileName))
	if err != nil {
		t.Fatalf("应写下 %s：%v", legacyStateFileName, err)
	}
	var doc legacyFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func preRecoveryBackups(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "credentials.json.pre-recovery-*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

// sealedWith 报告盘上这条供应商密文能不能只靠 key 解开。
func sealedWith(t *testing.T, key []byte, sealed string) bool {
	t.Helper()
	body, ok := strings.CutPrefix(sealed, ProviderPrefix)
	if !ok {
		return false
	}
	_, ok = unsealEncoded(key, body)
	return ok
}

// seedUpgrader 摆出 v0.3.10 → v0.3.11 → 升级的盘面：原 Key 用 vault.key 加密，v0.3.11 里重填的 openai 与
// 新存的插件密钥用凭据库里的主密钥加密；返回 vault.key 的主密钥。
func seedUpgrader(t *testing.T, f *legacyFixture) []byte {
	t.Helper()
	v := New(f.dir)
	if err := v.PutSecrets(map[string]string{ProviderSecretID("anthropic"): "sk-ant-old"}, nil); err != nil {
		t.Fatal(err)
	}
	main, err := v.loadKey(false)
	if err != nil || main == nil {
		t.Fatalf("应已有 vault.key：%v", err)
	}
	creds := readCredentials(t, f.dir)
	creds[ProviderSecretID("openai")] = sealProviderWith(t, f.key, "sk-oai-0311")
	writeCredentials(t, f.dir, creds)
	return main
}

// 账户名必须与 v0.3.11 的 vault.AccountKey 逐字一致（git show v0.3.11:internal/infra/storage/vault/secret_backend.go）：
// "vault-master-key:" + 数据目录 TrimSpace、filepath.Clean 后 SHA-256 的前 8 字节十六进制。
func TestLegacyAccountMatchesV0311(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("测试向量按 POSIX 路径算")
	}
	if got := LegacyAccount("  /tmp/plume-data/ "); got != "vault-master-key:9d27bbc7da848e4b" {
		t.Fatalf("账户名与 v0.3.11 不一致：%s", got)
	}
}

// v0.3.10 直接升级：一切都是 vault.key 加密的，启动、读写、保存都不碰凭据库，也不留找回记录与迁移备份。
func TestV0310UpgradeNeverTouchesKeychain(t *testing.T) {
	f := newLegacyFixture(t)
	f.install()
	v := New(f.dir)
	if err := v.PutSecrets(map[string]string{ProviderSecretID("anthropic"): "sk-ant"}, nil); err != nil {
		t.Fatal(err)
	}
	sealed, err := v.PluginSecrets("ssh").Seal("hosts")
	if err != nil {
		t.Fatal(err)
	}
	f.install()
	v = New(f.dir)
	secrets, locked, err := v.secrets()
	if err != nil || secrets[ProviderSecretID("anthropic")] != "sk-ant" || len(locked) != 0 {
		t.Fatalf("v0.3.10 的 Key 应照常读出：%v %v %v", secrets, locked, err)
	}
	if plain, ok, stale, err := v.PluginSecrets("ssh").UnsealMigrating(sealed); err != nil || !ok || stale || plain != "hosts" {
		t.Fatalf("插件密文应照常解开且无需迁移：%q %v %v %v", plain, ok, stale, err)
	}
	if f.calls != 0 {
		t.Fatalf("没受影响的用户不该碰凭据库，读了 %d 次", f.calls)
	}
	for _, name := range []string{legacyStateFileName} {
		if _, err := os.Stat(filepath.Join(f.dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("不应留下 %s", name)
		}
	}
	if b := preRecoveryBackups(t, f.dir); len(b) != 0 {
		t.Fatalf("没有迁移就不该有迁移前备份：%v", b)
	}
}

// v0.3.11 全新安装后升级：盘上没有 vault.key，密文全是凭据库主密钥加密的。启动时不读凭据库、不新建 vault.key，
// Key 按读不出保护；点「找回」读一次，旧主密钥直接定为 vault.key，密文一条都不用改；之后重启再也不读。
func TestV0311FreshInstallRecoversOnlyWhenAsked(t *testing.T) {
	f := newLegacyFixture(t)
	writeCredentials(t, f.dir, map[string]string{ProviderSecretID("openai"): sealProviderWith(t, f.key, "sk-fresh")})
	pluginSealed := sealPluginWith(t, f.key, "ssh", "hosts-0311")
	original, err := os.ReadFile(filepath.Join(f.dir, "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}

	f.install()
	v := New(f.dir)
	if _, locked, err := v.secrets(); err != nil || !locked[ProviderSecretID("openai")] {
		t.Fatalf("找回前应按读不出保护：%v %v", locked, err)
	}
	if _, ok, err := v.PluginSecrets("ssh").Unseal(pluginSealed); ok || err != nil {
		t.Fatalf("找回前插件密文应解不开：%v %v", ok, err)
	}
	if f.calls != 0 {
		t.Fatalf("启动时不该读凭据库，读了 %d 次", f.calls)
	}
	if _, err := os.Stat(v.KeyFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("找回前不该新建 vault.key，否则旧主密钥就没法直接接任")
	}
	if !LegacyRecoverable(f.dir) {
		t.Fatal("还没读过凭据库，应可以找回")
	}

	out := RecoverLegacyKeys(f.dir)
	if out.Found != 1 || !out.Held || out.ReadErr != nil || out.SaveErr != nil || f.calls != 1 {
		t.Fatalf("点「找回」应读一次并找回一把：%+v calls=%d", out, f.calls)
	}
	secrets, err := v.Secrets()
	if err != nil || secrets[ProviderSecretID("openai")] != "sk-fresh" {
		t.Fatalf("找回后 Key 应读出：%v %v", secrets, err)
	}
	if main, err := v.loadKey(false); err != nil || !bytes.Equal(main, f.key) {
		t.Fatalf("旧主密钥应直接定为 vault.key：%v", err)
	}
	if now, _ := os.ReadFile(filepath.Join(f.dir, "credentials.json")); !bytes.Equal(now, original) {
		t.Fatal("旧主密钥接任 vault.key 后密文不用改写")
	}
	if b := preRecoveryBackups(t, f.dir); len(b) != 0 {
		t.Fatalf("没改写就不该有迁移前备份：%v", b)
	}
	if plain, ok, stale, err := v.PluginSecrets("ssh").UnsealMigrating(pluginSealed); err != nil || !ok || stale || plain != "hosts-0311" {
		t.Fatalf("插件密文应直接用新的 vault.key 解开：%q %v %v %v", plain, ok, stale, err)
	}

	// 第二次启动：一切照常，不再读凭据库，也没有可找回的了。
	f.install()
	v = New(f.dir)
	if secrets, err := v.Secrets(); err != nil || secrets[ProviderSecretID("openai")] != "sk-fresh" {
		t.Fatalf("重启后应照常读出：%v %v", secrets, err)
	}
	if LegacyRecoverable(f.dir) || f.calls != 1 {
		t.Fatalf("找回成功后再也不读凭据库：recoverable=%v calls=%d", LegacyRecoverable(f.dir), f.calls)
	}
}

// v0.3.10 → v0.3.11 里重填过 Key → 升级：找回后旧主密钥加密的条目先另存迁移前备份，再改用 vault.key 重写；
// 旧主密钥只记在 vault.legacy.json 里用来解密，重启后不再读凭据库。
func TestUpgraderRecoveryMigratesWithBackup(t *testing.T) {
	f := newLegacyFixture(t)
	main := seedUpgrader(t, f)
	before, err := os.ReadFile(filepath.Join(f.dir, "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	f.install()
	v := New(f.dir)
	secrets, locked, err := v.secrets()
	if err != nil || secrets[ProviderSecretID("anthropic")] != "sk-ant-old" || !locked[ProviderSecretID("openai")] {
		t.Fatalf("找回前：原 Key 照常、v0.3.11 重填的按读不出保护：%v %v %v", secrets, locked, err)
	}
	if f.calls != 0 {
		t.Fatalf("启动时不该读凭据库，读了 %d 次", f.calls)
	}

	if out := RecoverLegacyKeys(f.dir); out.Found != 1 || !out.Held || out.ReadErr != nil || out.SaveErr != nil {
		t.Fatalf("应找回一把：%+v", out)
	}
	secrets, err = v.Secrets()
	if err != nil || secrets[ProviderSecretID("openai")] != "sk-oai-0311" || secrets[ProviderSecretID("anthropic")] != "sk-ant-old" {
		t.Fatalf("找回后两把 Key 都应读出：%v %v", secrets, err)
	}
	backups := preRecoveryBackups(t, f.dir)
	if len(backups) != 1 {
		t.Fatalf("改写前应另存一份迁移前备份：%v", backups)
	}
	if saved, _ := os.ReadFile(backups[0]); !bytes.Equal(saved, before) {
		t.Fatal("迁移前备份应是改写前的原样")
	}
	if info, err := os.Stat(backups[0]); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("迁移前备份应为 0600：%v %v", info, err)
	}
	if !sealedWith(t, main, readCredentials(t, f.dir)[ProviderSecretID("openai")]) {
		t.Fatal("找回的 Key 应改用 vault.key 重新加密")
	}
	if main2, _ := v.loadKey(false); !bytes.Equal(main2, main) {
		t.Fatal("已有 vault.key 时不能被旧主密钥替换")
	}
	doc := readLegacyState(t, f.dir)
	if len(doc.Keys) != 1 || doc.Keys[0] != hex.EncodeToString(f.key) || !slices.Equal(doc.Found, []string{"ai.plume.app"}) {
		t.Fatalf("vault.legacy.json 应记下旧主密钥与来源：%+v", doc)
	}
	if info, err := os.Stat(filepath.Join(f.dir, legacyStateFileName)); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("vault.legacy.json 应为 0600：%v %v", info, err)
	}

	// 重启：v0.3.11 写的插件密钥还没迁，靠 vault.legacy.json 照样解开，凭据库一次都不再读。
	pluginSealed := sealPluginWith(t, f.key, "ssh", "hosts-0311")
	f.install()
	v = New(f.dir)
	if plain, ok, stale, err := v.PluginSecrets("ssh").UnsealMigrating(pluginSealed); err != nil || !ok || !stale || plain != "hosts-0311" {
		t.Fatalf("插件密文应用记下的旧主密钥解开，并提示要迁移：%q %v %v %v", plain, ok, stale, err)
	}
	if f.calls != 1 || LegacyRecoverable(f.dir) {
		t.Fatalf("找回成功后再也不读凭据库：calls=%d", f.calls)
	}
}

// 用户在系统授权框里拒绝：什么都不改，Key 继续按读不出保护、保存设置也不删；之后点「找回」还能重试，允许后找回。
func TestRecoveryDeniedKeepsProtectionAndCanRetry(t *testing.T) {
	f := newLegacyFixture(t)
	seedUpgrader(t, f)
	before, _ := os.ReadFile(filepath.Join(f.dir, "credentials.json"))
	f.install()
	f.reply = func() ([]byte, error) { return nil, errUserDenied }

	out := RecoverLegacyKeys(f.dir)
	if out.Found != 0 || out.Held || !errors.Is(out.ReadErr, errUserDenied) || out.SaveErr != nil {
		t.Fatalf("拒绝授权应如实报告：%+v", out)
	}
	if !LegacyRecoverable(f.dir) {
		t.Fatal("拒绝后仍应可以再点「找回」")
	}
	if _, err := os.Stat(filepath.Join(f.dir, legacyStateFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("什么都没找回时不该写找回记录")
	}
	tracker := NewProviderKeyTracker(New(f.dir))
	if _, err := tracker.Hydrate([]string{"anthropic", "openai"}); !errors.Is(err, ErrSecretUndecryptable) || !tracker.Unreadable("openai") {
		t.Fatalf("拒绝后 openai 仍应按读不出保护：%v", err)
	}
	if err := tracker.Save(map[string]string{"anthropic": "sk-ant-new", "openai": ""}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(readCredentials(t, f.dir)[ProviderSecretID("openai")], ProviderPrefix) {
		t.Fatal("保存其他设置不能删掉读不出的密文")
	}
	if now, _ := os.ReadFile(filepath.Join(f.dir, "credentials.json")); bytes.Equal(now, before) {
		t.Fatal("anthropic 的改动应照常写入")
	}

	f.reply = nil
	if out := RecoverLegacyKeys(f.dir); out.Found != 1 || out.ReadErr != nil || out.SaveErr != nil || f.calls != 2 {
		t.Fatalf("重试并允许后应找回：%+v calls=%d", out, f.calls)
	}
	if secrets, err := New(f.dir).Secrets(); err != nil || secrets[ProviderSecretID("openai")] != "sk-oai-0311" {
		t.Fatalf("重试找回后 Key 应读出：%v %v", secrets, err)
	}
}

// 凭据库里没有这个条目（或本机没有凭据库）：记成确定没有，之后不再读；密文照旧保护，不删。
func TestRecoveryAbsentIsRememberedAndNeverReadAgain(t *testing.T) {
	f := newLegacyFixture(t)
	seedUpgrader(t, f)
	f.install()
	f.reply = func() ([]byte, error) { return nil, ErrLegacyKeyAbsent }

	if out := RecoverLegacyKeys(f.dir); out.Found != 0 || out.Held || out.ReadErr != nil || out.SaveErr != nil {
		t.Fatalf("没有条目不是错误：%+v", out)
	}
	if LegacyRecoverable(f.dir) {
		t.Fatal("确定没有后不该再提供「找回」")
	}
	if doc := readLegacyState(t, f.dir); !slices.Equal(doc.Absent, []string{"ai.plume.app"}) || len(doc.Keys) != 0 {
		t.Fatalf("应记下来源确定没有：%+v", doc)
	}
	f.install()
	RecoverLegacyKeys(f.dir)
	if f.calls != 1 {
		t.Fatalf("确定没有的来源不该再读，读了 %d 次", f.calls)
	}
	if _, locked, _ := New(f.dir).secrets(); !locked[ProviderSecretID("openai")] {
		t.Fatal("找不回的密文仍要按读不出保护")
	}
}

// 安装版与开发版两处来源：一处有、一处没有，都记下结果；条目内容不是 v0.3.11 的主密钥格式时按没有处理。
func TestRecoveryReadsEverySourceOnce(t *testing.T) {
	f := newLegacyFixture(t)
	seedUpgrader(t, f)
	devCalls := 0
	SetLegacyKeySources(f.source("ai.plume.app"), LegacyKeySource{Name: "ai.plume.app.dev", Read: func(string) ([]byte, error) {
		devCalls++
		return []byte("not-a-key"), nil
	}})
	if out := RecoverLegacyKeys(f.dir); out.Found != 1 || out.ReadErr != nil || out.SaveErr != nil {
		t.Fatalf("应从安装版来源找回一把：%+v", out)
	}
	if out := RecoverLegacyKeys(f.dir); out.Found != 0 || !out.Held {
		t.Fatalf("再点一次没有新来源可读，但以前找回的旧主密钥仍在：%+v", out)
	}
	if f.calls != 1 || devCalls != 1 || LegacyRecoverable(f.dir) {
		t.Fatalf("每个来源只读一次：app=%d dev=%d", f.calls, devCalls)
	}
	doc := readLegacyState(t, f.dir)
	if !slices.Equal(doc.Found, []string{"ai.plume.app"}) || !slices.Equal(doc.Absent, []string{"ai.plume.app.dev"}) {
		t.Fatalf("两处来源的结果都应记下：%+v", doc)
	}
}

// 密文损坏：找回后仍解不开，照旧按读不出保护、保存设置不删，读取也不出错。
func TestCorruptedCiphertextStaysProtectedAfterRecovery(t *testing.T) {
	f := newLegacyFixture(t)
	main := seedUpgrader(t, f)
	creds := readCredentials(t, f.dir)
	creds[ProviderSecretID("broken")] = ProviderPrefix + "not-base64!!"
	creds[ProviderSecretID("tampered")] = sealProviderWith(t, randomKey(t), "sk-from-elsewhere")
	writeCredentials(t, f.dir, creds)
	f.install()
	RecoverLegacyKeys(f.dir)

	tracker := NewProviderKeyTracker(New(f.dir))
	keys, err := tracker.Hydrate([]string{"anthropic", "openai", "broken", "tampered"})
	if !errors.Is(err, ErrSecretUndecryptable) || keys["openai"] != "sk-oai-0311" || !tracker.Unreadable("broken") || !tracker.Unreadable("tampered") {
		t.Fatalf("找回能解开的，损坏的继续保护：%v %v", keys, err)
	}
	if err := tracker.Save(map[string]string{"anthropic": "sk-ant-old", "openai": "sk-oai-0311", "broken": "", "tampered": ""}); err != nil {
		t.Fatal(err)
	}
	after := readCredentials(t, f.dir)
	if after[ProviderSecretID("broken")] != creds[ProviderSecretID("broken")] || after[ProviderSecretID("tampered")] != creds[ProviderSecretID("tampered")] {
		t.Fatal("解不开的密文一律不删、不改")
	}
	if !sealedWith(t, main, after[ProviderSecretID("openai")]) {
		t.Fatal("找回的 Key 应已改用 vault.key 加密")
	}
}

// 迁移中途失败：数据目录一时写不进去，迁移前备份和改写都不做，原文件一字不动，旧密文照样能用记下的旧主密钥解开；
// 写得进去后下次读取再迁。找回记录也没写成时，这次找回的旧主密钥本进程照样能用，下次「找回」会再读一次。
func TestMigrationFailureKeepsBothCopies(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("要靠目录只读模拟写入失败")
	}
	f := newLegacyFixture(t)
	main := seedUpgrader(t, f)
	before, _ := os.ReadFile(filepath.Join(f.dir, "credentials.json"))
	f.install()
	if out := RecoverLegacyKeys(f.dir); out.Found != 1 || out.SaveErr != nil {
		t.Fatalf("应找回一把：%+v", out)
	}
	if err := os.Chmod(f.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.dir, 0o700) })

	secrets, err := New(f.dir).Secrets()
	if err != nil || secrets[ProviderSecretID("openai")] != "sk-oai-0311" {
		t.Fatalf("改写不了 credentials.json 时仍应读出找回的 Key：%v %v", secrets, err)
	}
	if now, _ := os.ReadFile(filepath.Join(f.dir, "credentials.json")); !bytes.Equal(now, before) {
		t.Fatal("备份写不进去时不能改写原文件")
	}
	if len(preRecoveryBackups(t, f.dir)) != 0 {
		t.Fatal("目录只读时不该留下半份备份")
	}

	if err := os.Chmod(f.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if secrets, err := New(f.dir).Secrets(); err != nil || secrets[ProviderSecretID("openai")] != "sk-oai-0311" {
		t.Fatalf("恢复写入后应照常读出：%v %v", secrets, err)
	}
	if len(preRecoveryBackups(t, f.dir)) != 1 || !sealedWith(t, main, readCredentials(t, f.dir)[ProviderSecretID("openai")]) {
		t.Fatal("恢复写入后应先备份再迁移")
	}
}

// 找回记录写不进数据目录（磁盘满了、没有写入权限）：这次读到的旧主密钥先不拿来解密、数据一处都不改，
// 要是先拿来用，这次能解开、重启后又解不开，用户会以为找回了，其实没有。处理好后再点「找回」只重试写盘，不再读凭据库。
func TestRecoverySaveFailureChangesNothingAndRetriesWithoutRereading(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("要靠目录只读模拟写入失败")
	}
	f := newLegacyFixture(t)
	seedUpgrader(t, f)
	before, _ := os.ReadFile(filepath.Join(f.dir, "credentials.json"))
	f.install()
	if err := os.Chmod(f.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.dir, 0o700) })

	out := RecoverLegacyKeys(f.dir)
	if out.Found != 0 || out.Held || out.SaveErr == nil || out.ReadErr != nil || f.calls != 1 {
		t.Fatalf("记录写不进去应报写盘错误，且不留用这把旧主密钥：%+v calls=%d", out, f.calls)
	}
	secrets, err := New(f.dir).Secrets()
	if err == nil && secrets[ProviderSecretID("openai")] != "" {
		t.Fatal("没记下来的旧主密钥不能拿来解密")
	}
	if now, _ := os.ReadFile(filepath.Join(f.dir, "credentials.json")); !bytes.Equal(now, before) {
		t.Fatal("写盘失败时不能改写原文件")
	}
	if !LegacyRecoverable(f.dir) {
		t.Fatal("记录没写成，应还能再点「找回」")
	}

	if err := os.Chmod(f.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if out := RecoverLegacyKeys(f.dir); out.Found != 1 || !out.Held || out.SaveErr != nil || f.calls != 1 {
		t.Fatalf("处理好后再点「找回」应直接记下上次读到的旧主密钥，不再读凭据库：%+v calls=%d", out, f.calls)
	}
	if LegacyRecoverable(f.dir) {
		t.Fatal("记下来以后不该再提示「找回」")
	}
	if secrets, err := New(f.dir).Secrets(); err != nil || secrets[ProviderSecretID("openai")] != "sk-oai-0311" {
		t.Fatalf("重试找回后应读出：%v %v", secrets, err)
	}
}

// 保存设置时遇到旧主密钥加密、明文没变的条目，也要先备份再改用 vault.key 重写。
func TestPutSecretsMigratesUnchangedLegacyEntryWithBackup(t *testing.T) {
	f := newLegacyFixture(t)
	main := seedUpgrader(t, f)
	f.install()
	RecoverLegacyKeys(f.dir)
	if err := New(f.dir).PutSecrets(map[string]string{ProviderSecretID("openai"): "sk-oai-0311"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(preRecoveryBackups(t, f.dir)) != 1 {
		t.Fatal("改写旧主密钥加密的条目前应先备份")
	}
	if !sealedWith(t, main, readCredentials(t, f.dir)[ProviderSecretID("openai")]) {
		t.Fatal("明文没变的旧条目也应改用 vault.key 重写")
	}
}

// vault.legacy.json 内容坏了（不是 JSON，或记着「已找回」、主密钥却不是 32 字节十六进制）：原样改名另存一份留给人工排查，
// 从空记录重新找回，不会卡死在「找回」上，也不会把来源当成已找回而不再去读。
func TestCorruptLegacyStateIsSetAsideAndRecoveryProceeds(t *testing.T) {
	for _, broken := range []string{"{broken", `{"found":["ai.plume.app"],"keys":["bad"]}`} {
		f := newLegacyFixture(t)
		seedUpgrader(t, f)
		statePath := filepath.Join(f.dir, legacyStateFileName)
		if err := os.WriteFile(statePath, []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		f.install()
		if !LegacyRecoverable(f.dir) {
			t.Fatalf("记录坏了（%s）应仍可以找回", broken)
		}
		out := RecoverLegacyKeys(f.dir)
		if out.Found != 1 || out.SaveErr != nil || f.calls != 1 {
			t.Fatalf("坏记录（%s）另存后应照常找回：%+v calls=%d", broken, out, f.calls)
		}
		aside, _ := filepath.Glob(statePath + ".broken-*")
		if len(aside) != 1 {
			t.Fatalf("坏记录应原样另存一份：%v", aside)
		}
		if raw, _ := os.ReadFile(aside[0]); string(raw) != broken {
			t.Fatal("另存的坏记录应保持原样")
		}
		if doc := readLegacyState(t, f.dir); len(doc.Keys) != 1 {
			t.Fatalf("应写下新的找回记录：%+v", doc)
		}
	}
}

// vault.legacy.json 一时读不出（权限不对）：不读凭据库、不覆写它；修好后不用重启，再点「找回」就重读。
func TestUnreadableLegacyStateBlocksRecoveryUntilFixed(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("要靠文件权限模拟读不出")
	}
	f := newLegacyFixture(t)
	seedUpgrader(t, f)
	statePath := filepath.Join(f.dir, legacyStateFileName)
	if err := os.WriteFile(statePath, []byte(`{"absent":["ai.plume.app.dev"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(statePath, 0); err != nil {
		t.Fatal(err)
	}
	f.install()
	out := RecoverLegacyKeys(f.dir)
	if out.SaveErr == nil || out.Found != 0 || f.calls != 0 {
		t.Fatalf("记录读不出时应报错且不读凭据库：%+v calls=%d", out, f.calls)
	}
	if err := os.Chmod(statePath, 0o600); err != nil {
		t.Fatal(err)
	}
	if out := RecoverLegacyKeys(f.dir); out.Found != 1 || out.SaveErr != nil || f.calls != 1 {
		t.Fatalf("修好权限后再点「找回」应重读：%+v calls=%d", out, f.calls)
	}
	if doc := readLegacyState(t, f.dir); !slices.Equal(doc.Absent, []string{"ai.plume.app.dev"}) {
		t.Fatalf("原记录里的结果应保留：%+v", doc)
	}
}
