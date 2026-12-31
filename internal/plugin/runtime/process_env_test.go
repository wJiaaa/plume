//go:build !windows

// process_env_test.go 用真实子进程验证插件启动环境：第三方和本地插件默认拿不到名字像密钥的变量，声明过才给；
// 宿主代插件启动的程序和连接器守同一条规则。
package pluginruntime

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/commands/market"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/host/trust"
	pluginlauncher "plume/internal/plugin/launcher"
	"plume/internal/plugin/runtime/procstdio"
)

// envProbeScript 充当插件程序：把自己的环境写进数据目录就退出。握手会失败，但环境已经留下来供断言。
const envProbeScript = "#!/bin/sh\nenv > \"$PLUME_PLUGIN_DATA_DIR/env.tmp\" && mv \"$PLUME_PLUGIN_DATA_DIR/env.tmp\" \"$PLUME_PLUGIN_DATA_DIR/env.txt\"\n"

// envDumpTool 是插件请宿主代为启动的程序：把环境写进工作目录；作为连接器启动时工作目录不可写，改为用一条消息报告。
const (
	envDumpTool   = "envdump"
	envDumpScript = "#!/bin/sh\n(env > env.tmp && mv env.tmp env.txt) 2>/dev/null\n" +
		`printf '{"jsonrpc":"2.0","method":"acme=%s other=%s region=%s"}\n' "$ACME_API_KEY" "$OTHER_TOKEN" "$ACME_REGION"` + "\n"
)

func installEnvProbePlugin(t *testing.T, root, id string, declared ...string) []byte {
	t.Helper()
	target := pluginhost.CurrentPlatform()
	artPath, bin := localTestArtifactPath(target), []byte(envProbeScript)
	raw, err := json.Marshal(pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion, ID: id, Version: "1.0.0", DisplayName: "Env Probe",
		API: pluginapi.V2_15Range, Runtime: pluginapi.RuntimeNativeBin,
		Artifacts:    map[string]pluginapi.Artifact{target: {Path: artPath, SHA256: e2eSHA256Hex(bin), Size: int64(len(bin))}},
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapProcessStdio, Binaries: []string{envDumpTool}}},
		Env:          declared,
	})
	e2eMust(t, err, "marshal manifest")
	e2eWriteFile(t, filepath.Join(root, id, "manifest.json"), raw, 0o600)
	e2eWriteFile(t, filepath.Join(root, id, filepath.FromSlash(artPath)), bin, 0o700)
	return raw
}

// probePluginEnv 真的拉起插件进程，返回它看到的环境变量。
func probePluginEnv(t *testing.T, rt *Runtime, dataDir, id string) map[string]string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := rt.Host().Refresh(ctx)
	e2eMust(t, err, "refresh")
	if entry, ok := e2eFindEntry(rt, id); !ok || entry.Status != pluginhost.StatusEnabled {
		t.Fatalf("插件应可启动：ok=%v entry=%+v", ok, entry)
	}
	// 探针不会握手，这里只为触发启动，返回的错误在预期之内。
	_, _ = rt.EnsurePluginReady(ctx, id)

	return readEnvDump(t, filepath.Join(dataDir, "plugin-data", id, "env.txt"))
}

func readEnvDump(t *testing.T, dump string) map[string]string {
	t.Helper()
	e2eWaitUntil(t, 5*time.Second, "写出环境", func() bool { _, serr := os.Stat(dump); return serr == nil })
	raw, err := os.ReadFile(dump)
	e2eMust(t, err, "read env dump")
	env := map[string]string{}
	for sc := bufio.NewScanner(bytes.NewReader(raw)); sc.Scan(); {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok {
			env[k] = v
		}
	}
	return env
}

func newEnvProbeRuntime(t *testing.T) (*Runtime, string) {
	t.Helper()
	t.Setenv(EnvPluginPaths, "")
	t.Setenv("ACME_API_KEY", "acme-secret")
	t.Setenv("OTHER_TOKEN", "other-secret")
	t.Setenv("ACME_REGION", "eu")
	dataDir := e2eEvalDir(t.TempDir())
	rt := NewWithOptions(dataDir, func(fn func()) { fn() }, nil)
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	return rt, dataDir
}

func TestLocalPluginProcessDoesNotReceiveSecretEnv(t *testing.T) {
	rt, dataDir := newEnvProbeRuntime(t)
	installEnvProbePlugin(t, filepath.Join(dataDir, "local-plugins"), "vendor.envprobe")

	env := probePluginEnv(t, rt, dataDir, "vendor.envprobe")
	if env["ACME_REGION"] != "eu" || env["PATH"] == "" {
		t.Fatalf("普通变量应照常传给插件：region=%q path=%q", env["ACME_REGION"], env["PATH"])
	}
	if _, leaked := env["ACME_API_KEY"]; leaked {
		t.Fatal("没声明的密钥类变量不能传给本地插件")
	}
}

