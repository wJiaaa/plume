// lifecycle_contract_test.go 以零 time.Sleep 的通道同步并发契约测试锁定 plugin/runtime 的 5 条生命周期不变量：
// 1. onStartup 供应商冷启动与漂移对账零自锁；
// 2. 全部宿主回调可安全重入 Runtime 查询接口且零锁环；
// 3. 快速停用/重启用代际围栏单调递增、过期停用回调不误伤新代际；
// 4. 并发 Close 确定性等待 serviceLifecycleWG/providerOpsWG 收净且 Close 返回后零晚到回调；
// 5. InitialRefreshDone 仅在首轮扫描与供应商注册完成后置位，保护用户既有默认模型不被冷启动期间误清空。
package pluginruntime

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/core/providers"
	pluginhost "plume/internal/plugin/host"
)

func newLifecycleTestRuntime(t *testing.T) *Runtime {
	t.Helper()
	rt := NewWithConfig(pluginhost.Config{DataDir: t.TempDir()}, nil)
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = rt.Close(closeCtx)
	})
	return rt
}

func makeContractPluginSpec(id string, mode pluginapi.ActivationMode, withProviders bool, hooks func(runCtx context.Context, srv *pluginsdk.Server)) TestInProcessPluginSpec {
	return TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              id,
			DisplayName:     "Contract " + id,
			Version:         "1.0.0",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: mode},
			Providers:       withProviders,
		},
		RunStream: func(runCtx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: id, Version: "1.0.0"})
			if hooks != nil {
				hooks(runCtx, srv)
			}
			return srv.RunStream(runCtx, r, w)
		},
	}
}

// TestLifecycleContract_StartupAndDriftProviderZeroDeadlock 锁定不变量 1：
// onStartup + providers:true 插件在 StartAsync 冷启动与 StartAutoPlugins 漂移路径下均零死锁、零超时告警。
func TestLifecycleContract_StartupAndDriftProviderZeroDeadlock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rt := newLifecycleTestRuntime(t)
	provReg := providers.NewRegistry(nil)
	rt.BindProviderRegistry(provReg)

	const pid = "com.test.contract-startup-provider"
	listCalled := make(chan struct{}, 4)
	spec := makeContractPluginSpec(pid, pluginapi.ActivationOnStartup, true, func(_ context.Context, srv *pluginsdk.Server) {
		_ = srv.OnProvider(pluginsdk.ProviderHandlers{
			List: func(_ context.Context, _ *pluginsdk.Host) ([]pluginapi.ProviderInfo, error) {
				select {
				case listCalled <- struct{}{}:
				default:
				}
				return []pluginapi.ProviderInfo{{
					ID:      "contract-prov",
					Name:    "Contract Provider",
					Kind:    "openai-responses",
					BaseURL: "https://provider.example.com/v1",
					Models:  []string{"m1"},
				}}, nil
			},
		})
	})
	if err := rt.withHostCatalogSuppressed(true, func() error {
		return rt.Host().RegisterInProcessPlugin(pluginhost.InProcessPluginSpec(spec))
	}); err != nil {
		t.Fatalf("register plugin: %v", err)
	}

	readyCh := make(chan struct{})
	var readyOnce sync.Once
	rt.SetProvidersChangedCallback(func(_ string) {
		if rt.InitialRefreshDone() {
			if _, ok := provReg.Provider("contract-prov"); ok {
				readyOnce.Do(func() { close(readyCh) })
			}
		}
	})

	rt.StartAsync(ctx)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for startup provider registration; warnings=%v", provReg.Warnings())
	}
	if warns := provReg.Warnings(); len(warns) != 0 {
		t.Fatalf("unexpected startup provider warnings: %v", warns)
	}
	select {
	case <-listCalled:
	default:
		t.Fatal("expected provider List handler to be invoked")
	}
}

