// settings_models_recovery_test.go 验证找回 v0.3.11 旧主密钥的界面流程（只用假钥匙串与临时数据目录）：启动只弹一次说明弹窗、不读钥匙串；
// 点「找回」才读，找回后点名提示、撤掉横幅与主窗提示，下次启动不再问也不再读；拒绝授权时数据原样、横幅留着「找回」可再试；
// 选「稍后」后不再自动弹；只有 SSH 主机库待找回时也点名说清；SSH 主机库没能写回时说清原因，处理好后再点「找回」就写回。
package models

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/vault"
)

// fakeKeychain 是假的系统凭据库：reply 决定这次读到什么，calls 记一共读了几次。
type fakeKeychain struct {
	calls int
	reply func() ([]byte, error)
}

func installFakeKeychain(t *testing.T, dataDir string, master []byte) *fakeKeychain {
	t.Helper()
	kc := &fakeKeychain{}
	kc.allow(master)
	vault.SetLegacyKeySources(vault.LegacyKeySource{Name: "ai.plume.app", Read: func(account string) ([]byte, error) {
		kc.calls++
		if account != vault.LegacyAccount(dataDir) {
			return nil, vault.ErrLegacyKeyAbsent
		}
		return kc.reply()
	}})
	t.Cleanup(func() { vault.SetLegacyKeySources() })
	return kc
}

func (kc *fakeKeychain) allow(master []byte) {
	kc.reply = func() ([]byte, error) { return []byte(hex.EncodeToString(master)), nil }
}

func (kc *fakeKeychain) deny() {
	kc.reply = func() ([]byte, error) { return nil, errors.New("keychain: read: user canceled (OSStatus -128)") }
}

// recoveryHarness 模拟一次启动：加载供应商、做找回检查，界面挂上模型设置页与全局浮层；后台读完钥匙串投递回主线程的回调先排队，由 settle 执行。
type recoveryHarness struct {
	app    *state.App
	host   *Host
	tester *ui.Tester
	posted chan func()
	m      locales.Messages
}

func bootRecoveryHarness(t *testing.T, dataDir string, prefs state.Preferences, ssh setproviders.SSHRecovery) *recoveryHarness {
	t.Helper()
	h := &recoveryHarness{posted: make(chan func(), 4), m: locales.In("zh-Hans")}
	h.app = &state.App{DataDir: dataDir, RT: &state.Runtime{}, Prefs: prefs}
	h.app.Settings.SettingsOpen = true
	h.app.Settings.SettingsSection = state.SecModels
	h.app.RT.BindDispatch(func(fn func()) { h.posted <- fn })
	h.host = &Host{Providers: &setproviders.Host{NotifyPopoutWindows: func() {}, SSHRecovery: ssh}}
	// 先建测试器再启动：新测试器会清掉上一个测试切换的界面语言，主窗提示要和之后比对的文案用同一种语言生成。
	h.tester = ui.NewTester(func() {
		BuildModelsPage(h.app, h.host, h.m)
		BuildSettingsModelsOverlays(h.app, h.host)
		BuildVaultRecoveryDialog(h.app, h.host)
	}, 1024, 860)
	t.Cleanup(h.tester.Close)
	h.app.ErrorText = setproviders.LoadErrorNotice(h.app, setproviders.BootstrapProvidersAndGateway(h.app, h.host.Providers))
	setproviders.CheckVaultRecovery(h.app, h.host.Providers)
	h.app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
	h.tester.Frame()
	return h
}

func (h *recoveryHarness) click(t *testing.T, label string) {
	t.Helper()
	if err := h.tester.Click(label); err != nil {
		t.Fatalf("点「%s」失败：%v", label, err)
	}
	h.tester.Frame()
}

// settle 等后台读完钥匙串，把投递回主线程的回调执行掉并重绘。回调只经 RT.Dispatch 投递到 posted，没执行前界面状态不会变。
func (h *recoveryHarness) settle(t *testing.T) {
	t.Helper()
	select {
	case fn := <-h.posted:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("后台读钥匙串后没有回到主线程")
	}
	h.tester.Frame()
}

func (h *recoveryHarness) toastTitles() []string {
	var titles []string
	for _, t := range h.app.PendingToasts {
		titles = append(titles, t.Title)
	}
	return titles
}

