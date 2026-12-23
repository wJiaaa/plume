package pluginruntime

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"plume/internal/core/providers"
	pluginhost "plume/internal/plugin/host"
)

func makeStartupProviderSpec(id string, onStart func()) BuiltinContractSpec {
	return BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              id,
			DisplayName:     "Startup Provider",
			Version:         "1.0.0",
			API:             pluginapi.VersionRange{Major: 2, MinMinor: 11, MaxMinor: 11},
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Providers:       true,
		},
		RunStream: func(runCtx context.Context, r io.Reader, w io.Writer) error {
			if onStart != nil {
				onStart()
			}
			srv := pluginsdk.New(pluginapi.Identity{ID: id, Version: "1.0.0"})
			_ = srv.OnProvider(pluginsdk.ProviderHandlers{
				List: func(_ context.Context, _ *pluginsdk.Host) ([]pluginapi.ProviderInfo, error) {
					return []pluginapi.ProviderInfo{{
						ID:      "magpie",
						Name:    "Magpie",
						Kind:    "openai-responses",
						BaseURL: "https://magpie.example.com/v1",
						Models:  []string{"group/model-a"},
					}}, nil
				},
			})
			return srv.RunStream(runCtx, r, w)
		},
	}
}

func TestStartAsyncOnStartupProviderPluginNoSelfDeadlock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rt := NewWithConfig(pluginhost.Config{DataDir: t.TempDir()}, nil)
	t.Cleanup(func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer closeCancel()
		_ = rt.Close(closeCtx)
	})

	provReg := providers.NewRegistry(nil)
	rt.BindProviderRegistry(provReg)

	const pluginID = "plume.startup-provider"
	spec := makeStartupProviderSpec(pluginID, nil)
	// 先压制目录通知仅登记到宿主，模拟 StartAsync 首次 Refresh 发现 onStartup + providers:true 插件的冷启动窗口。
	if err := rt.withHostCatalogSuppressed(true, func() error {
		return rt.Host().RegisterInProcessPlugin(pluginhost.InProcessPluginSpec(spec))
	}); err != nil {
		t.Fatalf("RegisterInProcessPlugin failed: %v", err)
	}

	doneCh := make(chan struct{})
	rt.SetProvidersChangedCallback(func(_ string) {
		if rt.InitialRefreshDone() {
			select {
			case <-doneCh:
			default:
				close(doneCh)
			}
		}
	})

	started := time.Now()
	rt.StartAsync(ctx)
	select {
	case <-doneCh:
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("StartAsync 发生冷启动自锁超时（warnings=%v）", provReg.Warnings())
	}
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Fatalf("StartAsync 耗时异常过长：%v（warnings=%v）", elapsed, provReg.Warnings())
	}
	if warns := provReg.Warnings(); len(warns) != 0 {
		t.Fatalf("冷启动注册供应商不应产生超时或告警：%v", warns)
	}
	if _, ok := provReg.Provider("magpie"); !ok {
		t.Fatalf("InitialRefreshDone 就绪时应已加载 magpie 供应商，实际：%v", provReg.Providers())
	}
}

func TestStartAutoPluginsDriftCallbackNoSelfDeadlock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rt := NewWithConfig(pluginhost.Config{DataDir: t.TempDir()}, nil)
	t.Cleanup(func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer closeCancel()
		_ = rt.Close(closeCtx)
	})

	provReg := providers.NewRegistry(nil)
	rt.BindProviderRegistry(provReg)

	const pluginID = "plume.drift-startup-provider"
	spec := makeStartupProviderSpec(pluginID, nil)
	if err := rt.withHostCatalogSuppressed(true, func() error {
		return rt.Host().RegisterInProcessPlugin(pluginhost.InProcessPluginSpec(spec))
	}); err != nil {
		t.Fatalf("RegisterInProcessPlugin failed: %v", err)
	}

	// 直接调用 StartAutoPlugins，触发 runSingleflightStart -> refreshCatalogAfterStateChange -> handleHostCatalogChanged 漂移同步。
	// 若回调同步重入 ListProviders，会在自身 startDone 上自锁并拖慢至 provider 超时（2s+）。
	providerReady := make(chan struct{})
	rt.SetProvidersChangedCallback(func(_ string) {
		if _, ok := provReg.Provider("magpie"); ok {
			select {
			case <-providerReady:
			default:
				close(providerReady)
			}
		}
	})

	started := time.Now()
	rt.Host().StartAutoPlugins(ctx)
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Fatalf("StartAutoPlugins 被目录漂移回调自锁阻塞：%v（warnings=%v）", elapsed, provReg.Warnings())
	}
	select {
	case <-providerReady:
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("异步供应商同步未在时限内完成（warnings=%v）", provReg.Warnings())
	}
	if warns := provReg.Warnings(); len(warns) != 0 {
		t.Fatalf("漂移同步注册供应商不应产生超时或告警：%v", warns)
	}
}
