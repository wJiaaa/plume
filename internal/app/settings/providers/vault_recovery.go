// vault_recovery.go 负责找回 v0.3.11 存在系统凭据库里的旧主密钥：启动时先用一次说明弹窗讲清为什么会弹系统授权框，
// 用户点「找回」才去读；读完重新加载供应商 Key、把挪旁的 SSH 主机库再并一次，再用一句话说清找回了哪些、还差哪些、接下来怎么办。
package providers

import (
	"cmp"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/vault"
)

// SSHRecovery 是找回旧主密钥时要一并处理的 SSH 主机库操作，由主壳接到 SSH 主机库；为空的项按没有 SSH 主机库处理。
type SSHRecovery struct {
	// Locked 返回还没并回来的挪旁主机库份数，只数文件、不解密。
	Locked func() int
	// Retry 在拿回旧主密钥后把挪旁的主机库再并一次，返回这次并回来的主机数。
	Retry func() (int, error)
	// TakeMerged 返回打开主机库时已并回来、还没提示过的主机数，并清零。
	TakeMerged func() int
}

// vaultRecovery 是找回流程的界面状态，只在主线程读写；sshLocked 缓存挪旁主机库份数，免得界面每次重算都去列目录。
type vaultRecovery struct {
	dialogOpen bool
	busy       bool
	sshLocked  int
}

// RecoveryNeeds 是还读不出、可能找得回的数据：哪几家供应商的 API Key（显示名），几份挪旁的 SSH 主机库。
type RecoveryNeeds struct {
	Providers    []string
	SSHLibraries int
}

// Empty 返回是否没有读不出的数据。
func (n RecoveryNeeds) Empty() bool { return len(n.Providers) == 0 && n.SSHLibraries == 0 }

// Describe 把读不出的数据说成一句「OpenAI、DeepSeek 的 API Key 和 1 份 SSH 主机库」。
func (n RecoveryNeeds) Describe(m locales.Messages) string {
	var parts []string
	if len(n.Providers) > 0 {
		parts = append(parts, m.VaultRecoveryKeysOf(strings.Join(n.Providers, m.SidxListSep())))
	}
	if n.SSHLibraries > 0 {
		parts = append(parts, m.VaultRecoverySSHLibraries(n.SSHLibraries))
	}
	return joinRecoveryItems(m, parts)
}

// CheckVaultRecovery 在启动加载完供应商与 SSH 主机库后调用一次，从不读系统凭据库：打开主机库时已并回来的 SSH 主机提示一次；
// 还有读不出的数据、又还能去系统凭据库找回时，第一次遇到就弹说明弹窗，之后只在「设置 › 模型」留「找回」入口，不再自动弹。
func CheckVaultRecovery(a *state.App, h *Host) {
	v := newView(a, h)
	v.refreshSSHLocked()
	if take := v.host.SSHRecovery.TakeMerged; take != nil {
		if n := take(); n > 0 {
			a.PushToast(ui.Toast{Title: locales.VaultRecoveryDone(locales.VaultRecoverySSHHosts(n)), Type: "success"})
		}
	}
	if a.Prefs.VaultRecoveryPrompted || !VaultRecoverable(a) || v.recoveryNeeds().Empty() {
		return
	}
	v.host.recovery.dialogOpen = true
	a.Signals.Notify(kit.DomainOverlays)
}

// VaultRecoverable 返回是否还有系统凭据库没读过或上次没读成（拒绝授权、密钥环上锁），不读凭据库本身。
func VaultRecoverable(a *state.App) bool {
	return strings.TrimSpace(a.DataDir) != "" && vault.LegacyRecoverable(a.DataDir)
}

// VaultRecoveryNeeds 返回还读不出、可能找得回的数据。整个密钥库读不了（权限等问题）时找回旧主密钥也无济于事，不算在内。
func VaultRecoveryNeeds(a *state.App, h *Host) RecoveryNeeds {
	return newView(a, h).recoveryNeeds()
}

// VaultRecoveryDialogOpen 返回启动说明弹窗是否开着。
func VaultRecoveryDialogOpen(h *Host) bool { return h != nil && h.recovery.dialogOpen }

// VaultRecoveryBusy 返回是否正在读系统凭据库（可能停在系统授权框上等用户作答）。
func VaultRecoveryBusy(h *Host) bool { return h != nil && h.recovery.busy }

// DismissVaultRecovery 是说明弹窗的「稍后」：记下已经问过、之后不再自动弹；读不出的数据照旧原样保护，「设置 › 模型」里随时能再点「找回」。
func DismissVaultRecovery(a *state.App, h *Host) {
	v := newView(a, h)
	if v.host.recovery.busy {
		return
	}
	v.host.recovery.dialogOpen = false
	v.markRecoveryPrompted()
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
}

// RecoverVaultKeys 是「找回」：后台读系统凭据库（可能弹授权框并一直等用户作答），读完回主线程重新加载 Key、再并一次 SSH 主机库并提示结果。
// 无头测试没有主线程调度器时同步执行。
func RecoverVaultKeys(a *state.App, h *Host) {
	v := newView(a, h)
	if v.host.recovery.busy {
		return
	}
	v.host.recovery.busy = true
	v.markRecoveryPrompted()
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
	before, dir := v.recoveryNeeds(), a.DataDir
	dispatch := a.RT.DispatchFn()
	if dispatch == nil {
		v.finishVaultRecovery(vault.RecoverLegacyKeys(dir), before)
		return
	}
	go func() {
		out := vault.RecoverLegacyKeys(dir)
		dispatch(func() { v.finishVaultRecovery(out, before) })
	}()
}

