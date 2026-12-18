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

// legacyFixture 模拟 v0.3.11：旧主密钥只在系统钥匙串里，来源按账户名返回十六进制原文，并记下被问了几次。
type legacyFixture struct {
	dir   string
	key   []byte
	calls int
}

func newLegacyFixture(t *testing.T) *legacyFixture {
	t.Helper()
	f := &legacyFixture{dir: t.TempDir(), key: make([]byte, KeyBytes)}
	if _, err := rand.Read(f.key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { SetLegacyKeySources() })
	return f
}

// install 模拟一次进程启动注册钥匙串来源（进程内状态随之清空）；deny 为真时模拟用户拒绝授权。
func (f *legacyFixture) install(deny bool) {
	SetLegacyKeySources(LegacyKeySource{Name: "keychain", Read: func(account string) []byte {
		f.calls++
		if deny || account != LegacyAccount(f.dir) {
			return nil
		}
		return []byte(hex.EncodeToString(f.key) + "\n")
	}})
}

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

// 升级用户的盘面：原 Key 用 vault.key 加密，v0.3.11 里新填的 openai 用钥匙串主密钥加密；返回 vault.key 原文。
func seedUpgrader(t *testing.T, f *legacyFixture) []byte {
	t.Helper()
	v := New(f.dir)
	if err := v.PutSecrets(map[string]string{ProviderSecretID("anthropic"): "sk-ant-old"}, nil); err != nil {
		t.Fatal(err)
	}
	main, err := os.ReadFile(v.KeyFile())
	if err != nil {
		t.Fatal(err)
	}
	creds := readCredentials(t, f.dir)
	creds[ProviderSecretID("openai")] = sealProviderWith(t, f.key, "sk-oai-0311")
	writeCredentials(t, f.dir, creds)
	return main
}

// v0.3.11 全新安装：盘上没有 vault.key，所有密文都是钥匙串里那把主密钥加密的。升级后直接把它定为 vault.key，Key 和插件密文都能读，钥匙串只问一次。
func TestLegacyKeyBecomesVaultKeyForFreshV0311Install(t *testing.T) {
	f := newLegacyFixture(t)
	writeCredentials(t, f.dir, map[string]string{
		ProviderSecretID("anthropic"): sealProviderWith(t, f.key, "sk-ant-0311"),
		ProviderSecretID("openai"):    sealProviderWith(t, f.key, "sk-oai-0311"),
	})
	sshSealed := sealPluginWith(t, f.key, "plume.ssh", `{"hosts":[]}`)
	f.install(false)

	keys, err := NewProviderKeyTracker(New(f.dir)).Hydrate([]string{"anthropic", "openai"})
	if err != nil || keys["anthropic"] != "sk-ant-0311" || keys["openai"] != "sk-oai-0311" {
		t.Fatalf("v0.3.11 全新安装的 Key 应全部找回，keys=%v err=%v", keys, err)
	}
	if got, err := os.ReadFile(filepath.Join(f.dir, "vault.key")); err != nil || !bytes.Equal(got, f.key) {
		t.Fatalf("应把钥匙串里的旧主密钥定为 vault.key，err=%v", err)
	}
	plain, ok, stale, err := New(f.dir).PluginSecrets("plume.ssh").UnsealMigrating(sshSealed)
	if err != nil || !ok || stale || plain != `{"hosts":[]}` {
		t.Fatalf("定为 vault.key 后插件密文直接用主密钥解开，不算旧密文：plain=%q ok=%v stale=%v err=%v", plain, ok, stale, err)
	}
	if f.calls != 1 {
		t.Fatalf("钥匙串只应问一次，实际 %d 次", f.calls)
	}

	// 重启后一切直接用 vault.key 解开，不再碰钥匙串。
	f.install(false)
	if got, err := New(f.dir).Secrets(); err != nil || got[ProviderSecretID("openai")] != "sk-oai-0311" {
		t.Fatalf("重启后应直接用 vault.key 读出，got=%v err=%v", got, err)
	}
	if f.calls != 1 {
		t.Fatalf("重启后不应再问钥匙串，实际 %d 次", f.calls)
	}
}

// 升级用户：两种主密钥写下的 Key 都读出，v0.3.11 写下的立刻用 vault.key 重写；旧主密钥记进 vault.legacy.json，
// 重启后网页搜索、MCP 这类还没重写的插件密文直接用它解开，不必再问钥匙串。
func TestLegacyKeyMigratesSecretsWrittenDuringV0311(t *testing.T) {
	f := newLegacyFixture(t)
	main := seedUpgrader(t, f)
	webSealed := sealPluginWith(t, f.key, "plume.web", "tavily-0311")
	f.install(false)

	tracker := NewProviderKeyTracker(New(f.dir))
	keys, err := tracker.Hydrate([]string{"anthropic", "openai"})
	if err != nil || keys["anthropic"] != "sk-ant-old" || keys["openai"] != "sk-oai-0311" || tracker.HasUnreadable() {
		t.Fatalf("两种主密钥写下的 Key 都应读出且没有不可读项，keys=%v err=%v", keys, err)
	}
	body := strings.TrimPrefix(readCredentials(t, f.dir)[ProviderSecretID("openai")], ProviderPrefix)
	if plain, ok := unsealEncoded(main, body); !ok || plain != "sk-oai-0311" {
		t.Fatal("v0.3.11 写下的 Key 读出后应立刻用 vault.key 重新加密写回")
	}
	doc := readLegacyState(t, f.dir)
	if !slices.Equal(doc.Keys, []string{hex.EncodeToString(f.key)}) || !slices.Equal(doc.Asked, []string{"keychain"}) {
		t.Fatalf("应记下找回的旧主密钥和已问过的来源，got=%+v", doc)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(f.dir, legacyStateFileName)); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("旧主密钥文件应为 0600，info=%v err=%v", info, err)
		}
	}
	if f.calls != 1 {
		t.Fatalf("钥匙串只应问一次，实际 %d 次", f.calls)
	}

	// 重启：插件旧密文直接用记下的旧主密钥解开，并提示调用方重写。
	f.install(false)
	pv := New(f.dir).PluginSecrets("plume.web")
	plain, ok, stale, err := pv.UnsealMigrating(webSealed)
	if err != nil || !ok || !stale || plain != "tavily-0311" {
		t.Fatalf("插件旧密文应能解开并标记待重写：plain=%q ok=%v stale=%v err=%v", plain, ok, stale, err)
	}
	resealed, err := pv.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, stale, err := pv.UnsealMigrating(resealed); err != nil || !ok || stale {
		t.Fatalf("重写后应由主密钥解开：ok=%v stale=%v err=%v", ok, stale, err)
	}
	if f.calls != 1 {
		t.Fatalf("记下旧主密钥后不应再问钥匙串，实际 %d 次", f.calls)
	}
}

