// vault_recovery_test.go 验证「找回」结果提示：找回了哪些、还差哪些、再点「找回」还是只能重填，每种情况都点名供应商与数据类别；
// 写盘失败另起一条说原因；主窗提示换了界面语言也认得出。
package providers

import (
	"errors"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/storage/vault"
)

type toastWant struct{ kind, title string }

func toastsOf(ts []ui.Toast) []toastWant {
	var out []toastWant
	for _, t := range ts {
		out = append(out, toastWant{t.Type, t.Title})
	}
	return out
}

func TestRecoveryToastSaysWhatCameBackAndWhatIsLeft(t *testing.T) {
	m := locales.In("zh-Hans")
	store, reason := credentialStoreNames(m)
	both := RecoveryNeeds{Providers: []string{"OpenAI", "DeepSeek"}, SSHLibraries: 1}
	bothText := "OpenAI、DeepSeek 的 API Key 和 1 份 SSH 主机库"
	denied := errors.New("ai.plume.app: keychain: read: user canceled")
	held := vault.LegacyOutcome{Found: 1, Held: true}
	cases := []struct {
		name string
		r    recoveryResult
		want []toastWant
	}{
		{
			name: "全部找回",
			r:    recoveryResult{recovered: []string{"OpenAI", "DeepSeek"}, ssh: SSHMerge{Added: 3, Libraries: 1}, out: held},
			want: []toastWant{{"success", "已找回 OpenAI、DeepSeek 的 API Key 和 3 台 SSH 主机。"}},
		},
		{
			name: "只更新了已有的 SSH 主机",
			r:    recoveryResult{ssh: SSHMerge{Updated: 2, Libraries: 1}, out: held},
			want: []toastWant{{"success", "已找回 2 台 SSH 主机的最近改动。"}},
		},
		{
			name: "SSH 主机库并好了、主机都已在列表里",
			r:    recoveryResult{ssh: SSHMerge{Libraries: 1}, out: held},
			want: []toastWant{{"success", "已找回 1 份 SSH 主机库（里面的主机都已在列表里）。"}},
		},
		{
			name: "部分找回、还有来源可再试",
			r: recoveryResult{
				recovered: []string{"OpenAI"}, retryLeft: RecoveryNeeds{Providers: []string{"DeepSeek"}, SSHLibraries: 1},
				out: vault.LegacyOutcome{Found: 1, Held: true, ReadErr: denied},
			},
			want: []toastWant{{"warning", "已找回 OpenAI 的 API Key；还没找回：DeepSeek 的 API Key 和 1 份 SSH 主机库。可以在「设置 › 模型」再点「找回」。"}},
		},
		{
			name: "部分找回、剩下的解不开",
			r:    recoveryResult{recovered: []string{"OpenAI", "DeepSeek"}, reenterLeft: RecoveryNeeds{SSHLibraries: 1}, out: held},
			want: []toastWant{{"warning", "已找回 OpenAI、DeepSeek 的 API Key；还是解不开：1 份 SSH 主机库。原样留着没删，需要的话请重新填写。"}},
		},
		{
			name: "拒绝授权",
			r:    recoveryResult{retryLeft: both, out: vault.LegacyOutcome{ReadErr: denied}},
			want: []toastWant{{"error", m.VaultRecoveryFailed(store, reason, bothText)}},
		},
		{
			name: "凭据库里没有",
			r:    recoveryResult{reenterLeft: both},
			want: []toastWant{{"warning", m.VaultRecoveryAbsent(store, bothText)}},
		},
		{
			name: "读到了却解不开",
			r:    recoveryResult{reenterLeft: both, out: held},
			want: []toastWant{{"warning", "已读到 v0.3.11 保存的密钥，但还是解不开：" + bothText + "。原样留着没删，需要的话请重新填写。"}},
		},
		{
			// 第一次从安装版来源找回、开发版被拒；再点一次开发版说没有：以前找回的旧主密钥还在，不能说成「凭据库里没有」。
			name: "分两次读完来源、这次没有新的",
			r:    recoveryResult{reenterLeft: both, out: vault.LegacyOutcome{Held: true}},
			want: []toastWant{{"warning", "已读到 v0.3.11 保存的密钥，但还是解不开：" + bothText + "。原样留着没删，需要的话请重新填写。"}},
		},
		{
			name: "找回记录写不进去",
			r:    recoveryResult{retryLeft: both, out: vault.LegacyOutcome{SaveErr: errors.New("disk full")}},
			want: []toastWant{{"error", m.VaultRecoverySaveFailed()}},
		},
		{
			name: "Key 找回了、SSH 主机库没能写回",
			r: recoveryResult{
				recovered: []string{"OpenAI"}, retryLeft: RecoveryNeeds{SSHLibraries: 1},
				ssh: SSHMerge{Err: errors.New("read-only"), NotSaved: true}, out: held,
			},
			want: []toastWant{
				{"warning", "已找回 OpenAI 的 API Key；还没找回：1 份 SSH 主机库。可以在「设置 › 模型」再点「找回」。"},
				{"error", m.VaultRecoverySSHSaveFailed()},
			},
		},
		{
			// 备份没有读取权限或主密钥一时读不了：说「读不出来」，不能说成写不进去，也不能说成解不开、请重新填写。
			name: "SSH 主机库的备份读不出来",
			r: recoveryResult{
				retryLeft: RecoveryNeeds{SSHLibraries: 1}, ssh: SSHMerge{Err: errors.New("permission denied")}, out: held,
			},
			want: []toastWant{{"error", m.VaultRecoverySSHReadFailed()}},
		},
		{
			// 先前找回的旧主密钥照常解开了 Key，这次另一个来源读到的没能记下来：两条提示说的不能互相矛盾。
			name: "找回了一部分、这次读到的没能记下来",
			r: recoveryResult{
				recovered: []string{"OpenAI"}, retryLeft: RecoveryNeeds{Providers: []string{"DeepSeek"}},
				out: vault.LegacyOutcome{Held: true, SaveErr: errors.New("disk full")},
			},
			want: []toastWant{
				{"warning", "已找回 OpenAI 的 API Key；还没找回：DeepSeek 的 API Key。可以在「设置 › 模型」再点「找回」。"},
				{"error", m.VaultRecoverySaveFailed()},
			},
		},
		{
			// 有的再点「找回」还能拿回、有的确定解不开：两种都要说，不能把解不开的说成还能再找回，也不能漏掉。
			name: "找回了一部分、剩下的有的能再试有的解不开",
			r: recoveryResult{
				recovered: []string{"OpenAI"}, retryLeft: RecoveryNeeds{SSHLibraries: 1},
				reenterLeft: RecoveryNeeds{Providers: []string{"DeepSeek"}}, out: held,
			},
			want: []toastWant{{"warning", "已找回 OpenAI 的 API Key；还没找回：1 份 SSH 主机库，可以在「设置 › 模型」再点「找回」；还是解不开：DeepSeek 的 API Key，原样留着没删，需要的话请重新填写。"}},
		},
		{
			// SSH 主机库整个没能打开（如数据目录没有读写权限）：说打不开和下一步，不说成读不出备份或解不开。
			name: "SSH 主机库没能打开",
			r: recoveryResult{
				retryLeft: RecoveryNeeds{SSHLibraries: 1}, ssh: SSHMerge{Err: errors.New("permission denied"), OpenFailed: true}, out: held,
			},
			want: []toastWant{{"error", m.VaultRecoverySSHOpenFailed()}},
		},
		{
			// 读凭据库被拒、SSH 主机库也没读出：两件事各说各的，Key 那条只说 Key，不能只剩 SSH 那条。
			name: "授权被拒、SSH 主机库也没读出",
			r: recoveryResult{
				retryLeft: both, ssh: SSHMerge{Err: errors.New("permission denied")}, out: vault.LegacyOutcome{ReadErr: denied},
			},
			want: []toastWant{
				{"error", m.VaultRecoveryFailed(store, reason, "OpenAI、DeepSeek 的 API Key")},
				{"error", m.VaultRecoverySSHReadFailed()},
			},
		},
	}
	for _, tc := range cases {
		if got := toastsOf(recoveryToasts(m, tc.r)); !slices.Equal(got, tc.want) {
			t.Errorf("%s：\ngot  %v\nwant %v", tc.name, got, tc.want)
		}
	}
	if got := recoveryToasts(m, recoveryResult{out: held}); len(got) != 0 {
		t.Errorf("没有读不出的数据、也没找回什么时不应提示，got=%v", toastsOf(got))
	}
	en := locales.In("en")
	one := recoveryToasts(en, recoveryResult{recovered: []string{"OpenAI"}, ssh: SSHMerge{Added: 1, Updated: 2, Libraries: 1}, out: held})
	if got := toastsOf(one); len(got) != 1 || got[0].title != "Recovered the API key for OpenAI, 1 SSH host and the latest changes to 2 SSH hosts." {
		t.Errorf("英文结果提示应按单复数说清，got=%v", got)
	}
	two := recoveryToasts(en, recoveryResult{recovered: []string{"OpenAI", "DeepSeek"}, out: held})
	if got := toastsOf(two); len(got) != 1 || got[0].title != "Recovered the API keys for OpenAI, DeepSeek." {
		t.Errorf("两家以上用复数，got=%v", got)
	}
	upToDate := recoveryToasts(en, recoveryResult{ssh: SSHMerge{Libraries: 2}, out: held})
	if got := toastsOf(upToDate); len(got) != 1 || got[0].title != "Recovered 2 SSH host libraries, whose hosts were already in your list." {
		t.Errorf("主机都已在列表里时也要说清并好了几份，got=%v", got)
	}
}

