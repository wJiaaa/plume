// 存活外部插件子进程实例的创建、能力网关回调绑定、优雅关停与唯一 Wait 回收。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/host/transport"
	"plume/internal/plugin/host/trust"
)

// runningInstance 封装单个存活外部子进程及其 v2 四通道并发连接、心跳、空闲回收与唯一 Wait。
// 严格区分安装映像身份 imageGen 与每次启动唯一的运行时实例代际 instanceGen。
type runningInstance struct {
	host           *Host
	plugin         *externalPlugin
	imageGen       string
	instanceGen    string
	origin         trust.PluginOrigin
	originDir      string
	manifestSHA256 string
	artifactSHA256 string
	uiAssetsDigest string
	signerKeyID    string
	devUnsigned    bool
	localTrusted   bool
	manifest       pluginapi.Manifest
	child          Child
	pid            int
	tempDir        string
	transport      *transport.HostTransport

	// 四通道有界并发信号量：控制通道无阻塞，其余三通道严格有界隔离。
	toolLimit  int
	toolSem    chan struct{}
	hookSem    chan struct{}
	uiEventSem chan struct{}

	releaseGlobalOnce sync.Once
	releaseGlobal     func()
	closedNotifyOnce  sync.Once

	waitDone chan struct{}
	waitErr  error

	mu                sync.Mutex
	stopping          bool
	retired           bool
	killErr           error
	lastBusinessAt    time.Time
	inflightBusiness  int
	mountedSurfaces   map[string]struct{}
	stopOnce          sync.Once
	forceKillOnce     sync.Once
	forceKillCh       chan struct{}
	stopSupervisor    chan struct{}
	supervisorDone    chan struct{}
	hookQueue         chan pluginapi.HookEvent
	hookLoopDone      chan struct{}
	sessionEventQueue chan pluginapi.SessionEventBody
	sessionLoopDone   chan struct{}

	// 关联同一次意外崩溃/协议故障的去重令牌，防止 read EOF + wait exit 重复计数。
	instanceFailToken string
	failRecorded      atomic.Bool
	closeErrReported  atomic.Bool
}

func newRunningInstance(
	host *Host,
	p *externalPlugin,
	snap trust.DiscoveredPlugin,
	img VerifiedImage,
	instanceGen string,
	tempDir string,
	child Child,
	initialToolConc int,
	bindInst func(*runningInstance),
	releaseGlobal func(),
) *runningInstance {
	now := host.clock.Now()
	toolCap := clampToolConcurrency(initialToolConc)
	inst := &runningInstance{
		host:              host,
		plugin:            p,
		imageGen:          img.Generation,
		instanceGen:       instanceGen,
		origin:            snap.Origin,
		originDir:         snap.DirPath,
		manifestSHA256:    snap.ManifestSHA256,
		artifactSHA256:    snap.ArtifactSHA256,
		uiAssetsDigest:    snap.UIAssetsDigest,
		signerKeyID:       snap.KeyID,
		devUnsigned:       snap.Unsigned,
		localTrusted:      snap.LocalTrusted,
		manifest:          snap.Manifest,
		child:             child,
		pid:               child.PID(),
		tempDir:           tempDir,
		toolLimit:         toolCap,
		toolSem:           make(chan struct{}, toolCap),
		hookSem:           make(chan struct{}, defaultHookChannelConcurrency),
		uiEventSem:        make(chan struct{}, defaultUIEventChannelConcurrency),
		releaseGlobal:     releaseGlobal,
		waitDone:          make(chan struct{}),
		lastBusinessAt:    now,
		mountedSurfaces:   make(map[string]struct{}),
		forceKillCh:       make(chan struct{}),
		stopSupervisor:    make(chan struct{}),
		supervisorDone:    make(chan struct{}),
		hookQueue:         make(chan pluginapi.HookEvent, defaultHookQueueCapacity),
		hookLoopDone:      make(chan struct{}),
		sessionEventQueue: make(chan pluginapi.SessionEventBody, defaultSessionEventQueueCapacity),
		sessionLoopDone:   make(chan struct{}),
		instanceFailToken: fmt.Sprintf("inst:%s:%d:%d", p.id, child.PID(), now.UnixNano()),
	}

	inst.transport = transport.NewHostTransport(child, buildTransportCallbacks(host, p, inst, instanceGen))

	// 在启动唯一 Wait 协程前先将实例登记到宿主全局受管表，确保 Close 绝不漏掉已被摘表或仍在握手的实例。
	if bindInst != nil {
		bindInst(inst)
	}

	// 唯一 Wait 协程：对每个子进程恰调用一次 Wait()，完成后才释放原子预留的全局进程名额。
	go func() {
		defer func() {
			inst.notifyClosed()
			if inst.tempDir != "" {
				_ = os.RemoveAll(inst.tempDir)
			}
			inst.releaseGlobalSlot()
			close(inst.waitDone)
		}()
		inst.waitErr = child.Wait()
		inst.handleChildExited()
	}()
	return inst
}

