// 存活插件实例的心跳探活、空闲回收与钩子事件串行派发循环。
package pluginhost

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func (inst *runningInstance) superviseLoop() {
	defer close(inst.supervisorDone)
	hbInterval := inst.host.cfg.HeartbeatInterval
	idleTimeout := inst.host.cfg.IdleTimeout
	checkTick := hbInterval
	if idleTimeout < checkTick {
		checkTick = idleTimeout
	}
	if checkTick < 10*time.Millisecond {
		checkTick = 10 * time.Millisecond
	}

	ticker := time.NewTicker(checkTick)
	defer ticker.Stop()

	missedPings := 0
	lastPingAt := inst.host.clock.Now()

	for {
		select {
		case <-inst.stopSupervisor:
			return
		case <-inst.waitDone:
			return
		case <-ticker.C:
			now := inst.host.clock.Now()
			inst.mu.Lock()
			stopping := inst.stopping
			busy := inst.activeBusiness || inst.inflightBusiness > 0
			lastBiz := inst.lastBusinessAt
			retired := inst.retired
			inst.mu.Unlock()
			if stopping {
				return
			}

			// 若已被新代取代且无在途业务，优雅回收旧代。
			if retired && !busy {
				inst.gracefulRecycle()
				return
			}

			// 空闲超时检查（心跳绝不刷新 lastBusinessAt）。
			if !busy && now.Sub(lastBiz) >= idleTimeout {
				inst.gracefulRecycle()
				return
			}

			// 空闲探活心跳：每 HeartbeatInterval 发一次 ping（HeartbeatTimeout 截止），连续 2 次失败即失联。
			if now.Sub(lastPingAt) >= hbInterval {
				lastPingAt = now
				pctx, cancel := context.WithTimeout(context.Background(), inst.host.cfg.HeartbeatTimeout)
				_, _, err := inst.transport.request(pctx, pluginapi.OpPing, json.RawMessage(`{}`), int(inst.host.cfg.HeartbeatTimeout/time.Millisecond), true, nil, nil)
				cancel()
				if err != nil {
					inst.mu.Lock()
					stillStopping := inst.stopping
					inst.mu.Unlock()
					if stillStopping {
						return
					}
					missedPings++
					if missedPings >= 2 {
						inst.crashAndCleanup(false, "")
						return
					}
				} else {
					missedPings = 0
				}
			}
		}
	}
}

func (inst *runningInstance) gracefulRecycle() {
	_ = inst.terminate(true, inst.host.cfg.ShutdownGrace)
	inst.plugin.detachInstance(inst)
}

func (inst *runningInstance) enqueueHook(ev pluginapi.HookEvent) bool {
	select {
	case <-inst.stopSupervisor:
		return false
	default:
	}
	select {
	case inst.hookQueue <- ev:
		return true
	default:
		return false
	}
}

func (inst *runningInstance) hookDispatchLoop() {
	defer close(inst.hookLoopDone)
	for {
		select {
		case <-inst.stopSupervisor:
			return
		case <-inst.waitDone:
			return
		case ev := <-inst.hookQueue:
			// 在 500ms 预算内等待单并发业务槽空闲，避免与刚结束的调用竞争丢失；队列满 32 才丢弃。
			if !inst.waitAndAcquireHookSlot(time.Duration(defaultHookTimeoutMs) * time.Millisecond) {
				inst.host.droppedHooks.Add(1)
				continue
			}
			body, err := json.Marshal(ev)
			if err != nil {
				inst.plugin.releaseSlot(inst, false)
				continue
			}
			hctx, cancel := context.WithTimeout(context.Background(), time.Duration(defaultHookTimeoutMs)*time.Millisecond)
			_, _, _ = inst.transport.request(hctx, pluginapi.OpHookEvent, body, defaultHookTimeoutMs, false, nil, func() {
				go inst.crashAndCleanup(false, fmt.Sprintf("hook-timeout:%s:%d", inst.plugin.id, inst.host.clock.Now().UnixNano()))
			})
			cancel()
			inst.plugin.releaseSlot(inst, true)
		}
	}
}

func (inst *runningInstance) waitAndAcquireHookSlot(budget time.Duration) bool {
	if inst.plugin.tryAcquireHookSlot(inst) {
		return true
	}
	deadline := time.NewTimer(budget)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-inst.stopSupervisor:
			return false
		case <-inst.waitDone:
			return false
		case <-deadline.C:
			return false
		case <-ticker.C:
			if inst.plugin.tryAcquireHookSlot(inst) {
				return true
			}
		}
	}
}