// 主窗的密钥库提示是挂上时那种语言：用户中途换了界面语言，读出来了或找不回时也要认得出、撤掉或换掉。
func TestVaultNoticeIsRecognizedInEveryLanguage(t *testing.T) {
	for _, tag := range []string{"zh-Hans", "en"} {
		m := locales.In(tag)
		for _, text := range []string{m.ProviderKeysUnreadableNotice(), m.ProviderVaultUnreadableNotice(), m.VaultRecoveryNotice()} {
			if !isVaultNotice(text) {
				t.Errorf("%s 的提示应认得出：%q", tag, text)
			}
		}
	}
	if isVaultNotice("") || isVaultNotice("magpie setup failed") {
		t.Error("其他提示不能当成密钥库提示")
	}
}

// 主窗提示条：说明弹窗开着时先不显示密钥库提示（弹窗在说同一件事），点「稍后」后再作提醒；密钥库提示用黄色警示，别的提示照旧。
func TestVaultNoticeToneHoldsWhileDialogOpen(t *testing.T) {
	m := locales.In("zh-Hans")
	h := &Host{}
	h.recovery.dialogOpen = true
	if held, warning := VaultNoticeTone(h, m.VaultRecoveryNotice()); !held || !warning {
		t.Errorf("说明弹窗开着时应先不显示，held=%v warning=%v", held, warning)
	}
	h.recovery.dialogOpen = false
	for _, text := range []string{m.VaultRecoveryNotice(), m.ProviderKeysUnreadableNotice(), m.ProviderVaultUnreadableNotice()} {
		if held, warning := VaultNoticeTone(h, text); held || !warning {
			t.Errorf("弹窗关了以后密钥库提示应以警示样式显示：%q held=%v warning=%v", text, held, warning)
		}
	}
	h.recovery.dialogOpen = true
	if held, warning := VaultNoticeTone(h, "magpie setup failed"); held || warning {
		t.Errorf("别的提示照旧用报错样式显示，held=%v warning=%v", held, warning)
	}
}