// TestLifecycleContract_ReentrantCallbacksZeroSelfLock 锁定不变量 2：
// onCatalogChanged / onPluginDisabled / onPluginStateChanged / onError / 零 IPC 规则回调（ToolLine/Skin/ReplyTransform）
// 回调内同步重入 Runtime 查询接口及 SetPluginEnabled 均不得触发自锁或竞态。
func TestLifecycleContract_ReentrantCallbacksZeroSelfLock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rt := newLifecycleTestRuntime(t)
	const pid = "com.test.contract-reentrant"
	spec := makeContractPluginSpec(pid, pluginapi.ActivationOnDemand, false, nil)
	spec.Manifest.UISlots = []pluginapi.UISlotDecl{
		{Kind: pluginapi.UISlotToolLine, ID: "ok-line", ToolLine: json.RawMessage(`{"tool":"demo_tool","verb":"Run demo"}`)},
		{Kind: pluginapi.UISlotToolLine, ID: "bad-line", ToolLine: json.RawMessage(`{"tool":""}`)},
		{Kind: pluginapi.UISlotSkin, ID: "ok-skin", Skin: json.RawMessage(`{"id":"demo-skin","name":"Demo","light":{"bg":"#FFFFFF","fg":"#111111"}}`)},
		{Kind: pluginapi.UISlotReplyTransform, ID: "ok-rt", ReplyTransform: json.RawMessage(`{"id":"ok_rt","match":"foo","replace":"bar"}`)},
	}
	if err := rt.RegisterTestInProcessPlugin(spec); err != nil {
		t.Fatalf("register builtin: %v", err)
	}

	var catalogHits, disabledHits, stateHits, errHits, toolHits, skinHits, replyHits atomic.Int32
	var lastState atomic.Bool
	var reentrantEnableOnce sync.Once
	reentrantEnableErr := make(chan error, 1)
	reenter := func() {
		_ = rt.CatalogSnapshot()
		_ = rt.CatalogVersion()
		_ = rt.IsPluginEnabled(pid)
		_ = rt.PluginStateEpoch(pid)
		_ = rt.InitialRefreshDone()
	}
	rt.SetOnCatalogChangedCallback(func() {
		catalogHits.Add(1)
		reenter()
	})
	rt.SetErrorCallback(func(_ error) {
		errHits.Add(1)
		reenter()
	})
	rt.AttachToolLineRules(func(_ string, _ []uischema.ToolLineRule) {
		toolHits.Add(1)
		reenter()
	})
	rt.AttachSkinManifests(func(_ string, _ []uischema.SkinManifest) {
		skinHits.Add(1)
		reenter()
	})
	rt.AttachReplyTransformRules(func(_ string, _ []uischema.ReplyTransformRule) {
		replyHits.Add(1)
		reenter()
	})
	rt.SetOnPluginDisabledCallback(func(ev PluginDisabledEvent) {
		if ev.PluginID == pid {
			disabledHits.Add(1)
			reenter()
			// 在停用回调内同步重入 SetPluginEnabled 验证 toggleMu/syncMu 均已提前释放、零自锁。
			reentrantEnableOnce.Do(func() {
				reentrantEnableErr <- rt.SetPluginEnabled(ctx, pid, true)
			})
		}
	})
	rt.SetOnPluginStateChangedCallback(func(id string, enabled bool) {
		if id == pid {
			stateHits.Add(1)
			lastState.Store(enabled)
			reenter()
		}
	})

	done := make(chan error, 1)
	go func() {
		if err := rt.RefreshAndSync(ctx); err != nil {
			done <- err
			return
		}
		if err := rt.SetPluginEnabled(ctx, pid, false); err != nil {
			done <- err
			return
		}
		done <- nil
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("reentrant lifecycle sequence failed: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("deadlock detected during reentrant callbacks")
	}
	select {
	case err := <-reentrantEnableErr:
		if err != nil {
			t.Fatalf("reentrant SetPluginEnabled(true) failed: %v", err)
		}
	default:
		t.Fatal("expected reentrant SetPluginEnabled(true) to execute inside onPluginDisabled")
	}
	if !rt.IsPluginEnabled(pid) {
		t.Fatal("plugin must be re-enabled by reentrant callback")
	}
	// 重入的 SetPluginEnabled(true) 推进 toggleSeq 后，外层过期的 onStateChanged(false) 应被抑制，仅收到最新的 enabled=true 通知。
	if catalogHits.Load() == 0 || disabledHits.Load() == 0 || stateHits.Load() != 1 || !lastState.Load() ||
		errHits.Load() == 0 || toolHits.Load() == 0 || skinHits.Load() == 0 || replyHits.Load() == 0 {
		t.Fatalf("expected all 7 reentrant callback types with stale state fenced: catalog=%d disabled=%d state=%d lastState=%v err=%d tool=%d skin=%d reply=%d",
			catalogHits.Load(), disabledHits.Load(), stateHits.Load(), lastState.Load(), errHits.Load(), toolHits.Load(), skinHits.Load(), replyHits.Load())
	}
}

