// vault_recovery_test.go 验证「找回」结果提示：找回了哪些、还差哪些、再点「找回」还是只能重填，每种情况都点名供应商与数据类别。
package providers

import (
	"errors"
	"testing"

	"plume/internal/infra/locales"
	"plume/internal/infra/storage/vault"
)

func TestRecoveryToastSaysWhatCameBackAndWhatIsLeft(t *testing.T) {
	m := locales.In("zh-Hans")
	store, reason := credentialStoreNames(m)
	both := RecoveryNeeds{Providers: []string{"OpenAI", "DeepSeek"}, SSHLibraries: 1}
	denied := vault.LegacyOutcome{Err: errors.New("ai.plume.app: keychain: read: user canceled")}
	cases := []struct {
		name  string
		r     recoveryResult
		title string
		kind  string
	}{
		{
			name:  "全部找回",
			r:     recoveryResult{before: both, hosts: 3, out: vault.LegacyOutcome{Found: 1}},
			title: "已找回 OpenAI、DeepSeek 的 API Key 和 3 台 SSH 主机。",
			kind:  "success",
		},
		{
			name: "部分找回、还有来源可再试",
			r: recoveryResult{
				before: both, after: RecoveryNeeds{Providers: []string{"DeepSeek"}, SSHLibraries: 1},
				out: vault.LegacyOutcome{Found: 1, Err: denied.Err}, retryable: true,
			},
			title: "已找回 OpenAI 的 API Key；还没找回：DeepSeek 的 API Key 和 1 份 SSH 主机库。可以在「设置 › 模型」再点「找回」。",
			kind:  "warning",
		},
		{
			name: "部分找回、剩下的解不开",
			r: recoveryResult{
				before: both, after: RecoveryNeeds{SSHLibraries: 1}, out: vault.LegacyOutcome{Found: 1},
			},
			title: "已找回 OpenAI、DeepSeek 的 API Key；还是解不开：1 份 SSH 主机库。原样留着没删，需要的话请重新填写。",
			kind:  "warning",
		},
		{
			name:  "拒绝授权",
			r:     recoveryResult{before: both, after: both, out: denied, retryable: true},
			title: m.VaultRecoveryFailed(store, reason, "OpenAI、DeepSeek 的 API Key 和 1 份 SSH 主机库"),
			kind:  "error",
		},
		{
			name:  "凭据库里没有",
			r:     recoveryResult{before: both, after: both},
			title: m.VaultRecoveryAbsent(store, "OpenAI、DeepSeek 的 API Key 和 1 份 SSH 主机库"),
			kind:  "warning",
		},
		{
			name:  "读到了却解不开",
			r:     recoveryResult{before: both, after: both, out: vault.LegacyOutcome{Found: 1}},
			title: "已读到 v0.3.11 保存的密钥，但还是解不开：OpenAI、DeepSeek 的 API Key 和 1 份 SSH 主机库。原样留着没删，需要的话请重新填写。",
			kind:  "warning",
		},
	}
	for _, tc := range cases {
		toast, ok := recoveryToast(m, tc.r)
		if !ok || toast.Title != tc.title || toast.Type != tc.kind {
			t.Errorf("%s：got ok=%v type=%q title=%q\nwant type=%q title=%q", tc.name, ok, toast.Type, toast.Title, tc.kind, tc.title)
		}
	}
	if _, ok := recoveryToast(m, recoveryResult{}); ok {
		t.Error("没有读不出的数据时不应提示")
	}
	en := locales.In("en")
	if toast, _ := recoveryToast(en, recoveryResult{before: RecoveryNeeds{Providers: []string{"OpenAI"}}, hosts: 1, out: vault.LegacyOutcome{Found: 1}}); toast.Title != "Recovered the API keys for OpenAI and 1 SSH host." {
		t.Errorf("英文结果提示应按单复数说清，got=%q", toast.Title)
	}
}