func (h *recoveryHarness) dialogText(items string) string {
	return h.m.VaultRecoveryDetail(setproviders.VaultRecoveryStoreName(h.m), items)
}

func preRecoveryBackups(t *testing.T, dataDir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dataDir, "credentials.json.pre-recovery-*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

// 第一次启动只弹说明弹窗、不读钥匙串；点「找回」才读一次，Key 回来后点名提示，横幅、主窗提示都撤掉，先备份再改用 vault.key 重新加密；
// 下次启动既不再问，也不再读钥匙串。
func TestVaultRecoveryAsksFirstThenRecoversOnClick(t *testing.T) {
	dataDir := t.TempDir()
	kc := installFakeKeychain(t, dataDir, seedUnreadableKey(t, dataDir))
	h := bootRecoveryHarness(t, dataDir, state.DefaultPreferences(), setproviders.SSHRecovery{})
	items := h.m.VaultRecoveryKeyOf("Anthropic Custom")

	if kc.calls != 0 {
		t.Fatalf("启动时不应读钥匙串，实际 %d 次", kc.calls)
	}
	if h.app.ErrorText != locales.VaultRecoveryNotice() {
		t.Fatalf("主窗应指去「找回」而不是让用户重填，got=%q", h.app.ErrorText)
	}
	for _, want := range []string{h.m.VaultRecoveryTitle(), h.dialogText(items), setproviders.VaultRecoveryHint(h.m), h.m.VaultRecoveryLaterHint(), h.m.VaultRecoveryBanner(items)} {
		if !h.tester.HasText(want) {
			t.Fatalf("说明弹窗与横幅缺少 %q，texts=%q", want, h.tester.Texts())
		}
	}

	h.click(t, h.m.VaultRecoveryAction())
	if !h.tester.HasText(h.m.VaultRecoveryBusy()) || !h.app.Prefs.VaultRecoveryPrompted {
		t.Fatalf("读钥匙串期间应显示正在找回并记下已经问过，texts=%q", h.tester.Texts())
	}
	_ = h.tester.Click(h.m.VaultRecoveryLater())
	h.tester.Frame()
	if !setproviders.VaultRecoveryDialogOpen(h.host.Providers) || !h.tester.HasText(h.m.VaultRecoveryTitle()) {
		t.Fatal("授权框还没答完时点「稍后」不应关掉弹窗")
	}
	h.settle(t)
	if kc.calls != 1 {
		t.Fatalf("点一次「找回」只读一次钥匙串，实际 %d 次", kc.calls)
	}
	if got := h.toastTitles(); !slices.Contains(got, h.m.VaultRecoveryDone(items)) {
		t.Fatalf("应点名提示找回了哪家的 Key，toasts=%q", got)
	}
	if h.tester.HasText(h.m.VaultRecoveryTitle()) || h.tester.HasText(h.m.VaultRecoveryBanner(items)) || h.app.ErrorText != "" {
		t.Fatalf("找回后弹窗、横幅与主窗提示都应撤掉，error=%q texts=%q", h.app.ErrorText, h.tester.Texts())
	}
	if store := setproviders.EnsureProviderStore(h.app); store == nil || store.KeyUnreadable("prov-2") {
		t.Fatal("找回后这家的 Key 应能读出")
	}
	if len(preRecoveryBackups(t, dataDir)) != 1 {
		t.Fatal("改用 vault.key 重新加密前应先备份 credentials.json")
	}

	again := bootRecoveryHarness(t, dataDir, h.app.Prefs, setproviders.SSHRecovery{})
	if kc.calls != 1 || setproviders.VaultRecoveryDialogOpen(again.host.Providers) || again.app.ErrorText != "" {
		t.Fatalf("下次启动不应再问、再读钥匙串，calls=%d error=%q", kc.calls, again.app.ErrorText)
	}
}

// 用户在系统授权框里拒绝：说清没读成、哪家的 Key 还没找回，数据原样不动；横幅留着「找回」，再点允许后就找回来。
func TestVaultRecoveryDeniedKeepsDataAndCanRetry(t *testing.T) {
	dataDir := t.TempDir()
	master := seedUnreadableKey(t, dataDir)
	kc := installFakeKeychain(t, dataDir, master)
	kc.deny()
	creds := filepath.Join(dataDir, "credentials.json")
	before, err := os.ReadFile(creds)
	if err != nil {
		t.Fatal(err)
	}
	h := bootRecoveryHarness(t, dataDir, state.DefaultPreferences(), setproviders.SSHRecovery{})
	items := h.m.VaultRecoveryKeyOf("Anthropic Custom")

	h.click(t, h.m.VaultRecoveryAction())
	h.settle(t)
	store := setproviders.VaultRecoveryStoreName(h.m)
	reason := h.m.VaultRecoveryReasonMac()
	if !strings.Contains(store, "钥匙串") {
		reason = map[bool]string{true: h.m.VaultRecoveryReasonWindows(), false: h.m.VaultRecoveryReasonLinux()}[strings.Contains(store, "Windows")]
	}
	if got := h.toastTitles(); !slices.Contains(got, h.m.VaultRecoveryFailed(store, reason, items)) {
		t.Fatalf("拒绝授权应说清没读成、哪家的 Key 还没找回，toasts=%q", got)
	}
	after, err := os.ReadFile(creds)
	if err != nil || string(after) != string(before) || len(preRecoveryBackups(t, dataDir)) != 0 {
		t.Fatalf("没找回时 credentials.json 不应被改动，err=%v", err)
	}
	if h.tester.HasText(h.m.VaultRecoveryTitle()) || !h.tester.HasText(h.m.VaultRecoveryBanner(items)) {
		t.Fatalf("弹窗应关上、横幅留着「找回」入口，texts=%q", h.tester.Texts())
	}

	kc.allow(master)
	h.click(t, h.m.VaultRecoveryAction())
	h.settle(t)
	if got := h.toastTitles(); !slices.Contains(got, h.m.VaultRecoveryDone(items)) || kc.calls != 2 {
		t.Fatalf("再点「找回」允许后应找回，calls=%d toasts=%q", kc.calls, got)
	}
}

// 选「稍后」：不读钥匙串、数据原样，横幅留着「找回」；下次启动不再自动弹。钥匙串里根本没有这一条时说清找不回、请重填，以后也不再读。
func TestVaultRecoveryLaterThenAbsent(t *testing.T) {
	dataDir := t.TempDir()
	kc := installFakeKeychain(t, dataDir, seedUnreadableKey(t, dataDir))
	kc.reply = func() ([]byte, error) { return nil, vault.ErrLegacyKeyAbsent }
	h := bootRecoveryHarness(t, dataDir, state.DefaultPreferences(), setproviders.SSHRecovery{})
	items := h.m.VaultRecoveryKeyOf("Anthropic Custom")

	h.click(t, h.m.VaultRecoveryLater())
	if kc.calls != 0 || !h.app.Prefs.VaultRecoveryPrompted || h.tester.HasText(h.m.VaultRecoveryTitle()) || !h.tester.HasText(h.m.VaultRecoveryBanner(items)) {
		t.Fatalf("「稍后」应关弹窗、不读钥匙串、横幅留着入口，calls=%d texts=%q", kc.calls, h.tester.Texts())
	}
	again := bootRecoveryHarness(t, dataDir, h.app.Prefs, setproviders.SSHRecovery{})
	if setproviders.VaultRecoveryDialogOpen(again.host.Providers) {
		t.Fatal("选过「稍后」后启动不应再自动弹")
	}

	again.click(t, again.m.VaultRecoveryAction())
	again.settle(t)
	store := setproviders.VaultRecoveryStoreName(again.m)
	if got := again.toastTitles(); !slices.Contains(got, again.m.VaultRecoveryAbsent(store, items)) {
		t.Fatalf("钥匙串里没有时应说清找不回、请重填，toasts=%q", got)
	}
	if again.tester.HasText(again.m.VaultRecoveryBanner(items)) || !again.tester.HasText(again.m.ProviderKeysUnreadableBanner("Anthropic Custom")) {
		t.Fatalf("找不回后横幅改为请重填、不再给「找回」，texts=%q", again.tester.Texts())
	}
	if again.app.ErrorText != locales.ProviderKeysUnreadableNotice() {
		t.Fatalf("确定找不回后主窗提示应改说重填，got=%q", again.app.ErrorText)
	}
	third := bootRecoveryHarness(t, dataDir, again.app.Prefs, setproviders.SSHRecovery{})
	if kc.calls != 1 || third.app.ErrorText != locales.ProviderKeysUnreadableNotice() {
		t.Fatalf("确定没有后不再读钥匙串、主窗改说重填，calls=%d error=%q", kc.calls, third.app.ErrorText)
	}
}

// 只有 SSH 主机库待找回：打开时已并回来的主机提示一次；说明弹窗点名几份主机库，找回后说清并回来几台主机。
func TestVaultRecoveryNamesSSHHosts(t *testing.T) {
	dataDir := t.TempDir()
	kc := installFakeKeychain(t, dataDir, make([]byte, vault.KeyBytes))
	locked, merged := 1, 3
	ssh := setproviders.SSHRecovery{
		Locked:     func() int { return locked },
		Retry:      func() setproviders.SSHMerge { locked = 0; return setproviders.SSHMerge{Added: 2, Libraries: 1} },
		TakeMerged: func() (int, int) { n := merged; merged = 0; return n, 0 },
	}
	h := bootRecoveryHarness(t, dataDir, state.DefaultPreferences(), ssh)
	if got := h.toastTitles(); !slices.Contains(got, h.m.VaultRecoveryDone(h.m.VaultRecoverySSHHosts(3))) {
		t.Fatalf("打开时已并回来的主机应提示一次，toasts=%q", got)
	}
	if !h.tester.HasText(h.dialogText(h.m.VaultRecoverySSHLibraries(1))) {
		t.Fatalf("说明弹窗应点名几份 SSH 主机库，texts=%q", h.tester.Texts())
	}
	h.app.PendingToasts = nil
	h.click(t, h.m.VaultRecoveryAction())
	h.settle(t)
	if got := h.toastTitles(); !slices.Contains(got, h.m.VaultRecoveryDone(h.m.VaultRecoverySSHHosts(2))) || kc.calls != 1 {
		t.Fatalf("找回后应说清并回来几台主机，calls=%d toasts=%q", kc.calls, got)
	}
	if h.tester.HasText(h.m.VaultRecoveryBanner(h.m.VaultRecoverySSHLibraries(1))) {
		t.Fatal("主机库都并回来后横幅应撤掉")
	}
}

// SSH 主机库并好了却没能写回（磁盘满了、目录只读）：说清没写回、备份都在；钥匙串已读过也留着「找回」，处理好后再点一次就写回，不再读钥匙串。
func TestVaultRecoverySSHWriteFailureCanRetry(t *testing.T) {
	dataDir := t.TempDir()
	kc := installFakeKeychain(t, dataDir, make([]byte, vault.KeyBytes))
	locked, writable := 1, false
	ssh := setproviders.SSHRecovery{
		Locked: func() int { return locked },
		Retry: func() setproviders.SSHMerge {
			if !writable {
				return setproviders.SSHMerge{Err: errors.New("sshhost: merged hosts not saved: read-only file system"), NotSaved: true}
			}
			locked = 0
			return setproviders.SSHMerge{Added: 2, Updated: 1, Libraries: 1}
		},
	}
	h := bootRecoveryHarness(t, dataDir, state.DefaultPreferences(), ssh)
	libs := h.m.VaultRecoverySSHLibraries(1)
	h.click(t, h.m.VaultRecoveryAction())
	h.settle(t)
	if got := h.toastTitles(); !slices.Equal(got, []string{h.m.VaultRecoverySSHSaveFailed()}) {
		t.Fatalf("没写回时应说清原因与下一步，toasts=%q", got)
	}
	if setproviders.VaultRecoverable(h.app) || !h.tester.HasText(h.m.VaultRecoveryBanner(libs)) {
		t.Fatalf("钥匙串已读过，但主机库没写回时横幅仍应留着「找回」，texts=%q", h.tester.Texts())
	}

	writable = true
	h.app.PendingToasts = nil
	h.click(t, h.m.VaultRecoveryAction())
	h.settle(t)
	want := h.m.VaultRecoveryDone(h.m.VaultRecoveryJoin(h.m.VaultRecoverySSHHosts(2), h.m.VaultRecoverySSHHostsUpdated(1)))
	if got := h.toastTitles(); !slices.Equal(got, []string{want}) || kc.calls != 1 {
		t.Fatalf("再点「找回」应写回且不再读钥匙串，calls=%d toasts=%q", kc.calls, got)
	}
	if h.tester.HasText(h.m.VaultRecoveryBanner(libs)) {
		t.Fatal("写回后横幅应撤掉")
	}
}

// 打开主机库时 SSH 备份并好了却没能写回（数据目录当时只读）、钥匙串也早读过了：启动不弹说明弹窗，但「设置 › 模型」留着「找回」，
// 目录修好后不用重启，点一下就写回并说清并回来几台。
func TestVaultRecoverySSHPendingAtStartupKeepsRecover(t *testing.T) {
	dataDir := t.TempDir()
	locked, pending := 1, true
	ssh := setproviders.SSHRecovery{
		Locked:  func() int { return locked },
		Pending: func() bool { return pending },
		Retry: func() setproviders.SSHMerge {
			locked, pending = 0, false
			return setproviders.SSHMerge{Added: 1, Libraries: 1}
		},
	}
	h := bootRecoveryHarness(t, dataDir, state.DefaultPreferences(), ssh)
	libs := h.m.VaultRecoverySSHLibraries(1)
	if setproviders.VaultRecoveryDialogOpen(h.host.Providers) || !h.tester.HasText(h.m.VaultRecoveryBanner(libs)) {
		t.Fatalf("不该弹读钥匙串的说明弹窗，但横幅应留着「找回」，texts=%q", h.tester.Texts())
	}
	h.click(t, h.m.VaultRecoveryAction())
	h.settle(t)
	if got := h.toastTitles(); !slices.Equal(got, []string{h.m.VaultRecoveryDone(h.m.VaultRecoverySSHHosts(1))}) {
		t.Fatalf("应写回并说清并回来几台，toasts=%q", got)
	}
	if h.tester.HasText(h.m.VaultRecoveryBanner(libs)) {
		t.Fatal("写回后横幅应撤掉")
	}
}

// 找回记录写不进数据目录（目录只读）：点「找回」读了一次钥匙串，但不报已找回、Key 照旧读不出、credentials.json 不动；
// 目录修好后再点，不再读钥匙串，Key 找回来、先备份再改用 vault.key 重新加密，并点名提示。
func TestVaultRecoverySaveFailureThenRetry(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("要靠目录只读模拟写不进去")
	}
	dataDir := t.TempDir()
	kc := installFakeKeychain(t, dataDir, seedUnreadableKey(t, dataDir))
	h := bootRecoveryHarness(t, dataDir, state.DefaultPreferences(), setproviders.SSHRecovery{})
	credPath := filepath.Join(dataDir, "credentials.json")
	before, err := os.ReadFile(credPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dataDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dataDir, 0o700) })

	h.click(t, h.m.VaultRecoveryAction())
	h.settle(t)
	for _, title := range h.toastTitles() {
		if strings.HasPrefix(title, "已找回") {
			t.Errorf("找回记录没写成，不能报已找回：%q", title)
		}
	}
	if store := setproviders.EnsureProviderStore(h.app); store == nil || !store.KeyUnreadable("prov-2") {
		t.Error("没记下来的旧主密钥不能拿来解密，Key 应照旧读不出")
	}
	if now, _ := os.ReadFile(credPath); !bytes.Equal(now, before) {
		t.Error("写不进去时 credentials.json 不能改")
	}

	if err := os.Chmod(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	h.app.PendingToasts = nil
	h.click(t, h.m.VaultRecoveryAction())
	h.settle(t)
	if kc.calls != 1 {
		t.Errorf("目录修好后再点只需把上次读到的记下来，不该再读钥匙串，实际读了 %d 次", kc.calls)
	}
	recovered := false
	for _, title := range h.toastTitles() {
		recovered = recovered || (strings.HasPrefix(title, "已找回") && strings.Contains(title, "Anthropic Custom"))
	}
	if !recovered {
		t.Errorf("再点应点名找回了哪家的 Key，toasts=%q", h.toastTitles())
	}
	if store := setproviders.EnsureProviderStore(h.app); store == nil || store.KeyUnreadable("prov-2") {
		t.Error("再点之后这家的 Key 应能读出")
	}
	if len(preRecoveryBackups(t, dataDir)) != 1 {
		t.Error("改用 vault.key 重新加密前应先备份 credentials.json")
	}
}