// TestLifecycleContract_RapidToggleGenerationFencing 锁定不变量 3：
// 异步 providerOps 阻塞在途期间并发快速停用并重启用换代，放行旧代回包后：
// 1. PluginStateEpoch 单调递增；
// 2. 精确指针条件注销（UnregisterSourceIf）绝不误伤已激活的新代际供应商源；
// 3. 最终活跃态与供应商注册表严格反映新代际实例。
func TestLifecycleContract_RapidToggleGenerationFencing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rt := newLifecycleTestRuntime(t)
	provReg := providers.NewRegistry(nil)
	rt.BindProviderRegistry(provReg)

	const pid = "com.test.contract-toggle-provider"
	var listSeq atomic.Int32
	gen1Entered := make(chan struct{})
	var gen1Once sync.Once
	releaseGen1 := make(chan struct{})

	spec := makeContractPluginSpec(pid, pluginapi.ActivationOnStartup, true, func(_ context.Context, srv *pluginsdk.Server) {
		_ = srv.OnProvider(pluginsdk.ProviderHandlers{
			List: func(callCtx context.Context, _ *pluginsdk.Host) ([]pluginapi.ProviderInfo, error) {
				n := listSeq.Add(1)
				if n == 1 {
					gen1Once.Do(func() { close(gen1Entered) })
					select {
					case <-releaseGen1:
					case <-callCtx.Done():
						return nil, callCtx.Err()
					}
					return []pluginapi.ProviderInfo{{
						ID:      "gen1-stale-provider",
						Name:    "Gen1 Stale",
						Kind:    "openai-responses",
						BaseURL: "https://gen1.example.com/v1",
						Models:  []string{"m-old"},
					}}, nil
				}
				return []pluginapi.ProviderInfo{{
					ID:      "gen2-live-provider",
					Name:    "Gen2 Live",
					Kind:    "openai-responses",
					BaseURL: "https://gen2.example.com/v1",
					Models:  []string{"m-new"},
				}}, nil
			},
		})
	})
	if err := rt.withHostCatalogSuppressed(true, func() error {
		return rt.Host().RegisterInProcessPlugin(pluginhost.InProcessPluginSpec(spec))
	}); err != nil {
		t.Fatalf("register plugin: %v", err)
	}

	var (
		mu             sync.Mutex
		disabledEpochs []uint64
		stateHistory   []bool
	)
	gen2Ready := make(chan struct{})
	var gen2Once sync.Once
	rt.SetOnPluginDisabledCallback(func(ev PluginDisabledEvent) {
		if ev.PluginID != pid {
			return
		}
		mu.Lock()
		disabledEpochs = append(disabledEpochs, ev.StateEpoch)
		mu.Unlock()
	})
	rt.SetOnPluginStateChangedCallback(func(id string, enabled bool) {
		if id != pid {
			return
		}
		mu.Lock()
		stateHistory = append(stateHistory, enabled)
		mu.Unlock()
	})
	rt.SetProvidersChangedCallback(func(_ string) {
		if _, ok := provReg.Provider("gen2-live-provider"); ok {
			gen2Once.Do(func() { close(gen2Ready) })
		}
	})

	// 1. 冷启动触发 gen1 异步 providerOps 阻塞在 List 中。
	rt.StartAsync(ctx)
	select {
	case <-gen1Entered:
	case <-ctx.Done():
		t.Fatal("timed out waiting for gen1 provider List to enter")
	}

	// 2. 在 gen1 仍在途阻塞期间并发快速停启换代，随后放行 gen1 回包。
	prevEpoch := rt.PluginStateEpoch(pid)
	toggleDone := make(chan error, 1)
	go func() {
		for _, want := range []bool{false, true, false, true} {
			if err := rt.SetPluginEnabled(ctx, pid, want); err != nil {
				toggleDone <- err
				return
			}
		}
		toggleDone <- nil
	}()
	close(releaseGen1)

	select {
	case err := <-toggleDone:
		if err != nil {
			t.Fatalf("concurrent rapid toggle failed: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for rapid toggle sequence")
	}

	// 3. 等待新代际 provider 源注册就绪，并断言旧代际未污染且未误注销新源。
	select {
	case <-gen2Ready:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for gen2-live-provider; warnings=%v", provReg.Warnings())
	}
	if curEpoch := rt.PluginStateEpoch(pid); curEpoch <= prevEpoch {
		t.Fatalf("PluginStateEpoch must advance across rapid toggles: prev=%d cur=%d", prevEpoch, curEpoch)
	}
	if !rt.IsPluginEnabled(pid) {
		t.Fatal("plugin must remain enabled after final enable")
	}
	if _, ok := provReg.Provider("gen2-live-provider"); !ok {
		t.Fatal("gen2-live-provider must remain registered and not clobbered by stale gen1 unregister")
	}
	if _, stale := provReg.Provider("gen1-stale-provider"); stale {
		t.Fatal("gen1-stale-provider must not remain active after gen2 replacement")
	}

	mu.Lock()
	defer mu.Unlock()
	for i := 1; i < len(disabledEpochs); i++ {
		if disabledEpochs[i] <= disabledEpochs[i-1] {
			t.Fatalf("disabled event epochs must be strictly monotonic: %v", disabledEpochs)
		}
	}
	if len(stateHistory) == 0 || !stateHistory[len(stateHistory)-1] {
		t.Fatalf("last state-changed callback must reflect final enabled=true, got %v", stateHistory)
	}
}

