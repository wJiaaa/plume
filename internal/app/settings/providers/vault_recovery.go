// vault_recovery.go 负责找回 v0.3.11 存在系统凭据库里的旧主密钥：启动时先用一次说明弹窗讲清为什么会弹系统授权框，
// 用户点「找回」才去读；读完重新加载供应商 Key、把挪旁的 SSH 主机库再并一次，再说清找回了哪些、还差哪些、接下来怎么办。
// 写盘或读备份失败（找回记录、SSH 主机库没能读写）单独说，因为那时还没找回的数据都原样留着，用户处理好磁盘或权限后再点一次就行。
package providers

import (
	"cmp"
	"errors"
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
	// Retry 在拿回旧主密钥后把挪旁的主机库再并一次。
	Retry func() SSHMerge
	// TakeMerged 返回打开主机库时已并回来、还没提示过的结果（新加回来的台数、改用较新版本的台数）并清零。
	TakeMerged func() (added, updated int)
	// Pending 返回打开主机库时有没有备份并好了却没能写回、一时读不出，或主机库没能打开：系统凭据库就算都读过了，
	// 也要留「找回」让用户处理好后再试。
	Pending func() bool
	// KeyDamaged 返回主机库是否发现主密钥文件 vault.key 本身坏了：这时旧主密钥也并不回来，不再提 SSH 主机库。
	KeyDamaged func() bool
}

// SSHMerge 是一次再并 SSH 主机库的结果。台数按合并前的主机列表算，同一台只算一次。
type SSHMerge struct {
	// Added 是新加回来的主机台数，Updated 是改用备份里较新版本的已有主机台数，Libraries 是并好的备份份数。
	Added, Updated, Libraries int
	// Err 非空表示还有备份没并成，可以再点「找回」重试。NotSaved 表示并好了却没能写回主机库，OpenFailed 表示主机库没能打开，
	// 都不是时是备份一时读不出。
	Err        error
	NotSaved   bool
	OpenFailed bool
}

// vaultRecovery 是找回流程的界面状态，只在主线程读写。sshLocked 缓存挪旁主机库份数，免得界面每次重算都去列目录；
// sshRetry 表示 SSH 主机库有备份并好了却没能写回、一时读不出，或主机库没能打开：系统凭据库就算都读过了，也值得让用户处理好磁盘或权限后再点「找回」。
type vaultRecovery struct {
	dialogOpen bool
	busy       bool
	sshLocked  int
	sshRetry   bool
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
		parts = append(parts, keysOf(m, n.Providers))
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
	// 先读一次找回记录（只读 vault.legacy.json 并缓存），免得第一次打开「设置 › 模型」时才在界面线程里读盘。
	recoverable := VaultRecoverable(a)
	v.refreshSSHLocked()
	if pending := v.host.SSHRecovery.Pending; pending != nil && pending() {
		v.host.recovery.sshRetry = true
	}
	if take := v.host.SSHRecovery.TakeMerged; take != nil {
		if added, updated := take(); added+updated > 0 {
			m := locales.In(locales.ActiveLocale())
			a.PushToast(ui.Toast{Title: m.VaultRecoveryDone(joinRecoveryItems(m, sshHostItems(m, SSHMerge{Added: added, Updated: updated}))), Type: "success"})
		}
	}
	if a.Prefs.VaultRecoveryPrompted || !recoverable || v.unrecovered().Empty() {
		return
	}
	v.host.recovery.dialogOpen = true
	a.Signals.Notify(kit.DomainOverlays)
}

// VaultRecoverable 返回是否还有系统凭据库没读过或上次没读成（拒绝授权、密钥环上锁），不读凭据库本身。
func VaultRecoverable(a *state.App) bool {
	return strings.TrimSpace(a.DataDir) != "" && vault.LegacyRecoverable(a.DataDir)
}

// VaultRecoveryActionable 返回现在点「找回」有没有用：还有系统凭据库可读，或 SSH 主机库（打开时或上次再并时）并好了却没能写回、
// 备份一时读不出、主机库没能打开，值得处理好后再试一次。
func VaultRecoveryActionable(a *state.App, h *Host) bool {
	return VaultRecoverable(a) || (h != nil && h.recovery.sshRetry)
}

// VaultKeyDamaged 返回密钥库读不了是不是因为主密钥文件 vault.key 本身坏了：这种情况重启也没用，提示要说清楚。
func VaultKeyDamaged(a *state.App) bool {
	store := EnsureProviderStore(a)
	return store != nil && errors.Is(store.UnreadableError(), vault.ErrKeyInvalid)
}

