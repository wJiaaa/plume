package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

type stubBuiltin struct {
	invokeCalls atomic.Int64
	hookCalls   atomic.Int64
	actionCalls atomic.Int64
}

func (b *stubBuiltin) Invoke(_ context.Context, call pluginapi.ToolCall) (pluginapi.ToolResult, error) {
	b.invokeCalls.Add(1)
	var in struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(call.Input, &in); err != nil {
		return pluginapi.ToolResult{}, err
	}
	out, _ := json.Marshal(map[string]any{"text": "builtin:" + in.Text})
	return pluginapi.ToolResult{Output: out}, nil
}

func (b *stubBuiltin) OnHook(_ context.Context, _ pluginapi.HookEvent) error {
	b.hookCalls.Add(1)
	return nil
}

func (b *stubBuiltin) OnAction(_ context.Context, _ uischema.ActionEvent) error {
	b.actionCalls.Add(1)
	return nil
}

func builtinEchoManifest(id string) pluginapi.Manifest {
	return pluginapi.Manifest{
		ManifestVersion: 1,
		ID:              id,
		Version:         "1.0.0",
		DisplayName:     "Built-in Echo",
		API:             pluginapi.V1Range,
		Tools: []pluginapi.ToolDef{{
			Name:        "echo",
			Title:       "Echo",
			Description: "Built-in echo tool",
			InputSchema: pluginapi.ObjectSpec{
				Type:       "object",
				Properties: map[string]pluginapi.FieldSpec{"text": {Type: "string"}},
				Required:   []string{"text"},
			},
			OutputSchema: pluginapi.ObjectSpec{
				Type:       "object",
				Properties: map[string]pluginapi.FieldSpec{"text": {Type: "string"}},
				Required:   []string{"text"},
			},
		}},
		Hooks: []pluginapi.Hook{pluginapi.HookSessionOpened},
	}
}