func TestLocalPluginProcessReceivesOnlyDeclaredSecretEnv(t *testing.T) {
	rt, dataDir := newEnvProbeRuntime(t)
	installEnvProbePlugin(t, filepath.Join(dataDir, "local-plugins"), "vendor.envprobe", "ACME_API_KEY")

	env := probePluginEnv(t, rt, dataDir, "vendor.envprobe")
	if env["ACME_API_KEY"] != "acme-secret" {
		t.Fatalf("清单声明过的变量应传给插件，got=%q", env["ACME_API_KEY"])
	}
	if _, leaked := env["OTHER_TOKEN"]; leaked {
		t.Fatal("没声明的密钥类变量不能跟着一起给")
	}
}

func TestCommunityPluginSecretEnvNeedsRecordedConsent(t *testing.T) {
	const id = "vendor.envprobe"
	for name, consent := range map[string][]string{"安装时同意过": {"ACME_API_KEY"}, "没有同意记录": nil} {
		t.Run(name, func(t *testing.T) {
			rt, dataDir := newEnvProbeRuntime(t)
			installEnvProbePlugin(t, filepath.Join(dataDir, "community-plugins"), id, "ACME_API_KEY")
			raw, err := json.Marshal(map[string]any{"items": map[string]market.InstalledItem{id: {
				ID: id, Kind: market.KindPlugin, Version: "1.0.0", SourceID: "third",
				Permissions: &market.PluginPermissions{Env: consent},
			}}})
			e2eMust(t, err, "marshal installed index")
			e2eWriteFile(t, filepath.Join(dataDir, "market", "installed.json"), raw, 0o600)

			_, got := probePluginEnv(t, rt, dataDir, id)["ACME_API_KEY"]
			if got != (len(consent) > 0) {
				t.Fatalf("第三方插件的密钥变量应只在用户同意后传入：传入=%v 同意=%v", got, consent)
			}
		})
	}
}

// newOfficialEnvProbeRuntime 装一个签过名的官方市场插件。
func newOfficialEnvProbeRuntime(t *testing.T, id string, declared ...string) (*Runtime, string) {
	t.Helper()
	t.Setenv(EnvPluginPaths, "")
	t.Setenv("ACME_API_KEY", "acme-secret")
	t.Setenv("OTHER_TOKEN", "other-secret")
	dataDir := e2eEvalDir(t.TempDir())
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	e2eMust(t, err, "generate key")
	manifest := installEnvProbePlugin(t, filepath.Join(dataDir, "plugins"), id, declared...)
	sig, err := trust.SignManifest(manifest, "k-market", priv)
	e2eMust(t, err, "sign manifest")
	e2eWriteFile(t, filepath.Join(dataDir, "plugins", id, "manifest.sig"), sig, 0o600)
	rt := NewWithConfig(pluginhost.Config{
		DataDir: dataDir, PluginRoots: DefaultPluginRoots(dataDir), HostAPI: pluginapi.HostAPIRange,
		Launcher:    &pluginlauncher.Launcher{WithholdEnv: (&pluginEnvPolicy{dataDir: dataDir}).withholder},
		TrustPolicy: pluginhost.TrustPolicy{Keys: []pluginhost.TrustedKey{{KeyID: "k-market", PublicKey: pub, AllowedPrefixes: []string{"com.plumeai"}}}},
	}, func(fn func()) { fn() })
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	return rt, dataDir
}

func TestOfficialPluginKeepsSecretEnvUntilItDeclares(t *testing.T) {
	const id = "com.plumeai.envprobe"
	for name, declared := range map[string][]string{"清单还没声明": nil, "清单已经声明": {"ACME_API_KEY"}} {
		t.Run(name, func(t *testing.T) {
			var logged bytes.Buffer
			prev := log.Writer()
			log.SetOutput(&logged)
			t.Cleanup(func() { log.SetOutput(prev) })
			rt, dataDir := newOfficialEnvProbeRuntime(t, id, declared...)

			env := probePluginEnv(t, rt, dataDir, id)
			if env["ACME_API_KEY"] != "acme-secret" {
				t.Fatal("官方插件要用的变量不能断")
			}
			if _, got := env["OTHER_TOKEN"]; got != (declared == nil) {
				t.Fatalf("没声明时照旧全给，声明后只给声明过的：传入=%v 声明=%v", got, declared)
			}
			e2eMust(t, rt.Close(context.Background()), "close runtime")
			if out := logged.String(); !strings.Contains(out, id) || strings.Contains(out, "acme-secret") || strings.Contains(out, "OTHER_TOKEN") {
				t.Fatalf("日志应提示是哪个插件，但不能带变量名和值：%q", out)
			}
		})
	}
}