// VaultRecoveryNeeds 返回点「找回」可能找得回的数据，供横幅与说明弹窗点名。读不出的 Key 只在系统凭据库还能读时才算：
// 凭据库读过了、里面没有时，点「找回」只会再写一次 SSH 主机库，不能把这些 Key 也说成点了就能拿回来。整个密钥库读不了时什么都不算。
func VaultRecoveryNeeds(a *state.App, h *Host) RecoveryNeeds {
	n := newView(a, h).unrecovered()
	if !VaultRecoverable(a) {
		n.Providers = nil
	}
	return n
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
// 无头测试没有主线程调度器时同步执行。读凭据库的系统调用取消不了，所以不绑生命周期上下文，改为回主线程前后都看应用是否已在关闭。
func RecoverVaultKeys(a *state.App, h *Host) {
	v := newView(a, h)
	if v.host.recovery.busy || appClosing(a) {
		return
	}
	v.host.recovery.busy = true
	v.markRecoveryPrompted()
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
	dir := a.DataDir
	if !a.RT.HasDispatch() {
		v.finishVaultRecovery(vault.RecoverLegacyKeys(dir))
		return
	}
	go func() {
		out := vault.RecoverLegacyKeys(dir)
		if appClosing(a) {
			return
		}
		a.RT.Dispatch(func() { v.finishVaultRecovery(out) })
	}()
}

// appClosing 返回应用是否已开始关闭；关闭后不再改界面状态、不再弹提示。
func appClosing(a *state.App) bool {
	select {
	case <-a.RT.Closed():
		return true
	default:
		return false
	}
}

func (a *view) finishVaultRecovery(out vault.LegacyOutcome) {
	if appClosing(a.app) {
		return
	}
	h := a.host
	res := recoveryResult{out: out}
	// 手里有旧主密钥（这次或以前找回的）才值得重新加载；找回了哪几家按供应商 ID 在加载前后比，
	// 等授权框期间用户删掉、清空或改名的供应商不算找回。SSH 主机库在有旧主密钥或上次没能写回时再并一次。
	if out.Held {
		before := a.unreadableProviderIDs()
		// 加载时用找回的旧主密钥解开 Key，并先备份 credentials.json 再改用 vault.key 重新加密（见 vault.Store）。
		// 加载报的错（还有 Key 读不出）已记在 store.UnreadableError，由下面的提示、横幅与主窗提示说明，这里不另行处理。
		_ = a.loadProviders()
		res.recovered = a.recoveredProviderNames(before)
	}
	if retry := h.SSHRecovery.Retry; retry != nil && (out.Held || h.recovery.sshRetry) {
		res.ssh = retry()
		h.recovery.sshRetry = res.ssh.Err != nil
	}
	if out.SaveErr == nil && a.app.Prefs.VaultRecoveryPrompted {
		// 点「找回」时数据目录可能正写不进去，「已经问过」那次没存成；这次找回记录写成了，顺手再存一次，免得重启又弹说明弹窗。
		a.app.SavePreferences()
	}
	a.refreshSSHLocked()
	h.recovery.busy = false
	h.recovery.dialogOpen = false
	if store := a.ensureProviderStore(); store != nil {
		a.dropResolvedVaultNotice(store)
		// 主窗提示跟着最新情况换：确定找不回了就从「去点找回」改成「请重新填写」，与「设置 › 模型」的横幅说法一致。
		if isVaultNotice(a.app.ErrorText) {
			a.app.ErrorText = LoadErrorNotice(a.app, store.UnreadableError())
		}
	}
	a.app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays, kit.DomainChat)
	res.retryLeft, res.reenterLeft = a.splitUnrecovered()
	for _, t := range recoveryToasts(locales.In(locales.ActiveLocale()), res) {
		a.app.PushToast(t)
	}
}

// recoveryResult 汇总一次「找回」的结果：找回了哪几家的 Key、并回来几台 SSH 主机，还读不出什么，读凭据库与写盘的结果。
// 还没找回的分两份：retryLeft 是再点「找回」还可能拿回的（与横幅点名的一致），reenterLeft 是确定找不回、需要的话只能重新填写的。
type recoveryResult struct {
	recovered              []string
	ssh                    SSHMerge
	retryLeft, reenterLeft RecoveryNeeds
	out                    vault.LegacyOutcome
}