func TestDiscoveryLazyLaunchConcurrencyAndUnifiedRegistry(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID:         "fixture.example",
		KeyID:      "test-key-1",
		PrivateKey: priv,
	})
	// 再放一个试图冒充内置 plume.* 的外部目录，必须被拒。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID:         "plume.spoof",
		KeyID:      "test-key-1",
		PrivateKey: priv,
	})

	launcher := newTestControlledLauncher(stagingDir, binSHA)
	host := New(Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		Launcher:   launcher,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{
				KeyID:           "test-key-1",
				PublicKey:       pub,
				AllowedPrefixes: []string{"fixture.", "plume."},
			}},
		},
	})
	t.Cleanup(func() {
		if err := host.Close(context.Background()); err != nil {
			t.Errorf("host.Close error: %v", err)
		}
		launcher.assertZeroResidualProcesses(t)
	})

	// 1. 注册内置等价 echo 工具；重名内置必须被拒。
	bi := &stubBuiltin{}
	if err := host.RegisterBuiltin(builtinEchoManifest("plume.echo"), bi); err != nil {
		t.Fatalf("RegisterBuiltin failed: %v", err)
	}
	if err := host.RegisterBuiltin(builtinEchoManifest("plume.echo"), bi); err == nil {
		t.Fatal("duplicate builtin must be rejected")
	}

	// 2. 扫描、列工具、广播 hook 均不得冷启动外部进程。
	cat, err := host.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	_ = host.List()
	host.Emit(pluginapi.HookEvent{Name: pluginapi.HookSessionOpened, EventID: "e1", SessionRef: "s1"})

	if host.Stats().LaunchAttempts != 0 || host.Stats().RunningProcs != 0 {
		t.Fatalf("discovery/list/hook must not spawn processes: stats=%+v", host.Stats())
	}
	if bi.hookCalls.Load() != 1 {
		t.Fatalf("builtin should have received hook, got %d", bi.hookCalls.Load())
	}
	// 确认 plume.spoof 未进入可执行工具目录。
	for _, qt := range cat.Tools {
		if qt.PluginID == "plume.spoof" {
			t.Fatalf("spoofed external plume.* plugin must not enter executable catalog: %+v", qt)
		}
	}

	// 3. 内置调用经同一注册表完成，零子进程。
	biRes, err := host.Call(context.Background(), "plume.echo/echo", json.RawMessage(`{"text":"hello"}`))
	if err != nil || string(biRes.Output) != `{"text":"builtin:hello"}` {
		t.Fatalf("builtin call failed: res=%s err=%v", biRes.Output, err)
	}
	if host.Stats().LaunchAttempts != 0 {
		t.Fatal("builtin call must not spawn subprocess")
	}

	// 4. 并发首次调用外部工具：恰起 1 个进程，1 成功，其余返回 busy（retryable:true, retryAfterMs:100）。
	var (
		wg          sync.WaitGroup
		successCnt  atomic.Int32
		busyCnt     atomic.Int32
		firstChildP atomic.Int64
	)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := host.Call(context.Background(), "fixture.example/echo", json.RawMessage(`{"text":"Plume","delay_ms":120}`))
			if err == nil {
				var out struct {
					Text string `json:"text"`
					PID  int    `json:"pid"`
				}
				if uerr := json.Unmarshal(res.Output, &out); uerr != nil || out.Text != "Plume" || out.PID <= 0 || out.PID == os.Getpid() {
					t.Errorf("unexpected echo output: %s hostPID=%d", res.Output, os.Getpid())
				}
				firstChildP.Store(int64(out.PID))
				successCnt.Add(1)
				return
			}
			var perr *pluginapi.Error
			if errors.As(err, &perr) && perr.Code == pluginapi.CodeBusy && perr.Retryable && perr.RetryAfterMs == 100 {
				busyCnt.Add(1)
				return
			}
			t.Errorf("unexpected concurrent call error: %v", err)
		}()
	}
	wg.Wait()

	if successCnt.Load() != 1 || busyCnt.Load() != 3 {
		t.Fatalf("concurrent cold start expected 1 success & 3 busy, got success=%d busy=%d", successCnt.Load(), busyCnt.Load())
	}
	if host.Stats().LaunchAttempts != 1 || host.Stats().RunningProcs != 1 {
		t.Fatalf("concurrent cold start must launch exactly 1 process: stats=%+v", host.Stats())
	}

	// 5. 第二次调用复用同一 PID。
	res2, err := host.Call(context.Background(), "fixture.example/echo", json.RawMessage(`{"text":"again"}`))
	if err != nil {
		t.Fatalf("second echo failed: %v", err)
	}
	var out2 struct {
		Text string `json:"text"`
		PID  int    `json:"pid"`
	}
	_ = json.Unmarshal(res2.Output, &out2)
	if int64(out2.PID) != firstChildP.Load() || host.Stats().LaunchAttempts != 1 {
		t.Fatalf("expected process reuse pid=%d, got pid=%d launches=%d", firstChildP.Load(), out2.PID, host.Stats().LaunchAttempts)
	}

	// 6. Ready 后广播 hook 真实送达运行进程。
	host.Emit(pluginapi.HookEvent{
		Name:       pluginapi.HookTurnFinished,
		EventID:    "e2",
		SessionRef: "s1",
		TurnRef:    "t1",
		Outcome:    pluginapi.OutcomeCompleted,
	})
	deadline := time.Now().Add(2 * time.Second)
	for {
		r, err := host.Call(context.Background(), "fixture.example/echo", json.RawMessage(`{"text":"check_hook"}`))
		if err == nil {
			var out struct {
				Hooks int `json:"hooks"`
			}
			_ = json.Unmarshal(r.Output, &out)
			if out.Hooks >= 1 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("ready external plugin did not receive emitted hook")
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestTrustVersionIsolationAndPermissionNegatives(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)
	_, unknownPriv := generateTestKeypair(t)
	revokedPub, revokedPriv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")

	// 1. 合法签名插件（用于生产默认 DenySandboxLauncher 测试）。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.good", KeyID: "k-good", PrivateKey: priv,
	})
	// 2. 缺签（即使设置 PLUME_ALLOW_UNSIGNED_PLUGINS=1，常规构建必须拒绝）。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.unsigned", SkipSig: true,
	})
	// 3. 坏签（真正篡改 Base64 签名字节）。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.badsig", KeyID: "k-good", PrivateKey: priv,
		MutateSig: func(b []byte) []byte {
			var sf SignatureFile
			_ = json.Unmarshal(b, &sf)
			if sf.Sig[0] == 'A' {
				sf.Sig = "B" + sf.Sig[1:]
			} else {
				sf.Sig = "A" + sf.Sig[1:]
			}
			out, _ := json.Marshal(sf)
			return out
		},
	})
	// 4. 改一字节清单（签名不再匹配）。
	tamperDir := installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.tampermanifest", KeyID: "k-good", PrivateKey: priv,
	})
	mBytes, _ := os.ReadFile(filepath.Join(tamperDir, "manifest.json"))
	mBytes = append(mBytes, ' ')
	_ = os.WriteFile(filepath.Join(tamperDir, "manifest.json"), mBytes, 0o600)

	// 5. 改一字节二进制（清单签名有效，但 staging 逐字节 SHA-256 必须拒绝）。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.tamperbin", KeyID: "k-good", PrivateKey: priv,
		MutateBin: func(b []byte) []byte {
			cp := append([]byte(nil), b...)
			cp[len(cp)-1] ^= 0xff
			return cp
		},
	})
	// 6. 未知 key。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.unknownkey", KeyID: "k-unknown", PrivateKey: unknownPriv,
	})
	// 7. 已撤销 key。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.revokedkey", KeyID: "k-revoked", PrivateKey: revokedPriv,
	})
	// 8. 错误 target。
	wrongTarget := "windows-amd64"
	if CurrentPlatform() == "windows-amd64" {
		wrongTarget = "linux-arm64"
	}
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.wrongtarget", Target: wrongTarget, KeyID: "k-good", PrivateKey: priv,
	})
	// 9. 目录名不符。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		DirName: "fixture.wrongdir", ID: "fixture.realname", KeyID: "k-good", PrivateKey: priv,
	})
	// 10. 版本不交。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.incompat", KeyID: "k-good", PrivateKey: priv,
		MutateJSON: func(s string) string {
			return strings.Replace(s, `"minMinor": 0`, `"minMinor": 2`, 1)
		},
	})
	// 11. 符号链接插件目录。
	_ = os.Symlink(filepath.Join(pluginsDir, "fixture.good"), filepath.Join(pluginsDir, "fixture.symlink"))

	t.Setenv(DevAllowUnsignedEnv, "1")

	policy := TrustPolicy{
		AllowUnsignedDev: true, // 非 plumeplugindev 构建下必须无效
		Keys: []TrustedKey{
			{KeyID: "k-good", PublicKey: pub, AllowedPrefixes: []string{"fixture."}},
			{KeyID: "k-revoked", PublicKey: revokedPub, AllowedPrefixes: []string{"fixture."}, Revoked: true},
		},
	}

	// A. 真实生产默认装配（无 Launcher，默认 DenySandboxLauncher）：
	// 对完全合法签名的 fixture.good，目录不暴露可执行工具，显式调用返回 isolation_unavailable、零 PID。
	prodHost := New(Config{
		DataDir:     dataDir,
		StagingDir:  stagingDir,
		TrustPolicy: policy,
	})
	defer prodHost.Close(context.Background())

	cat, err := prodHost.Refresh(context.Background())
	if err != nil {
		t.Fatalf("prod Refresh failed: %v", err)
	}
	if len(cat.Tools) != 0 {
		t.Fatalf("production DenySandboxLauncher must not expose external tools in executable catalog: %+v", cat.Tools)
	}
	_, err = prodHost.Call(context.Background(), "fixture.good/echo", json.RawMessage(`{"text":"hi"}`))
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeIsolationUnavailable {
		t.Fatalf("expected isolation_unavailable on production host, got %v", err)
	}
	if prodHost.Stats().LaunchAttempts != 0 || prodHost.Stats().RunningProcs != 0 {
		t.Fatalf("production host must have zero launches/PIDs: %+v", prodHost.Stats())
	}

	// B. 注入受控测试启动器，逐项核验全部反例均零启动，且合法进程请求特权能力一律 permission_denied。
	launcher := newTestControlledLauncher(stagingDir, binSHA)
	testHost := New(Config{
		DataDir:     dataDir,
		StagingDir:  stagingDir,
		Launcher:    launcher,
		TrustPolicy: policy,
	})
	t.Cleanup(func() {
		_ = testHost.Close(context.Background())
		launcher.assertZeroResidualProcesses(t)
	})
	if _, err := testHost.Refresh(context.Background()); err != nil {
		t.Fatalf("testHost Refresh failed: %v", err)
	}

	rejectedTools := []struct {
		tool     string
		wantCode pluginapi.Code
	}{
		{"fixture.unsigned/echo", pluginapi.CodeUntrusted},
		{"fixture.badsig/echo", pluginapi.CodeUntrusted},
		{"fixture.tampermanifest/echo", pluginapi.CodeUntrusted},
		{"fixture.tamperbin/echo", pluginapi.CodeUntrusted},
		{"fixture.unknownkey/echo", pluginapi.CodeUntrusted},
		{"fixture.revokedkey/echo", pluginapi.CodeUntrusted},
		{"fixture.wrongtarget/echo", pluginapi.CodeIncompatible},
		{"fixture.wrongdir/echo", pluginapi.CodeInvalidManifest},
		{"fixture.incompat/echo", pluginapi.CodeInvalidManifest}, // minMinor=2 > maxMinor=0
		{"fixture.symlink/echo", pluginapi.CodeUntrusted},
	}
	for _, tc := range rejectedTools {
		_, err := testHost.Call(context.Background(), tc.tool, json.RawMessage(`{"text":"x"}`))
		var gotErr *pluginapi.Error
		if !errors.As(err, &gotErr) || gotErr.Code != tc.wantCode {
			t.Errorf("tool %s expected %s, got %v", tc.tool, tc.wantCode, err)
		}
	}
	if testHost.Stats().LaunchAttempts != 0 {
		t.Fatalf("no rejected plugin may ever be launched, got %d launches", testHost.Stats().LaunchAttempts)
	}

	// C. 空 keyring 一律拒绝。
	emptyKeyHost := New(Config{DataDir: dataDir, StagingDir: stagingDir, Launcher: launcher, TrustPolicy: TrustPolicy{}})
	defer emptyKeyHost.Close(context.Background())
	_, _ = emptyKeyHost.Refresh(context.Background())
	if _, err := emptyKeyHost.Call(context.Background(), "fixture.good/echo", json.RawMessage(`{"text":"x"}`)); !errors.As(err, &perr) || perr.Code != pluginapi.CodeUntrusted {
		t.Fatalf("empty keyring must reject with untrusted, got %v", err)
	}

	// D. 受控启动的合法进程请求 workspace.read 与 approval.request（清单已声明）仍一律 permission_denied。
	for _, capName := range []string{"workspace.read", "approval.request"} {
		res, err := testHost.Call(context.Background(), "fixture.good/req_cap", json.RawMessage(fmt.Sprintf(`{"capability":%q}`, capName)))
		if err != nil {
			t.Fatalf("req_cap(%s) failed: %v", capName, err)
		}
		var out struct {
			Denied bool   `json:"denied"`
			Code   string `json:"code"`
		}
		_ = json.Unmarshal(res.Output, &out)
		if !out.Denied || out.Code != string(pluginapi.CodePermissionDenied) {
			t.Fatalf("capability %s must be permission_denied, got %+v", capName, out)
		}
	}
	if testHost.Stats().DeniedCaps < 2 {
		t.Fatalf("expected DeniedCaps >= 2, got %d", testHost.Stats().DeniedCaps)
	}
}

