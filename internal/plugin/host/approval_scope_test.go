// approval_scope_test.go 验证 v2.15 工具调用的批准共享域正向透传至进程内测试夹具与外部插件。
package pluginhost

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestToolCallApprovalScopePropagatesToExternalPlugins(t *testing.T) {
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
	if err := host.RegisterInProcessPlugin(InProcessPluginSpec{
		Manifest: makeBuiltinEchoManifest("plume.scope", "InProc Scope", pluginapi.ActivationOnDemand),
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
		{"fixture.alpha/echo", "plume.bots/bots:g1"},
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