// 所有密文都能用 vault.key 解开时（v0.3.10 直接升级、或在 v0.3.11 里什么都没存）绝不碰钥匙串，免得平白弹授权框。
func TestLegacyKeyNeverRequestedWhenVaultKeyDecryptsEverything(t *testing.T) {
	f := newLegacyFixture(t)
	v := New(f.dir)
	if err := v.PutSecrets(map[string]string{ProviderSecretID("anthropic"): "sk-ant"}, nil); err != nil {
		t.Fatal(err)
	}
	sealed, err := v.PluginSecrets("plume.ssh").Seal("hosts")
	if err != nil {
		t.Fatal(err)
	}
	f.install(false)
	if _, err := NewProviderKeyTracker(New(f.dir)).Hydrate([]string{"anthropic"}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := New(f.dir).PluginSecrets("plume.ssh").Unseal(sealed); err != nil || !ok {
		t.Fatalf("插件密文应直接解开，ok=%v err=%v", ok, err)
	}
	if f.calls != 0 {
		t.Fatalf("不需要旧主密钥时不应问钥匙串，实际 %d 次", f.calls)
	}
	if _, err := os.Stat(filepath.Join(f.dir, legacyStateFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("没问过钥匙串时不应写 %s，err=%v", legacyStateFileName, err)
	}
}

// 用户拒绝钥匙串授权：退回不可读保护，保存其他设置不删密文；之后无论同一进程还是重启都不再弹授权框。
func TestLegacyKeyDeniedKeepsUndecryptableProtectionAndIsNotAskedAgain(t *testing.T) {
	f := newLegacyFixture(t)
	seedUpgrader(t, f)
	f.install(true)

	tracker := NewProviderKeyTracker(New(f.dir))
	for range 2 {
		keys, err := tracker.Hydrate([]string{"anthropic", "openai"})
		if !errors.Is(err, ErrSecretUndecryptable) || keys["anthropic"] != "sk-ant-old" || !tracker.Unreadable("openai") {
			t.Fatalf("拒绝授权后应保护读不出的 openai，keys=%v err=%v", keys, err)
		}
	}
	if err := tracker.Save(map[string]string{"anthropic": "sk-ant-old", "openai": ""}); err != nil {
		t.Fatal(err)
	}
	if _, ok := readCredentials(t, f.dir)[ProviderSecretID("openai")]; !ok {
		t.Fatal("拒绝授权后保存其他设置不能删掉读不出的密文")
	}

	f.install(true)
	if _, err := NewProviderKeyTracker(New(f.dir)).Hydrate([]string{"anthropic", "openai"}); !errors.Is(err, ErrSecretUndecryptable) {
		t.Fatalf("重启后仍应按不可读保护，err=%v", err)
	}
	if f.calls != 1 {
		t.Fatalf("拒绝过就不该再问，实际问了 %d 次", f.calls)
	}
}

// 明文没变的 v0.3.11 条目在保存时也要用 vault.key 重写，否则迁移永远完不成。
func TestPutSecretsResealsLegacyEntryEvenIfUnchanged(t *testing.T) {
	f := newLegacyFixture(t)
	main := seedUpgrader(t, f)
	f.install(false)

	if err := New(f.dir).PutSecrets(map[string]string{ProviderSecretID("openai"): "sk-oai-0311"}, nil); err != nil {
		t.Fatal(err)
	}
	body := strings.TrimPrefix(readCredentials(t, f.dir)[ProviderSecretID("openai")], ProviderPrefix)
	if plain, ok := unsealEncoded(main, body); !ok || plain != "sk-oai-0311" {
		t.Fatal("明文没变的旧条目也应改用 vault.key 加密")
	}
}

// vault.legacy.json 坏了也照样找回，但不覆写它，免得冲掉里面可能还有用的旧主密钥。
func TestLegacyKeyBrokenStateFileIsLeftUntouched(t *testing.T) {
	f := newLegacyFixture(t)
	seedUpgrader(t, f)
	statePath := filepath.Join(f.dir, legacyStateFileName)
	if err := os.WriteFile(statePath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.install(false)

	keys, err := NewProviderKeyTracker(New(f.dir)).Hydrate([]string{"anthropic", "openai"})
	if err != nil || keys["openai"] != "sk-oai-0311" {
		t.Fatalf("状态文件坏了也应从钥匙串找回，keys=%v err=%v", keys, err)
	}
	if raw, err := os.ReadFile(statePath); err != nil || string(raw) != "{" {
		t.Fatalf("不应覆写读不懂的状态文件，got=%q err=%v", raw, err)
	}
}
