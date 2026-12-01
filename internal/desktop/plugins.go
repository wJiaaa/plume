package desktop

import (
	"context"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/pluginhost"
	"plume/internal/ui/pluginsurface"
)

// PluginRuntime 封装桌面端插件宿主、按帧 UI 合批器与动作回传桥接。
// 生产装配固定注入拒绝型 DenySandboxLauncher，且绝不向 internal/ui/* 暴露 *pluginhost.Host。
type PluginRuntime struct {
	host *pluginhost.Host

	mu          sync.RWMutex
	setSurfaces func([]pluginsurface.Surface)
}

// NewPluginRuntime 构造默认拒绝型桌面插件运行时：在无 OS 隔离后端时拒绝启动任何外部二进制。
func NewPluginRuntime(dataDir string, update func(fn func())) *PluginRuntime {
	return NewPluginRuntimeWithConfig(pluginhost.Config{
		DataDir:     dataDir,
		Launcher:    pluginhost.DenySandboxLauncher{},
		TrustPolicy: pluginhost.TrustPolicy{},
		HostAPI:     pluginapi.V1Range,
	}, update)
}

// NewPluginRuntimeWithConfig 使用显式配置构造插件运行时（供测试或受控隔离后端使用）。
func NewPluginRuntimeWithConfig(cfg pluginhost.Config, update func(fn func())) *PluginRuntime {
	rt := &PluginRuntime{}
	if cfg.UIBatch == nil {
		cfg.UIBatch = pluginhost.NewUIBatch(pluginhost.UIBatchConfig{
			Deliver: update,
			Clock:   cfg.Clock,
			OnSnapshot: func(docs []pluginhost.PublishedDocument) {
				rt.deliverSnapshot(docs)
			},
		})
	}
	rt.host = pluginhost.New(cfg)
	return rt
}

// Attach 将按帧合批后的不可变 UI 快照投递目标绑定到主窗口的声明式表面状态。
func (rt *PluginRuntime) Attach(setSurfaces func([]pluginsurface.Surface)) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.setSurfaces = setSurfaces
	rt.mu.Unlock()
}

// Host 返回底层插件宿主（仅供进程装配层与测试调用；UI 包由导入门禁严禁引用）。
func (rt *PluginRuntime) Host() *pluginhost.Host {
	if rt == nil {
		return nil
	}
	return rt.host
}

func (rt *PluginRuntime) deliverSnapshot(docs []pluginhost.PublishedDocument) {
	rt.mu.RLock()
	setter := rt.setSurfaces
	rt.mu.RUnlock()
	if setter == nil {
		return
	}
	if len(docs) == 0 {
		setter(nil)
		return
	}
	surfaces := make([]pluginsurface.Surface, len(docs))
	for i, d := range docs {
		surfaces[i] = pluginsurface.Surface{
			Owner:      d.PluginID,
			OwnerName:  d.DisplayName,
			Generation: d.Generation,
			Revision:   d.Revision,
			Document:   d.Document,
		}
	}
	setter(surfaces)
}

// OnAction 返回注入给声明式表面组件的纯值动作回调：
// 携带点击发生时屏幕快照的实例代际，异步在后台经 DispatchActionForGeneration 核对后派发至宿主，绝不在主 UI 线程阻塞等待 IPC。
func (rt *PluginRuntime) OnAction(owner, generation string, event uischema.ActionEvent) error {
	if rt == nil || rt.host == nil {
		return pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = rt.host.DispatchActionForGeneration(ctx, owner, generation, event)
	}()
	return nil
}

// StartAsync 在主窗口就绪后于后台异步扫描 <dataDir>/plugins，缺失目录或禁用插件绝不阻塞主流程。
func (rt *PluginRuntime) StartAsync(ctx context.Context) {
	if rt == nil || rt.host == nil {
		return
	}
	go func() {
		_, _ = rt.host.Refresh(ctx)
	}()
}

// Close 在应用退出前有界关闭宿主与合批器，回收全部子进程。
func (rt *PluginRuntime) Close(ctx context.Context) error {
	if rt == nil || rt.host == nil {
		return nil
	}
	return rt.host.Close(ctx)
}