// 读完钥匙串、回调已经投递但还没执行时应用开始关闭：回调执行时什么都不做，不重新加载、不弹提示；
// 读钥匙串还没回来时就关闭：读完也不再投递回主线程。
func TestVaultRecoveryDropsResultAfterAppCloses(t *testing.T) {
	dataDir := t.TempDir()
	master := seedUnreadableKey(t, dataDir)
	installFakeKeychain(t, dataDir, master)
	h := bootRecoveryHarness(t, dataDir, state.DefaultPreferences(), setproviders.SSHRecovery{})
	h.app.PendingToasts = nil
	h.click(t, h.m.VaultRecoveryAction())
	var finish func()
	select {
	case finish = <-h.posted:
	case <-time.After(5 * time.Second):
		t.Fatal("后台读钥匙串后没有经 RT.Dispatch 投递回主线程")
	}
	h.app.RT.UI.Close()
	finish()
	if got := h.toastTitles(); len(got) != 0 {
		t.Fatalf("应用关闭后不应再弹提示，toasts=%q", got)
	}
	if store := setproviders.EnsureProviderStore(h.app); store == nil || !store.KeyUnreadable("prov-2") {
		t.Fatal("应用关闭后不应再重新加载供应商")
	}

	other := t.TempDir()
	kc := installFakeKeychain(t, other, seedUnreadableKey(t, other))
	release := make(chan struct{})
	reply := kc.reply
	kc.reply = func() ([]byte, error) { <-release; return reply() }
	h2 := bootRecoveryHarness(t, other, state.DefaultPreferences(), setproviders.SSHRecovery{})
	h2.click(t, h2.m.VaultRecoveryAction())
	h2.app.RT.UI.Close()
	close(release)
	select {
	case <-h2.posted:
		t.Fatal("读钥匙串期间应用已关闭，读完不应再投递回主线程")
	case <-time.After(300 * time.Millisecond):
	}
}

