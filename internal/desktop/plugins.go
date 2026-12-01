package desktop

import (
	"context"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/pluginhost"
	"plume/internal/ui/shell"
)

// pluginRuntime 封装桌面端插件宿主、按帧 UI 合批器与动作回传桥接。
// 生产装配固定注入拒绝型 DenySandboxLauncher，且绝不向 internal/ui/* 暴露 *pluginhost.Host。
type pluginRuntime struct {
	host *pluginhost.Host

	mu          sync.RWMutex
	setSurfaces func([]shell.PluginSurface)
}

func newPluginRuntime(dataDir string, update func(fn func())) *pluginRuntime {
	return newPluginRuntimeWithConfig(pluginhost.Config{
		DataDir:     dataDir,
		Launcher:    pluginhost.DenySandboxLauncher{},
		TrustPolicy: pluginhost.TrustPolicy{},
		HostAPI:     pluginapi.V1Range,
	}, update)
}

func newPluginRuntimeWithConfig(cfg pluginhost.Config, update func(fn func())) *pluginRuntime {
	rt := &pluginRuntime{}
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

func (rt *pluginRuntime) attachShell(app *shell.App) {
	if rt == nil || app == nil {
		return
	}
	rt.mu.Lock()
	rt.setSurfaces = app.SetPluginSurfaces
	rt.mu.Unlock()
}

func (rt *pluginRuntime) deliverSnapshot(docs []pluginhost.PublishedDocument) {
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
	surfaces := make([]shell.PluginSurface, len(docs))
	for i, d := range docs {
		surfaces[i] = shell.PluginSurface{
			Owner:      d.PluginID,
			OwnerName:  d.DisplayName,
			Generation: d.Generation,
			Revision:   d.Revision,
			Document:   d.Document,
		}
	}
	setter(surfaces)
}

// onAction 返回注入给 shell.Options.OnPluginAction 的纯值回调：
// 携带点击发生时屏幕快照的实例代际，异步在后台经 DispatchActionForGeneration 核对后派发至宿主，绝不在主 UI 线程阻塞等待 IPC。
func (rt *pluginRuntime) onAction(owner, generation string, event uischema.ActionEvent) error {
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

// startAsync 在主窗口就绪后于后台异步扫描 <dataDir>/plugins，缺失目录或禁用插件绝不阻塞主流程。
func (rt *pluginRuntime) startAsync(ctx context.Context) {
	if rt == nil || rt.host == nil {
		return
	}
	go func() {
		_, _ = rt.host.Refresh(ctx)
	}()
}

// close 在应用退出前有界关闭宿主与合批器，回收全部子进程。
func (rt *pluginRuntime) close(ctx context.Context) error {
	if rt == nil || rt.host == nil {
		return nil
	}
	return rt.host.Close(ctx)
}