// splitUnrecovered 把还读不出的数据分成再点「找回」可能拿回的和确定找不回的两份。
func (a *view) splitUnrecovered() (retry, reenter RecoveryNeeds) {
	all := a.unrecovered()
	if VaultRecoveryActionable(a.app, a.host) {
		retry = VaultRecoveryNeeds(a.app, a.host)
	}
	for _, name := range all.Providers {
		if !slices.Contains(retry.Providers, name) {
			reenter.Providers = append(reenter.Providers, name)
		}
	}
	reenter.SSHLibraries = max(all.SSHLibraries-retry.SSHLibraries, 0)
	return retry, reenter
}

// recoveryToasts 把一次找回的结果说成提示：找回了哪些、还差哪些（再点「找回」还能拿回的与只能重新填写的分开说），
// 什么都没找回时说读系统凭据库的结果；找回记录写不进去、SSH 主机库没能打开、读出或写回时各另起一条说原因和下一步。
// 先说 Key 再说 SSH 主机库；没有要说的就不提示。
func recoveryToasts(m locales.Messages, r recoveryResult) []ui.Toast {
	var got []string
	if len(r.recovered) > 0 {
		got = append(got, keysOf(m, r.recovered))
	}
	got = append(got, sshHostItems(m, r.ssh)...)
	var toasts []ui.Toast
	if gotText := joinRecoveryItems(m, got); gotText != "" {
		toasts = append(toasts, recoveredToast(m, gotText, r))
	} else if r.out.SaveErr == nil {
		if t, ok := nothingRecoveredToast(m, r); ok {
			toasts = append(toasts, t)
		}
	}
	if r.out.SaveErr != nil {
		toasts = append(toasts, ui.Toast{Title: m.VaultRecoverySaveFailed(), Type: "error"})
	}
	if t, ok := sshFailureToast(m, r.ssh); ok {
		toasts = append(toasts, t)
	}
	return toasts
}

// recoveredToast 说找回了哪些；还差的按「再点「找回」还能拿回」与「只能重新填写」分开说，两种都有时一起说。
func recoveredToast(m locales.Messages, gotText string, r recoveryResult) ui.Toast {
	retry, reenter := r.retryLeft.Describe(m), r.reenterLeft.Describe(m)
	switch {
	case retry == "" && reenter == "":
		return ui.Toast{Title: m.VaultRecoveryDone(gotText), Type: "success"}
	case reenter == "":
		return ui.Toast{Title: m.VaultRecoveryPartialRetry(gotText, retry), Type: "warning"}
	case retry == "":
		return ui.Toast{Title: m.VaultRecoveryPartialReenter(gotText, reenter), Type: "warning"}
	default:
		return ui.Toast{Title: m.VaultRecoveryPartialMixed(gotText, retry, reenter), Type: "warning"}
	}
}

// nothingRecoveredToast 在这次什么都没找回时说读系统凭据库的结果。
// SSH 主机库这次另有一条出错提示时这里只说 Key，免得两条提示对同一份主机库说法打架。
func nothingRecoveredToast(m locales.Messages, r recoveryResult) (ui.Toast, bool) {
	left := RecoveryNeeds{Providers: append(slices.Clone(r.retryLeft.Providers), r.reenterLeft.Providers...)}
	if r.ssh.Err == nil {
		left.SSHLibraries = r.retryLeft.SSHLibraries + r.reenterLeft.SSHLibraries
	}
	leftText := left.Describe(m)
	if leftText == "" {
		return ui.Toast{}, false
	}
	store, reason := credentialStoreNames(m)
	switch {
	case r.out.ReadErr != nil:
		return ui.Toast{Title: m.VaultRecoveryFailed(store, reason, leftText), Type: "error"}, true
	case !r.out.Held:
		return ui.Toast{Title: m.VaultRecoveryAbsent(store, leftText), Type: "warning"}, true
	default:
		return ui.Toast{Title: m.VaultRecoveryUndecryptable(leftText), Type: "warning"}, true
	}
}

// sshFailureToast 说 SSH 主机库这次为什么没并回来：写不回、打不开、读不出，各说各的原因和下一步。
func sshFailureToast(m locales.Messages, ssh SSHMerge) (ui.Toast, bool) {
	switch {
	case ssh.Err == nil:
		return ui.Toast{}, false
	case ssh.NotSaved:
		return ui.Toast{Title: m.VaultRecoverySSHSaveFailed(), Type: "error"}, true
	case ssh.OpenFailed:
		return ui.Toast{Title: m.VaultRecoverySSHOpenFailed(), Type: "error"}, true
	default:
		return ui.Toast{Title: m.VaultRecoverySSHReadFailed(), Type: "error"}, true
	}
}

