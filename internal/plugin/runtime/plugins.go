package pluginruntime

import (
	"context"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/plugin/host"
	pluginsandbox "plume/internal/plugin/sandbox"
	"plume/internal/ui/engines/pluginsurface"
)

// Runtime 封装桌面端插件宿主、按帧 UI 合批器与动作回传桥接。
// 生产装配默认注入跨平台 OS 隔离启动器（无可用 OS 后端时 fail-closed 返回 isolation_unavailable）与正式发行 Ed25519 公钥表，
// 且绝不向 internal/ui/* 暴露 *pluginhost.Host。
type Runtime struct {
	host       *pluginhost.Host
	baseCtx    context.Context
	baseCancel context.CancelFunc

	mu          sync.RWMutex
	setSurfaces func([]pluginsurface.Surface)
	onError     func(error)

	hookSeq  atomic.Uint64
	hookOnce sync.Once
	hookCh   chan pluginapi.HookEvent
}

// New 构造生产桌面插件运行时：接入跨平台 OS 沙箱后端与官方 Ed25519 发行公钥表，缺失隔离后端时严格拒绝启动。
func New(dataDir string, update func(fn func())) *Runtime {
	return NewWithConfig(pluginhost.Config{
		DataDir:     dataDir,
		Launcher:    pluginsandbox.DefaultLauncher(),
		TrustPolicy: pluginhost.ReleaseTrustPolicy(),
		HostAPI:     pluginapi.V1_1Range,
	}, update)
}

// NewWithConfig 使用显式配置构造插件运行时（供测试或受控隔离后端使用）。
func NewWithConfig(cfg pluginhost.Config, update func(fn func())) *Runtime {
	baseCtx, baseCancel := context.WithCancel(context.Background())
	rt := &Runtime{baseCtx: baseCtx, baseCancel: baseCancel}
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
func (rt *Runtime) Attach(setSurfaces func([]pluginsurface.Surface)) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.setSurfaces = setSurfaces
	rt.mu.Unlock()
}

// Host 返回底层插件宿主（仅供进程装配层与测试调用；UI 包由导入门禁严禁引用）。
func (rt *Runtime) Host() *pluginhost.Host {
	if rt == nil {
		return nil
	}
	return rt.host
}

func (rt *Runtime) deliverSnapshot(docs []pluginhost.PublishedDocument) {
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

// SetErrorCallback 绑定后台插件动作/扫描失败的错误上报回调（可选）。
func (rt *Runtime) SetErrorCallback(fn func(error)) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.onError = fn
	rt.mu.Unlock()
}

func (rt *Runtime) reportError(op string, err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	log.Printf("plugin runtime %s error: %v", op, err)
	rt.mu.RLock()
	fn := rt.onError
	rt.mu.RUnlock()
	if fn != nil {
		fn(err)
	}
}

// OnAction 返回注入给声明式表面组件的纯值动作回调：
// 携带点击发生时屏幕快照的实例代际，异步在后台经 DispatchActionForGeneration 核对后派发至宿主，绝不在主 UI 线程阻塞等待 IPC。
func (rt *Runtime) OnAction(owner, generation string, event uischema.ActionEvent) error {
	if rt == nil || rt.host == nil {
		return pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	parent := rt.baseCtx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 2*time.Second)
		defer cancel()
		if err := rt.host.DispatchActionForGeneration(ctx, owner, generation, event); err != nil {
			rt.reportError("action", err)
		}
	}()
	return nil
}

// StartAsync 在主窗口就绪后于后台异步扫描 <dataDir>/plugins，缺失目录或禁用插件绝不阻塞主流程。
func (rt *Runtime) StartAsync(ctx context.Context) {
	if rt == nil || rt.host == nil {
		return
	}
	go func() {
		if _, err := rt.host.Refresh(ctx); err != nil {
			rt.reportError("refresh", err)
		}
	}()
}

// Close 在应用退出前有界关闭宿主与合批器，回收全部子进程。
func (rt *Runtime) Close(ctx context.Context) error {
	if rt == nil || rt.host == nil {
		return nil
	}
	if rt.baseCancel != nil {
		rt.baseCancel()
	}
	return rt.host.Close(ctx)
}