// spawnForPlugin 让宿主替插件启动 envdump，返回那个程序看到的环境变量。
func spawnForPlugin(t *testing.T, rt *Runtime, id string) map[string]string {
	t.Helper()
	_, err := rt.Host().Refresh(t.Context())
	e2eMust(t, err, "refresh")
	tool, workdir := filepath.Join(e2eEvalDir(t.TempDir()), envDumpTool), e2eEvalDir(t.TempDir())
	e2eWriteFile(t, tool, []byte(envDumpScript), 0o700)
	payload, err := json.Marshal(procstdio.SpawnRequest{Binary: envDumpTool, OverridePath: tool, CWD: workdir})
	e2eMust(t, err, "marshal spawn")
	_, err = rt.InvokeCapability(t.Context(), id, pluginapi.CapProcessStdio, "spawn", "", payload)
	var perr *pluginapi.Error
	if errors.As(err, &perr) && perr.Code == pluginapi.CodeIsolationUnavailable {
		t.Skip("当前环境没有可用的系统沙箱，宿主不代插件启动程序")
	}
	e2eMust(t, err, "spawn")
	return readEnvDump(t, filepath.Join(workdir, "env.txt"))
}

func TestProgramStartedForPluginFollowsPluginEnvRules(t *testing.T) {
	const id = "vendor.envprobe"
	for _, tc := range []struct {
		name, root string
		declared   []string
		wantAcme   bool
	}{
		{name: "本地插件没声明", root: "local-plugins"},
		{name: "本地插件声明过", root: "local-plugins", declared: []string{"ACME_API_KEY"}, wantAcme: true},
		{name: "第三方插件声明了但没有同意记录", root: "community-plugins", declared: []string{"ACME_API_KEY"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, dataDir := newEnvProbeRuntime(t)
			installEnvProbePlugin(t, filepath.Join(dataDir, tc.root), id, tc.declared...)
			env := spawnForPlugin(t, rt, id)
			if env["ACME_REGION"] != "eu" || env["PATH"] == "" {
				t.Fatalf("普通变量应照常传入：region=%q path=%q", env["ACME_REGION"], env["PATH"])
			}
			if _, got := env["ACME_API_KEY"]; got != tc.wantAcme {
				t.Fatalf("声明并同意的密钥变量才传入：传入=%v 期望=%v", got, tc.wantAcme)
			}
			if _, leaked := env["OTHER_TOKEN"]; leaked {
				t.Fatal("没声明的密钥类变量不能传给代启动的程序")
			}
		})
	}
}

func TestOfficialPluginProgramKeepsSecretEnv(t *testing.T) {
	const id = "com.plumeai.envprobe"
	rt, _ := newOfficialEnvProbeRuntime(t, id)
	if env := spawnForPlugin(t, rt, id); env["ACME_API_KEY"] != "acme-secret" || env["OTHER_TOKEN"] != "other-secret" {
		t.Fatal("官方插件还没声明 env 时，代启动的程序照旧拿到全部变量")
	}
}

func TestConnectorStartedForPluginFollowsPluginEnvRules(t *testing.T) {
	const id = "vendor.envprobe"
	rt, dataDir := newEnvProbeRuntime(t)
	installEnvProbePlugin(t, filepath.Join(dataDir, "local-plugins"), id)
	_, err := rt.Host().Refresh(t.Context())
	e2eMust(t, err, "refresh")
	tool := filepath.Join(e2eEvalDir(t.TempDir()), envDumpTool)
	e2eWriteFile(t, tool, []byte(envDumpScript), 0o700)
	// 连接器配置里写明的变量是用户或插件自己给的，照常传入；环境里的密钥不给。
	conn, err := rt.PluginMCPTransport(store.ServerConfig{
		Plugin: id, Transport: store.TransportStdio, Command: tool, Env: map[string]string{"ACME_API_KEY": "configured"},
	}, nil, nil, nil, nil)
	e2eMust(t, err, "transport")
	got := make(chan string, 1)
	err = conn.Start(t.Context(), func(msg transport.Message) { got <- msg.Method }, func(error) {})
	var perr *pluginapi.Error
	if errors.As(err, &perr) && perr.Code == pluginapi.CodeIsolationUnavailable {
		t.Skip("当前环境没有可用的系统沙箱，宿主不代插件启动连接器")
	}
	e2eMust(t, err, "start")
	t.Cleanup(func() { _ = conn.Close() })
	select {
	case msg := <-got:
		if msg != "acme=configured other= region=eu" {
			t.Fatalf("连接器看到的变量不对：%s", msg)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("连接器没有回应")
	}
}

func TestPluginEnvPolicyFoldsCaseOnlyOnWindows(t *testing.T) {
	p := &pluginEnvPolicy{}
	policy := pluginhost.LaunchPolicy{PluginID: "vendor.tool", Origin: pluginhost.OriginLocal, DeclaredEnv: []string{"OPENAI_API_KEY"}}
	windows, unix := p.withholderFor(policy, true), p.withholderFor(policy, false)
	for name, want := range map[string]struct{ windows, unix bool }{
		"OPENAI_API_KEY": {},
		"OpenAI_Api_Key": {unix: true},
		"Github_Token":   {windows: true, unix: true},
		"Path":           {},
	} {
		if windows(name) != want.windows || unix(name) != want.unix {
			t.Fatalf("%s：Windows 扣下=%v 其他系统扣下=%v，want=%+v", name, windows(name), unix(name), want)
		}
	}
}