// 读不出的 Key 只在点「找回」真能解开时才让用户先点「找回」：只剩 SSH 主机库待写回（Key 已找不回），
// 或主密钥文件本身读不了（顶部没有「找回」）时，占位改请用户重填，不指向帮不上忙或根本没有的按钮。
func TestKeyPlaceholderPointsToRecoverOnlyWhenItHelps(t *testing.T) {
	// keyPlaceholder 选中第二家，读 API Key 输入框的占位（占位不在 Texts 里，从无障碍信息读）。
	keyPlaceholder := func(t *testing.T, h *recoveryHarness) string {
		t.Helper()
		h.app.Settings.SettingsModels.SelectedID = "prov-2"
		h.app.Signals.Notify(kit.DomainSettings)
		h.tester.Frame()
		for _, info := range h.tester.AccessAll() {
			if info.Name == "API Key" && info.Placeholder != "" {
				return info.Placeholder
			}
		}
		t.Fatal("找不到 API Key 输入框的占位")
		return ""
	}
	t.Run("只剩 SSH 主机库待写回", func(t *testing.T) {
		dataDir := t.TempDir()
		seedUnreadableKey(t, dataDir)
		vault.SetLegacyKeySources() // 没有可读的系统凭据库：这家的 Key 找不回。
		ssh := setproviders.SSHRecovery{Locked: func() int { return 1 }, Pending: func() bool { return true }}
		h := bootRecoveryHarness(t, dataDir, state.DefaultPreferences(), ssh)
		if got := keyPlaceholder(t, h); got != h.m.ProviderKeyUnreadablePlaceholder() {
			t.Fatalf("点「找回」只会写回 SSH 主机库、解不开这家的 Key，占位应请用户重填，got=%q", got)
		}
		libs := h.m.VaultRecoverySSHLibraries(1)
		if !h.tester.HasText(h.m.VaultRecoveryBanner(libs)) {
			t.Fatalf("横幅应只点名待写回的 SSH 主机库、不把找不回的 Key 说成点「找回」就能拿回来，texts=%q", h.tester.Texts())
		}
	})
	t.Run("主密钥文件读不了", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("chmod 0000 权限测试仅在非 root Unix 上执行")
		}
		dataDir := t.TempDir()
		installFakeKeychain(t, dataDir, seedUnreadableKey(t, dataDir))
		keyPath := filepath.Join(dataDir, "vault.key")
		if err := os.Chmod(keyPath, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(keyPath, 0o600) })
		h := bootRecoveryHarness(t, dataDir, state.DefaultPreferences(), setproviders.SSHRecovery{})
		got := keyPlaceholder(t, h)
		if h.tester.HasText(h.m.VaultRecoveryAction()) {
			t.Fatalf("前提：整个密钥库读不了时顶部没有「找回」，texts=%q", h.tester.Texts())
		}
		if got == h.m.ProviderKeyRecoverablePlaceholder() {
			t.Fatalf("顶部没有「找回」时占位不应让用户去点它，got=%q", got)
		}
	})
}

