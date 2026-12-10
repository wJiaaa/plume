// pluginhost_test.go 覆盖插件发现、懒启动并发单飞、全局进程上限、空闲回收换代与用户启停生命周期测试。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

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

	// 1. 扫描、列工具、广播 hook 均不得冷启动外部进程。
	cat, err := host.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	_ = host.List()
	host.Emit(pluginapi.HookEvent{Name: pluginapi.EventSessionOpened, EventID: "e1", SessionID: "s1"})

	if host.Stats().LaunchAttempts != 0 || host.Stats().RunningProcs != 0 {
		t.Fatalf("discovery/list/hook must not spawn processes: stats=%+v", host.Stats())
	}
	// 确认 plume.spoof 未进入可执行工具目录。
	for _, qt := range cat.Tools {
		if qt.PluginID == "plume.spoof" {
			t.Fatalf("spoofed external plume.* plugin must not enter executable catalog: %+v", qt)
		}
	}

	// 2. 并发首次调用外部工具（manifest maxToolConcurrency=4）：单飞恰起 1 个进程，4 路并发成功，超出上限的 2 路立即返 busy（retryable:true, retryAfterMs:100）。
	var (
		wg          sync.WaitGroup
		successCnt  atomic.Int32
		busyCnt     atomic.Int32
		firstChildP atomic.Int64
	)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := host.Call(context.Background(), "fixture.example/echo", json.RawMessage(`{"text":"Plume","delay_ms":250}`))
			if err == nil {
				var out struct {
					Text string `json:"text"`
					PID  int    `json:"pid"`
				}
				if uerr := json.Unmarshal(res.Output, &out); uerr != nil || out.Text != "Plume" || out.PID <= 0 || out.PID == os.Getpid() {
					t.Errorf("unexpected echo output: %s hostPID=%d", res.Output, os.Getpid())
				}
				prev := firstChildP.Swap(int64(out.PID))
				if prev != 0 && prev != int64(out.PID) {
					t.Errorf("concurrent calls observed different child PIDs: prev=%d got=%d", prev, out.PID)
				}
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

	if successCnt.Load() != 4 || busyCnt.Load() != 2 {
		t.Fatalf("concurrent cold start expected 4 success & 2 busy, got success=%d busy=%d", successCnt.Load(), busyCnt.Load())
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
		Name:      pluginapi.EventTurnFinished,
		EventID:   "e2",
		SessionID: "s1",
		TurnID:    "t1",
		Outcome:   pluginapi.OutcomeCompleted,
	})
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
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
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("ready external plugin did not receive emitted hook")
		}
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
	deadline := time.After(timeout)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if cond() {
			return
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", desc)
		}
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

func TestSetUserEnabledDisablesStopsAndReenablesPlugin(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
		ID: "fixture.toggle", KeyID: "k1", PrivateKey: priv,
	})

	launcher := newTestControlledLauncher(stagingDir, binSHA)
	host := New(Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		Launcher:   launcher,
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

	// 启动插件至 Ready 状态。
	if _, err := host.Call(context.Background(), "fixture.toggle/echo", json.RawMessage(`{"text":"on"}`)); err != nil {
		t.Fatalf("initial call failed: %v", err)
	}
	if _, alive := host.RunningPID("fixture.toggle"); !alive {
		t.Fatal("expected running PID before disable")
	}

	// 1. 用户级停用：立即停机、切入 StateDisabledByUser、目录工具清零、调用拒之门外，且 Refresh 保持停用态。
	if err := host.SetUserEnabled(context.Background(), "fixture.toggle", false); err != nil {
		t.Fatalf("SetUserEnabled(false) failed: %v", err)
	}
	if st, ok := host.State("fixture.toggle"); !ok || st != StateDisabledByUser {
		t.Fatalf("expected StateDisabledByUser, got (%v, %v)", st, ok)
	}
	if _, alive := host.RunningPID("fixture.toggle"); alive {
		t.Fatal("SetUserEnabled(false) must stop running process")
	}
	cat := host.List()
	if len(cat.Plugins) != 1 || cat.Plugins[0].Status != StatusDisabled || !cat.Plugins[0].UserDisabled || len(cat.Tools) != 0 {
		t.Fatalf("disabled plugin catalog unexpected: plugins=%+v tools=%d", cat.Plugins, len(cat.Tools))
	}
	_, err := host.Call(context.Background(), "fixture.toggle/echo", json.RawMessage(`{"text":"off"}`))
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
		t.Fatalf("disabled plugin call expected permission_denied, got %v", err)
	}

	catAfterRefresh, err := host.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh while disabled failed: %v", err)
	}
	if len(catAfterRefresh.Plugins) != 1 || !catAfterRefresh.Plugins[0].UserDisabled || catAfterRefresh.Plugins[0].Status != StatusDisabled {
		t.Fatalf("Refresh must preserve UserDisabled state, got %+v", catAfterRefresh.Plugins)
	}

	// 2. 用户级重新启用：恢复 StatusEnabled 与可执行工具，可再次按需冷启动调用。
	if err := host.SetUserEnabled(context.Background(), "fixture.toggle", true); err != nil {
		t.Fatalf("SetUserEnabled(true) failed: %v", err)
	}
	if st, ok := host.State("fixture.toggle"); !ok || st != StateDiscovered {
		t.Fatalf("expected StateDiscovered after re-enable, got (%v, %v)", st, ok)
	}
	cat = host.List()
	if len(cat.Plugins) != 1 || cat.Plugins[0].Status != StatusEnabled || cat.Plugins[0].UserDisabled || len(cat.Tools) == 0 {
		t.Fatalf("re-enabled plugin catalog unexpected: plugins=%+v tools=%d", cat.Plugins, len(cat.Tools))
	}
	if _, err := host.Call(context.Background(), "fixture.toggle/echo", json.RawMessage(`{"text":"back"}`)); err != nil {
		t.Fatalf("call after re-enable failed: %v", err)
	}
}