func buildTransportCallbacks(host *Host, p *externalPlugin, inst *runningInstance, instanceGen string) transport.Callbacks {
	return transport.Callbacks{
		PluginID:         p.id,
		DisplayName:      inst.manifest.DisplayName,
		Generation:       instanceGen,
		AllowUIPublish:   hasCapabilityGrant(inst.manifest.Capabilities, pluginapi.CapUIPublish),
		UIBatch:          host.uiBatch,
		Clock:            host.clock,
		CancelGrace:      host.cfg.CancelGrace,
		CapabilityRouter: host.capGate,
		Caller: func() capgate.CallerIdentity {
			st := host.StewardState()
			return capgate.CallerIdentity{
				PluginID:      p.id,
				Generation:    instanceGen,
				Origin:        string(inst.origin),
				DirPath:       inst.originDir,
				Capabilities:  cloneCapabilityGrants(inst.manifest.Capabilities),
				Observe:       inst.manifest.Observe,
				Manage:        inst.manifest.Manage,
				StewardActive: st.Active && st.PluginID == p.id,
			}
		},
		OnFatal: func(err error, protocolFault bool) {
			inst.handleTransportFatal(err, protocolFault)
		},
		OnCapabilityDeny: func() { host.deniedCaps.Add(1) },
		OnUIDrop:         func() { host.droppedUI.Add(1) },
		OnToolsSync: func(tools []pluginapi.ToolDef) {
			host.applyToolsSync(p.id, inst, tools)
		},
		OnUIHTMLPublish: func(body pluginapi.UIPublishBody) {
			if cb := loadCallback(&host.cbMu, &host.onUIHTMLPublish); cb != nil {
				cb(p.id, body)
			}
		},
		OnHostAction: func(ctx context.Context, req pluginapi.UIHostActionRequest) (json.RawMessage, error) {
			if !hasCapabilityGrant(inst.manifest.Capabilities, pluginapi.CapUIHostAction) {
				return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "ui.host_action capability is not granted")
			}
			cb := loadCallback(&host.cbMu, &host.onHostAction)
			if cb == nil {
				return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "ui.host_action handler not configured")
			}
			return cb(ctx, p.id, req)
		},
		OnServiceCall: func(ctx context.Context, caller capgate.CallerIdentity, req pluginapi.ServiceCallRequest) (pluginapi.ServiceCallResponse, error) {
			cb := loadCallback(&host.cbMu, &host.onServiceCall)
			if cb == nil {
				return pluginapi.ServiceCallResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "service.call router not configured")
			}
			return cb(ctx, caller, req)
		},
		OnProviderChanged: func(body pluginapi.ProviderChangedBody) {
			if cb := loadCallback(&host.cbMu, &host.onProviderChanged); cb != nil {
				go cb(p.id, body) // 异步派发，严禁在 readStdoutLoop 内同步重入 RPC 导致自锁
			}
		},
		OnStateSync: func(body pluginapi.StateSyncBody) {
			if cb := loadCallback(&host.cbMu, &host.onStateSync); cb != nil {
				cb(p.id, body)
			}
		},
	}
}

func (inst *runningInstance) releaseGlobalSlot() {
	inst.releaseGlobalOnce.Do(func() {
		if inst.releaseGlobal != nil {
			inst.releaseGlobal()
		}
	})
}

func (inst *runningInstance) startBackgroundLoops() {
	go inst.superviseLoop()
	go inst.hookDispatchLoop()
	go inst.sessionEventDispatchLoop()
}

func (inst *runningInstance) cleanupErr() error {
	inst.mu.Lock()
	err := inst.killErr
	inst.mu.Unlock()
	return err
}

func (inst *runningInstance) reportCloseCleanupErr() {
	err := inst.cleanupErr()
	if err == nil {
		return
	}
	if inst.closeErrReported.CompareAndSwap(false, true) {
		inst.host.recordCloseCleanupErr(err)
	}
}

func (inst *runningInstance) forceKill() {
	inst.forceKillOnce.Do(func() {
		close(inst.forceKillCh)
	})
	go func() {
		_ = inst.terminate(false, 0)
	}()
}