func (a *view) finishVaultRecovery(out vault.LegacyOutcome, before RecoveryNeeds) {
	h := a.host
	hosts := 0
	if out.Found > 0 {
		// 加载时用找回的旧主密钥解开 Key，并先备份 credentials.json 再改用 vault.key 重新加密（见 vault.Store）。
		_ = a.loadProviders()
		if retry := h.SSHRecovery.Retry; retry != nil {
			hosts, _ = retry()
		}
		a.refreshSSHLocked()
	}
	h.recovery.busy = false
	h.recovery.dialogOpen = false
	if store := a.ensureProviderStore(); store != nil {
		a.dropResolvedVaultNotice(store)
		// 确定找不回了：主窗提示从「去点找回」改成「请重新填写」，与「设置 › 模型」的横幅说法一致。
		if a.app.ErrorText == locales.VaultRecoveryNotice() && !VaultRecoverable(a.app) {
			a.app.ErrorText = LoadErrorNotice(a.app, store.UnreadableError())
		}
	}
	a.app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays, kit.DomainChat)
	if t, ok := recoveryToast(locales.In(locales.ActiveLocale()), recoveryResult{
		before: before, after: a.recoveryNeeds(), hosts: hosts, out: out, retryable: VaultRecoverable(a.app),
	}); ok {
		a.app.PushToast(t)
	}
}

// recoveryResult 汇总一次「找回」前后的读不出数据、并回来的 SSH 主机数与读凭据库的结果。
type recoveryResult struct {
	before, after RecoveryNeeds
	hosts         int
	out           vault.LegacyOutcome
	retryable     bool
}

// recoveryToast 用一句话说清这次找回的结果：找回了哪些，还差哪些，再点「找回」还是只能重新填写。没有要说的就不提示。
func recoveryToast(m locales.Messages, r recoveryResult) (ui.Toast, bool) {
	var got []string
	var names []string
	for _, name := range r.before.Providers {
		if !slices.Contains(r.after.Providers, name) {
			names = append(names, name)
		}
	}
	if len(names) > 0 {
		got = append(got, m.VaultRecoveryKeysOf(strings.Join(names, m.SidxListSep())))
	}
	if r.hosts > 0 {
		got = append(got, m.VaultRecoverySSHHosts(r.hosts))
	}
	gotText, left := joinRecoveryItems(m, got), r.after.Describe(m)
	store, reason := credentialStoreNames(m)
	switch {
	case gotText != "" && left == "":
		return ui.Toast{Title: m.VaultRecoveryDone(gotText), Type: "success"}, true
	case gotText != "" && r.retryable:
		return ui.Toast{Title: m.VaultRecoveryPartialRetry(gotText, left), Type: "warning"}, true
	case gotText != "":
		return ui.Toast{Title: m.VaultRecoveryPartialReenter(gotText, left), Type: "warning"}, true
	case left == "":
		return ui.Toast{}, false
	case r.out.Err != nil:
		return ui.Toast{Title: m.VaultRecoveryFailed(store, reason, left), Type: "error"}, true
	case r.out.Found == 0:
		return ui.Toast{Title: m.VaultRecoveryAbsent(store, left), Type: "warning"}, true
	default:
		return ui.Toast{Title: m.VaultRecoveryUndecryptable(left), Type: "warning"}, true
	}
}

// VaultRecoveryHint 返回说明弹窗里本平台的操作提示：macOS 会弹钥匙串授权框，Windows 不弹，Linux 可能要解锁密钥环。
func VaultRecoveryHint(m locales.Messages) string {
	switch runtime.GOOS {
	case "darwin":
		return m.VaultRecoveryHintMac()
	case "windows":
		return m.VaultRecoveryHintWindows()
	default:
		return m.VaultRecoveryHintLinux()
	}
}

// VaultRecoveryStoreName 返回本平台系统凭据库的叫法，用在说明弹窗与结果提示里。
func VaultRecoveryStoreName(m locales.Messages) string {
	store, _ := credentialStoreNames(m)
	return store
}

// credentialStoreNames 返回本平台系统凭据库的叫法，以及读不出时最可能的原因。
func credentialStoreNames(m locales.Messages) (store, reason string) {
	switch runtime.GOOS {
	case "darwin":
		return m.VaultRecoveryStoreMac(), m.VaultRecoveryReasonMac()
	case "windows":
		return m.VaultRecoveryStoreWindows(), m.VaultRecoveryReasonWindows()
	default:
		return m.VaultRecoveryStoreLinux(), m.VaultRecoveryReasonLinux()
	}
}

func joinRecoveryItems(m locales.Messages, parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	default:
		return m.VaultRecoveryJoin(strings.Join(parts[:len(parts)-1], m.SidxListSep()), parts[len(parts)-1])
	}
}

func (a *view) recoveryNeeds() RecoveryNeeds {
	n := RecoveryNeeds{SSHLibraries: a.host.recovery.sshLocked}
	store := a.ensureProviderStore()
	if store == nil || store.UnreadableError() == nil || store.VaultUnreadable() {
		return n
	}
	for _, p := range a.app.Providers {
		if store.KeyUnreadable(p.ID) {
			n.Providers = append(n.Providers, cmp.Or(strings.TrimSpace(p.Name), p.ID))
		}
	}
	return n
}

func (a *view) refreshSSHLocked() {
	a.host.recovery.sshLocked = 0
	if locked := a.host.SSHRecovery.Locked; locked != nil {
		a.host.recovery.sshLocked = locked()
	}
}

func (a *view) markRecoveryPrompted() {
	if a.app.Prefs.VaultRecoveryPrompted {
		return
	}
	a.app.Prefs.VaultRecoveryPrompted = true
	a.app.SavePreferences()
}
