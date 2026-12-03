// 存活外部插件子进程实例的生命周期管理、故障清理与唯一 Wait 回收。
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
	"plume/internal/plugin/host/transport"
)

// runningInstance 封装单个存活外部子进程及其协议连接、心跳、空闲回收与唯一 Wait。
// 严格区分安装映像身份 imageGen 与每次启动唯一的运行时实例代际 instanceGen。
type runningInstance struct {
	host        *Host
	plugin      *externalPlugin
	imageGen    string
	instanceGen string
	signerKeyID string
	devUnsigned bool
	manifest    pluginapi.Manifest
	child       Child
	pid         int
	tempDir     string
	transport   *transport.HostTransport

	releaseGlobalOnce sync.Once
	releaseGlobal     func()

	waitDone chan struct{}
	waitErr  error

	mu               sync.Mutex
	stopping         bool
	retired          bool
	killErr          error
	lastBusinessAt   time.Time
	activeBusiness   bool
	inflightBusiness int
	stopOnce         sync.Once
	forceKillOnce    sync.Once
	forceKillCh      chan struct{}
	stopSupervisor   chan struct{}
	supervisorDone   chan struct{}
	hookQueue        chan pluginapi.HookEvent
	hookLoopDone     chan struct{}

	// 关联同一次意外崩溃/协议故障的去重令牌，防止 read EOF + wait exit 重复计数。
	instanceFailToken string
	failRecorded      atomic.Bool
	closeErrReported  atomic.Bool
}

func newRunningInstance(
	host *Host,
	p *externalPlugin,
	manifest pluginapi.Manifest,
	img VerifiedImage,
	instanceGen string,
	signerKeyID string,
	devUnsigned bool,
	tempDir string,
	child Child,
	bindInst func(*runningInstance),
	releaseGlobal func(),
) *runningInstance {
	now := host.clock.Now()
	inst := &runningInstance{
		host:              host,
		plugin:            p,
		imageGen:          img.Generation,
		instanceGen:       instanceGen,
		signerKeyID:       signerKeyID,
		devUnsigned:       devUnsigned,
		manifest:          manifest,
		child:             child,
		pid:               child.PID(),
		tempDir:           tempDir,
		releaseGlobal:     releaseGlobal,
		waitDone:          make(chan struct{}),
		lastBusinessAt:    now,
		forceKillCh:       make(chan struct{}),
		stopSupervisor:    make(chan struct{}),
		supervisorDone:    make(chan struct{}),
		hookQueue:         make(chan pluginapi.HookEvent, defaultHookQueueCapacity),
		hookLoopDone:      make(chan struct{}),
		instanceFailToken: fmt.Sprintf("inst:%s:%d:%d", p.id, child.PID(), now.UnixNano()),
	}

	allowUI := false
	for _, cap := range inst.manifest.Capabilities {
		if cap == pluginapi.CapUIPublish {
			allowUI = true
			break
		}
	}
	inst.transport = transport.NewHostTransport(child, transport.Callbacks{
		PluginID:       p.id,
		DisplayName:    inst.manifest.DisplayName,
		Generation:     instanceGen, // UI 快照绑定本次启动唯一的运行时实例代际
		AllowUIPublish: allowUI,
		UIBatch:        host.uiBatch,
		Clock:          host.clock,
		CancelGrace:    host.cfg.CancelGrace,
		OnFatal: func(err error, protocolFault bool) {
			inst.handleTransportFatal(err, protocolFault)
		},
		OnCapabilityDeny: func() {
			host.deniedCaps.Add(1)
		},
		OnUIDrop: func() {
			host.droppedUI.Add(1)
		},
	})

	// 在启动唯一 Wait 协程前先将实例登记到宿主全局受管表，确保 Close 绝不漏掉已被摘表或仍在握手的实例。
	if bindInst != nil {
		bindInst(inst)
	}

	// 唯一 Wait 协程：对每个子进程恰调用一次 Wait()，完成后才释放原子预留的全局进程名额。
	go func() {
		defer func() {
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
}

func (inst *runningInstance) handleTransportFatal(_ error, protocolFault bool) {
	inst.mu.Lock()
	stopping := inst.stopping
	inst.mu.Unlock()
	if stopping {
		return
	}
	go inst.crashAndCleanup(protocolFault, "")
}

func (inst *runningInstance) handleChildExited() {
	// 子进程已退出时，OS 管道缓冲中可能还残留其退出前写入的坏帧/半帧；
	// 先有界等待 readStdoutLoop 读完管道并结算精确错误码（如 protocol_error），
	// 防止此处抢先 terminate/closeClean 把协议错覆盖成 process_exited。
	drainTimer := time.NewTimer(200 * time.Millisecond)
	select {
	case <-inst.transport.ReadDone():
	case <-inst.forceKillCh:
	case <-drainTimer.C:
	}
	drainTimer.Stop()

	inst.mu.Lock()
	stopping := inst.stopping
	inst.mu.Unlock()
	if stopping {
		return
	}
	go inst.crashAndCleanup(false, "")
}

func (inst *runningInstance) crashAndCleanup(protocolFault bool, explicitToken string) {
	tok := explicitToken
	if tok == "" {
		tok = inst.instanceFailToken
	}
	// 非预期崩溃/协议错：终止进程、仅作废本实例 UI 代际、记一次基础设施失败并从运行表中摘除。
	_ = inst.terminate(false, 0)
	if inst.failRecorded.CompareAndSwap(false, true) {
		inst.plugin.onInstanceFailure(inst, tok, protocolFault)
	} else {
		inst.plugin.detachInstance(inst)
	}
}

// cleanupErr 返回终止过程中由 Child.Kill 捕获的实际非超时清理错误。
func (inst *runningInstance) cleanupErr() error {
	inst.mu.Lock()
	err := inst.killErr
	inst.mu.Unlock()
	return err
}

// reportCloseCleanupErr 将本实例的清理错误幂等汇总至宿主的共享关闭错误列表。
func (inst *runningInstance) reportCloseCleanupErr() {
	err := inst.cleanupErr()
	if err == nil {
		return
	}
	if inst.closeErrReported.CompareAndSwap(false, true) {
		inst.host.recordCloseCleanupErr(err)
	}
}

// forceKill 立即打断可能正在进行的优雅关闭宽限等待，并在尚未启动停机时以非优雅模式触发强杀，不阻塞等待 Wait。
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
		// 仅作废本次已退出的实例代际，绝不封杀同一安装映像的未来新实例。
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
			_, _, _ = inst.transport.Request(sctx, pluginapi.OpShutdown, json.RawMessage(`{}`), int(grace/time.Millisecond), true, nil, nil)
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

		// 等待管道排空结束（有界）。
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
	})
	if err := inst.cleanupErr(); err != nil {
		return err
	}
	return waitTimeoutErr
}
