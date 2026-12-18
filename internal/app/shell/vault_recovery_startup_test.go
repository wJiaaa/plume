// vault_recovery_startup_test.go 按真实启动顺序验证 v0.3.11 找回说明弹窗：设置没打开也要在主窗弹出，启动时不读系统凭据库；
// 首次欢迎引导还开着时先不弹，引导走完再弹，免得两层弹窗叠在一起、Esc 漏到引导下面。
// 测试只用假凭据库和临时目录，不碰真实钥匙串与真实数据目录。
package shell

import (
	"encoding/hex"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"

	deskonboarding "plume/internal/app/desktop/onboarding"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/vault"
)

func startupVaultProvider(id, name, key string) llm.ProviderConfig {
	return llm.ProviderConfig{
		ID: id, Name: name, API: llm.APIOpenAIChat, BaseURL: "https://" + id + ".example.com/v1", Enabled: true, APIKey: key,
		Models: []llm.ProviderModel{{ModelID: "m-" + id, Name: "M " + id, ContextWindow: 128000, MaxOutputTokens: 8192}},
	}
}

// seedV0311Key 存两家供应商，再把第二家的密文换成另一把主密钥加密的版本，模拟 v0.3.11 用系统凭据库里的主密钥存下的 Key。
// 返回那把主密钥，交给假凭据库。
func seedV0311Key(t *testing.T, dataDir string) []byte {
	t.Helper()
	if err := providers.NewStore(dataDir).Save([]llm.ProviderConfig{
		startupVaultProvider("prov-1", "OpenAI Custom", "sk-one"),
		startupVaultProvider("prov-2", "Anthropic Custom", "sk-two"),
	}); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := providers.NewStore(other).Save([]llm.ProviderConfig{startupVaultProvider("prov-2", "Anthropic Custom", "sk-two")}); err != nil {
		t.Fatal(err)
	}
	read := func(dir string) map[string]map[string]string {
		raw, err := os.ReadFile(filepath.Join(dir, "credentials.json"))
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]map[string]string
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	doc := read(dataDir)
	doc["secrets"]["provider:prov-2"] = read(other)["secrets"]["provider:prov-2"]
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "credentials.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(filepath.Join(other, "vault.key"))
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// installStartupKeychain 换上假的系统凭据库并记下一共读了几次；钥匙串在后台协程里读，计数用原子量。
func installStartupKeychain(t *testing.T, dataDir string, master []byte) *atomic.Int32 {
	t.Helper()
	calls := &atomic.Int32{}
	vault.SetLegacyKeySources(vault.LegacyKeySource{Name: "ai.plume.app", Read: func(account string) ([]byte, error) {
		calls.Add(1)
		if account != vault.LegacyAccount(dataDir) {
			return nil, vault.ErrLegacyKeyAbsent
		}
		return []byte(hex.EncodeToString(master)), nil
	}})
	t.Cleanup(func() { vault.SetLegacyKeySources() })
	return calls
}

// bootV0311Harness 建好主壳、放进 v0.3.11 存下的 Key，返回夹具、假凭据库计数与这家 Key 在提示里的写法；还没走启动加载。
func bootV0311Harness(t *testing.T) (*harness, *atomic.Int32, locales.Messages, string) {
	t.Helper()
	h := newHarness(t)
	h.tester.SetLocale("zh-Hans")
	m := locales.In("zh-Hans")
	calls := installStartupKeychain(t, h.app.DataDir, seedV0311Key(t, h.app.DataDir))
	h.tester.Frame()
	return h, calls, m, m.VaultRecoveryKeyOf("Anthropic Custom")
}

// 设置没打开时，启动就在主窗弹出找回说明，不读钥匙串；点「找回」才读一次，Key 回来后弹窗撤掉、点名提示，且没有 SSH 的误报。
func TestVaultRecoveryDialogShowsAtStartupWithSettingsClosed(t *testing.T) {
	h, calls, m, items := bootV0311Harness(t)
	h.app.bootProviders()
	h.tester.Frame()

	if h.app.Settings.SettingsOpen {
		t.Fatal("前提：设置页没打开")
	}
	for _, want := range []string{m.VaultRecoveryTitle(), m.VaultRecoveryDetail(setproviders.VaultRecoveryStoreName(m), items), m.VaultRecoveryAction()} {
		if !h.tester.HasText(want) {
			t.Fatalf("设置没打开时主窗也应弹出找回说明，缺少 %q，texts=%q", want, h.tester.Texts())
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("启动时不应读钥匙串，实际 %d 次", n)
	}
	if h.tester.HasText(m.VaultRecoveryNotice()) {
		t.Fatal("说明弹窗开着时，主窗提示条不应重复说同一件事")
	}

	if err := h.tester.Click(m.VaultRecoveryAction()); err != nil {
		t.Fatalf("点「找回」失败：%v", err)
	}
	h.applyUntil("找回结果", func() bool { return !setproviders.VaultRecoveryDialogOpen(&h.app.settings.providers) })
	if n := calls.Load(); n != 1 {
		t.Fatalf("点一次「找回」只读一次钥匙串，实际 %d 次", n)
	}
	if store := setproviders.EnsureProviderStore(&h.app.App); store == nil || store.KeyUnreadable("prov-2") {
		t.Fatal("找回后这家的 Key 应能读出")
	}
	if h.tester.HasText(m.VaultRecoveryTitle()) {
		t.Fatalf("找回后弹窗应撤掉，texts=%q", h.tester.Texts())
	}
	if !h.tester.HasText(m.VaultRecoveryDone(items)) {
		t.Fatalf("应点名提示找回了哪家的 Key，texts=%q", h.tester.Texts())
	}
	for _, wrong := range []string{m.VaultRecoverySSHReadFailed(), m.VaultRecoverySSHSaveFailed()} {
		if h.tester.HasText(wrong) {
			t.Fatalf("没有挪旁的 SSH 主机库时不应提示 SSH 出错：%q", wrong)
		}
	}
}

// 点「稍后」：说明弹窗关掉、不读钥匙串，主窗提示条这时才出来作提醒，指去「设置 › 模型」点「找回」。
func TestVaultRecoveryLaterShowsReminder(t *testing.T) {
	h, calls, m, _ := bootV0311Harness(t)
	h.app.bootProviders()
	h.tester.Frame()
	if err := h.tester.Click(m.VaultRecoveryLater()); err != nil {
		t.Fatalf("点「稍后」失败：%v", err)
	}
	h.settle()
	if h.tester.HasText(m.VaultRecoveryTitle()) || !h.tester.HasText(m.VaultRecoveryNotice()) {
		t.Fatalf("点「稍后」后弹窗应关掉、主窗提示条作提醒，texts=%q", h.tester.Texts())
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("点「稍后」不应读钥匙串，实际 %d 次", n)
	}
	if !h.app.Prefs.VaultRecoveryPrompted {
		t.Fatal("点「稍后」后应记下已经问过，下次启动不再自动弹")
	}
}

// 首次启动先弹欢迎引导：引导开着时找回说明先不画出来，引导走完再弹，期间也不读钥匙串。
func TestVaultRecoveryDialogWaitsForOnboarding(t *testing.T) {
	h, calls, m, _ := bootV0311Harness(t)
	// 与 run.go 同序：要展示欢迎引导时先标记打开，再加载供应商、做找回检查。
	deskonboarding.Open(&h.app.desktop.onboarding, &h.app.onboarding, h.now())
	h.app.bootProviders()
	h.tester.Frame()

	if !setproviders.VaultRecoveryDialogOpen(&h.app.settings.providers) {
		t.Fatal("找回检查应已记下要弹说明")
	}
	if h.tester.HasText(m.VaultRecoveryTitle()) {
		t.Fatal("欢迎引导开着时不应把找回说明叠在上面")
	}

	h.app.onboarding.Slide.TriggerAutoSlide(h.now())
	for range 260 {
		h.tester.Advance(25 * time.Millisecond)
		h.tester.Frame()
		if !deskonboarding.IsActive(&h.app.desktop.onboarding, &h.app.onboarding) {
			break
		}
	}
	if deskonboarding.IsActive(&h.app.desktop.onboarding, &h.app.onboarding) {
		t.Fatal("欢迎引导应已走完")
	}
	h.settle()
	if !h.tester.HasText(m.VaultRecoveryTitle()) {
		t.Fatalf("引导走完后应弹出找回说明，texts=%q", h.tester.Texts())
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("没点「找回」前不应读钥匙串，实际 %d 次", n)
	}
}

// TestGenerateVaultRecoveryShots 仅在设置 PLUME_WRITE_VAULT_RECOVERY_SHOTS 时，输出找回说明弹窗与「设置 › 模型」横幅的浅色、深色真渲染图，供视觉验收。
func TestGenerateVaultRecoveryShots(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("PLUME_WRITE_VAULT_RECOVERY_SHOTS"))
	if outDir == "" {
		t.Skip("仅在设置 PLUME_WRITE_VAULT_RECOVERY_SHOTS 时输出找回弹窗与横幅截图")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// later 为真时先点「稍后」；banner 为真时再打开「设置 › 模型」。
	capture := func(name string, dark, later, banner bool) {
		h, _, m, _ := bootV0311Harness(t)
		if dark {
			h.app.Prefs.Theme = string(mygo.ThemeDark)
			h.tester.SetDark(true)
		}
		h.app.bootProviders()
		h.settle()
		if later {
			if err := h.tester.Click(m.VaultRecoveryLater()); err != nil {
				t.Fatalf("点「稍后」失败：%v", err)
			}
			h.settle()
		}
		if banner {
			// 选中读不出 Key 的那家，横幅与输入框占位同框。
			h.app.Settings.SettingsOpen = true
			h.app.Settings.SettingsSection = state.SecModels
			h.app.Settings.SettingsModels.SelectedID = "prov-2"
			h.app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			h.settle()
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tester.Image()); err != nil {
			t.Fatal(err)
		}
	}
	capture("vault-recovery-dialog-light.png", false, false, false)
	capture("vault-recovery-dialog-dark.png", true, false, false)
	capture("vault-recovery-later-light.png", false, true, false)
	capture("vault-recovery-later-dark.png", true, true, false)
	capture("vault-recovery-banner-light.png", false, true, true)
	capture("vault-recovery-banner-dark.png", true, true, true)
}
