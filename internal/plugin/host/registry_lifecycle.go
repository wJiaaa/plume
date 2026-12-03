// 外部插件单并发槽管理、熔断结果记账、故障清理与退休实例摘除。
package pluginhost

import (
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/transport"
)

// --- externalPlugin 状态机与单并发槽操作（绝不持 L2 取 L1） ---

func (p *externalPlugin) acquireBusinessSlot() (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	isProbe, cbErr := p.breaker.tryAcquireProbe(p.host.clock.Now())
	if cbErr != nil {
		return false, cbErr
	}
	if p.slotBusy {
		p.breaker.releaseProbeNeutral(isProbe)
		return false, pluginapi.NewError(pluginapi.CodeBusy, "plugin is busy with an active request")
	}
	p.slotBusy = true
	if p.activeInst != nil {
		p.activeInst.mu.Lock()
		p.activeInst.activeBusiness = true
		p.activeInst.inflightBusiness++
		p.activeInst.mu.Unlock()
	}
	return isProbe, nil
}

func (p *externalPlugin) tryAcquireHookSlot(inst *runningInstance) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.slotBusy || p.activeInst != inst {
		return false
	}
	p.slotBusy = true
	inst.mu.Lock()
	inst.activeBusiness = true
	inst.inflightBusiness++
	inst.mu.Unlock()
	return true
}

func (p *externalPlugin) releaseSlot(inst *runningInstance, touchActivity bool) {
	now := p.host.clock.Now()
	p.mu.Lock()
	p.slotBusy = false
	target := inst
	if target == nil {
		target = p.activeInst
	}
	if target != nil {
		target.mu.Lock()
		target.activeBusiness = false
		if target.inflightBusiness > 0 {
			target.inflightBusiness--
		}
		if touchActivity {
			target.lastBusinessAt = now
		}
		target.mu.Unlock()
	}
	p.mu.Unlock()
}

func (p *externalPlugin) finishStartNeutral(isProbe bool) {
	p.mu.Lock()
	p.breaker.releaseProbeNeutral(isProbe)
	if p.state == StateStarting {
		p.state = StateDiscovered
	}
	p.mu.Unlock()
}

func (p *externalPlugin) finishStartInfraFailure(isProbe bool, token string) {
	now := p.host.clock.Now()
	p.mu.Lock()
	opened := p.breaker.recordInfraFailure(now, token, isProbe)
	if opened {
		p.state = StateOpenCircuit
	} else {
		p.state = StateDiscovered
	}
	p.mu.Unlock()
}

func (p *externalPlugin) finishNeutralProbe(isProbe bool) {
	if !isProbe {
		return
	}
	p.mu.Lock()
	p.breaker.releaseProbeNeutral(true)
	p.mu.Unlock()
}

func (p *externalPlugin) recordCallSuccess(isProbe bool) {
	p.mu.Lock()
	p.breaker.recordSuccess(isProbe)
	p.mu.Unlock()
}

func (p *externalPlugin) recordCallOutcome(inst *runningInstance, isProbe bool, callErr error, userCancelled, localAborted bool, token string) {
	perr := transport.ToHostPluginErr(callErr, pluginapi.CodeHandlerError)
	if userCancelled {
		p.finishNeutralProbe(isProbe)
		return
	}
	// 仅基础设施失败计入熔断：
	// - 对端正常返回的业务/终态 deadline_exceeded/cancelled（localAborted == false）不作为宿主强杀超时；
	// - 宿主实际调用超时（localAborted == true 且 CodeDeadlineExceeded）、意外退出（CodeProcessExited）、协议故障（CodeProtocolError）计入熔断。
	isInfra := false
	switch perr.Code {
	case pluginapi.CodeProcessExited, pluginapi.CodeProtocolError:
		isInfra = true
	case pluginapi.CodeDeadlineExceeded:
		isInfra = localAborted
	}
	if !isInfra {
		p.finishNeutralProbe(isProbe)
		return
	}

	if perr.Code == pluginapi.CodeProcessExited && inst != nil {
		token = inst.instanceFailToken
		inst.failRecorded.Store(true)
		go inst.terminate(false, 0)
		p.detachInstance(inst)
	}

	now := p.host.clock.Now()
	p.mu.Lock()
	opened := p.breaker.recordInfraFailure(now, token, isProbe)
	if opened {
		p.state = StateOpenCircuit
	}
	p.mu.Unlock()
}

func (p *externalPlugin) onInstanceFailure(inst *runningInstance, token string, _ bool) {
	now := p.host.clock.Now()
	p.mu.Lock()
	if p.activeInst == inst {
		p.activeInst = nil
	}
	p.removeRetiredLocked(inst)
	opened := p.breaker.recordInfraFailure(now, token, false)
	if opened {
		p.state = StateOpenCircuit
	} else if p.activeInst == nil && p.state != StateQuarantined {
		p.state = StateDiscovered
	}
	p.mu.Unlock()
}

func (p *externalPlugin) detachInstance(inst *runningInstance) {
	p.mu.Lock()
	if p.activeInst == inst {
		p.activeInst = nil
		if open, _ := p.breaker.isOpen(p.host.clock.Now()); open {
			p.state = StateOpenCircuit
		} else if p.state != StateQuarantined {
			p.state = StateDiscovered
		}
	}
	p.removeRetiredLocked(inst)
	p.mu.Unlock()
}

func (p *externalPlugin) removeRetiredLocked(inst *runningInstance) {
	for i, r := range p.retired {
		if r == inst {
			p.retired = append(p.retired[:i], p.retired[i+1:]...)
			return
		}
	}
}