// TestLifecycleContract_ConcurrentCloseDrainsWorkersZeroLateCallbacks 锁定不变量 4：
// 在 StartAsync、serviceLifecycleWorker 与 providerOpsWorker 在途时并发调用 Close，
// Close 必须确定性等待全部后台协程退出，且 Close 返回后零晚到错误或状态回调。
func TestLifecycleContract_ConcurrentCloseDrainsWorkersZeroLateCallbacks(t *testing.T) {
	rt := NewWithConfig(pluginhost.Config{DataDir: t.TempDir()}, nil)
	provReg := providers.NewRegistry(nil)
	rt.BindProviderRegistry(provReg)

	const pid = "com.test.contract-close-drain"
	inFlightStarted := make(chan struct{})
	var startedOnce sync.Once
	var pluginExited atomic.Bool

	spec := makeContractPluginSpec(pid, pluginapi.ActivationOnStartup, true, func(runCtx context.Context, srv *pluginsdk.Server) {
		_ = srv.OnProvider(pluginsdk.ProviderHandlers{
			List: func(callCtx context.Context, _ *pluginsdk.Host) ([]pluginapi.ProviderInfo, error) {
				startedOnce.Do(func() { close(inFlightStarted) })
				<-callCtx.Done()
				return nil, callCtx.Err()
			},
		})
		go func() {
			<-runCtx.Done()
			pluginExited.Store(true)
		}()
	})
	if err := rt.withHostCatalogSuppressed(true, func() error {
		return rt.Host().RegisterInProcessPlugin(pluginhost.InProcessPluginSpec(spec))
	}); err != nil {
		t.Fatalf("register plugin: %v", err)
	}

	var closeDone atomic.Bool
	var lateCallbacks atomic.Int32
	checkLate := func() {
		if closeDone.Load() {
			lateCallbacks.Add(1)
		}
	}
	rt.SetErrorCallback(func(_ error) { checkLate() })
	rt.SetOnCatalogChangedCallback(func() { checkLate() })
	rt.SetProvidersChangedCallback(func(_ string) { checkLate() })
	rt.SetOnPluginDisabledCallback(func(_ PluginDisabledEvent) { checkLate() })
	rt.SetOnPluginStateChangedCallback(func(_ string, _ bool) { checkLate() })

	runCtx, runCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer runCancel()
	rt.StartAsync(runCtx)

	select {
	case <-inFlightStarted:
	case <-runCtx.Done():
		t.Fatal("timed out waiting for in-flight provider startup worker")
	}

	// 在 providerOpsWorker 已确认进入 List 阻塞后再排入 serviceLifecycleWorker，避免重启提前打断首次握手。
	rt.scheduleServiceLifecycle([]string{pid}, true)

	// 并发交织 SetPluginEnabled 与两次 Close 验证幂等性、无 WaitGroup 竞态与关闭后零迟到回调。
	var closeWG sync.WaitGroup
	var toggleWG sync.WaitGroup
	toggleWG.Add(1)
	go func() {
		defer toggleWG.Done()
		_ = rt.SetPluginEnabled(runCtx, pid, false)
		_ = rt.SetPluginEnabled(runCtx, pid, true)
	}()
	closeErrs := make([]error, 2)
	for i := range 2 {
		i := i
		closeWG.Add(1)
		go func() {
			defer closeWG.Done()
			cctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			closeErrs[i] = rt.Close(cctx)
		}()
	}
	closeWG.Wait()
	closeDone.Store(true)
	toggleWG.Wait()

	for i, err := range closeErrs {
		if err != nil {
			t.Fatalf("Close #%d returned error: %v", i, err)
		}
	}
	if !rt.IsClosed() {
		t.Fatal("runtime must report IsClosed() == true after Close")
	}
	if !pluginExited.Load() {
		t.Fatal("in-flight plugin stream must exit before Close returns")
	}

	// Close 之后再次调用 StartAsync 与 scheduleServiceLifecycle 必须安全空操作且零回调。
	rt.StartAsync(runCtx)
	rt.scheduleServiceLifecycle([]string{pid}, true)
	rt.reportError("post-close-probe", context.DeadlineExceeded)
	rt.notifyCatalogChanged()
	rt.notifyProvidersChanged(pid)

	if n := lateCallbacks.Load(); n != 0 {
		t.Fatalf("expected 0 callbacks after Close returned, got %d", n)
	}
}