// Key 已确定找不回（钥匙串里没有）、SSH 主机库却还能再试（启动时没能打开）：横幅两件事都说——主机库留着「找回」，
// 找不回的 Key 另起一条请重填，不藏在「找回」后面；再点「找回」仍打不开时说打不开和下一步，Key 照旧说找不回，也不再读钥匙串。
func TestVaultRecoveryMixedShowsBothBanners(t *testing.T) {
	dataDir := t.TempDir()
	kc := installFakeKeychain(t, dataDir, seedUnreadableKey(t, dataDir))
	kc.reply = func() ([]byte, error) { return nil, vault.ErrLegacyKeyAbsent }
	first := bootRecoveryHarness(t, dataDir, state.DefaultPreferences(), setproviders.SSHRecovery{})
	first.click(t, first.m.VaultRecoveryAction())
	first.settle(t)

	ssh := setproviders.SSHRecovery{
		Locked:  func() int { return 1 },
		Pending: func() bool { return true },
		Retry: func() setproviders.SSHMerge {
			return setproviders.SSHMerge{Err: errors.New("sshhost: open: permission denied"), OpenFailed: true}
		},
	}
	h := bootRecoveryHarness(t, dataDir, first.app.Prefs, ssh)
	libs := h.m.VaultRecoverySSHLibraries(1)
	keyBanner := h.m.ProviderKeysUnreadableBanner("Anthropic Custom")
	if !h.tester.HasText(h.m.VaultRecoveryBanner(libs)) || !h.tester.HasText(keyBanner) {
		t.Fatalf("主机库能再试、Key 确定找不回时两条横幅都要显示，texts=%q", h.tester.Texts())
	}
	h.click(t, h.m.VaultRecoveryAction())
	h.settle(t)
	store := setproviders.VaultRecoveryStoreName(h.m)
	want := []string{h.m.VaultRecoveryAbsent(store, h.m.VaultRecoveryKeyOf("Anthropic Custom")), h.m.VaultRecoverySSHOpenFailed()}
	if got := h.toastTitles(); !slices.Equal(got, want) || kc.calls != 1 {
		t.Fatalf("再试仍打不开时应说清打不开和下一步、不再读钥匙串，calls=%d toasts=%q", kc.calls, got)
	}
	if !h.tester.HasText(h.m.VaultRecoveryBanner(libs)) || !h.tester.HasText(keyBanner) {
		t.Fatalf("打不开时「找回」要留着，找不回的 Key 照旧点名，texts=%q", h.tester.Texts())
	}
}