// terminate 幂等关闭子进程并确保 Wait 回收完成。graceful=true 时先发 shutdown 最多等 grace。
func (inst *runningInstance) terminate(graceful bool, grace time.Duration) error {
	var waitTimeoutErr error
	inst.stopOnce.Do(func() {
		inst.mu.Lock()
		inst.stopping = true
		inst.mu.Unlock()

		close(inst.stopSupervisor)
		if inst.host.uiBatch != nil {
			inst.host.uiBatch.InvalidatePlugin(inst.plugin.id, inst.instanceGen)
		}

		if graceful && grace > 0 {
			sctx, cancel := context.WithTimeout(context.Background(), grace)
			stopWatch := make(chan struct{})
			go func() {
				select {
				case <-inst.forceKillCh:
					cancel()
				case <-stopWatch:
				}
			}()
			_ = inst.transport.Shutdown(sctx)
			close(stopWatch)
			cancel()

			select {
			case <-inst.waitDone:
			case <-inst.forceKillCh:
			case <-time.After(grace):
			}
		}

		inst.transport.CloseClean()

		select {
		case <-inst.waitDone:
		default:
			if killErr := inst.child.Kill(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
				inst.mu.Lock()
				inst.killErr = killErr
				inst.mu.Unlock()
				if inst.host.closed.Load() {
					inst.reportCloseCleanupErr()
				}
			}
			select {
			case <-inst.waitDone:
			case <-time.After(inst.host.cfg.ShutdownGrace):
				if inst.cleanupErr() == nil {
					waitTimeoutErr = fmt.Errorf("plugin %s pid=%d wait timed out", inst.plugin.id, inst.pid)
				}
			}
		}

		select {
		case <-inst.transport.ReadDone():
		case <-time.After(200 * time.Millisecond):
		}
		select {
		case <-inst.transport.StderrDone():
		case <-time.After(200 * time.Millisecond):
		}

		select {
		case <-inst.waitDone:
			if inst.tempDir != "" {
				_ = os.RemoveAll(inst.tempDir)
			}
		default:
		}
		inst.notifyClosed()
	})
	if err := inst.cleanupErr(); err != nil {
		return err
	}
	return waitTimeoutErr
}

func (inst *runningInstance) notifyClosed() {
	inst.closedNotifyOnce.Do(func() {
		if cb := loadCallback(&inst.host.cbMu, &inst.host.onInstanceClosed); cb != nil {
			cb(inst.plugin.id, inst.instanceGen)
		}
	})
}

func (h *Host) activePluginInst(pluginID, engineID string, checkEngine, requireRunning bool) (*runningInstance, error) {
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return nil, err
	}
	ep.mu.Lock()
	defer ep.mu.Unlock()
	if checkEngine {
		if cand, cerr := ep.checkCallableLocked(); cerr != nil {
			return nil, cerr
		} else if cerr = checkEngineDecl(cand.Manifest.Engines, engineID); cerr != nil {
			return nil, cerr
		}
	}
	if ep.state == StateReady && ep.activeInst != nil && ep.activeInst.transport != nil {
		return ep.activeInst, nil
	}
	if requireRunning {
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance is not running")
	}
	return nil, nil
}

// StartEngineTurn 在工具通道按需拉起插件并发起外部引擎流式回合执行（engine.turn_start）。
func (h *Host) StartEngineTurn(ctx context.Context, pluginID string, req pluginapi.EngineTurnRequest, onEvent func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
	if req.TurnID == "" || req.SessionID == "" || req.EngineID == "" {
		return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "turnId, sessionId and engineId are required")
	}
	if _, err := h.activePluginInst(pluginID, req.EngineID, true, false); err != nil {
		return pluginapi.EngineTurnResult{}, err
	}
	return dispatchChannelRPC(h, ctx, pluginID, slotTool, pluginapi.MaxTimeoutMs, "engt", func(c context.Context, inst *runningInstance) (pluginapi.EngineTurnResult, error) {
		return inst.transport.StartEngineTurn(c, req, onEvent)
	})
}

// SteerEngineTurn 向运行中外部引擎回合追加指令，经同步钩子并发通道避免被当前回合工具槽阻塞。
func (h *Host) SteerEngineTurn(ctx context.Context, pluginID string, req pluginapi.EngineTurnSteerRequest) (pluginapi.EngineTurnSteerResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if req.TurnID == "" || req.SessionID == "" || req.EngineID == "" || req.Text == "" {
		return pluginapi.EngineTurnSteerResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "turnId, sessionId, engineId and text are required")
	}
	inst, err := h.activePluginInst(pluginID, req.EngineID, true, true)
	if err != nil {
		return pluginapi.EngineTurnSteerResponse{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(defaultEngineSteerTimeoutMs)*time.Millisecond)
	defer cancel()
	if err := inst.acquireHook(callCtx); err != nil {
		return pluginapi.EngineTurnSteerResponse{}, err
	}
	resp, callErr := inst.transport.SteerEngineTurn(callCtx, req)
	inst.releaseHook(callErr == nil)
	return resp, callErr
}
