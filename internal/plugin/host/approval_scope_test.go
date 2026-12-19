// approval_scope_test.go 验证工具调用里的批准共享域只发给内置插件：外部插件可能是严格解码 tool.call 的旧版，收到的调用不带它。
package pluginhost

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestToolCallApprovalScopeOnlyReachesBuiltins(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, filepath.Join(dataDir, "plugins"), binBytes, binSHA, tpl, fixtureInstallOpts{ID: "fixture.alpha", KeyID: "k1", PrivateKey: priv})
	launcher := newTestControlledLauncher(stagingDir, binSHA)
	host := New(Config{
		DataDir: dataDir, StagingDir: stagingDir, Launcher: launcher,
		TrustPolicy: TrustPolicy{Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}}},
	})
	t.Cleanup(func() {
		_ = host.Close(context.Background())
		launcher.assertZeroResidualProcesses(t)
	})
	// 内置插件回显收到的批准共享域；外部夹具用当前 SDK 编译、认得这个字段，回显为空说明宿主没发。
	if err := host.RegisterInProcessPlugin(InProcessPluginSpec{
		Manifest: makeBuiltinEchoManifest("plume.scope", "Builtin Scope", pluginapi.ActivationOnDemand),
		RunStream: makeInProcRunStream(testInProcServerOpts{
			onToolCall: func(_ context.Context, call pluginapi.ToolCall, _ func(pluginapi.Op, any) error) (pluginapi.ToolResult, error) {
				out, err := json.Marshal(map[string]string{"approvalScope": call.ApprovalScope})
				return pluginapi.ToolResult{Output: out}, err
			},
		}),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ tool, want string }{
		{"plume.scope/echo", "plume.bots/bots:g1"},
		{"fixture.alpha/echo", ""},
	} {
		res, err := host.CallToolWithContext(context.Background(), tc.tool, pluginapi.ToolCall{
			Input: json.RawMessage(`{"text":"hi"}`), ApprovalScope: "plume.bots/bots:g1",
		}, nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.tool, err)
		}
		var out struct {
			ApprovalScope string `json:"approvalScope"`
		}
		if err := json.Unmarshal(res.Output, &out); err != nil || out.ApprovalScope != tc.want {
			t.Fatalf("%s 收到的批准共享域 = %q（%v），want %q", tc.tool, out.ApprovalScope, err, tc.want)
		}
	}
}