func TestCancelCircuitBreakerAndRealCrashRecovery(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.alpha", KeyID: "k1", PrivateKey: priv,
	})
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.beta", KeyID: "k1", PrivateKey: priv,
	})

	clk := newFakeClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	launcher := newTestControlledLauncher(stagingDir, binSHA)
	host := New(Config{
		DataDir:             dataDir,
		StagingDir:          stagingDir,
		Launcher:            launcher,
		Clock:               clk,
		CancelGrace:         60 * time.Millisecond,
		CircuitWindow:       30 * time.Second,
		CircuitOpenDuration: 30 * time.Second,
		CircuitThreshold:    3,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	t.Cleanup(func() {
		_ = host.Close(context.Background())
		launcher.assertZeroResidualProcesses(t)
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	// 1. 显式取消 wait_cancel：返回 cancelled、不计熔断、不杀进程，后续 echo 复用同 PID。
	res0, err := host.Call(context.Background(), "fixture.alpha/echo", json.RawMessage(`{"text":"boot"}`))
	if err != nil {
		t.Fatal(err)
	}
	var bootOut struct{ PID int }
	_ = json.Unmarshal(res0.Output, &bootOut)

	cctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	_, err = host.Call(cctx, "fixture.alpha/wait_cancel", json.RawMessage(`{}`))
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeCancelled {
		t.Fatalf("expected cancelled, got %v", err)
	}
	// 等待极短时间让插件回执取消释放槽位，然后调用 echo 应成功并复用原 PID。
	waitUntil(t, 2*time.Second, func() bool {
		r, err := host.Call(context.Background(), "fixture.alpha/echo", json.RawMessage(`{"text":"after_cancel"}`))
		if err != nil {
			return false
		}
		var out struct {
			Text string `json:"text"`
			PID  int    `json:"pid"`
		}
		_ = json.Unmarshal(r.Output, &out)
		return out.Text == "after_cancel" && out.PID == bootOut.PID
	}, "echo reuse after user cancel")

	// 2. 单独真实异常退出（os.Exit(42)）：原调用恰返 process_exited，另一插件 beta 不受影响，下一次新调用起新 PID 且不重放失败调用。
	_, err = host.Call(context.Background(), "fixture.alpha/crash", json.RawMessage(`{}`))
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeProcessExited {
		t.Fatalf("expected process_exited on real crash, got %v", err)
	}
	// 另一独立插件 fixture.beta 正常工作。
	if _, err := host.Call(context.Background(), "fixture.beta/echo", json.RawMessage(`{"text":"alive"}`)); err != nil {
		t.Fatalf("independent plugin beta must keep working: %v", err)
	}
	// 推进时钟清空这次崩溃以便专门测 3 次超时熔断，同时验证下一次新调用起新 PID。
	clk.Advance(31 * time.Second)
	resAfterCrash, err := host.Call(context.Background(), "fixture.alpha/echo", json.RawMessage(`{"text":"reborn"}`))
	if err != nil {
		t.Fatalf("new call after single crash should restart plugin: %v", err)
	}
	var rebornOut struct {
		Text string `json:"text"`
		PID  int    `json:"pid"`
	}
	_ = json.Unmarshal(resAfterCrash.Output, &rebornOut)
	if rebornOut.PID == bootOut.PID || rebornOut.Text != "reborn" {
		t.Fatalf("expected new PID != %d after crash, got %+v", bootOut.PID, rebornOut)
	}

	// 3. 连续 3 次超时（真实子进程先就绪，再对 hang 制造 80ms deadline_exceeded + 60ms 强杀，且同一次超时+kill 仅计 1 次）：
	for i := 1; i <= 3; i++ {
		if _, err := host.Call(context.Background(), "fixture.alpha/echo", json.RawMessage(`{"text":"ready"}`)); err != nil {
			t.Fatalf("warmup before timeout #%d failed: %v", i, err)
		}
		dctx, dcancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		_, err := host.Call(dctx, "fixture.alpha/hang", json.RawMessage(`{}`))
		dcancel()
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeDeadlineExceeded {
			t.Fatalf("timeout #%d expected deadline_exceeded, got %v", i, err)
		}
		// 等 60ms cancelGrace 强杀摘除旧实例完成。
		waitUntil(t, 2*time.Second, func() bool {
			_, alive := host.RunningPID("fixture.alpha")
			return !alive
		}, fmt.Sprintf("alpha terminated after timeout #%d", i))
	}

	// 4. 假时钟未满 30s：立即返 circuit_open 且零 spawn。
	launchesBefore := host.Stats().LaunchAttempts
	clk.Advance(29 * time.Second)
	_, err = host.Call(context.Background(), "fixture.alpha/echo", json.RawMessage(`{"text":"blocked"}`))
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeCircuitOpen || !perr.Retryable || perr.RetryAfterMs <= 0 {
		t.Fatalf("expected circuit_open before 30s, got %v", err)
	}
	if host.Stats().LaunchAttempts != launchesBefore {
		t.Fatalf("circuit_open must not spawn: before=%d after=%d", launchesBefore, host.Stats().LaunchAttempts)
	}

	// 5. 推进时钟过 30s：下一次显式调用作为半开探针成功恢复。
	clk.Advance(2 * time.Second)
	probeRes, err := host.Call(context.Background(), "fixture.alpha/echo", json.RawMessage(`{"text":"recovered"}`))
	if err != nil {
		t.Fatalf("half-open probe should succeed and recover: %v", err)
	}
	if !strings.Contains(string(probeRes.Output), `"recovered"`) {
		t.Fatalf("unexpected probe output: %s", probeRes.Output)
	}
	if st, _ := host.State("fixture.alpha"); st != StateReady {
		t.Fatalf("expected StateReady after probe recovery, got %s", st)
	}
}

func TestProtocolFaultsStderrUIBatchCoalescingAndActions(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")

	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.ui", KeyID: "k1", PrivateKey: priv,
	})
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.fault", KeyID: "k1", PrivateKey: priv,
	})

	clk := newFakeClock(time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC))
	var (
		deliverMu    sync.Mutex
		deliverQueue []func()
		latestDocs   []PublishedDocument
	)
	batch := NewUIBatch(UIBatchConfig{
		Clock: clk,
		Deliver: func(fn func()) {
			deliverMu.Lock()
			deliverQueue = append(deliverQueue, fn)
			deliverMu.Unlock()
		},
		OnSnapshot: func(docs []PublishedDocument) {
			deliverMu.Lock()
			latestDocs = docs
			deliverMu.Unlock()
		},
	})
	drainDeliveries := func() int {
		deliverMu.Lock()
		fns := deliverQueue
		deliverQueue = nil
		deliverMu.Unlock()
		for _, fn := range fns {
			fn()
		}
		return len(fns)
	}

	launcher := newTestControlledLauncher(stagingDir, binSHA)
	host := New(Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		Launcher:   launcher,
		Clock:      clk,
		UIBatch:    batch,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	t.Cleanup(func() {
		_ = host.Close(context.Background())
		launcher.assertZeroResidualProcesses(t)
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	// 1. 同一键一拍连续推送 1000 次合法新 revision：断言仅排入 1 次 Deliver（Window.Update）且最终呈现 revision 1000。
	res, err := host.Call(context.Background(), "fixture.ui/publish_ui", json.RawMessage(`{"kind":"form","doc_id":"live","count":1000,"start_rev":1}`))
	if err != nil {
		t.Fatalf("publish_ui 1000 failed: %v", err)
	}
	if !strings.Contains(string(res.Output), `"published":1000`) {
		t.Fatalf("unexpected publish_ui output: %s", res.Output)
	}
	// 等待第 1000 个通知到达宿主的读循环并入批。
	waitUntil(t, 3*time.Second, func() bool {
		cur, ok := batch.LookupCurrent("fixture.ui", "live")
		return ok && cur.Revision == 1000
	}, "revision 1000 absorbed into batch")

	// 在一拍尚未消费前，只应有 1 个 pending ticket！
	count := drainDeliveries()
	if count != 1 {
		t.Fatalf("expected exactly 1 coalesced Window.Update delivery for 1000 pushes, got %d", count)
	}
	deliverMu.Lock()
	snap := latestDocs
	deliverMu.Unlock()
	if len(snap) != 1 || snap[0].Revision != 1000 || snap[0].Document.ID != "live" {
		t.Fatalf("expected final snapshot revision 1000, got %+v", snap)
	}

	// 2. DispatchAction：过期 revision、跨插件 owner、空必填文本、错误类型全部拒绝不调插件；合法提交闭环更新为 rev 1001。
	if err := host.DispatchAction(context.Background(), "fixture.ui", uischema.ActionEvent{
		DocumentID: "live", Revision: 999, ActionID: "submit",
		Values: map[string]json.RawMessage{"note": json.RawMessage(`"ok"`), "enabled": json.RawMessage(`false`)},
	}); err == nil {
		t.Fatal("stale revision action must be rejected")
	}
	if err := host.DispatchAction(context.Background(), "fixture.fault", uischema.ActionEvent{
		DocumentID: "live", Revision: 1000, ActionID: "submit",
		Values: map[string]json.RawMessage{"note": json.RawMessage(`"ok"`), "enabled": json.RawMessage(`false`)},
	}); err == nil {
		t.Fatal("cross-plugin action must be rejected")
	}
	if err := host.DispatchAction(context.Background(), "fixture.ui", uischema.ActionEvent{
		DocumentID: "live", Revision: 1000, ActionID: "submit",
		Values: map[string]json.RawMessage{"note": json.RawMessage(`"   "`), "enabled": json.RawMessage(`false`)},
	}); err == nil {
		t.Fatal("blank required text action must be rejected")
	}
	if err := host.DispatchAction(context.Background(), "fixture.ui", uischema.ActionEvent{
		DocumentID: "live", Revision: 1000, ActionID: "submit",
		Values: map[string]json.RawMessage{"note": json.RawMessage(`"approved_text"`), "enabled": json.RawMessage(`false`)},
	}); err != nil {
		t.Fatalf("valid DispatchAction failed: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		cur, ok := batch.LookupCurrent("fixture.ui", "live")
		return ok && cur.Revision == 1001
	}, "plugin ui.action response published rev 1001")

	// 3. stderr 持续输出 512 KiB 不阻塞主协议，且 stderr 内容不泄漏。
	stderrRes, err := host.Call(context.Background(), "fixture.ui/spam_stderr", json.RawMessage(`{"bytes":524288}`))
	if err != nil {
		t.Fatalf("spam_stderr failed: %v", err)
	}
	if strings.Contains(string(stderrRes.Output), "DIAGNOSTIC_SECRET") {
		t.Fatal("stderr leaked into tool result")
	}

	// 4. 协议负例：握手超时、坏帧、半帧 EOF、超大帧，严格断言各自精确错误码。
	faultCases := []struct {
		mode     string
		timeout  time.Duration
		wantCode pluginapi.Code
	}{
		{"hang_hello", 400 * time.Millisecond, pluginapi.CodeDeadlineExceeded},
		{"bad_frame", 5 * time.Second, pluginapi.CodeProtocolError},
		{"half_eof", 5 * time.Second, pluginapi.CodeProtocolError},
		{"oversized_frame", 5 * time.Second, pluginapi.CodeProtocolError},
	}
	for _, fc := range faultCases {
		t.Run("fault_"+fc.mode, func(t *testing.T) {
			clk.Advance(35 * time.Second) // 确保前一次负例不因熔断跳过启动
			launcher.setPluginEnv("fixture.fault", "FIXTURE_MODE="+fc.mode)
			fctx, fcancel := context.WithTimeout(context.Background(), fc.timeout)
			_, err := host.Call(fctx, "fixture.fault/echo", json.RawMessage(`{"text":"x"}`))
			fcancel()
			var perr *pluginapi.Error
			if !errors.As(err, &perr) || perr.Code != fc.wantCode {
				t.Fatalf("mode %s expected %s, got %v", fc.mode, fc.wantCode, err)
			}
			if strings.Contains(perr.Message, "DIAGNOSTIC_SECRET") {
				t.Fatalf("error message leaked stderr: %s", perr.Message)
			}
			waitUntil(t, 2*time.Second, func() bool {
				_, alive := host.RunningPID("fixture.fault")
				return !alive
			}, "fault instance cleaned up for "+fc.mode)
		})
	}
}

func TestGlobalProcessLimitAndDirectoryOver128RetainsSnapshot(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	for i := 1; i <= 5; i++ {
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: fmt.Sprintf("fixture.p%d", i), KeyID: "k1", PrivateKey: priv,
		})
	}

	launcher := newTestControlledLauncher(stagingDir, binSHA)
	host := New(Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		Launcher:   launcher,
		MaxRunning: 4,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	t.Cleanup(func() {
		_ = host.Close(context.Background())
		launcher.assertZeroResidualProcesses(t)
	})

	cat, err := host.Refresh(context.Background())
	if err != nil || len(cat.Plugins) != 5 {
		t.Fatalf("expected 5 discovered plugins, got %d err=%v", len(cat.Plugins), err)
	}

	// 启动前 4 个进程达到上限。
	for i := 1; i <= 4; i++ {
		if _, err := host.Call(context.Background(), fmt.Sprintf("fixture.p%d/echo", i), json.RawMessage(`{"text":"ok"}`)); err != nil {
			t.Fatalf("p%d echo failed: %v", i, err)
		}
	}
	// 第 5 个必须因全局 4 进程上限直接返 busy。
	_, err = host.Call(context.Background(), "fixture.p5/echo", json.RawMessage(`{"text":"five"}`))
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeBusy {
		t.Fatalf("5th process expected busy, got %v", err)
	}

	// 制造超过 128 个目录项：Refresh 必须报错并保留上次已验证的 5 插件索引。
	for i := 0; i < 130; i++ {
		_ = os.Mkdir(filepath.Join(pluginsDir, fmt.Sprintf("extra.dir%d", i)), 0o700)
	}
	retained, err := host.Refresh(context.Background())
	if err == nil {
		t.Fatal("Refresh with >128 entries must return error")
	}
	if len(retained.Plugins) != 5 {
		t.Fatalf("Refresh failure must retain previous valid catalog of 5 plugins, got %d", len(retained.Plugins))
	}
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", desc)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestIdleShutdownNotExtendedByHeartbeatAndRefreshGenerationSwap(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.idle", Version: "1.0.0", KeyID: "k1", PrivateKey: priv,
	})

	launcher := newTestControlledLauncher(stagingDir, binSHA)
	host := New(Config{
		DataDir:           dataDir,
		StagingDir:        stagingDir,
		Launcher:          launcher,
		HeartbeatInterval: 40 * time.Millisecond,
		HeartbeatTimeout:  200 * time.Millisecond,
		IdleTimeout:       180 * time.Millisecond,
		ShutdownGrace:     300 * time.Millisecond,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	t.Cleanup(func() {
		_ = host.Close(context.Background())
		launcher.assertZeroResidualProcesses(t)
	})

	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Call(context.Background(), "fixture.idle/echo", json.RawMessage(`{"text":"wake"}`)); err != nil {
		t.Fatalf("initial echo failed: %v", err)
	}
	pid1, ok := host.RunningPID("fixture.idle")
	if !ok || pid1 <= 0 {
		t.Fatal("expected running pid after echo")
	}

	// 期间心跳会每 40ms 触发多次，但不应延长 180ms 空闲超时；到期应优雅回收回到 Discovered 且不触发熔断。
	waitUntil(t, 2*time.Second, func() bool {
		_, alive := host.RunningPID("fixture.idle")
		return !alive
	}, "idle shutdown after heartbeats")
	if st, _ := host.State("fixture.idle"); st != StateDiscovered {
		t.Fatalf("idle shutdown must return to Discovered (not OpenCircuit), got %s", st)
	}

	// 再次调用应能冷启动，并测试 Refresh 版本升级换代。
	if _, err := host.Call(context.Background(), "fixture.idle/echo", json.RawMessage(`{"text":"v1"}`)); err != nil {
		t.Fatal(err)
	}
	pidBeforeSwap, ok := host.RunningPID("fixture.idle")
	if !ok {
		t.Fatal("expected running pid before refresh swap")
	}

	// 升级版本到 1.0.1 并重新签名后 Refresh：旧代应被回收，下次新调用起新代。
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.idle", Version: "1.0.1", KeyID: "k1", PrivateKey: priv,
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		_, alive := host.RunningPID("fixture.idle")
		return !alive
	}, "old generation recycled after Refresh")

	if _, err := host.Call(context.Background(), "fixture.idle/echo", json.RawMessage(`{"text":"v2"}`)); err != nil {
		t.Fatalf("new generation call failed: %v", err)
	}
	pidAfterSwap, ok := host.RunningPID("fixture.idle")
	if !ok || pidAfterSwap == pidBeforeSwap {
		t.Fatalf("expected new generation PID != %d, got %d", pidBeforeSwap, pidAfterSwap)
	}
}