// 启动后主密钥文件 vault.key 才变得读不了：主密钥启动时已读进内存，这次找回照常完成、提示如实，
// 不会出现提示让用户再点「找回」、横幅上却没有这个按钮的情况。
func TestVaultRecoveryKeyFileUnreadableAfterStartup(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod 0000 权限测试仅在非 root Unix 上执行")
	}
	dataDir := t.TempDir()
	installFakeKeychain(t, dataDir, seedUnreadableKey(t, dataDir))
	h := bootRecoveryHarness(t, dataDir, state.DefaultPreferences(), setproviders.SSHRecovery{})
	keyPath := filepath.Join(dataDir, "vault.key")
	if err := os.Chmod(keyPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(keyPath, 0o600) })
	h.click(t, h.m.VaultRecoveryAction())
	h.settle(t)
	want := h.m.VaultRecoveryDone(h.m.VaultRecoveryKeyOf("Anthropic Custom"))
	if got := h.toastTitles(); !slices.Equal(got, []string{want}) {
		t.Fatalf("主密钥已在内存里，这次找回应照常完成，toasts=%q", got)
	}
	if h.tester.HasText(h.m.VaultRecoveryAction()) || h.tester.HasText(h.m.ProviderVaultUnreadableBanner()) {
		t.Fatalf("找回后横幅应撤掉，texts=%q", h.tester.Texts())
	}
}
