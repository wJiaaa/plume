// portability_review_sessions_test.go 验证保留命名空间 plume.* 冒充判定单元逻辑；
// 完整的 collab/sessions 与 collab 三件套仓库外便携性端到端测试已随单轨化迁至 internal/app/shell/pluginops/collab。
package pluginruntime

import (
	"testing"

	"plume/internal/plugin/builtin/collab/sessions"
	pluginhost "plume/internal/plugin/host"
)

func TestIsUntrustedBuiltinNamespaceSpoof(t *testing.T) {
	cases := []struct {
		name  string
		entry pluginhost.PluginEntry
		want  bool
	}{
		{
			name:  "builtin plume plugin allowed",
			entry: pluginhost.PluginEntry{ID: sessions.PluginID, Origin: pluginhost.OriginBuiltin},
			want:  false,
		},
		{
			name:  "official authorized market plume plugin allowed",
			entry: pluginhost.PluginEntry{ID: sessions.PluginID, Origin: pluginhost.OriginMarket, ReservedPlumeAuthorized: true},
			want:  false,
		},
		{
			name:  "unauthorized market plume plugin blocked",
			entry: pluginhost.PluginEntry{ID: sessions.PluginID, Origin: pluginhost.OriginMarket, ReservedPlumeAuthorized: false},
			want:  true,
		},
		{
			name:  "local plume plugin blocked even if flag set",
			entry: pluginhost.PluginEntry{ID: sessions.PluginID, Origin: pluginhost.OriginLocal, ReservedPlumeAuthorized: true},
			want:  true,
		},
		{
			name:  "env plume plugin blocked even if flag set",
			entry: pluginhost.PluginEntry{ID: sessions.PluginID, Origin: pluginhost.OriginEnvPath, ReservedPlumeAuthorized: true},
			want:  true,
		},
		{
			name:  "third-party non-plume plugin allowed",
			entry: pluginhost.PluginEntry{ID: "com.acme.helper", Origin: pluginhost.OriginMarket},
			want:  false,
		},
	}
	for _, tc := range cases {
		if got := isUntrustedBuiltinNamespaceSpoof(tc.entry); got != tc.want {
			t.Errorf("%s: isUntrustedBuiltinNamespaceSpoof(%+v) = %v, want %v", tc.name, tc.entry, got, tc.want)
		}
	}
}