func TestUIBatchBoundsStaleGenerationCloseAndDevBadSigRule(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC))
	var (
		mu       sync.Mutex
		pending  []func()
		received [][]PublishedDocument
	)
	batch := NewUIBatch(UIBatchConfig{
		Clock: clk,
		Deliver: func(fn func()) {
			mu.Lock()
			pending = append(pending, fn)
			mu.Unlock()
		},
		OnSnapshot: func(docs []PublishedDocument) {
			mu.Lock()
			received = append(received, docs)
			mu.Unlock()
		},
	})

	makeCard := func(id, text string) uischema.Document {
		return uischema.Document{
			SchemaVersion: 1, Kind: uischema.KindCard, ID: id, Title: "T",
			Body: []uischema.Block{{Kind: uischema.BlockText, Text: text}},
		}
	}

	// 1. 每插件最多 8 文档：第 9 个新键必须被丢弃计数，但更新已有键仍成功。
	for i := 1; i <= 8; i++ {
		if !batch.Publish("p.one", "P1", "gen1", 1, makeCard(fmt.Sprintf("doc_%d", i), "hi"), 1024) {
			t.Fatalf("doc_%d should succeed", i)
		}
	}
	if batch.Publish("p.one", "P1", "gen1", 1, makeCard("doc_9", "overflow"), 1024) {
		t.Fatal("9th document for same plugin must be dropped")
	}
	if !batch.Publish("p.one", "P1", "gen1", 2, makeCard("doc_1", "updated"), 1024) {
		t.Fatal("updating existing doc key while at 8 docs must succeed")
	}
	// 老/同 revision 丢弃。
	if batch.Publish("p.one", "P1", "gen1", 2, makeCard("doc_1", "dup"), 1024) {
		t.Fatal("non-increasing revision must be dropped")
	}
	// 超过总字节上限 1 MiB 丢弃。
	if batch.Publish("p.two", "P2", "gen1", 1, makeCard("big", "x"), MaxTotalPendingUIBytes) {
		t.Fatal("exceeding 1 MiB total pending bytes must be dropped")
	}

	// 2. 未消费前单 pending ticket，消费后按 60Hz 节拍控制下一批。
	mu.Lock()
	if len(pending) != 1 {
		t.Fatalf("expected 1 pending ticket before consumption, got %d", len(pending))
	}
	fn := pending[0]
	pending = nil
	mu.Unlock()
	fn()

	// 立刻在同一时刻再推：因为刚投递完，需等待 16.666ms 节拍才能触发下一次 Deliver。
	if !batch.Publish("p.one", "P1", "gen1", 3, makeCard("doc_1", "v3"), 1024) {
		t.Fatal("v3 publish should succeed")
	}
	mu.Lock()
	earlyCount := len(pending)
	mu.Unlock()
	if earlyCount != 0 {
		t.Fatalf("expected throttled delivery before 16.66ms, got %d", earlyCount)
	}
	clk.Advance(17 * time.Millisecond)
	mu.Lock()
	if len(pending) != 1 {
		t.Fatalf("expected 1 delivery after 17ms frame tick, got %d", len(pending))
	}
	fn2 := pending[0]
	pending = nil
	mu.Unlock()
	fn2()

	// 3. 作废旧代际 gen1 后，gen1 迟到包绝不复活界面。
	batch.InvalidatePlugin("p.one", "gen1")
	if batch.Publish("p.one", "P1", "gen1", 99, makeCard("doc_1", "zombie"), 1024) {
		t.Fatal("revoked generation must reject late publish")
	}

	// 4. Close 后所有推送与残留回调均废弃。
	batch.Close()
	if batch.Publish("p.one", "P1", "gen2", 1, makeCard("doc_1", "after_close"), 1024) {
		t.Fatal("closed batch must drop pushes")
	}

	// 5. Verifier 铁律：即便 AllowUnsignedDev=true，坏签也绝不当未签放行。
	raw := []byte(`{"manifestVersion":1,"id":"fixture.dev","version":"1.0.0","displayName":"Dev","api":{"major":1,"minMinor":0,"maxMinor":0},"artifacts":{"darwin-arm64":{"path":"bin/darwin-arm64/plugin","sha256":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}},"tools":[],"hooks":[],"capabilities":[]}`)
	t.Setenv(DevAllowUnsignedEnv, "1")
	if _, err := NewVerifier().Verify(raw, []byte(`{"alg":"Ed25519","keyId":"k","sig":"not-valid-b64"}`), TrustPolicy{AllowUnsignedDev: true}); err == nil {
		t.Fatal("bad signature must NEVER be treated as unsigned even when AllowUnsignedDev=true")
	}
}