// TestLifecycleContract_InitialRefreshPreservesUserDefaultModel 锁定不变量 5：
// 在首轮扫描与慢速 onStartup 供应商注册完成前，InitialRefreshDone 必须保持 false（保护用户既有默认模型），
// 仅在注册完成后翻转为 true 并通知供应商就绪。
func TestLifecycleContract_InitialRefreshPreservesUserDefaultModel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rt := newLifecycleTestRuntime(t)
	provReg := providers.NewRegistry(nil)
	rt.BindProviderRegistry(provReg)

	if rt.InitialRefreshDone() {
		t.Fatal("InitialRefreshDone must start false before StartAsync completes")
	}

	const pid = "com.test.contract-default-model"
	listEntered := make(chan struct{})
	releaseList := make(chan struct{})
	var enteredOnce sync.Once

	spec := makeContractPluginSpec(pid, pluginapi.ActivationOnStartup, true, func(_ context.Context, srv *pluginsdk.Server) {
		_ = srv.OnProvider(pluginsdk.ProviderHandlers{
			List: func(callCtx context.Context, _ *pluginsdk.Host) ([]pluginapi.ProviderInfo, error) {
				enteredOnce.Do(func() { close(listEntered) })
				select {
				case <-releaseList:
				case <-callCtx.Done():
					return nil, callCtx.Err()
				}
				return []pluginapi.ProviderInfo{{
					ID:      "slow-prov",
					Name:    "Slow Provider",
					Kind:    "openai-responses",
					BaseURL: "https://slow.example.com/v1",
					Models:  []string{"user-default-model"},
				}}, nil
			},
		})
	})
	if err := rt.withHostCatalogSuppressed(true, func() error {
		return rt.Host().RegisterInProcessPlugin(pluginhost.InProcessPluginSpec(spec))
	}); err != nil {
		t.Fatalf("register plugin: %v", err)
	}

	doneNotified := make(chan struct{})
	var notifiedOnce sync.Once
	rt.SetProvidersChangedCallback(func(_ string) {
		if rt.InitialRefreshDone() {
			notifiedOnce.Do(func() { close(doneNotified) })
		}
	})

	rt.StartAsync(ctx)
	select {
	case <-listEntered:
	case <-ctx.Done():
		t.Fatal("timed out waiting for slow provider List to start")
	}

	// 供应商尚未返回期间，InitialRefreshDone 必须仍为 false，确保上层保留用户既有默认模型而不覆写。
	if rt.InitialRefreshDone() {
		t.Fatal("InitialRefreshDone must stay false while initial startup provider registration is still in flight")
	}
	close(releaseList)

	select {
	case <-doneNotified:
	case <-ctx.Done():
		t.Fatal("timed out waiting for InitialRefreshDone notification after provider release")
	}
	if !rt.InitialRefreshDone() {
		t.Fatal("InitialRefreshDone must be true after initial refresh finishes")
	}
	if _, ok := provReg.Provider("slow-prov"); !ok {
		t.Fatal("slow-prov must already be registered when InitialRefreshDone flips true")
	}
}