// keysOf 把供应商显示名说成「OpenAI、DeepSeek 的 API Key」，英文按家数分单复数。
func keysOf(m locales.Messages, names []string) string {
	joined := strings.Join(names, m.SidxListSep())
	if len(names) == 1 {
		return m.VaultRecoveryKeyOf(joined)
	}
	return m.VaultRecoveryKeysOf(joined)
}

// sshHostItems 把并回来的 SSH 主机说成「2 台 SSH 主机」「1 台 SSH 主机的最近改动」；备份并好了、里面的主机却都已在列表里时
// 说「1 份 SSH 主机库（里面的主机都已在列表里）」，免得用户点完「找回」弹窗一关、没有一句交代。什么都没并就不说。
func sshHostItems(m locales.Messages, r SSHMerge) []string {
	var items []string
	if r.Added > 0 {
		items = append(items, m.VaultRecoverySSHHosts(r.Added))
	}
	if r.Updated > 0 {
		items = append(items, m.VaultRecoverySSHHostsUpdated(r.Updated))
	}
	if len(items) == 0 && r.Libraries > 0 {
		items = append(items, m.VaultRecoverySSHLibrariesUpToDate(r.Libraries))
	}
	return items
}

// VaultNoticeTone 告诉主窗提示条怎么显示这条提示：说明弹窗开着时先不显示（弹窗已经在说同一件事），用户点「稍后」后再作提醒；
// 密钥库的提示一律用黄色警示样式，与「设置 › 模型」的横幅一致：数据没丢、还能找回或重填，不用红色报错吓人。别的提示照常显示。
func VaultNoticeTone(h *Host, text string) (held, warning bool) {
	if !isVaultNotice(text) {
		return false, false
	}
	return VaultRecoveryDialogOpen(h), true
}

// isVaultNotice 判断主窗提示是不是启动时挂上的密钥库提示。逐个语言比对，因为用户中途换了界面语言，提示还是挂上时那种语言。
func isVaultNotice(text string) bool {
	if text == "" {
		return false
	}
	for _, tag := range locales.Catalog.Languages() {
		m := locales.In(tag)
		switch text {
		case m.ProviderKeysUnreadableNotice(), m.ProviderVaultUnreadableNotice(), m.VaultRecoveryNotice():
			return true
		}
	}
	return false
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

// unrecovered 返回还读不出、可能是 v0.3.11 存的数据：读不出的 Key 与解不开的 SSH 主机库。找回后说「还差哪些」用它，
// 凭据库里没有时也要点名哪些 Key 只能重新填写。
func (a *view) unrecovered() RecoveryNeeds {
	store := a.ensureProviderStore()
	if store != nil && store.VaultUnreadable() {
		// 整个密钥库读不了（vault.key 坏了或读不出）时，找回旧主密钥也没用：Key 解不开，SSH 主机库也写不回去，先把 vault.key 修好。
		return RecoveryNeeds{}
	}
	n := RecoveryNeeds{SSHLibraries: a.host.recovery.sshLocked}
	if store == nil || store.UnreadableError() == nil {
		return n
	}
	for _, p := range a.app.Providers {
		if store.KeyUnreadable(p.ID) {
			n.Providers = append(n.Providers, providerName(p.Name, p.ID))
		}
	}
	return n
}

// unreadableProviderIDs 返回 Key 还在盘上、这次却读不出的供应商 ID；整个密钥库读不了时不算，那不是找回能解决的。
func (a *view) unreadableProviderIDs() []string {
	store := a.ensureProviderStore()
	if store == nil || store.VaultUnreadable() {
		return nil
	}
	var ids []string
	for _, p := range a.app.Providers {
		if store.KeyUnreadable(p.ID) {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

// recoveredProviderNames 返回加载前读不出、加载后读出来了的供应商显示名（按加载后的名字），已经不在的供应商不算。
func (a *view) recoveredProviderNames(before []string) []string {
	store := a.ensureProviderStore()
	if store == nil {
		return nil
	}
	var names []string
	for _, p := range a.app.Providers {
		if slices.Contains(before, p.ID) && !store.KeyUnreadable(p.ID) && p.HasKey {
			names = append(names, providerName(p.Name, p.ID))
		}
	}
	return names
}

func providerName(name, id string) string {
	return cmp.Or(strings.TrimSpace(name), id)
}

func (a *view) refreshSSHLocked() {
	a.host.recovery.sshLocked = 0
	if damaged := a.host.SSHRecovery.KeyDamaged; damaged != nil && damaged() {
		// 主密钥文件本身坏了：旧主密钥解开了也写不回去，不能说点「找回」能找回 SSH 主机库。
		return
	}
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