// TestLifecycleContract_EnabledCallbackCoversReinstallAndToggle 锁定启用通知与停用通知成对：
// 首次加载、卸载后重装与开关启用都必须各通知一次，否则停用时留下的封锁无人解除。
func TestLifecycleContract_EnabledCallbackCoversReinstallAndToggle(t *testing.T) {
	const pid = "vendor.reinstall"
	dataDir := t.TempDir()
	rt := NewWithConfig(pluginhost.Config{DataDir: dataDir, Launcher: noopAvailableLauncher{}}, nil)
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	var trail []string
	rt.SetOnPluginEnabledCallback(func(id string) { trail = append(trail, "on:"+id) })
	rt.SetOnPluginDisabledCallback(func(ev PluginDisabledEvent) { trail = append(trail, "off:"+ev.PluginID) })

	ctx := context.Background()
	dir := filepath.Join(dataDir, "local-plugins", pid)
	writeSignedExternalPluginAt(t, dir, pid, "1.0.0", "Reinstall", nil, nil)
	e2eMust(t, rt.RefreshAndSync(ctx), "首次加载")
	e2eMust(t, rt.RefreshAndSync(ctx), "无变化刷新")
	e2eMust(t, os.RemoveAll(dir), "移除插件目录")
	e2eMust(t, rt.RefreshAndSync(ctx), "卸载")
	writeSignedExternalPluginAt(t, dir, pid, "1.0.0", "Reinstall", nil, nil)
	e2eMust(t, rt.RefreshAndSync(ctx), "重装")
	e2eMust(t, rt.SetPluginEnabled(ctx, pid, false), "关闭开关")
	e2eMust(t, rt.SetPluginEnabled(ctx, pid, true), "打开开关")

	want := []string{"on:" + pid, "off:" + pid, "on:" + pid, "off:" + pid, "on:" + pid}
	if !slices.Equal(trail, want) {
		t.Fatalf("启停通知应成对且不重复，got=%v want=%v", trail, want)
	}
}
